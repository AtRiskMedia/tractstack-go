//go:build fts5

package routes

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// newCampaignsSite makes a whole site with the epinet every new site starts with.
func newCampaignsSite(t *testing.T) *draftsSite {
	t.Helper()
	site := newDraftsSite(t)
	if _, err := site.db.Exec(`INSERT INTO epinets (id, title, options_payload) VALUES ('e1', 'My Tract Stack', '{"promoted":true,"steps":[{"title":"Entered Site","gateType":"commitmentAction","objectType":"StoryFragment","values":["ENTERED"]},{"title":"Experienced Site","gateType":"commitmentAction","objectType":"StoryFragment","values":["PAGEVIEWED"]}]}')`); err != nil {
		t.Fatal(err)
	}
	return site
}

type visitAnswer struct {
	SessionID        string `json:"sessionId"`
	Fingerprint      string `json:"fingerprint"`
	FingerprintToken string `json:"fingerprintToken"`
	VisitID          string `json:"visitId"`
}

func (s *draftsSite) visit(body string) visitAnswer {
	s.Helper()
	recorder := s.send(http.MethodPost, "/api/v1/auth/visit", body, false)
	var visit visitAnswer
	if err := json.Unmarshal(recorder.Body.Bytes(), &visit); err != nil || recorder.Code != http.StatusOK || visit.SessionID == "" {
		s.Fatalf("visit %s = %d %s (%v)", body, recorder.Code, recorder.Body.String(), err)
	}
	return visit
}

// act sends what a visitor's browser sends for an event.
func (s *draftsSite) act(sessionID, form string) {
	s.Helper()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/state", strings.NewReader(form))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("X-TractStack-Session-ID", sessionID)
	recorder := httptest.NewRecorder()
	s.router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		s.Fatalf("state %s = %d %s", form, recorder.Code, recorder.Body.String())
	}
}

func (s *draftsSite) enter(sessionID string) {
	s.Helper()
	s.act(sessionID, "beliefId=home&beliefType=StoryFragment&beliefValue=ENTERED")
	s.act(sessionID, "beliefId=home&beliefType=StoryFragment&beliefValue=PAGEVIEWED")
}

func (s *draftsSite) count(query string, args ...any) int {
	s.Helper()
	var n int
	if err := s.db.QueryRow(query, args...).Scan(&n); err != nil {
		s.Fatal(err)
	}
	return n
}

type journey struct {
	Epinet struct {
		Status string `json:"status"`
		Nodes  []struct {
			Name     string `json:"name"`
			Visitors int    `json:"visitors"`
		} `json:"nodes"`
		Links []struct {
			Source, Target, Value int
		} `json:"links"`
	} `json:"epinet"`
	Slices []struct {
		ID      string `json:"id"`
		Options []struct {
			Value    string `json:"value"`
			Name     string `json:"name"`
			Visitors int    `json:"visitors"`
		} `json:"options"`
	} `json:"slices"`
}

// options are the choices of one group, as "name=visitors" in their order.
func (j journey) options(group string) string {
	var options []string
	for _, slice := range j.Slices {
		for _, option := range slice.Options {
			if slice.ID == group {
				options = append(options, fmt.Sprint(option.Name, "=", option.Visitors))
			}
		}
	}
	return strings.Join(options, ", ")
}

func (s *draftsSite) journey(query string, signedIn bool) (journey, string) {
	s.Helper()
	s.warm()
	recorder := s.send(http.MethodGet, "/api/v1/analytics/all?startHour=24&endHour=0"+query, "", signedIn)
	var j journey
	if err := json.Unmarshal(recorder.Body.Bytes(), &j); err != nil || recorder.Code != http.StatusOK || j.Epinet.Status != "" {
		s.Fatalf("analytics = %d %s (%v)", recorder.Code, recorder.Body.String(), err)
	}
	return j, recorder.Body.String()
}

func (j journey) visitors(name string) int {
	for _, node := range j.Epinet.Nodes {
		if node.Name == name {
			return node.Visitors
		}
	}
	return 0
}

