package press

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/sitereader"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// What a site keeps adding to: people, news, events and questions, which become resources
// and are shown by the site's own blocks; and services, which become pages. The model says
// which they are and where they stand. Every word kept is copied from the source by code.

// Item is one of them.
type Item struct {
	// Key names it within the draft.
	Key   string `json:"key"`
	Title string `json:"title"`
	Role  string `json:"role,omitempty"`
	Group string `json:"group,omitempty"`
	// When is its date as it is written; Date and End are the same as YYYY-MM-DD, only when
	// the year is written too.
	When  string `json:"when,omitempty"`
	Date  string `json:"date,omitempty"`
	End   string `json:"end,omitempty"`
	Place string `json:"place,omitempty"`
	// Text is what the source says under its title, as plain paragraphs.
	Text string `json:"text,omitempty"`
	// Picture is the id of the picture that shows it.
	Picture string `json:"picture,omitempty"`
	// Link leads out of the site: a booking, a profile.
	Link string `json:"link,omitempty"`
	// Page is where it was found, and Own the page that is about it alone.
	Page string `json:"page,omitempty"`
	Own  string `json:"own,omitempty"`
	// Article is a news item long enough for a page of its own.
	Article bool `json:"article,omitempty"`
}

// Lists is what was found, by kind.
type Lists struct {
	People    []Item `json:"people"`
	News      []Item `json:"news"`
	Events    []Item `json:"events"`
	Questions []Item `json:"questions"`
	Services  []Item `json:"services"`
}

const (
	kindPeople    = "people"
	kindNews      = "news"
	kindEvents    = "events"
	kindQuestions = "questions"
	kindServices  = "services"

	mostItems    = 60
	mostArticles = 10
	articleWords = 120
	mostItemText = 12_000
)

var listKinds = []string{kindPeople, kindNews, kindEvents, kindQuestions, kindServices}

// of is the list of a kind.
func (lists *Lists) of(kind string) *[]Item {
	switch kind {
	case kindPeople:
		return &lists.People
	case kindNews:
		return &lists.News
	case kindEvents:
		return &lists.Events
	case kindQuestions:
		return &lists.Questions
	}
	return &lists.Services
}

// listed is an item as the model points at it.
type listed struct {
	Kind    string `json:"kind"`
	Title   string `json:"title"`
	Page    int    `json:"page"`
	Role    string `json:"role"`
	Group   string `json:"group"`
	When    string `json:"when"`
	Date    string `json:"date"`
	End     string `json:"end"`
	Place   string `json:"place"`
	Picture string `json:"picture"`
	Own     string `json:"own"`
	Link    string `json:"link"`
}

// sourceText is the source as the model is given it, each page under its number.
func sourceText(pages []sitereader.Page) string {
	var source strings.Builder
	for i, page := range pages {
		part := page.Text
		if len(part) > 30_000 {
			part = strings.ToValidUTF8(part[:30_000], "")
		}
		if source.Len()+len(part) > 180_000 {
			break
		}
		// The end of the source is ours to mark.
		fmt.Fprintf(&source, "=== PAGE %d %s\n%s\n%s\n\n", i+1, page.Address, page.Title, strings.ReplaceAll(part, "</source", "< /source"))
	}
	return source.String()
}

// lists finds what the source keeps adding to.
func (s *Service) lists(t *tenant.Context, read *readResult) (any, int64, error) {
	links, _ := json.Marshal(read.Site.Links)
	var found struct {
		Items []listed `json:"items"`
	}
	_, cost, err := s.ask(t, services.LLMCall{
		System: listsPrompt, Effort: "low", Think: true, MaxTokens: 20_000, Timeout: 3 * time.Minute, Schema: listsSchema, SchemaName: "lists",
		User: fmt.Sprintf("Today is %s.\n<source>\n%s</source>\nLinks out of the site: %s", s.today(), sourceText(read.Site.Pages), links),
	}, &found)
	if err != nil {
		return nil, cost, err
	}
	return cutLists(found.Items, read), cost, nil
}

var (
	headMark = regexp.MustCompile(`^\s*(#{1,6})\s`)
	isoDate  = regexp.MustCompile(`^(\d\d(\d\d))-(\d\d)-(\d\d)$`)
	number   = regexp.MustCompile(`\d+`)
)

