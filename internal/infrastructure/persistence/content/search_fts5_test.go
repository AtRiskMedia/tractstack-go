//go:build fts5

package content_test

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	entity "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/repositories"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/content"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

func (f *fkFixture) resources() *content.ResourceRepository {
	return content.NewResourceRepository(f.db, f.cache, f.logger, f.fts)
}

func (f *fkFixture) savePane(t *testing.T, id, body string, options map[string]any) {
	t.Helper()
	if err := f.panes().Update(fkTenant, &entity.PaneNode{ID: id, Title: id, Slug: id, OptionsPayload: options}, body); err != nil {
		t.Fatal(err)
	}
}

func resourceNode(id, category string, body any) *entity.ResourceNode {
	return &entity.ResourceNode{ID: id, Title: id, Slug: id, CategorySlug: &category, OptionsPayload: map[string]any{"body": body}}
}

func setCollectionRoutes(t *testing.T, routes ...string) {
	t.Helper()
	before := config.CollectionRoutes
	t.Cleanup(func() { config.CollectionRoutes = before })
	config.CollectionRoutes = routes
}

func wantFound(t *testing.T, search func(tenantID, term string) ([]repositories.FTSResult, error), term string, want ...string) {
	t.Helper()
	results, err := search(fkTenant, term)
	if err != nil {
		t.Fatalf("search %q: %v", term, err)
	}
	var got []string
	for _, result := range results {
		got = append(got, result.ID)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("search %q = %v, want %v", term, got, want)
	}
}

// Every save leaves one row that holds the new text only.
func TestSavesReplaceTheSearchRow(t *testing.T) {
	f := newFKFixture(t)
	setCollectionRoutes(t, "people")
	if err := f.resources().Store(fkTenant, resourceNode("r", "people", "alpha"), nil); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, word := range []string{"alpha", "bravo", "charlie"} {
		f.savePane(t, "p", word, map[string]any{})
		if err := f.pages().Update(fkTenant, &entity.StoryFragmentNode{ID: "sf", Title: word, Slug: "page", TractStackID: "ts", Changed: &now}); err != nil {
			t.Fatal(err)
		}
		if err := f.resources().Update(fkTenant, resourceNode("r", "people", word), nil); err != nil {
			t.Fatal(err)
		}
	}
	f.expect(t, map[string]int{
		`SELECT COUNT(*) FROM pane_content_fts WHERE pane_id = 'p'`:                     1,
		`SELECT COUNT(*) FROM pane_content_fts WHERE pane_id = 'p2'`:                    1,
		`SELECT COUNT(*) FROM storyfragment_metadata_fts WHERE storyfragment_id = 'sf'`: 1,
		`SELECT COUNT(*) FROM resource_body_fts WHERE resource_id = 'r'`:                1,
	})
	for id, search := range map[string]func(string, string) ([]repositories.FTSResult, error){
		"p": f.panes().SearchContent, "sf": f.pages().SearchMetadata, "r": f.resources().SearchBodies,
	} {
		wantFound(t, search, "charlie", id)
		wantFound(t, search, "alpha")
		wantFound(t, search, "bravo")
	}
}

// Saves of one pane at the same time leave one row, the text of the save that won.
func TestConcurrentPaneSavesLeaveOneSearchRow(t *testing.T) {
	f := newFKFixture(t)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			word := fmt.Sprintf("word%dx", i)
			if err := f.panes().Update(fkTenant, &entity.PaneNode{ID: "p", Title: "P", Slug: "p", OptionsPayload: map[string]any{}}, word); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	f.expect(t, map[string]int{
		`SELECT COUNT(*) FROM pane_content_fts WHERE pane_id = 'p'`: 1,
		`SELECT COUNT(*) FROM pane_content_fts s JOIN panes p ON p.id = s.pane_id JOIN markdowns m ON m.id = p.markdown_id WHERE p.id = 'p' AND m.body = s.content`: 1,
	})
}

