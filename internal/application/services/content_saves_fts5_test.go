//go:build fts5

package services

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	pdb "github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
)

// A page save that fails anywhere leaves the page, its panes, topics and description, and a
// page create that fails leaves no page, so the same slug can be tried again.
func TestPageSavesAreAllOrNothing(t *testing.T) {
	x := newSavesTest(t)
	x.want("first save", x.savePage("First", []string{"a", "b"}, []string{"one"}), nil)
	x.exec(`CREATE TRIGGER no_topic BEFORE INSERT ON storyfragment_has_topic WHEN (SELECT title FROM storyfragment_topics WHERE id = NEW.topic_id) = 'bad' BEGIN SELECT RAISE(ABORT, 'forced'); END`)
	x.exec(`CREATE TRIGGER no_text BEFORE UPDATE ON storyfragment_details WHEN NEW.description = 'About Bad' BEGIN SELECT RAISE(ABORT, 'forced'); END`)
	for name, save := range map[string]func() error{
		"topic":          func() error { return x.savePage("New", []string{"b"}, []string{"bad"}) },
		"description":    func() error { return x.savePage("Bad", []string{"b"}, []string{"two"}) },
		"duplicate pane": func() error { return x.savePage("New", []string{"b", "b"}, []string{"two"}) },
		"missing pane":   func() error { return x.savePage("New", []string{"b", "gone"}, []string{"two"}) },
	} {
		if err := save(); err == nil {
			t.Errorf("%s: the save passed", name)
		}
		x.want(name+": stored", x.stored(`SELECT title FROM storyfragments WHERE id = 'sf'`)+" "+
			x.stored(`SELECT pane_id FROM storyfragment_panes WHERE storyfragment_id = 'sf' ORDER BY weight`)+" "+
			x.stored(`SELECT title FROM storyfragment_topics`)+" "+x.stored(`SELECT description FROM storyfragment_details`), "First a b one About First")
		x.want(name+": served", x.page("sf"), "First[a b]")
		x.want(name+": in the map", x.inMap("sf"), "First")
	}

	page := &content.StoryFragmentNode{ID: "new", Title: "New", Slug: "new", TractStackID: "ts", PaneIDs: []string{"a", "gone"}, Created: time.Now().UTC()}
	if err := x.pages.Create(x.ctx, page); err == nil {
		t.Error("a page with a missing pane was created")
	}
	x.want("pages of the failed create", x.stored(`SELECT id FROM storyfragments WHERE id = 'new'`), "")
	page.PaneIDs = []string{"b", "a"}
	x.want("the next try", x.pages.Create(x.ctx, page), nil)
	x.want("new page", x.page("new")+x.inMap("new"), "New[b a]New")
	if registry, _ := x.ctx.CacheManager.GetStoryfragmentBeliefRegistry(x.ctx.TenantID, "new"); registry == nil || len(registry.PaneBeliefPayloads) != 1 {
		t.Errorf("the new page's rules = %+v, want those of pane a", registry)
	}
}

