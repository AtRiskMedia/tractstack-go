// Package services provides application-level services that orchestrate
// business logic and coordinate between repositories and domain entities.
package services

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/videopipeline"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"golang.org/x/sync/singleflight"
)

// pipelineStatus values stored on bunny-video resources (idle is BunnyPipelineStatusIdle).
const (
	BunnyPipelineStatusUploading    = "uploading"
	BunnyPipelineStatusEncoding     = "encoding"
	BunnyPipelineStatusEncoded      = "encoded"
	BunnyPipelineStatusTranscribing = "transcribing"
	BunnyPipelineStatusReady        = "ready"
	BunnyPipelineStatusError        = "error"
)

// pipelineMaxStepsPerPass bounds how many stages one job moves through in one pass, so
// the internal stages (probing, submitting, fetching) don't each wait for a tick.
const pipelineMaxStepsPerPass = 6

// Messages shown to the editor as pipelineError. Each says what happened in plain
// words, then what to do next.
const (
	pipelineMsgAAIRequired = "AssemblyAI is required to transcribe videos. Add your AssemblyAI API key in Advanced settings, then click Transcribe."
	pipelineMsgNoMedia     = "AssemblyAI could not be given a file for this video. In your Bunny library's Encoding settings, turn on \"MP4 fallback\", or \"Keep original files\" together with \"Serve original files\", then upload the video again. If those are already on, remove the token authentication, referrer, direct-access or DRM restrictions from the library, then click Transcribe."
	pipelineMsgDeleted     = "This video no longer exists in your Bunny library. Remove it here; to use it again, upload it again."
	pipelineMsgNoFile      = "This video has no file in Bunny yet. Remove it here and upload it again."
	pipelineMsgEncodeFail  = "Bunny could not process this video. Remove it here and upload it again; if it fails again, check the file plays on your computer."
	pipelineMsgExpired     = "AssemblyAI no longer has this transcript (it may have expired before it could be saved). Click Transcribe to run it again."
	pipelineMsgNoSpeech    = "AssemblyAI found no speech in this video, so there is nothing to transcribe."
	pipelineMsgMisaligned  = "AssemblyAI returned a transcript that could not be read reliably. Click Transcribe to run it again."
)

// PipelineRequestError is a refused pipeline request. Status is the HTTP status the
// handler answers with, and Message is safe to show to the editor.
type PipelineRequestError struct {
	Status  int
	Message string
}

func (e *PipelineRequestError) Error() string {
	return e.Message
}

func pipelineRequestError(status int, message string) *PipelineRequestError {
	return &PipelineRequestError{Status: status, Message: message}
}

// VideoUploadTicket is what StoryKeep needs to upload a file straight to Bunny over TUS.
type VideoUploadTicket struct {
	ResourceID  string `json:"resourceId"`
	GUID        string `json:"guid"`
	LibraryID   string `json:"libraryId"`
	Expire      int64  `json:"expire"`
	Signature   string `json:"signature"`
	TusEndpoint string `json:"tusEndpoint"`
}

// VideoPipelineService runs the upload, encode and transcribe pipeline of bunny-video
// resources. All state lives in video_pipeline_jobs: requests and webhooks only change
// a job row, and the VideoPipelineWorker does the work by calling ProcessDueJobs.
type VideoPipelineService struct {
	logger            *logging.ChanneledLogger
	bunnyService      *BunnyService
	resourceService   *ResourceService
	transcriptService *AssemblyAITranscriptService
	// recoveryGroup makes requests for the recovery list that arrive together share
	// one listing, so each transcript is read from AssemblyAI once.
	recoveryGroup singleflight.Group
}

// NewVideoPipelineService creates a new video pipeline service instance.
func NewVideoPipelineService(
	logger *logging.ChanneledLogger,
	bunnyService *BunnyService,
	resourceService *ResourceService,
	transcriptService *AssemblyAITranscriptService,
) *VideoPipelineService {
	return &VideoPipelineService{
		logger:            logger,
		bunnyService:      bunnyService,
		resourceService:   resourceService,
		transcriptService: transcriptService,
	}
}

// --- Requests (StoryKeep) ---

