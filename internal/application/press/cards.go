package press

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/sitereader"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// What was read is dealt back to its author as cards, before anything is made of it. A card
// is a recipe: the pages it makes, and why it was dealt. A recipe is added by adding a line
// to recipes, and its words to the browser's cards.ts.

// DealtPage is a page a card makes.
type DealtPage struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Slug string `json:"slug"`
	// What says what the page is to do for a visitor.
	What string `json:"what"`
	// Description is what a search result says of it.
	Description string `json:"description,omitempty"`
	// Of is the key of the service a page is about.
	Of string `json:"of,omitempty"`
	On bool   `json:"on"`
}

// Dealt is a card. Paths has no pages: it adds to Home.
type Dealt struct {
	Recipe string      `json:"recipe"`
	On     bool        `json:"on"`
	Why    string      `json:"why"`
	Pages  []DealtPage `json:"pages"`
	// Count is how many people, posts, events, questions or services it holds.
	Count int `json:"count,omitempty"`
}

// Deck is all of a build's cards: those dealt, which are on, and those it could also have.
type Deck struct {
	Cards []Dealt `json:"cards"`
}

const (
	recipeHome  = "home"
	recipePaths = "paths"

	mostPages    = 10
	mostServices = 6
)

// recipe is a card there can be. ready says whether the source can fill it.
type recipe struct {
	name string
	// slug and what are the page's when nobody says otherwise. A block page is the site's own
	// block and no more, so it is planned here and by no model.
	slug  string
	what  string
	block string
	ready func(b *build, study Study, lists *Lists, read *readResult) int
}

func always(*build, Study, *Lists, *readResult) int { return 1 }

func atLeast(n int, items func(*Lists) []Item) func(*build, Study, *Lists, *readResult) int {
	return func(_ *build, _ Study, lists *Lists, _ *readResult) int {
		if count := len(items(lists)); count >= n {
			return count
		}
		return 0
	}
}

var recipes = []recipe{
	{name: recipeHome, what: "who this is, what is here, and the way to it", ready: always},
	{name: recipePaths, ready: func(b *build, study Study, _ *Lists, _ *readResult) int {
		if kinds, candidate := b.kinds(); candidate && baseLanguage(study.Language) == "en" {
			return len(kinds)
		}
		return 0
	}},
	{name: kindServices, slug: "services", what: "a page for each service, about that service alone", ready: atLeast(2, func(lists *Lists) []Item { return tellable(lists.Services) })},
	{name: kindEvents, slug: "events", what: "what is coming", block: "events-list", ready: atLeast(1, func(lists *Lists) []Item { return lists.Events })},
	{name: kindNews, slug: "news", what: "the latest news", block: "news-list", ready: atLeast(3, func(lists *Lists) []Item { return lists.News })},
	{name: kindPeople, slug: "people", what: "the people here", block: "people-list", ready: atLeast(3, func(lists *Lists) []Item { return lists.People })},
	{name: kindQuestions, slug: "questions", what: "what visitors ask, answered", block: "questions-list", ready: atLeast(3, func(lists *Lists) []Item { return answered(lists.Questions) })},
	{name: "story", slug: "about", what: "how they came to do this, and what they stand for", ready: always},
	{name: "work", slug: "work", what: "work they have done, or what people have said of it", ready: always},
	{name: "visit", slug: "visit", what: "where it is, when it is open, how to reach them", ready: always},
	{name: "join", slug: "take-part", what: "how to give, join or volunteer", ready: always},
	{name: "watch", slug: "watch", what: "their videos, and where to begin", ready: func(_ *build, _ Study, _ *Lists, read *readResult) int {
		if len(read.Videos) >= 3 {
			return len(read.Videos)
		}
		return 0
	}},
}

func recipeOf(name string) *recipe {
	if at := slices.IndexFunc(recipes, func(known recipe) bool { return known.name == name }); at >= 0 {
		return &recipes[at]
	}
	return nil
}

// tellable are the services with enough said of them to fill a page.
func tellable(items []Item) []Item {
	return slices.DeleteFunc(slices.Clone(items), func(item Item) bool { return len(strings.Fields(item.Text)) < 25 })
}

