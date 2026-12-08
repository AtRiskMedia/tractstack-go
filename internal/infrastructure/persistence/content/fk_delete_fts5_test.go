//go:build fts5

package content_test

import (
	"database/sql"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"testing"
	"time"

	entity "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/repositories"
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
	if err := database.NewTableCreator().CreateSchema(t.Context(), db); err != nil {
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

func (f *fkFixture) savePaneNode(pane *entity.PaneNode, body string) error {
	return f.panes().SaveMany(fkTenant, []repositories.PaneWrite{{Pane: pane, MarkdownBody: body}})
}

// placePanes saves the fixture's page with these panes and nothing else changed.
func (f *fkFixture) placePanes(paneIDs []string) error {
	return f.pages().UpdateComplete(fkTenant, &entity.StoryFragmentNode{ID: "sf", Title: "Page", Slug: "page", TractStackID: "ts", PaneIDs: paneIDs}, nil, nil)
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
	if err := f.savePaneNode(pane, ""); err != nil {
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
	if err := f.panes().DeleteMany(fkTenant, []string{"p2"}); err != nil {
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
	if err := f.panes().DeleteMany(fkTenant, []string{"p"}); err != nil {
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

func (f *fkFixture) pages() *content.StoryFragmentRepository {
	return content.NewStoryFragmentRepository(f.db, f.cache, f.logger, f.fts)
}

func (f *fkFixture) exec(t *testing.T, statements ...string) {
	t.Helper()
	for _, statement := range statements {
		if _, err := f.db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
}

func wantInUse(t *testing.T, err error, kind string, titles ...string) {
	t.Helper()
	var inUse *repositories.InUseError
	if !errors.As(err, &inUse) {
		t.Fatalf("error = %v, want an InUseError", err)
	}
	if inUse.Kind != kind || inUse.Error() != kind+" is in use" {
		t.Errorf("kind = %q, message = %q", inUse.Kind, inUse.Error())
	}
	var got []string
	for _, user := range inUse.UsedBy {
		if user.ID == "" {
			t.Errorf("a user of the %s has no id: %+v", kind, user)
		}
		got = append(got, user.Title)
	}
	if !slices.Equal(got, titles) {
		t.Errorf("used by %v, want %v", got, titles)
	}
}

func wantMissing(t *testing.T, err error, kind string, ids ...string) {
	t.Helper()
	var missing *repositories.MissingReferenceError
	if !errors.As(err, &missing) {
		t.Fatalf("error = %v, want a MissingReferenceError", err)
	}
	if missing.Kind != kind || !slices.Equal(missing.IDs, ids) {
		t.Errorf("missing %s %v, want %s %v", missing.Kind, missing.IDs, kind, ids)
	}
}

// A menu a page uses is not deleted and the pages are listed; an unused one goes.
func TestMenuDeleteInUse(t *testing.T) {
	f := newFKFixture(t)
	f.exec(t,
		`INSERT INTO menus (id, title, theme, options_payload) VALUES ('m', 'Main', 'default', '[]'), ('m-free', 'Free', 'default', '[]')`,
		`INSERT INTO storyfragments (id, title, slug, tractstack_id, menu_id) VALUES ('sf2', 'Zebra', 'zebra', 'ts', 'm'), ('sf3', 'About us', 'about', 'ts', 'm')`,
	)
	menus := content.NewMenuRepository(f.db, f.cache, f.logger)

	wantInUse(t, menus.Delete(fkTenant, "m"), "menu", "About us", "Zebra")
	if err := menus.Delete(fkTenant, "m-free"); err != nil {
		t.Fatalf("delete an unused menu: %v", err)
	}
	f.expect(t, map[string]int{
		`SELECT COUNT(*) FROM menus WHERE id = 'm'`:      1,
		`SELECT COUNT(*) FROM menus WHERE id = 'm-free'`: 0,
	})
}

// A tractstack that pages belong to is not deleted and the pages are listed.
func TestTractStackDeleteInUse(t *testing.T) {
	f := newFKFixture(t)
	f.exec(t, `INSERT INTO tractstacks (id, title, slug) VALUES ('ts-free', 'Free', 'free')`)
	tractStacks := content.NewTractStackRepository(f.db, f.cache, f.logger)

	wantInUse(t, tractStacks.Delete(fkTenant, "ts"), "tractstack", "Page")
	if err := tractStacks.Delete(fkTenant, "ts-free"); err != nil {
		t.Fatalf("delete an unused tractstack: %v", err)
	}
	f.expect(t, map[string]int{
		`SELECT COUNT(*) FROM tractstacks WHERE id = 'ts'`:      1,
		`SELECT COUNT(*) FROM tractstacks WHERE id = 'ts-free'`: 0,
	})
}

// Deleting a belief deletes the visitors' held rows for it, and only for it.
func TestBeliefDeleteHeldByVisitor(t *testing.T) {
	f := newFKFixture(t)
	f.exec(t,
		`INSERT INTO beliefs (id, title, slug, scale) VALUES ('b', 'Likes tea', 'likes-tea', 'yn'), ('b2', 'Other', 'other', 'yn')`,
		`INSERT INTO fingerprints (id) VALUES ('fp1'), ('fp2')`,
		`INSERT INTO heldbeliefs (id, belief_id, fingerprint_id, verb) VALUES ('h1', 'b', 'fp1', 'BELIEVES_YES'), ('h2', 'b', 'fp2', 'BELIEVES_NO'), ('h3', 'b2', 'fp1', 'BELIEVES_YES')`,
	)
	if err := content.NewBeliefRepository(f.db, f.cache, f.logger).Delete(fkTenant, "b"); err != nil {
		t.Fatalf("delete a held belief: %v", err)
	}
	f.expect(t, map[string]int{
		`SELECT COUNT(*) FROM beliefs WHERE id = 'b'`:             0,
		`SELECT COUNT(*) FROM heldbeliefs WHERE belief_id = 'b'`:  0,
		`SELECT COUNT(*) FROM heldbeliefs WHERE belief_id = 'b2'`: 1,
		`SELECT COUNT(*) FROM beliefs WHERE id = 'b2'`:            1,
		`SELECT COUNT(*) FROM fingerprints`:                       2,
	})
}

// A file a pane or a resource uses is not deleted and its users are listed.
func TestImageFileRepositoryDeleteInUse(t *testing.T) {
	f := newFKFixture(t)
	f.exec(t,
		`INSERT INTO files (id, filename, alt_description, url) VALUES ('f-res', 'r.webp', '', '/media/images/r.webp'), ('f-free', 'x.webp', '', '/media/images/x.webp')`,
		`INSERT INTO resources (id, title, slug, oneliner, options_payload) VALUES ('r', 'Product', 'product', '', '{}')`,
		`INSERT INTO file_resources (id, file_id, resource_id) VALUES ('fr', 'f-res', 'r')`,
	)
	files := content.NewImageFileRepository(f.db, f.cache, f.logger)

	wantInUse(t, files.Delete(fkTenant, "f"), "file", "P", "P2")
	wantInUse(t, files.Delete(fkTenant, "f-res"), "file", "Product")
	if err := files.Delete(fkTenant, "f-free"); err != nil {
		t.Fatalf("delete an unused file: %v", err)
	}
	f.expect(t, map[string]int{`SELECT COUNT(*) FROM files`: 2})
}

// Placing a pane that does not exist on a page is refused, and the page keeps the
// panes it had.
func TestUpdatePaneRelationshipsRejectsUnknownPane(t *testing.T) {
	f := newFKFixture(t)
	err := f.placePanes([]string{"p2", "gone-1", "p", "gone-2"})
	wantMissing(t, err, "pane", "gone-1", "gone-2")
	f.expect(t, map[string]int{
		`SELECT COUNT(*) FROM storyfragment_panes`:                 1,
		`SELECT COUNT(*) FROM storyfragment_panes WHERE id = 'sp'`: 1,
	})

	if err := f.placePanes([]string{"p2", "p"}); err != nil {
		t.Fatalf("placing existing panes: %v", err)
	}
	f.expect(t, map[string]int{
		`SELECT COUNT(*) FROM storyfragment_panes WHERE pane_id = 'p2' AND weight = 0`: 1,
		`SELECT COUNT(*) FROM storyfragment_panes WHERE pane_id = 'p' AND weight = 1`:  1,
	})
}

// Linking a file or a pane that does not exist is refused, and the old links stay.
func TestUpdateFilePaneRelationshipsRejectsUnknownFile(t *testing.T) {
	f := newFKFixture(t)
	err := f.panes().UpdateFilePaneRelationships(fkTenant, map[string][]string{"p": {"f", "gone-file"}})
	wantMissing(t, err, "file", "gone-file")
	err = f.panes().UpdateFilePaneRelationships(fkTenant, map[string][]string{"gone-pane": {"f"}})
	wantMissing(t, err, "pane", "gone-pane")
	f.expect(t, map[string]int{
		`SELECT COUNT(*) FROM file_panes`:                 2,
		`SELECT COUNT(*) FROM file_panes WHERE id = 'fp'`: 1,
	})

	if err := f.panes().UpdateFilePaneRelationships(fkTenant, map[string][]string{"p": {}}); err != nil {
		t.Fatalf("clearing a pane's files: %v", err)
	}
	f.expect(t, map[string]int{`SELECT COUNT(*) FROM file_panes WHERE pane_id = 'p'`: 0})
}

// A page that names a menu or a tractstack that does not exist is not stored.
func TestStoryFragmentRejectsUnknownMenuAndTractStack(t *testing.T) {
	f := newFKFixture(t)
	f.exec(t, `INSERT INTO menus (id, title, theme, options_payload) VALUES ('m', 'Main', 'default', '[]')`)
	goneMenu, menu := "gone-menu", "m"
	now := time.Now().UTC()

	err := f.pages().StoreWithPanes(fkTenant, &entity.StoryFragmentNode{ID: "new", Title: "New", Slug: "new", TractStackID: "ts", MenuID: &goneMenu, Created: now})
	wantMissing(t, err, "menu", "gone-menu")
	err = f.pages().StoreWithPanes(fkTenant, &entity.StoryFragmentNode{ID: "new", Title: "New", Slug: "new", TractStackID: "gone-ts", Created: now})
	wantMissing(t, err, "tractstack", "gone-ts")
	err = f.pages().UpdateComplete(fkTenant, &entity.StoryFragmentNode{ID: "sf", Title: "Changed", Slug: "page", TractStackID: "ts", MenuID: &goneMenu}, nil, nil)
	wantMissing(t, err, "menu", "gone-menu")
	err = f.pages().UpdateComplete(fkTenant, &entity.StoryFragmentNode{ID: "sf", Title: "Changed", Slug: "page", TractStackID: "gone-ts"}, nil, nil)
	wantMissing(t, err, "tractstack", "gone-ts")
	f.expect(t, map[string]int{
		`SELECT COUNT(*) FROM storyfragments`:                                    1,
		`SELECT COUNT(*) FROM storyfragments WHERE id = 'sf' AND title = 'Page'`: 1,
	})

	if err := f.pages().StoreWithPanes(fkTenant, &entity.StoryFragmentNode{ID: "new", Title: "New", Slug: "new", TractStackID: "ts", MenuID: &menu, Created: now}); err != nil {
		t.Fatalf("store a page with an existing menu: %v", err)
	}
	if err := f.pages().UpdateComplete(fkTenant, &entity.StoryFragmentNode{ID: "sf", Title: "Changed", Slug: "page", TractStackID: "ts", MenuID: &menu}, nil, nil); err != nil {
		t.Fatalf("update a page with an existing menu: %v", err)
	}
	f.expect(t, map[string]int{`SELECT COUNT(*) FROM storyfragments WHERE menu_id = 'm'`: 2})
}
