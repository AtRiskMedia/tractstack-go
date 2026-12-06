//go:build fts5

package content_test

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

const fkTenant = "default"

type fkFixture struct {
	db     *sql.DB
	cache  *manager.Manager
	logger *logging.ChanneledLogger
	fts    *fts.Service
}

// newFKFixture opens a file database through the server's DSN (foreign keys on) with
// the full schema and one page holding pane p (markdown md, file f) and an unplaced
// pane p2 (markdown md2).
func newFKFixture(t *testing.T) *fkFixture {
	t.Helper()
	db, err := sql.Open("sqlite3", database.SQLiteDSN(filepath.Join(t.TempDir(), "tractstack.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.NewTableCreator().CreateSchema(db); err != nil {
		t.Fatal(err)
	}
	var enforced int
	if err := db.QueryRow(`PRAGMA foreign_keys`).Scan(&enforced); err != nil || enforced != 1 {
		t.Fatalf("foreign keys = %d, %v; want 1", enforced, err)
	}
	for _, statement := range []string{
		`INSERT INTO tractstacks (id, title, slug) VALUES ('ts', 'T', 'ts')`,
		`INSERT INTO storyfragments (id, title, slug, tractstack_id) VALUES ('sf', 'Page', 'page', 'ts')`,
		`INSERT INTO markdowns (id, body) VALUES ('md', 'one'), ('md2', 'two')`,
		`INSERT INTO panes (id, title, slug, markdown_id, options_payload, pane_type) VALUES ('p', 'P', 'p', 'md', '{}', 'component'), ('p2', 'P2', 'p2', 'md2', '{}', 'component')`,
		`INSERT INTO storyfragment_panes (id, storyfragment_id, pane_id, weight) VALUES ('sp', 'sf', 'p', 0)`,
		`INSERT INTO files (id, filename, alt_description, url) VALUES ('f', 'f.webp', '', '/media/images/f.webp')`,
		`INSERT INTO file_panes (id, file_id, pane_id) VALUES ('fp', 'f', 'p'), ('fp2', 'f', 'p2')`,
		`INSERT INTO pane_content_fts (pane_id, content) VALUES ('p', 'one'), ('p2', 'two')`,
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
	cache := manager.NewManager(logger)
	cache.InitializeTenant(fkTenant)
	return &fkFixture{db: db, cache: cache, logger: logger, fts: fts.NewService(logger)}
}

func (f *fkFixture) panes() *content.PaneRepository {
	return content.NewPaneRepository(f.db, f.cache, f.logger, f.fts)
}

func (f *fkFixture) expect(t *testing.T, counts map[string]int) {
	t.Helper()
	for query, want := range counts {
		var got int
		if err := f.db.QueryRow(query).Scan(&got); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		if got != want {
			t.Errorf("%s = %d, want %d", query, got, want)
		}
	}
}

// A save that removes a pane's markdown clears the pane's reference before the
// markdown row goes.
func TestPaneUpdateRemovingMarkdown(t *testing.T) {
	f := newFKFixture(t)
	pane := &entity.PaneNode{ID: "p2", Title: "P2", Slug: "p2", OptionsPayload: map[string]any{}}
	if err := f.panes().Update(fkTenant, pane, ""); err != nil {
		t.Fatalf("update removing markdown: %v", err)
	}
	f.expect(t, map[string]int{
		`SELECT COUNT(*) FROM panes WHERE id = 'p2' AND markdown_id IS NULL`: 1,
		`SELECT COUNT(*) FROM markdowns WHERE id = 'md2'`:                    0,
		`SELECT COUNT(*) FROM markdowns WHERE id = 'md'`:                     1,
		`SELECT COUNT(*) FROM pane_content_fts WHERE pane_id = 'p2'`:         0,
	})
}

// Deleting an unplaced pane removes its file relationships, search row and markdown.
func TestPaneDeleteWithMarkdownAndFiles(t *testing.T) {
	f := newFKFixture(t)
	if err := f.panes().Delete(fkTenant, "p2"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	f.expect(t, map[string]int{
		`SELECT COUNT(*) FROM panes WHERE id = 'p2'`:                 0,
		`SELECT COUNT(*) FROM markdowns WHERE id = 'md2'`:            0,
		`SELECT COUNT(*) FROM file_panes WHERE pane_id = 'p2'`:       0,
		`SELECT COUNT(*) FROM pane_content_fts WHERE pane_id = 'p2'`: 0,
		`SELECT COUNT(*) FROM panes`:                                 1,
		`SELECT COUNT(*) FROM markdowns`:                             1,
		`SELECT COUNT(*) FROM file_panes`:                            1,
		`SELECT COUNT(*) FROM files`:                                 1,
		`SELECT COUNT(*) FROM storyfragment_panes`:                   1,
	})
}

// The bulk delete removes every named pane with its markdown, placed or not.
func TestPaneDeleteManyWithMarkdown(t *testing.T) {
	f := newFKFixture(t)
	if err := f.panes().DeleteMany(fkTenant, []string{"p", "p2"}); err != nil {
		t.Fatalf("delete many: %v", err)
	}
	f.expect(t, map[string]int{
		`SELECT COUNT(*) FROM panes`:               0,
		`SELECT COUNT(*) FROM markdowns`:           0,
		`SELECT COUNT(*) FROM file_panes`:          0,
		`SELECT COUNT(*) FROM pane_content_fts`:    0,
		`SELECT COUNT(*) FROM storyfragment_panes`: 0,
		`SELECT COUNT(*) FROM storyfragments`:      1,
		`SELECT COUNT(*) FROM files`:               1,
	})
}

// Deleting a pane that is on a page takes it off the page; the page stays.
func TestPaneDeleteOnPage(t *testing.T) {
	f := newFKFixture(t)
	if err := f.panes().Delete(fkTenant, "p"); err != nil {
		t.Fatalf("delete a placed pane: %v", err)
	}
	f.expect(t, map[string]int{
		`SELECT COUNT(*) FROM panes WHERE id = 'p'`:                          0,
		`SELECT COUNT(*) FROM markdowns WHERE id = 'md'`:                     0,
		`SELECT COUNT(*) FROM storyfragment_panes WHERE pane_id = 'p'`:       0,
		`SELECT COUNT(*) FROM storyfragments WHERE id = 'sf'`:                1,
		`SELECT COUNT(*) FROM panes WHERE id = 'p2' AND markdown_id = 'md2'`: 1,
	})
}

// A failed delete rolls everything back.
func TestPaneDeleteManyRollsBack(t *testing.T) {
	f := newFKFixture(t)
	// A second pane sharing markdown md makes the last statement fail.
	if _, err := f.db.Exec(`INSERT INTO panes (id, title, slug, markdown_id, options_payload, pane_type) VALUES ('p3', 'P3', 'p3', 'md', '{}', 'component')`); err != nil {
		t.Fatal(err)
	}
	if err := f.panes().DeleteMany(fkTenant, []string{"p"}); err == nil {
		t.Fatal("deleting markdown another pane points at passed")
	}
	f.expect(t, map[string]int{
		`SELECT COUNT(*) FROM panes WHERE id = 'p'`:                    1,
		`SELECT COUNT(*) FROM storyfragment_panes WHERE pane_id = 'p'`: 1,
		`SELECT COUNT(*) FROM file_panes WHERE pane_id = 'p'`:          1,
		`SELECT COUNT(*) FROM pane_content_fts WHERE pane_id = 'p'`:    1,
		`SELECT COUNT(*) FROM markdowns WHERE id = 'md'`:               1,
	})
}
