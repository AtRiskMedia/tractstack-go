package press

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/sitereader"
)

func sorted(values []string) []string {
	values = slices.Clone(values)
	slices.Sort(values)
	return values
}

var (
	pictureMark = regexp.MustCompile(`⟦[ap]\d+⟧`)
	mdLink      = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	hexColour   = regexp.MustCompile(`^#?([0-9a-fA-F]{6})$`)
	// answerPattern is the editor's rule for an answer (visitorQuestion.ts).
	answerPattern = regexp.MustCompile(`^[a-zA-Z]([a-zA-Z0-9?!]| [a-zA-Z0-9?!])*$`)
	slugLetters   = regexp.MustCompile(`[^a-z0-9]+`)
)

// plainWords is a text as it is compared: without marks, markup, the shape of its quotes
// and dashes, or its line breaks.
func plainWords(s string) string {
	s = pictureMark.ReplaceAllString(s, " ")
	s = mdLink.ReplaceAllString(s, "$1")
	s = strings.Map(func(r rune) rune {
		switch r {
		case '*', '_', '#', '>', '\\', '`', '\u200b', '\u200d', '\ufeff', '\u00ad':
			return -1
		case '‘', '’', 'ʼ':
			return '\''
		case '“', '”', '«', '»':
			return '"'
		case '‐', '‑', '‒', '–', '—', '―':
			return '-'
		}
		return unicode.ToLower(r)
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// proveFacts keeps the facts whose quoted words are in the source, and says where.
func proveFacts(facts []Fact, pages []sitereader.Page) []Fact {
	texts := make([]string, len(pages))
	for i, page := range pages {
		texts[i] = plainWords(page.Title + "\n" + page.Description + "\n" + page.Text)
	}
	proved, seen := []Fact{}, map[string]bool{}
	for _, fact := range facts {
		quote := plainWords(fact.Quote)
		if len(quote) < 3 || fact.ID == "" || seen[fact.ID] {
			continue
		}
		for i, page := range texts {
			if strings.Contains(page, quote) {
				seen[fact.ID] = true
				fact.From = pages[i].Address
				proved = append(proved, fact)
				break
			}
		}
	}
	return proved
}

// commonWords tell languages apart: each list holds words of one language that the
// others here do not use.
var commonWords = map[string][]string{
	"en": {"the", "and", "with", "your", "from", "that", "this", "are", "you", "our", "for", "their"},
	"fr": {"les", "des", "une", "nous", "vous", "avec", "pour", "dans", "est", "votre", "nos", "aux"},
	"es": {"los", "las", "una", "con", "para", "nuestro", "usted", "del", "más", "está", "nuestra", "y"},
	"de": {"der", "die", "und", "mit", "für", "ist", "wir", "sie", "ein", "eine", "nicht", "das"},
	"it": {"gli", "della", "sono", "che", "per", "nostro", "il", "di", "più", "con", "delle", "nostra"},
	"pt": {"os", "uma", "com", "para", "não", "você", "nosso", "dos", "são", "mais", "nossa", "em"},
	"nl": {"het", "een", "van", "voor", "met", "zijn", "wij", "niet", "ons", "bij", "ook", "naar"},
}

// languageOf is the language a text is plainly in, or "" when it cannot be told.
func languageOf(s string) string {
	counts := map[string]int{}
	for _, word := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) }) {
		for language, words := range commonWords {
			if slices.Contains(words, word) {
				counts[language]++
			}
		}
	}
	best, second, language := 0, 0, ""
	for name, count := range counts {
		if count > best || count == best && name < language {
			best, second, language = count, max(second, best), name
		} else {
			second = max(second, count)
		}
	}
	if best < 5 || best < second*2 {
		return ""
	}
	return language
}

// baseLanguage is the language of a tag: fr of fr-CA.
func baseLanguage(tag string) string {
	base, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(tag)), "-")
	return base
}

var languageNames = map[string]string{"en": "English", "fr": "French", "es": "Spanish", "de": "German", "it": "Italian", "pt": "Portuguese", "nl": "Dutch"}

