//go:build fts5

package services

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
)

// saveMeta saves page sf with the given meta: a value of "null" deletes its key.
func (x *savesTest) saveMeta(title string, meta map[string]string) error {
	menu := "m"
	page := content.StoryFragmentNode{ID: "sf", Title: title, Slug: "page", TractStackID: "ts", MenuID: &menu, PaneIDs: []string{"a", "b"}}
	if meta != nil {
		page.Meta = make(map[string]json.RawMessage, len(meta))
		for key, value := range meta {
			page.Meta[key] = json.RawMessage(value)
		}
	}
	return x.pages.UpdateComplete(x.ctx, &content.StoryFragmentCompletePayload{StoryFragmentNode: page})
}

// servedMeta returns a page's meta as it is served, "key=value" pairs in key order.
func (x *savesTest) servedMeta(id string) string {
	x.Helper()
	page, err := x.pages.GetByID(x.ctx, id)
	if err != nil || page == nil {
		x.Fatalf("page %s: %v", id, err)
	}
	return metaText(page.Meta)
}

func metaText(meta map[string]json.RawMessage) string {
	encoded, _ := json.Marshal(meta) // a map is encoded in key order
	return string(encoded)
}

const storedMeta = `SELECT key || '=' || value FROM storyfragment_meta WHERE storyfragment_id = 'sf' ORDER BY key`

// A page's meta is stored key by key: a save changes the keys it sends, a null deletes a
// key, and a save that sends no meta leaves every row. A page with no rows has no meta.
func TestPageMetaIsSavedByKey(t *testing.T) {
	x := newSavesTest(t)
	x.want("a page with no rows", x.servedMeta("sf"), "null")

	x.want("first save", x.saveMeta("One", map[string]string{"striping": `{"colours":["#ffffff","#f8fafc"]}`, "notes": `{"version":1}`}), nil)
	x.want("stored", x.stored(storedMeta), `notes={"version":1} striping={"colours":["#ffffff","#f8fafc"]}`)
	x.want("served", x.servedMeta("sf"), `{"notes":{"version":1},"striping":{"colours":["#ffffff","#f8fafc"]}}`)

	x.want("a save of one key", x.saveMeta("Two", map[string]string{"striping": `{"colours":["#000000","#f8fafc"]}`}), nil)
	x.want("the other key stays", x.stored(storedMeta), `notes={"version":1} striping={"colours":["#000000","#f8fafc"]}`)

	x.want("a save with no meta", x.saveMeta("Three", nil), nil)
	x.want("nothing changes", x.stored(storedMeta), `notes={"version":1} striping={"colours":["#000000","#f8fafc"]}`)
	x.want("the page itself was saved", x.stored(`SELECT title FROM storyfragments WHERE id = 'sf'`), "Three")

	x.want("a null", x.saveMeta("Four", map[string]string{"striping": "null", "extra": `"x"`}), nil)
	x.want("deletes its key", x.stored(storedMeta), `extra="x" notes={"version":1}`)
	x.want("served after the delete", x.servedMeta("sf"), `{"extra":"x","notes":{"version":1}}`)

	x.want("another page", x.servedMeta("sf2"), "null")
}

// The meta rides in the page's transaction: a save that fails stores no meta, and a meta
// write that fails leaves the page as it was.
func TestPageMetaLandsWithThePage(t *testing.T) {
	x := newSavesTest(t)
	x.want("first save", x.saveMeta("One", map[string]string{"striping": `{"colours":["a","b"]}`}), nil)

	menu := "m"
	failing := &content.StoryFragmentCompletePayload{StoryFragmentNode: content.StoryFragmentNode{
		ID: "sf", Title: "Bad", Slug: "page", TractStackID: "ts", MenuID: &menu, PaneIDs: []string{"a", "gone"},
		Meta: map[string]json.RawMessage{"striping": json.RawMessage(`{"colours":["c","d"]}`), "notes": json.RawMessage(`{}`)},
	}}
	if err := x.pages.UpdateComplete(x.ctx, failing); err == nil {
		t.Fatal("a save naming a missing pane passed")
	}
	x.want("meta after a failed page save", x.stored(storedMeta), `striping={"colours":["a","b"]}`)

	x.exec(`CREATE TRIGGER no_meta BEFORE INSERT ON storyfragment_meta WHEN NEW.key = 'bad' BEGIN SELECT RAISE(ABORT, 'forced'); END`)
	if err := x.saveMeta("Changed", map[string]string{"bad": `1`}); err == nil {
		t.Fatal("a save whose meta write fails passed")
	}
	x.want("the page after a failed meta write", x.stored(`SELECT title FROM storyfragments WHERE id = 'sf'`), "One")
	x.want("served", x.page("sf"), "One[a b]")
}

