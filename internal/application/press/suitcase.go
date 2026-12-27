package press

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/media"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/chai2010/webp"
	"github.com/disintegration/imaging"
)

// A suitcase is a finished first draft in one file, whole in itself. Pages, panes and
// pictures point at each other by short keys of their own ("page:people", "picture:p1"),
// never by a site's ids. Saving a build is unpacking its suitcase.
const (
	suitcaseFormat  = "tractstack-suitcase"
	suitcaseVersion = 1
	// MaxSuitcase is the most one may weigh when it is made; MaxSuitcaseIn when it is
	// brought.
	MaxSuitcase   = 8 << 20
	MaxSuitcaseIn = 10 << 20
)

var (
	// ErrSuitcase is a file that is not one, or is not whole.
	ErrSuitcase = errors.New("This file is not a draft from Tract Stack, or it is damaged")
	// ErrSuitcaseNewer is one from a later release.
	ErrSuitcaseNewer = errors.New("This draft was made by a newer Tract Stack. Update this one, then bring the draft again")
)

// Suitcase is the file.
type Suitcase struct {
	Format  string `json:"format"`
	Version int    `json:"version"`
	Made    struct {
		At      time.Time `json:"at"`
		In      string    `json:"in"`
		Release string    `json:"release"`
	} `json:"made"`
	Source struct {
		Kind    string `json:"kind"`
		Address string `json:"address"`
	} `json:"source"`
	Site struct {
		Name     string `json:"name"`
		Language string `json:"language"`
		Fonts    string `json:"fonts"`
		Logo     string `json:"logo"`
		// What the site says of itself, and at the foot of every page.
		Slogan      string `json:"slogan,omitempty"`
		Description string `json:"description,omitempty"`
		Footer      string `json:"footer,omitempty"`
	} `json:"site"`
	Understanding *CasedStudy     `json:"understanding,omitempty"`
	Look          *Look           `json:"look,omitempty"`
	Menu          []CasedLink     `json:"menu"`
	Questions     []CasedQuestion `json:"questions,omitempty"`
	Pages         []CasedPage     `json:"pages"`
	Lists         *CasedLists     `json:"lists,omitempty"`
	Pictures      []CasedPicture  `json:"pictures"`
}

// CasedLists are the items the list blocks show. Each becomes a resource of the site.
type CasedLists struct {
	People    []CasedItem `json:"people,omitempty"`
	News      []CasedItem `json:"news,omitempty"`
	Events    []CasedItem `json:"events,omitempty"`
	Questions []CasedItem `json:"questions,omitempty"`
}

// CasedItem is one of them. Weight is its place in the owner's order.
type CasedItem struct {
	Key     string `json:"key"`
	Title   string `json:"title"`
	Role    string `json:"role,omitempty"`
	Group   string `json:"group,omitempty"`
	When    string `json:"when,omitempty"`
	Date    string `json:"date,omitempty"`
	End     string `json:"end,omitempty"`
	Place   string `json:"place,omitempty"`
	Text    string `json:"text,omitempty"`
	Picture string `json:"picture,omitempty"`
	Link    string `json:"link,omitempty"`
	Weight  int    `json:"weight"`
}

// CasedArticle is a page in its author's own words, which no model wrote.
type CasedArticle struct {
	Text    string `json:"text"`
	Picture string `json:"picture,omitempty"`
}

// CasedStudy is what the draft was made from, so it can be gone on with.
type CasedStudy struct {
	Type     string    `json:"type"`
	OneLine  string    `json:"oneLine"`
	Visitors []Visitor `json:"visitors"`
	Facts    []Fact    `json:"facts"`
	Links    []Link    `json:"links"`
	Missing  []string  `json:"missing"`
}

// CasedLink is a line of the menu: to is a page of the file.
type CasedLink struct {
	Label string `json:"label"`
	To    string `json:"to"`
}

// CasedQuestion is a question the pages ask.
type CasedQuestion struct {
	Key      string   `json:"key"`
	Question string   `json:"question"`
	Answers  []string `json:"answers"`
}

// CasedPage is a page with its panes.
type CasedPage struct {
	Key         string      `json:"key"`
	Home        bool        `json:"home"`
	Title       string      `json:"title"`
	Slug        string      `json:"slug"`
	Description string      `json:"description"`
	Panes       []CasedPane `json:"panes"`
	// Article is the whole of a page that has no panes. Published is the day it first was,
	// and Topic what it is filed under.
	Article   *CasedArticle `json:"article,omitempty"`
	Published string        `json:"published,omitempty"`
	Topic     string        `json:"topic,omitempty"`
}

