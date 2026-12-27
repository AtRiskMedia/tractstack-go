package press

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"context"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
)

// DraftRequest is a section handed over to be drafted: the two messages the editor's own
// prompt makes of its brief.
type DraftRequest struct {
	Brief  string `json:"brief"`
	System string `json:"system"`
	User   string `json:"user"`
}

// section is a pane of the plan, or of a path, with the brief it is drafted from.
type section struct {
	pane    Pane
	brief   *Brief
	visitor string
	answer  string
}

// brief writes what a section is drafted from. before and after are its neighbours.
func (s *Service) brief(study Study, look Look, page string, pane Pane, before, after *Pane, read *readResult, line string, passages ...string) *Brief {
	facts, shown := study.Facts, map[string]string{}
	if line != "" {
		facts = append(slices.Clone(facts), authorsLine(strings.TrimPrefix(pane.ID, "path-"), line))
	}
	for _, picture := range study.Pictures {
		shown[picture.ID] = picture.Shows
	}
	sizes := map[string]StoredPicture{}
	for _, picture := range read.Pictures {
		sizes[picture.ID] = picture
	}
	lines := func(items []string, none string) string {
		if len(items) == 0 {
			return none
		}
		return "- " + strings.Join(items, "\n- ")
	}
	may := []string{}
	for _, fact := range facts {
		if !slices.Contains(pane.Facts, fact.ID) {
			continue
		}
		item := fact.Fact
		if fact.Kind == "claim" {
			item += " (A CLAIM: say whose it is)"
		}
		if fact.When != "" {
			item += " (" + fact.When + ")"
		}
		may = append(may, fmt.Sprintf("%s — source words: %q", item, fact.Quote))
	}
	for _, passage := range passages {
		may = append(may, fmt.Sprintf("source words: %q", passage))
	}
	pictures := []string{}
	for i, id := range pane.Pictures {
		pictures = append(pictures, fmt.Sprintf("%d. %s (%dx%d px)", i+1, shown[id], sizes[id].Width, sizes[id].Height))
	}
	actions := []string{}
	for _, action := range pane.Actions {
		actions = append(actions, fmt.Sprintf("%q to %s", action.Label, action.Href))
	}
	or := func(items []string, joined, none string) string {
		if len(items) == 0 {
			return none
		}
		return strings.Join(items, joined)
	}
	near := func(pane *Pane) string {
		if pane == nil {
			return "none"
		}
		return fmt.Sprintf("%s, background %s: %s", pane.Kind, pane.Background, pane.Layout)
	}
	heading := pane.Heading
	if stock := stockIn(heading); len(stock) > 0 {
		heading += " (rewrite it: it uses a stock phrase, " + strings.Join(stock, ", ") + ")"
	}
	fonts := "the site's two typefaces"
	if name := look.Fonts; name != "" {
		fonts += ", " + pairNameOf(name)
	}
	palette := look.Palette
	brief := &Brief{
		Topic: fmt.Sprintf(`This is one section of the "%s" page of %s: %s
Write everything the visitor reads in %s.
The visitor's question here: %s
What the section must do: %s
Its heading (use it as written): %s
Points to make:
%s
The only facts you may use. Say nothing about them that is not here; no invented names, numbers, dates, quotes or addresses, and no general knowledge about the subject to fill a space. Where there is less to say, say less:
%s
Links, exactly these and no others: %s
Pictures, exactly these, in this order in the HTML, each used once as an <img> with src="/static.jpg": %s
How they sound: %s That is for tone only. Avoid: %s.
Today is %s: write about anything earlier in the past tense. Copy is short, plain and specific. Write to the visitor, not about the source. %s
Do not describe the section or the site. Do not add a small label above the heading unless the layout asks for one.`,
			page, study.Name, study.OneLine, languageName(study.Language), pane.Question, pane.Job, heading, lines(pane.Points, "- none"),
			lines(may, "- none beyond the points above"), or(actions, "; ", "none"), or(pictures, " ", "none: use no <img>"),
			study.Voice.Sounds, or(study.Voice.Avoid, ", ", "nothing in particular"), s.today(), noCliche),
		Notes: fmt.Sprintf(`Composition: %s
Background: %s. The section above is (%s). The section below is (%s). Join them without a gap or a repeated structure.
Where a layer sits between a photograph and words it covers the whole photograph (absolute inset-0).
The site's one visual idea: %s
Palette, no other colours: ink %s, paper %s, accent %s, second %s, quiet %s.
Headings use the class font-action, everything else font-main (%s). Set no other font.
Rules every section follows:
%s`,
			pane.Layout, pane.Background, near(before), near(after), look.Idea,
			palette.Ink, palette.Paper, palette.Accent, palette.Second, palette.Quiet, fonts, lines(look.Rules, "- none")),
		Facts: pane.Facts, Pictures: pane.Pictures,
	}
	brief.Key = fingerprint(brief.Topic, brief.Notes, pane.Kind, pane.VideoID, pane.VisibleText, pane.Actions)
	if pane.Block != nil {
		brief.Key = fingerprint(pane.Kind, pane.Heading, pane.Block)
	}
	return brief
}

