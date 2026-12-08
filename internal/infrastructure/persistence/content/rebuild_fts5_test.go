//go:build fts5

package content_test

import (
	"fmt"
	"maps"
	"strings"
	"sync"
	"testing"

	entity "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/services/markdown"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/fts"
)

// textOptions are the options of a pane with one Markdown block and one column of a grid.
func textOptions(paneID, block, column string) map[string]any {
	node := func(id, parent, nodeType, tag, text string) any {
		return map[string]any{"id": id, "parentId": parent, "nodeType": nodeType, "tagName": tag, "copy": text}
	}
	return map[string]any{"nodes": []any{
		node("m", paneID, "Markdown", "", ""), node("para", "m", "TagElement", "p", ""), node("t", "para", "TagElement", "text", block),
		node("g", paneID, "GridLayoutNode", "", ""), node("c", "g", "Markdown", "", ""), node("q", "c", "TagElement", "p", ""), node("u", "q", "TagElement", "text", column),
	}}
}

// storeTextPane saves a pane the way the service does.
func (f *fkFixture) storeTextPane(t *testing.T, id string, options map[string]any) {
	t.Helper()
	body, err := markdown.NewConverter().PaneMarkdown(id, options)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.savePaneNode(&entity.PaneNode{ID: id, Title: id, Slug: id, OptionsPayload: options}, body); err != nil {
		t.Fatal(err)
	}
}

// searchRows returns every search row, "table id content", with how often it is there.
func (f *fkFixture) searchRows(t *testing.T) map[string]int {
	t.Helper()
	rows, err := f.db.Query(`SELECT 'pane', pane_id, content FROM pane_content_fts
		UNION ALL SELECT 'page', storyfragment_id, content FROM storyfragment_metadata_fts
		UNION ALL SELECT 'resource', resource_id, content FROM resource_body_fts`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	found := make(map[string]int)
	for rows.Next() {
		var table, id, content string
		if err := rows.Scan(&table, &id, &content); err != nil {
			t.Fatal(err)
		}
		found[table+" "+id+" "+content]++
	}
	return found
}

// A rebuild stores what the saves stored, whatever the tables held before.
func TestRebuildStoresWhatSavesStore(t *testing.T) {
	f := newFKFixture(t)
	if err := f.panes().DeleteMany(fkTenant, []string{"p", "p2"}); err != nil {
		t.Fatal(err)
	}
	for i := range 250 {
		id := fmt.Sprintf("pane%d", i)
		f.storeTextPane(t, id, textOptions(id, fmt.Sprintf("Café number%d", i), "Second column"))
	}
	f.storeTextPane(t, "creative", map[string]any{"nodes": []any{}, "htmlAst": map[string]any{"tree": []any{map[string]any{"tag": "text", "text": "Giraffe"}}}})
	f.storeTextPane(t, "empty", map[string]any{"nodes": []any{}})
	description := "When the doors open"
	if err := f.pages().UpdateComplete(fkTenant, &entity.StoryFragmentNode{ID: "sf", Title: "Page", Slug: "page", TractStackID: "ts"}, nil, &description); err != nil {
		t.Fatal(err)
	}
	for id, body := range map[string]any{"one": "walrus", "two": []any{"first", "second"}, "none": nil} {
		if err := f.resources().Store(fkTenant, resourceNode(id, "people", body), nil); err != nil {
			t.Fatal(err)
		}
	}
	saved := f.searchRows(t)
	if len(saved) != 251+1+2 {
		t.Fatalf("the saves left %d rows, want 254", len(saved))
	}

	for name, damage := range map[string]string{
		"old, double and orphan rows": `INSERT INTO pane_content_fts VALUES ('pane1', 'old text'), ('gone', 'orphan');
			INSERT INTO storyfragment_metadata_fts VALUES ('sf', 'old'); INSERT INTO resource_body_fts VALUES ('gone', 'orphan')`,
		"empty tables":    `DELETE FROM pane_content_fts; DELETE FROM storyfragment_metadata_fts; DELETE FROM resource_body_fts`,
		"nothing to mend": ``,
	} {
		if _, err := f.db.Exec(damage); err != nil {
			t.Fatal(err)
		}
		counts, err := fts.Rebuild(t.Context(), f.db)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if want := (fts.Counts{Panes: 251, Pages: 1, Resources: 2}); counts != want {
			t.Errorf("%s: counts = %+v, want %+v", name, counts, want)
		}
		if !maps.Equal(f.searchRows(t), saved) {
			t.Errorf("%s: the rebuild differs from the saves", name)
		}
	}
}

// A rebuild that fails leaves the tables as they were and names the item.
func TestFailedRebuildChangesNothing(t *testing.T) {
	f := newFKFixture(t)
	before := f.searchRows(t)
	if _, err := f.db.Exec(`INSERT INTO resources (id, title, slug, oneliner, options_payload) VALUES ('broken', 'B', 'b', '', '{')`); err != nil {
		t.Fatal(err)
	}
	if _, err := fts.Rebuild(t.Context(), f.db); err == nil || !strings.Contains(err.Error(), "broken") {
		t.Fatalf("err = %v, want one that names the resource", err)
	}
	if !maps.Equal(f.searchRows(t), before) {
		t.Error("a failed rebuild changed the search tables")
	}
}

// A save that lands during a rebuild is in the tables afterwards.
func TestRebuildKeepsSavesMadeMeanwhile(t *testing.T) {
	f := newFKFixture(t)
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 10 {
			if _, err := fts.Rebuild(t.Context(), f.db); err != nil {
				t.Error(err)
			}
		}
	})
	for i := range 20 {
		f.savePane(t, "p", fmt.Sprintf("word%dx", i), textOptions("p", fmt.Sprintf("word%dx", i), ""))
	}
	wg.Wait()
	f.expect(t, map[string]int{
		`SELECT COUNT(*) FROM pane_content_fts WHERE pane_id = 'p'`:                         1,
		`SELECT COUNT(*) FROM pane_content_fts WHERE pane_id = 'p' AND content = 'word19x'`: 1,
	})
}