// CasedPane is one pane. Its kind is creative, standard, block, or question for the one
// that asks a question of the file.
type CasedPane struct {
	Key    string          `json:"key"`
	Title  string          `json:"title"`
	Kind   string          `json:"kind"`
	Pane   json.RawMessage `json:"pane"`
	Brief  json.RawMessage `json:"brief,omitempty"`
	Made   json.RawMessage `json:"made,omitempty"`
	For    []CasedFor      `json:"for,omitempty"`
	Edited bool            `json:"edited"`
}

// CasedFor is whom a pane is shown to: absent, everyone sees it.
type CasedFor struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

// CasedPicture is a picture, inside the file.
type CasedPicture struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Alt    string `json:"alt"`
	From   string `json:"from"`
	Data   string `json:"data"`
}

func suitcasePath(tenantID, id string) string {
	return filepath.Join(folder(tenantID, id), "suitcase.json")
}

// Pack gives a finished build as a suitcase. release is the browser's, which holds the
// prompts that wrote it.
func (s *Service) Pack(t *tenant.Context, owner Owner, id, release string) (json.RawMessage, error) {
	b, err := s.find(t, owner, id)
	if err != nil {
		return nil, err
	}
	if b.source.Kind == "suitcase" {
		raw, err := os.ReadFile(suitcasePath(t.TenantID, id))
		if err != nil {
			return nil, ErrNoBuild
		}
		return raw, nil
	}
	view, err := s.View(t, owner, id, 0)
	if err != nil {
		return nil, err
	}
	if !view.Whole || view.Card == nil {
		return nil, ErrUnfinished
	}
	study := b.study()
	in := "site"
	if owner.Sandbox {
		in = "sandbox"
	}
	kit := Suitcase{Format: suitcaseFormat, Version: suitcaseVersion, Look: view.Look, Menu: []CasedLink{}, Pages: []CasedPage{}, Pictures: []CasedPicture{}}
	kit.Made.At, kit.Made.In, kit.Made.Release = s.now(), in, release
	kit.Source.Kind, kit.Source.Address = b.source.Kind, b.source.Address
	kit.Site.Name, kit.Site.Language, kit.Site.Fonts = study.Name, study.Language, view.Look.Fonts
	kit.Site.Slogan, kit.Site.Description, kit.Site.Footer = view.About.Slogan, view.About.Description, view.Footer
	if kit.Site.Description == "" {
		kit.Site.Description = clipped(study.OneLine, 200)
	}
	if view.Card.Logo != "" {
		kit.Site.Logo = "picture:" + view.Card.Logo
	}
	kit.Understanding = &CasedStudy{Type: study.Type, OneLine: study.OneLine, Visitors: view.Card.Visitors, Facts: study.Facts, Links: study.Destinations, Missing: study.Gaps}

	held := []CasedPane{}
	for _, part := range view.Held {
		if !part.Has {
			// Paths are a bonus: one that is not ready does not hold up the draft, and a
			// question with no sections behind it is not asked.
			view.Question = ""
			continue
		}
		pane := part.cased()
		if !part.Loose {
			pane.For = []CasedFor{{Question: "why", Answer: part.Answer}}
		}
		held = append(held, pane)
	}
	if view.Question == "" {
		held = slices.DeleteFunc(held, func(pane CasedPane) bool { return pane.For != nil })
	} else {
		asked := CasedQuestion{Key: "why", Question: view.Question}
		for _, pane := range held {
			for _, who := range pane.For {
				asked.Answers = append(asked.Answers, who.Answer)
			}
		}
		kit.Questions = []CasedQuestion{asked}
		look, _ := json.Marshal(map[string]string{"question": "why", "background": view.Look.Palette.Paper})
		held = append([]CasedPane{{Key: "question", Title: view.Question, Kind: "question", Pane: look}}, held...)
	}

	pages := map[string]string{}
	for i, page := range view.Pages {
		key := pageKey(page.Slug)
		pages[page.Slug] = key
		made := CasedPage{Key: key, Home: i == 0, Title: page.Title, Slug: slugOf(page.Slug), Description: page.Description, Panes: []CasedPane{}}
		if i == 0 {
			made.Slug = slugOf(study.Name)
			if made.Slug == "" {
				made.Slug = "home"
			}
		}
		var edited EditedPage
		if b.result("page:"+key, &edited) {
			made.Panes = edited.Panes
			if edited.Title != "" {
				made.Title = edited.Title
			}
			if i == 0 {
				kit.Questions = edited.Questions
			}
			kit.Pages = append(kit.Pages, made)
			continue
		}
		for at, part := range page.Panes {
			if !part.Has {
				return nil, ErrUnfinished
			}
			made.Panes = append(made.Panes, part.cased())
			if i == 0 && at == 0 {
				made.Panes = append(made.Panes, held...)
			}
		}
		kit.Pages = append(kit.Pages, made)
	}
	for _, link := range view.Menu {
		if key := pages[link.Href]; key != "" {
			kit.Menu = append(kit.Menu, CasedLink{Label: link.Label, To: "page:" + key})
		}
	}

	var read readResult
	b.whatWasRead(&read)
	wanted := b.caseLists(&kit, &read)
	used := b.used(&read, wanted)
	for _, width := range []int{fullPicture, 1200, 900, smallPicture} {
		kit.Pictures = kit.Pictures[:0]
		for _, kept := range read.Pictures {
			if !slices.Contains(used, kept.ID) {
				continue
			}
			picture, err := s.Picture(t, owner, id, kept.ID, width > smallPicture)
			if err != nil {
				return nil, err
			}
			if picture.Width > width {
				narrow(picture, width)
			}
			kit.Pictures = append(kit.Pictures, CasedPicture{ID: picture.ID, Type: picture.Type, Width: picture.Width, Height: picture.Height, Alt: picture.Alt, From: picture.From, Data: picture.Data})
		}
		raw, err := json.Marshal(kit)
		if err != nil {
			return nil, err
		}
		if len(raw) <= MaxSuitcase {
			return raw, nil
		}
	}
	return nil, ErrTooMuch
}

