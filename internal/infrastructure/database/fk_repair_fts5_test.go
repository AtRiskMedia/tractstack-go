//go:build fts5

package database_test

import (
	"database/sql"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	entity "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/fts"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/content"
	_ "github.com/mattn/go-sqlite3"
)

func repairLogger(t *testing.T) *logging.ChanneledLogger {
	t.Helper()
	logger, err := logging.NewChanneledLogger(&logging.LoggerConfig{
		DefaultLevel:    slog.LevelError,
		ChannelLevels:   make(map[logging.Channel]slog.Level),
		TimestampFormat: time.RFC3339,
	})
	if err != nil {
		t.Fatal(err)
	}
	return logger
}

// danglingDatabase builds, with foreign keys off, a database holding one dangling row
// of every kind the repair handles, and reopens it through the server's DSN.
func danglingDatabase(t *testing.T) *sql.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tractstack.db")
	loose, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.NewTableCreator().CreateSchema(t.Context(), loose); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO tractstacks (id, title, slug) VALUES ('ts', 'T', 'ts')`,
		`INSERT INTO storyfragments (id, title, slug, tractstack_id, menu_id) VALUES ('sf', 'Page', 'page', 'ts', 'gone-menu')`,
		`INSERT INTO menus (id, title, theme, options_payload) VALUES ('m-kept', 'Menu', 'default', '[]')`,
		`INSERT INTO storyfragments (id, title, slug, tractstack_id, menu_id) VALUES ('sf-menu', 'With menu', 'with-menu', 'ts', 'm-kept')`,
		`INSERT INTO storyfragments (id, title, slug, tractstack_id) VALUES ('sf-lost', 'Lost', 'lost', 'gone-tractstack')`,
		`INSERT INTO markdowns (id, body) VALUES ('md-kept', 'kept')`,
		`INSERT INTO panes (id, title, slug, markdown_id, options_payload, pane_type) VALUES ('p', 'P', 'p', 'gone-markdown', '{}', 'component')`,
		`INSERT INTO panes (id, title, slug, markdown_id, options_payload, pane_type) VALUES ('p-kept', 'Kept', 'p-kept', 'md-kept', '{}', 'component')`,
		`INSERT INTO files (id, filename, alt_description, url) VALUES ('f', 'f.webp', '', '/media/images/f.webp')`,
		`INSERT INTO storyfragment_panes (id, storyfragment_id, pane_id, weight) VALUES ('sp-kept', 'sf', 'p-kept', 0)`,
		`INSERT INTO storyfragment_panes (id, storyfragment_id, pane_id, weight) VALUES ('sp-pane', 'sf', 'gone-pane', 1)`,
		`INSERT INTO storyfragment_panes (id, storyfragment_id, pane_id, weight) VALUES ('sp-page', 'gone-page', 'p', 0)`,
		`INSERT INTO file_panes (id, file_id, pane_id) VALUES ('fp-kept', 'f', 'p-kept')`,
		`INSERT INTO file_panes (id, file_id, pane_id) VALUES ('fp-pane', 'f', 'gone-pane')`,
		`INSERT INTO file_panes (id, file_id, pane_id) VALUES ('fp-file', 'gone-file', 'p')`,
		`INSERT INTO storyfragment_topics (id, title) VALUES (1, 'topic')`,
		`INSERT INTO storyfragment_has_topic (id, storyfragment_id, topic_id) VALUES (1, 'sf', 1)`,
		`INSERT INTO storyfragment_has_topic (id, storyfragment_id, topic_id) VALUES (2, 'gone-page', 1)`,
		`INSERT INTO storyfragment_has_topic (id, storyfragment_id, topic_id) VALUES (3, 'sf', 99)`,
		`INSERT INTO storyfragment_details (id, storyfragment_id, description) VALUES (1, 'sf', 'kept')`,
		`INSERT INTO storyfragment_details (id, storyfragment_id, description) VALUES (2, 'gone-page', 'lost')`,
		`INSERT INTO storyfragment_meta (storyfragment_id, key, value) VALUES ('sf', 'striping', '{}')`,
		`INSERT INTO storyfragment_meta (storyfragment_id, key, value) VALUES ('gone-page', 'striping', '{}')`,
	} {
		if _, err := loose.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	if err := loose.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := sql.Open("sqlite3", database.SQLiteDSN(path))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// violations returns the foreign-key violations left in the content tables, as
// "table>parent" strings.
func violations(t *testing.T, db *sql.DB) []string {
	t.Helper()
	var found []string
	for _, table := range []string{"storyfragments", "panes", "storyfragment_panes", "file_panes", "storyfragment_has_topic", "storyfragment_details", "storyfragment_meta"} {
		rows, err := db.Query(`PRAGMA foreign_key_check(` + table + `)`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var child, parent string
			var rowID sql.NullInt64
			var key int64
			if err := rows.Scan(&child, &rowID, &parent, &key); err != nil {
				t.Fatal(err)
			}
			found = append(found, child+">"+parent)
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return found
}

func count(t *testing.T, db *sql.DB, query string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// The repair clears every dangling content reference it can, keeps every sound row,
// and leaves a page whose tractstack is missing; a page save then passes with foreign
// keys enforced.
func TestRepairContentForeignKeys(t *testing.T) {
	db := danglingDatabase(t)
	logger := repairLogger(t)

	if got := len(violations(t, db)); got != 11 {
		t.Fatalf("fixture has %d violations, want 11: %v", got, violations(t, db))
	}

	cache := manager.NewManager(logger)
	cache.InitializeTenant("default")
	pages := content.NewStoryFragmentRepository(db, cache, logger, fts.NewService(logger))
	goneMenu := "gone-menu"
	page := &entity.StoryFragmentNode{ID: "sf", Title: "Page", Slug: "page", TractStackID: "ts", MenuID: &goneMenu}
	if err := pages.UpdateComplete("default", page, nil, nil); err == nil {
		t.Fatal("a save naming a deleted menu passed before the repair")
	}

	if err := database.RepairContentForeignKeys(t.Context(), db, "default", logger); err != nil {
		t.Fatal(err)
	}

	left := violations(t, db)
	if len(left) != 1 || left[0] != "storyfragments>tractstacks" {
		t.Fatalf("violations after repair = %v, want only the missing tractstack", left)
	}
	for query, want := range map[string]int{
		`SELECT COUNT(*) FROM storyfragments WHERE id = 'sf' AND menu_id IS NULL`:                        1,
		`SELECT COUNT(*) FROM storyfragments`:                                                            3,
		`SELECT COUNT(*) FROM storyfragments WHERE id = 'sf-menu' AND menu_id = 'm-kept'`:                1,
		`SELECT COUNT(*) FROM panes WHERE id = 'p' AND markdown_id IS NULL`:                              1,
		`SELECT COUNT(*) FROM panes WHERE id = 'p-kept' AND markdown_id = 'md-kept'`:                     1,
		`SELECT COUNT(*) FROM storyfragment_panes`:                                                       1,
		`SELECT COUNT(*) FROM storyfragment_panes WHERE id = 'sp-kept'`:                                  1,
		`SELECT COUNT(*) FROM file_panes`:                                                                1,
		`SELECT COUNT(*) FROM file_panes WHERE id = 'fp-kept'`:                                           1,
		`SELECT COUNT(*) FROM storyfragment_has_topic`:                                                   1,
		`SELECT COUNT(*) FROM storyfragment_has_topic WHERE id = 1`:                                      1,
		`SELECT COUNT(*) FROM storyfragment_details`:                                                     1,
		`SELECT COUNT(*) FROM storyfragment_details WHERE id = 1`:                                        1,
		`SELECT COUNT(*) FROM storyfragment_meta`:                                                        1,
		`SELECT COUNT(*) FROM storyfragment_meta WHERE storyfragment_id = 'sf'`:                          1,
		`SELECT COUNT(*) FROM storyfragments WHERE id = 'sf-lost' AND tractstack_id = 'gone-tractstack'`: 1,
	} {
		if got := count(t, db, query); got != want {
			t.Errorf("%s = %d, want %d", query, got, want)
		}
	}

	page.MenuID = nil
	if err := pages.UpdateComplete("default", page, nil, nil); err != nil {
		t.Fatalf("page save after the repair: %v", err)
	}
}

// A second run changes nothing, and a clean database is left alone.
func TestRepairContentForeignKeysIdempotent(t *testing.T) {
	db := danglingDatabase(t)
	logger := repairLogger(t)

	if err := database.RepairContentForeignKeys(t.Context(), db, "default", logger); err != nil {
		t.Fatal(err)
	}
	snapshot := func() [7]int {
		return [7]int{
			count(t, db, `SELECT COUNT(*) FROM storyfragments`),
			count(t, db, `SELECT COUNT(*) FROM panes`),
			count(t, db, `SELECT COUNT(*) FROM storyfragment_panes`),
			count(t, db, `SELECT COUNT(*) FROM file_panes`),
			count(t, db, `SELECT COUNT(*) FROM storyfragment_has_topic`),
			count(t, db, `SELECT COUNT(*) FROM storyfragment_details`),
			count(t, db, `SELECT COUNT(*) FROM storyfragment_meta`),
		}
	}
	before := snapshot()
	if err := database.RepairContentForeignKeys(t.Context(), db, "default", logger); err != nil {
		t.Fatal(err)
	}
	if after := snapshot(); after != before {
		t.Fatalf("second run changed row counts: %v, was %v", after, before)
	}
	if left := violations(t, db); len(left) != 1 {
		t.Fatalf("violations after the second run = %v", left)
	}
}