// Panes are saved five to a transaction. A batch that fails leaves none of its panes and ends
// the save; the batches before it stay, and the same save can be sent again.
func TestPanesAreSavedInBatches(t *testing.T) {
	x := newSavesTest(t)
	var panes []map[string]any
	for i := range 12 {
		panes = append(panes, paneBody(fmt.Sprintf("n%02d", i), "same", "First"))
	}
	x.srv.Forget()
	x.want("12 new panes", x.savePanes(panes...), nil)
	x.want("transactions", x.seen("BEGIN"), 3)
	x.want("map builds", x.seen("UNION ALL"), 0)
	x.want("slugs", x.stored(`SELECT slug FROM panes WHERE id LIKE 'n%' ORDER BY id`),
		"same same-2 same-3 same-4 same-5 same-6 same-7 same-8 same-9 same-10 same-11 same-12")

	titles := func() string {
		return x.stored(`SELECT count(*) FROM panes WHERE id LIKE 'n%' GROUP BY title ORDER BY title`)
	}
	for i := range panes {
		panes[i] = paneBody(fmt.Sprintf("n%02d", i), fmt.Sprintf("own-%d", i), "Second")
	}
	if _, err := x.panes.GetByIDs(x.ctx, []string{"n00", "n05"}); err != nil {
		t.Fatal(err)
	}
	x.exec(`CREATE TRIGGER refuse BEFORE UPDATE ON panes WHEN NEW.id = 'n08' BEGIN SELECT RAISE(ABORT, 'forced'); END`)
	if err := x.savePanes(panes...); err == nil || !strings.Contains(err.Error(), "saved 5 of 12 panes") {
		t.Errorf("the ninth pane refused: %v, want what was saved", err)
	}
	x.want("first and second titles", titles(), "7 5")
	served := func(id string) string {
		pane, err := x.panes.GetByID(x.ctx, id)
		if err != nil || pane == nil {
			t.Fatalf("%s: %v", id, err)
		}
		return pane.Title
	}
	x.want("served", served("n00")+" "+served("n05"), "Second First")
	x.exec(`DROP TRIGGER refuse`)
	x.want("sent again", x.savePanes(panes...), nil)
	x.want("titles", titles(), "12")
	x.want("markdown rows", x.stored(`SELECT count(*) FROM markdowns`), "12")

	// A pane that keeps its slug is not its own rival; one that another has gets the next.
	x.want("slug kept", x.savePanes(paneBody("n00", "own-0", "Third"), paneBody("n01", "own-0", "Third")), nil)
	x.want("slugs", x.stored(`SELECT slug FROM panes WHERE id IN ('n00', 'n01') ORDER BY id`), "own-0 own-0-2")

	// Nothing is sent when one pane cannot be saved at all.
	x.srv.Forget()
	if err := x.savePanes(paneBody("n02", "own-2", "Fourth"), paneBody("n03", "own-3", "")); err == nil {
		t.Error("a pane without a title was saved")
	}
	x.want("transactions of a refused save", x.seen("BEGIN"), 0)
}

// A stall inside a batch ends at the method's limit and leaves nothing of the batch.
func TestBatchEndsAtTheDeadline(t *testing.T) {
	x := newSavesTest(t)
	old := pdb.QueryTimeout
	pdb.QueryTimeout = 400 * time.Millisecond
	defer func() { pdb.QueryTimeout = old }()
	x.srv.Stall("UPDATE panes")
	err := x.savePanes(paneBody("n", "n", "New"), paneBody("b", "b", "New"))
	x.srv.Stall("")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want the deadline", err)
	}
	x.want("stored", x.stored(`SELECT title FROM panes ORDER BY id`), "A B")
}

// A save that landed although its answer was lost is an error to the editor, and everybody
// reads what was stored, the content map included. Saving again works.
func TestLostCommitIsReadFromTheDatabase(t *testing.T) {
	x := newSavesTest(t)
	x.want("map before", x.inMap("b")+x.page("sf"), "BPage[a b]")
	for range 2 {
		if _, err := x.view("page"); err != nil {
			t.Fatal(err)
		}
	}
	save := func() error { return x.savePanes(paneBody("b", "b", "Landed"), paneBody("n", "b", "New")) }
	if err := x.lostAnswer("COMMIT", save); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the deadline", err)
	}
	x.want("panes in the map", x.inMap("b")+" "+x.inMap("n"), "Landed New")
	html, err := x.view("page")
	if err != nil || !strings.Contains(html, "Landed") {
		t.Errorf("the page shows %q, %v", html, err)
	}
	x.want("sent again", save(), nil)
	x.want("slugs", x.stored(`SELECT slug FROM panes WHERE id IN ('b', 'n') ORDER BY id`), "b b-2")

	savePage := func() error { return x.savePage("Landed", []string{"b", "a"}, []string{"x"}) }
	if err := x.lostAnswer("COMMIT", savePage); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the deadline", err)
	}
	x.want("page", x.page("sf")+x.inMap("sf"), "Landed[b a]Landed")
	menu := func() error { return x.menus.Create(x.ctx, &content.MenuNode{ID: "m3", Title: "Third", Theme: "t"}) }
	if _, err := x.menus.GetAllIDs(x.ctx); err != nil {
		t.Fatal(err)
	}
	if err := x.lostAnswer("INSERT INTO menus", menu); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the deadline", err)
	}
	ids, err := x.menus.GetAllIDs(x.ctx)
	x.want("menus", fmt.Sprint(len(ids), err, x.inMap("m3")), "3 <nil>Third")
}