func answered(items []Item) []Item {
	return slices.DeleteFunc(slices.Clone(items), func(item Item) bool { return item.Text == "" })
}

type offered struct {
	recipe
	count int
}

// deal asks which of the recipes this source can fill are worth a page, and holds the
// answer to the rules.
func (s *Service) deal(t *tenant.Context, b *build, study Study, lists *Lists, read *readResult) (any, int64, error) {
	var can []offered
	var said strings.Builder
	for _, known := range recipes {
		if count := known.ready(b, study, lists, read); count > 0 {
			if known.name == recipePaths {
				// This one is dealt by rule: deck puts it in.
				continue
			}
			can = append(can, offered{known, count})
			if known.name != recipeHome {
				fmt.Fprintf(&said, "- %s: %s", known.name, known.what)
				if items := lists.titles(known.name); items != "" {
					fmt.Fprintf(&said, " (%d found: %s)", count, items)
				}
				said.WriteString("\n")
			}
		}
	}
	brief, _ := json.Marshal(map[string]any{"name": study.Name, "oneLine": study.OneLine, "type": study.Type, "facts": study.Facts, "gaps": study.Gaps, "destinations": study.Destinations})
	who, _ := json.Marshal(b.check().Offered)
	pages := make([]string, len(read.Site.Pages))
	for i, page := range read.Site.Pages {
		pages[i] = fmt.Sprintf("%d. %s (%d words)", i+1, page.Title, len(strings.Fields(page.Text)))
	}
	var answer struct {
		Cards []struct {
			Recipe string `json:"recipe"`
			Deal   bool   `json:"deal"`
			Why    string `json:"why"`
			Pages  []struct {
				Name        string `json:"name"`
				Slug        string `json:"slug"`
				What        string `json:"what"`
				Of          string `json:"of"`
				Description string `json:"description"`
			} `json:"pages"`
		} `json:"cards"`
	}
	names := make([]string, len(can))
	for i, card := range can {
		names[i] = card.name
	}
	_, cost, err := s.ask(t, services.LLMCall{
		System: dealPrompt(languageName(study.Language)), Effort: "low", Think: true, MaxTokens: 8_000, Timeout: 90 * time.Second,
		Schema: dealSchema(names), SchemaName: "cards",
		User: fmt.Sprintf("<brief>%s</brief>\nWho comes: %s\nPages of the present website:\n%s\nRecipes offered:\n%s", brief, who, strings.Join(pages, "\n"), said.String()),
	}, &answer)
	if err != nil {
		return nil, cost, err
	}
	deck := Deck{}
	card := func(known offered) Dealt {
		made := Dealt{Recipe: known.name, Pages: []DealtPage{}}
		if known.count > 1 {
			made.Count = known.count
		}
		return made
	}
	for _, known := range can {
		if known.name == recipeHome {
			made := card(known)
			made.On = true
			made.Pages = append(made.Pages, DealtPage{Key: "home", Name: "Home", Slug: "", What: known.what, On: true})
			for _, given := range answer.Cards {
				if given.Recipe == known.name {
					made.Why = clipped(given.Why, 200)
				}
			}
			deck.Cards = append(deck.Cards, made)
		}
	}
	for _, given := range answer.Cards {
		at := slices.IndexFunc(can, func(known offered) bool { return known.name == given.Recipe })
		if at < 0 || given.Recipe == recipeHome || slices.ContainsFunc(deck.Cards, func(made Dealt) bool { return made.Recipe == given.Recipe }) {
			continue
		}
		made := card(can[at])
		made.On, made.Why = given.Deal, clipped(given.Why, 200)
		for _, page := range given.Pages {
			of := ""
			if given.Recipe == kindServices {
				service := slices.IndexFunc(lists.Services, func(item Item) bool { return plainWords(item.Title) == plainWords(page.Of) })
				if service < 0 {
					continue
				}
				of = lists.Services[service].Key
			}
			made.Pages = append(made.Pages, DealtPage{Name: clipped(page.Name, 80), Slug: page.Slug, What: clipped(page.What, 300), Description: clipped(page.Description, 200), Of: of, On: true})
		}
		deck.Cards = append(deck.Cards, made)
	}
	// What the model left out can still be had.
	for _, known := range can {
		if !slices.ContainsFunc(deck.Cards, func(made Dealt) bool { return made.Recipe == known.name }) {
			deck.Cards = append(deck.Cards, card(known))
		}
	}
	deck.tidy(lists)
	return deck, cost, nil
}