// StartUpload creates an empty Bunny video, its bunny-video resource and its job at
// "uploading", and signs the browser's TUS upload. Video bytes never pass through Go.
func (s *VideoPipelineService) StartUpload(tenantCtx *tenant.Context, title string, autoTranscribe bool, webhookBase string) (*VideoUploadTicket, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, pipelineRequestError(http.StatusBadRequest, "A title is required.")
	}
	if _, _, err := libraryCredentials(tenantCtx); err != nil {
		return nil, pipelineRequestError(http.StatusBadRequest, "Bunny is not connected. Connect your Bunny library in Advanced settings.")
	}
	if !hasBunnyVideoSchema(tenantCtx) {
		return nil, pipelineRequestError(http.StatusBadRequest, "Video resources are not set up yet. Open the Transcripts page and complete the setup step first.")
	}
	if autoTranscribe && !tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleAAI) {
		return nil, pipelineRequestError(http.StatusBadRequest, pipelineMsgAAIRequired)
	}
	base, err := ParseWebhookBase(webhookBase)
	if err != nil {
		return nil, pipelineRequestError(http.StatusBadRequest, "Invalid webhookBase: "+err.Error())
	}

	video, err := s.bunnyService.CreateVideo(tenantCtx, title)
	if err != nil {
		return nil, fmt.Errorf("could not create the video in Bunny: %w", err)
	}

	node := s.bunnyService.TransformVideo(video)
	node.OptionsPayload["pipelineStatus"] = BunnyPipelineStatusUploading
	resource, err := s.bunnyService.UpsertVideoResource(tenantCtx, node)
	if err != nil {
		s.discardBunnyVideo(tenantCtx, video.GUID)
		return nil, err
	}

	now := time.Now().UTC()
	job := &videopipeline.Job{
		ID:             security.GenerateULID(),
		ResourceID:     resource.ID,
		BunnyGUID:      video.GUID,
		Stage:          videopipeline.StageUploading,
		AutoTranscribe: autoTranscribe,
		NextRunAt:      now.Add(config.VideoPipelineTick),
		WebhookBase:    base,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := tenantCtx.VideoPipelineRepo().Create(tenantCtx.TenantID, job); err != nil {
		if deleteErr := s.resourceService.Delete(tenantCtx, resource.ID); deleteErr != nil {
			s.logger.System().Error("Failed to remove video resource after a failed upload start", "tenantId", tenantCtx.TenantID, "resourceId", resource.ID, "error", deleteErr)
		}
		s.discardBunnyVideo(tenantCtx, video.GUID)
		return nil, err
	}

	signed, err := s.bunnyService.SignTusUpload(tenantCtx, video.GUID, now.Add(config.BunnyUploadSignatureLifetime))
	if err != nil {
		if cleanupErr := s.cleanupUpload(tenantCtx, job); cleanupErr != nil {
			s.logger.System().Error("Failed to clean up after a failed upload signature", "tenantId", tenantCtx.TenantID, "resourceId", resource.ID, "error", cleanupErr)
		}
		return nil, err
	}

	s.logger.System().Info("Video upload started", "tenantId", tenantCtx.TenantID, "resourceId", resource.ID, "guid", video.GUID, "autoTranscribe", autoTranscribe)
	return &VideoUploadTicket{
		ResourceID:  resource.ID,
		GUID:        signed.GUID,
		LibraryID:   signed.LibraryID,
		Expire:      signed.Expire,
		Signature:   signed.Signature,
		TusEndpoint: signed.TusEndpoint,
	}, nil
}

// CancelUpload cleans up an upload that did not finish: the empty Bunny video, the
// resource and the job. It is refused once the job has left "uploading".
func (s *VideoPipelineService) CancelUpload(tenantCtx *tenant.Context, resourceID string) error {
	resource, err := tenantCtx.ResourceRepo().FindByID(tenantCtx.TenantID, resourceID)
	if err != nil {
		return err
	}
	if resource == nil || !IsBunnyVideoResource(resource) {
		return pipelineRequestError(http.StatusNotFound, "Video not found.")
	}

	job, err := tenantCtx.VideoPipelineRepo().FindByResourceID(tenantCtx.TenantID, resourceID)
	if err != nil {
		return err
	}
	if job == nil || job.Stage != videopipeline.StageUploading {
		return pipelineRequestError(http.StatusConflict, "This video is no longer uploading, so there is nothing to cancel.")
	}

	if err := s.cleanupUpload(tenantCtx, job); err != nil {
		return err
	}
	s.logger.System().Info("Video upload cancelled", "tenantId", tenantCtx.TenantID, "resourceId", resourceID, "guid", job.BunnyGUID)
	return nil
}