// pages lists the sections of the plan as far as it is written. A section's brief is
// there as soon as the one after it is known.
func (s *Service) pages(b *build, study Study, read *readResult) (plan Plan, whole bool, sections [][]section) {
	whole = b.result("plan", &plan)
	// Taken once: the plan may be finished between two looks at it.
	homeDone := whole
	if !whole {
		b.mu.Lock()
		if b.partial != nil {
			plan = *b.partial
		}
		b.mu.Unlock()
	}
	if whole && len(plan.Pages) > 0 {
		// The other pages, as far as they are planned. One that is not has no sections yet.
		deck, _ := b.deck()
		lists := b.lists()
		pages, of := deck.pages()
		plan.Menu = deck.menu()
		for i, page := range pages {
			var planned Page
			if kind := of[i]; recipeOf(kind).block != "" {
				planned = blockPage(page, kind, lists, plan.Look)
			} else if b.result("plan:"+page.Key, &planned) {
				planned.Slug, planned.Title = "/"+page.Slug, page.Name
			} else {
				planned, whole = Page{Slug: "/" + page.Slug, Title: page.Name, Description: page.Description, Panes: []Pane{}}, false
			}
			plan.Pages = append(plan.Pages, planned)
		}
	}
	if len(plan.Pages) > 0 {
		// A browser tab and a search result say whose home page it is, not that it is one.
		plan.Pages[0].Title = study.Name
	}
	for p, page := range plan.Pages {
		var row []section
		known := study
		known.Facts = append(slices.Clone(study.Facts), page.Facts...)
		for i, pane := range page.Panes {
			part := section{pane: pane}
			if homeDone || i < len(page.Panes)-1 {
				var before, after *Pane
				if i > 0 {
					before = &page.Panes[i-1]
				}
				if i < len(page.Panes)-1 {
					after = &page.Panes[i+1]
				}
				part.brief = s.brief(known, plan.Look, plan.Pages[p].Title, pane, before, after, read, "")
			}
			row = append(row, part)
		}
		sections = append(sections, row)
	}
	return plan, whole, sections
}

// heldFor lists the sections held for one kind of visitor each, as now written.
func (s *Service) heldFor(b *build, study Study, plan Plan, read *readResult) (question string, held []section) {
	var paths *Paths
	if !b.result("paths", &paths) || paths == nil || len(plan.Pages) == 0 {
		return "", nil
	}
	kinds, _, _ := b.kinds()
	for _, path := range paths.Paths {
		line := ""
		if at := slices.IndexFunc(kinds, func(kind Visitor) bool { return kind.Key == path.Visitor }); at >= 0 {
			line = kinds[at].Line
		}
		held = append(held, section{
			pane: path.Pane, visitor: path.Visitor, answer: path.Answer,
			brief: s.brief(study, plan.Look, plan.Pages[0].Title, path.Pane, nil, nil, read, line, b.passages(path.Visitor)...),
		})
	}
	return paths.Question, held
}

