//go:build fts5

package routes

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"golang.org/x/crypto/bcrypt"
)

type listSite struct {
	*draftsSite
	addresses int
}

func newListSite(t *testing.T) *listSite {
	t.Helper()
	site := &listSite{draftsSite: newDraftsSite(t)}
	site.setEnv("AES_KEY", strings.Repeat("0123456789abcdef", 4))
	brand := site.must(http.MethodGet, "/api/v1/config/brand/full", "", http.StatusOK).Body.Bytes()
	var config map[string]any
	if err := json.Unmarshal(brand, &config); err != nil {
		t.Fatal(err)
	}
	config["SITE_URL"], config["OGTITLE"] = "https://bikes.example", "Ada's Bikes"
	body, _ := json.Marshal(config)
	site.must(http.MethodPut, "/api/v1/config/brand", string(body), http.StatusOK)
	return site
}

// post sends a visitor's request from an address of its own.
func (s *listSite) post(path string, body map[string]any) *httptest.ResponseRecorder {
	s.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		s.Fatal(err)
	}
	s.addresses++
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(data)))
	request.RemoteAddr = fmt.Sprintf("198.51.%d.%d:1000", s.addresses/250, s.addresses%250)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	s.router.ServeHTTP(recorder, request)
	return recorder
}

func (s *listSite) join(email string, more map[string]any) {
	s.Helper()
	body := map[string]any{"firstName": "Ada", "email": email, "source": "list", "page": "home"}
	for key, value := range more {
		body[key] = value
	}
	if recorder := s.post("/api/v1/list/join", body); recorder.Code != http.StatusOK || recorder.Body.String() != `{"success":true}` {
		s.Fatalf("join %v = %d %s", body, recorder.Code, recorder.Body.String())
	}
}

func (s *listSite) preference(email string) string {
	s.Helper()
	var preference string
	if err := s.db.QueryRow(`SELECT contact_persona FROM leads WHERE email = ?`, email).Scan(&preference); err != nil {
		s.Fatalf("%s: %v", email, err)
	}
	return preference
}

func (s *listSite) leadID(email string) string {
	s.Helper()
	var id string
	if err := s.db.QueryRow(`SELECT id FROM leads WHERE email = ?`, email).Scan(&id); err != nil {
		s.Fatalf("%s: %v", email, err)
	}
	return id
}

func (s *listSite) emails(template, to string) int {
	s.Helper()
	return s.count(`SELECT COUNT(*) FROM email_outbox WHERE template_name = ? AND recipients LIKE ?`, template, "%"+to+"%")
}