// RequestTranscribe is the Transcribe action. What it does depends on the job's stage;
// see the "Transcribe action" table in the plan. It only changes the job row: the
// worker does the work. When AssemblyAI already holds a transcript of the video (see
// transcript_recovery.go) the job starts at "fetching" with it and nothing is submitted.
func (s *VideoPipelineService) RequestTranscribe(tenantCtx *tenant.Context, resourceID, webhookBase string) error {
	resource, err := tenantCtx.ResourceRepo().FindByID(tenantCtx.TenantID, resourceID)
	if err != nil {
		return err
	}
	if resource == nil || !IsBunnyVideoResource(resource) {
		return pipelineRequestError(http.StatusNotFound, "Video not found.")
	}
	if !tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleAAI) {
		return pipelineRequestError(http.StatusBadRequest, pipelineMsgAAIRequired)
	}
	base, err := ParseWebhookBase(webhookBase)
	if err != nil {
		return pipelineRequestError(http.StatusBadRequest, "Invalid webhookBase: "+err.Error())
	}

	// One video has one transcript: later edits point at its word indices.
	existing, err := tenantCtx.TranscriptRepo().FindByResourceID(tenantCtx.TenantID, resourceID)
	if err != nil {
		return err
	}
	if existing != nil {
		return pipelineRequestError(http.StatusConflict, "This video already has a transcript.")
	}

	repo := tenantCtx.VideoPipelineRepo()
	job, err := repo.FindByResourceID(tenantCtx.TenantID, resourceID)
	if err != nil {
		return err
	}
	now := time.Now().UTC()

	// A transcript AssemblyAI already holds for this video is taken from there, and
	// nothing is sent for transcription. A job that is still uploading or encoding has a
	// new video, and a job that failed on a transcript must not be handed the same one
	// again: both go on to a fresh transcription.
	guid, _ := resource.OptionsPayload["guid"].(string)
	recoverable := job == nil || job.Stage == videopipeline.StageEncoded || job.Stage == videopipeline.StageDone ||
		(job.Stage == videopipeline.StageError && job.AAITranscriptID == "")
	if recoverable && guid != "" {
		transcripts, err := s.RecoverableTranscripts(tenantCtx)
		if err != nil {
			// Never fall through to a paid transcription because the look failed.
			return pipelineRequestError(http.StatusBadGateway, "Could not check whether AssemblyAI already has a transcript of this video, so nothing was sent: "+err.Error()+". Try again.")
		}
		if aaiTranscriptID := availableTranscript(transcripts, guid); aaiTranscriptID != "" {
			s.logger.System().Info("Using the transcript AssemblyAI already holds", "tenantId", tenantCtx.TenantID, "resourceId", resourceID, "guid", guid, "aaiTranscriptId", aaiTranscriptID)
			return s.startRecoveredJob(tenantCtx, resourceID, guid, aaiTranscriptID, now)
		}
	}

	if job == nil {
		return s.startImportedJob(tenantCtx, resourceID, resource.OptionsPayload["guid"], base, now)
	}

	switch job.Stage {
	case videopipeline.StageUploading, videopipeline.StageEncoding:
		return repo.RequestAutoTranscribe(tenantCtx.TenantID, job.ID, base, now)

	case videopipeline.StageEncoded:
		job.Stage = videopipeline.StageProbing

	case videopipeline.StageProbing, videopipeline.StageSubmitting, videopipeline.StageTranscribing, videopipeline.StageFetching:
		return pipelineRequestError(http.StatusConflict, "This video is already being transcribed.")

	default:
		// error (or a finished job whose transcript is gone): start over from a fresh
		// look at the video in Bunny.
		job.Stage = videopipeline.StageEncoding
		job.AAITranscriptID = ""
		job.MediaURL = ""
	}

	job.AutoTranscribe = true
	job.Attempts = 0
	job.LastError = ""
	job.WebhookBase = base
	job.NextRunAt = now

	if err := s.resourceService.MergeSystemFields(tenantCtx, resourceID, map[string]any{
		"pipelineStatus": pipelineStatusForStage(job.Stage),
		"pipelineError":  nil,
	}); err != nil {
		return err
	}
	return repo.Update(tenantCtx.TenantID, job)
}