// passages are the source's words that answer a kind of visitor.
func (b *build) passages(visitor string) (passages []string) {
	kinds, _, _ := b.kinds()
	for _, kind := range kinds {
		if kind.Key != visitor {
			continue
		}
		for _, need := range kind.Needs {
			for _, said := range need.Found {
				passages = append(passages, said.Words)
			}
		}
	}
	return passages
}

// section finds a section that can be drafted now.
func (s *Service) section(b *build, key string) (section, bool) {
	var read readResult
	b.whatWasRead(&read)
	study := b.study()
	plan, _, rows := s.pages(b, study, &read)
	_, held := s.heldFor(b, study, plan, &read)
	for _, row := range append(rows, held) {
		for _, part := range row {
			if part.pane.ID == key && part.brief != nil {
				return part, true
			}
		}
	}
	return section{}, false
}

// Draft takes a section over from the browser: the call is made here, and the reply kept,
// whether or not the browser waits for it. The same request is made once.
func (s *Service) Draft(t *tenant.Context, owner Owner, id, key string, asked DraftRequest) error {
	b, err := s.find(t, owner, id)
	if err != nil {
		return err
	}
	if len(asked.System)+len(asked.User) > maxSectionText || strings.TrimSpace(asked.User) == "" {
		return ErrTooMuch
	}
	part, ok := s.section(b, key)
	if !ok || part.brief.Key != asked.Brief {
		return ErrPane
	}
	print := fingerprint(asked.System, asked.User)
	b.mu.Lock()
	if kept := b.steps["draft:"+key]; kept != nil && kept.Fingerprint == print && kept.State != failed {
		b.mu.Unlock()
		return nil
	}
	// Three replies to one brief: the draft, its second try, and one more after a failure.
	tries := b.steps["tries:"+key]
	count := 0
	if tries != nil && tries.Fingerprint == asked.Brief {
		_ = json.Unmarshal(tries.Result, &count)
	}
	b.mu.Unlock()
	if count >= 4 {
		return ErrTooMuch
	}
	raw, _ := json.Marshal(count + 1)
	if err := s.put(t, b, "tries:"+key, step{Fingerprint: asked.Brief, State: done, Result: raw}); err != nil {
		return err
	}
	request, _ := json.Marshal(asked)
	if err := s.put(t, b, "draft:"+key, step{Fingerprint: print, State: running, Result: request}); err != nil {
		return err
	}
	s.draft(t, b, key, asked, print)
	return nil
}

func (s *Service) draft(t *tenant.Context, b *build, key string, asked DraftRequest, print string) {
	name := "draft:" + key
	utilities.Go("draft of "+key, s.logger.System(), func() {
		defer utilities.Recover("draft of "+key, s.logger.System(), func(any) {
			_ = s.put(t, b, name, step{Fingerprint: print, State: failed, Error: "failed"})
		})
		result, cost, err := s.write(t, services.LLMCall{System: asked.System, User: asked.User, Effort: "medium", MaxTokens: 16_000, Timeout: 2 * time.Minute})
		b.mu.Lock()
		later := b.steps[name] == nil || b.steps[name].Fingerprint != print
		b.mu.Unlock()
		if later {
			// Asked again with other words since: this reply is to a question nobody has.
			return
		}
		if err != nil {
			_ = s.put(t, b, name, step{Fingerprint: print, State: failed, Error: errorCode(err), Cost: cost})
			return
		}
		raw, _ := json.Marshal(replyResult{Reply: result.Content, Vendor: string(result.Vendor), Model: result.Model})
		_ = s.put(t, b, name, step{Fingerprint: print, State: done, Result: raw, Cost: cost})
	})
}