// A cached page carries its meta: reading it again asks the database nothing, and a save
// is followed by a fresh read. A miss costs one request more than the page and its panes.
func TestPageMetaIsCachedWithThePage(t *testing.T) {
	x := newSavesTest(t)
	x.want("save", x.saveMeta("One", map[string]string{"striping": `{"colours":["a","b"]}`}), nil)

	x.ctx.CacheManager.InvalidateStoryFragment(x.ctx.TenantID, "sf") // the save's own rule rebuild read it again
	x.srv.Forget()
	x.want("first read", x.servedMeta("sf"), `{"striping":{"colours":["a","b"]}}`)
	if got := x.seen("storyfragment_meta"); got != 1 {
		t.Errorf("a cache miss made %d meta requests, want 1", got)
	}
	if got := x.seen(); got != 3 {
		t.Errorf("a cache miss made %d requests, want 3: the page, its panes, its meta", got)
	}
	x.srv.Forget()
	x.want("second read", x.servedMeta("sf"), `{"striping":{"colours":["a","b"]}}`)
	if got := x.seen(); got != 0 {
		t.Errorf("a cached read made %d requests, want 0", got)
	}

	x.want("save again", x.saveMeta("Two", map[string]string{"striping": `{"colours":["c","d"]}`}), nil)
	x.want("read after the save", x.servedMeta("sf"), `{"striping":{"colours":["c","d"]}}`)

	pages, err := x.ctx.StoryFragmentRepo().FindByIDs(x.ctx.TenantID, []string{"sf2", "sf"})
	if err != nil || len(pages) != 2 {
		t.Fatalf("FindByIDs = %v, %v", pages, err)
	}
	for _, page := range pages {
		want := "null"
		if page.ID == "sf" {
			want = `{"striping":{"colours":["c","d"]}}`
		}
		x.want("FindByIDs "+page.ID, metaText(page.Meta), want)
	}
}

// Deleting a page deletes its meta rows.
func TestPageDeleteRemovesItsMeta(t *testing.T) {
	x := newSavesTest(t)
	x.exec(`INSERT INTO storyfragments (id, title, slug, tractstack_id) VALUES ('gone', 'Gone', 'gone', 'ts')`)
	x.exec(`INSERT INTO storyfragment_meta (storyfragment_id, key, value) VALUES ('gone', 'striping', '{}'), ('sf', 'striping', '{}')`)
	x.want("delete", x.pages.Delete(x.ctx, "gone"), nil)
	x.want("rows left", x.stored(`SELECT storyfragment_id FROM storyfragment_meta`), "sf")
}

// Keys and values that break the limits are refused before anything is written.
func TestValidateMeta(t *testing.T) {
	big := json.RawMessage(`"` + strings.Repeat("x", content.MetaValueMaxLength) + `"`)
	for name, test := range map[string]struct {
		meta map[string]json.RawMessage
		ok   bool
	}{
		"none":            {nil, true},
		"good":            {map[string]json.RawMessage{"striping": json.RawMessage(`{"colours":["a","b"]}`), "a-1": json.RawMessage(`1`)}, true},
		"a null":          {map[string]json.RawMessage{"striping": json.RawMessage(`null`)}, true},
		"empty key":       {map[string]json.RawMessage{"": json.RawMessage(`1`)}, false},
		"upper case":      {map[string]json.RawMessage{"Striping": json.RawMessage(`1`)}, false},
		"a space":         {map[string]json.RawMessage{"a b": json.RawMessage(`1`)}, false},
		"a path":          {map[string]json.RawMessage{"a.b": json.RawMessage(`1`)}, false},
		"long key":        {map[string]json.RawMessage{strings.Repeat("k", content.MetaKeyMaxLength+1): json.RawMessage(`1`)}, false},
		"longest key":     {map[string]json.RawMessage{strings.Repeat("k", content.MetaKeyMaxLength): json.RawMessage(`1`)}, true},
		"oversized value": {map[string]json.RawMessage{"big": big}, false},
		"not JSON":        {map[string]json.RawMessage{"bad": json.RawMessage(`{"a":`)}, false},
	} {
		if err := content.ValidateMeta(test.meta); (err == nil) != test.ok {
			t.Errorf("%s: ValidateMeta = %v, want ok %v", name, err, test.ok)
		}
	}
}

// Only a striped page gets the striping rule's inputs, one entry per pane.
func TestStripePanes(t *testing.T) {
	x := newSavesTest(t)
	page, err := x.pages.GetByID(x.ctx, "sf")
	if err != nil {
		t.Fatal(err)
	}
	if panes, err := x.pages.StripePanes(x.ctx, page); err != nil || panes != nil {
		t.Fatalf("a page with no striping: %v, %v", panes, err)
	}

	x.exec(`UPDATE panes SET options_payload = '{"bgColour":"#ff0000","nodes":[]}' WHERE id = 'a'`)
	x.exec(`UPDATE panes SET options_payload = '{"bgColour":"white","nodes":[{"id":"n","nodeType":"BgPane","type":"visual-break","breakDesktop":{"collection":"kCz","image":"cutwide2","svgFill":"black"}}]}' WHERE id = 'b'`)
	x.want("save", x.saveMeta("Striped", map[string]string{"striping": `{"colours":["#ffffff","#f8fafc"]}`}), nil)
	x.ctx.CacheManager.InvalidatePane(x.ctx.TenantID, "a")
	x.ctx.CacheManager.InvalidatePane(x.ctx.TenantID, "b")

	page, err = x.pages.GetByID(x.ctx, "sf")
	if err != nil {
		t.Fatal(err)
	}
	panes, err := x.pages.StripePanes(x.ctx, page)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(panes)
	x.want("stripe panes", string(encoded), `{"a":{"ownColour":"#ff0000"},"b":{"isBreak":true,"ownColour":"white","breakVariant":"cutwide2"}}`)
}

