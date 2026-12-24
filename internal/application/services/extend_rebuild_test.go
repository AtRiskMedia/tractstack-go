package services

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// rebuildTestSite is a host tree under a temp T8KHome with one install whose rebuilds
// are available: the watched state folder, the log folder, and the install's source.
type rebuildTestSite struct {
	home    string
	base    string
	rebuild *ExtendRebuildService
	history *ExtendHistoryService
}

// newRebuildTestSite builds the install for site under <home>/sites.
func newRebuildTestSite(t *testing.T, site string) *rebuildTestSite {
	t.Helper()
	home := t.TempDir()
	base := filepath.Join(home, "sites", site)
	for _, dir := range []string{
		filepath.Join(home, "state"),
		filepath.Join(home, "log"),
		filepath.Join(base, "t8k-go-server", "config", "default", "custom"),
		filepath.Join(base, "src", "my-tractstack", "src", "custom"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(t, filepath.Join(base, "src", "my-tractstack", "src", "custom", "Keep.astro"), "keep")

	prevHome, prevBackend, prevSlots := T8KHome, config.BackendPath, config.ExtendSiteHistorySlots
	T8KHome = home
	config.BackendPath = filepath.Join(base, "t8k-go-server") + "/"
	config.ExtendSiteHistorySlots = 3
	t.Cleanup(func() {
		T8KHome, config.BackendPath, config.ExtendSiteHistorySlots = prevHome, prevBackend, prevSlots
		rebuildNow = time.Now
	})

	logger := testsupport.QuietLogger(t)
	s := &rebuildTestSite{home: home, base: base, rebuild: NewExtendRebuildService(logger), history: NewExtendHistoryService(logger)}
	s.rebuild.SetHistory(s.history)
	return s
}

func (s *rebuildTestSite) jobsDir() string { return filepath.Join(s.base, "jobs") }

func (s *rebuildTestSite) jobPath(id string) string { return filepath.Join(s.jobsDir(), id+".json") }

func (s *rebuildTestSite) csvPath(id string) string {
	return filepath.Join(s.home, "state", "build-"+id+".csv")
}

func (s *rebuildTestSite) sealDir(id string) string {
	return filepath.Join(s.base, "t8k-go-server", "config", "default", "extend-history", "site", id)
}

func (s *rebuildTestSite) readJob(t *testing.T, id string) *RebuildJob {
	t.Helper()
	job, err := readJobJSON(s.jobPath(id))
	if err != nil {
		t.Fatal(err)
	}
	return job
}

// writeJob writes a job file the way the concierge does: only its own fields.
func (s *rebuildTestSite) writeJob(t *testing.T, id string, fields map[string]any) {
	t.Helper()
	fields["jobId"] = id
	b, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, s.jobPath(id), string(b))
}

// beat sets the concierge heartbeat's age.
func (s *rebuildTestSite) beat(t *testing.T, age time.Duration) {
	t.Helper()
	path := filepath.Join(s.home, "log", "concierge.heartbeat")
	mustWrite(t, path, "")
	at := time.Now().Add(-age)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// later moves the service's clock forward.
func later(d time.Duration) {
	rebuildNow = func() time.Time { return time.Now().Add(d) }
}

func (s *rebuildTestSite) pointIDs(t *testing.T) []string {
	t.Helper()
	points, err := s.history.ListSitePoints("default")
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, len(points))
	for i, p := range points {
		ids[i] = p.JobID
	}
	return ids
}

func mustQueue(t *testing.T, s *rebuildTestSite) string {
	t.Helper()
	id, err := s.rebuild.QueueRebuild("default")
	if err != nil {
		t.Fatalf("QueueRebuild: %v", err)
	}
	return id
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// --- A31-6: jobs per install ---

// The multi-tenant install is site default: its job lives in its own tree and its
// trigger names only the site.
func TestQueueRebuild_SiteDefaultUsesOwnJobsDir(t *testing.T) {
	s := newRebuildTestSite(t, "default")
	id := mustQueue(t, s)
	if !exists(filepath.Join(s.home, "sites", "default", "jobs", id+".json")) {
		t.Fatal("site default's job file is not in <home>/sites/default/jobs")
	}
	if exists(filepath.Join(s.home, "jobs", id+".json")) {
		t.Fatal("site default wrote into the host jobs folder")
	}
	if got := mustRead(t, s.csvPath(id)); got != "site=default,command=rebuild-frontend,job="+id+"\n" {
		t.Fatalf("trigger = %q", got)
	}
}

// An install kept directly in the host folder (the layout before sites/default) is not
// a site: it cannot queue a rebuild, and nothing is written.
func TestQueueRebuild_HostRootInstallUnavailable(t *testing.T) {
	s := newRebuildTestSite(t, "default")
	if err := os.MkdirAll(filepath.Join(s.home, "t8k-go-server", "config", "default"), 0o755); err != nil {
		t.Fatal(err)
	}
	config.BackendPath = filepath.Join(s.home, "t8k-go-server") + "/"
	if _, err := s.rebuild.QueueRebuild("default"); !errors.Is(err, ErrRebuildUnavailable) {
		t.Fatalf("QueueRebuild = %v, want ErrRebuildUnavailable", err)
	}
	if entries, _ := os.ReadDir(filepath.Join(s.home, "state")); len(entries) != 0 {
		t.Fatalf("the state folder holds %d file(s)", len(entries))
	}
}

// A site writes its job into its own tree, and a job left in the host folder
// neither blocks it nor is touched by it.
func TestQueueRebuild_SiteIgnoresHostJobsDir(t *testing.T) {
	s := newRebuildTestSite(t, "abc")
	foreign := filepath.Join(s.home, "jobs", "FOREIGN.json")
	mustWrite(t, foreign, `{"status":"building","jobId":"FOREIGN","startedAt":"2026-12-01T10:00:00Z"}`)
	s.beat(t, 0)

	id := mustQueue(t, s)
	if !exists(filepath.Join(s.home, "sites", "abc", "jobs", id+".json")) {
		t.Fatal("the site's job file is not in its own jobs folder")
	}
	if exists(filepath.Join(s.home, "jobs", id+".json")) {
		t.Fatal("the site wrote into the host jobs folder")
	}
	if got := mustRead(t, s.csvPath(id)); got != "site=abc,command=rebuild-frontend,job="+id+"\n" {
		t.Fatalf("trigger = %q", got)
	}
	if _, err := s.rebuild.GetJob("default", "FOREIGN"); !errors.Is(err, ErrRebuildNotFound) {
		t.Fatalf("another install's job is readable: %v", err)
	}
	later(10 * time.Minute)
	s.rebuild.Settle("default")
	if got := mustRead(t, foreign); !strings.Contains(got, `"building"`) {
		t.Fatalf("another install's job was changed: %s", got)
	}
}

// --- A31-4: one job at a time ---

func TestQueueRebuild_ConcurrentMakesOneJob(t *testing.T) {
	s := newRebuildTestSite(t, "default")
	const callers = 20
	var wg sync.WaitGroup
	ids := make(chan string, callers)
	busy := make(chan string, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, err := s.rebuild.QueueRebuild("default")
			var refused *ErrRebuildBusy
			switch {
			case err == nil:
				ids <- id
			case errors.As(err, &refused):
				busy <- refused.JobID
			default:
				t.Errorf("QueueRebuild: %v", err)
			}
		}()
	}
	wg.Wait()
	close(ids)
	close(busy)
	if len(ids) != 1 {
		t.Fatalf("%d jobs queued, want 1", len(ids))
	}
	id := <-ids
	for refusedFor := range busy {
		if refusedFor != id {
			t.Fatalf("a refused caller was sent to job %q, want %q", refusedFor, id)
		}
	}
	for dir, want := range map[string]int{s.jobsDir(): 1, filepath.Join(s.home, "state"): 1, filepath.Dir(s.sealDir(id)): 1} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != want {
			t.Errorf("%s holds %d entries, want %d", dir, len(entries), want)
		}
	}
}

