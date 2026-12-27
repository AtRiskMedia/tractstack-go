//go:build fts5

package press

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/webfetch"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// press is a whole service over a real database, with a model and a website that stand in.
type pressTest struct {
	*testing.T
	*Service
	tenant *tenant.Context
	db     *sql.DB

	mu    sync.Mutex
	calls map[string]int
	// answer, when set for a kind of call, is given in place of the usual one.
	answer map[string]string
	asked  map[string]map[string]any
	// refuse answers a kind of call with an error, this many times.
	refuse map[string]int
	kind   string
	hold   chan struct{}
	// look leaves the cards on the table: until does not ask for the pages by itself.
	look  bool
	model *httptest.Server
	site  *httptest.Server
	now   time.Time
}

const studied = `{"name":"Queen Street Bikes","language":"en","type":"hire","whyType":"","oneLine":"Bike repairs on Queen Street","visitors":[{"who":"riders","wants":"a repair"}],"tension":"","voice":{"sounds":"plain","keep":[],"avoid":[]},
"facts":[{"id":"f1","fact":"Mends wheels","quote":"We mend wheels","when":"","kind":"fact"},{"id":"f2","fact":"Same day","quote":"on the same day","when":"","kind":"fact"},{"id":"f3","fact":"Races on Sundays","quote":"Races leave on Sundays","when":"","kind":"fact"},{"id":"f4","fact":"Free to join","quote":"free to join","when":"","kind":"claim"},{"id":"f9","fact":"Best in Canada","quote":"the best shop in Canada","when":"","kind":"claim"}],
"destinations":[{"label":"Write","href":"mailto:hi@bikes.example"},{"label":"Bad","href":"https://evil.example/"}],"pictures":[{"id":"p1","shows":"a shop","large":true,"evidenceOf":""}],"look":{"present":"","keep":""},"gaps":["What does it cost?"]}`

func paneJSON(id, heading string) string {
	return fmt.Sprintf(`{"id":%q,"kind":"creative","question":"q","job":"j","heading":%q,"points":[],"visibleText":[],"facts":["f1"],"pictures":["p1"],"actions":[],"layout":"wide","background":"#ffffff","videoId":""}`, id, heading)
}

var planned = `{"look":{"idea":"wheels","palette":{"ink":"#111111","paper":"#fafafa","accent":"#aa3300","second":"#224466","quiet":"#dddddd"},"bands":["#fafafa"],"fonts":"Anton + Epilogue","rules":["square corners"]},"menu":[{"label":"Races","href":"/races"},{"label":"Gone","href":"/gone"}],"about":{"slogan":"Wheels trued on Queen Street.","description":""},"footerLine":"Queen Street","pages":[{"slug":"/","name":"Queen Street Bikes","description":"Repairs","panes":[` +
	paneJSON("hero", "Wheels trued while you wait") + `,` + paneJSON("work", "Sam at the bench") + `]},{"slug":"/races","name":"Races","description":"","panes":[` + paneJSON("sundays", "Sundays at nine") + `]}]}`

const twoKinds = `{"considered":[],"paths":[{"name":"I ride to work","came":"I ride","what":"same day repairs","found":[{"words":"We mend wheels on the same day. Bring your bicycle to the bench and we will look at it."},{"words":"We never close"}],"items":[],"action":"write","href":"mailto:hi@bikes.example"},{"name":"I race","came":"I race","what":"the races","found":[{"words":"Races leave on Sundays and are free to join. The ride is forty kilometres with a stop at the lake."}],"items":["Sunday race","Nobody","Sam Lee"],"action":"come on Sunday","href":"https://evil.example"}]}`
const oneKind = `{"considered":[],"paths":[{"name":"I ride a bike","came":"","what":"repairs","found":[{"words":"We mend wheels on the same day. Bring your bicycle to the bench and we will look at it."}],"items":[],"action":"write","href":""}]}`

const listing = `{"items":[
{"kind":"people","title":"Sam Lee","page":1,"role":"Mechanic","group":"Our team","when":"","date":"","end":"","place":"","picture":"p1","own":"","link":""},
{"kind":"people","title":"Ada Wells","page":1,"role":"Owner of the moon","group":"Our team","when":"","date":"","end":"","place":"","picture":"p1","own":"","link":""},
{"kind":"people","title":"Jo Park","page":1,"role":"","group":"","when":"","date":"","end":"","place":"","picture":"","own":"","link":""},
{"kind":"people","title":"Made Up","page":1,"role":"","group":"","when":"","date":"","end":"","place":"","picture":"","own":"","link":""},
{"kind":"events","title":"Sunday race","page":1,"role":"","group":"","when":"March 7, 2027","date":"2027-03-07","end":"2028-01-01","place":"","picture":"","own":"","link":""}]}`

const dealtCards = `{"cards":[{"recipe":"visit","deal":true,"why":"Races leave from the shop.","pages":[{"name":"Races","slug":"/Races/","what":"when to come","of":""}]},{"recipe":"people","deal":true,"why":"Three people.","pages":[]},{"recipe":"news","deal":true,"why":"","pages":[]},{"recipe":"story","deal":false,"why":"Little is said.","pages":[]}]}`

var racesPage = `{"description":"","facts":[{"id":"x1","fact":"Sundays","quote":"Races leave on Sundays","when":"","kind":"fact"},{"id":"x2","fact":"No","quote":"at midnight","when":"","kind":"fact"}],"panes":[` + strings.Replace(paneJSON("sundays", "Sundays at nine"), `["f1"]`, `["f1","x1","x2"]`, 1) + `]}`