// Editors who save at the same moment wait for each other; none is refused.
func TestSavesAtOnce(t *testing.T) {
	x := newSavesTest(t)
	x.srv.Latency(time.Millisecond)
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Go(func() {
			if err := x.savePanes(paneBody("a", "a", fmt.Sprint("Editor", i)), paneBody(fmt.Sprint("n", i), "same", "New")); err != nil {
				t.Error(err)
			}
			if err := x.savePage(fmt.Sprint("Editor", i), []string{"a", "b"}, []string{fmt.Sprint("topic", i)}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	pane, err := x.panes.GetByID(x.ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	x.want("served pane", pane.Title, x.stored(`SELECT title FROM panes WHERE id = 'a'`))
	x.want("served page", x.page("sf"), x.stored(`SELECT title FROM storyfragments WHERE id = 'sf'`)+"[a b]")
	slugs := strings.Fields(x.stored(`SELECT slug FROM panes WHERE slug LIKE 'same%'`))
	slices.Sort(slugs)
	x.want("slugs", slugs, "[same same-2 same-3 same-4 same-5 same-6]")
}

// Whoever saved finds it in the map, also when a build was under way or saves came at once.
func TestMapHoldsEveryEarlierWrite(t *testing.T) {
	x := newSavesTest(t)
	build := func() error { _, _, err := x.maps.GetContentMap(x.ctx, "", x.ctx.CacheManager, true); return err }
	x.during("UNION ALL", build, func() error {
		err := x.menus.Update(x.ctx, &content.MenuNode{ID: "m2", Title: "Newer", Theme: "t"})
		x.want("map after the save", x.inMap("m2"), "Newer")
		return err
	})
	x.want("map after the old build", x.inMap("m2"), "Newer")

	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			id := fmt.Sprint("menu", i)
			if err := x.menus.Create(x.ctx, &content.MenuNode{ID: id, Title: "T" + id, Theme: "t"}); err != nil {
				t.Error(err)
			}
			x.want("own menu", x.inMap(id), "T"+id)
		})
	}
	wg.Wait()
}

// An import of many items builds no map; the next readers share one build. A build that
// stalls holds them once, not one after the other.
func TestMapIsBuiltByItsReaders(t *testing.T) {
	x := newSavesTest(t)
	x.inMap("a")
	category := "youtube-video"
	x.srv.Forget()
	for i := range 50 {
		id := fmt.Sprint("video", i)
		if err := x.resources.Create(x.ctx, &content.ResourceNode{ID: id, Title: id, Slug: id, CategorySlug: &category, OptionsPayload: map[string]any{}}, nil); err != nil {
			t.Fatal(err)
		}
	}
	x.want("builds of 50 imports", x.seen("UNION ALL"), 0)
	x.srv.Latency(30 * time.Millisecond)
	var wg sync.WaitGroup
	readers := func(check func(title string)) {
		for range 10 {
			wg.Go(func() { check(x.inMap("video49")) })
		}
		wg.Wait()
	}
	readers(func(title string) { x.want("a search during the build", title, "video49") })
	x.srv.Latency(0)
	x.want("builds of 10 readers", x.seen("UNION ALL"), 1)
	x.want("last import", x.inMap("video49"), "video49")

	x.want("save", x.menus.Update(x.ctx, &content.MenuNode{ID: "m", Title: "Z", Theme: "t"}), nil)
	old := pdb.QueryTimeout
	pdb.QueryTimeout = 300 * time.Millisecond
	defer func() { pdb.QueryTimeout = old }()
	x.srv.Stall("UNION ALL")
	start := time.Now()
	readers(func(string) {})
	if took := time.Since(start); took > 1500*time.Millisecond {
		t.Errorf("10 readers of a stalled build waited %v", took)
	}
	x.srv.Stall("")
	x.want("map after the stall", x.inMap("m"), "Z")
}

// Cached pages show an edited menu and a moved home page at once, and views do not write
// into the cached page (run with -race).
func TestCachedPagesShowMenuAndHomeChanges(t *testing.T) {
	x := newSavesTest(t)
	x.exec(`UPDATE panes SET options_payload = '{"codeHookTarget":"hero","codeHookPayload":{"options":"{}"}}' WHERE id = 'b'`)
	show := func() string {
		page, err := x.pages.GetBySlug(x.ctx, "page")
		if err != nil || page == nil {
			t.Fatal(err)
		}
		page = x.enriched(page)
		return fmt.Sprint(page.Menu.NodeType, " ", page.Menu.Title, " ", page.IsHome, " ", page.CodeHookTargets["b"])
	}
	x.want("page", show(), "Menu Menu true hero")
	cached, _ := x.ctx.CacheManager.GetStoryFragment(x.ctx.TenantID, "sf")
	if cached == nil || cached.Menu != nil || cached.IsHome || cached.CodeHookTargets != nil {
		t.Errorf("the cached page was written to: %+v", cached)
	}
	x.want("menu edit", x.menus.Update(x.ctx, &content.MenuNode{ID: "m", Title: "New menu", Theme: "t"}), nil)
	x.want("page after the menu edit", show(), "Menu New menu true hero")
	x.ctx.Config.BrandConfig.HomeSlug = "other"
	x.want("page after the home change", show(), "Menu New menu false hero")
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { show() })
	}
	wg.Wait()
}

