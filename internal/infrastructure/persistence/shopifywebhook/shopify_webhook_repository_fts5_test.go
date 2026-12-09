//go:build fts5

package shopifywebhook

import (
	"database/sql"
	"log/slog"
	"testing"
	"time"

	entity "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/shopifywebhook"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	_ "github.com/mattn/go-sqlite3"
)

func setupWebhookRepo(t *testing.T) *SQLShopifyWebhookRepository {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if err := database.NewTableCreator().CreateSchema(t.Context(), db); err != nil {
		t.Fatalf("schema creation failed: %v", err)
	}
	logger, err := logging.NewChanneledLogger(&logging.LoggerConfig{
		DefaultLevel:    slog.LevelError,
		ChannelLevels:   make(map[logging.Channel]slog.Level),
		TimestampFormat: time.RFC3339,
	})
	if err != nil {
		t.Fatal(err)
	}
	return NewShopifyWebhookRepository(db, logger)
}

// A webhook id is recorded once; the second insert reports a duplicate and keeps the
// first row.
func TestShopifyWebhookInsertOnce(t *testing.T) {
	repo := setupWebhookRepo(t)
	now := time.Now().UTC()
	delivery := func(body string) *entity.Delivery {
		return &entity.Delivery{WebhookID: "w1", Topic: "orders/paid", EventID: "e1", Body: body,
			Status: entity.StatusPending, NextRunAt: now, ReceivedAt: now, UpdatedAt: now}
	}
	if inserted, err := repo.Insert("t", delivery("first")); err != nil || !inserted {
		t.Fatalf("first insert: %v %v", inserted, err)
	}
	if inserted, err := repo.Insert("t", delivery("second")); err != nil || inserted {
		t.Fatalf("second insert: %v %v, want a duplicate", inserted, err)
	}
	due, err := repo.FindDue("t", now, 10)
	if err != nil || len(due) != 1 || due[0].Body != "first" || due[0].EventID != "e1" {
		t.Fatalf("due = %+v, %v", due, err)
	}
	if due, err := repo.FindDue("t", now.Add(-time.Second), 10); err != nil || len(due) != 0 {
		t.Errorf("not yet due = %+v, %v", due, err)
	}
}
