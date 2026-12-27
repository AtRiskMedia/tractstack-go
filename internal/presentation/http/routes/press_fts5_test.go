//go:build fts5

package routes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// relay sends a request as the sandbox's relay does, for a visitor.
func (s *draftsSite) relay(method, path, body, secret, visitor string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if secret != "" {
		request.Header.Set("Authorization", "Bearer "+secret)
	}
	if visitor != "" {
		request.Header.Set("X-Sandbox-Visitor", visitor)
	}
	recorder := httptest.NewRecorder()
	s.router.ServeHTTP(recorder, request)
	return recorder
}

func TestWhoMayMakeADraft(t *testing.T) {
	site := newDraftsSite(t)
	secret, multi := config.SandboxSecret, config.EnableMultiTenant
	t.Cleanup(func() { config.SandboxSecret, config.EnableMultiTenant = secret, multi })
	config.SandboxSecret, config.EnableMultiTenant = "a-long-shared-secret", false
	ann, bo := strings.Repeat("a", 24), strings.Repeat("b", 24)

	for name, got := range map[string]int{
		"nobody":                 site.relay("GET", "/api/v1/builds/current", "", "", "").Code,
		"a visitor's own header": site.relay("GET", "/api/v1/builds/current", "", "", ann).Code,
		"a wrong secret":         site.relay("GET", "/api/v1/builds/current", "", "wrong", ann).Code,
		"the relay for nobody":   site.relay("GET", "/api/v1/builds/current", "", "a-long-shared-secret", "").Code,
		"the sandbox's days":     site.relay("GET", "/api/v1/sandbox/days", "", "a-long-shared-secret", ann).Code,
		"a draft from a visitor": site.relay("POST", "/api/v1/suitcases", "{}", "a-long-shared-secret", ann).Code,
	} {
		if got != http.StatusUnauthorized {
			t.Errorf("%s: %d", name, got)
		}
	}
	site.must("GET", "/api/v1/builds/current", "", http.StatusOK)
	site.must("GET", "/api/v1/sandbox/days", "", http.StatusOK)
	site.must("POST", "/api/v1/suitcases", `{"format":"x"}`, http.StatusBadRequest)

	if _, err := site.db.Exec(`INSERT INTO page_builds (id, owner, address, status, source, site, created_at, updated_at) SELECT 'b1', 'main-admin', '', 'ready', '{"kind":"words"}', '{}', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP`); err != nil {
		t.Fatal(err)
	}
	site.must("GET", "/api/v1/builds/b1", "", http.StatusOK)
	for _, asked := range [][3]string{
		{"GET", "", ""}, {"DELETE", "", ""}, {"PUT", "/understanding", "{}"}, {"POST", "/retry", "{}"}, {"POST", "/saved", "{}"},
		{"POST", "/panes/00-a/draft", `{"user":"u"}`}, {"PUT", "/panes/00-a", `{"kind":"creative","pane":{}}`}, {"POST", "/change", `{"user":"u"}`},
		{"GET", "/pictures/p1", ""}, {"POST", "/pictures/full", ""}, {"GET", "/suitcase", ""},
	} {
		if got := site.relay(asked[0], "/api/v1/builds/b1"+asked[1], asked[2], "a-long-shared-secret", bo); got.Code != http.StatusNotFound {
			t.Errorf("a sandbox visitor asks %s %s of an admin's draft: %d %s", asked[0], asked[1], got.Code, got.Body)
		}
	}
	if got := site.relay("POST", "/api/v1/sandbox/said", `{"step":"arrived"}`, "a-long-shared-secret", ann); got.Code != http.StatusOK {
		t.Errorf("arrived: %d", got.Code)
	}
	if got := site.relay("POST", "/api/v1/sandbox/said", `{"step":"cost"}`, "a-long-shared-secret", ann); got.Code != http.StatusBadRequest {
		t.Errorf("a made-up step: %d", got.Code)
	}
	if n := site.count(`SELECT number FROM sandbox_days WHERE step = 'arrived'`); n != 1 {
		t.Errorf("%d arrived", n)
	}
	config.EnableMultiTenant = true
	if got := site.relay("GET", "/api/v1/builds/current", "", "a-long-shared-secret", ann); got.Code != http.StatusUnauthorized {
		t.Errorf("a sandbox on a many-site install: %d", got.Code)
	}
}
