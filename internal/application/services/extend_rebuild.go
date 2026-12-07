package services

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

const (
	// rebuildLiveWindow is how long an unfinished job is trusted without a sign of the
	// concierge: three missed heartbeats (it touches HeartbeatPath every 10 s), and the
	// time a new job is given to be picked up (the host starts the concierge within a
	// second of the trigger file).
	rebuildLiveWindow   = 30 * time.Second
	rebuildLogTailLines = 200

	rebuildNotPickedUpMsg  = "the build watcher did not pick up this job: check systemctl status t8k-build-watcher.path and that /home/t8k/scripts/t8k-concierge.sh is current"
	rebuildTriggerLostMsg  = "build trigger lost: the job's trigger file disappeared before the build started"
	rebuildInterruptedMsg  = "build interrupted: the build concierge stopped before the job finished"
	rebuildStatusQueued    = "queued"
	rebuildStatusSucceeded = "succeeded"
	rebuildStatusFailed    = "failed"
)

var (
	ErrRebuildUnavailable = errors.New("rebuild unavailable")
	ErrRebuildNotFound    = errors.New("rebuild job not found")
)

// ErrRebuildBusy is returned when a job is queued or running.
type ErrRebuildBusy struct {
	JobID string
}

func (e *ErrRebuildBusy) Error() string {
	return fmt.Sprintf("rebuild busy: %s", e.JobID)
}

// RebuildJob is the on-disk job JSON shape (queued by Go, updated by concierge).
type RebuildJob struct {
	Status     string  `json:"status"`
	JobID      string  `json:"jobId,omitempty"`
	QueuedAt   string  `json:"queuedAt,omitempty"`
	StartedAt  string  `json:"startedAt,omitempty"`
	BuiltAt    string  `json:"builtAt,omitempty"`
	ReloadedAt string  `json:"reloadedAt,omitempty"`
	Type       string  `json:"type,omitempty"`
	Site       *string `json:"site,omitempty"`
	Log        string  `json:"log,omitempty"`
	Message    string  `json:"message,omitempty"`
	Whitelist  string  `json:"whitelist,omitempty"`
}

// RebuildJobResponse is GET job payload (optional log tail).
type RebuildJobResponse struct {
	RebuildJob
	LogTail string `json:"logTail,omitempty"`
}

// rebuildMu serialises everything that reads or settles this install's jobs and seals.
// It is per process, which is per install: each install has its own jobs directory.
var rebuildMu sync.Mutex

// rebuildNow is the clock; tests replace it.
var rebuildNow = time.Now

// ExtendRebuildService serves /api/v1/extend/rebuild*.
type ExtendRebuildService struct {
	logger  *logging.ChanneledLogger
	history *ExtendHistoryService
}

// NewExtendRebuildService creates the rebuild job service.
func NewExtendRebuildService(logger *logging.ChanneledLogger) *ExtendRebuildService {
	return &ExtendRebuildService{logger: logger}
}

// SetHistory attaches provisional site history on rebuild queue / settle.
func (s *ExtendRebuildService) SetHistory(h *ExtendHistoryService) {
	s.history = h
}

func (s *ExtendRebuildService) requirePublish() error {
	if !PublishEnabled(config.BackendPath) {
		return ErrRebuildUnavailable
	}
	return nil
}

func (s *ExtendRebuildService) warn(msg string, args ...any) {
	if s.logger != nil {
		s.logger.System().Warn(msg, args...)
	}
}

func isTerminalJobStatus(status string) bool {
	return status == rebuildStatusSucceeded || status == rebuildStatusFailed
}

// heartbeatFresh reports whether the concierge touched its heartbeat within the live
// window, which means it is running or stopped moments ago.
func heartbeatFresh(now time.Time) bool {
	info, err := os.Stat(HeartbeatPath())
	return err == nil && now.Sub(info.ModTime()) < rebuildLiveWindow
}

// jobAlive reports whether an unfinished job can still finish: the concierge is
// running, or the job was queued so recently that the concierge may not have started.
func jobAlive(job *RebuildJob, now time.Time) bool {
	if heartbeatFresh(now) {
		return true
	}
	if job.Status != rebuildStatusQueued {
		return false
	}
	queuedAt, err := parseJobTime(job.QueuedAt)
	return err == nil && now.Sub(queuedAt) < rebuildLiveWindow
}