// cutLists copies each item out of the page it stands on. One whose title is not there was
// made up, and is left out.
func cutLists(items []listed, read *readResult) *Lists {
	lists := &Lists{People: []Item{}, News: []Item{}, Events: []Item{}, Questions: []Item{}, Services: []Item{}}
	pages := read.Site.Pages
	pictures, links := map[string]bool{}, map[string]bool{}
	for _, picture := range read.Site.Pictures {
		pictures[picture.ID] = true
	}
	for _, link := range read.Site.Links {
		links[link.Address] = true
	}

	// Where each item begins, page by page: an item ends where the next one begins.
	type place struct{ page, line int }
	places := make([]place, len(items))
	starts := map[int][]int{}
	lines := make([][]string, len(pages))
	for i, page := range pages {
		lines[i] = strings.Split(page.Text, "\n")
	}
	from := map[int]int{}
	for i, item := range items {
		places[i] = place{-1, -1}
		page := item.Page - 1
		if page < 0 || page >= len(pages) {
			continue
		}
		title := plainWords(item.Title)
		if title == "" {
			continue
		}
		at := findTitle(lines[page], title, from[page], starts[page])
		if at < 0 {
			at = findTitle(lines[page], title, 0, starts[page])
		}
		if at < 0 {
			continue
		}
		places[i], from[page] = place{page, at}, at+1
		starts[page] = append(starts[page], at)
	}

	used := map[string]bool{}
	for i, item := range items {
		to := lists.of(item.Kind)
		if places[i].page < 0 || len(*to) >= mostItems || !slices.Contains(listKinds, item.Kind) {
			continue
		}
		page := pages[places[i].page]
		whole := plainWords(page.Text)
		inSource := func(said string) string {
			if said = squash(said); said != "" && strings.Contains(whole, plainWords(said)) {
				return strings.TrimSpace(pictureMark.ReplaceAllString(said, ""))
			}
			return ""
		}
		made := Item{Title: squash(plainText(item.Title)), Role: inSource(item.Role), Group: inSource(item.Group), When: inSource(item.When), Place: inSource(item.Place), Page: page.Address}
		if squash(item.When) != "" && made.When == "" && near(lines[places[i].page], places[i].line, item.When) {
			// A date is often laid out in pieces: the day in one element, the month in another.
			made.When = squash(item.When)
		}
		made.Date, made.End = written4(item.Date, made.When), written4(item.End, made.When)
		if pictures[item.Picture] && !used[item.Kind+item.Picture] {
			made.Picture = item.Picture
			used[item.Kind+item.Picture] = true
		}
		if links[item.Link] {
			made.Link = item.Link
		}
		made.Own = read.Site.Ways[strings.Trim(item.Own, "⟦⟧")]
		made.Text = cutText(lines[places[i].page], places[i].line, starts[places[i].page], made)
		*to = append(*to, made)
	}
	for _, kind := range listKinds {
		keyed(*lists.of(kind))
	}
	return lists
}

// keyed gives the items of a list keys that differ.
func keyed(items []Item) {
	seen := map[string]bool{}
	for i := range items {
		name := slugOf(items[i].Title)
		name = strings.Trim(name[:min(len(name), 60)], "-")
		if name == "" {
			name = "item"
		}
		key := name
		for n := 2; seen[key]; n++ {
			key = fmt.Sprintf("%s-%d", name, n)
		}
		seen[key] = true
		items[i].Key = key
	}
}

func squash(s string) string { return strings.Join(strings.Fields(s), " ") }

// findTitle is the line a title stands on, looked for from a line on and not on one that
// is taken.
func findTitle(lines []string, title string, from int, taken []int) int {
	for i := from; i < len(lines); i++ {
		line := plainWords(lines[i])
		if line == "" || slices.Contains(taken, i) {
			continue
		}
		if line == title || strings.HasPrefix(line, title) && len(line) < len(title)+90 || strings.HasPrefix(line, "- "+title) || strings.HasSuffix(line, title) && len(line) < len(title)+60 || headMark.MatchString(lines[i]) && strings.Contains(line, title) {
			return i
		}
	}
	return -1
}

// near reports whether every part of a date stands beside a line.
func near(lines []string, at int, when string) bool {
	around := plainWords(strings.Join(lines[max(0, at-4):min(len(lines), at+5)], " "))
	parts := strings.Fields(plainWords(when))
	return len(parts) > 0 && !slices.ContainsFunc(parts, func(part string) bool { return !strings.Contains(around, strings.Trim(part, ",.")) })
}

// written4 is a date the model read, if the year it gives stands in the words it read it
// from: "26" is enough for 2026.
func written4(date, when string) string {
	match := isoDate.FindStringSubmatch(date)
	if match == nil {
		return ""
	}
	if _, err := time.Parse(time.DateOnly, date); err != nil {
		return ""
	}
	numbers := number.FindAllString(when, -1)
	if slices.Contains(numbers, match[1]) || len(numbers) > 1 && numbers[len(numbers)-1] == match[2] {
		return date
	}
	return ""
}