// startImportedJob creates the job of an imported video: at "probing" when a fresh look
// at Bunny shows it finished, otherwise at "encoding".
func (s *VideoPipelineService) startImportedJob(tenantCtx *tenant.Context, resourceID string, guidValue any, webhookBase string, now time.Time) error {
	guid, _ := guidValue.(string)
	if guid == "" {
		return pipelineRequestError(http.StatusBadRequest, "This video has no Bunny id. Remove it and import it again.")
	}

	video, err := s.bunnyService.GetVideo(tenantCtx, guid)
	if err != nil {
		if IsVendorNotFound(err) {
			return pipelineRequestError(http.StatusConflict, pipelineMsgDeleted)
		}
		return fmt.Errorf("could not check this video in Bunny: %w", err)
	}

	stage := videopipeline.StageEncoding
	if EncodeStatusFromVideoStatus(video.Status) == BunnyEncodeStatusFinished {
		stage = videopipeline.StageProbing
	}

	job := &videopipeline.Job{
		ID:             security.GenerateULID(),
		ResourceID:     resourceID,
		BunnyGUID:      guid,
		Stage:          stage,
		AutoTranscribe: true,
		NextRunAt:      now,
		WebhookBase:    webhookBase,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := tenantCtx.VideoPipelineRepo().Create(tenantCtx.TenantID, job); err != nil {
		return err
	}
	return s.resourceService.MergeSystemFields(tenantCtx, resourceID, map[string]any{
		"pipelineStatus": pipelineStatusForStage(stage),
		"pipelineError":  nil,
	})
}

// --- Webhooks (they only record and wake; no vendor is called here) ---

// RecordBunnyEvent records a Bunny webhook event and wakes the video's job. It reports
// false for a redelivered event, which is ignored. A video with no job is recorded and
// nothing else happens: library webhooks fire for every video.
func (s *VideoPipelineService) RecordBunnyEvent(tenantCtx *tenant.Context, event *BunnyWebhookEvent) (bool, error) {
	repo := tenantCtx.VideoPipelineRepo()
	now := time.Now().UTC()

	if event.EventID != "" {
		inserted, err := repo.InsertWebhookEvent(tenantCtx.TenantID, event.EventID, event.VideoGUID, event.Status, now)
		if err != nil {
			return false, err
		}
		if !inserted {
			return false, nil
		}
	}

	if event.VideoGUID != "" {
		if _, err := repo.WakeByBunnyGUID(tenantCtx.TenantID, event.VideoGUID, now); err != nil {
			return true, err
		}
	}
	return true, nil
}

// WakeByAAITranscriptID wakes the job waiting on an AssemblyAI transcript.
func (s *VideoPipelineService) WakeByAAITranscriptID(tenantCtx *tenant.Context, aaiTranscriptID string) (bool, error) {
	if aaiTranscriptID == "" {
		return false, nil
	}
	return tenantCtx.VideoPipelineRepo().WakeByAAITranscriptID(tenantCtx.TenantID, aaiTranscriptID, time.Now().UTC())
}

// --- Worker ---

// WakeRetryingJobs makes every job that is waiting out a backoff due now. The worker
// calls it once after a server start: a restart usually follows a fix, so nothing
// should sit out the rest of a long backoff. The attempts still count, and the batch
// size per pass keeps the retries from flooding a vendor.
func (s *VideoPipelineService) WakeRetryingJobs(tenantCtx *tenant.Context, now time.Time) {
	woken, err := tenantCtx.VideoPipelineRepo().WakeRetrying(tenantCtx.TenantID, now.UTC())
	if err != nil {
		s.logger.System().Error("Failed to wake retrying video pipeline jobs", "tenantId", tenantCtx.TenantID, "error", err)
		return
	}
	if woken > 0 {
		s.logger.System().Info("Retrying video pipeline jobs after server start", "tenantId", tenantCtx.TenantID, "jobs", woken)
	}
}

// ProcessDueJobs runs one pass over a tenant's due jobs and its pipeline clean-up.
// Each job is handled on its own, so one failure never stops the pass.
func (s *VideoPipelineService) ProcessDueJobs(tenantCtx *tenant.Context, now time.Time) {
	now = now.UTC()
	repo := tenantCtx.VideoPipelineRepo()

	jobs, err := repo.FindDue(tenantCtx.TenantID, now, config.VideoPipelineBatchSize)
	if err != nil {
		s.logger.System().Error("Failed to load due video pipeline jobs", "tenantId", tenantCtx.TenantID, "error", err)
		return
	}
	for _, job := range jobs {
		s.processJob(tenantCtx, job, now)
	}

	deleted, err := repo.DeleteWebhookEventsBefore(tenantCtx.TenantID, now.Add(-config.BunnyWebhookEventRetention))
	if err != nil {
		s.logger.System().Error("Failed to delete old Bunny webhook events", "tenantId", tenantCtx.TenantID, "error", err)
	} else if deleted > 0 {
		s.logger.System().Info("Cleaned up old Bunny webhook events", "tenantId", tenantCtx.TenantID, "deletedCount", deleted)
	}
}

func (s *VideoPipelineService) processJob(tenantCtx *tenant.Context, job *videopipeline.Job, now time.Time) {
	defer func() {
		if recovered := recover(); recovered != nil {
			s.logger.System().Error("Video pipeline job panicked", "tenantId", tenantCtx.TenantID, "jobId", job.ID, "stage", job.Stage, "panic", recovered)
		}
	}()

	resource, err := tenantCtx.ResourceRepo().FindByID(tenantCtx.TenantID, job.ResourceID)
	if err != nil {
		s.logger.System().Error("Failed to load the resource of a video pipeline job", "tenantId", tenantCtx.TenantID, "jobId", job.ID, "error", err)
		return
	}
	if resource == nil {
		// The resource is gone: its job has nothing left to do.
		if err := tenantCtx.VideoPipelineRepo().DeleteByResourceID(tenantCtx.TenantID, job.ResourceID); err != nil {
			s.logger.System().Error("Failed to delete an orphaned video pipeline job", "tenantId", tenantCtx.TenantID, "jobId", job.ID, "error", err)
			return
		}
		s.logger.System().Info("Deleted a video pipeline job whose resource is gone", "tenantId", tenantCtx.TenantID, "jobId", job.ID, "resourceId", job.ResourceID)
		return
	}

	for i := 0; i < pipelineMaxStepsPerPass; i++ {
		if !s.step(tenantCtx, job, now) {
			return
		}
	}
}

// step performs the action of the job's current stage. It reports true when the job
// moved to a stage that can run straight away.
func (s *VideoPipelineService) step(tenantCtx *tenant.Context, job *videopipeline.Job, now time.Time) bool {
	switch job.Stage {
	case videopipeline.StageUploading, videopipeline.StageEncoding:
		return s.stepBunny(tenantCtx, job, now)
	case videopipeline.StageProbing:
		return s.stepProbing(tenantCtx, job, now)
	case videopipeline.StageSubmitting:
		return s.stepSubmitting(tenantCtx, job, now)
	case videopipeline.StageTranscribing:
		return s.stepTranscribing(tenantCtx, job, now)
	case videopipeline.StageFetching:
		return s.stepFetching(tenantCtx, job, now)
	}
	return false
}

// stepBunny handles "uploading" and "encoding". Every Bunny transition is decided from
// a fresh GET of the video (VideoModel.status), never from a webhook's Status.
func (s *VideoPipelineService) stepBunny(tenantCtx *tenant.Context, job *videopipeline.Job, now time.Time) bool {
	video, err := s.bunnyService.GetVideo(tenantCtx, job.BunnyGUID)
	if err != nil {
		if IsVendorNotFound(err) {
			return s.fail(tenantCtx, job, now, pipelineMsgDeleted, BunnyEncodeStatusError)
		}
		return s.failure(tenantCtx, job, now, err, "check on this video in Bunny")
	}

	switch EncodeStatusFromVideoStatus(video.Status) {
	case BunnyEncodeStatusUploading:
		if job.Stage == videopipeline.StageEncoding {
			// Not an upload from here (those are at "uploading"): Bunny has no file.
			return s.fail(tenantCtx, job, now, pipelineMsgNoFile, BunnyEncodeStatusUploading)
		}
		if now.After(job.CreatedAt.Add(config.BunnyUploadSignatureLifetime)) {
			// The upload signature has expired, so this upload can never finish.
			if err := s.cleanupUpload(tenantCtx, job); err != nil {
				return s.failure(tenantCtx, job, now, err, "clean up an upload that was never finished")
			}
			s.logger.System().Info("Cleaned up an abandoned video upload", "tenantId", tenantCtx.TenantID, "resourceId", job.ResourceID, "guid", job.BunnyGUID)
			return false
		}
		return s.wait(tenantCtx, job, now)

	case BunnyEncodeStatusProcessing:
		if job.Stage == videopipeline.StageEncoding {
			return s.wait(tenantCtx, job, now)
		}
		return s.advance(tenantCtx, job, now, videopipeline.StageEncoding, config.VideoPipelineTick, BunnyEncodeStatusProcessing, nil)

	case BunnyEncodeStatusFinished:
		// Keep the resource in step with Bunny now that the video is complete.
		refreshed := s.bunnyService.TransformVideo(video).OptionsPayload
		extra := map[string]any{
			"bunnyData":     refreshed["bunnyData"],
			"lengthSeconds": refreshed["lengthSeconds"],
		}
		if thumbnailURL, ok := refreshed["thumbnailUrl"]; ok {
			extra["thumbnailUrl"] = thumbnailURL
		}

		// A Transcribe request may have arrived during this pass: read what it asked for.
		if fresh, err := tenantCtx.VideoPipelineRepo().FindByResourceID(tenantCtx.TenantID, job.ResourceID); err == nil && fresh != nil {
			job.AutoTranscribe = fresh.AutoTranscribe
			job.WebhookBase = fresh.WebhookBase
		}
		if job.AutoTranscribe {
			return s.advance(tenantCtx, job, now, videopipeline.StageProbing, 0, BunnyEncodeStatusFinished, extra)
		}
		return s.advance(tenantCtx, job, now, videopipeline.StageEncoded, 0, BunnyEncodeStatusFinished, extra)

	default:
		return s.fail(tenantCtx, job, now, pipelineMsgEncodeFail, BunnyEncodeStatusError)
	}
}

// stepProbing chooses the media file AssemblyAI will fetch. Nothing fetchable is a
// temporary failure, because the MP4 files can appear after encoding finishes.
func (s *VideoPipelineService) stepProbing(tenantCtx *tenant.Context, job *videopipeline.Job, now time.Time) bool {
	if !tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleAAI) {
		return s.fail(tenantCtx, job, now, pipelineMsgAAIRequired, "")
	}

	mediaURL, err := s.bunnyService.ResolveMediaURL(tenantCtx, job.BunnyGUID)
	if err != nil {
		return s.failure(tenantCtx, job, now, err, "find a file to transcribe")
	}

	job.MediaURL = mediaURL
	return s.advance(tenantCtx, job, now, videopipeline.StageSubmitting, 0, BunnyEncodeStatusFinished, nil)
}