// caseLists puts in the items of the lists that a page shows, and the articles among the news
// as pages. It names the pictures they need.
func (b *build) caseLists(kit *Suitcase, read *readResult) map[string]bool {
	shown := map[string]bool{}
	for _, page := range kit.Pages {
		for _, pane := range page.Panes {
			var block struct {
				Name string `json:"name"`
			}
			if pane.Kind == "block" && json.Unmarshal(pane.Pane, &block) == nil {
				shown[block.Name] = true
			}
		}
	}
	pictures, taken := map[string]bool{}, map[string]bool{}
	for _, page := range kit.Pages {
		taken[page.Key], taken[page.Slug] = true, true
	}
	found := b.lists()
	mark := func(picture string) string {
		if !slices.ContainsFunc(read.Pictures, func(kept StoredPicture) bool { return kept.ID == picture }) {
			return ""
		}
		pictures[picture] = true
		return "picture:" + picture
	}
	lists := &CasedLists{}
	for _, known := range recipes {
		if known.block == "" || !shown[known.block] {
			continue
		}
		cased := []CasedItem{}
		for i, item := range *found.of(known.name) {
			if known.name == kindQuestions && item.Text == "" {
				continue
			}
			if known.name == kindNews && item.Article {
				key := item.Key
				for n := 2; taken[key]; n++ {
					key = fmt.Sprintf("%s-%d", item.Key, n)
				}
				taken[key] = true
				kit.Pages = append(kit.Pages, CasedPage{
					Key: key, Title: item.Title, Slug: key, Description: clipped(item.Text, 155), Panes: []CasedPane{},
					Article: &CasedArticle{Text: item.Text, Picture: mark(item.Picture)}, Published: item.Date, Topic: kindNews,
				})
				continue
			}
			cased = append(cased, CasedItem{
				Key: item.Key, Title: item.Title, Role: item.Role, Group: item.Group, When: item.When, Date: item.Date, End: item.End, Place: item.Place,
				Text: item.Text, Picture: mark(item.Picture), Link: item.Link, Weight: (i + 1) * 10,
			})
		}
		*lists.of(known.name) = cased
	}
	if len(shown) > 0 {
		kit.Lists = lists
	}
	return pictures
}

func (lists *CasedLists) of(kind string) *[]CasedItem {
	switch kind {
	case kindPeople:
		return &lists.People
	case kindNews:
		return &lists.News
	case kindEvents:
		return &lists.Events
	}
	return &lists.Questions
}

