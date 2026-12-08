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

// The page scan never needs a second pooled connection while it holds one: with a pool
// of one it finishes and still finds the menu that links to the page.
func TestScanStoryFragmentDependenciesWithOneConnection(t *testing.T) {
	db, err := sql.Open("sqlite3", schema.SQLiteDSN(filepath.Join(t.TempDir(), "tractstack.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := schema.NewTableCreator().CreateSchema(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO tractstacks (id, title, slug) VALUES ('ts', 'T', 'ts')`,
		`INSERT INTO storyfragments (id, title, slug, tractstack_id) VALUES ('sf', 'About', 'about', 'ts'), ('sf2', 'Other', 'other', 'ts')`,
		`INSERT INTO menus (id, title, theme, options_payload) VALUES ('m', 'Main', 'default', '[{"name":"About","description":"","featured":true,"actionLisp":"(goto (storyFragment about))"}]')`,
		`INSERT INTO menus (id, title, theme, options_payload) VALUES ('m2', 'Second', 'default', '[{"name":"About","description":"","featured":true,"actionLisp":"(goto (storyFragment about))"}]')`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	db.SetMaxOpenConns(1)

	logger, err := logging.NewChanneledLogger(&logging.LoggerConfig{
		DefaultLevel:    slog.LevelError,
		ChannelLevels:   make(map[logging.Channel]slog.Level),
		TimestampFormat: time.RFC3339,
	})
	if err != nil {
		t.Fatal(err)
	}
	scanner := NewDependencyScanner(&database.DB{DB: db}, logger)

	type result struct {
		dependencies map[string][]string
		err          error
	}
	done := make(chan result, 1)
	go func() {
		dependencies, err := scanner.ScanStoryFragmentDependencies("default")
		done <- result{dependencies, err}
	}()

	select {
	case got := <-done:
		if got.err != nil {
			t.Fatal(got.err)
		}
		if users := got.dependencies["sf"]; len(users) != 2 {
			t.Errorf("page sf is used by %v, want both menus", users)
		}
		if users, ok := got.dependencies["sf2"]; !ok || len(users) != 0 {
			t.Errorf("page sf2 is used by %v (listed %v), want listed with no users", users, ok)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the scan is still waiting for a second connection after 5 s")
	}
}