// A deleted pane leaves every cached page that held it, and their rules are rebuilt.
func TestDeletedPaneLeavesCachedPages(t *testing.T) {
	x := newSavesTest(t)
	x.want("pages", x.page("sf")+x.page("sf2"), "Page[a b]Other[a]")
	x.want("delete", x.panes.BulkDelete(x.ctx, []string{"a"}), nil)
	x.want("pages without a", x.page("sf")+x.page("sf2"), "Page[b]Other[]")
	x.want("registry rebuilds", len(x.jobs), 2)
	if err := x.lostAnswer("COMMIT", func() error { return x.panes.BulkDelete(x.ctx, []string{"b"}) }); err == nil {
		t.Error("a delete without an answer passed")
	}
	x.want("page after the lost delete", x.page("sf"), "Page[]")
}

// A list of ids holds what was added, whoever added it and whether the list was loaded.
func TestIDListsAreComplete(t *testing.T) {
	x := newSavesTest(t)
	count := func(ids []string, err error) int {
		if err != nil {
			t.Fatal(err)
		}
		return len(ids)
	}
	x.want("menu", x.menus.Create(x.ctx, &content.MenuNode{ID: "m3", Title: "Third", Theme: "t"}), nil)
	x.want("menus", count(x.menus.GetAllIDs(x.ctx)), 3)
	x.want("pane", x.savePanes(paneBody("n", "n", "New")), nil)
	x.want("panes", count(x.panes.GetAllIDs(x.ctx)), 3)
	x.want("pane deleted", x.panes.BulkDelete(x.ctx, []string{"n"}), nil)
	x.want("panes", count(x.panes.GetAllIDs(x.ctx)), 2)

	x.exec(`INSERT INTO resources (id, title, slug, category_slug, oneliner, options_payload) VALUES ('r', 'R', 'r', 'product', '', '{}')`)
	x.want("resources", count(x.resources.GetAllIDs(x.ctx)), 1)
	_, err := x.resources.UpsertShopifyResource(x.ctx, &content.ResourceNode{Title: "Synced", Slug: "product-synced", OptionsPayload: map[string]any{"gid": "gid://1", "shopifyData": "{}"}})
	x.want("sync", err, nil)
	x.want("resources with the synced product", count(x.resources.GetAllIDs(x.ctx)), 2)
	products, err := x.resources.GetByCategory(x.ctx, "product")
	x.want("products", fmt.Sprint(len(products), err), "2 <nil>")

	x.want("rename", x.beliefs.Update(x.ctx, &content.BeliefNode{ID: "tea", Title: "Tea", Slug: "coffee", Scale: "yn"}), nil)
	old, _ := x.ctx.BeliefRepo().FindIDBySlug(x.ctx.TenantID, "tea")
	renamed, _ := x.ctx.BeliefRepo().FindIDBySlug(x.ctx.TenantID, "coffee")
	x.want("belief by its old and its new slug", old+"|"+renamed, "|tea")
}