func (s *listSite) lead(email, preference string) {
	s.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("codeword"), bcrypt.MinCost)
	if err != nil {
		s.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO leads (id, first_name, email, password_hash, contact_persona, encrypted_email, created_at, changed) VALUES (?, 'Ada', ?, ?, ?, '', '2026-01-01 00:00:00', '2026-01-01 00:00:00')`,
		"lead-"+email, email, string(hash), preference); err != nil {
		s.Fatal(err)
	}
}

func (s *listSite) signIn(email, codeword string, more map[string]any) *httptest.ResponseRecorder {
	s.Helper()
	body := map[string]any{"sessionId": s.visit(`{}`).SessionID, "email": email, "codeword": codeword, "isUpdate": true}
	for key, value := range more {
		body[key] = value
	}
	return s.post("/api/v1/auth/profile", body)
}

func TestJoinTheList(t *testing.T) {
	site := newListSite(t)

	for why, body := range map[string]map[string]any{
		"no name":            {"email": "a@b.example", "source": "list"},
		"no email":           {"firstName": "Ada", "source": "list"},
		"a bad email":        {"firstName": "Ada", "email": "Ada <a@b.example>", "source": "list"},
		"another source":     {"firstName": "Ada", "email": "a@b.example", "source": "profile"},
		"two lines of name":  {"firstName": "Ada\nBcc: x", "email": "a@b.example", "source": "list"},
		"a very long name":   {"firstName": strings.Repeat("a", 101), "email": "a@b.example", "source": "list"},
		"two lines of notes": {"firstName": "Ada", "email": "a@b.example", "source": "sandbox", "note": "x\ny"},
	} {
		if recorder := site.post("/api/v1/list/join", body); recorder.Code != http.StatusBadRequest {
			t.Errorf("%s = %d", why, recorder.Code)
		}
	}
	site.join("bot@b.example", map[string]any{"website": "http://spam"})
	if n := site.count(`SELECT COUNT(*) FROM leads`); n != 0 {
		t.Fatalf("%d leads after refusals and a bot", n)
	}

	visitor := site.visit(`{}`)
	site.join(" Ada@Example.org ", map[string]any{"sessionId": visitor.SessionID, "note": "not kept"})
	if site.preference("ada@example.org") != "major" || site.emails("list-welcome", "ada@example.org") != 1 {
		t.Error("a new subscriber is not on the list, or was not welcomed")
	}
	if n := site.count(`SELECT COUNT(*) FROM email_outbox WHERE data LIKE '%"Ada"%' OR data LIKE '%Ada@%'`); n != 0 {
		t.Error("the welcome email repeats the name that was typed")
	}
	if n := site.count(`SELECT COUNT(*) FROM lead_consents WHERE source = 'list' AND page = 'home' AND note = '' AND visitor_id = ?`, visitor.Fingerprint); n != 1 {
		t.Errorf("%d consent rows", n)
	}
	// Known for counting; not signed in, and not tied to the visitor row.
	if n := site.count(`SELECT COUNT(*) FROM fingerprints WHERE lead_id > ''`); n != 0 {
		t.Error("joining signed the visitor in as the lead")
	}

	// The same email again: nothing more is made or sent.
	site.join("ADA@example.org", map[string]any{"firstName": "Someone else"})
	if site.count(`SELECT COUNT(*) FROM leads WHERE first_name = 'Ada'`) != 1 || site.count(`SELECT COUNT(*) FROM leads`) != 1 || site.emails("list-welcome", "") != 1 {
		t.Error("joining twice made a second lead, renamed the first, or sent a second welcome")
	}

	// Two at once make one lead.
	var both sync.WaitGroup
	for range 2 {
		body := map[string]any{"firstName": "Bo", "email": "bo@example.org", "source": "list"}
		data, _ := json.Marshal(body)
		both.Go(func() {
			request := httptest.NewRequest(http.MethodPost, "/api/v1/list/join", strings.NewReader(string(data)))
			request.RemoteAddr = "203.0.113.9:1"
			request.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			site.router.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusOK {
				t.Errorf("one of two at once = %d %s", recorder.Code, recorder.Body.String())
			}
		})
	}
	both.Wait()
	if n := site.count(`SELECT COUNT(*) FROM leads WHERE email = 'bo@example.org'`); n != 1 {
		t.Errorf("two joins at once made %d leads", n)
	}
}

func TestJoiningKeepsWhatPeopleChose(t *testing.T) {
	site := newListSite(t)
	for _, chosen := range []string{"all", "open", "major"} {
		email := chosen + "@example.org"
		site.lead(email, chosen)
		site.join(email, nil)
		if got := site.preference(email); got != chosen {
			t.Errorf("%s became %s", chosen, got)
		}
	}
	site.lead("none@example.org", "none")
	site.join("none@example.org", nil)
	if site.preference("none@example.org") != "major" || site.emails("list-welcome", "none@example.org") != 1 {
		t.Error("someone with None who asked to join is not on the list")
	}

	// Removed by an admin: stays removed, and the list says they asked.
	site.must(http.MethodPost, "/api/v1/admin/leads/lead-all@example.org/remove", "", http.StatusOK)
	site.must(http.MethodPost, "/api/v1/admin/leads/nobody/remove", "", http.StatusNotFound)
	welcomed := site.emails("list-welcome", "all@example.org")
	site.join("all@example.org", nil)
	if site.preference("all@example.org") != "none" || site.emails("list-welcome", "all@example.org") != welcomed {
		t.Error("someone an admin removed put themselves back")
	}
	var list struct {
		Leads []struct {
			Email         string `json:"email"`
			AskedToRejoin bool   `json:"askedToRejoin"`
		} `json:"leads"`
	}
	if err := json.Unmarshal(site.must(http.MethodGet, "/api/v1/admin/leads", "", http.StatusOK).Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	for _, lead := range list.Leads {
		if lead.AskedToRejoin != (lead.Email == "all@example.org") {
			t.Errorf("%s: asked to rejoin %v", lead.Email, lead.AskedToRejoin)
		}
	}
	// Their own choice, signed in, counts.
	if recorder := site.signIn("all@example.org", "codeword", map[string]any{"saveProfile": true, "firstName": "Ada", "contactPersona": "all"}); recorder.Code != http.StatusOK || site.preference("all@example.org") != "all" {
		t.Errorf("their own choice = %d %s", recorder.Code, recorder.Body.String())
	}

	// The sandbox's request for a hand is recorded for someone already on the list.
	site.join("major@example.org", map[string]any{"source": "sandbox", "note": "urgentsii.ca"})
	site.join("new@example.org", map[string]any{"source": "sandbox", "note": "@bikes"})
	if site.preference("major@example.org") != "major" || site.preference("new@example.org") != "open" {
		t.Error("asking for a hand changed a preference, or did not set one")
	}
	if n := site.count(`SELECT COUNT(*) FROM email_outbox WHERE template_name = 'contact-message' AND data LIKE '%urgentsii.ca%'`); n != 1 {
		t.Errorf("%d emails to the admin about it", n)
	}
	if site.emails("list-welcome", "new@example.org") != 0 {
		t.Error("asking for a hand is not joining the list")
	}

	admin := site.token
	insertAdmin(t, site.db, "an-editor", "editor", false)
	site.token = signAdminToken(t, routesTestJWTSecret, "default", "an-editor", "editor", false)
	site.must(http.MethodPost, "/api/v1/admin/leads/lead-open@example.org/remove", "", http.StatusForbidden)
	site.token = admin
}

func TestLeaveTheList(t *testing.T) {
	site := newListSite(t)
	site.join("eve@example.org", nil)
	site.join("fay@example.org", nil)
	var data string
	if err := site.db.QueryRow(`SELECT data FROM email_outbox WHERE recipients LIKE '%eve@%'`).Scan(&data); err != nil {
		t.Fatal(err)
	}
	link := regexp.MustCompile(`https://bikes\.example/storykeep/profile\?leave=([A-Z0-9]+\.[\w-]+)`).FindStringSubmatch(data)
	if link == nil {
		t.Fatalf("no leave link in %s", data)
	}
	token, _ := url.QueryUnescape(link[1])
	_, mac, _ := strings.Cut(token, ".")

	// Opening it changes nothing, and it signs nobody in.
	site.send(http.MethodGet, "/api/v1/list/leave?token="+token, "", false)
	if site.preference("eve@example.org") != "major" {
		t.Error("a GET took someone off the list")
	}
	if recorder := site.send(http.MethodGet, "/api/v1/auth/profile/decode?token="+token, "", false); strings.Contains(recorder.Body.String(), "eve@") {
		t.Errorf("a leave link signs in: %s", recorder.Body.String())
	}
	for _, wrong := range []string{"", ".", token + "x", site.leadID("fay@example.org") + "." + mac, "nobody." + mac, site.leadID("fay@example.org")} {
		if recorder := site.post("/api/v1/list/leave", map[string]any{"token": wrong}); recorder.Code != http.StatusBadRequest {
			t.Errorf("token %q = %d", wrong, recorder.Code)
		}
	}
	for range 2 {
		if recorder := site.post("/api/v1/list/leave", map[string]any{"token": token}); recorder.Code != http.StatusOK {
			t.Fatalf("leaving = %d %s", recorder.Code, recorder.Body.String())
		}
	}
	if site.preference("eve@example.org") != "none" || site.preference("fay@example.org") != "major" {
		t.Error("the wrong person left, or nobody")
	}
	// Leaving is not being removed: they may come back, and are welcomed the same day.
	site.join("eve@example.org", nil)
	if site.preference("eve@example.org") != "major" || site.emails("list-welcome", "eve@") != 2 {
		t.Error("someone who left cannot join again")
	}
}