// stepSubmitting sends the media URL to AssemblyAI. The webhook fields are left out
// when the tenant has no webhook secret or the job has no webhook base; polling then
// finishes the job.
func (s *VideoPipelineService) stepSubmitting(tenantCtx *tenant.Context, job *videopipeline.Job, now time.Time) bool {
	if !tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleAAI) {
		return s.fail(tenantCtx, job, now, pipelineMsgAAIRequired, "")
	}

	webhookURL := ""
	webhookSecret := tenantCtx.Config.AAIWebhookSecret
	if webhookSecret != "" && job.WebhookBase != "" {
		webhookURL = AAIWebhookURL(job.WebhookBase, tenantCtx.TenantID)
	}

	aaiTranscriptID, err := s.transcriptService.Submit(tenantCtx, job.MediaURL, webhookURL, webhookSecret)
	if err != nil {
		return s.failure(tenantCtx, job, now, err, "submit this video for transcription")
	}

	job.AAITranscriptID = aaiTranscriptID
	return s.advance(tenantCtx, job, now, videopipeline.StageTranscribing, config.VideoPipelineTick, BunnyEncodeStatusFinished, nil)
}

// stepTranscribing polls AssemblyAI. Its webhook only makes this run sooner.
func (s *VideoPipelineService) stepTranscribing(tenantCtx *tenant.Context, job *videopipeline.Job, now time.Time) bool {
	if !tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleAAI) {
		return s.fail(tenantCtx, job, now, pipelineMsgAAIRequired, "")
	}

	result, err := s.transcriptService.Get(tenantCtx, job.AAITranscriptID)
	if err != nil {
		if IsVendorNotFound(err) {
			return s.fail(tenantCtx, job, now, pipelineMsgExpired, "")
		}
		return s.failure(tenantCtx, job, now, err, "check on the transcript")
	}

	switch result.Status {
	case AAIStatusCompleted:
		return s.advance(tenantCtx, job, now, videopipeline.StageFetching, 0, BunnyEncodeStatusFinished, nil)
	case AAIStatusError:
		message := "AssemblyAI could not transcribe this video."
		if detail := truncateVendorDetail(result.Error); detail != "" {
			message += " AssemblyAI said: " + detail
		}
		message += " Check that the video plays and has clear speech, then click Transcribe to try again."
		return s.fail(tenantCtx, job, now, message, "")
	default:
		return s.wait(tenantCtx, job, now)
	}
}

