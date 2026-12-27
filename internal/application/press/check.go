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

// Magic paths are found, never made up. The site is read; the paths that are in its
// content are extracted; the draft stops, and its author looks at them; and only then are
// they written, from the content they were found in and nothing else. An author who misses
// one adds to what is read, or says what to look for, and the extraction is made again.

// ErrUnchecked is a build asked for before its author looked at the paths.
var ErrUnchecked = errors.New("the paths were not looked at yet")

// What an author can do with the paths.
const (
	checkGo     = "go"     // keep these, and go on
	checkLook   = "look"   // look for another, with more to read
	checkRefine = "refine" // look again, in a direction
)

const (
	mostAdded     = 5
	mostWordsSaid = 4_000
	// addedPage is where a passage is from when it stands in what the author added.
	addedPage = "owner"
)

// whoResult is what the first extraction found.
type whoResult struct {
	Kinds []Visitor `json:"kinds"`
}

// Check is where a draft stands with its author. Offered are the paths shown to them, and
// Kept those they left on when they last went on: what is written is written from Kept.
type Check struct {
	Offered []Visitor `json:"offered"`
	Kept    []Visitor `json:"kept"`
	Done    bool      `json:"done"`
	// Added is what the author gave to be read. Direction is what they last asked to look
	// for, which is not content.
	Added     []string `json:"added,omitempty"`
	Direction string   `json:"direction,omitempty"`
	// Last is the highest number a path has had. A section that was edited may still have
	// the key of a path that is gone.
	Last int `json:"last"`
}

// CheckRequest is what the author asks for.
type CheckRequest struct {
	Do    string   `json:"do"`
	Words string   `json:"words"`
	Keep  []string `json:"keep"`
}

// ViewCheck is a check as the browser is told of it. Needed says the draft waits for it.
type ViewCheck struct {
	Needed    bool      `json:"needed"`
	Offered   []Visitor `json:"offered"`
	Kept      []string  `json:"kept"`
	Direction string    `json:"direction,omitempty"`
}

// words are the passages a path was found in, also of a draft made before 2.20.0.
func (kind Visitor) words() []Said {
	words := slices.Clone(kind.Found)
	for _, need := range kind.Needs {
		words = append(words, need.Found...)
	}
	return words
}

func (b *build) check() Check {
	var check Check
	if b.result("check", &check) {
		return check
	}
	var who whoResult
	b.result("who", &who)
	check = Check{Offered: who.Kinds, Kept: who.Kinds, Last: len(who.Kinds)}
	if check.Offered == nil {
		check.Offered = []Visitor{}
	}
	return check
}

// unchecked says the draft waits for its author to look at the paths. They are written in
// English only, so another language has none to look at.
func (b *build) unchecked() bool {
	return !b.asked() && !b.check().Done && baseLanguage(b.study().Language) == "en"
}

// kinds is the paths to write, and whether there are any: a question takes two answers.
func (b *build) kinds() (kinds []Visitor, candidate bool) {
	check := b.check()
	// A draft built before 2.20.0 was never stopped for this.
	return check.Kept, len(check.Kept) >= 2 && (check.Done || b.asked())
}

func (b *build) checkView() *ViewCheck {
	if state := b.get("who").State; state != done && state != failed || baseLanguage(b.study().Language) != "en" {
		return nil
	}
	check := b.check()
	view := &ViewCheck{Needed: b.unchecked(), Offered: check.Offered, Kept: []string{}, Direction: check.Direction}
	for _, kind := range check.Kept {
		view.Kept = append(view.Kept, kind.Key)
	}
	return view
}

// withAdded is what was read, with what the author added to it as a page of its own.
func (b *build) withAdded(read *readResult) *readResult {
	added := b.check().Added
	if len(added) == 0 || read.Site == nil {
		return read
	}
	more, site := *read, *read.Site
	site.Pages = append(slices.Clone(site.Pages), sitereader.Page{Address: addedPage, Title: "What the owner adds", Text: strings.Join(added, "\n\n")})
	more.Site = &site
	return &more
}