func (s *Service) gate(tenantID string) *gate {
	s.mu.Lock()
	defer s.mu.Unlock()
	held := s.gates[tenantID]
	if held == nil {
		held = &gate{}
		held.free = sync.NewCond(&held.mu)
		s.gates[tenantID] = held
	}
	return held
}

// slowed reports whether a tenant's account was told to slow down a moment ago.
func (g *gate) isSlowed(now time.Time) bool { return now.Before(g.slowed) }

// write makes one drafting call in its turn. Told to slow down, it waits and goes on with
// fewer at once; the vendor's own client has by then waited as long as it was told.
func (s *Service) write(t *tenant.Context, call services.LLMCall) (*services.LLMResult, int64, error) {
	held := s.gate(t.TenantID)
	for try := 1; ; try++ {
		held.mu.Lock()
		for held.busy >= draftsAtOnce || held.busy >= draftsSlowed && held.isSlowed(s.now()) {
			held.free.Wait()
		}
		held.busy++
		held.mu.Unlock()
		result, cost, err := s.ask(t, call, nil)
		held.mu.Lock()
		held.busy--
		llmErr, _ := services.AsLLMError(err)
		busy := llmErr != nil && llmErr.Kind == services.LLMBusy
		if busy {
			held.slowed = s.now().Add(2 * time.Minute)
		}
		held.free.Broadcast()
		held.mu.Unlock()
		if err == nil || lasting(err) || try >= 5 || !busy && try >= 2 {
			return result, cost, err
		}
		if busy {
			time.Sleep(time.Duration(try) * s.pause)
		}
	}
}

// KeepPane keeps a section the browser made into a pane. One a person has edited is not
// replaced by one that nobody has.
func (s *Service) KeepPane(t *tenant.Context, owner Owner, id, key string, made Made) error {
	b, err := s.find(t, owner, id)
	if err != nil {
		return err
	}
	if len(made.Pane) == 0 || len(made.Pane) > 2<<20 || !json.Valid(made.Pane) || !slices.Contains([]string{"creative", "standard", "block"}, made.Kind) {
		return ErrTooMuch
	}
	var before Made
	kept := b.result("pane:"+key, &before)
	if part, ok := s.section(b, key); (!ok || part.brief.Key != made.Brief) && (!kept || !made.Edited) {
		return ErrPane
	}
	if kept && before.Edited && !made.Edited {
		return nil
	}
	raw, err := json.Marshal(made)
	if err != nil {
		return err
	}
	print := fingerprint(json.RawMessage(raw))
	if b.get("pane:"+key).Fingerprint == print {
		return nil
	}
	return s.put(t, b, "pane:"+key, step{Fingerprint: print, State: done, Result: raw})
}

// Understanding keeps what the author changed on the card. A change to who comes writes
// the paths again; nothing else is made again by it.
func (s *Service) Understanding(t *tenant.Context, owner Owner, id string, change Card) error {
	b, err := s.find(t, owner, id)
	if err != nil {
		return err
	}
	card := b.card()
	short := func(value *string, most int) (*string, error) {
		trimmed := strings.TrimSpace(*value)
		if trimmed == "" || len(trimmed) > most {
			return nil, ErrTooMuch
		}
		return &trimmed, nil
	}
	if change.Name != nil {
		if card.Name, err = short(change.Name, 120); err != nil {
			return err
		}
	}
	if change.OneLine != nil {
		if card.OneLine, err = short(change.OneLine, 400); err != nil {
			return err
		}
	}
	if change.Language != nil {
		if languageNames[baseLanguage(*change.Language)] == "" {
			return ErrTooMuch
		}
		card.Language = change.Language
	}
	if change.Visitors != nil {
		kinds, err := b.authorsKinds(*change.Visitors)
		if err != nil {
			return err
		}
		before, candidate, _ := b.kinds()
		if fingerprint(before) == fingerprint(kinds) {
			change.Visitors = nil
		} else {
			if owner.Sandbox {
				if err := s.spend(t, b, "who", sandboxWhoChanges); err != nil {
					return err
				}
				if candidate {
					s.Count(t, "who:yes")
				} else {
					s.Count(t, "who:no")
				}
			}
			card.Visitors = &kinds
		}
	}
	raw, _ := json.Marshal(card)
	print := fingerprint(json.RawMessage(raw))
	if b.get("card").Fingerprint == print {
		return nil
	}
	if err := s.put(t, b, "card", step{Fingerprint: print, State: done, Result: raw}); err != nil {
		return err
	}
	if change.Visitors != nil {
		s.setStatus(t, b, running)
		s.advance(t, b)
	}
	return nil
}