// A section that waits for an answer stays hidden: at the first view, during saves, after an
// idle day, after a site restore and when the rules cannot be read.
func TestHiddenSectionsStayHidden(t *testing.T) {
	x := newSavesTest(t)
	shown := func() bool {
		html, err := x.view("other") // holds only the hidden pane
		return err == nil && html != "" && !strings.HasPrefix(html, `<div style="display:none`)
	}
	x.want("first view", shown(), false)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					if shown() {
						t.Error("a hidden section was shown while its rules were rebuilt")
						return
					}
				}
			}
		})
	}
	for range 30 {
		x.want("rebuild", x.rebuildRegistry("sf2"), nil)
	}
	close(stop)
	wg.Wait()

	state, err := x.ctx.CacheManager.GetTenantUserStateCache(x.ctx.TenantID)
	if err != nil {
		t.Fatal(err)
	}
	state.MetadataMu.Lock()
	state.LastLoaded = time.Now().UTC().Add(-25 * time.Hour)
	state.MetadataMu.Unlock()
	x.want("after an idle day", shown(), false)
	x.ctx.CacheManager.InvalidateTenant(x.ctx.TenantID)
	x.want("after a site restore", shown(), false)

	// The page is cached, its rules and its panes are not, and the database refuses them once.
	x.ctx.CacheManager.InvalidateTenant(x.ctx.TenantID)
	if _, err := x.pages.GetBySlug(x.ctx, "other"); err != nil {
		t.Fatal(err)
	}
	x.exec(`ALTER TABLE panes RENAME TO panes_away`)
	if html, _, err := x.fragments.GenerateFragmentBatch(x.ctx, []string{"a"}, "", "sf2"); err == nil {
		t.Errorf("a page whose rules cannot be read was rendered: %v", html)
	}
	if html, err := x.fragments.GenerateFragment(x.ctx, "a", "", "sf2"); err == nil {
		t.Errorf("a pane whose rules cannot be read was rendered: %v", html)
	}
	x.exec(`ALTER TABLE panes_away RENAME TO panes`)
	x.want("once they can", shown(), false)

	x.want("delete", x.pages.Delete(x.ctx, "sf2"), nil)
	if _, found := x.ctx.CacheManager.GetStoryfragmentBeliefRegistry(x.ctx.TenantID, "sf2"); found {
		t.Error("the rules of a deleted page are still cached")
	}
	html, err := x.view("other")
	x.want("a deleted page", fmt.Sprint(html, err), "<nil>")
}

// A belief that a page uses is never listed as unused because the page's rules are not cached.
func TestUsedBeliefIsNeverListedAsUnused(t *testing.T) {
	x := newSavesTest(t)
	uses, err := NewOrphanAnalysisService(x.ctx.Logger).scanBeliefDependenciesFromCache(x.ctx, x.ctx.CacheManager)
	x.want("uses", fmt.Sprint(slices.Contains(uses["tea"], "a"), err), "true <nil>")
}