// stepFetching stores the finished transcript. The order is: commit the transcript,
// then update the resource, then finish the job. Replaying it repairs a crash between
// any two of those, and writes the same rows under the same transcript id.
func (s *VideoPipelineService) stepFetching(tenantCtx *tenant.Context, job *videopipeline.Job, now time.Time) bool {
	if !tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleAAI) {
		return s.fail(tenantCtx, job, now, pipelineMsgAAIRequired, "")
	}

	// Everything is fetched and built in memory before the transaction starts.
	result, err := s.transcriptService.Get(tenantCtx, job.AAITranscriptID)
	if err == nil && result.Status != AAIStatusCompleted {
		err = fmt.Errorf("the transcript is not complete at AssemblyAI (status %q)", result.Status)
	}
	var sentences, paragraphs []AAISegment
	if err == nil {
		sentences, err = s.transcriptService.GetSentences(tenantCtx, job.AAITranscriptID)
	}
	if err == nil {
		paragraphs, err = s.transcriptService.GetParagraphs(tenantCtx, job.AAITranscriptID)
	}
	if err != nil {
		if IsVendorNotFound(err) {
			return s.fail(tenantCtx, job, now, pipelineMsgExpired, "")
		}
		return s.failure(tenantCtx, job, now, err, "fetch the transcript")
	}

	normalized, err := s.transcriptService.Normalize(result, sentences, paragraphs)
	if err != nil {
		switch {
		case errors.Is(err, ErrTranscriptEmpty):
			return s.fail(tenantCtx, job, now, pipelineMsgNoSpeech, "")
		case errors.Is(err, ErrTranscriptMisaligned):
			s.logger.System().Error("AssemblyAI transcript is misaligned", "tenantId", tenantCtx.TenantID, "jobId", job.ID, "aaiTranscriptId", job.AAITranscriptID, "error", err)
			return s.fail(tenantCtx, job, now, pipelineMsgMisaligned, "")
		}
		return s.failure(tenantCtx, job, now, err, "read the transcript")
	}
	normalized.Transcript.ResourceID = job.ResourceID
	normalized.Transcript.BunnyGUID = job.BunnyGUID

	transcriptID, err := tenantCtx.TranscriptRepo().Store(tenantCtx.TenantID, normalized.Transcript, normalized.Chunks)
	if err != nil {
		return s.failure(tenantCtx, job, now, err, "save the transcript")
	}

	s.logger.System().Info("Video transcript stored", "tenantId", tenantCtx.TenantID, "resourceId", job.ResourceID, "transcriptId", transcriptID, "words", normalized.Transcript.WordCount)
	return s.advance(tenantCtx, job, now, videopipeline.StageDone, 0, BunnyEncodeStatusFinished, map[string]any{"transcriptId": transcriptID})
}

// --- Job transitions ---