// extract finds the paths that are in the content, and holds them to it. With no direction
// have are paths to leave alone, and only others are given. With one, have are the paths the
// author was shown, and the whole list is given as it is to be now.
func (s *Service) extract(t *tenant.Context, lists *Lists, read *readResult, direction string, have []Visitor) ([]Visitor, int64, error) {
	links, _ := json.Marshal(read.Site.Links)
	told := slices.DeleteFunc(slices.Clone(listKinds), func(kind string) bool { return kind == kindPeople || len(*lists.of(kind)) == 0 })
	user := fmt.Sprintf("Today is %s.\n<source>\n%s</source>\nLinks out of the site: %s\n%s", s.today(), sourceText(read.Site.Pages), links, lists.told(told))
	if len(have) > 0 {
		raw, _ := json.Marshal(have)
		if direction == "" {
			user += "\nPaths there are already: " + string(raw)
		} else {
			user += "\nPaths the owner was shown: " + string(raw)
		}
	}
	if direction != "" {
		raw, _ := json.Marshal(direction)
		user += "\nWhat the owner asks: " + string(raw)
		have = nil
	}
	var listed struct {
		Paths []Visitor `json:"paths"`
	}
	_, cost, err := s.ask(t, services.LLMCall{
		System: whoComesPrompt, Effort: "low", Think: true, MaxTokens: 12_000, Timeout: 2 * time.Minute, Schema: whoComesSchema, SchemaName: "paths", User: user,
	}, &listed)
	if err != nil {
		return nil, cost, err
	}
	known := map[string]bool{}
	for _, link := range siteLinks(read) {
		known[link.Href] = true
	}
	return whoComes(listed.Paths, read.Site.Pages, lists, have, func(href string) bool { return known[href] || written(href, read.Site.Pages) }), cost, nil
}

// Paths is what the author does with the paths that were found. It gives how many new ones
// a search came to: none is an answer, and changes nothing.
func (s *Service) Paths(t *tenant.Context, owner Owner, id string, asked CheckRequest) (int, error) {
	b, err := s.find(t, owner, id)
	if err != nil {
		return 0, err
	}
	var read readResult
	if !b.whatWasRead(&read) || b.checkView() == nil {
		return 0, ErrUnfinished
	}
	check := b.check()
	if asked.Do == checkGo {
		return 0, s.keepPaths(t, b, owner, check, asked.Keep)
	}
	words := strings.TrimSpace(asked.Words)
	if words == "" || len(words) > mostWordsSaid || asked.Do == checkLook && len(check.Added) >= mostAdded {
		return 0, ErrTooMuch
	}
	switch asked.Do {
	case checkLook:
		if len(check.Offered) >= maxVisitorKinds {
			return 0, ErrVisitors
		}
	case checkRefine:
	default:
		return 0, ErrStep
	}
	if owner.Sandbox {
		if err := s.spend(t, b, "who", sandboxWhoChanges); err != nil {
			return 0, err
		}
	}
	direction := ""
	if asked.Do == checkLook {
		check.Added = append(slices.Clone(check.Added), words)
		if err := s.put(t, b, "check", checkStep(check)); err != nil {
			return 0, err
		}
	} else {
		direction = words
	}
	found, cost, err := s.extract(t, b.lists(), b.withAdded(&read), direction, check.Offered)
	_ = s.put(t, b, "looked", step{State: done, Cost: cost})
	if err != nil {
		return 0, err
	}
	if len(found) == 0 {
		return 0, nil
	}
	for i := range found {
		// One that is as it was keeps its key, and so what was written for it.
		if at := slices.IndexFunc(check.Offered, func(was Visitor) bool {
			return was.Name == found[i].Name && slices.Equal(was.Found, found[i].Found) && slices.Equal(was.Items, found[i].Items)
		}); at >= 0 {
			found[i] = check.Offered[at]
			continue
		}
		check.Last++
		found[i].Key = fmt.Sprintf("v%d", check.Last)
	}
	if direction != "" {
		check.Offered, check.Direction = found, direction
	} else {
		check.Offered = append(slices.Clone(check.Offered), found...)
	}
	return len(found), s.put(t, b, "check", checkStep(check))
}

func checkStep(check Check) step {
	raw, _ := json.Marshal(check)
	return step{Fingerprint: fingerprint(json.RawMessage(raw)), State: done, Result: raw}
}

// keepPaths goes on with the paths the author left on.
func (s *Service) keepPaths(t *tenant.Context, b *build, owner Owner, check Check, keep []string) error {
	kept := []Visitor{}
	for _, kind := range check.Offered {
		if slices.Contains(keep, kind.Key) {
			kept = append(kept, kind)
		}
	}
	if len(kept) != len(keep) {
		return ErrVisitors
	}
	if owner.Sandbox && !check.Done {
		if len(kept) >= 2 {
			s.Count(t, "who:yes")
		} else {
			s.Count(t, "who:no")
		}
	}
	check.Kept, check.Done = kept, true
	if err := s.put(t, b, "check", checkStep(check)); err != nil {
		return err
	}
	s.setStatus(t, b, running)
	s.advance(t, b)
	return nil
}