func newPressTest(t *testing.T) *pressTest {
	t.Helper()
	previous := config.BackendPath
	config.BackendPath = t.TempDir()
	db, err := sql.Open("sqlite3", database.SQLiteDSN(filepath.Join(t.TempDir(), "site.db")))
	if err != nil {
		t.Fatal(err)
	}
	if err := database.NewTableCreator().CreateSchema(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	p := &pressTest{T: t, db: db, calls: map[string]int{}, answer: map[string]string{}, asked: map[string]map[string]any{}, refuse: map[string]int{}, now: time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)}
	p.model = httptest.NewServer(http.HandlerFunc(p.reply))
	p.site = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprint(w, `<html lang="en"><title>Bikes</title><body><main><h1>Bikes</h1><p>We mend wheels on the same day. `+strings.Repeat("Bring your bicycle to the bench and we will look at it. ", 10)+`</p><img src="/shop.png" alt="Shop"><p>Races leave on Sundays and are free to join. The ride is forty kilometres with a stop at the lake.</p><h2>Our team</h2><h3>Sam Lee</h3><p>Mechanic</p><p>Sam trues wheels.</p><h3>Ada Wells</h3><p>Ada orders the parts.</p><h3>Jo Park</h3><h2>Coming</h2><h3>Sunday race</h3><p>March 7, 2027</p><a href="mailto:hi@bikes.example">Write</a></main>`)
		case "/shop.png":
			w.Header().Set("Content-Type", "image/png")
			_ = png.Encode(w, image.NewGray(image.Rect(0, 0, 900, 600)))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(func() {
		p.site.Close()
		p.model.Close()
		_ = db.Close()
		config.BackendPath = previous
	})
	cache := manager.NewManager(nil)
	cache.InitializeTenant("default")
	p.tenant = &tenant.Context{TenantID: "default", CacheManager: cache, Logger: testsupport.QuietLogger(t), Database: &tenant.Database{Conn: db, TenantID: "default"},
		Config: &tenant.Config{TenantID: "default", ClaudeAPIKey: "key", BrandConfig: &types.BrandConfig{}}}
	p.start()
	return p
}

func (p *pressTest) setNow(now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.now = now
}

// start makes the service anew, as a restarted server does.
func (p *pressTest) start() {
	logger := testsupport.QuietLogger(p.T)
	p.Service = NewService(services.NewLLMServiceWithEndpoints(logger, p.model.URL, p.model.URL), nil, services.NewEpinetService(logger), logger)
	p.pause, p.Service.now = time.Millisecond, func() time.Time {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.now
	}
	p.fetcher = func(timeout time.Duration) *webfetch.Client {
		client := webfetch.New(timeout).ForTest(nil)
		client.AllowHTTP = true
		client.Resolve(func(string) string { return strings.TrimPrefix(p.site.URL, "http://") })
		return client
	}
}

func (p *pressTest) reply(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	raw, _ := json.Marshal(body)
	kind, usual := "draft", "<section class=\"w-full\"><h2>Drafted</h2></section>"
	for _, known := range [][3]string{{`"whyType"`, "understand", studied}, {`"own":{`, "lists", listing}, {`"deal":{`, "cards", dealtCards}, {`"footerLine"`, "plan", planned}, {`"visitor":{`, "paths", ""}, {`"came":{`, "who", twoKinds}, {`"panes":{`, "page", racesPage}} {
		if schema, _ := json.Marshal(body["output_config"]); strings.Contains(string(schema), known[0]) {
			kind, usual = known[1], known[2]
			break
		}
	}
	p.mu.Lock()
	p.calls[kind]++
	p.asked[kind] = body
	if given := p.answer[kind]; given != "" {
		usual = given
	} else if kind == "paths" {
		paths := []string{}
		for n := 1; n < 9; n++ {
			if strings.Contains(string(raw), fmt.Sprintf(`\"key\":\"v%d\"`, n)) {
				paths = append(paths, fmt.Sprintf(`{"visitor":"v%d","answer":"I'm kind %d","pane":%s}`, n, n, strings.Replace(paneJSON("x", fmt.Sprintf("For kind %d", n)), `"points":[]`, `"points":["Come on Sunday","At 11:45"]`, 1)))
			}
		}
		usual = `{"question":"What brings you (here)?","paths":[` + strings.Join(paths, ",") + `]}`
	}
	refused := p.refuse[kind] > 0
	if refused {
		p.refuse[kind]--
	}
	code, hold := p.kind, p.hold
	p.mu.Unlock()
	if hold != nil && kind == "draft" {
		<-hold
	}
	if refused {
		w.Header().Set("x-should-retry", "false")
		w.WriteHeader(map[string]int{"rate_limit_error": 429, "authentication_error": 401}[code] + map[bool]int{true: 500}[code == ""])
		_, _ = fmt.Fprintf(w, `{"type":"error","error":{"type":%q,"message":"no"}}`, code)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	event := func(name string, data any) {
		encoded, _ := json.Marshal(data)
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, encoded)
	}
	event("message_start", map[string]any{"type": "message_start", "message": map[string]any{"id": "m", "type": "message", "role": "assistant", "model": body["model"], "content": []any{}, "usage": map[string]any{"input_tokens": 1000, "output_tokens": 1}}})
	event("content_block_start", map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text", "text": ""}})
	for len(usual) > 0 {
		n := min(40, len(usual))
		event("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": usual[:n]}})
		usual = usual[n:]
	}
	event("message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": "end_turn"}, "usage": map[string]any{"output_tokens": 500}})
	event("message_stop", map[string]any{"type": "message_stop"})
}

func (p *pressTest) called(kind string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls[kind]
}

var staff = Owner{ID: "a1"}

func (p *pressTest) begin(owner Owner) string {
	p.Helper()
	id, err := p.Begin(p.tenant, owner, Source{Kind: "website", Address: "http://bikes.example"}, []string{"mailing-list", "nonsense"})
	if err != nil {
		p.Fatal(err)
	}
	return id
}

func (p *pressTest) view(owner Owner, id string) *View {
	p.Helper()
	view, err := p.View(p.tenant, owner, id, 0)
	if err != nil {
		p.Fatal(err)
	}
	return view
}