// A queued job refuses the next request, and keeps refusing while the concierge is
// busy with another install, however long that takes.
func TestQueueRebuild_RefusedWhileQueuedOrRunning(t *testing.T) {
	s := newRebuildTestSite(t, "default")
	id := mustQueue(t, s)
	var refused *ErrRebuildBusy
	if _, err := s.rebuild.QueueRebuild("default"); !errors.As(err, &refused) || refused.JobID != id {
		t.Fatalf("second request while queued: %v", err)
	}

	later(10 * time.Minute)
	s.beat(t, -10*time.Minute) // touched "now" on the moved clock
	if _, err := s.rebuild.QueueRebuild("default"); !errors.As(err, &refused) || refused.JobID != id {
		t.Fatalf("second request while the concierge is alive: %v", err)
	}
	if got := s.readJob(t, id).Status; got != "queued" {
		t.Fatalf("a job waiting behind a live concierge was marked %q", got)
	}

	s.writeJob(t, id, map[string]any{"status": "building", "startedAt": "2026-12-01T10:00:00Z"})
	if _, err := s.rebuild.QueueRebuild("default"); !errors.As(err, &refused) || refused.JobID != id {
		t.Fatalf("second request while building: %v", err)
	}
}

// --- dead jobs: liveness, not a time window ---

