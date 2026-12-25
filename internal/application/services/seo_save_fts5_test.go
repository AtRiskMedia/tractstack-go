//go:build fts5

package services

import (
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
)

// The narrow save of a page's search and share details changes its description,
// topics and social image, whichever are sent, and its changed date. The
// page's title, slug, menu, colour and list of panes are as they were: the
// whole-page save would have replaced the panes with whatever it was sent.
func TestPageSEOSaveChangesNothingElse(t *testing.T) {
	x := newSavesTest(t)
	x.want("page", x.savePage("Page", []string{"b", "a"}, []string{"old topic"}), nil)
	x.exec(`UPDATE storyfragments SET tailwind_background_colour = 'slate-100', social_image_path = '/media/images/og/old.png' WHERE id = 'sf'`)
	x.ctx.CacheManager.InvalidateStoryFragment(x.ctx.TenantID, "sf")

	row := func() string {
		return x.stored(`SELECT title || '|' || slug || '|' || tractstack_id || '|' || COALESCE(menu_id, '') || '|' || COALESCE(tailwind_background_colour, '') FROM storyfragments WHERE id = 'sf'`)
	}
	panes := func() string {
		return x.stored(`SELECT pane_id FROM storyfragment_panes WHERE storyfragment_id = 'sf' ORDER BY weight`)
	}
	topics := func() string {
		return x.stored(`SELECT t.title FROM storyfragment_has_topic h JOIN storyfragment_topics t ON t.id = h.topic_id WHERE h.storyfragment_id = 'sf' ORDER BY t.title`)
	}
	description := func() string {
		return x.stored(`SELECT description FROM storyfragment_details WHERE storyfragment_id = 'sf'`)
	}
	image := func() string {
		return x.stored(`SELECT COALESCE(social_image_path, '(none)') FROM storyfragments WHERE id = 'sf'`)
	}
	rowBefore, panesBefore := row(), panes()
	if panesBefore != "b a" {
		t.Fatalf("the page's panes = %q", panesBefore)
	}
	repo := x.ctx.StoryFragmentRepo()
	when := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	text := func(s string) *string { return &s }

	// Only a description.
	found, err := repo.UpdateSEO(x.ctx.TenantID, "sf", content.SEOUpdate{Description: text("A new description")}, when)
	if err != nil || !found {
		t.Fatalf("UpdateSEO: %v %v", found, err)
	}
	x.want("description", description(), "A new description")
	x.want("topics left", topics(), "old topic")
	x.want("image left", image(), "/media/images/og/old.png")
	x.want("the page's own row", row(), rowBefore)
	x.want("the page's panes", panes(), panesBefore)
	if changed := x.stored(`SELECT changed FROM storyfragments WHERE id = 'sf'`); !strings.HasPrefix(changed, "2026-12-25") {
		t.Errorf("changed = %q, want the time of the save", changed)
	}
	// The page read after the save has its panes, and the search row has the new words.
	x.want("the page as read", x.page("sf"), "Page[b a]")
	if hits, _ := repo.SearchMetadata(x.ctx.TenantID, "description"); len(hits) != 1 {
		t.Errorf("search for the new description found %d pages", len(hits))
	}

	// Topics and image together; the description is left.
	newTopics := []string{"hair", "care"}
	found, err = repo.UpdateSEO(x.ctx.TenantID, "sf", content.SEOUpdate{Topics: &newTopics, SocialImagePath: text("/media/images/og/new.png")}, when)
	if err != nil || !found {
		t.Fatalf("UpdateSEO: %v %v", found, err)
	}
	x.want("topics", topics(), "care hair")
	x.want("image", image(), "/media/images/og/new.png")
	x.want("description left", description(), "A new description")
	x.want("the page's own row", row(), rowBefore)
	x.want("the page's panes", panes(), panesBefore)

	// Cleared.
	none := []string{}
	found, err = repo.UpdateSEO(x.ctx.TenantID, "sf", content.SEOUpdate{Description: text(""), Topics: &none, SocialImagePath: text("")}, when)
	if err != nil || !found {
		t.Fatalf("UpdateSEO: %v %v", found, err)
	}
	x.want("description cleared", description(), "")
	x.want("topics cleared", topics(), "")
	x.want("image cleared", image(), "(none)")
	x.want("the page's panes", panes(), panesBefore)

	// No such page: nothing is written.
	found, err = repo.UpdateSEO(x.ctx.TenantID, "gone", content.SEOUpdate{Description: text("x")}, when)
	if err != nil || found {
		t.Errorf("a page that does not exist: found %v, err %v", found, err)
	}
	x.want("no row for it", x.stored(`SELECT COUNT(*) FROM storyfragment_details WHERE storyfragment_id = 'gone'`), "0")
}