// titles names a few of the items of a kind, for the model that deals.
func (lists *Lists) titles(kind string) string {
	if !slices.Contains(listKinds, kind) {
		return ""
	}
	items := *lists.of(kind)
	if kind == kindServices {
		items = tellable(items)
	}
	var names []string
	for _, item := range items[:min(len(items), 20)] {
		names = append(names, fmt.Sprintf("%q", item.Title))
	}
	return strings.Join(names, ", ")
}

func clipped(s string, most int) string {
	s = squash(s)
	if runes := []rune(s); len(runes) > most {
		return strings.TrimSpace(string(runes[:most])) + "…"
	}
	return s
}

// tidy gives every card its pages, with addresses that differ, and turns off what is over
// the most pages there can be.
func (deck *Deck) tidy(lists *Lists) {
	slugs, keys := map[string]bool{"": true, "home": true}, map[string]bool{"home": true}
	total := 0
	for i := range deck.Cards {
		card := &deck.Cards[i]
		known := recipeOf(card.Recipe)
		if known == nil || card.Recipe == recipePaths {
			card.Pages = []DealtPage{}
			continue
		}
		if card.Recipe == recipeHome {
			card.On, total = true, total+1
			continue
		}
		most := 1
		if card.Recipe == kindServices {
			most = mostServices
			if len(card.Pages) == 0 {
				for _, item := range tellable(lists.Services) {
					card.Pages = append(card.Pages, DealtPage{Name: item.Title, Of: item.Key, On: true})
				}
			}
		} else if len(card.Pages) == 0 {
			name := strings.ReplaceAll(known.slug, "-", " ")
			card.Pages = []DealtPage{{Name: strings.ToUpper(name[:1]) + name[1:], Slug: known.slug, What: known.what, On: true}}
		}
		card.Pages = card.Pages[:min(len(card.Pages), most)]
		for p := range card.Pages {
			page := &card.Pages[p]
			slug := slugOf(page.Slug)
			if slug == "" {
				slug = slugOf(page.Name)
			}
			if slug == "" {
				slug = known.slug
			}
			slug = strings.Trim(slug[:min(len(slug), 60)], "-")
			unique := slug
			for n := 2; slugs[unique]; n++ {
				unique = fmt.Sprintf("%s-%d", slug, n)
			}
			page.Slug, slugs[unique] = unique, true
			if page.Name = squash(page.Name); page.Name == "" {
				page.Name = strings.ToUpper(unique[:1]) + strings.ReplaceAll(unique[1:], "-", " ")
			}
			if page.Key == "" || keys[page.Key] {
				page.Key = unique
			}
			keys[page.Key] = true
			if card.On && page.On {
				if total++; total > mostPages {
					page.On = false
				}
			}
		}
		if card.On && !slices.ContainsFunc(card.Pages, func(page DealtPage) bool { return page.On }) {
			card.On = false
		}
	}
}

// Choice is what the author does with the cards: Cards in the order and with the names they
// want, and Build to have them built.
type Choice struct {
	Cards []Dealt `json:"cards"`
	Build bool    `json:"build"`
}

// ErrCards is a choice of cards that were not dealt.
var ErrCards = errors.New("those are not the cards of this draft")