func TestQueuedJobMissingCSVBecomesFailed(t *testing.T) {
	s := newRebuildTestSite(t, "default")
	id := mustQueue(t, s)
	if err := os.Remove(s.csvPath(id)); err != nil {
		t.Fatal(err)
	}

	// Inside the live window nothing is decided yet.
	later(rebuildLiveWindow - time.Second)
	job, err := s.rebuild.GetJob("default", id)
	if err != nil || job.Status != "queued" {
		t.Fatalf("inside the window: %+v, %v", job, err)
	}

	later(rebuildLiveWindow + time.Second)
	job, err = s.rebuild.GetJob("default", id)
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != "failed" || job.Message != rebuildTriggerLostMsg {
		t.Fatalf("job = %q %q, want failed with the trigger-lost message", job.Status, job.Message)
	}
	if exists(s.sealDir(id)) {
		t.Fatal("the failed job's seal was kept")
	}
	if _, err := s.rebuild.QueueRebuild("default"); err != nil {
		t.Fatalf("a lost trigger still blocks the next rebuild: %v", err)
	}
}

func TestQueuedJobNotPickedUpBecomesFailed(t *testing.T) {
	s := newRebuildTestSite(t, "default")
	id := mustQueue(t, s)
	later(rebuildLiveWindow + time.Second)
	job, err := s.rebuild.GetJob("default", id)
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != "failed" || job.Message != rebuildNotPickedUpMsg {
		t.Fatalf("job = %q %q, want failed with the not-picked-up message", job.Status, job.Message)
	}
	if exists(s.csvPath(id)) {
		t.Fatal("the trigger of a job reported as failed was left to run later")
	}
	if exists(s.sealDir(id)) {
		t.Fatal("the failed job's seal was kept")
	}
}

// A job the concierge started and then abandoned (a crash, a reboot) is failed as soon
// as the heartbeat is stale; it does not block rebuilds for a fixed time.
func TestInterruptedJobBecomesFailed(t *testing.T) {
	for _, status := range []string{"started", "building", "swapping", "reloading"} {
		t.Run(status, func(t *testing.T) {
			s := newRebuildTestSite(t, "default")
			id := mustQueue(t, s)
			_ = os.Remove(s.csvPath(id))
			s.writeJob(t, id, map[string]any{"status": status, "startedAt": time.Now().UTC().Format(time.RFC3339)})

			s.beat(t, rebuildLiveWindow-5*time.Second)
			if job, err := s.rebuild.GetJob("default", id); err != nil || job.Status != status {
				t.Fatalf("with a fresh heartbeat: %+v, %v", job, err)
			}

			s.beat(t, rebuildLiveWindow+5*time.Second)
			job, err := s.rebuild.GetJob("default", id)
			if err != nil {
				t.Fatal(err)
			}
			if job.Status != "failed" || job.Message != rebuildInterruptedMsg {
				t.Fatalf("job = %q %q, want failed with the interrupted message", job.Status, job.Message)
			}
			if exists(s.sealDir(id)) {
				t.Fatal("the interrupted job's seal was kept")
			}
			if _, err := s.rebuild.QueueRebuild("default"); err != nil {
				t.Fatalf("an interrupted job still blocks the next rebuild: %v", err)
			}
		})
	}
}

// --- A31-3: seals are settled by whoever looks, not only by the open rebuild window ---

func TestSettle_CommitsSucceededAndStoresBuiltAt(t *testing.T) {
	s := newRebuildTestSite(t, "default")
	id := mustQueue(t, s)
	_ = os.Remove(s.csvPath(id))
	s.writeJob(t, id, map[string]any{"status": "succeeded", "startedAt": "2026-12-01T10:00:00Z", "builtAt": "2026-12-01T10:00:03Z", "reloadedAt": "2026-12-01T10:00:04Z"})
	if got := s.pointIDs(t); len(got) != 0 {
		t.Fatalf("listed before anyone looked: %v", got)
	}

	// Nobody polled the job: the History list read settles it.
	s.rebuild.Settle("default")
	points, err := s.history.ListSitePoints("default")
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 1 || points[0].JobID != id || points[0].BuiltAt != "2026-12-01T10:00:03Z" {
		t.Fatalf("points = %+v", points)
	}
	manifest, err := s.history.ReadManifest("default", id)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.BuiltAt != "2026-12-01T10:00:03Z" {
		t.Fatalf("manifest builtAt = %q", manifest.BuiltAt)
	}
}

