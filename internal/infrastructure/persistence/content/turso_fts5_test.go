//go:build fts5

package content_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	entity "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry/tursotest"
)

// tursoFixture is newFKFixture whose repositories reach its database through the Turso
// stand-in; local is the database itself.
type tursoFixture struct {
	*fkFixture
	srv   *tursotest.Server
	local *sql.DB
}

func newTursoFixture(t *testing.T) *tursoFixture {
	t.Helper()
	f := newFKFixture(t)
	srv := tursotest.NewOver(t, f.db)
	connector, err := tursoretry.NewConnector(srv.URL, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	turso := sql.OpenDB(connector)
	t.Cleanup(func() { _ = turso.Close() })
	local := f.db
	f.db = turso
	return &tursoFixture{fkFixture: f, srv: srv, local: local}
}

func (f *tursoFixture) pages() *content.StoryFragmentRepository {
	return content.NewStoryFragmentRepository(f.db, f.cache, f.logger, f.fts)
}

func (f *tursoFixture) addPanes(t *testing.T, n int) []string {
	t.Helper()
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("pane-%04d", n-i) // not in the order of the ids
		if _, err := f.local.Exec(`INSERT INTO panes (id, title, slug, options_payload, pane_type) VALUES (?, ?, ?, '{}', 'component')`, ids[i], ids[i], ids[i]); err != nil {
			t.Fatal(err)
		}
	}
	return ids
}

func (f *tursoFixture) strings(t *testing.T, query string, args ...any) []string {
	t.Helper()
	rows, err := f.local.Query(query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var found []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		found = append(found, s)
	}
	return found
}

func shortQueries(t *testing.T, d time.Duration) {
	t.Helper()
	old := database.QueryTimeout
	database.QueryTimeout = d
	t.Cleanup(func() { database.QueryTimeout = old })
}

// A database that does not answer fails a read and a save at the method's deadline,
// wherever it stops, and works again by itself.
func TestStalledTursoFailsAtTheDeadline(t *testing.T) {
	f := newTursoFixture(t)
	panes := f.addPanes(t, 2)
	shortQueries(t, 300*time.Millisecond)
	read := func() error { _, err := f.panes().FindByID(fkTenant, "p"); return err }
	save := func() error { return f.placePanes(panes) }
	for _, c := range []struct {
		stall string
		call  func() error
	}{
		{"FROM panes WHERE id", read}, {"BEGIN", save}, {"DELETE FROM storyfragment_panes", save},
		{"INSERT INTO storyfragment_panes", save}, {"COMMIT", save}, {"*", read}, {"*", save},
	} {
		f.srv.Stall(c.stall)
		start := time.Now()
		err := c.call()
		took := time.Since(start)
		f.srv.Stall("")
		if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, sql.ErrTxDone) {
			t.Errorf("%q stalled: err = %v, want the deadline", c.stall, err)
		}
		if took > 2*time.Second {
			t.Errorf("%q stalled: returned after %v", c.stall, took)
		}
	}
	database.QueryTimeout = 10 * time.Second
	if err := read(); err != nil {
		t.Errorf("read after the stalls: %v", err)
	}
	if err := save(); err != nil {
		t.Errorf("save after the stalls: %v", err)
	}
	if got := f.strings(t, `SELECT pane_id FROM storyfragment_panes WHERE storyfragment_id = 'sf' ORDER BY weight`); !slices.Equal(got, panes) {
		t.Errorf("panes after the stalls = %v, want %v", got, panes)
	}
}

// With every connection busy a method waits for one until its deadline, not longer.
func TestFullPoolFailsAtTheDeadline(t *testing.T) {
	f := newTursoFixture(t)
	f.db.SetMaxOpenConns(2)
	for range 2 {
		conn, err := f.db.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
	}
	shortQueries(t, 200*time.Millisecond)
	start := time.Now()
	if _, err := f.panes().FindByID(fkTenant, "p"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want the deadline", err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("returned after %v", took)
	}
}