// checkLists puts the items of a file right, and names the one that cannot be.
func checkLists(lists *CasedLists, held map[string]bool) string {
	for _, kind := range []string{kindPeople, kindNews, kindEvents, kindQuestions} {
		items, keys := *lists.of(kind), map[string]bool{}
		if len(items) > mostItems {
			return "too many " + kind
		}
		for i := range items {
			item := &items[i]
			said := item.Role + item.Group + item.When + item.Place
			if !casedKey.MatchString(item.Key) || keys[item.Key] || strings.TrimSpace(item.Title) == "" || len(item.Title) > 500 || len(said) > 2000 || len(item.Text) > 2*mostItemText {
				return fmt.Sprintf("%s, item %d", kind, i+1)
			}
			keys[item.Key] = true
			item.Date, item.End = dayOnly(item.Date), dayOnly(item.End)
			if !casedOut.MatchString(item.Link) {
				item.Link = ""
			}
			if !held[strings.TrimPrefix(item.Picture, "picture:")] {
				item.Picture = ""
			}
		}
	}
	return ""
}

func dayOnly(date string) string {
	if _, err := time.Parse(time.DateOnly, date); err != nil {
		return ""
	}
	return date
}

func (part ViewPane) cased() CasedPane {
	pane := CasedPane{Key: part.Key, Title: part.Heading, Kind: part.Made.Kind, Pane: cleaned(part.Made.Pane), Made: part.Made.Made, Edited: part.Edited}
	if part.Brief != nil {
		pane.Brief, _ = json.Marshal(part.Brief)
	}
	return pane
}

func narrow(picture *PictureData, width int) {
	raw, err := base64.StdEncoding.DecodeString(picture.Data)
	if err != nil {
		return
	}
	onePicture.Lock()
	defer onePicture.Unlock()
	opened, err := imaging.Decode(bytes.NewReader(raw))
	if err != nil {
		return
	}
	smaller := imaging.Resize(opened, width, 0, imaging.Lanczos)
	var out bytes.Buffer
	if webp.Encode(&out, smaller, &webp.Options{Quality: 80}) == nil {
		picture.Width, picture.Height = smaller.Bounds().Dx(), smaller.Bounds().Dy()
		picture.Data = base64.StdEncoding.EncodeToString(out.Bytes())
	}
}

var (
	casedKey   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]{0,79}$`)
	casedBlock = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	casedOut   = regexp.MustCompile(`^(https?://[^\s"'<>]+|mailto:[^\s"'<>]+|tel:[0-9+.-]+)$`)
	// A link leads to a page of the file, or out by a way that only opens something.
	casedHref = regexp.MustCompile(`^(#.*|page:[a-z0-9-]+|https?://[^\s"'<>]+|mailto:[^\s"'<>]+|tel:[0-9+.-]+)$`)
	// A button's action goes to a page or an address, and does nothing else.
	casedAction = regexp.MustCompile(`^\(goto \((home|storyFragment [a-z0-9-]+|url https://[^\s()"']+)\)\)$`)
)

// cleaned takes out of a pane every link and action that could do more than lead
// somewhere. Markup is the sanitizer's, which every pane passes when it is served.
func cleaned(raw json.RawMessage) json.RawMessage {
	var tree any
	if json.Unmarshal(raw, &tree) != nil {
		return json.RawMessage(`null`)
	}
	var walk func(any)
	walk = func(node any) {
		switch node := node.(type) {
		case map[string]any:
			for name, value := range node {
				if said, ok := value.(string); ok {
					switch strings.ToLower(name) {
					case "href":
						if said != "" && !casedHref.MatchString(said) {
							node[name] = "#"
						}
					case "data-callback", "callbackpayload":
						if said != "" && !casedAction.MatchString(said) {
							node[name] = ""
						}
					case "srcdoc", "formaction", "action":
						delete(node, name)
					}
				}
				if strings.HasPrefix(strings.ToLower(name), "on") {
					if _, ok := value.(string); ok {
						delete(node, name)
						continue
					}
				}
				walk(value)
			}
		case []any:
			for _, value := range node {
				walk(value)
			}
		}
	}
	walk(tree)
	clean, err := json.Marshal(tree)
	if err != nil {
		return json.RawMessage(`null`)
	}
	return clean
}

