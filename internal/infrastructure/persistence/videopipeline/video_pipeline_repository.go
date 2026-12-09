// Package videopipeline provides the SQLite implementation for video pipeline job persistence.
package videopipeline

import (
	"database/sql"
	"fmt"
	"time"

	entity "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/videopipeline"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
)

const jobColumns = `id, resource_id, bunny_guid, stage, auto_transcribe, attempts, next_run_at, aai_transcript_id, media_url, webhook_base, last_error, created_at, updated_at`

// Stages the worker never picks up: a job in one of them waits for a request.
const restingStages = `'encoded','done','error'`

// SQLVideoPipelineRepository implements the video pipeline repository interface using SQLite.
//
// Every time is bound as UTC: next_run_at comparisons are string comparisons on both drivers.
type SQLVideoPipelineRepository struct {
	db     *sql.DB
	logger *logging.ChanneledLogger
}

// NewVideoPipelineRepository creates a new SQLite-backed video pipeline repository.
func NewVideoPipelineRepository(db *sql.DB, logger *logging.ChanneledLogger) *SQLVideoPipelineRepository {
	return &SQLVideoPipelineRepository{
		db:     db,
		logger: logger,
	}
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanJob(row rowScanner) (*entity.Job, error) {
	var j entity.Job
	var autoTranscribe int
	var aaiTranscriptID, mediaURL, webhookBase, lastError sql.NullString

	if err := row.Scan(
		&j.ID,
		&j.ResourceID,
		&j.BunnyGUID,
		&j.Stage,
		&autoTranscribe,
		&j.Attempts,
		&j.NextRunAt,
		&aaiTranscriptID,
		&mediaURL,
		&webhookBase,
		&lastError,
		&j.CreatedAt,
		&j.UpdatedAt,
	); err != nil {
		return nil, err
	}

	j.AutoTranscribe = autoTranscribe == 1
	j.AAITranscriptID = aaiTranscriptID.String
	j.MediaURL = mediaURL.String
	j.WebhookBase = webhookBase.String
	j.LastError = lastError.String
	return &j, nil
}

// nullable stores an empty string as NULL.
func nullable(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func boolToSQLiteInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// Create inserts a new job.
func (r *SQLVideoPipelineRepository) Create(tenantID string, job *entity.Job) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `
		INSERT INTO video_pipeline_jobs (` + jobColumns + `)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

	if _, err := r.db.ExecContext(ctx,
		query,
		job.ID,
		job.ResourceID,
		job.BunnyGUID,
		job.Stage,
		boolToSQLiteInt(job.AutoTranscribe),
		job.Attempts,
		job.NextRunAt.UTC(),
		nullable(job.AAITranscriptID),
		nullable(job.MediaURL),
		nullable(job.WebhookBase),
		nullable(job.LastError),
		job.CreatedAt.UTC(),
		job.UpdatedAt.UTC(),
	); err != nil {
		return fmt.Errorf("failed to create video pipeline job: %w", err)
	}
	return nil
}

func (r *SQLVideoPipelineRepository) findOne(where string, arg any) (*entity.Job, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `SELECT ` + jobColumns + ` FROM video_pipeline_jobs WHERE ` + where
	job, err := scanJob(r.db.QueryRowContext(ctx, query, arg))
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to find video pipeline job: %w", err)
	}
	return job, nil
}

// FindByResourceID retrieves the job of a bunny-video resource.
func (r *SQLVideoPipelineRepository) FindByResourceID(tenantID, resourceID string) (*entity.Job, error) {
	return r.findOne(`resource_id = ?`, resourceID)
}

// FindByBunnyGUID retrieves the job of a Bunny video.
func (r *SQLVideoPipelineRepository) FindByBunnyGUID(tenantID, guid string) (*entity.Job, error) {
	return r.findOne(`bunny_guid = ?`, guid)
}

// FindDue lists the jobs the worker must look at now, oldest due first.
func (r *SQLVideoPipelineRepository) FindDue(tenantID string, now time.Time, limit int) ([]*entity.Job, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `
		SELECT ` + jobColumns + `
		FROM video_pipeline_jobs
		WHERE stage NOT IN (` + restingStages + `) AND next_run_at <= ?
		ORDER BY next_run_at ASC
		LIMIT ?`

	rows, err := r.db.QueryContext(ctx, query, now.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("failed to query due video pipeline jobs: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			r.logger.System().Warn("Failed to close rows", "error", closeErr)
		}
	}()

	var jobs []*entity.Job
	for rows.Next() {
		job, err := scanJob(rows)
		if err != nil {
			return nil, fmt.Errorf("failed to scan video pipeline job: %w", err)
		}
		jobs = append(jobs, job)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("row iteration error in due video pipeline jobs: %w", err)
	}
	return jobs, nil
}

// Update writes every column of the job.
func (r *SQLVideoPipelineRepository) Update(tenantID string, job *entity.Job) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `
		UPDATE video_pipeline_jobs
		SET stage = ?, auto_transcribe = ?, attempts = ?, next_run_at = ?, aai_transcript_id = ?,
		    media_url = ?, webhook_base = ?, last_error = ?, updated_at = ?
		WHERE id = ?`

	if _, err := r.db.ExecContext(ctx,
		query,
		job.Stage,
		boolToSQLiteInt(job.AutoTranscribe),
		job.Attempts,
		job.NextRunAt.UTC(),
		nullable(job.AAITranscriptID),
		nullable(job.MediaURL),
		nullable(job.WebhookBase),
		nullable(job.LastError),
		time.Now().UTC(),
		job.ID,
	); err != nil {
		return fmt.Errorf("failed to update video pipeline job: %w", err)
	}
	return nil
}

// UpdateProgress writes the columns the worker owns.
func (r *SQLVideoPipelineRepository) UpdateProgress(tenantID string, job *entity.Job) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `
		UPDATE video_pipeline_jobs
		SET stage = ?, attempts = ?, next_run_at = ?, aai_transcript_id = ?, media_url = ?,
		    last_error = ?, updated_at = ?
		WHERE id = ?`

	if _, err := r.db.ExecContext(ctx,
		query,
		job.Stage,
		job.Attempts,
		job.NextRunAt.UTC(),
		nullable(job.AAITranscriptID),
		nullable(job.MediaURL),
		nullable(job.LastError),
		time.Now().UTC(),
		job.ID,
	); err != nil {
		return fmt.Errorf("failed to update video pipeline job progress: %w", err)
	}
	return nil
}

// RequestAutoTranscribe turns auto_transcribe on for a job that is uploading or encoding.
func (r *SQLVideoPipelineRepository) RequestAutoTranscribe(tenantID, id, webhookBase string, now time.Time) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `
		UPDATE video_pipeline_jobs
		SET auto_transcribe = 1, webhook_base = ?, next_run_at = ?, updated_at = ?
		WHERE id = ?`

	if _, err := r.db.ExecContext(ctx, query, nullable(webhookBase), now.UTC(), now.UTC(), id); err != nil {
		return fmt.Errorf("failed to request transcription on video pipeline job: %w", err)
	}
	return nil
}

func (r *SQLVideoPipelineRepository) wake(where string, arg any, now time.Time) (bool, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `
		UPDATE video_pipeline_jobs
		SET next_run_at = ?
		WHERE ` + where + ` AND stage NOT IN (` + restingStages + `)`

	res, err := r.db.ExecContext(ctx, query, now.UTC(), arg)
	if err != nil {
		return false, fmt.Errorf("failed to wake video pipeline job: %w", err)
	}
	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to get rows affected: %w", err)
	}
	return rowsAffected > 0, nil
}

// WakeByBunnyGUID makes the job of a Bunny video due now.
func (r *SQLVideoPipelineRepository) WakeByBunnyGUID(tenantID, guid string, now time.Time) (bool, error) {
	return r.wake(`bunny_guid = ?`, guid, now)
}

// WakeByAAITranscriptID makes the job waiting on an AssemblyAI transcript due now.
func (r *SQLVideoPipelineRepository) WakeByAAITranscriptID(tenantID, aaiTranscriptID string, now time.Time) (bool, error) {
	return r.wake(`aai_transcript_id = ?`, aaiTranscriptID, now)
}

// WakeRetrying makes every job that is waiting out a backoff due now.
func (r *SQLVideoPipelineRepository) WakeRetrying(tenantID string, now time.Time) (int, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `
		UPDATE video_pipeline_jobs
		SET next_run_at = ?
		WHERE attempts > 0 AND next_run_at > ? AND stage NOT IN (` + restingStages + `)`

	res, err := r.db.ExecContext(ctx, query, now.UTC(), now.UTC())
	if err != nil {
		return 0, fmt.Errorf("failed to wake retrying video pipeline jobs: %w", err)
	}
	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("failed to get rows affected: %w", err)
	}
	return int(rowsAffected), nil
}

// DeleteByResourceID removes the job of a resource, if it has one.
func (r *SQLVideoPipelineRepository) DeleteByResourceID(tenantID, resourceID string) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	if _, err := r.db.ExecContext(ctx, `DELETE FROM video_pipeline_jobs WHERE resource_id = ?`, resourceID); err != nil {
		return fmt.Errorf("failed to delete video pipeline job: %w", err)
	}
	return nil
}

// InsertWebhookEvent records a Bunny webhook EventId once.
func (r *SQLVideoPipelineRepository) InsertWebhookEvent(tenantID, eventID, videoGUID string, status int, receivedAt time.Time) (bool, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `
		INSERT INTO bunny_webhook_events (event_id, video_guid, status, received_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(event_id) DO NOTHING`

	res, err := r.db.ExecContext(ctx, query, eventID, videoGUID, status, receivedAt.UTC())
	if err != nil {
		return false, fmt.Errorf("failed to record bunny webhook event: %w", err)
	}
	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to get rows affected: %w", err)
	}
	return rowsAffected > 0, nil
}

// DeleteWebhookEventsBefore removes recorded webhook events older than the boundary.
func (r *SQLVideoPipelineRepository) DeleteWebhookEventsBefore(tenantID string, boundary time.Time) (int, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	res, err := r.db.ExecContext(ctx, `DELETE FROM bunny_webhook_events WHERE received_at <= ?`, boundary.UTC())
	if err != nil {
		return 0, fmt.Errorf("failed to delete old bunny webhook events: %w", err)
	}
	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("failed to get rows affected: %w", err)
	}
	return int(rowsAffected), nil
}