func TestProfileSavesAndSignsIn(t *testing.T) {
	site := newListSite(t)
	// Two leads from before 2.19.0, alike but for case: each signs in as itself.
	site.lead("Ada@example.org", "major")
	site.lead("ada@example.org", "major")
	for _, email := range []string{"Ada@example.org", "ada@example.org"} {
		if recorder := site.signIn(email, "codeword", nil); recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "lead-"+email) {
			t.Errorf("%s = %d %s", email, recorder.Code, recorder.Body.String())
		}
	}
	site.lead("Cy@Example.org", "major")
	if recorder := site.signIn("cy@example.org", "codeword", nil); recorder.Code != http.StatusOK {
		t.Errorf("another case = %d", recorder.Code)
	}

	// Without saveProfile an update is a sign-in and stores nothing.
	site.signIn("Cy@Example.org", "codeword", map[string]any{"firstName": "Changed", "contactPersona": "none"})
	if n := site.count(`SELECT COUNT(*) FROM leads WHERE first_name = 'Changed'`); n != 0 {
		t.Error("a sign-in changed the profile")
	}
	save := map[string]any{"saveProfile": true, "firstName": "Cyrus", "contactPersona": "none", "shortBio": "Hi"}
	if recorder := site.signIn("Cy@Example.org", "wrong", save); recorder.Code != http.StatusUnauthorized || site.preference("Cy@Example.org") != "major" {
		t.Errorf("a wrong codeword = %d", recorder.Code)
	}
	if recorder := site.signIn("Cy@Example.org", "codeword", save); recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "Cyrus") {
		t.Errorf("a save = %d %s", recorder.Code, recorder.Body.String())
	}
	save["shortBio"] = ""
	site.signIn("Cy@Example.org", "codeword", save)
	if n := site.count(`SELECT COUNT(*) FROM leads WHERE first_name = 'Cyrus' AND contact_persona = 'none' AND short_bio = ''`); n != 1 {
		t.Error("the profile was not saved, or an emptied bio was kept")
	}
	if n := site.count(`SELECT COUNT(*) FROM lead_consents WHERE lead_id = 'lead-Cy@Example.org' AND source = 'profile'`); n != 1 {
		t.Errorf("%d consent rows for one change of preference", n)
	}
	save["contactPersona"] = "anything"
	if recorder := site.signIn("Cy@Example.org", "codeword", save); recorder.Code != http.StatusBadRequest {
		t.Errorf("a preference that is none of the four = %d", recorder.Code)
	}

	bought := map[string]any{"isUpdate": false, "firstName": "Di", "contactPersona": "none", "source": "checkout"}
	if recorder := site.signIn("Di@example.org", "codeword", bought); recorder.Code != http.StatusOK || site.preference("di@example.org") != "none" {
		t.Errorf("a customer = %d", recorder.Code)
	}
	if n := site.count(`SELECT COUNT(*) FROM lead_consents WHERE source = 'checkout' AND preference = 'none'`); n != 1 {
		t.Error("the customer's consent was not recorded as from checkout")
	}
}

func TestListOnAShopWithoutEmail(t *testing.T) {
	site := newListSite(t)
	cfg, err := tenant.LoadTenantConfig("default", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !tenant.FeatureEnabled(cfg, tenant.FeatureStore) {
		t.Skip("the test site has no shop")
	}
	site.setEnv("RESEND_API_KEY", "")
	if recorder := site.post("/api/v1/list/join", map[string]any{"firstName": "Ada", "email": "a@b.example", "source": "list"}); recorder.Code != http.StatusNotFound {
		t.Errorf("a shop without email = %d", recorder.Code)
	}
	site.setEnv("ENABLE_STORE", false)
	site.join("a@b.example", nil)
	if site.preference("a@b.example") != "major" || site.count(`SELECT COUNT(*) FROM email_outbox`) != 0 {
		t.Error("a site without email did not take the subscriber, or tried to write")
	}
}
