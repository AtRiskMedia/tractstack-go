//go:build fts5

package videopipeline

import (
	"database/sql"
	"log/slog"
	"testing"
	"time"

	entity "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/videopipeline"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	_ "github.com/mattn/go-sqlite3"
)

const testTenant = "test-tenant"

func setupVideoPipelineRepo(t *testing.T) (*SQLVideoPipelineRepository, *sql.DB) {
	t.Helper()

	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	// One connection, so every query sees the same in-memory database.
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	if err := database.NewTableCreator().CreateSchema(t.Context(), db); err != nil {
		t.Fatalf("schema creation failed: %v", err)
	}

	logger, err := logging.NewChanneledLogger(&logging.LoggerConfig{
		OutputToFile:    false,
		OutputToConsole: false,
		DefaultLevel:    slog.LevelError,
		ChannelLevels:   make(map[logging.Channel]slog.Level),
		TimestampFormat: time.RFC3339,
	})
	if err != nil {
		t.Fatal(err)
	}
	return NewVideoPipelineRepository(db, logger), db
}

func testJob(id, stage string, nextRunAt time.Time) *entity.Job {
	return &entity.Job{
		ID:         id,
		ResourceID: "resource-" + id,
		BunnyGUID:  "guid-" + id,
		Stage:      stage,
		NextRunAt:  nextRunAt,
		CreatedAt:  nextRunAt,
		UpdatedAt:  nextRunAt,
	}
}