// settle brings this install's jobs and the tenant's seals to rest. The caller holds
// rebuildMu.
//   - An unfinished job that is no longer alive becomes failed, with a message saying
//     whether it was never picked up, lost its trigger file, or was interrupted.
//   - A provisional seal is committed when its job succeeded and aborted when its job
//     failed or has no job file (a crash between sealing and writing the job).
//   - A half-made seal folder is removed.
//
// It returns the id of the job still queued or running, if any.
func (s *ExtendRebuildService) settle(tenantID string) (busyID string) {
	jobsDir := JobsDir(config.BackendPath)
	now := rebuildNow()
	jobs := map[string]*RebuildJob{}
	entries, _ := os.ReadDir(jobsDir)
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") || name == "latest.json" {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		jobPath := filepath.Join(jobsDir, name)
		job, err := readJobJSON(jobPath)
		if err != nil {
			continue
		}
		if !isTerminalJobStatus(job.Status) {
			if jobAlive(job, now) {
				busyID = id
			} else {
				s.failDeadJob(job, jobPath, id)
			}
		}
		jobs[id] = job
	}

	if s.history == nil || tenantID == "" {
		return busyID
	}
	pending, err := s.history.PendingSitePoints(tenantID)
	if err != nil {
		s.warn("extend rebuild: cannot list pending site points", "tenantId", tenantID, "error", err.Error())
		return busyID
	}
	for _, id := range pending {
		job, ok := jobs[id]
		switch {
		case !ok || job.Status == rebuildStatusFailed:
			err = s.history.AbortSitePoint(tenantID, id)
		case job.Status == rebuildStatusSucceeded:
			err = s.history.CommitSitePoint(tenantID, id, job.BuiltAt)
		default:
			err = nil // still queued or running
		}
		if err != nil {
			s.warn("extend rebuild: cannot settle site point", "tenantId", tenantID, "jobId", id, "error", err.Error())
		}
	}
	if err := s.history.RemoveUnfinishedSeals(tenantID); err != nil {
		s.warn("extend rebuild: cannot remove unfinished seals", "tenantId", tenantID, "error", err.Error())
	}
	return busyID
}

// failDeadJob marks an unfinished job that can no longer finish as failed.
func (s *ExtendRebuildService) failDeadJob(job *RebuildJob, jobPath, jobID string) {
	message := rebuildInterruptedMsg
	if job.Status == rebuildStatusQueued {
		csvPath := filepath.Join(StateDir(), "build-"+jobID+".csv")
		if _, err := os.Stat(csvPath); err == nil {
			// Nothing picked the trigger up; remove it so it cannot start a build
			// for a job already reported as failed.
			_ = os.Remove(csvPath)
			message = rebuildNotPickedUpMsg
		} else {
			message = rebuildTriggerLostMsg
		}
	}
	job.Status = rebuildStatusFailed
	job.Message = message
	if job.JobID == "" {
		job.JobID = jobID
	}
	if err := writeJobJSON(jobPath, job); err != nil {
		s.warn("extend rebuild: cannot mark job failed", "jobId", jobID, "error", err.Error())
		return
	}
	s.warn("extend rebuild: job marked failed", "jobId", jobID, "reason", message)
}

// Settle settles this install's jobs and the tenant's seals for a reader of site
// history. It does nothing where rebuilds are unavailable.
func (s *ExtendRebuildService) Settle(tenantID string) {
	if s.requirePublish() != nil {
		return
	}
	rebuildMu.Lock()
	defer rebuildMu.Unlock()
	s.settle(tenantID)
}