// A saved page shows its new text at the next view, and the other pages are not read again.
func TestSaveLeavesOtherPagesCached(t *testing.T) {
	x := newSavesTest(t)
	view := func(slug, want string) {
		t.Helper()
		if html, err := x.view(slug); err != nil || !strings.Contains(html, want) {
			t.Errorf("%s shows %q, %v; want %q", slug, html, err, want)
		}
	}
	view("page", "pane-b")
	view("other", "pane-a")
	x.srv.Forget()
	view("page", "pane-b")
	view("other", "pane-a")
	x.want("requests of cached pages", x.seen(), 0)

	x.want("save", x.savePanes(paneBody("b", "b", "Fresh words")), nil)
	x.srv.Forget()
	view("other", "pane-a")
	x.want("requests of another page after a pane save", x.seen(), 0)
	view("page", "Fresh words")
	x.want("save", x.savePage("Page", []string{"b"}, nil), nil)
	x.srv.Forget()
	view("other", "pane-a")
	view("page", "Fresh words")
	x.want("reads of pages and panes after a page save", x.seen("FROM panes", "FROM storyfragments WHERE id", "FROM menus"), 0)

	// A page found by its slug is found by its new one, and the old one is free.
	menu := "m"
	x.want("new slug", x.pages.UpdateComplete(x.ctx, &content.StoryFragmentCompletePayload{StoryFragmentNode: content.StoryFragmentNode{ID: "sf", Title: "Page", Slug: "moved", TractStackID: "ts", MenuID: &menu, PaneIDs: []string{"b"}}}), nil)
	view("moved", "Fresh words")
	html, err := x.view("page")
	x.want("the old slug", fmt.Sprint(html, err), "<nil>")
}