// plainText is markdown as a reader sees it: no marks, no markup.
func plainText(s string) string {
	s = pictureMark.ReplaceAllString(s, " ")
	s = mdLink.ReplaceAllString(s, "$1")
	return strings.Map(func(r rune) rune {
		switch r {
		case '*', '_', '#', '`', '\\', '\u200b', '\u200d', '\ufeff', '\u00ad':
			return -1
		}
		return r
	}, s)
}

// bare is a line without the spaces and signs that only lay it out.
func bare(s string) string {
	return strings.ReplaceAll(strings.Trim(plainWords(s), " .-…>»"), " ", "")
}

// cutText is what stands under an item's title: up to the next item, or the next heading as
// high as its own. What the item already says of itself is not said again.
func cutText(lines []string, at int, starts []int, item Item) string {
	end := len(lines)
	for _, start := range starts {
		if start > at && start < end {
			end = start
		}
	}
	level := 7
	if match := headMark.FindStringSubmatch(lines[at]); match != nil {
		level = len(match[1])
	}
	var paragraphs []string
	said := map[string]bool{"": true}
	for _, known := range []string{item.Title, item.Role, item.When, item.Group, item.Place, "read more", "learn more", "lire la suite", "en savoir plus"} {
		said[bare(known)] = true
	}
	if rest, begins := strings.CutPrefix(plainWords(lines[at]), plainWords(item.Title)); begins && len(strings.Fields(rest)) > 12 {
		// The title begins the paragraph itself.
		paragraphs = append(paragraphs, squash(plainText(lines[at])))
	}
	for i := at + 1; i < end; i++ {
		if match := headMark.FindStringSubmatch(lines[i]); match != nil && len(match[1]) <= level {
			break
		}
		line := squash(plainText(lines[i]))
		if said[bare(line)] || !strings.ContainsFunc(line, func(r rune) bool {
			return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r > 127 || r >= '0' && r <= '9'
		}) {
			continue
		}
		if len(strings.Join(paragraphs, "\n\n"))+len(line) > mostItemText {
			break
		}
		paragraphs = append(paragraphs, line)
	}
	return strings.Join(paragraphs, "\n\n")
}

// more reads the pages that news and services have to themselves and that were not read
// yet, and takes their words in place of the few beside the link.
func (s *Service) more(b *build, read *readResult, lists *Lists) (any, int64, error) {
	known := map[string]string{}
	for _, page := range read.Site.Pages {
		known[strings.TrimSuffix(page.Address, "/")] = page.Text
	}
	var wanted []string
	for _, list := range []struct {
		items []Item
		most  int
	}{{lists.Services, 6}, {lists.News, 8}} {
		n := 0
		for _, item := range list.items {
			if _, ok := known[strings.TrimSuffix(item.Own, "/")]; item.Own != "" && !ok && n < list.most && !slices.Contains(wanted, item.Own) {
				wanted = append(wanted, item.Own)
				n++
			}
		}
	}
	if len(wanted) > 0 && b.source.Kind == "website" {
		reader := s.reader(b)
		// The site is read into a copy: what was read first stays as it was.
		site := *read.Site
		site.Pages, site.Pictures, site.Links = slices.Clone(site.Pages), slices.Clone(site.Pictures), slices.Clone(site.Links)
		site.Ways = map[string]string{}
		for mark, address := range read.Site.Ways {
			site.Ways[mark] = address
		}
		for _, page := range reader.More(context.Background(), &site, wanted) {
			known[strings.TrimSuffix(page.Address, "/")] = page.Text
		}
	}
	for _, kind := range []string{kindNews, kindServices} {
		items := *lists.of(kind)
		for i := range items {
			if whole, ok := known[strings.TrimSuffix(items[i].Own, "/")]; ok && items[i].Own != "" {
				rows := strings.Split(whole, "\n")
				at := max(0, findTitle(rows, plainWords(items[i].Title), 0, nil))
				if own := cutText(append(slices.Clone(rows), ""), at, nil, items[i]); len(own) > len(items[i].Text) {
					items[i].Text = own
				}
			}
		}
	}
	articles := 0
	for i := range lists.News {
		item := &lists.News[i]
		if articles < mostArticles && len(strings.Fields(item.Text)) >= articleWords {
			item.Article = true
			articles++
		}
	}
	return lists, 0, nil
}

// found gives the lists of a build, as far as they are known.
func (b *build) lists() *Lists {
	lists := &Lists{}
	if !b.result("more", lists) {
		b.result("lists", lists)
	}
	return lists
}
