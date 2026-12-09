package stores_test

import (
	"slices"
	"sync"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
)

// Every kind of content follows one rule: a read that began before a write stores nothing, a
// read that began after it does, and a write drops the item and the list of its kind.
func TestReadsFillTheCacheOnlyWhenNothingWasWritten(t *testing.T) {
	const tenant = "default"
	type version = types.ContentVersion
	cm := manager.NewManager(nil)
	cm.InitializeTenant(tenant)
	found := func(_ any, ok bool) bool { return ok }
	category, page := []string{"1"}, &content.StoryFragmentNode{ID: "1", PaneIDs: []string{"9", "8"}}
	for name, kind := range map[string]struct {
		set   func(since version)
		get   func() bool
		write func()
	}{
		"tractstack": {func(v version) { cm.SetTractStack(tenant, &content.TractStackNode{ID: "1"}, v) }, func() bool { n, ok := cm.GetTractStack(tenant, "1"); return found(n, ok) }, func() { cm.InvalidateTractStack(tenant, "1") }},
		"page":       {func(v version) { cm.SetStoryFragment(tenant, page, v) }, func() bool { n, ok := cm.GetStoryFragment(tenant, "1"); return found(n, ok) }, func() { cm.InvalidateStoryFragment(tenant, "1") }},
		"page of a deleted pane": {func(v version) { cm.SetStoryFragment(tenant, page, v) }, func() bool { n, ok := cm.GetStoryFragment(tenant, "1"); return found(n, ok) },
			func() { cm.InvalidateDeletedPanes(tenant, []string{"7", "8"}) }},
		"pane":            {func(v version) { cm.SetPane(tenant, &content.PaneNode{ID: "1"}, v) }, func() bool { n, ok := cm.GetPane(tenant, "1"); return found(n, ok) }, func() { cm.InvalidatePane(tenant, "1") }},
		"deleted pane":    {func(v version) { cm.SetPane(tenant, &content.PaneNode{ID: "1"}, v) }, func() bool { n, ok := cm.GetPane(tenant, "1"); return found(n, ok) }, func() { cm.InvalidateDeletedPanes(tenant, []string{"1"}) }},
		"menu":            {func(v version) { cm.SetMenu(tenant, &content.MenuNode{ID: "1"}, v) }, func() bool { n, ok := cm.GetMenu(tenant, "1"); return found(n, ok) }, func() { cm.InvalidateMenu(tenant, "1") }},
		"resource":        {func(v version) { cm.SetResource(tenant, &content.ResourceNode{ID: "1"}, v) }, func() bool { n, ok := cm.GetResource(tenant, "1"); return found(n, ok) }, func() { cm.InvalidateResource(tenant, "1") }},
		"resource fields": {func(v version) { cm.SetResource(tenant, &content.ResourceNode{ID: "1"}, v) }, func() bool { n, ok := cm.GetResource(tenant, "1"); return found(n, ok) }, func() { cm.InvalidateResourceFields(tenant, "1") }},
		"belief":          {func(v version) { cm.SetBelief(tenant, &content.BeliefNode{ID: "1"}, v) }, func() bool { n, ok := cm.GetBelief(tenant, "1"); return found(n, ok) }, func() { cm.InvalidateBelief(tenant, "1") }},
		"epinet":          {func(v version) { cm.SetEpinet(tenant, &content.EpinetNode{ID: "1"}, v) }, func() bool { n, ok := cm.GetEpinet(tenant, "1"); return found(n, ok) }, func() { cm.InvalidateEpinet(tenant, "1") }},
		"file":            {func(v version) { cm.SetFile(tenant, &content.ImageFileNode{ID: "1"}, v) }, func() bool { n, ok := cm.GetFile(tenant, "1"); return found(n, ok) }, func() { cm.InvalidateFile(tenant, "1") }},

		"tractstacks": {func(v version) { cm.SetAllTractStackIDs(tenant, category, v) }, func() bool { n, ok := cm.GetAllTractStackIDs(tenant); return found(n, ok) }, func() { cm.InvalidateTractStack(tenant, "2") }},
		"pages":       {func(v version) { cm.SetAllStoryFragmentIDs(tenant, category, v) }, func() bool { n, ok := cm.GetAllStoryFragmentIDs(tenant); return found(n, ok) }, func() { cm.InvalidateStoryFragment(tenant, "2") }},
		"panes":       {func(v version) { cm.SetAllPaneIDs(tenant, category, v) }, func() bool { n, ok := cm.GetAllPaneIDs(tenant); return found(n, ok) }, func() { cm.InvalidatePane(tenant, "2") }},
		"panes less the deleted": {func(v version) { cm.SetAllPaneIDs(tenant, category, v) }, func() bool { n, ok := cm.GetAllPaneIDs(tenant); return found(n, ok) },
			func() { cm.InvalidateDeletedPanes(tenant, []string{"2"}) }},
		"menus":     {func(v version) { cm.SetAllMenuIDs(tenant, category, v) }, func() bool { n, ok := cm.GetAllMenuIDs(tenant); return found(n, ok) }, func() { cm.InvalidateMenu(tenant, "2") }},
		"resources": {func(v version) { cm.SetAllResourceIDs(tenant, category, v) }, func() bool { n, ok := cm.GetAllResourceIDs(tenant); return found(n, ok) }, func() { cm.InvalidateResource(tenant, "2") }},
		"category":  {func(v version) { cm.SetCategoryIDs(tenant, "c", category, v) }, func() bool { n, ok := cm.GetResourcesByCategory(tenant, "c"); return found(n, ok) }, func() { cm.InvalidateResource(tenant, "2") }},
		"beliefs":   {func(v version) { cm.SetAllBeliefIDs(tenant, category, v) }, func() bool { n, ok := cm.GetAllBeliefIDs(tenant); return found(n, ok) }, func() { cm.InvalidateBelief(tenant, "2") }},
		"epinets":   {func(v version) { cm.SetAllEpinetIDs(tenant, category, v) }, func() bool { n, ok := cm.GetAllEpinetIDs(tenant); return found(n, ok) }, func() { cm.InvalidateEpinet(tenant, "2") }},
		"files":     {func(v version) { cm.SetAllFileIDs(tenant, category, v) }, func() bool { n, ok := cm.GetAllFileIDs(tenant); return found(n, ok) }, func() { cm.InvalidateFile(tenant, "2") }},
		"page slug": {func(v version) { cm.SetPageSlug(tenant, "s", "1", v) }, func() bool { n, ok := cm.GetContentBySlug(tenant, "page:s"); return found(n, ok) }, func() { cm.InvalidateStoryFragment(tenant, "2") }},
		"map": {func(v version) { cm.SetFullContentMap(tenant, []types.FullContentMapItem{{ID: "1"}}, v) }, func() bool { n, ok := cm.GetFullContentMap(tenant); return found(n, ok) },
			func() { cm.InvalidateFile(tenant, "2") }},
		"unused content": {func(v version) { cm.SetOrphanAnalysis(tenant, &types.OrphanAnalysisPayload{}, "e", v) }, func() bool { n, _, ok := cm.GetOrphanAnalysis(tenant); return found(n, ok) },
			func() { cm.InvalidatePane(tenant, "2") }},
	} {
		for writer, write := range map[string]func(){"its write": kind.write, "a site restore": func() { cm.InvalidateTenant(tenant) }} {
			before := cm.ContentVersion(tenant)
			write()
			kind.set(before)
			if kind.get() {
				t.Errorf("%s: a read from before %s was cached", name, writer)
			}
			kind.set(cm.ContentVersion(tenant))
			if !kind.get() {
				t.Errorf("%s: a read from after %s was not cached", name, writer)
			}
			write()
			if kind.get() {
				t.Errorf("%s: still cached after %s", name, writer)
			}
		}
	}

	// A write to a resource's own fields keeps the lists and the map; another pane keeps its page.
	now := cm.ContentVersion(tenant)
	cm.SetFullContentMap(tenant, []types.FullContentMapItem{{ID: "1"}}, now)
	cm.SetAllResourceIDs(tenant, category, now)
	stamp, _ := cm.GetResourcesVersion(tenant)
	cm.InvalidateResourceFields(tenant, "1")
	items, _ := cm.GetFullContentMap(tenant)
	ids, _ := cm.GetAllResourceIDs(tenant)
	if moved, _ := cm.GetResourcesVersion(tenant); len(items) != 1 || !slices.Equal(ids, category) || !moved.After(stamp) {
		t.Errorf("after a write to fields: map %v, list %v, version moved %v", items, ids, moved.After(stamp))
	}
	cm.SetStoryFragment(tenant, page, cm.ContentVersion(tenant))
	cm.InvalidateDeletedPanes(tenant, []string{"7"})
	if _, ok := cm.GetStoryFragment(tenant, "1"); !ok {
		t.Error("the delete of a pane dropped a page that does not hold it")
	}
}