// The number of requests of a transaction does not grow with its rows, up to 500, and the
// rows are the ones a loop would write.
func TestTransactionsTakeAFewRequests(t *testing.T) {
	f := newTursoFixture(t)
	panes := f.addPanes(t, 600)
	count := func(name string, want int, call func() error) {
		t.Helper()
		f.srv.Forget()
		if err := call(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if seen := f.srv.Seen(); len(seen) != want {
			var short []string
			for _, s := range seen {
				short = append(short, s[:min(len(s), 40)])
			}
			t.Errorf("%s: %d requests %q, want %d", name, len(seen), short, want)
		}
	}

	// BEGIN, tractstack, page, check, DELETE, INSERT, description, search row out and in, COMMIT
	count("30 panes on a page", 10, func() error { return f.placePanes(panes[:30]) })
	count("600 panes on a page", 11, func() error { return f.placePanes(panes) })
	if got := f.strings(t, `SELECT pane_id FROM storyfragment_panes WHERE storyfragment_id = 'sf' ORDER BY weight`); !slices.Equal(got, panes) {
		t.Errorf("%d panes on the page, or in another order", len(got))
	}
	count("no panes on a page", 8, func() error { return f.placePanes(nil) })

	// BEGIN, two checks, DELETE, INSERT, COMMIT
	links := map[string][]string{"p": {}, "p2": {"f"}}
	for _, id := range panes[:28] {
		links[id] = []string{"f"}
	}
	count("files of 30 panes", 6, func() error { return f.panes().UpdateFilePaneRelationships(fkTenant, links) })
	if got := f.strings(t, `SELECT pane_id FROM file_panes ORDER BY pane_id`); len(got) != 29 || slices.Contains(got, "p") {
		t.Errorf("%d file links, want 29 and none for p", len(got))
	}
	count("files of no panes", 2, func() error { return f.panes().UpdateFilePaneRelationships(fkTenant, nil) })

	// BEGIN, read, page links, file links, search rows, panes, COMMIT
	// Two of the requests delete the panes' rows of pane_meta and pane_details (since 2.17.0).
	count("30 panes deleted", 9, func() error { return f.panes().DeleteMany(fkTenant, panes[:30]) })
	if got := f.strings(t, `SELECT id FROM panes WHERE id LIKE 'pane-%'`); len(got) != 570 {
		t.Errorf("%d panes left, want 570", len(got))
	}
	count("2 panes with text deleted", 10, func() error { return f.panes().DeleteMany(fkTenant, []string{"p", "p2"}) })
	if got := f.strings(t, `SELECT pane_id FROM pane_content_fts`); len(got) != 0 {
		t.Errorf("search rows of deleted panes: %v", got)
	}
}

// Topics are found or made in a few requests; a title given twice is still refused, and a
// known title keeps its id.
func TestUpdateTopics(t *testing.T) {
	f := newTursoFixture(t)
	if _, err := f.local.Exec(`INSERT INTO storyfragment_topics (id, title) VALUES (3, 'known'), (7, 'known'), (5, 'other')`); err != nil {
		t.Fatal(err)
	}
	page := &entity.StoryFragmentNode{ID: "sf", Title: "Page", Slug: "page", TractStackID: "ts"}
	stored := func() []string {
		return f.strings(t, `SELECT t.id || ' ' || t.title FROM storyfragment_has_topic h JOIN storyfragment_topics t ON t.id = h.topic_id WHERE h.storyfragment_id = 'sf' ORDER BY t.id`)
	}
	for _, c := range []struct {
		topics   []string
		requests int
		want     []string
	}{
		// the page without panes (8), then DELETE, find, highest id, INSERT topics, INSERT links
		{[]string{"new b", "known", "new a"}, 13, []string{"3 known", "8 new b", "9 new a"}},
		{[]string{"new a", "other"}, 11, []string{"5 other", "9 new a"}},
		{[]string{}, 9, nil},
	} {
		f.srv.Forget()
		if err := f.pages().UpdateComplete(fkTenant, page, c.topics, nil); err != nil {
			t.Fatalf("%v: %v", c.topics, err)
		}
		if got := stored(); !slices.Equal(got, c.want) {
			t.Errorf("%v stored as %v, want %v", c.topics, got, c.want)
		}
		if n := len(f.srv.Seen()); n != c.requests {
			t.Errorf("%v: %d requests, want %d", c.topics, n, c.requests)
		}
	}
	if err := f.pages().UpdateComplete(fkTenant, page, []string{"twice", "twice"}, nil); err == nil || !strings.Contains(err.Error(), "UNIQUE") {
		t.Errorf("a title given twice = %v, want the unique index to refuse it", err)
	}
	if got := f.strings(t, `SELECT title FROM storyfragment_topics WHERE title = 'twice'`); len(got) != 0 {
		t.Errorf("the refused save left %v", got)
	}
}

func TestResourceFilesAreOneInsert(t *testing.T) {
	f := newTursoFixture(t)
	resources := f.resources()
	resource := &entity.ResourceNode{ID: "r", Title: "R", Slug: "r", OptionsPayload: map[string]any{}}
	if err := resources.Store(fkTenant, resource, []string{"f"}); err != nil {
		t.Fatal(err)
	}
	f.srv.Forget()
	if err := resources.Update(fkTenant, resource, []string{"f1", "f2", "f3"}); err != nil {
		t.Fatal(err)
	}
	inserts := 0
	for _, statement := range f.srv.Seen() {
		if strings.HasPrefix(statement, "INSERT INTO file_resources") {
			inserts++
		}
	}
	if got := f.strings(t, `SELECT file_id FROM file_resources WHERE resource_id = 'r' ORDER BY file_id`); inserts != 1 || !slices.Equal(got, []string{"f1", "f2", "f3"}) {
		t.Errorf("%d inserts, files %v", inserts, got)
	}
}

// A write that landed although its answer was lost is an error to the caller, and the
// next read shows what the database holds, not the copy from before.
func TestLostAnswerDropsTheCachedCopy(t *testing.T) {
	const gone = "(gone)"
	for _, c := range []struct {
		name  string
		lost  string // the request that lands and is not answered
		write func(f *tursoFixture) error
		read  func(f *tursoFixture) (string, error)
		want  string
	}{
		{"pane update", "COMMIT", func(f *tursoFixture) error {
			return f.savePaneNode(&entity.PaneNode{ID: "p2", Title: "New", Slug: "p2", OptionsPayload: map[string]any{}}, "two")
		}, readPane, "New"},
		{"pane delete", "COMMIT", func(f *tursoFixture) error { return f.panes().DeleteMany(fkTenant, []string{"p2"}) }, readPane, gone},
		{"page update", "COMMIT", func(f *tursoFixture) error {
			return f.pages().UpdateComplete(fkTenant, &entity.StoryFragmentNode{ID: "sf", Title: "New", Slug: "page", TractStackID: "ts", PaneIDs: []string{"p"}}, nil, nil)
		}, readPage, "New [p]"},
		{"page panes", "COMMIT", func(f *tursoFixture) error {
			return f.placePanes([]string{"p2", "p"})
		}, readPage, "Page [p2 p]"},
		{"page delete", "COMMIT", func(f *tursoFixture) error { return f.pages().Delete(fkTenant, "sf") }, readPage, gone},
		{"resource update", "COMMIT", func(f *tursoFixture) error {
			return f.resources().Update(fkTenant, &entity.ResourceNode{ID: "r", Title: "New", Slug: "r", OptionsPayload: map[string]any{}}, nil)
		}, readResource, "New map[]"},
		{"resource fields", "json_set", func(f *tursoFixture) error {
			return f.resources().MergeOptionsPayloadFields(fkTenant, "r", map[string]any{"status": "ready"})
		}, readResource, "R map[status:ready]"},
		{"resource delete", "COMMIT", func(f *tursoFixture) error { return f.resources().Delete(fkTenant, "r") }, readResource, gone},
		{"menu update", "UPDATE menus", func(f *tursoFixture) error {
			return f.menus().Update(fkTenant, &entity.MenuNode{ID: "m", Title: "New", Theme: "t"})
		}, readMenu, "New"},
		{"menu delete", "COMMIT", func(f *tursoFixture) error { return f.menus().Delete(fkTenant, "m") }, readMenu, gone},
		{"belief update", "UPDATE beliefs", func(f *tursoFixture) error {
			return f.beliefs().Update(fkTenant, &entity.BeliefNode{ID: "b", Title: "New", Slug: "b", Scale: "yn"})
		}, readBelief, "New"},
		{"belief delete", "COMMIT", func(f *tursoFixture) error { return f.beliefs().Delete(fkTenant, "b") }, readBelief, gone},
		{"epinet update", "UPDATE epinets", func(f *tursoFixture) error {
			return f.epinets().Update(fkTenant, &entity.EpinetNode{ID: "e", Title: "New"})
		}, readEpinet, "New"},
		{"epinet delete", "DELETE FROM epinets", func(f *tursoFixture) error { return f.epinets().Delete(fkTenant, "e") }, readEpinet, gone},
		{"tractstack update", "UPDATE tractstacks", func(f *tursoFixture) error {
			return f.tractStacks().Update(fkTenant, &entity.TractStackNode{ID: "ts2", Title: "New", Slug: "ts2"})
		}, readTractStack, "New"},
		{"tractstack delete", "COMMIT", func(f *tursoFixture) error { return f.tractStacks().Delete(fkTenant, "ts2") }, readTractStack, gone},
		{"file delete", "COMMIT", func(f *tursoFixture) error { return f.files().Delete(fkTenant, "f2") }, readFile, gone},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newTursoFixture(t)
			for _, statement := range []string{
				`INSERT INTO resources (id, title, slug, oneliner, options_payload) VALUES ('r', 'R', 'r', '', '{}')`,
				`INSERT INTO menus (id, title, theme, options_payload) VALUES ('m', 'M', 't', '[]')`,
				`INSERT INTO beliefs (id, title, slug, scale) VALUES ('b', 'B', 'b', 'yn')`,
				`INSERT INTO epinets (id, title, options_payload) VALUES ('e', 'E', '[]')`,
				`INSERT INTO tractstacks (id, title, slug) VALUES ('ts2', 'TS2', 'ts2')`,
				`INSERT INTO files (id, filename, alt_description, url) VALUES ('f2', 'f2.webp', '', '/media/images/f2.webp')`,
			} {
				if _, err := f.local.Exec(statement); err != nil {
					t.Fatal(err)
				}
			}
			before, err := c.read(f)
			if err != nil || before == c.want || before == gone {
				t.Fatalf("before = %q, %v", before, err)
			}

			shortQueries(t, 500*time.Millisecond)
			f.srv.StallAfter(c.lost)
			err = c.write(f)
			f.srv.StallAfter("")
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("write = %v, want the deadline", err)
			}
			database.QueryTimeout = 10 * time.Second
			if got, err := c.read(f); err != nil || got != c.want {
				t.Errorf("after the lost answer = %q, %v; want %q", got, err, c.want)
			}
		})
	}
}