func TestSettle_EachReaderSettles(t *testing.T) {
	readers := map[string]func(s *rebuildTestSite, id string){
		"latest job": func(s *rebuildTestSite, id string) { _, _ = s.rebuild.GetLatest("default") },
		"job status": func(s *rebuildTestSite, id string) { _, _ = s.rebuild.GetJob("default", id) },
		"next queue": func(s *rebuildTestSite, id string) { _, _ = s.rebuild.QueueRebuild("default") },
	}
	for name, read := range readers {
		t.Run(name, func(t *testing.T) {
			s := newRebuildTestSite(t, "default")
			id := mustQueue(t, s)
			_ = os.Remove(s.csvPath(id))
			s.writeJob(t, id, map[string]any{"status": "succeeded", "builtAt": "2026-12-01T10:00:03Z"})
			read(s, id)
			if got := s.pointIDs(t); len(got) == 0 || got[len(got)-1] != id {
				t.Fatalf("points = %v, want %s listed", got, id)
			}
		})
	}
}

func TestSettle_AbortsFailed(t *testing.T) {
	s := newRebuildTestSite(t, "default")
	id := mustQueue(t, s)
	_ = os.Remove(s.csvPath(id))
	s.writeJob(t, id, map[string]any{"status": "failed", "startedAt": "2026-12-01T10:00:00Z"})
	s.rebuild.Settle("default")
	if exists(s.sealDir(id)) {
		t.Fatal("a failed build's seal was kept")
	}
	if got := s.pointIDs(t); len(got) != 0 {
		t.Fatalf("points = %v", got)
	}
}

// A seal with no job file is what a crash between sealing and writing the job leaves.
func TestSettle_AbortsSealWithoutJob(t *testing.T) {
	s := newRebuildTestSite(t, "default")
	if err := s.history.BeginSitePoint("default", "ORPHAN"); err != nil {
		t.Fatal(err)
	}
	s.rebuild.Settle("default")
	if exists(s.sealDir("ORPHAN")) {
		t.Fatal("a seal with no job was kept")
	}
}

func TestSettle_RemovesUnfinishedSeal(t *testing.T) {
	s := newRebuildTestSite(t, "default")
	tmp := s.sealDir(".tmp-CRASHED")
	mustWrite(t, filepath.Join(tmp, "tree", "src", "custom", "Keep.astro"), "keep")
	s.rebuild.Settle("default")
	if exists(tmp) {
		t.Fatal("a half-made seal folder was kept")
	}
}

func TestSettle_LeavesRunningJobSeal(t *testing.T) {
	s := newRebuildTestSite(t, "default")
	id := mustQueue(t, s)
	s.writeJob(t, id, map[string]any{"status": "building", "startedAt": "2026-12-01T10:00:00Z"})
	s.beat(t, 0)
	s.rebuild.Settle("default")
	if !exists(s.sealDir(id)) {
		t.Fatal("a running job's seal was removed")
	}
	if got := s.pointIDs(t); len(got) != 0 {
		t.Fatalf("a running job's seal was listed: %v", got)
	}
}

// Settling is refused nothing and changes nothing where rebuilds are unavailable.
func TestSettle_NothingWithoutPublish(t *testing.T) {
	s := newRebuildTestSite(t, "default")
	if err := s.history.BeginSitePoint("default", "ORPHAN"); err != nil {
		t.Fatal(err)
	}
	T8KHome = filepath.Join(s.home, "elsewhere")
	s.rebuild.Settle("default")
	T8KHome = s.home
	if !exists(s.sealDir("ORPHAN")) {
		t.Fatal("settled on an install without rebuilds")
	}
}

// --- A31-4: job files are replaced whole ---

// While one writer rewrites a job file, a reader that lists *.json, as Go and the
// concierge do, never meets a file it cannot parse.
func TestWriteJobJSON_ReadersNeverSeePartial(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "JOB.json")
	job := &RebuildJob{Status: "building", JobID: "JOB", Message: strings.Repeat("x", 64*1024)}
	if err := writeJobJSON(path, job); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				if err := writeJobJSON(path, job); err != nil {
					t.Errorf("write: %v", err)
					return
				}
			}
		}
	}()
	for i := 0; i < 400; i++ {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			if _, err := readJobJSON(filepath.Join(dir, e.Name())); err != nil {
				t.Fatalf("reader met an unreadable %s: %v", e.Name(), err)
			}
		}
	}
	close(stop)
	<-done
}