// HTML rendered from a pane that was read before a save is not kept, whichever way the HTML
// was dropped; HTML rendered after it is.
func TestHTMLFromBeforeAWriteIsNotCached(t *testing.T) {
	const tenant = "default"
	cm := manager.NewManager(nil)
	cm.InitializeTenant(tenant)
	variant := types.PaneVariant{BeliefMode: "default"}
	cached := func() bool { _, ok := cm.GetHTMLChunk(tenant, "1", variant); return ok }
	for name, drop := range map[string]func(){
		"a save":             func() { cm.InvalidatePane(tenant, "1") },
		"a delete":           func() { cm.InvalidateDeletedPanes(tenant, []string{"1"}) },
		"a new home page":    func() { cm.InvalidateHTMLChunkCache(tenant) },
		"a site restore":     func() { cm.InvalidateTenant(tenant) },
		"another pane saved": func() { cm.InvalidatePane(tenant, "2"); cm.InvalidatePane(tenant, "1") },
	} {
		before := cm.HTMLChunkVersion(tenant)
		drop()
		cm.SetHTMLChunk(tenant, "1", variant, "old", []string{"1"}, before)
		if cached() {
			t.Errorf("%s: HTML from before it was cached", name)
		}
		cm.SetHTMLChunk(tenant, "1", variant, "new", []string{"1"}, cm.HTMLChunkVersion(tenant))
		if !cached() {
			t.Errorf("%s: HTML from after it was not cached", name)
		}
		drop()
		if cached() {
			t.Errorf("%s: HTML kept", name)
		}
	}
}