func languageName(tag string) string {
	if name := languageNames[baseLanguage(tag)]; name != "" {
		return name + " (" + tag + ")"
	}
	return tag
}

// stockIn lists the stock phrases a text holds.
func stockIn(s string) []string {
	s = plainWords(s)
	var found []string
	for _, phrase := range stockPhrases {
		if strings.Contains(s, phrase) {
			found = append(found, phrase)
		}
	}
	return found
}

func hexOf(colour, otherwise string) string {
	if match := hexColour.FindStringSubmatch(strings.TrimSpace(colour)); match != nil {
		return "#" + strings.ToLower(match[1])
	}
	return otherwise
}

// onDark reports whether light text reads better than dark on a colour.
func onDark(colour string) bool {
	n, err := strconv.ParseUint(strings.TrimPrefix(hexOf(colour, "#ffffff"), "#"), 16, 32)
	return err == nil && float64(n>>16&255)*0.299+float64(n>>8&255)*0.587+float64(n&255)*0.114 < 140
}

// slugOf is a text as an address: letters without their accents, digits and hyphens.
func slugOf(s string) string {
	plain := strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) || strings.ContainsRune("'’ʼ", r) {
			return -1
		}
		return r
	}, norm.NFD.String(strings.ToLower(s)))
	return strings.Trim(slugLetters.ReplaceAllString(plain, "-"), "-")
}

// planRules is what code holds a plan to.
type planRules struct {
	facts    map[string]bool
	pictures map[string]bool
	hrefs    map[string]bool
	videos   map[string]bool
	// slugs are the pages the site will have, menu what leads to them.
	slugs map[string]bool
	menu  []Link
	// blocks are the kinds of list a pane may show, lists what is in them.
	blocks []string
	lists  *Lists
	// placed are the kinds of list that have a page of their own.
	placed map[string]bool
}

var bands = []string{"light", "soft", "dark", "deep"}

var layouts = map[string][]string{
	kindPeople: {"portraits", "names"}, kindNews: {"cards", "lines"}, kindEvents: {"next", "list"}, kindQuestions: {"folded", "open"},
}

// planned puts a pane right: only facts, pictures, videos, lists and links that exist.
func (rules planRules) planned(pane *Pane, look Look) {
	keep := func(ids []string, known map[string]bool) []string {
		kept := []string{}
		for _, id := range ids {
			if known[id] && !slices.Contains(kept, id) {
				kept = append(kept, id)
			}
		}
		return kept
	}
	pane.Facts, pane.Pictures = keep(pane.Facts, rules.facts), keep(pane.Pictures, rules.pictures)
	pane.Background = hexOf(pane.Background, hexOf(look.Palette.Paper, "#ffffff"))
	if pane.Kind == "video" && !rules.videos[pane.VideoID] {
		pane.Kind = "creative"
		pane.VideoID = ""
	}
	if layouts[pane.Kind] != nil {
		rules.block(pane, look)
	} else {
		pane.Block = nil
	}
	actions := []Link{}
	for _, action := range pane.Actions {
		page, inSite := strings.CutPrefix(action.Href, "/")
		if pane.Kind == "mailing-list" || pane.Kind == "contact-form" || inSite && rules.slugs["/"+strings.Trim(page, "/")] || rules.hrefs[action.Href] {
			if inSite {
				action.Href = "/" + strings.Trim(page, "/")
			}
			actions = append(actions, action)
		}
	}
	pane.Actions = actions
}