func (f *tursoFixture) resources() *content.ResourceRepository {
	return content.NewResourceRepository(f.db, f.cache, f.logger, f.fts)
}

func (f *tursoFixture) menus() *content.MenuRepository {
	return content.NewMenuRepository(f.db, f.cache, f.logger)
}

func (f *tursoFixture) beliefs() *content.BeliefRepository {
	return content.NewBeliefRepository(f.db, f.cache, f.logger)
}

func (f *tursoFixture) epinets() *content.EpinetRepository {
	return content.NewEpinetRepository(f.db, f.cache, f.logger)
}

func (f *tursoFixture) tractStacks() *content.TractStackRepository {
	return content.NewTractStackRepository(f.db, f.cache, f.logger)
}

func (f *tursoFixture) files() *content.ImageFileRepository {
	return content.NewImageFileRepository(f.db, f.cache, f.logger)
}

// shown is what a reader of a node sees: one line, or "(gone)".
func shown[T any](node *T, err error, line func(*T) string) (string, error) {
	if err != nil || node == nil {
		return "(gone)", err
	}
	return line(node), nil
}

func readPane(f *tursoFixture) (string, error) {
	n, err := f.panes().FindByID(fkTenant, "p2")
	return shown(n, err, func(n *entity.PaneNode) string { return n.Title })
}

