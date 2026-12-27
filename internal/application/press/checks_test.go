package press

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/sitereader"
)

func TestFactsAreProvedByTheirWords(t *testing.T) {
	pages := []sitereader.Page{
		{Address: "https://a.example/", Text: "We’ve fixed **bikes** since\n1998 ⟦p1⟧ on [Queen Street](https://maps.example)."},
		{Address: "https://a.example/about", Text: "Sam runs the shop."},
	}
	kept := proveFacts([]Fact{
		{ID: "f1", Quote: "We've fixed bikes since 1998 on Queen Street"},
		{ID: "f2", Quote: "Sam runs the shop"},
		{ID: "f3", Quote: "Sam runs two shops"},
		{ID: "f1", Quote: "Sam"},
		{ID: "f4", Quote: ""},
	}, pages)
	if len(kept) != 2 || kept[0].From != "https://a.example/" || kept[1].From != "https://a.example/about" {
		t.Errorf("kept %+v", kept)
	}
}

func TestWhoComes(t *testing.T) {
	pages := []sitereader.Page{{Address: "/a", Text: "**No appointment** is needed ⟦a3⟧ here."}, {Address: "/b", Text: "Bring ID."}}
	lists := &Lists{Services: []Item{{Key: "food-bank", Title: "Food Bank"}}}
	kind := func(name, words, item string) Visitor {
		return Visitor{Name: name, Href: "/gone", Needs: []Need{{Need: "q", Found: []Said{{Words: words}}, Items: []string{item}}}}
	}
	kinds := whoComes([]Visitor{
		kind("I'm hungry", "no appointment is needed here", "food bank"), kind("I'm hungry.", "Bring ID", ""), kind("Nobody is answered", "We never close", "Nothing"),
		kind("I need ID", "bring id.", ""), kind("Three", "ID", ""), kind("Four", "", "Food Bank"), kind("Five", "Bring ID", ""),
	}, pages, lists, func(href string) bool { return false })
	names := []string{}
	for _, kind := range kinds {
		names = append(names, kind.Key+" "+kind.Name)
	}
	if !slices.Equal(names, []string{"v1 Im hungry", "v2 I need ID", "v3 Four", "v4 Five"}) {
		t.Fatalf("kinds %q", names)
	}
	if first := kinds[0]; first.Href != "" || first.Needs[0].Found[0].From != "/a" || first.Needs[0].Items[0] != "Food Bank" || kinds[1].Needs[0].Found[0].From != "/b" {
		t.Errorf("first %+v", first)
	}
}

func TestItemsAreCutFromThePage(t *testing.T) {
	pages := []sitereader.Page{{Address: "https://x.example/news", Text: "# News\n\n### [First night](x) ⟦p1⟧\n\n**Dec 17, 26**\n\nMusic began. ⟦p2⟧\n\nIt ended.\n\nRead More ⟦a1⟧\n\nSeptember 9, 2026 — **Second night**\n\n**04**Jun\n\nMore music.\n\n## About us\n\nNot news."}}
	read := &readResult{Site: &sitereader.Site{Pages: pages, Ways: map[string]string{"a1": "https://x.example/first"}, Pictures: []sitereader.Picture{{ID: "p1"}}}}
	point := func(title, when, date string) listed {
		return listed{Kind: "news", Title: title, Page: 1, When: when, Date: date, Picture: "p1", Own: "⟦a1⟧", Link: "https://evil.example"}
	}
	news := cutLists([]listed{point("First night", "Dec 17, 26", "2026-12-17"), point("Second night", "04 Jun", "2026-06-04"), point("Third night", "", ""), {Kind: "nonsense", Title: "News", Page: 1}, {Kind: "news", Title: "News", Page: 9}}, read).News
	if len(news) != 2 {
		t.Fatalf("items %+v", news)
	}
	if first := news[0]; first.Text != "Music began.\n\nIt ended." || first.Date != "2026-12-17" || first.Own != "https://x.example/first" || first.Link != "" || first.Picture != "p1" || first.Key != "first-night" {
		t.Errorf("first %+v", first)
	}
	if second := news[1]; second.Text != "More music." || second.When != "04 Jun" || second.Date != "" || second.Picture != "" {
		t.Errorf("second %+v", second)
	}
}