// pipelineStatusForStage maps a job stage to the pipelineStatus shown on the resource.
// The four transcription stages all show as "transcribing".
func pipelineStatusForStage(stage string) string {
	switch stage {
	case videopipeline.StageUploading:
		return BunnyPipelineStatusUploading
	case videopipeline.StageEncoding:
		return BunnyPipelineStatusEncoding
	case videopipeline.StageEncoded:
		return BunnyPipelineStatusEncoded
	case videopipeline.StageProbing, videopipeline.StageSubmitting, videopipeline.StageTranscribing, videopipeline.StageFetching:
		return BunnyPipelineStatusTranscribing
	case videopipeline.StageDone:
		return BunnyPipelineStatusReady
	default:
		return BunnyPipelineStatusError
	}
}

// pipelineBackoffDelay is the delay after the given number of temporary failures:
// base × 2^(attempts−1), capped.
func pipelineBackoffDelay(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	delay := config.VideoPipelineBackoffBase
	for i := 1; i < attempts; i++ {
		delay *= 2
		if delay >= config.VideoPipelineBackoffCap {
			return config.VideoPipelineBackoffCap
		}
	}
	if delay > config.VideoPipelineBackoffCap {
		return config.VideoPipelineBackoffCap
	}
	return delay
}

// applyWaiting schedules the next poll of a job that is waiting on a vendor. Waiting is
// not failing: attempts are left alone.
func applyWaiting(job *videopipeline.Job, now time.Time) {
	job.NextRunAt = now.Add(config.VideoPipelineTick)
}

// applyTemporaryFailure counts one temporary failure and schedules the retry. It
// reports true when the attempts have run out.
func applyTemporaryFailure(job *videopipeline.Job, now time.Time, err error) bool {
	job.Attempts++
	job.LastError = err.Error()
	if job.Attempts >= config.VideoPipelineMaxAttempts {
		return true
	}
	job.NextRunAt = now.Add(pipelineBackoffDelay(job.Attempts))
	return false
}

// isPermanentPipelineFailure reports whether a retry cannot help.
func isPermanentPipelineFailure(err error) bool {
	return IsPermanentVendorError(err)
}

// pipelineFailureMessage words a failure for the editor: what happened, what to do
// next, and the vendor's own explanation when there is one.
func pipelineFailureMessage(err error, action string, exhausted bool) string {
	if errors.Is(err, ErrNoFetchableMedia) {
		// The error carries what Bunny answered for the files, e.g. "(Bunny answered 403)".
		if detail := strings.TrimSpace(strings.TrimPrefix(err.Error(), ErrNoFetchableMedia.Error())); detail != "" {
			return pipelineMsgNoMedia + " " + detail + "."
		}
		return pipelineMsgNoMedia
	}

	var vendorErr *VendorError
	if errors.As(err, &vendorErr) {
		if IsVendorKeyRejected(err) {
			if vendorErr.Vendor == VendorAssemblyAI {
				return "AssemblyAI rejected the API key. Check the AssemblyAI API key in Advanced settings, then click Transcribe."
			}
			return "Bunny rejected the library's API key. Reconnect your Bunny library in Advanced settings, then click Transcribe."
		}
		if !exhausted {
			message := fmt.Sprintf("%s did not accept the request to %s.", vendorErr.Vendor, action)
			if vendorErr.Detail != "" {
				message += fmt.Sprintf(" %s said: %s", vendorErr.Vendor, vendorErr.Detail)
			}
			return message + " Click Transcribe to try again."
		}
	}

	message := fmt.Sprintf("Could not %s after several tries.", action)
	if detail := truncateVendorDetail(err.Error()); detail != "" {
		message += " Last problem: " + detail + "."
	}
	return message + " Click Transcribe to try again."
}

// pipelineRetryMessage tells the editor why a video is still waiting while a step is
// being retried.
func pipelineRetryMessage(err error, action string, attempts int, now, nextRunAt time.Time) string {
	minutes := int(nextRunAt.Sub(now).Round(time.Minute) / time.Minute)
	if minutes < 1 {
		minutes = 1
	}
	return fmt.Sprintf(
		"Still trying to %s (try %d of %d did not work: %s). Trying again in about %d min.",
		action, attempts, config.VideoPipelineMaxAttempts, truncateVendorDetail(err.Error()), minutes,
	)
}

// statusFields are the resource fields every transition writes.
func statusFields(job *videopipeline.Job, encodeStatus, pipelineError string) map[string]any {
	fields := map[string]any{
		"pipelineStatus": pipelineStatusForStage(job.Stage),
		"pipelineError":  nil,
		"mediaUrl":       nil,
	}
	if pipelineError != "" {
		fields["pipelineError"] = pipelineError
	}
	if job.MediaURL != "" {
		fields["mediaUrl"] = job.MediaURL
	}
	if encodeStatus != "" {
		fields["encodeStatus"] = encodeStatus
	}
	return fields
}