// deck is the cards as the author left them. Magic paths come and go with who comes, which
// the author may have changed since the cards were dealt.
func (b *build) deck() (deck Deck, dealt bool) {
	if !b.result("choice", &deck) && !b.result("cards", &deck) {
		return deck, false
	}
	kinds, candidate := b.kinds()
	candidate = candidate && baseLanguage(b.study().Language) == "en"
	at := slices.IndexFunc(deck.Cards, func(card Dealt) bool { return card.Recipe == recipePaths })
	if candidate && at < 0 {
		at = min(1, len(deck.Cards))
		deck.Cards = slices.Insert(deck.Cards, at, Dealt{Recipe: recipePaths, On: true, Pages: []DealtPage{}})
	}
	switch {
	case candidate:
		names := make([]string, len(kinds))
		for i, kind := range kinds {
			names[i] = "“" + kind.Name + "”"
		}
		deck.Cards[at].Count = len(kinds)
		deck.Cards[at].Why = strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1] + ": each is shown what they came for."
	case at >= 0:
		deck.Cards = slices.Delete(deck.Cards, at, at+1)
	}
	return deck, true
}

// asked says the author has asked for the pages.
func (b *build) asked() bool { return b.get("build").State == done }

// Choose keeps what the author changed of the cards, and starts the build when they say so.
func (s *Service) Choose(t *tenant.Context, owner Owner, id string, choice Choice) error {
	b, err := s.find(t, owner, id)
	if err != nil {
		return err
	}
	now, dealt := b.deck()
	if !dealt {
		return ErrUnfinished
	}
	if len(choice.Cards) > 0 {
		if len(choice.Cards) != len(now.Cards) {
			return ErrCards
		}
		next := Deck{}
		for _, wanted := range choice.Cards {
			at := slices.IndexFunc(now.Cards, func(card Dealt) bool { return card.Recipe == wanted.Recipe })
			if at < 0 || slices.ContainsFunc(next.Cards, func(card Dealt) bool { return card.Recipe == wanted.Recipe }) || len(wanted.Pages) != len(now.Cards[at].Pages) {
				return ErrCards
			}
			// Only what an author may change is taken from them: on or off, names, and order.
			card := now.Cards[at]
			card.On, card.Pages = wanted.On || card.Recipe == recipeHome, []DealtPage{}
			for _, page := range wanted.Pages {
				was := slices.IndexFunc(now.Cards[at].Pages, func(known DealtPage) bool { return known.Key == page.Key })
				if was < 0 || slices.ContainsFunc(card.Pages, func(known DealtPage) bool { return known.Key == page.Key }) || len(page.Name) > 120 {
					return ErrCards
				}
				kept := now.Cards[at].Pages[was]
				kept.On = page.On || card.Recipe == recipeHome
				if name := squash(page.Name); name != "" && name != kept.Name {
					kept.Name = name
					if !b.asked() {
						kept.Slug = ""
					}
				}
				card.Pages = append(card.Pages, kept)
			}
			if card.Recipe == recipeHome {
				next.Cards = slices.Insert(next.Cards, 0, card)
				continue
			}
			next.Cards = append(next.Cards, card)
		}
		next.Cards[0].Pages[0].Slug = ""
		next.tidy(b.lists())
		raw, _ := json.Marshal(next)
		if print := fingerprint(json.RawMessage(raw)); b.get("choice").Fingerprint != print {
			if err := s.put(t, b, "choice", step{Fingerprint: print, State: done, Result: raw}); err != nil {
				return err
			}
		}
	}
	if !choice.Build || b.asked() && len(choice.Cards) == 0 {
		return nil
	}
	if b.unchecked() {
		return ErrUnchecked
	}
	if !b.asked() {
		if owner.Sandbox {
			s.Count(t, "build")
		}
		if err := s.put(t, b, "build", step{State: done}); err != nil {
			return err
		}
	}
	s.setStatus(t, b, running)
	s.advance(t, b)
	return nil
}

// pagesOf lists the pages to build besides Home, in order, with the card each is of.
func (deck Deck) pages() (pages []DealtPage, of []string) {
	for _, card := range deck.Cards {
		if !card.On || card.Recipe == recipeHome {
			continue
		}
		for _, page := range card.Pages {
			if page.On && len(pages) < mostPages-1 {
				pages, of = append(pages, page), append(of, card.Recipe)
			}
		}
	}
	return pages, of
}

func (deck Deck) has(recipe string) bool {
	return slices.ContainsFunc(deck.Cards, func(card Dealt) bool { return card.Recipe == recipe && card.On })
}

