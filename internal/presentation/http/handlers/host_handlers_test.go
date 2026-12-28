package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// aHostOfSites stands in for a site's host: it says how the site stands, and where to pay.
type aHostOfSites struct {
	*httptest.Server
	mu    sync.Mutex
	asked []string
}

const theHostsAnswer = `{"plan":"Gold","left":40,"pointsAWeek":900,"newOn":"2026-12-28T05:00:00Z","toBegin":300,` +
	`"notice":"12 days left on Gold.","contact":"host@example.com","offers":[{"id":"gold-plan","label":"Get Gold"},{"id":"more","label":"More points"}]}`

func newHostOfSites(t *testing.T) *aHostOfSites {
	t.Helper()
	host := &aHostOfSites{}
	host.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ What string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		host.mu.Lock()
		host.asked = append(host.asked, strings.TrimSpace(r.Method+" "+r.URL.Path+" "+body.What+" as "+r.Header.Get("X-Tenant-ID")+" with "+r.Header.Get("X-Provisioning-Secret")))
		host.mu.Unlock()
		switch r.URL.Path {
		case "/api/local/ai/state":
			_, _ = w.Write([]byte(theHostsAnswer))
		case "/api/local/buy":
			_ = json.NewEncoder(w).Encode(map[string]string{"url": "https://pay.example/" + body.What})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(host.Close)
	return host
}

func (h *aHostOfSites) calls() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string{}, h.asked...)
}

func hostedTestSite(t *testing.T, endpoint string) *featuresTestSite {
	t.Helper()
	secret := config.ProvisioningSecret
	config.ProvisioningSecret = handlerTestSecret
	t.Cleanup(func() { config.ProvisioningSecret = secret })
	env := devLikeEnv()
	if endpoint != "" {
		env["TRACTSTACK_SAAS_ENDPOINT"] = endpoint
	}
	return newFeaturesTestSite(t, env, devLikeBrand())
}

func (s *featuresTestSite) getJSON(path string) (int, map[string]any) {
	s.t.Helper()
	recorder := s.do(http.MethodGet, path, "")
	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		s.t.Fatalf("%s: %v: %s", path, err, recorder.Body.String())
	}
	return recorder.Code, body
}

// What a hosted site shows of its plan and its points is what its host says, as it says
// it. The server has no word of its own for any of it, and keeps none of it.
func TestWhatTheHostSaysIsPassedOn(t *testing.T) {
	host := newHostOfSites(t)
	site := hostedTestSite(t, host.URL+"/api/local")
	before := string(site.envBytes())

	code, state := site.getJSON("/config/host")
	var want map[string]any
	if err := json.Unmarshal([]byte(theHostsAnswer), &want); err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(state)
	wanted, _ := json.Marshal(want)
	if code != http.StatusOK || string(got) != string(wanted) {
		t.Errorf("GET /config/host = %d\n%s\nwant\n%s", code, got, wanted)
	}
	if asked := host.calls(); len(asked) != 1 || asked[0] != "GET /api/local/ai/state  as default with "+handlerTestSecret {
		t.Errorf("the host was asked: %v", asked)
	}
	if after := string(site.envBytes()); after != before {
		t.Errorf("asking the host changed the site's settings:\n%s", after)
	}

	// StoryKeep is told that there is a host; a visitor's page is told nothing of it.
	if _, full := site.getJSON("/config/brand/full"); full["HAS_HOST"] != true {
		t.Errorf("/config/brand/full: HAS_HOST %v", full["HAS_HOST"])
	}
	_, public := site.getJSON("/config/brand")
	for _, name := range []string{"HAS_HOST", "SITE_OFFLINE", "HOSTED_PLAN", "HOSTED_ENDS_ON"} {
		if _, named := public[name]; named {
			t.Errorf("/config/brand names %s", name)
		}
	}
	_, advanced := site.getJSON("/config/advanced")
	data := advanced["data"].(map[string]any)
	if data["hosted"] != true {
		t.Errorf("/config/advanced: hosted %v", data["hosted"])
	}
	for _, name := range []string{"points", "hostedPlan"} {
		if _, named := data[name]; named {
			t.Errorf("/config/advanced still names %s", name)
		}
	}
	// None of those three asked the host.
	if asked := host.calls(); len(asked) != 1 {
		t.Errorf("a page asked the host: %v", asked)
	}
}

