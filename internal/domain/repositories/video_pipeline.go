// Package repositories defines repository interfaces for domain entities.
package repositories

import (
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/videopipeline"
)

// VideoPipelineRepository defines persistence operations for video pipeline jobs and
// the Bunny webhook event log.
type VideoPipelineRepository interface {
	Create(tenantID string, job *videopipeline.Job) error
	FindByResourceID(tenantID, resourceID string) (*videopipeline.Job, error)
	FindByBunnyGUID(tenantID, guid string) (*videopipeline.Job, error)
	// FindDue returns the jobs the worker must look at: every stage except encoded,
	// done and error, with next_run_at at or before now.
	FindDue(tenantID string, now time.Time, limit int) ([]*videopipeline.Job, error)
	// Update writes every column of the job. It is for requests on a job the worker is
	// not driving (encoded or error).
	Update(tenantID string, job *videopipeline.Job) error
	// UpdateProgress writes only the columns the worker owns, so a request that arrives
	// during a pass (auto_transcribe, webhook_base) is never overwritten.
	UpdateProgress(tenantID string, job *videopipeline.Job) error
	// RequestAutoTranscribe turns auto_transcribe on for a job that is still uploading
	// or encoding, stores the new webhook base and makes the job due now.
	RequestAutoTranscribe(tenantID, id, webhookBase string, now time.Time) error
	// WakeByBunnyGUID and WakeByAAITranscriptID make a due-able job run on the next pass.
	// They report whether a job was woken.
	WakeByBunnyGUID(tenantID, guid string, now time.Time) (bool, error)
	WakeByAAITranscriptID(tenantID, aaiTranscriptID string, now time.Time) (bool, error)
	// WakeRetrying makes every job that is waiting out a backoff due now. It is used
	// once after a server start, and returns how many jobs it woke.
	WakeRetrying(tenantID string, now time.Time) (int, error)
	DeleteByResourceID(tenantID, resourceID string) error

	// InsertWebhookEvent records a Bunny webhook EventId. It reports false when the
	// event was already recorded (a redelivery).
	InsertWebhookEvent(tenantID, eventID, videoGUID string, status int, receivedAt time.Time) (bool, error)
	DeleteWebhookEventsBefore(tenantID string, boundary time.Time) (int, error)
}