// checkPanes puts a page's panes right, and names the one that cannot be.
func checkPanes(panes []CasedPane, answers map[string][]string) string {
	keys := map[string]bool{}
	for j := range panes {
		pane := &panes[j]
		if !casedKey.MatchString(pane.Key) || keys[pane.Key] || len(pane.Title) > 500 || len(pane.Pane) > 2<<20 || len(pane.Brief) > 16<<10 || len(pane.Made) > 16<<10 {
			return fmt.Sprintf("section %d", j+1)
		}
		keys[pane.Key] = true
		for _, who := range pane.For {
			if !slices.Contains(answers[who.Question], who.Answer) {
				return fmt.Sprintf("who section %d is for,", j+1)
			}
		}
		var shape struct {
			HTMLAST *struct {
				Tree []json.RawMessage `json:"tree"`
			} `json:"htmlAst"`
			Name     string `json:"name"`
			Question string `json:"question"`
		}
		ok := json.Unmarshal(pane.Pane, &shape) == nil
		switch pane.Kind {
		case "creative":
			ok = ok && shape.HTMLAST != nil && len(shape.HTMLAST.Tree) > 0
		case "standard":
		case "block":
			ok = ok && casedBlock.MatchString(shape.Name)
		case "question":
			ok = ok && answers[shape.Question] != nil
		default:
			ok = false
		}
		if !ok {
			return fmt.Sprintf("section %d", j+1)
		}
		pane.Pane = cleaned(pane.Pane)
	}
	return ""
}

// EditedPage is a page a person changed in the editor, whole: sections may have been
// added, moved or taken away.
type EditedPage struct {
	Title string      `json:"title"`
	Panes []CasedPane `json:"panes"`
	// Questions are the draft's at the time, which the panes point at.
	Questions []CasedQuestion `json:"questions,omitempty"`
}

// KeepPage keeps a page as it was edited. From then on the draft has it in this form.
func (s *Service) KeepPage(t *tenant.Context, owner Owner, id, key string, page EditedPage) error {
	b, err := s.find(t, owner, id)
	if err != nil {
		return err
	}
	deck, _ := b.deck()
	pages, _ := deck.pages()
	if b.get("plan").State != done || key != "home" && !slices.ContainsFunc(pages, func(planned DealtPage) bool { return pageKey("/"+planned.Slug) == key }) {
		return ErrPane
	}
	if len(page.Panes) > 60 || len(page.Questions) > 10 || len(page.Title) > 300 {
		return ErrTooMuch
	}
	answers := map[string][]string{}
	for _, asked := range page.Questions {
		answers[asked.Key] = asked.Answers
	}
	if at := checkPanes(page.Panes, answers); at != "" {
		return fmt.Errorf("%w (%s)", ErrSuitcase, at)
	}
	raw, err := json.Marshal(page)
	if err != nil {
		return err
	}
	print := fingerprint(json.RawMessage(raw))
	if b.get("page:"+key).Fingerprint == print {
		return nil
	}
	return s.put(t, b, "page:"+key, step{Fingerprint: print, State: done, Result: raw})
}

// pageKey is what a suitcase calls a page of the plan.
func pageKey(slug string) string {
	if key := strings.Trim(slug, "/"); key != "" {
		return key
	}
	return "home"
}