// blocks are the kinds of list that a pane of this draft may show: those found, unless the
// author turned their card off.
func (deck Deck) blocks(lists *Lists) []string {
	var kinds []string
	for _, known := range recipes {
		if known.block == "" || !deck.has(known.name) && slices.ContainsFunc(deck.Cards, func(card Dealt) bool { return card.Recipe == known.name }) {
			continue
		}
		if len(*lists.of(known.name)) > 0 {
			kinds = append(kinds, known.name)
		}
	}
	return kinds
}

// menu is the site's menu: the first page of each card. Services past the first two are
// reached from Home, where each has its place.
func (deck Deck) menu() []Link {
	menu := []Link{}
	pages, of := deck.pages()
	services := 0
	for i, page := range pages {
		if of[i] == kindServices {
			if services++; services > 2 {
				continue
			}
		}
		menu = append(menu, Link{Label: page.Name, Href: "/" + page.Slug})
	}
	return menu
}

// blockPage is the page of a list: its block, and nothing else to be said.
func blockPage(page DealtPage, kind string, lists *Lists, look Look) Page {
	layout := ""
	switch kind {
	case kindPeople:
		layout = "names"
		if slices.ContainsFunc(lists.People, func(item Item) bool { return item.Picture != "" }) {
			layout = "portraits"
		}
	case kindNews:
		layout = "lines"
		if slices.ContainsFunc(lists.News, func(item Item) bool { return item.Picture != "" }) {
			layout = "cards"
		}
	case kindEvents:
		layout = "next"
	case kindQuestions:
		layout = "folded"
	}
	return Page{Slug: "/" + page.Slug, Title: page.Name, Description: page.Description, Panes: []Pane{{
		ID: page.Key + "-list", Kind: kind, Heading: page.Name, Points: []string{}, VisibleText: []string{}, Facts: []string{}, Pictures: []string{}, Actions: []Link{},
		Block: &ListPane{Layout: layout, Band: "light", Only: []string{}}, Background: hexOf(look.Palette.Paper, "#ffffff"),
	}}}
}

// aboutPage is the source a page is planned from: the item it is about, or the pages of the
// source that speak of it.
func aboutPage(page DealtPage, recipe string, lists *Lists, pages []sitereader.Page) string {
	var about strings.Builder
	if at := slices.IndexFunc(lists.Services, func(item Item) bool { return item.Key == page.Of }); page.Of != "" && at >= 0 {
		item := lists.Services[at]
		fmt.Fprintf(&about, "=== %s\n%s\n\n", item.Title, item.Text)
		if own := slices.IndexFunc(pages, func(known sitereader.Page) bool { return item.Own != "" && known.Address == item.Own }); own >= 0 {
			fmt.Fprintf(&about, "=== PAGE %s\n%s\n\n", pages[own].Address, clipText(pages[own].Text, 10_000))
		}
		return about.String()
	}
	wanted := map[string][]string{
		"story": {"about", "history", "story", "mission", "who we", "propos", "histoire", "values"},
		"work":  {"work", "project", "portfolio", "gallery", "testimonial", "review", "impact", "case"},
		"visit": {"visit", "contact", "hours", "location", "direction", "parking", "accessib", "admission"},
		"join":  {"donate", "give", "join", "volunteer", "support", "member", "don", "benevol", "get involved"},
		"watch": {"video", "watch", "channel", "sermon"},
	}[recipe]
	for i, known := range pages {
		name := strings.ToLower(known.Address + " " + known.Title)
		if i == 0 || slices.ContainsFunc(wanted, func(word string) bool { return strings.Contains(name, word) }) {
			if about.Len() > 30_000 {
				break
			}
			fmt.Fprintf(&about, "=== PAGE %s\n%s\n\n", known.Address, clipText(known.Text, 10_000))
		}
	}
	return about.String()
}

func clipText(s string, most int) string {
	if len(s) > most {
		s = strings.ToValidUTF8(s[:most], "")
	}
	return strings.ReplaceAll(s, "</source", "< /source")
}