// authorsKinds is who comes as the author leaves it. A kind the loop found keeps its
// facts whatever it is called now; one the author adds has the one line they gave.
func (b *build) authorsKinds(wanted []Visitor) ([]Visitor, error) {
	if len(wanted) > maxVisitorKinds {
		return nil, ErrVisitors
	}
	known := map[string]Visitor{}
	var who whoResult
	b.result("who", &who)
	now, _, _ := b.kinds()
	for _, kind := range append(slices.Clone(who.Kinds), now...) {
		known[kind.Key] = kind
	}
	// A key is never used for a second kind: a section that was edited may still have it.
	next := 1
	b.mu.Lock()
	for name := range b.steps {
		var n int
		if _, err := fmt.Sscanf(name, "pane:path-v%d", &n); err == nil {
			next = max(next, n+1)
		}
	}
	b.mu.Unlock()
	for key := range known {
		var n int
		if _, err := fmt.Sscanf(key, "v%d", &n); err == nil {
			next = max(next, n+1)
		}
	}
	kinds, seen := []Visitor{}, map[string]bool{}
	for _, kind := range wanted {
		name, line := strings.Join(strings.Fields(kind.Name), " "), strings.Join(strings.Fields(kind.Line), " ")
		if name == "" || len(name) > 80 || len(line) > 300 {
			return nil, ErrVisitors
		}
		if was, ok := known[kind.Key]; ok && !seen[kind.Key] {
			seen[kind.Key] = true
			was.Name = name
			if was.By == "author" && line != "" {
				was.Line = line
			}
			kinds = append(kinds, was)
			continue
		}
		if line == "" {
			return nil, ErrVisitors
		}
		kinds = append(kinds, Visitor{Key: fmt.Sprintf("v%d", next), Name: name, By: "author", Line: line})
		next++
	}
	return kinds, nil
}

// ViewPane is a section as the browser is told of it.
type ViewPane struct {
	Key string `json:"key"`
	Pane
	// OnDark says light text goes on its background.
	OnDark bool   `json:"onDark"`
	Brief  *Brief `json:"brief"`
	// Draft is "", running, done or failed; Reply comes with done, until a pane is made.
	Draft string       `json:"draft"`
	Error string       `json:"error,omitempty"`
	Reply *replyResult `json:"reply,omitempty"`
	// Tries is how often this brief was handed over.
	Tries int `json:"tries,omitempty"`
	// Made is the pane, sent when it changed since the version the browser has.
	Made *Made `json:"made,omitempty"`
	// Has says a pane is made and is this brief's, or was edited.
	Has    bool   `json:"has"`
	Edited bool   `json:"edited"`
	Kind   string `json:"kind"`
	// Visitor and Answer are set on a section held for one kind of visitor. Loose is one
	// that was edited and whose kind of visitor is gone: everybody sees it.
	Visitor string `json:"visitor,omitempty"`
	Answer  string `json:"answer,omitempty"`
	Loose   bool   `json:"loose,omitempty"`
}