// QueueRebuild begins a provisional site history point, mints a ULID, writes queued job + csv.
// One job at a time: while a job is queued or running the request is refused with that
// job's id. Begin failure aborts before job/CSV are written. Later write failures AbortSitePoint.
func (s *ExtendRebuildService) QueueRebuild(tenantID string) (string, error) {
	if err := s.requirePublish(); err != nil {
		return "", err
	}
	target, ok := PublishTargetFromBackend(config.BackendPath)
	if !ok {
		return "", ErrRebuildUnavailable
	}
	var csvLine func(jobID string) string
	switch target.Type {
	case "main":
		csvLine = func(jobID string) string {
			return fmt.Sprintf("type=main,command=rebuild-frontend,job=%s\n", jobID)
		}
	case "dedicated":
		csvLine = func(jobID string) string {
			return fmt.Sprintf("type=dedicated,site=%s,command=rebuild-frontend,job=%s\n", target.Site, jobID)
		}
	default:
		return "", ErrRebuildUnavailable
	}

	rebuildMu.Lock()
	defer rebuildMu.Unlock()

	if busyID := s.settle(tenantID); busyID != "" {
		return "", &ErrRebuildBusy{JobID: busyID}
	}

	jobID := security.GenerateULID()
	if s.history != nil {
		if err := s.history.BeginSitePoint(tenantID, jobID); err != nil {
			return "", fmt.Errorf("begin site history: %w", err)
		}
	}
	abort := func() {
		if s.history != nil {
			_ = s.history.AbortSitePoint(tenantID, jobID)
		}
	}

	jobsDir := JobsDir(config.BackendPath)
	if err := os.MkdirAll(jobsDir, 0o755); err != nil {
		abort()
		return "", fmt.Errorf("mkdir jobs: %w", err)
	}

	job := RebuildJob{
		Status:   rebuildStatusQueued,
		JobID:    jobID,
		QueuedAt: rebuildNow().UTC().Format(time.RFC3339),
	}
	// The job file is written before the trigger: the concierge finds this install's
	// jobs directory by where the job file is.
	jobPath := filepath.Join(jobsDir, jobID+".json")
	if err := writeJobJSON(jobPath, &job); err != nil {
		abort()
		return "", err
	}

	csvPath := filepath.Join(StateDir(), "build-"+jobID+".csv")
	if err := os.WriteFile(csvPath, []byte(csvLine(jobID)), 0o644); err != nil {
		_ = os.Remove(jobPath)
		abort()
		return "", fmt.Errorf("write csv: %w", err)
	}
	return jobID, nil
}

// GetJob returns job JSON plus log tail when building|failed, after settling.
func (s *ExtendRebuildService) GetJob(tenantID, jobID string) (*RebuildJobResponse, error) {
	if err := s.requirePublish(); err != nil {
		return nil, err
	}
	if jobID == "" || strings.Contains(jobID, "/") || strings.Contains(jobID, "..") {
		return nil, ErrRebuildNotFound
	}

	rebuildMu.Lock()
	defer rebuildMu.Unlock()
	s.settle(tenantID)

	jobsDir := JobsDir(config.BackendPath)
	job, err := readJobJSON(filepath.Join(jobsDir, jobID+".json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrRebuildNotFound
		}
		return nil, err
	}
	if job.JobID == "" {
		job.JobID = jobID
	}

	resp := &RebuildJobResponse{RebuildJob: *job}
	if job.Status == "building" || job.Status == rebuildStatusFailed {
		logPath := filepath.Join(jobsDir, jobID+".log")
		if job.Log != "" {
			logPath = job.Log
		}
		if tail, tErr := tailFileLines(logPath, rebuildLogTailLines); tErr == nil {
			resp.LogTail = tail
		}
	}
	return resp, nil
}

// GetLatest returns latest.json object, or nil when file is missing (caller returns
// 200 null), after settling.
func (s *ExtendRebuildService) GetLatest(tenantID string) (*RebuildJob, error) {
	if err := s.requirePublish(); err != nil {
		return nil, err
	}
	rebuildMu.Lock()
	defer rebuildMu.Unlock()
	s.settle(tenantID)

	job, err := readJobJSON(filepath.Join(JobsDir(config.BackendPath), "latest.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return job, nil
}

func parseJobTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, fmt.Errorf("empty time")
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339Nano, s)
}

func readJobJSON(path string) (*RebuildJob, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var job RebuildJob
	if err := json.Unmarshal(b, &job); err != nil {
		return nil, fmt.Errorf("parse job: %w", err)
	}
	return &job, nil
}

// writeJobJSON replaces the job file whole. Its temp file ends in .tmp, so neither Go
// nor the concierge, which both list *.json, ever reads a half-written job.
func writeJobJSON(path string, job *RebuildJob) error {
	b, err := json.Marshal(job)
	if err != nil {
		return err
	}
	return utilities.WriteFileAtomic(path, b, 0o644)
}

func tailFileLines(path string, n int) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	var lines []string
	sc := bufio.NewScanner(f)
	// Allow long log lines
	buf := make([]byte, 0, 64*1024)
	sc.Buffer(buf, 1024*1024)
	for sc.Scan() {
		lines = append(lines, sc.Text())
		if len(lines) > n {
			lines = lines[len(lines)-n:]
		}
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	return strings.Join(lines, "\n"), nil
}