func TestTheDeckIsHeldToTenPages(t *testing.T) {
	words := strings.Repeat("words ", 30)
	lists := &Lists{}
	for i := range 9 {
		lists.Services = append(lists.Services, Item{Title: fmt.Sprint("Service ", i), Text: words})
	}
	keyed(lists.Services)
	deck := Deck{Cards: []Dealt{{Recipe: recipeHome, Pages: []DealtPage{{Key: "home", Name: "Home", On: true}}}, {Recipe: recipePaths, On: true}, {Recipe: kindServices, On: true}}}
	for _, name := range []string{"story", "work", "visit", "join"} {
		deck.Cards = append(deck.Cards, Dealt{Recipe: name, On: true, Pages: []DealtPage{{Name: "Service 1", Slug: "Service 1", On: true}}})
	}
	deck.tidy(lists)
	pages, _ := deck.pages()
	slugs := map[string]bool{}
	for _, page := range pages {
		slugs[page.Slug] = true
	}
	if len(pages) != mostPages-1 || len(slugs) != len(pages) || len(deck.Cards[2].Pages) != mostServices || deck.Cards[6].On {
		t.Errorf("%d pages, %v", len(pages), slugs)
	}
	if menu := deck.menu(); len(menu) != 5 {
		t.Errorf("menu %v", menu)
	}
}

func TestHalfAPlanIsTheStartOfTheWhole(t *testing.T) {
	whole := `{"look":{"idea":"a \"quoted\" } idea","palette":{"ink":"#111"},"rules":["a]"]},"menu":[{"label":"x","href":"/"}],"footerLine":"","pages":[{"slug":"/","title":"Home","panes":[{"id":"one","heading":"A } B","actions":[{"label":"a","href":"/"}]},{"id":"two","heading":"C"}]},{"slug":"about","title":"About","panes":[{"id":"three"}]}]}`
	var full Plan
	if err := json.Unmarshal([]byte(whole), &full); err != nil {
		t.Fatal(err)
	}
	seen := []int{}
	for i := range whole {
		plan, ok := half(whole[:i])
		if !ok {
			continue
		}
		count := 0
		for p, page := range plan.Pages {
			for j, pane := range page.Panes {
				count++
				if pane.Heading != full.Pages[p].Panes[j].Heading {
					t.Fatalf("at %d the pane is %+v", i, pane)
				}
			}
		}
		if len(seen) == 0 || seen[len(seen)-1] != count {
			seen = append(seen, count)
		}
	}
	if !slices.Equal(seen, []int{1, 2, 3}) {
		t.Errorf("sections came as %v", seen)
	}
}

func TestLanguageOf(t *testing.T) {
	for text, want := range map[string]string{
		"We fix the bikes that you ride and love, with parts from your own street and tools for the trade.":          "en",
		"Nous réparons les vélos avec soin pour vous, dans une rue des plus belles, et votre quartier est le nôtre.": "fr",
		"Bikes. Repairs. 1998.": "",
	} {
		if got := languageOf(text); got != want {
			t.Errorf("%q is %q", text, got)
		}
	}
}

func TestStockPhrases(t *testing.T) {
	if found := stockIn("Welcome to our shop. We’ve got you covered"); len(found) != 2 {
		t.Errorf("found %v", found)
	}
	if found := stockIn("Sam has trued wheels on Queen Street since 1998"); len(found) != 0 {
		t.Errorf("found %v in a plain line", found)
	}
}

func TestAPlanHoldsOnlyWhatExists(t *testing.T) {
	rules := planRules{slugs: map[string]bool{"/": true, "/about": true}, menu: []Link{{"In", "/about"}}, facts: map[string]bool{"f1": true}, pictures: map[string]bool{"p1": true}, hrefs: map[string]bool{"https://a.example/x": true}, videos: map[string]bool{"abcdefghijk": true}}
	plan := Plan{Pages: []Page{{Slug: "whatever", Panes: []Pane{{
		ID: "Hero One!", Kind: "video", VideoID: "nope", Facts: []string{"f1", "f9"}, Pictures: []string{"p1", "p1", "p7"}, Background: "red",
		Actions: []Link{{"in", "/about"}, {"out", "https://evil.example"}, {"ok", "https://a.example/x"}, {"js", "javascript:alert(1)"}, {"net", "//evil.example"}, {"gone", "/gone"}},
	}}}, {Slug: "Our People"}, {Slug: "/"}, {Slug: "four"}}}
	rules.tidy(&plan)
	pane := plan.Pages[0].Panes[0]
	if len(plan.Pages) != 1 || plan.Pages[0].Slug != "/" || len(plan.Menu) != 1 {
		t.Errorf("pages %+v", plan.Pages)
	}
	if pane.ID != "00-0-hero-one" || pane.Kind != "creative" || len(pane.Facts) != 1 || len(pane.Pictures) != 1 || len(pane.Actions) != 2 || pane.Background != "#ffffff" {
		t.Errorf("pane %+v", pane)
	}
}

func TestSlugOf(t *testing.T) {
	for text, want := range map[string]string{"Walt's Bicycle Repair": "walts-bicycle-repair", "L’Été à Montréal !": "lete-a-montreal", "/races": "races", "???": ""} {
		if got := slugOf(text); got != want {
			t.Errorf("%q is %q", text, got)
		}
	}
}