// A render that runs while a pane is dropped never leaves HTML of the old pane: the pane goes
// first, then its HTML.
func TestRenderDuringADropLeavesNoHTML(t *testing.T) {
	const tenant = "default"
	cm := manager.NewManager(nil)
	cm.InitializeTenant(tenant)
	variant := types.PaneVariant{BeliefMode: "default"}
	for range 5000 {
		cm.SetPane(tenant, &content.PaneNode{ID: "1"}, cm.ContentVersion(tenant))
		var renders sync.WaitGroup
		for range 2 {
			renders.Go(func() {
				for range 20 {
					since := cm.HTMLChunkVersion(tenant)
					if _, old := cm.GetPane(tenant, "1"); old {
						cm.SetHTMLChunk(tenant, "1", variant, "old", []string{"1"}, since)
					}
				}
			})
		}
		cm.InvalidatePane(tenant, "1")
		renders.Wait()
		if _, cached := cm.GetHTMLChunk(tenant, "1", variant); cached {
			t.Fatal("HTML of the old pane is cached after it was dropped")
		}
	}
}

// Of two builds of a page's belief rules the one that began later is kept.
func TestLaterRegistryIsKept(t *testing.T) {
	const tenant = "default"
	cm := manager.NewManager(nil)
	cm.InitializeTenant(tenant)
	kept := func() uint64 {
		registry, _ := cm.GetStoryfragmentBeliefRegistry(tenant, "1")
		return registry.Ticket
	}
	for _, step := range []struct{ ticket, want uint64 }{{2, 2}, {1, 2}, {3, 3}} {
		cm.SetStoryfragmentBeliefRegistry(tenant, &types.StoryfragmentBeliefRegistry{StoryfragmentID: "1", Ticket: step.ticket})
		if got := kept(); got != step.want {
			t.Errorf("after build %d, build %d is kept, want %d", step.ticket, got, step.want)
		}
	}
}