// open checks a file that may come from anyone, and gives it back clean.
func open(raw []byte) (*Suitcase, error) {
	var kit Suitcase
	if len(raw) > MaxSuitcaseIn {
		return nil, ErrTooMuch
	}
	var first struct {
		Format  string `json:"format"`
		Version int    `json:"version"`
	}
	if json.Unmarshal(raw, &first) != nil || first.Format != suitcaseFormat || first.Version < 1 {
		return nil, ErrSuitcase
	}
	if first.Version > suitcaseVersion {
		return nil, ErrSuitcaseNewer
	}
	if err := json.Unmarshal(raw, &kit); err != nil {
		return nil, fmt.Errorf("%w (%v)", ErrSuitcase, err)
	}
	broken := func(what string) (*Suitcase, error) { return nil, fmt.Errorf("%w (%s)", ErrSuitcase, what) }
	if len(kit.Pages) == 0 || len(kit.Pages) > 30 || len(kit.Pictures) > 100 || len(kit.Questions) > 10 || len(kit.Menu) > 20 || len(kit.Site.Name) > 200 {
		return broken("its size")
	}
	kit.Site.Slogan, kit.Site.Description, kit.Site.Footer = clipped(kit.Site.Slogan, 120), clipped(kit.Site.Description, 300), clipped(kit.Site.Footer, 200)
	if kit.Site.Fonts != "" && fontPairID(kit.Site.Fonts) == "" {
		kit.Site.Fonts = ""
	}
	if kit.Site.Language != "" && languageNames[baseLanguage(kit.Site.Language)] == "" {
		kit.Site.Language = "en"
	}
	answers := map[string][]string{}
	for i, asked := range kit.Questions {
		if !casedKey.MatchString(asked.Key) || answers[asked.Key] != nil || strings.TrimSpace(asked.Question) == "" || len(asked.Question) > 300 || strings.ContainsAny(asked.Question, "()|") || len(asked.Answers) < 2 || len(asked.Answers) > 8 {
			return broken(fmt.Sprintf("question %d", i+1))
		}
		for _, answer := range asked.Answers {
			if !answerPattern.MatchString(answer) || len(answer) > 128 {
				return broken(fmt.Sprintf("an answer of question %d", i+1))
			}
		}
		answers[asked.Key] = asked.Answers
	}
	pages, homes := map[string]bool{}, 0
	for i := range kit.Pages {
		page := &kit.Pages[i]
		if !casedKey.MatchString(page.Key) || pages[page.Key] || strings.TrimSpace(page.Title) == "" || len(page.Title) > 300 || len(page.Description) > 1000 || len(page.Panes) == 0 == (page.Article == nil) || len(page.Panes) > 60 || page.Home && page.Article != nil {
			return broken(fmt.Sprintf("page %d", i+1))
		}
		pages[page.Key] = true
		if page.Home {
			homes++
		}
		if page.Slug = slugOf(page.Slug); page.Slug == "" {
			page.Slug = "page"
		}
		if at := checkPanes(page.Panes, answers); at != "" {
			return broken(fmt.Sprintf("%s of page %d", at, i+1))
		}
		page.Published = dayOnly(page.Published)
		if page.Article == nil || page.Topic != kindNews {
			page.Topic = ""
		}
		if page.Article != nil && (strings.TrimSpace(page.Article.Text) == "" || len(page.Article.Text) > 2*mostItemText) {
			return broken(fmt.Sprintf("page %d", i+1))
		}
	}
	if homes > 1 {
		return broken("two home pages")
	}
	kit.Menu = slices.DeleteFunc(kit.Menu, func(link CasedLink) bool {
		key, ok := strings.CutPrefix(link.To, "page:")
		return !ok || !pages[key] || len(link.Label) > 100
	})
	held := map[string]bool{}
	for i := range kit.Pictures {
		picture := &kit.Pictures[i]
		data, err := base64.StdEncoding.DecodeString(picture.Data)
		if err != nil || !casedKey.MatchString(picture.ID) || held[picture.ID] {
			return broken(fmt.Sprintf("picture %d", i+1))
		}
		if picture.Type, err = media.CheckDownloadedImage(data); err != nil {
			return broken(fmt.Sprintf("picture %d", i+1))
		}
		held[picture.ID] = true
	}
	for i := range kit.Pages {
		if article := kit.Pages[i].Article; article != nil && !held[strings.TrimPrefix(article.Picture, "picture:")] {
			article.Picture = ""
		}
	}
	if kit.Lists != nil {
		if at := checkLists(kit.Lists, held); at != "" {
			return broken(at)
		}
	}
	if !held[strings.TrimPrefix(kit.Site.Logo, "picture:")] {
		kit.Site.Logo = ""
	}
	return &kit, nil
}

// Bring takes a suitcase in. It becomes a build that is ready to save.
func (s *Service) Bring(t *tenant.Context, owner Owner, raw []byte) (string, error) {
	kit, err := open(raw)
	if err != nil {
		return "", err
	}
	clean, err := json.Marshal(kit)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if current, err := s.Current(t, owner); err != nil {
		return "", err
	} else if current != "" {
		return "", ErrBuilding
	}
	b := &build{id: security.GenerateULID(), owner: owner.ID, status: ready, source: Source{Kind: "suitcase", Address: kit.Source.Address}, created: s.now(), steps: map[string]*step{}, again: map[string]bool{}, version: 1}
	if err := os.MkdirAll(folder(t.TenantID, b.id), 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(suitcasePath(t.TenantID, b.id), clean, 0o600); err != nil {
		return "", err
	}
	if err := s.insert(t, b, ""); err != nil {
		_ = os.RemoveAll(folder(t.TenantID, b.id))
		return "", err
	}
	s.live[t.TenantID+"/"+b.id] = b
	return b.id, nil
}