// block puts a pane that shows a list right. One of a kind that is not offered is left as a
// section to be written.
func (rules planRules) block(pane *Pane, look Look) {
	if !slices.Contains(rules.blocks, pane.Kind) || rules.lists == nil {
		pane.Kind, pane.Block = "creative", nil
		return
	}
	if pane.Block == nil {
		pane.Block = &ListPane{}
	}
	block := *pane.Block
	if !slices.Contains(layouts[pane.Kind], block.Layout) {
		block.Layout = layouts[pane.Kind][0]
	}
	items := *rules.lists.of(pane.Kind)
	if block.Layout == "portraits" && !slices.ContainsFunc(items, func(item Item) bool { return item.Picture != "" }) {
		block.Layout = "names"
	}
	if !slices.Contains(bands, block.Band) {
		block.Band = "light"
	}
	block.Limit = max(0, min(block.Limit, 60))
	only := []string{}
	for _, wanted := range block.Only {
		if at := slices.IndexFunc(items, func(item Item) bool { return item.Key == wanted || plainWords(item.Title) == plainWords(wanted) }); at >= 0 && !slices.Contains(only, items[at].Key) {
			only = append(only, items[at].Key)
		}
	}
	block.Only = only
	pane.Block = &block
	palette := look.Palette
	pane.Background = map[string]string{"light": palette.Paper, "soft": palette.Quiet, "dark": palette.Ink, "deep": palette.Second}[block.Band]
	pane.Background = hexOf(pane.Background, "#ffffff")
	pane.Facts, pane.Pictures, pane.Actions, pane.VideoID = []string{}, []string{}, []Link{}, ""
}

// tidy puts the plan of the look and of Home right. It gives a half-written plan the same
// keys as the whole one.
func (rules planRules) tidy(plan *Plan) {
	palette := &plan.Look.Palette
	palette.Ink, palette.Paper = hexOf(palette.Ink, "#111111"), hexOf(palette.Paper, "#ffffff")
	palette.Accent, palette.Second, palette.Quiet = hexOf(palette.Accent, palette.Ink), hexOf(palette.Second, palette.Ink), hexOf(palette.Quiet, palette.Paper)
	plan.Look.Fonts = fontPairID(plan.Look.Fonts)
	plan.About = SiteWords{Slogan: strings.TrimSuffix(clipped(plan.About.Slogan, 90), "."), Description: clipped(plan.About.Description, 200)}
	plan.FooterLine = clipped(plan.FooterLine, 150)
	plan.Menu = rules.menu
	plan.Pages = plan.Pages[:min(len(plan.Pages), 1)]
	for p := range plan.Pages {
		plan.Pages[p].Slug = "/"
		rules.panes(&plan.Pages[p], "00", plan.Look)
	}
}

// panes puts a page's panes right, and gives them keys that begin with the page's.
func (rules planRules) panes(page *Page, key string, look Look) {
	page.Panes = page.Panes[:min(len(page.Panes), 8)]
	for i := range page.Panes {
		pane := &page.Panes[i]
		name := slugOf(pane.ID)
		pane.ID = fmt.Sprintf("%s-%d-%s", key, i, strings.Trim(name[:min(len(name), 24)], "-"))
		rules.planned(pane, look)
	}
}

// page puts the plan of another page right: its own facts are proved as the study's are.
func (rules planRules) page(plan *Page, page DealtPage, look Look, pages []sitereader.Page) {
	plan.Slug, plan.Title = "/"+page.Slug, page.Name
	short := strings.Trim(page.Key[:min(len(page.Key), 30)], "-")
	renamed := map[string]string{}
	for i := range plan.Facts {
		was := plan.Facts[i].ID
		plan.Facts[i].ID = fmt.Sprintf("%s-x%d", short, i+1)
		if _, twice := renamed[was]; !twice {
			renamed[was] = plan.Facts[i].ID
		}
	}
	if rules.lists != nil {
		pages = slices.Clone(pages)
		for _, item := range rules.lists.Services {
			pages = append(pages, sitereader.Page{Address: item.Own, Title: item.Title, Text: item.Text})
		}
	}
	plan.Facts = proveFacts(plan.Facts, pages)
	for _, fact := range plan.Facts {
		rules.facts[fact.ID] = true
	}
	for i := range plan.Panes {
		for j, id := range plan.Panes[i].Facts {
			if now := renamed[id]; now != "" && rules.facts[now] {
				plan.Panes[i].Facts[j] = now
			}
		}
	}
	rules.panes(plan, short, look)
	// A list with a page of its own is on Home and there. Elsewhere it is shown only for the
	// items that belong to this page.
	plan.Panes = slices.DeleteFunc(plan.Panes, func(pane Pane) bool {
		return pane.Block != nil && rules.placed[pane.Kind] && len(pane.Block.Only) == 0
	})
}