// A creative pane is found by the text of its HTML, and a save that empties it removes it.
func TestCreativePaneIsSearchable(t *testing.T) {
	f := newFKFixture(t)
	creative := func(text string) map[string]any {
		return map[string]any{"nodes": []any{}, "htmlAst": map[string]any{"tree": []any{
			map[string]any{"tag": "h2", "children": []any{map[string]any{"tag": "text", "text": text}}},
		}}}
	}
	f.savePane(t, "p", "", creative("Creative giraffe"))
	wantFound(t, f.panes().SearchContent, "giraffe", "p")
	if err := f.panes().Store(fkTenant, &entity.PaneNode{ID: "c", Title: "C", Slug: "c", IsContextPane: true, OptionsPayload: creative("Creative zebra")}, ""); err != nil {
		t.Fatal(err)
	}
	wantFound(t, f.panes().SearchContent, "zebra", "c")
	f.savePane(t, "p", "", creative(""))
	wantFound(t, f.panes().SearchContent, "giraffe")
}

// A pane on no page is not found and takes no place from the ones that are.
func TestSearchLeavesOutPanesOnNoPage(t *testing.T) {
	f := newFKFixture(t)
	for i := range 12 {
		id := fmt.Sprintf("loose%d", i)
		if err := f.panes().Store(fkTenant, &entity.PaneNode{ID: id, Title: id, Slug: id, OptionsPayload: map[string]any{}}, "zebra"); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.panes().Store(fkTenant, &entity.PaneNode{ID: "ctx", Title: "Ctx", Slug: "ctx", IsContextPane: true, OptionsPayload: map[string]any{}}, "zebra crossing rules"); err != nil {
		t.Fatal(err)
	}
	f.savePane(t, "p", "zebra with many more words that rank this pane below the short ones", map[string]any{})
	wantFound(t, f.panes().SearchContent, "zebra", "ctx", "p")
}

// Resources are found in the COLLECTION_ROUTES categories only, whatever the setting was
// when they were saved, and not after they are deleted.
func TestResourceSearchFollowsCollectionRoutes(t *testing.T) {
	f := newFKFixture(t)
	setCollectionRoutes(t)
	if err := f.resources().Store(fkTenant, resourceNode("person", "people", []any{"walrus", "body"}), nil); err != nil {
		t.Fatal(err)
	}
	if err := f.resources().Store(fkTenant, resourceNode("thing", "product", "walrus"), nil); err != nil {
		t.Fatal(err)
	}
	if err := f.resources().Update(fkTenant, resourceNode("person", "people", []any{"walrus", "second"}), nil); err != nil {
		t.Fatal(err)
	}
	wantFound(t, f.resources().SearchBodies, "walrus")
	setCollectionRoutes(t, "people")
	wantFound(t, f.resources().SearchBodies, "walrus", "person")
	setCollectionRoutes(t, "people", "product")
	wantFound(t, f.resources().SearchBodies, "walrus", "person", "thing")
	if err := f.resources().Delete(fkTenant, "person"); err != nil {
		t.Fatal(err)
	}
	wantFound(t, f.resources().SearchBodies, "walrus", "thing")
	f.expect(t, map[string]int{`SELECT COUNT(*) FROM resource_body_fts`: 1})
}

// Nothing a visitor types is an error, and finished phrases find their page.
func TestSearchAcceptsAnyInput(t *testing.T) {
	f := newFKFixture(t)
	setCollectionRoutes(t, "people")
	for _, input := range []string{
		`"`, `a"b`, `(`, `)`, `+hello`, `C++`, `hello AND`, `hello OR`, `NOT`, `NEAR(a b)`, `don't`, `e-mail`, `-hello`,
		`foo:bar`, `content:hello`, `*`, `   `, `hello, world`, `24/7`, `a.b`, "a\x00b", "\x00", string(rune(0xFEFF)),
		string(rune(0x202E)), "a\nb", "\xff\xfe\xfd", strings.Repeat("hello ", 500),
	} {
		for name, search := range map[string]func(string, string) ([]repositories.FTSResult, error){
			"panes": f.panes().SearchContent, "pages": f.pages().SearchMetadata, "resources": f.resources().SearchBodies,
		} {
			if _, err := search(fkTenant, input); err != nil {
				t.Errorf("%s, %q: %v", name, input, err)
			}
		}
	}
	f.savePane(t, "p", "Welcome to the visitor's guide. Don't e-mail: Node.js, covid-19, Café, résumé, москва, 東京タワー", map[string]any{})
	for _, input := range []string{
		"welcome to the", "visitor's", "don’t", "e-mail", "node.js", "covid 19", "2026 guide", "gui", "café", "cafe", "CAFÉ",
		"résumé", "МОСКВА", "東京",
	} {
		wantFound(t, f.panes().SearchContent, input, "p")
	}
	wantFound(t, f.panes().SearchContent, "welcome elephant")
}