// A read that had its answer before a save, and uses it after, leaves nothing old behind.
func TestReadsUnderWayDuringASave(t *testing.T) {
	menu := func(x *savesTest) func() error {
		return func() error { return x.menus.Update(x.ctx, &content.MenuNode{ID: "m", Title: "New", Theme: "t"}) }
	}
	addMenu := func(x *savesTest) func() error {
		return func() error { return x.menus.Create(x.ctx, &content.MenuNode{ID: "m3", Title: "New", Theme: "t"}) }
	}
	page := func(x *savesTest) func() error {
		return func() error { return x.savePage("New", []string{"b"}, nil) }
	}
	pane := func(x *savesTest) func() error {
		return func() error { return x.savePanes(paneBody("b", "b", "New")) }
	}
	for name, c := range map[string]struct {
		match string
		save  func(x *savesTest) func() error
		read  func(x *savesTest) (string, error)
		want  string
	}{
		"menu": {"FROM menus WHERE id", menu, func(x *savesTest) (string, error) {
			menu, err := x.menus.GetByID(x.ctx, "m")
			return menu.Title, err
		}, "New"},
		"menus": {"FROM menus WHERE id IN", menu, func(x *savesTest) (string, error) {
			menus, err := x.menus.GetByIDs(x.ctx, []string{"m"})
			return menus[0].Title, err
		}, "New"},
		"menu list": {"SELECT id FROM menus", addMenu, func(x *savesTest) (string, error) {
			ids, err := x.menus.GetAllIDs(x.ctx)
			return fmt.Sprint(len(ids)), err
		}, "3"},
		"page": {"FROM storyfragments WHERE id", page, func(x *savesTest) (string, error) {
			page, err := x.pages.GetByID(x.ctx, "sf")
			return page.Title, err
		}, "New"},
		"pane": {"FROM panes WHERE id", pane, func(x *savesTest) (string, error) {
			pane, err := x.panes.GetByID(x.ctx, "b")
			return pane.Title, err
		}, "New"},
		"HTML": {"FROM panes WHERE id", pane, func(x *savesTest) (string, error) {
			html, err := x.fragments.GenerateFragment(x.ctx, "b", "", "")
			return fmt.Sprint(strings.Contains(html, "New")), err
		}, "true"},
		"HTML of a page": {"FROM panes WHERE id = ", pane, func(x *savesTest) (string, error) {
			html, _, err := x.fragments.GenerateFragmentBatch(x.ctx, []string{"b"}, "", "")
			return fmt.Sprint(strings.Contains(html["b"], "New")), err
		}, "true"},
		"rules": {"FROM panes WHERE id IN", func(x *savesTest) func() error {
			return func() error {
				if err := x.savePanes(paneBody("a", "a", "New")); err != nil { // no longer waits for an answer
					return err
				}
				return x.rebuildRegistry("sf2")
			}
		}, func(x *savesTest) (string, error) {
			registry, err := x.registry.Of(x.ctx, "sf2")
			return fmt.Sprint(len(registry.PaneBeliefPayloads)), err
		}, "0"},
		"unused content": {"FROM file_panes", func(x *savesTest) func() error {
			return func() error {
				return x.panes.BulkUpdateFilePaneRelationships(x.ctx, map[string][]string{"b": {"f"}})
			}
		}, func(x *savesTest) (string, error) {
			service := NewOrphanAnalysisService(x.ctx.Logger)
			analysis, _, cached := x.ctx.CacheManager.GetOrphanAnalysis(x.ctx.TenantID)
			if !cached {
				service.computeOrphanAnalysisParallel(x.ctx, x.ctx.CacheManager)
				analysis, _, cached = x.ctx.CacheManager.GetOrphanAnalysis(x.ctx.TenantID)
			}
			if !cached {
				return "not kept", nil
			}
			return fmt.Sprint(analysis.Files["f"]), nil
		}, "[b]"},
	} {
		t.Run(name, func(t *testing.T) {
			x := newSavesTest(t)
			x.exec(`INSERT INTO files (id, filename, alt_description, url) VALUES ('f', 'f.webp', '', '/media/images/f.webp')`)
			x.during(c.match, func() error { _, err := c.read(x); return err }, c.save(x))
			got, err := c.read(x)
			x.want("after the save", fmt.Sprint(got, err), fmt.Sprint(c.want, error(nil)))
		})
	}
}

// Saved panes have the rules of their pages rebuilt. When the queue is full or a rebuild
// fails, the old rules are dropped, and the next view builds them.
func TestOldRulesDoNotOutliveASave(t *testing.T) {
	x := newSavesTest(t)
	rules := func() bool {
		_, found := x.ctx.CacheManager.GetStoryfragmentBeliefRegistry(x.ctx.TenantID, "sf2")
		return found
	}
	x.want("rebuild", x.rebuildRegistry("sf2"), nil)
	x.want("save", x.savePanes(paneBody("a", "a", "New"), paneBody("b", "b", "New")), nil)
	x.want("rebuilds of two pages", len(x.jobs), 2)
	x.want("rules serve until then", rules(), true)
	for len(x.jobs) < cap(x.jobs) {
		x.jobs <- rebuildJob{}
	}
	x.want("save", x.savePanes(paneBody("a", "a", "Newer")), nil)
	x.want("rules after a full queue", rules(), false)

	x.want("rebuild", x.rebuildRegistry("sf2"), nil)
	x.ctx.CacheManager.InvalidatePane(x.ctx.TenantID, "a")
	x.exec(`ALTER TABLE panes RENAME TO panes_away`)
	x.want("a rebuild that cannot read failed", x.rebuildRegistry("sf2") != nil, true)
	x.want("rules after it", rules(), false)
	target := "hero"
	shown := x.registry.ComputeCodeHookVisibility(x.ctx, "", &content.StoryFragmentNode{ID: "sf2", PaneIDs: []string{"a"}, CodeHookTargets: map[string]string{"a": target}}, nil)
	x.want("code hooks shown without rules", len(shown), 0)
}