// A redelivered Bunny webhook EventId is recorded once and reported as a duplicate.
func TestInsertWebhookEventDedupes(t *testing.T) {
	repo, db := setupVideoPipelineRepo(t)
	now := time.Now().UTC()

	inserted, err := repo.InsertWebhookEvent(testTenant, "event-1", "guid-1", 3, now)
	if err != nil || !inserted {
		t.Fatalf("first insert: inserted=%v err=%v", inserted, err)
	}
	inserted, err = repo.InsertWebhookEvent(testTenant, "event-1", "guid-1", 3, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if inserted {
		t.Fatal("a redelivered event must be reported as a duplicate")
	}

	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM bunny_webhook_events`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("expected one event row, got %d", count)
	}
}

func TestDeleteWebhookEventsBefore(t *testing.T) {
	repo, _ := setupVideoPipelineRepo(t)
	now := time.Now().UTC()

	if _, err := repo.InsertWebhookEvent(testTenant, "old", "guid-1", 3, now.Add(-8*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.InsertWebhookEvent(testTenant, "new", "guid-1", 3, now); err != nil {
		t.Fatal(err)
	}

	deleted, err := repo.DeleteWebhookEventsBefore(testTenant, now.Add(-7*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 1 {
		t.Fatalf("expected 1 old event deleted, got %d", deleted)
	}
}

// Only jobs in a working stage whose next_run_at has passed are due.
func TestFindDue(t *testing.T) {
	repo, _ := setupVideoPipelineRepo(t)
	now := time.Now().UTC()
	past := now.Add(-time.Minute)
	future := now.Add(time.Minute)

	for _, job := range []*entity.Job{
		testJob("due", entity.StageEncoding, past),
		testJob("later", entity.StageTranscribing, future),
		testJob("encoded", entity.StageEncoded, past),
		testJob("done", entity.StageDone, past),
		testJob("error", entity.StageError, past),
	} {
		if err := repo.Create(testTenant, job); err != nil {
			t.Fatal(err)
		}
	}

	due, err := repo.FindDue(testTenant, now, 25)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0].ID != "due" {
		t.Fatalf("expected only the due job, got %d jobs", len(due))
	}
	if due[0].NextRunAt.IsZero() || due[0].CreatedAt.IsZero() {
		t.Fatalf("times did not read back: %+v", due[0])
	}
}

// A wake makes a working job due now, and never touches a resting one.
func TestWake(t *testing.T) {
	repo, _ := setupVideoPipelineRepo(t)
	now := time.Now().UTC()
	future := now.Add(time.Hour)

	working := testJob("working", entity.StageTranscribing, future)
	working.AAITranscriptID = "aai-1"
	resting := testJob("resting", entity.StageEncoded, future)
	for _, job := range []*entity.Job{working, resting} {
		if err := repo.Create(testTenant, job); err != nil {
			t.Fatal(err)
		}
	}

	woken, err := repo.WakeByAAITranscriptID(testTenant, "aai-1", now)
	if err != nil || !woken {
		t.Fatalf("expected the working job to wake: woken=%v err=%v", woken, err)
	}
	woken, err = repo.WakeByBunnyGUID(testTenant, "guid-resting", now)
	if err != nil || woken {
		t.Fatalf("a resting job must not wake: woken=%v err=%v", woken, err)
	}
	woken, err = repo.WakeByBunnyGUID(testTenant, "guid-unknown", now)
	if err != nil || woken {
		t.Fatalf("an unknown video must not wake anything: woken=%v err=%v", woken, err)
	}

	due, err := repo.FindDue(testTenant, now, 25)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0].ID != "working" {
		t.Fatalf("expected the woken job to be due, got %d jobs", len(due))
	}
}

// After a server start, jobs waiting out a backoff run at once; waiting polls and
// resting jobs are left alone.
func TestWakeRetrying(t *testing.T) {
	repo, _ := setupVideoPipelineRepo(t)
	now := time.Now().UTC()
	future := now.Add(30 * time.Minute)

	retrying := testJob("retrying", entity.StageProbing, future)
	retrying.Attempts = 6
	polling := testJob("polling", entity.StageTranscribing, future)
	failed := testJob("failed", entity.StageError, future)
	failed.Attempts = 8
	for _, job := range []*entity.Job{retrying, polling, failed} {
		if err := repo.Create(testTenant, job); err != nil {
			t.Fatal(err)
		}
	}

	woken, err := repo.WakeRetrying(testTenant, now)
	if err != nil {
		t.Fatal(err)
	}
	if woken != 1 {
		t.Fatalf("expected 1 retrying job woken, got %d", woken)
	}

	due, err := repo.FindDue(testTenant, now, 25)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0].ID != "retrying" || due[0].Attempts != 6 {
		t.Fatalf("expected only the retrying job due with its attempts kept, got %+v", due)
	}
}

// The worker's progress write never overwrites what a Transcribe request set.
func TestUpdateProgressKeepsRequestColumns(t *testing.T) {
	repo, _ := setupVideoPipelineRepo(t)
	now := time.Now().UTC()

	job := testJob("job", entity.StageEncoding, now)
	if err := repo.Create(testTenant, job); err != nil {
		t.Fatal(err)
	}
	if err := repo.RequestAutoTranscribe(testTenant, job.ID, "https://example.com", now); err != nil {
		t.Fatal(err)
	}

	// The worker still holds the row it read before the request.
	job.Stage = entity.StageProbing
	job.MediaURL = "https://cdn.example.com/x/play_240p.mp4"
	if err := repo.UpdateProgress(testTenant, job); err != nil {
		t.Fatal(err)
	}

	stored, err := repo.FindByResourceID(testTenant, job.ResourceID)
	if err != nil || stored == nil {
		t.Fatalf("FindByResourceID failed: %v", err)
	}
	if !stored.AutoTranscribe || stored.WebhookBase != "https://example.com" {
		t.Fatalf("the request was overwritten: %+v", stored)
	}
	if stored.Stage != entity.StageProbing || stored.MediaURL == "" {
		t.Fatalf("progress was not saved: %+v", stored)
	}
}

// Deleting a video's job frees both unique keys, so the same video can be imported again.
func TestDeleteByResourceIDFreesUniqueKeys(t *testing.T) {
	repo, _ := setupVideoPipelineRepo(t)
	now := time.Now().UTC()

	if err := repo.Create(testTenant, testJob("job", entity.StageDone, now)); err != nil {
		t.Fatal(err)
	}
	if err := repo.Create(testTenant, testJob("job", entity.StageEncoding, now)); err == nil {
		t.Fatal("expected a unique-key error for a second job on the same video")
	}
	if err := repo.DeleteByResourceID(testTenant, "resource-job"); err != nil {
		t.Fatal(err)
	}
	if err := repo.Create(testTenant, testJob("job", entity.StageEncoding, now)); err != nil {
		t.Fatalf("creating the job again after delete failed: %v", err)
	}
}