// half reads a plan that is still being written, up to its last finished section. ok is
// false while there is none.
func half(written string) (plan Plan, ok bool) {
	var open []byte
	cut, quoted, escaped := -1, false, false
	for i := 0; i < len(written); i++ {
		c := written[i]
		switch {
		case quoted && escaped:
			escaped = false
		case quoted && c == '\\':
			escaped = true
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '{' || c == '[':
			open = append(open, c)
		case c == '}' || c == ']':
			if c == '}' && string(open) == "{[{[{" {
				cut = i
			}
			if len(open) > 0 {
				open = open[:len(open)-1]
			}
		}
	}
	if cut < 0 || json.Unmarshal([]byte(written[:cut+1]+"]}]}"), &plan) != nil {
		return Plan{}, false
	}
	return plan, true
}

const maxVisitorKinds = 4

// leastWords is how much content a path must have to be one. Less is a mention.
const leastWords = 15

// whoComes holds the paths to the source. A path is what is written in it, word for word,
// and belongs to one path only: what was not found, or is another's already, does not count,
// and a path left with too little is none.
func whoComes(listed []Visitor, pages []sitereader.Page, lists *Lists, have []Visitor, leads func(href string) bool) []Visitor {
	texts := make([]string, len(pages))
	for i, page := range pages {
		texts[i] = plainWords(page.Text)
	}
	// People are no answer: they are one list, and it is shown whole.
	titles := map[string]Item{}
	for _, kind := range listKinds {
		if kind == kindPeople {
			continue
		}
		for _, item := range *lists.of(kind) {
			titles[plainWords(item.Title)] = item
		}
	}
	seen, used := map[string]bool{}, []string{}
	for _, kind := range have {
		seen[strings.ToLower(kind.Name)] = true
		for _, said := range kind.words() {
			used = append(used, strings.Trim(plainWords(said.Words), " ."))
		}
	}
	kinds := []Visitor{}
	for _, kind := range listed {
		kind.Name = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
			switch r {
			case '\'', '’', '.', ',', '"':
				return -1
			case '-', '/':
				return ' '
			}
			return r
		}, kind.Name)), " ")
		if kind.Name == "" || len(kind.Name) > 80 || seen[strings.ToLower(kind.Name)] || len(have)+len(kinds) >= maxVisitorKinds {
			continue
		}
		found, items, words, own := []Said{}, []string{}, 0, []string{}
		for _, said := range kind.Found[:min(len(kind.Found), 8)] {
			plain := strings.Trim(plainWords(said.Words), " .")
			if len(plain) < 3 || slices.ContainsFunc(append(slices.Clone(used), own...), func(other string) bool { return strings.Contains(other, plain) || strings.Contains(plain, other) }) {
				continue
			}
			if at := slices.IndexFunc(texts, func(page string) bool { return strings.Contains(page, plain) }); at >= 0 {
				found = append(found, Said{Words: squash(plainText(said.Words)), From: pages[at].Address})
				own, words = append(own, plain), words+len(strings.Fields(plain))
			}
		}
		for _, title := range kind.Items {
			if known, ok := titles[plainWords(title)]; ok && !slices.Contains(items, known.Title) {
				items, words = append(items, known.Title), words+len(strings.Fields(known.Title))+len(strings.Fields(known.Text))
			}
		}
		if words < leastWords {
			continue
		}
		if !leads(kind.Href) {
			kind.Href = ""
		}
		used = append(used, own...)
		seen[strings.ToLower(kind.Name)] = true
		kinds = append(kinds, Visitor{Key: fmt.Sprintf("v%d", len(have)+len(kinds)+1), Name: kind.Name, Came: clipped(kind.Came, 300), What: clipped(kind.What, 300), Found: found, Items: items, Action: clipped(kind.Action, 80), Href: kind.Href, By: "loop"})
	}
	return kinds
}