func (p *pressTest) until(owner Owner, id, what string, ok func(*View) bool) *View {
	p.Helper()
	for range 1000 {
		view := p.view(owner, id)
		if ok(view) {
			return view
		}
		if view.Status == dealt && !p.look && view.Check != nil && view.Check.Needed {
			if _, err := p.Paths(p.tenant, owner, id, CheckRequest{Do: "go", Keep: view.Check.Kept}); err != nil {
				p.Fatal(err)
			}
			continue
		}
		if view.Status == dealt && !p.look {
			if err := p.Choose(p.tenant, owner, id, Choice{Build: true}); err != nil {
				p.Fatal(err)
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	raw, _ := json.MarshalIndent(p.view(owner, id).Steps, "", " ")
	p.Fatalf("waited for %s: %s", what, raw)
	return nil
}

func isReady(view *View) bool { return view.Status == ready }

// make does what the browser does: hands sections over and makes panes of the replies.
func (p *pressTest) make(owner Owner, id string) *View {
	p.Helper()
	return p.until(owner, id, "every pane", func(view *View) bool {
		waiting := false
		var all []ViewPane
		for _, page := range view.Pages {
			all = append(all, page.Panes...)
		}
		for _, pane := range append(all, view.Held...) {
			if pane.Has || pane.Brief == nil {
				waiting = waiting || !pane.Has
				continue
			}
			waiting = true
			if pane.Block != nil {
				if err := p.KeepPane(p.tenant, owner, id, pane.Key, Made{Brief: pane.Brief.Key, Kind: "block", Pane: json.RawMessage(`{"name":"` + pane.Kind + `-list","options":{}}`)}); err != nil {
					p.Fatal(err)
				}
			} else if pane.Reply != nil {
				made := Made{Brief: pane.Brief.Key, Kind: "creative", Pane: json.RawMessage(`{"htmlAst":{"css":"","tree":[{"tag":"img","attrs":{"src":"picture:p1"}},{"tag":"a","attrs":{"href":"javascript:x"}}]}}`)}
				if err := p.KeepPane(p.tenant, owner, id, pane.Key, made); err != nil {
					p.Fatal(err)
				}
			} else if pane.Draft == "" {
				if err := p.Draft(p.tenant, owner, id, pane.Key, DraftRequest{Brief: pane.Brief.Key, System: "s", User: pane.Brief.Topic}); err != nil {
					p.Fatal(err)
				}
			}
		}
		return !waiting && view.Whole && view.Status != running
	})
}

func TestABuildFromStartToSuitcase(t *testing.T) {
	p := newPressTest(t)
	id := p.begin(staff)
	if _, err := p.Begin(p.tenant, staff, Source{Kind: "website", Address: "x.example"}, nil); !errors.Is(err, ErrBuilding) {
		t.Errorf("a second build: %v", err)
	}
	view := p.make(staff, id)
	if view.Card == nil || len(view.Card.Facts) != 4 || !view.Candidate || len(view.Held) != 2 || view.Question != "What brings you here?" || view.Held[0].Answer != "Im kind 1" {
		t.Errorf("view: %+v", view)
	}
	if view.Look.Fonts != "anton-epilogue" || view.Cost == 0 || view.Until.Sub(view.Created) != keepBuilds {
		t.Errorf("look %+v, cost %d", view.Look, view.Cost)
	}
	for _, kind := range []string{"understand", "lists", "cards", "plan", "page", "who", "paths"} {
		if p.called(kind) != 1 {
			t.Errorf("%s was asked %d times", kind, p.called(kind))
		}
	}
	if p.called("draft") != 5 {
		t.Errorf("%d drafts", p.called("draft"))
	}

	// Each model gets only the settings it takes.
	for kind, want := range map[string][3]string{"understand": {"claude-sonnet-5-5", "low", "between_tools"}, "plan": {"claude-opus-5-5", "low", ""}, "draft": {"claude-sonnet-5-5", "medium", "between_tools"}} {
		body := p.asked[kind]
		thinking, _ := body["thinking"].(map[string]any)
		output, _ := body["output_config"].(map[string]any)
		said, _ := thinking["type"].(string)
		if body["model"] != want[0] || output["effort"] != want[1] || said != want[2] {
			t.Errorf("%s was sent model %v, effort %v, thinking %q", kind, body["model"], output["effort"], said)
		}
	}
	seen, _ := json.Marshal(p.asked["understand"]["messages"])
	if !strings.Contains(string(seen), `"type":"image"`) {
		t.Error("the model was not shown the pictures")
	}

	raw, err := p.Pack(p.tenant, staff, id, "2.19.0")
	if err != nil {
		t.Fatal(err)
	}
	kit, err := open(raw)
	if err != nil {
		t.Fatalf("our own suitcase is refused: %v", err)
	}
	home := kit.Pages[0]
	if len(kit.Pages) != 3 || !home.Home || home.Slug != "queen-street-bikes" || len(home.Panes) != 5 || home.Panes[1].Kind != "question" || home.Panes[2].For[0].Answer != "Im kind 1" {
		t.Errorf("home %+v", home)
	}
	if len(kit.Menu) != 2 || kit.Menu[0].To != "page:races" || kit.Menu[1].To != "page:people" || len(kit.Pictures) != 1 || kit.Pictures[0].Width != smallPicture || kit.Questions[0].Answers[1] != "Im kind 2" {
		t.Errorf("menu %v, pictures %d", kit.Menu, len(kit.Pictures))
	}
	if people := kit.Lists.People; len(people) != 3 || len(kit.Lists.Events) != 0 || people[0].Role != "Mechanic" || people[0].Text != "Sam trues wheels." || people[0].Picture != "picture:p1" || people[1].Role != "" || people[1].Picture != "" || people[1].Weight != 20 || kit.Pages[2].Panes[0].Kind != "block" {
		t.Errorf("lists %+v", kit.Lists)
	}
	if !strings.Contains(string(raw), "races-x1") || strings.Contains(string(raw), "races-x2") {
		t.Error("a page's own facts are not held to its source")
	}
	if kit.Site.Slogan != "Wheels trued on Queen Street" || kit.Site.Description != "Bike repairs on Queen Street" || kit.Site.Footer != "Queen Street" || home.Title != "Queen Street Bikes" {
		t.Errorf("the site says %+v, titled %q", kit.Site, home.Title)
	}
	if strings.Contains(string(raw), "javascript") {
		t.Error("an action was kept")
	}
	if small, err := p.FullPictures(p.tenant, staff, id); err != nil || len(small) != 0 {
		t.Errorf("full pictures: %v %v", small, err)
	}
	// A page changed in the editor is packed as it was left.
	races := EditedPage{Title: "Sunday races", Panes: []CasedPane{{Key: "mine", Kind: "creative", Edited: true, Pane: json.RawMessage(`{"htmlAst":{"tree":[{"tag":"img","attrs":{"src":"picture:p1","onerror":"x"}}]}}`)}}}
	if err := p.KeepPage(p.tenant, staff, id, "races", races); err != nil {
		t.Fatal(err)
	}
	if err := p.KeepPage(p.tenant, staff, id, "gone", races); !errors.Is(err, ErrPane) {
		t.Errorf("a page that is not there: %v", err)
	}
	races.Panes[0].Kind = "script"
	if err := p.KeepPage(p.tenant, staff, id, "races", races); !errors.Is(err, ErrSuitcase) {
		t.Errorf("a kind that is not there: %v", err)
	}
	raw, _ = p.Pack(p.tenant, staff, id, "")
	if kit, _ = open(raw); kit.Pages[1].Title != "Sunday races" || len(kit.Pages[1].Panes) != 1 || strings.Contains(string(kit.Pages[1].Panes[0].Pane), "onerror") {
		t.Errorf("the edited page is %+v", kit.Pages[1])
	}
	if kit, _ = open(raw); kit.Pictures[0].Width != 900 {
		t.Errorf("the full picture is %d wide", kit.Pictures[0].Width)
	}

	// It is somebody else's to nobody.
	other := Owner{ID: "a2"}
	if _, err := p.View(p.tenant, other, id, 0); !errors.Is(err, ErrNoBuild) {
		t.Errorf("another account sees it: %v", err)
	}

	if _, err := p.db.Exec(`INSERT INTO beliefs (id, title, slug, scale, custom_values) VALUES ('b', 'What brings you here?', 'WhatBringsYouHere', 'custom', 'Im kind 1,Im kind 2')`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.db.Exec(`INSERT INTO epinets (id, title, options_payload) VALUES ('e1', 'My Tract Stack', '{"promoted":true,"steps":[{"title":"Entered Site","gateType":"commitmentAction","objectType":"StoryFragment","values":["ENTERED"]}]}')`); err != nil {
		t.Fatal(err)
	}
	if err := p.Saved(p.tenant, staff, id, "WhatBringsYouHere"); err != nil {
		t.Fatal(err)
	}
	var steps string
	_ = p.db.QueryRow(`SELECT options_payload FROM epinets WHERE id = 'e1'`).Scan(&steps)
	if !strings.Contains(steps, "Who they are") {
		t.Errorf("the journey is %s", steps)
	}
	if current, _ := p.Current(p.tenant, staff); current != "" {
		t.Error("a saved draft is still under way")
	}

	// There and back.
	brought, err := p.Bring(p.tenant, other, raw)
	if err != nil {
		t.Fatal(err)
	}
	again, err := p.Pack(p.tenant, other, brought, "")
	var one, two any
	_ = json.Unmarshal(raw, &one)
	_ = json.Unmarshal(again, &two)
	first, _ := json.Marshal(one)
	second, _ := json.Marshal(two)
	if err != nil || !bytes.Equal(first, second) {
		t.Errorf("the suitcase changed on the way (%v)", err)
	}
	p.start()
	if view := p.view(other, brought); view.Status != ready || view.Source.Kind != "suitcase" {
		t.Errorf("after a restart: %+v", view)
	}
	if err := p.Remove(p.tenant, other, brought); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(folder("default", brought)); !os.IsNotExist(err) {
		t.Error("the folder is still there")
	}
}

// The paths are found in the content, shown to their author, and only then written.
func TestThePathsAreTheirAuthorsToCheck(t *testing.T) {
	p := newPressTest(t)
	p.look = true
	id := p.begin(staff)
	view := p.until(staff, id, "the check", func(v *View) bool { return v.Status == dealt })
	check := view.Check
	if check == nil || !check.Needed || len(check.Offered) != 2 || view.Candidate || p.called("paths") != 0 {
		t.Fatalf("before the check: %+v", check)
	}
	first, race := check.Offered[0], check.Offered[1]
	if len(first.Found) != 1 || first.What != "same day repairs" || race.Href != "" || strings.Join(race.Items, ",") != "Sunday race" {
		t.Errorf("what is not in the source was kept: %+v", check.Offered)
	}
	// Nothing is built before the author went on.
	if err := p.Choose(p.tenant, staff, id, Choice{Build: true}); !errors.Is(err, ErrUnchecked) || p.called("plan") != 0 {
		t.Errorf("built unchecked: %v", err)
	}

	ask := func(do, words string, keep ...string) int {
		t.Helper()
		found, err := p.Paths(p.tenant, staff, id, CheckRequest{Do: do, Words: words, Keep: keep})
		if err != nil {
			t.Fatalf("%s: %v", do, err)
		}
		return found
	}
	sent := func() string { raw, _ := json.Marshal(p.asked["who"]["messages"]); return string(raw) }

	// Another one: what the author adds is read, and those there are stay.
	p.answer["who"] = `{"considered":[],"paths":[{"name":"I run a shop","came":"","what":"work for shops","found":[{"words":"We true wheels for four other shops, back within two days, from ten dollars a wheel."},{"words":"We mend wheels on the same day"}],"items":[],"action":"","href":""}]}`
	if n := ask("look", "We true wheels for four other shops, back within two days, from ten dollars a wheel."); n != 1 {
		t.Fatalf("%d found in what was added", n)
	}
	check = p.view(staff, id).Check
	if len(check.Offered) != 3 || check.Offered[0].Key != first.Key || check.Offered[2].Key != "v3" || len(check.Offered[2].Found) != 1 || check.Offered[2].Found[0].From != addedPage {
		t.Errorf("after another: %+v", check.Offered)
	}
	if !strings.Contains(sent(), "four other shops") || !strings.Contains(sent(), "Paths there are already") {
		t.Error("the search was not given what was added, or what there is")
	}
	// Nothing more to find is an answer.
	if n := ask("look", "And we are nice."); n != 0 || len(p.view(staff, id).Check.Offered) != 3 {
		t.Errorf("%d found in nothing", n)
	}

	// A direction is followed and is no content: the paths are new ones, and what stands
	// only in the direction is not in the source.
	p.answer["who"] = `{"considered":[],"paths":[{"name":"I like the lake","came":"","what":"the ride","found":[{"words":"The ride is forty kilometres with a stop at the lake. Races leave on Sundays"},{"words":"Races leave on Sundays and are free to join. The ride is forty kilometres with a stop at the lake."}],"items":[],"action":"","href":""},{"name":"I like swimming","came":"","what":"","found":[{"words":"Focus on the lake and say that everybody may swim there all summer long for nothing at all"}],"items":[],"action":"","href":""}]}`
	if n := ask("refine", "Focus on the lake and say that everybody may swim there all summer long for nothing at all"); n != 1 {
		t.Errorf("%d paths after a direction", n)
	}
	check = p.view(staff, id).Check
	if len(check.Offered) != 1 || check.Offered[0].Key != "v4" || !strings.HasPrefix(check.Direction, "Focus on the lake") || !check.Needed {
		t.Errorf("after a direction: %+v", check)
	}
	// One that finds nothing changes nothing.
	p.answer["who"] = `{"considered":[],"paths":[]}`
	if n := ask("refine", "Only the moon"); n != 0 || len(p.view(staff, id).Check.Offered) != 1 {
		t.Error("a direction with no answer took the paths away")
	}
	// Those that stay as they were keep their keys.
	p.answer["who"] = strings.Replace(twoKinds, `"paths":[`, `"paths":[{"name":"I like the lake","came":"","what":"the ride","found":[{"words":"The ride is forty kilometres with a stop at the lake. Races leave on Sundays"},{"words":"Races leave on Sundays and are free to join. The ride is forty kilometres with a stop at the lake."}],"items":[],"action":"","href":""},`, 1)
	ask("refine", "The bench too")
	if check = p.view(staff, id).Check; len(check.Offered) < 2 || check.Offered[0].Key != "v4" || !strings.Contains(sent(), "Paths the owner was shown") {
		t.Errorf("a path that stayed: %+v", check.Offered)
	}
	p.answer["who"] = twoKinds
	ask("refine", "As before")
	check = p.view(staff, id).Check
	if len(check.Offered) != 2 || check.Offered[0].Name != "I ride to work" {
		t.Fatalf("as before: %+v", check.Offered)
	}
	bench, races := check.Offered[0].Key, check.Offered[1].Key

	for name, asked := range map[string]CheckRequest{
		"a path nobody found": {Do: "go", Keep: []string{"v1"}}, "one twice": {Do: "go", Keep: []string{bench, bench}}, "no words": {Do: "look"},
		"too many words": {Do: "refine", Words: strings.Repeat("x", mostWordsSaid+1)}, "something else": {Do: "write", Words: "x"},
	} {
		if _, err := p.Paths(p.tenant, staff, id, asked); err == nil {
			t.Errorf("%s: taken", name)
		}
	}

	// One path is no question, and the draft goes on without.
	ask("go", "", bench)
	p.look = false
	view = p.make(staff, id)
	if view.Candidate || len(view.Held) != 0 || p.called("paths") != 0 || view.Check.Needed {
		t.Fatalf("one path left on: %+v", view.Held)
	}
	drafts := p.called("draft")

	// Looked at again, both are on: only their two sections are written, from their content.
	ask("go", "", bench, races)
	view = p.make(staff, id)
	if len(view.Held) != 2 || p.called("paths") != 1 || p.called("draft") != drafts+2 || p.called("plan") != 1 {
		t.Fatalf("two paths: %d held, %v", len(view.Held), p.calls)
	}
	if brief := view.Held[0].Brief.Topic; !strings.Contains(brief, "Bring your bicycle to the bench") || strings.Contains(brief, "swim") {
		t.Errorf("the section is not written from its content: %s", brief)
	}
	if actions := view.Held[0].Actions; len(actions) != 1 || actions[0].Href != "mailto:hi@bikes.example" {
		t.Errorf("a section without its next step: %+v", actions)
	}
	ask("go", "", bench, races)
	p.until(staff, id, "rest", isReady)
	if p.called("paths") != 1 {
		t.Error("the same paths were written again")
	}

	// A section edited by hand outlives its path; the others go.
	edited := Made{Brief: view.Held[1].Brief.Key, Kind: "creative", Edited: true, Pane: json.RawMessage(`{"htmlAst":{"tree":[{"tag":"p"}]}}`)}
	if err := p.KeepPane(p.tenant, staff, id, view.Held[1].Key, edited); err != nil {
		t.Fatal(err)
	}
	ask("go", "")
	view = p.make(staff, id)
	if len(view.Held) != 1 || !view.Held[0].Loose || view.Question != "" {
		t.Errorf("after the paths went: %+v", view.Held)
	}
	raw, err := p.Pack(p.tenant, staff, id, "")
	if err != nil {
		t.Fatal(err)
	}
	kit, _ := open(raw)
	if len(kit.Questions) != 0 || len(kit.Pages[0].Panes) != 3 || kit.Pages[0].Panes[1].For != nil {
		t.Errorf("packed %+v", kit.Pages[0].Panes)
	}

	// Not in English: there is nothing to check, and nothing is written.
	french := "fr"
	if err := p.Understanding(p.tenant, staff, id, Card{Language: &french}); err != nil {
		t.Fatal(err)
	}
	if view = p.view(staff, id); view.Candidate || !view.Stale || view.Check != nil {
		t.Errorf("in French: candidate %v, stale %v", view.Candidate, view.Stale)
	}
	before := p.called("plan")
	if err := p.Retry(p.tenant, staff, id, "plan"); err != nil {
		t.Fatal(err)
	}
	if p.until(staff, id, "a new plan", func(v *View) bool { return v.Status == ready && !v.Stale }); p.called("plan") <= before {
		t.Error("the plan was not made again")
	}
}

func TestARestartGoesOn(t *testing.T) {
	p := newPressTest(t)
	p.hold = make(chan struct{})
	id := p.begin(staff)
	view := p.until(staff, id, "the plan", isReady)
	pane := view.Pages[0].Panes[0]
	if err := p.Draft(p.tenant, staff, id, pane.Key, DraftRequest{Brief: pane.Brief.Key, System: "s", User: "u"}); err != nil {
		t.Fatal(err)
	}
	// The same request from a second tab is one call.
	if err := p.Draft(p.tenant, staff, id, pane.Key, DraftRequest{Brief: pane.Brief.Key, System: "s", User: "u"}); err != nil {
		t.Fatal(err)
	}
	for p.called("draft") == 0 {
		time.Sleep(time.Millisecond)
	}
	if p.called("draft") != 1 {
		t.Errorf("%d calls", p.called("draft"))
	}
	if _, err := p.db.Exec(`UPDATE page_builds SET status = 'running'`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.db.Exec(`UPDATE page_build_steps SET state = 'running', result = '' WHERE name = 'who'`); err != nil {
		t.Fatal(err)
	}
	p.start()
	p.view(staff, id)
	close(p.hold)
	p.until(staff, id, "the draft", func(v *View) bool { return v.Status == ready && v.Pages[0].Panes[0].Reply != nil })
	if p.called("understand") != 1 || p.called("plan") != 1 || p.called("who") != 2 {
		t.Errorf("a restart asked again: %v", p.calls)
	}
}

func TestFailures(t *testing.T) {
	p := newPressTest(t)
	p.refuse["understand"], p.kind = 1, "rate_limit_error"
	id := p.begin(staff)
	p.until(staff, id, "a second try", isReady)
	if p.called("understand") != 2 {
		t.Errorf("%d tries", p.called("understand"))
	}
	if err := p.Remove(p.tenant, staff, id); err != nil {
		t.Fatal(err)
	}

	p.refuse["plan"], p.kind = 1, "authentication_error"
	id = p.begin(staff)
	view := p.until(staff, id, "a failure", func(v *View) bool { return v.Status == failed })
	if view.Steps["plan"].Error != "llm:key:claude" {
		t.Errorf("a refused key is %+v", view.Steps)
	}
	if err := p.Retry(p.tenant, staff, id, ""); err != nil {
		t.Fatal(err)
	}
	view = p.until(staff, id, "going on", isReady)

	// Told to slow down, a draft waits and is made.
	p.mu.Lock()
	p.refuse["draft"], p.kind = 2, "rate_limit_error"
	p.mu.Unlock()
	if view = p.make(staff, id); !view.Slower {
		t.Error("the screen is not told it goes slower")
	}
	if err := p.Remove(p.tenant, staff, id); err != nil {
		t.Fatal(err)
	}

	id, err := p.Begin(p.tenant, staff, Source{Kind: "website", Address: "http://bikes.example/none"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if view = p.until(staff, id, "a failure", func(v *View) bool { return v.Status == failed }); view.Steps["read"].Error != "read:unreachable" {
		t.Errorf("a page that is not there: %+v", view.Steps)
	}
	_ = p.Remove(p.tenant, staff, id)
	id, err = p.Begin(p.tenant, staff, Source{Kind: "youtube", Address: "@bikes"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if view = p.until(staff, id, "a failure", func(v *View) bool { return v.Status == failed }); view.Steps["read"].Error != "read:no-channel" {
		t.Errorf("a channel with no key: %+v", view.Steps)
	}
	p.tenant.Config.ClaudeAPIKey = ""
	if _, err := p.Begin(p.tenant, Owner{ID: "a9"}, Source{Kind: "website", Address: "x.example"}, nil); err == nil {
		t.Error("a build began with no key")
	}
}

func TestADraftInAnotherLanguageIsSentBack(t *testing.T) {
	p := newPressTest(t)
	p.answer["understand"] = strings.Replace(studied, `"language":"en"`, `"language":"fr-CA"`, 1)
	p.answer["plan"] = strings.ReplaceAll(planned, "Sam at the bench", "This is the bench that you and your friends are at with the wheels from our street")
	id := p.begin(staff)
	view := p.until(staff, id, "the plan", isReady)
	if p.called("plan") != 2 || view.Candidate || len(view.Held) != 0 || p.called("paths") != 0 {
		t.Errorf("a French site: %v, candidate %v", p.calls, view.Candidate)
	}
}

func TestOnlyAnAssemblyAIKey(t *testing.T) {
	logger := testsupport.QuietLogger(t)
	var sent map[string]any
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&sent)
		_ = json.NewEncoder(w).Encode(map[string]any{"request_id": "r", "choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]any{"content": studied}}}})
	}))
	defer gateway.Close()
	service := NewService(services.NewLLMServiceWithEndpoints(logger, gateway.URL, ""), nil, nil, logger)
	cfg := &tenant.Context{TenantID: "default", Logger: logger, Config: &tenant.Config{AAIAPIKey: "k"}}
	var study Study
	if _, _, err := service.ask(cfg, services.LLMCall{User: "u", Plan: true, Schema: understandSchema, Pictures: []services.LLMPicture{{Label: "[p1]", Type: "image/webp", Data: "x"}}}, &study); err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(sent); study.Name == "" || sent["model"] != "claude-opus-5-5" || !strings.Contains(string(raw), "data:image/webp;base64,x") {
		t.Errorf("sent %v", sent["model"])
	}
}

func TestSandboxLimits(t *testing.T) {
	p := newPressTest(t)
	p.tenant.Config.BrandConfig.Scheduling.Timezone = "America/Toronto"
	// Eleven at night in Toronto.
	p.setNow(time.Date(2026, 7, 2, 3, 0, 0, 0, time.UTC))
	visitor := func(n, address int) Owner {
		return Owner{ID: fmt.Sprintf("sandbox:%d", n), Address: fmt.Sprintf("address%d", address), Sandbox: true}
	}
	limited := func(owner Owner, which string) {
		t.Helper()
		_, err := p.Begin(p.tenant, owner, Source{Kind: "website", Address: "http://bikes.example"}, nil)
		var limit *LimitError
		if !errors.As(err, &limit) || limit.Which != which || !limit.Resets.Equal(time.Date(2026, 7, 2, 4, 0, 0, 0, time.UTC)) {
			t.Errorf("expected the limit %s, got %v (%+v)", which, err, limit)
		}
	}
	first := visitor(1, 1)
	id := p.begin(first)
	p.make(first, id)
	if view := p.view(first, id); view.Cost != 0 || view.Until.Sub(view.Created) != keepSandboxBuilds {
		t.Errorf("the sandbox is told %d, until %s", view.Cost, view.Until)
	}
	for range sandboxChanges {
		if _, err := p.Change(p.tenant, first, id, DraftRequest{User: "shorter"}); err != nil {
			t.Fatal(err)
		}
	}
	var limit *LimitError
	if _, err := p.Change(p.tenant, first, id, DraftRequest{User: "shorter"}); !errors.As(err, &limit) || limit.Which != "changes" {
		t.Errorf("one change too many: %v", err)
	}
	for i := range 3 {
		_, err := p.Paths(p.tenant, first, id, CheckRequest{Do: "refine", Words: fmt.Sprint("again ", i)})
		if (err != nil) != (i == 2) || i == 2 && (!errors.As(err, &limit) || limit.Which != "who") {
			t.Errorf("search %d for paths: %v", i+1, err)
		}
	}

	// Taken away, it still counts, after a restart too.
	if err := p.Remove(p.tenant, first, id); err != nil {
		t.Fatal(err)
	}
	p.begin(first)
	_ = p.Remove(p.tenant, first, func() string { id, _ := p.Current(p.tenant, first); return id }())
	p.start()
	limited(first, "visitor")
	p.begin(visitor(2, 1))
	limited(visitor(3, 1), "address")
	for i := range 47 {
		if _, err := p.db.Exec(`INSERT INTO page_builds (id, owner, address, status, source, site, created_at, updated_at) VALUES (?, ?, '', 'gone', '{}', '{}', ?, ?)`, fmt.Sprint("x", i), fmt.Sprint("sandbox:x", i), p.now, p.now); err != nil {
			t.Fatal(err)
		}
	}
	limited(visitor(9, 9), "day")
	days, _, err := p.Days(p.tenant, 7)
	if err != nil || len(days) != 1 || days[0].Day != "2026-07-01" || days[0].Steps["go"] != 3 || days[0].Steps["limit"] != 3 || days[0].Steps["changed"] != sandboxChanges || days[0].Steps["who:yes"] != 1 || days[0].Steps["cost"] == 0 {
		t.Errorf("the day is %+v (%v)", days, err)
	}
	p.setNow(p.now.Add(2 * time.Hour))
	p.begin(visitor(9, 9))

	// Old ones go: the sandbox's after a week.
	mine := p.begin(staff)
	p.until(staff, mine, "rest", isReady)
	p.setNow(p.now.Add(8 * 24 * time.Hour))
	p.clear(p.tenant)
	var left int
	_ = p.db.QueryRow(`SELECT COUNT(*) FROM page_builds`).Scan(&left)
	if left != 1 {
		t.Errorf("%d builds are left", left)
	}
}

func TestASuitcaseIsAStrangers(t *testing.T) {
	picture := func() string {
		var out bytes.Buffer
		_ = png.Encode(&out, image.NewGray(image.Rect(0, 0, 2, 2)))
		return base64.StdEncoding.EncodeToString(out.Bytes())
	}()
	good := `{"format":"tractstack-suitcase","version":1,"unknown":true,"site":{"name":"A","language":"en","fonts":"nope","logo":"picture:p9"},"menu":[{"label":"x","to":"page:none"}],
	"questions":[{"key":"why","question":"Why?","answers":["One","Two"]}],
	"pages":[{"key":"home","home":true,"title":"Home","slug":"/Hello World","panes":[{"key":"a","title":"A","kind":"creative","for":[{"question":"why","answer":"One"}],"pane":{"htmlAst":{"tree":[{"tag":"a","attrs":{"href":"javascript:alert(1)","onclick":"x","data-callback":"(declare (X BELIEVES_YES))"}},{"tag":"a","attrs":{"href":"page:home","data-callback":"(goto (home))"}}]}}}]}],
	"pictures":[{"id":"p1","type":"image/svg+xml","data":"` + picture + `"}]}`
	kit, err := open([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	pane := string(kit.Pages[0].Panes[0].Pane)
	if kit.Site.Fonts != "" || kit.Site.Logo != "" || len(kit.Menu) != 0 || kit.Pages[0].Slug != "hello-world" || kit.Pictures[0].Type != "image/png" {
		t.Errorf("kit %+v", kit)
	}
	if strings.Contains(pane, "javascript") || strings.Contains(pane, "onclick") || strings.Contains(pane, "declare") || !strings.Contains(pane, "page:home") || !strings.Contains(pane, "(goto (home))") {
		t.Errorf("pane %s", pane)
	}
	for name, change := range map[string][2]string{
		"another format":            {`"tractstack-suitcase"`, `"zip"`},
		"no pages":                  {`"pages":[{`, `"pages":[],"x":[{`},
		"an unknown kind":           {`"kind":"creative"`, `"kind":"script"`},
		"no tree":                   {`"tree":[{`, `"x":[{`},
		"an answer too many":        {`"answer":"One"`, `"answer":"Three"`},
		"a bad answer":              {`"One","Two"`, `"One","(x)"`},
		"a picture that is not one": {`"data":"`, `"data":"AAAA`},
		"a key with a path":         {`"key":"a"`, `"key":"../a"`},
	} {
		if _, err := open([]byte(strings.Replace(good, change[0], change[1], 1))); !errors.Is(err, ErrSuitcase) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := open([]byte(strings.Replace(good, `"version":1`, `"version":2`, 1))); !errors.Is(err, ErrSuitcaseNewer) {
		t.Errorf("a newer one: %v", err)
	}
}

func TestTheCardsWaitForTheirAuthor(t *testing.T) {
	p := newPressTest(t)
	p.look = true
	id := p.begin(staff)
	view := p.until(staff, id, "the cards", func(v *View) bool { return v.Status == dealt })
	if p.called("plan") != 0 || p.called("draft") != 0 || view.Built || view.Counts["people"] != 3 || view.Lists == nil {
		t.Fatalf("before the author said so: %v, counts %v", p.calls, view.Counts)
	}
	if _, err := p.Paths(p.tenant, staff, id, CheckRequest{Do: "go", Keep: view.Check.Kept}); err != nil {
		t.Fatal(err)
	}
	view = p.until(staff, id, "the cards again", func(v *View) bool { return v.Status == dealt })
	names := []string{}
	for _, card := range view.Deck.Cards {
		names = append(names, fmt.Sprint(card.Recipe, card.On))
	}
	if strings.Join(names, " ") != "hometrue pathstrue visittrue peopletrue storyfalse eventsfalse workfalse joinfalse" {
		t.Fatalf("cards %v", names)
	}
	if _, err := p.Begin(p.tenant, staff, Source{Kind: "website", Address: "x.example"}, nil); !errors.Is(err, ErrBuilding) {
		t.Errorf("a second build: %v", err)
	}

	choose := func(build bool, change func(cards []Dealt) []Dealt) error {
		cards := append([]Dealt{}, view.Deck.Cards...)
		for i := range cards {
			cards[i].Pages = append([]DealtPage{}, cards[i].Pages...)
		}
		return p.Choose(p.tenant, staff, id, Choice{Cards: change(cards), Build: build})
	}
	for name, change := range map[string]func([]Dealt) []Dealt{
		"a card less":           func(c []Dealt) []Dealt { return c[1:] },
		"a card nobody dealt":   func(c []Dealt) []Dealt { c[2].Recipe = "shop"; return c },
		"a card twice":          func(c []Dealt) []Dealt { c[2] = c[3]; return c },
		"a page nobody dealt":   func(c []Dealt) []Dealt { c[2].Pages[0].Key = "x"; return c },
		"a page more":           func(c []Dealt) []Dealt { c[2].Pages = append(c[2].Pages, c[2].Pages[0]); return c },
		"a name without an end": func(c []Dealt) []Dealt { c[2].Pages[0].Name = strings.Repeat("x", 121); return c },
	} {
		if err := choose(true, change); !errors.Is(err, ErrCards) {
			t.Errorf("%s: %v", name, err)
		}
	}
	err := choose(false, func(cards []Dealt) []Dealt {
		cards[0].On = false                                                    // Home stays
		cards[1].On = false                                                    // no paths
		cards[2].On, cards[2].Why = false, "injected"                          // no races
		cards[3].Pages[0].Name, cards[3].Pages[0].Slug = "Our crew", "../../x" // an address follows the name
		cards[5].On = true                                                     // events after all
		cards[0], cards[5] = cards[5], cards[0]
		return cards
	})
	if err != nil {
		t.Fatal(err)
	}
	view = p.view(staff, id)
	if home := view.Deck.Cards[0]; view.Status != dealt || home.Recipe != "home" || !home.On || p.called("plan") != 0 {
		t.Errorf("after a change: %s, %+v", view.Status, home)
	}
	if err := p.Choose(p.tenant, staff, id, Choice{Build: true}); err != nil {
		t.Fatal(err)
	}
	view = p.make(staff, id)
	slugs := []string{}
	for _, page := range view.Pages {
		slugs = append(slugs, page.Slug)
	}
	if strings.Join(slugs, " ") != "/ /events /our-crew" || len(view.Held) != 0 || p.called("page") != 0 || p.called("paths") != 0 {
		t.Errorf("pages %v, calls %v", slugs, p.calls)
	}
	raw, err := p.Pack(p.tenant, staff, id, "")
	if err != nil {
		t.Fatal(err)
	}
	if kit, err := open(raw); err != nil || len(kit.Lists.Events) != 1 || kit.Lists.Events[0].Date != "2027-03-07" || kit.Lists.Events[0].End != "" || strings.Contains(string(raw), "injected") {
		t.Errorf("packed %+v (%v)", kit.Lists, err)
	}

	// A page can be added after the rest was made, and nothing else is made again.
	plans, drafts := p.called("plan"), p.called("draft")
	view = p.view(staff, id)
	if err := choose(true, func(cards []Dealt) []Dealt {
		for i := range cards {
			cards[i].On = cards[i].On || cards[i].Recipe == "visit"
		}
		return cards
	}); err != nil {
		t.Fatal(err)
	}
	view = p.make(staff, id)
	if len(view.Pages) != 4 || view.Pages[2].Slug != "/races" || view.Pages[3].Slug != "/our-crew" || p.called("plan") != plans || p.called("draft") != drafts+1 {
		t.Errorf("a page more: %d pages, %d drafts more", len(view.Pages), p.called("draft")-drafts)
	}
}

func TestListsOfAStrangersFile(t *testing.T) {
	file := func(item string) []byte {
		return []byte(`{"format":"tractstack-suitcase","version":1,"site":{"name":"A"},"pages":[{"key":"home","home":true,"title":"Home","slug":"x","panes":[{"key":"a","kind":"block","pane":{"name":"people-list","options":{}}}]},
		{"key":"first","title":"First","slug":"first","panes":[],"published":"nope","topic":"other","article":{"text":"Words.","picture":"picture:p9"}}],"lists":{"people":[` + item + `]}}`)
	}
	kit, err := open(file(`{"key":"sam","title":"Sam","link":"javascript:x","date":"yesterday","picture":"picture:p1"}`))
	if err != nil {
		t.Fatal(err)
	}
	if sam, page := kit.Lists.People[0], kit.Pages[1]; sam.Link != "" || sam.Date != "" || sam.Picture != "" || page.Published != "" || page.Topic != "" || page.Article.Picture != "" {
		t.Errorf("kept %+v, %+v", sam, page)
	}
	for _, bad := range []string{`{"key":"../a","title":"Sam"}`, `{"key":"a","title":""}`, `{"key":"a","title":"A"},{"key":"a","title":"B"}`} {
		if _, err := open(file(bad)); !errors.Is(err, ErrSuitcase) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	if _, err := open([]byte(strings.Replace(string(file("")), `"text":"Words."`, `"text":""`, 1))); !errors.Is(err, ErrSuitcase) {
		t.Errorf("an article with no words: %v", err)
	}
}

// A path's section may be a list with no items named, which says all of them, and one with
// nothing written has what it was found in. Neither is sent back. What is sent back is
// asked for twice, and no more.
func TestAPathsSectionIsNotSentBackForNothing(t *testing.T) {
	p := newPressTest(t)
	list := `{"id":"x","kind":"events","question":"q","job":"j","heading":"Out on Sunday","points":[],"visibleText":[],"facts":[],"pictures":[],"actions":[],"layout":"","background":"#ffffff","videoId":"","block":{"layout":"list","band":"soft","limit":3,"only":[]}}`
	p.answer["cards"] = strings.Replace(dealtCards, `{"cards":[`, `{"cards":[{"recipe":"events","deal":true,"why":"One is coming.","pages":[]},`, 1)
	p.answer["paths"] = `{"question":"What brings you here?","paths":[{"visitor":"v1","answer":"I'm (unsure)","pane":` + paneJSON("x", "The same day") + `},{"visitor":"v2","answer":"I race","pane":` + list + `}]}`
	id := p.begin(staff)
	view := p.make(staff, id)
	if len(view.Held) != 2 || p.called("paths") != 1 {
		t.Fatalf("%d sections, %d calls, %+v", len(view.Held), p.called("paths"), view.Steps["paths"])
	}
	if first := view.Held[0]; first.Answer != "I ride to work" || len(first.Points) != 1 || !strings.HasPrefix(first.Points[0], "We mend wheels") {
		t.Errorf("a section with nothing written: %+v", first.Pane)
	}
	if race := view.Held[1]; race.Kind != "events" || race.Block == nil || strings.Join(race.Block.Only, " ") != "sunday-race" {
		t.Errorf("a list with no items named: %+v %+v", race.Pane, race.Block)
	}

	p = newPressTest(t)
	p.answer["paths"] = `{"question":"","paths":[]}`
	id = p.begin(staff)
	view = p.until(staff, id, "the refusal", func(v *View) bool { return v.Status != running && v.Steps["paths"].State == failed })
	if p.called("paths") != 2 {
		t.Errorf("a reply that was sent back was asked for %d times", p.called("paths"))
	}
}