// Buying sends the host its own word back. Which words there are is the host's to say.
func TestBuyingSendsTheHostsWordBack(t *testing.T) {
	host := newHostOfSites(t)
	site := hostedTestSite(t, host.URL+"/api/local")
	buy := func(what string) (int, string) {
		recorder := site.do(http.MethodPost, "/config/buy", `{"what":"`+what+`"}`)
		var body struct{ URL, Error string }
		_ = json.Unmarshal(recorder.Body.Bytes(), &body)
		return recorder.Code, body.URL + body.Error
	}
	if code, url := buy("gold-plan"); code != http.StatusOK || url != "https://pay.example/gold-plan" {
		t.Errorf("an offer this server never heard of: %d %q", code, url)
	}
	for _, what := range []string{"", "Gold Plan", "a/b", strings.Repeat("a", 33), "x\\\"y"} {
		if code, _ := buy(what); code != http.StatusBadRequest {
			t.Errorf("%q = %d, want 400", what, code)
		}
	}
	site.principal = nonMainAdmin
	if code, _ := buy("gold-plan"); code != http.StatusForbidden {
		t.Errorf("an admin who is not the main one buys: %d", code)
	}
	if asked := host.calls(); len(asked) != 1 || asked[0] != "POST /api/local/buy gold-plan as default with "+handlerTestSecret {
		t.Errorf("the host was asked: %v", asked)
	}
}

// A host that is away is said to be away, at once for every other page.
func TestAHostThatDoesNotAnswer(t *testing.T) {
	host := newHostOfSites(t)
	site := hostedTestSite(t, host.URL+"/api/local")
	host.Close()
	code, body := site.getJSON("/config/host")
	if code != http.StatusServiceUnavailable || body["error"] != "Your host does not answer just now." {
		t.Errorf("GET /config/host = %d %v", code, body)
	}
	if recorder := site.do(http.MethodPost, "/config/buy", `{"what":"more"}`); recorder.Code != http.StatusServiceUnavailable || !strings.Contains(recorder.Body.String(), "The payment page does not open just now.") {
		t.Errorf("buying = %d %s", recorder.Code, recorder.Body.String())
	}
	started := time.Now()
	for _, path := range []string{"/config/brand", "/config/brand/full", "/config/advanced"} {
		if code, _ := site.getJSON(path); code != http.StatusOK {
			t.Errorf("%s = %d while the host is away", path, code)
		}
	}
	if took := time.Since(started); took > time.Second {
		t.Errorf("the pages waited %s for a host that is away", took)
	}
}

// A site no host set up has none: no flag, nothing to ask, nothing to buy.
func TestASiteWithoutAHost(t *testing.T) {
	site := hostedTestSite(t, "")
	if code, body := site.getJSON("/config/host"); code != http.StatusNotFound || body["error"] != "This site has no host." {
		t.Errorf("GET /config/host = %d %v", code, body)
	}
	if recorder := site.do(http.MethodPost, "/config/buy", `{"what":"more"}`); recorder.Code != http.StatusNotFound {
		t.Errorf("buying = %d", recorder.Code)
	}
	if _, full := site.getJSON("/config/brand/full"); full["HAS_HOST"] != nil {
		t.Errorf("HAS_HOST %v", full["HAS_HOST"])
	}
	if _, advanced := site.getJSON("/config/advanced"); advanced["data"].(map[string]any)["hosted"] != nil {
		t.Error("/config/advanced says hosted")
	}

	// The same with a host's address in its file, on an install that has no secret: a copy.
	host := newHostOfSites(t)
	copied := hostedTestSite(t, host.URL+"/api/local")
	config.ProvisioningSecret = ""
	if code, _ := copied.getJSON("/config/host"); code != http.StatusNotFound {
		t.Errorf("a copy asks: %d", code)
	}
	if asked := host.calls(); len(asked) != 0 {
		t.Errorf("a copy asked the host: %v", asked)
	}
}

// No save from StoryKeep changes where the site's secret is sent.
func TestNoSaveChangesTheHost(t *testing.T) {
	host := newHostOfSites(t)
	site := hostedTestSite(t, host.URL+"/api/local")
	if code := site.putAdvanced(map[string]any{"TRACTSTACK_SAAS_ENDPOINT": "http://elsewhere.example/api", "STAGING_MODE": true}); code != http.StatusOK {
		t.Fatalf("the save = %d", code)
	}
	env := site.readJSON("env.json")
	if env["TRACTSTACK_SAAS_ENDPOINT"] != host.URL+"/api/local" || env["STAGING_MODE"] != true {
		t.Errorf("after the save: %v, staging mode %v", env["TRACTSTACK_SAAS_ENDPOINT"], env["STAGING_MODE"])
	}
	if code, _ := site.getJSON("/config/host"); code != http.StatusOK {
		t.Errorf("GET /config/host after the save = %d", code)
	}
}