// A campaign from beginning to end: made in StoryKeep, followed by visitors, and seen in
// the journey.
func TestCampaignsFromLinkToJourney(t *testing.T) {
	site := newCampaignsSite(t)
	if _, err := site.db.Exec(`INSERT INTO beliefs (id, title, slug, scale, custom_values) VALUES ('b1', 'Why', 'WhyHere', 'custom', '["Lighting","Editing"]')`); err != nil {
		t.Fatal(err)
	}

	// Only someone who edits the site may see or make one.
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/admin/campaigns"}, {http.MethodPost, "/api/v1/admin/campaigns"}, {http.MethodPut, "/api/v1/admin/campaigns/x"},
	} {
		if recorder := site.send(route.method, route.path, `{"name":"n","code":"n","pageSlug":"hello"}`, false); recorder.Code != http.StatusUnauthorized {
			t.Errorf("%s %s signed out = %d", route.method, route.path, recorder.Code)
		}
	}

	for why, body := range map[string]string{
		"no name":          `{"name":" ","code":"a","pageSlug":"hello"}`,
		"a long name":      `{"name":"` + strings.Repeat("n", 81) + `","code":"a","pageSlug":"hello"}`,
		"a bad code":       `{"name":"n","code":"Not This","pageSlug":"hello"}`,
		"a long code":      `{"name":"n","code":"` + strings.Repeat("a", 41) + `","pageSlug":"hello"}`,
		"no such page":     `{"name":"n","code":"a","pageSlug":"nowhere"}`,
		"no such question": `{"name":"n","code":"a","pageSlug":"hello","beliefSlug":"Nope","answer":"Lighting"}`,
		"no such answer":   `{"name":"n","code":"a","pageSlug":"hello","beliefSlug":"WhyHere","answer":"Cooking"}`,
		"half a path":      `{"name":"n","code":"a","pageSlug":"hello","beliefSlug":"WhyHere"}`,
	} {
		site.Run(why, func(t *testing.T) {
			if recorder := site.send(http.MethodPost, "/api/v1/admin/campaigns", body, true); recorder.Code != http.StatusBadRequest {
				t.Errorf("= %d %s, want 400", recorder.Code, recorder.Body.String())
			}
		})
	}
	if n := site.count(`SELECT COUNT(*) FROM campaigns`); n != 0 {
		t.Fatalf("%d campaigns after refusals only", n)
	}

	var made struct {
		Campaign struct {
			ID string `json:"id"`
		} `json:"campaign"`
	}
	answer := site.must(http.MethodPost, "/api/v1/admin/campaigns", `{"name":"Lighting video","code":"lighting-video","pageSlug":"hello","beliefSlug":"WhyHere","answer":"Lighting"}`, http.StatusCreated)
	if err := json.Unmarshal(answer.Body.Bytes(), &made); err != nil || made.Campaign.ID == "" {
		t.Fatalf("created %s, %v", answer.Body.String(), err)
	}
	id := made.Campaign.ID
	site.must(http.MethodPost, "/api/v1/admin/campaigns", `{"name":"Again","code":"lighting-video","pageSlug":"hello"}`, http.StatusBadRequest)

	link := `{"arrival":{"code":"lighting-video","referrerHost":"www.youtube.com"}}`
	byLink := site.visit(link)
	site.enter(byLink.SessionID)
	byLinkToo := site.visit(link)
	site.enter(byLinkToo.SessionID)
	site.visit(link) // a preview or a crawler: a visit, and nothing after it
	bySearch := site.visit(`{"arrival":{"referrerHost":"www.Google.com"}}`)
	site.enter(bySearch.SessionID)
	site.enter(site.visit(`{"arrival":{"referrerHost":"google.com"}}`).SessionID)
	direct := site.visit(`{}`)
	site.enter(direct.SessionID)
	for _, junk := range []string{
		`{"arrival":{"code":"no-such-link"}}`, `{"arrival":{"referrerHost":"localhost"}}`,
		`{"arrival":{"referrerHost":"<script>.com"}}`, `{"arrival":{"referrerHost":"https://a.com/private?token=1"}}`,
	} {
		site.visit(junk)
	}

	if n := site.count(`SELECT COUNT(*) FROM campaigns WHERE http_referrer = 'google.com' AND name = 'google.com'`); n != 1 {
		t.Errorf("%d rows for one referring site", n)
	}
	if n := site.count(`SELECT COUNT(*) FROM campaigns`); n != 2 {
		t.Errorf("%d campaigns; want the link and google.com only", n)
	}
	// The path is open and is not recorded as something the visitor said.
	if n := site.count(`SELECT COUNT(*) FROM heldbeliefs`); n != 0 {
		t.Errorf("%d answers stored for people who only followed a link", n)
	}

	// Someone already here follows the link: a new visit, once, however often they reload.
	again := site.visit(fmt.Sprintf(`{"sessionId":%q,"arrival":{"code":"lighting-video"}}`, direct.SessionID))
	reload := site.visit(fmt.Sprintf(`{"sessionId":%q,"arrival":{"code":"lighting-video"}}`, direct.SessionID))
	if again.Fingerprint != direct.Fingerprint || again.VisitID == direct.VisitID || reload.VisitID != again.VisitID {
		t.Errorf("direct %+v, then by the link %+v, reloaded %+v", direct, again, reload)
	}
	// Coming back from a payment page is no arrival.
	if back := site.visit(fmt.Sprintf(`{"sessionId":%q,"arrival":{"referrerHost":"checkout.example.com"}}`, bySearch.SessionID)); back.VisitID != bySearch.VisitID {
		t.Error("a referrer inside a session made a new visit")
	}

	j, _ := site.journey("&split=campaign", true)
	if j.visitors("Lighting video") != 3 || j.visitors("google.com") != 2 || j.visitors("Direct or unknown") != 0 {
		t.Errorf("journey %+v; want 3 by the link and 2 from google.com", j.Epinet.Nodes)
	}
	flows := 0
	for _, flow := range j.Epinet.Links {
		if j.Epinet.Nodes[flow.Source].Name == "Lighting video" && j.Epinet.Nodes[flow.Target].Name == "ENTERED - Home" {
			flows = flow.Value
		}
	}
	if flows != 3 {
		t.Errorf("%d flow from the campaign into the journey; want 3", flows)
	}
	if got := j.options("campaign"); got != "Lighting video=3, google.com=2" {
		t.Errorf("choices %q", got)
	}
	j, _ = site.journey("&split=campaign&campaign="+id, true)
	if j.visitors("ENTERED - Home") != 3 || j.visitors("google.com") != 0 || j.options("campaign") != "Lighting video=3, google.com=2" {
		t.Errorf("sliced by the campaign %+v, choices %+v", j.Epinet.Nodes, j.Slices)
	}
	if j, _ = site.journey("&split=campaign&campaign=direct", true); len(j.Epinet.Nodes) != 0 {
		t.Errorf("everyone came by something, yet direct shows %+v", j.Epinet.Nodes)
	}
	if j, _ = site.journey("", true); j.visitors("Lighting video") != 0 || j.visitors("ENTERED - Home") != 5 {
		t.Errorf("a journey not asked where people came from %+v", j.Epinet.Nodes)
	}

	// The list counts people, not the preview; a rename shows at once; the ending stays.
	list := site.must(http.MethodGet, "/api/v1/admin/campaigns", "", http.StatusOK).Body.String()
	if !strings.Contains(list, `"visitors":3`) || strings.Contains(list, "google.com") {
		t.Errorf("list %s", list)
	}
	site.must(http.MethodPut, "/api/v1/admin/campaigns/"+id, `{"name":"Lamps","code":"other","pageSlug":"hello","archived":true}`, http.StatusOK)
	site.must(http.MethodPut, "/api/v1/admin/campaigns/nope", `{"name":"Lamps","pageSlug":"hello"}`, http.StatusNotFound)
	if j, _ = site.journey("&split=campaign", true); j.visitors("Lamps") != 3 {
		t.Errorf("after a rename %+v", j.Epinet.Nodes)
	}
	if n := site.count(`SELECT COUNT(*) FROM campaign_links WHERE code = 'lighting-video' AND archived = 1 AND belief_slug = ''`); n != 1 {
		t.Error("the update did not keep the link's ending, archive it and close its path")
	}
}

// On a site whose charts are public, campaign names are still only for its editors.
func TestPublicChartsNeverNameCampaigns(t *testing.T) {
	previous := config.ExposeAnalytics
	config.ExposeAnalytics = true
	t.Cleanup(func() { config.ExposeAnalytics = previous })
	site := newCampaignsSite(t)
	site.must(http.MethodPost, "/api/v1/admin/campaigns", `{"name":"Pitch to Acme","code":"acme","pageSlug":"hello"}`, http.StatusCreated)
	site.enter(site.visit(`{"arrival":{"code":"acme"}}`).SessionID)

	if _, body := site.journey("&split=campaign", true); !strings.Contains(body, "Pitch to Acme") {
		t.Fatalf("signed in, the campaign is missing: %s", body)
	}
	if j, body := site.journey("&split=campaign&campaign=direct", false); strings.Contains(body, "Acme") || len(j.Slices) != 0 || j.visitors("ENTERED - Home") != 1 {
		t.Errorf("signed out: %s", body)
	}
}
