//go:build fts5

package bulk

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	schema "github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	_ "github.com/mattn/go-sqlite3"
)

// A page carries the day it was published, which the News block sorts by; nothing else does.
func TestContentMapCarriesPageCreated(t *testing.T) {
	db, err := sql.Open("sqlite3", schema.SQLiteDSN(filepath.Join(t.TempDir(), "tractstack.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := schema.NewTableCreator().CreateSchema(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 11, 25, 12, 0, 1, 0, time.UTC)
	for _, statement := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO tractstacks (id, title, slug) VALUES ('01T', 'Site', 'site')`, nil},
		{`INSERT INTO storyfragments (id, title, slug, tractstack_id, created, is_published) VALUES ('01P', 'Article', 'article', '01T', ?, 1)`, []any{day}},
		{`INSERT INTO resources (id, title, slug, category_slug, oneliner, options_payload) VALUES ('01R', 'Ann', 'people-ann', 'people', '', '{}')`, nil},
	} {
		if _, err := db.Exec(statement.query, statement.args...); err != nil {
			t.Fatalf("%s: %v", statement.query, err)
		}
	}
	items, err := NewContentMapBuilder(&database.DB{DB: db}, testsupport.QuietLogger(t)).BuildContentMap("default")
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, item := range items {
		if item.Type != "StoryFragment" {
			if item.Created != nil {
				t.Errorf("a %s has a date", item.Type)
			}
			continue
		}
		seen = true
		if item.Created == nil {
			t.Fatal("the page has no date")
		}
		// As SQLite holds it; the blocks read this and the form with a T.
		if at, err := time.Parse("2006-01-02 15:04:05Z07:00", *item.Created); err != nil || !at.Equal(day) {
			t.Errorf("created %q (%v); want %s", *item.Created, err, day)
		}
	}
	if !seen {
		t.Error("the page is not in the map")
	}
}