func TestStripePaneOf(t *testing.T) {
	for name, test := range map[string]struct {
		options map[string]any
		want    StripePane
	}{
		"no options":                         {nil, StripePane{}},
		"auto pane":                          {map[string]any{"nodes": []any{}}, StripePane{}},
		"own colour":                         {map[string]any{"bgColour": "#123456"}, StripePane{OwnColour: "#123456"}},
		"an image background is not a break": {map[string]any{"nodes": []any{map[string]any{"nodeType": "BgPane", "type": "background-image"}}}, StripePane{}},
		"auto break": {map[string]any{"nodes": []any{map[string]any{"nodeType": "BgPane", "type": "visual-break",
			"breakDesktop": map[string]any{"image": "cut1", "svgFill": ""}}}}, StripePane{IsBreak: true, BreakVariant: "cut1"}},
		"a break with only a mobile shape": {map[string]any{"nodes": []any{map[string]any{"nodeType": "BgPane", "type": "visual-break",
			"breakMobile": map[string]any{"image": "cut2"}}}}, StripePane{IsBreak: true, BreakVariant: "cut2"}},
	} {
		if got := StripePaneOf(&content.PaneNode{OptionsPayload: test.options}); got != test.want {
			t.Errorf("%s: %+v, want %+v", name, got, test.want)
		}
	}
}

const storedLink = `SELECT COALESCE(json_extract(options_payload, '$.pageStoryFragmentId'), '(none)') FROM resources WHERE id = 'vid'`

// A page save that stores a story record links the page to the record's video in the
// same transaction: both land, or neither. Only a video can be named.
func TestStoryRecordLinksItsVideo(t *testing.T) {
	x := newSavesTest(t)
	x.exec(`INSERT INTO resources (id, title, slug, category_slug, oneliner, options_payload) VALUES
		('vid', 'Video', 'video', 'bunny-video', '', '{"guid":"g1"}'),
		('doc', 'Doc', 'doc', 'people', '', '{}')`)
	video, err := x.resources.GetByID(x.ctx, "vid") // now cached, without a link
	if err != nil || video == nil {
		t.Fatalf("video: %v, %v", video, err)
	}

	menu := "m"
	failing := &content.StoryFragmentCompletePayload{StoryFragmentNode: content.StoryFragmentNode{
		ID: "sf", Title: "Bad", Slug: "page", TractStackID: "ts", MenuID: &menu, PaneIDs: []string{"a", "gone"},
		Meta: map[string]json.RawMessage{"story": json.RawMessage(`{"version":1,"resourceId":"vid"}`)},
	}}
	if err := x.pages.UpdateComplete(x.ctx, failing); err == nil {
		t.Fatal("a save naming a missing pane passed")
	}
	x.want("link after a failed page save", x.stored(storedLink), "(none)")

	for name, story := range map[string]string{
		"a resource that is not a video": `{"version":1,"resourceId":"doc"}`,
		"a resource that does not exist": `{"version":1,"resourceId":"gone"}`,
		"no resource":                    `{"version":1}`,
		"not an object":                  `"vid"`,
	} {
		if err := x.saveMeta("Refused", map[string]string{"story": story}); err == nil {
			t.Errorf("%s: the save passed", name)
		}
		x.want(name+": the page", x.stored(`SELECT title FROM storyfragments WHERE id = 'sf'`), "Page")
		x.want(name+": no record", x.stored(storedMeta), "")
	}
	x.want("the other resource", x.stored(`SELECT options_payload FROM resources WHERE id = 'doc'`), "{}")

	x.want("save", x.saveMeta("Story", map[string]string{"story": `{"version":1,"resourceId":"vid"}`}), nil)
	x.want("linked", x.stored(storedLink), "sf")
	x.want("the rest of the video", x.stored(`SELECT json_extract(options_payload, '$.guid') FROM resources WHERE id = 'vid'`), "g1")
	video, err = x.resources.GetByID(x.ctx, "vid")
	if err != nil || video == nil {
		t.Fatalf("video: %v, %v", video, err)
	}
	x.want("the served video", video.OptionsPayload["pageStoryFragmentId"], "sf")

	x.want("save again", x.saveMeta("Story", map[string]string{"story": `{"version":1,"resourceId":"vid","instances":{}}`}), nil)
	x.want("still linked", x.stored(storedLink), "sf")

	x.want("a save with no story", x.saveMeta("Other", map[string]string{"striping": `{"colours":["a","b"]}`}), nil)
	x.want("the link stays", x.stored(storedLink), "sf")
	x.want("deleting the record", x.saveMeta("Other", map[string]string{"story": "null"}), nil)
	x.want("leaves the link", x.stored(storedLink), "sf")
}