// advance moves the job to a new stage, due after the given delay: the resource is
// updated first, then the job, so a crash in between is repaired by replaying the
// stage. It reports true when the new stage can run in this pass.
func (s *VideoPipelineService) advance(tenantCtx *tenant.Context, job *videopipeline.Job, now time.Time, stage string, delay time.Duration, encodeStatus string, extra map[string]any) bool {
	job.Stage = stage
	job.Attempts = 0
	job.LastError = ""
	job.NextRunAt = now.Add(delay)

	fields := statusFields(job, encodeStatus, "")
	for key, value := range extra {
		fields[key] = value
	}
	if !s.save(tenantCtx, job, fields) {
		return false
	}

	switch stage {
	case videopipeline.StageEncoded, videopipeline.StageDone, videopipeline.StageError:
		return false
	}
	return delay <= 0
}

// wait schedules the next poll and leaves attempts alone.
func (s *VideoPipelineService) wait(tenantCtx *tenant.Context, job *videopipeline.Job, now time.Time) bool {
	applyWaiting(job, now)
	s.save(tenantCtx, job, nil)
	return false
}

// failure handles a failed step: a permanent failure errors the job at once, a
// temporary one backs off until the attempts run out.
func (s *VideoPipelineService) failure(tenantCtx *tenant.Context, job *videopipeline.Job, now time.Time, err error, action string) bool {
	if isPermanentPipelineFailure(err) {
		s.logger.System().Warn("Video pipeline step failed permanently", "tenantId", tenantCtx.TenantID, "jobId", job.ID, "stage", job.Stage, "error", err)
		return s.fail(tenantCtx, job, now, pipelineFailureMessage(err, action, false), "")
	}

	stage := job.Stage
	if applyTemporaryFailure(job, now, err) {
		s.logger.System().Warn("Video pipeline step ran out of attempts", "tenantId", tenantCtx.TenantID, "jobId", job.ID, "stage", stage, "attempts", job.Attempts, "error", err)
		return s.fail(tenantCtx, job, now, pipelineFailureMessage(err, action, true), "")
	}

	s.logger.System().Warn("Video pipeline step failed, will retry", "tenantId", tenantCtx.TenantID, "jobId", job.ID, "resourceId", job.ResourceID, "guid", job.BunnyGUID, "stage", stage, "attempts", job.Attempts, "nextRunAt", job.NextRunAt, "error", err)
	// The editor sees why the video is still waiting; the next stage change clears it.
	s.save(tenantCtx, job, map[string]any{
		"pipelineError": pipelineRetryMessage(err, action, job.Attempts, now, job.NextRunAt),
	})
	return false
}

// fail moves the job to "error" with a message for the editor.
func (s *VideoPipelineService) fail(tenantCtx *tenant.Context, job *videopipeline.Job, now time.Time, message, encodeStatus string) bool {
	job.Stage = videopipeline.StageError
	job.LastError = message
	job.NextRunAt = now
	s.save(tenantCtx, job, statusFields(job, encodeStatus, message))
	return false
}

// save writes the resource fields (when given), then the job's progress.
func (s *VideoPipelineService) save(tenantCtx *tenant.Context, job *videopipeline.Job, fields map[string]any) bool {
	if len(fields) > 0 {
		if err := s.resourceService.MergeSystemFields(tenantCtx, job.ResourceID, fields); err != nil {
			s.logger.System().Error("Failed to update a video resource from the pipeline", "tenantId", tenantCtx.TenantID, "jobId", job.ID, "resourceId", job.ResourceID, "error", err)
			return false
		}
	}
	if err := tenantCtx.VideoPipelineRepo().UpdateProgress(tenantCtx.TenantID, job); err != nil {
		s.logger.System().Error("Failed to save video pipeline job progress", "tenantId", tenantCtx.TenantID, "jobId", job.ID, "error", err)
		return false
	}
	return true
}

// --- Clean-up ---

// cleanupUpload removes an upload that cannot finish: the empty Bunny video this
// upload created, then the resource, whose delete hook removes the job.
func (s *VideoPipelineService) cleanupUpload(tenantCtx *tenant.Context, job *videopipeline.Job) error {
	if err := s.bunnyService.DeleteVideo(tenantCtx, job.BunnyGUID); err != nil {
		return fmt.Errorf("could not remove the unfinished video from Bunny: %w", err)
	}
	if err := s.resourceService.Delete(tenantCtx, job.ResourceID); err != nil {
		return err
	}
	return nil
}

func (s *VideoPipelineService) discardBunnyVideo(tenantCtx *tenant.Context, guid string) {
	if err := s.bunnyService.DeleteVideo(tenantCtx, guid); err != nil {
		s.logger.System().Error("Failed to remove an unused Bunny video", "tenantId", tenantCtx.TenantID, "guid", guid, "error", err)
	}
}

// hasBunnyVideoSchema reports whether the tenant's knownResources defines bunny-video.
func hasBunnyVideoSchema(tenantCtx *tenant.Context) bool {
	if tenantCtx.Config == nil || tenantCtx.Config.BrandConfig == nil || tenantCtx.Config.BrandConfig.KnownResources == nil {
		return false
	}
	_, ok := (*tenantCtx.Config.BrandConfig.KnownResources)[BunnyVideoCategory]
	return ok
}
