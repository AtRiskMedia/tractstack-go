//go:build fts5

package bulk

import (
	"database/sql"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	schema "github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	_ "github.com/mattn/go-sqlite3"
)

// The content map carries each epinet's promoted flag from its stored options, so the
// public journey widget can pick the promoted epinet as /analytics/all does. An
// epinet whose options name no flag has none.
func TestContentMapCarriesEpinetPromoted(t *testing.T) {
	db, err := sql.Open("sqlite3", schema.SQLiteDSN(filepath.Join(t.TempDir(), "tractstack.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := schema.NewTableCreator().CreateSchema(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO epinets (id, title, options_payload) VALUES ('01A', 'Older', '{"promoted":false,"steps":[]}')`,
		`INSERT INTO epinets (id, title, options_payload) VALUES ('01B', 'Promoted', '{"promoted":true,"steps":[]}')`,
		`INSERT INTO epinets (id, title, options_payload) VALUES ('01C', 'No flag', '{"steps":[]}')`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	logger, err := logging.NewChanneledLogger(&logging.LoggerConfig{
		DefaultLevel:    slog.LevelError,
		ChannelLevels:   make(map[logging.Channel]slog.Level),
		TimestampFormat: time.RFC3339,
	})
	if err != nil {
		t.Fatal(err)
	}

	items, err := NewContentMapBuilder(&database.DB{DB: db}, logger).BuildContentMap("default")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, item := range items {
		if item.Type != "Epinet" {
			continue
		}
		switch {
		case item.Promoted == nil:
			got[item.ID] = "none"
		case *item.Promoted:
			got[item.ID] = "true"
		default:
			got[item.ID] = "false"
		}
	}
	want := map[string]string{"01A": "false", "01B": "true", "01C": "none"}
	if len(got) != len(want) {
		t.Fatalf("epinets in the content map %v; want %v", got, want)
	}
	for id, flag := range want {
		if got[id] != flag {
			t.Errorf("epinet %s promoted %s; want %s", id, got[id], flag)
		}
	}
}
