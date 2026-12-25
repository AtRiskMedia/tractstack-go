//go:build fts5

package services

import (
	"encoding/json"
	"strings"
	"testing"
)

// A pane's meta (the record of what made it) is stored beside the pane, in
// pane_meta, by the pane's own save. No read of the pane carries it: the pane
// reads are public and are served from the cache. Only FindMeta returns it.
func TestPaneMetaIsStoredBesideThePaneAndReadOnlyByFindMeta(t *testing.T) {
	x := newSavesTest(t)
	made := []any{map[string]any{"step": "creative-design", "when": "2026-12-25T10:00:00Z",
		"calls": []any{map[string]any{"prompt": "aiPaneCreativePrompt", "vendor": "claude", "model": "claude-sonnet-5-5", "secondTry": false}}}}

	// The seeded pane "a" gets a record; "n" is new and gets one with its first save.
	withMeta := func(body map[string]any, meta map[string]any) map[string]any {
		body["meta"] = meta
		return body
	}
	x.want("save", x.savePanes(
		withMeta(paneBody("a", "a", "Made by a step"), map[string]any{"made": made}),
		withMeta(paneBody("n", "n", "New with a record"), map[string]any{"made": made}),
	), nil)
	x.want("rows", x.stored(`SELECT pane_id || ':' || key FROM pane_meta ORDER BY pane_id`), "a:made n:made")
	if !strings.Contains(x.stored(`SELECT value FROM pane_meta WHERE pane_id = 'a'`), `"model":"claude-sonnet-5-5"`) {
		t.Errorf("the record was not stored as sent: %s", x.stored(`SELECT value FROM pane_meta WHERE pane_id = 'a'`))
	}
	// Never inside the pane's options, which the public reads send whole.
	x.want("options", x.stored(`SELECT COUNT(*) FROM panes WHERE options_payload LIKE '%claude-sonnet%' OR options_payload LIKE '%"made"%' OR options_payload LIKE '%"meta"%'`), "0")

	// Every read of the pane the repository has, from the database and then from the cache.
	repo := x.ctx.PaneRepo()
	for round := range 2 {
		one, err := repo.FindByID(x.ctx.TenantID, "a")
		if err != nil || one == nil {
			t.Fatalf("round %d: FindByID: %v %v", round, one, err)
		}
		bySlug, _ := repo.FindBySlug(x.ctx.TenantID, "a")
		many, _ := repo.FindByIDs(x.ctx.TenantID, []string{"a", "n"})
		all, _ := repo.FindAll(x.ctx.TenantID)
		contexts, _ := repo.FindContext(x.ctx.TenantID)
		read := append(append(append([]any{one, bySlug}, anyPanes(many)...), anyPanes(all)...), anyPanes(contexts)...)
		for _, pane := range read {
			encoded, _ := json.Marshal(pane)
			if strings.Contains(string(encoded), `"meta"`) || strings.Contains(string(encoded), "claude-sonnet") {
				t.Fatalf("round %d: a pane read carries the record: %s", round, encoded)
			}
		}
	}

	metas, err := repo.FindMeta(x.ctx.TenantID, []string{"a", "n", "b", "gone"})
	if err != nil {
		t.Fatal(err)
	}
	if len(metas) != 2 || metas["a"]["made"] == nil || metas["n"]["made"] == nil {
		t.Errorf("FindMeta = %v, want the records of a and n", metas)
	}
	if none, err := repo.FindMeta(x.ctx.TenantID, nil); err != nil || len(none) != 0 {
		t.Errorf("FindMeta with no ids = %v %v", none, err)
	}

	// A save that sends no meta leaves the record; a null deletes it; a new value replaces it.
	x.want("save without meta", x.savePanes(paneBody("a", "a", "Edited by hand")), nil)
	x.want("kept", x.stored(`SELECT pane_id FROM pane_meta ORDER BY pane_id`), "a n")
	x.want("replace", x.savePanes(withMeta(paneBody("a", "a", "Again"), map[string]any{"made": []any{}})), nil)
	x.want("replaced", x.stored(`SELECT value FROM pane_meta WHERE pane_id = 'a'`), "[]")
	x.want("delete", x.savePanes(withMeta(paneBody("n", "n", "No record"), map[string]any{"made": nil})), nil)
	x.want("deleted", x.stored(`SELECT pane_id FROM pane_meta ORDER BY pane_id`), "a")

	// What is not a known key, or not an object, fails the save and stores nothing.
	if err := x.savePanes(withMeta(paneBody("b", "b", "Bad"), map[string]any{"anything": 1})); err == nil || !strings.Contains(err.Error(), "unknown pane meta key") {
		t.Errorf("an unknown key was accepted: %v", err)
	}
	bad := paneBody("b", "b", "Bad")
	bad["meta"] = "a string"
	if err := x.savePanes(bad); err == nil || !strings.Contains(err.Error(), "meta must be an object") {
		t.Errorf("a meta that is not an object was accepted: %v", err)
	}
	x.want("after the refused saves", x.stored(`SELECT pane_id FROM pane_meta ORDER BY pane_id`), "a")

	// A deleted pane takes its record with it.
	x.exec(`DELETE FROM storyfragment_panes WHERE pane_id = 'a'`)
	if err := repo.DeleteMany(x.ctx.TenantID, []string{"a"}); err != nil {
		t.Fatal(err)
	}
	x.want("after the pane is deleted", x.stored(`SELECT COUNT(*) FROM pane_meta`), "0")
}

func anyPanes[T any](panes []T) []any {
	out := make([]any, len(panes))
	for i, pane := range panes {
		out[i] = pane
	}
	return out
}