func readPage(f *tursoFixture) (string, error) {
	n, err := f.pages().FindByID(fkTenant, "sf")
	return shown(n, err, func(n *entity.StoryFragmentNode) string { return fmt.Sprint(n.Title, " ", n.PaneIDs) })
}

func readResource(f *tursoFixture) (string, error) {
	n, err := f.resources().FindByID(fkTenant, "r")
	return shown(n, err, func(n *entity.ResourceNode) string { return fmt.Sprint(n.Title, " ", n.OptionsPayload) })
}

func readMenu(f *tursoFixture) (string, error) {
	n, err := f.menus().FindByID(fkTenant, "m")
	return shown(n, err, func(n *entity.MenuNode) string { return n.Title })
}

func readBelief(f *tursoFixture) (string, error) {
	n, err := f.beliefs().FindByID(fkTenant, "b")
	return shown(n, err, func(n *entity.BeliefNode) string { return n.Title })
}

func readEpinet(f *tursoFixture) (string, error) {
	n, err := f.epinets().FindByID(fkTenant, "e")
	return shown(n, err, func(n *entity.EpinetNode) string { return n.Title })
}

func readTractStack(f *tursoFixture) (string, error) {
	n, err := f.tractStacks().FindByID(fkTenant, "ts2")
	return shown(n, err, func(n *entity.TractStackNode) string { return n.Title })
}

func readFile(f *tursoFixture) (string, error) {
	n, err := f.files().FindByID(fkTenant, "f2")
	return shown(n, err, func(n *entity.ImageFileNode) string { return n.Filename })
}