// ViewPage is a page as the browser is told of it.
type ViewPage struct {
	Slug string `json:"slug"`
	// Planned says its sections are known.
	Planned     bool       `json:"planned"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Panes       []ViewPane `json:"panes"`
}

// StepView is how far a step is.
type StepView struct {
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

// View is a build as the browser is told of it.
type View struct {
	ID        string              `json:"id"`
	Version   int64               `json:"version"`
	Unchanged bool                `json:"unchanged,omitempty"`
	Status    string              `json:"status"`
	Source    Source              `json:"source"`
	Created   time.Time           `json:"created"`
	Until     time.Time           `json:"until"`
	InUse     bool                `json:"inUse"`
	Steps     map[string]StepView `json:"steps"`
	Reading   []string            `json:"reading"`
	// Found is what is being learned while nobody is known yet.
	Found []string `json:"found,omitempty"`
	// Deck is the cards, once they are dealt, and Built that the author asked for the pages.
	Deck  *Deck `json:"deck"`
	Built bool  `json:"built"`
	// Lists is what the list panes show, sent when it changed since the version the browser
	// has. Counts is how many of each there are.
	Lists  *Lists         `json:"lists,omitempty"`
	Counts map[string]int `json:"counts"`
	Slower bool           `json:"slower"`
	Card   *ViewCard      `json:"card"`
	Look   *Look          `json:"look"`
	// FontCSS declares the look's typefaces, for showing the draft.
	FontCSS string `json:"fontCss"`
	Menu    []Link `json:"menu"`
	Footer  string `json:"footer"`
	// About is the site's slogan and description.
	About SiteWords `json:"about"`
	// Whole says the plan is finished: no more pages or sections will come.
	Whole bool       `json:"whole"`
	Pages []ViewPage `json:"pages"`
	// Candidate says the site has a question to ask; Question is it, once written.
	Candidate bool       `json:"candidate"`
	Question  string     `json:"question"`
	Held      []ViewPane `json:"held"`
	// Edited lists the pages a person changed in the editor.
	Edited   []string `json:"edited"`
	Pictures []string `json:"pictures"`
	Phrases  []string `json:"phrases"`
	// Stale says the card was changed after the pages were planned.
	Stale bool `json:"stale"`
	// Cost is in millionths of a US dollar. The sandbox is not told it.
	Cost int64 `json:"cost,omitempty"`
}

// ViewCard is "Here's who we think you are".
type ViewCard struct {
	Name     string    `json:"name"`
	OneLine  string    `json:"oneLine"`
	Language string    `json:"language"`
	Type     string    `json:"type"`
	Tension  string    `json:"tension"`
	Gaps     []string  `json:"gaps"`
	Facts    []Fact    `json:"facts"`
	Visitors []Visitor `json:"visitors"`
	// ByAuthor says the author has said who comes.
	ByAuthor bool   `json:"byAuthor"`
	Logo     string `json:"logo"`
}

// View tells the browser how a build stands. since is the version it has: what has not
// changed after it is left out.
func (s *Service) View(t *tenant.Context, owner Owner, id string, since int64) (*View, error) {
	b, err := s.find(t, owner, id)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	view := &View{
		ID: b.id, Version: b.version, Status: b.status, Source: b.source, Created: b.created, Until: b.created.Add(keepBuilds), InUse: b.site.InUse,
		Steps: map[string]StepView{}, Counts: map[string]int{}, Reading: slices.Clone(b.reading), Found: slices.Clone(b.found), Pages: []ViewPage{}, Held: []ViewPane{}, Pictures: []string{}, Phrases: stockPhrases, Edited: []string{},
	}
	if owner.Sandbox {
		view.Until = b.created.Add(keepSandboxBuilds)
	}
	for name, kept := range b.steps {
		if !strings.Contains(name, ":") {
			view.Steps[name] = StepView{State: kept.State, Error: kept.Error}
		}
		if key, ok := strings.CutPrefix(name, "page:"); ok {
			view.Edited = append(view.Edited, key)
		}
		if !owner.Sandbox {
			view.Cost += kept.Cost
		}
	}
	b.mu.Unlock()
	if since > 0 && since == view.Version {
		return &View{ID: b.id, Version: view.Version, Unchanged: true}, nil
	}
	view.Source.Words = ""
	held := s.gate(t.TenantID)
	held.mu.Lock()
	view.Slower = held.isSlowed(s.now())
	held.mu.Unlock()

	var read readResult
	if !b.whatWasRead(&read) {
		return view, nil
	}
	for _, picture := range read.Pictures {
		view.Pictures = append(view.Pictures, picture.ID)
	}
	if found := b.lists(); b.get("lists").State == done {
		for _, kind := range listKinds {
			view.Counts[kind] = len(*found.of(kind))
		}
		if at := b.get("more"); at.State == done && at.version > since {
			view.Lists = found
		}
	}
	if b.get("understand").State != done {
		return view, nil
	}
	view.Found = nil
	if deck, dealt := b.deck(); dealt {
		view.Deck, view.Built = &deck, b.asked()
	}
	study := b.study()
	kinds, candidate, byAuthor := b.kinds()
	view.Candidate = candidate && baseLanguage(study.Language) == "en"
	view.Card = &ViewCard{
		Name: study.Name, OneLine: study.OneLine, Language: study.Language, Type: study.Type, Tension: study.Tension, Gaps: study.Gaps,
		Facts: study.Facts, Visitors: kinds, ByAuthor: byAuthor, Logo: read.Site.Logo,
	}
	if view.Card.Visitors == nil {
		view.Card.Visitors = []Visitor{}
	}
	if !slices.Contains(view.Pictures, view.Card.Logo) {
		view.Card.Logo = ""
	}
	if planned := b.get("plan"); planned.State == done {
		view.Stale = planned.Fingerprint != fingerprint(planInputs(study, b.site))
	}

	plan, whole, rows := s.pages(b, study, &read)
	view.Whole = whole
	if len(plan.Pages) == 0 {
		return view, nil
	}
	view.Look, view.Menu, view.Footer, view.About = &plan.Look, plan.Menu, plan.FooterLine, plan.About
	if !b.site.InUse {
		view.FontCSS = services.PairCSS(plan.Look.Fonts, "/api/v1/fonts/core/")
	}
	for p, page := range plan.Pages {
		shown := ViewPage{Slug: page.Slug, Planned: len(page.Panes) > 0, Title: page.Title, Description: page.Description, Panes: []ViewPane{}}
		for _, part := range rows[p] {
			shown.Panes = append(shown.Panes, b.viewPane(part, since))
		}
		view.Pages = append(view.Pages, shown)
	}
	question, sections := s.heldFor(b, study, plan, &read)
	view.Question = question
	current := map[string]bool{}
	for _, part := range sections {
		current[part.pane.ID] = true
		view.Held = append(view.Held, b.viewPane(part, since))
	}
	view.Held = append(view.Held, b.loose(current, since)...)
	return view, nil
}

// loose lists the sections that a person edited and whose kind of visitor is gone.
func (b *build) loose(current map[string]bool, since int64) []ViewPane {
	b.mu.Lock()
	var keys []string
	for name := range b.steps {
		if key, ok := strings.CutPrefix(name, "pane:"); ok && strings.HasPrefix(key, "path-") && !current[key] {
			keys = append(keys, key)
		}
	}
	b.mu.Unlock()
	slices.Sort(keys)
	var loose []ViewPane
	for _, key := range keys {
		var made Made
		if b.result("pane:"+key, &made) && made.Edited {
			shown := b.viewPane(section{pane: Pane{ID: key, Kind: "creative"}}, since)
			shown.Loose = true
			loose = append(loose, shown)
		}
	}
	return loose
}

func (b *build) viewPane(part section, since int64) ViewPane {
	shown := ViewPane{Key: part.pane.ID, Kind: part.pane.Kind, Pane: part.pane, OnDark: onDark(part.pane.Background), Brief: part.brief, Visitor: part.visitor, Answer: part.answer}
	var made Made
	if b.result("pane:"+shown.Key, &made) {
		shown.Edited = made.Edited
		shown.Has = made.Edited || part.brief != nil && made.Brief == part.brief.Key
		if shown.Has && b.get("pane:"+shown.Key).version > since {
			shown.Made = &made
		}
	}
	if shown.Has || part.brief == nil {
		return shown
	}
	drafted, tries := b.get("draft:"+shown.Key), b.get("tries:"+shown.Key)
	if tries.Fingerprint != part.brief.Key {
		// Its draft, if any, was of an earlier brief.
		return shown
	}
	shown.Draft, shown.Error = drafted.State, drafted.Error
	_ = json.Unmarshal(tries.Result, &shown.Tries)
	if drafted.State == done {
		var reply replyResult
		if json.Unmarshal(drafted.Result, &reply) == nil {
			shown.Reply = &reply
		}
	}
	return shown
}

// PictureData is a picture as text, which is how the sandbox can be sent one.
type PictureData struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Alt    string `json:"alt"`
	From   string `json:"from"`
	Data   string `json:"data"`
}

// Picture gives a build's picture: small, or as large as it was fetched by FullPictures.
func (s *Service) Picture(t *tenant.Context, owner Owner, id, picture string, full bool) (*PictureData, error) {
	b, err := s.find(t, owner, id)
	if err != nil {
		return nil, err
	}
	var read readResult
	b.whatWasRead(&read)
	at := slices.IndexFunc(read.Pictures, func(kept StoredPicture) bool { return kept.ID == picture })
	if at < 0 {
		return nil, ErrPicture
	}
	kept := read.Pictures[at]
	where, width := folder(t.TenantID, b.id), smallPicture
	raw, err := os.ReadFile(filepath.Join(where, kept.ID+".webp"))
	if full {
		if large, largeErr := os.ReadFile(filepath.Join(where, kept.ID+"-full.webp")); largeErr == nil {
			raw, err, width = large, nil, fullPicture
		}
	}
	if err != nil {
		return nil, ErrPicture
	}
	size := image.Pt(kept.Width, kept.Height)
	if size.X > width {
		size = image.Pt(width, max(1, size.Y*width/size.X))
	}
	return &PictureData{ID: kept.ID, Type: "image/webp", Width: size.X, Height: size.Y, Alt: kept.Alt, From: kept.From, Data: base64.StdEncoding.EncodeToString(raw)}, nil
}

// used lists the pictures the finished panes hold, and the logo.
func (b *build) used(read *readResult, wanted map[string]bool) []string {
	used := []string{}
	if read.Site != nil && read.Site.Logo != "" {
		used = append(used, read.Site.Logo)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, picture := range read.Pictures {
		if wanted[picture.ID] && !slices.Contains(used, picture.ID) {
			used = append(used, picture.ID)
		}
		mark := []byte(`"picture:` + picture.ID + `"`)
		for name, kept := range b.steps {
			if (strings.HasPrefix(name, "pane:") || strings.HasPrefix(name, "page:")) && strings.Contains(string(kept.Result), string(mark)) && !slices.Contains(used, picture.ID) {
				used = append(used, picture.ID)
			}
		}
	}
	return used
}

// FullPictures fetches the pictures the draft uses at the size a page wants. Those that
// could not be had stay small, and are named.
func (s *Service) FullPictures(t *tenant.Context, owner Owner, id string) (small []string, err error) {
	b, err := s.find(t, owner, id)
	if err != nil {
		return nil, err
	}
	var read readResult
	b.whatWasRead(&read)
	small = []string{}
	// The pictures of the lists stay small: a card shows no more.
	where, used := folder(t.TenantID, b.id), b.used(&read, nil)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for _, kept := range read.Pictures {
		if !slices.Contains(used, kept.ID) || kept.Width <= smallPicture {
			continue
		}
		path := filepath.Join(where, kept.ID+"-full.webp")
		if _, err := os.Stat(path); err == nil {
			continue
		}
		if _, err := s.copyPicture(ctx, kept.From, path, fullPicture); err != nil {
			_ = os.Remove(path)
			small = append(small, kept.ID)
		}
	}
	return small, nil
}