// A context page keeps a description and a social image of its own, beside the
// pane (pane_details). A pane that is not a context pane has no address of its
// own and is refused. The pane's own row and content are as they were.
func TestContextPaneSEOSave(t *testing.T) {
	x := newSavesTest(t)
	context := paneBody("ctx", "ctx", "A context page")
	context["isContextPane"] = true
	x.want("context pane", x.savePanes(context), nil)
	repo := x.ctx.PaneRepo()
	when := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	text := func(s string) *string { return &s }
	paneRow := func(id string) string {
		return x.stored(`SELECT title || '|' || slug || '|' || options_payload FROM panes WHERE id = '` + id + `'`)
	}
	before := paneRow("ctx")

	found, err := repo.UpdateSEO(x.ctx.TenantID, "ctx", content.SEOUpdate{Description: text("What this page is about")}, when)
	if err != nil || !found {
		t.Fatalf("UpdateSEO: %v %v", found, err)
	}
	found, err = repo.UpdateSEO(x.ctx.TenantID, "ctx", content.SEOUpdate{SocialImagePath: text("/media/images/og/ctx.png")}, when)
	if err != nil || !found {
		t.Fatalf("UpdateSEO: %v %v", found, err)
	}
	description, image, err := repo.FindDetails(x.ctx.TenantID, "ctx")
	if err != nil || description != "What this page is about" || image != "/media/images/og/ctx.png" {
		t.Errorf("details = %q %q %v", description, image, err)
	}
	x.want("the pane's own row", paneRow("ctx"), before)

	// The content map carries them, as it carries a page's: the context page's
	// head, its structured data and the Search & Share screen read them there.
	items, err := x.maps.GetCachedContentMap(x.ctx)
	if err != nil {
		t.Fatal(err)
	}
	inMap := false
	for _, item := range items {
		if item.ID != "ctx" {
			continue
		}
		inMap = true
		if item.Description == nil || *item.Description != "What this page is about" {
			t.Errorf("the content map's description of the context page = %v", item.Description)
		}
		if item.SocialImagePath == nil || *item.SocialImagePath != "/media/images/og/ctx.png" {
			t.Errorf("the content map's image of the context page = %v", item.SocialImagePath)
		}
		if item.Changed == nil || !strings.HasPrefix(*item.Changed, "2026-12-25") {
			t.Errorf("the content map's date of the context page = %v", item.Changed)
		}
	}
	if !inMap {
		t.Error("the context page is not in the content map")
	}

	// An ordinary pane is refused, and gets no row.
	found, err = repo.UpdateSEO(x.ctx.TenantID, "a", content.SEOUpdate{Description: text("x")}, when)
	if err != nil || found {
		t.Errorf("a pane that is not a context pane: found %v, err %v", found, err)
	}
	if description, image, _ := repo.FindDetails(x.ctx.TenantID, "a"); description != "" || image != "" {
		t.Errorf("an ordinary pane has details: %q %q", description, image)
	}
	x.want("rows", x.stored(`SELECT pane_id FROM pane_details`), "ctx")

	// A saved pane keeps its details; a deleted pane takes them with it.
	x.want("pane saved again", x.savePanes(context), nil)
	x.want("details kept", x.stored(`SELECT description FROM pane_details WHERE pane_id = 'ctx'`), "What this page is about")
	if err := repo.DeleteMany(x.ctx.TenantID, []string{"ctx"}); err != nil {
		t.Fatal(err)
	}
	x.want("after the pane is deleted", x.stored(`SELECT COUNT(*) FROM pane_details`), "0")
}

// What may be sent.
func TestSEOUpdateValid(t *testing.T) {
	text := func(s string) *string { return &s }
	topics := func(list ...string) *[]string { return &list }
	if err := (content.SEOUpdate{}).Valid(); err == nil {
		t.Error("an update that changes nothing was accepted")
	}
	for name, update := range map[string]content.SEOUpdate{
		"a description":    {Description: text("About this page")},
		"an empty one":     {Description: text("")},
		"topics":           {Topics: topics("a", "b")},
		"no topics":        {Topics: topics()},
		"an image cleared": {SocialImagePath: text("")},
	} {
		if err := update.Valid(); err != nil {
			t.Errorf("%s was refused: %v", name, err)
		}
	}
	for name, update := range map[string]content.SEOUpdate{
		"a description too long": {Description: text(strings.Repeat("x", 1001))},
		"an empty topic":         {Topics: topics("a", "")},
		"a topic too long":       {Topics: topics(strings.Repeat("x", 101))},
	} {
		if err := update.Valid(); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
