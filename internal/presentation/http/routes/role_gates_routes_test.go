package routes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// TestRoleGateWiring checks, on the real route table of a single-tenant install, which
// of the three roles each route admits: the routes that bind the site to a Google
// account or a push address and the two leads exports are for admins; everything an
// editor works with stays open to editors, Extend's source and rebuild included. A
// route's handler may fail here for want of its service (statusHandlerPanicked or its
// own error); what matters is whether the role gate answered 403.
func TestRoleGateWiring(t *testing.T) {
	previous := config.EnableMultiTenant
	config.EnableMultiTenant = false
	t.Cleanup(func() { config.EnableMultiTenant = previous })

	site := newRoutesTestSite(t, allConnectedEnv())
	insertAdmin(t, site.admins, "plain-admin", "admin", false)
	insertAdmin(t, site.admins, "an-editor", "editor", false)
	tokens := map[string]string{
		"main admin": site.token,
		"admin":      signAdminToken(t, routesTestJWTSecret, "default", "plain-admin", "admin", false),
		"editor":     signAdminToken(t, routesTestJWTSecret, "default", "an-editor", "editor", false),
	}

	adminOnly := []string{
		"POST /api/v1/google/oauth/start",
		"POST /api/v1/google/oauth/disconnect",
		"POST /api/v1/youtube/websub/subscribe",
		"GET /api/v1/admin/leads",
		"GET /api/v1/admin/leads/download",
		"GET /api/v1/config/export",
		"PUT /api/v1/config/advanced",
		"GET /api/v1/config/host",
	}
	editorToo := []string{
		"GET /api/v1/admin/pulse",
		"GET /api/v1/admin/db/stats",
		"GET /api/v1/admin/orphan-analysis",
		"GET /api/v1/extend/assets/tree",
		"GET /api/v1/extend/custom-css",
		"GET /api/v1/extend/source/tree",
		"PUT /api/v1/extend/source/file",
		"POST /api/v1/extend/rebuild",
		"GET /api/v1/extend/history/source",
		"GET /api/v1/extend/history/site",
		"GET /api/v1/extend/history/assets",
		"POST /api/v1/emails/templates/system/admin-password-reset",
		"POST /api/v1/emails/templates/bookings/booking-confirmed",
		"GET /api/v1/emails/templates",
		"GET /api/v1/youtube/settings",
		"PUT /api/v1/auth/me",
	}

	registered := map[string]bool{}
	for _, info := range site.router.Routes() {
		registered[info.Method+" "+info.Path] = true
	}
	send := func(route, token string) *httptest.ResponseRecorder {
		method, path, _ := strings.Cut(route, " ")
		// An invalid body: a route that gets past its gate is refused by its handler
		// before it writes anything.
		request := httptest.NewRequest(method, path, strings.NewReader("not json"))
		request.Header.Set("Content-Type", "application/json")
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		recorder := httptest.NewRecorder()
		site.router.ServeHTTP(recorder, request)
		return recorder
	}
	check := func(route string, admits map[string]bool) {
		pattern := route
		if strings.Contains(route, "/emails/templates/") {
			pattern = "POST /api/v1/emails/templates/:category/:template"
		}
		if !registered[pattern] {
			t.Errorf("%s is not a registered route", route)
			return
		}
		if recorder := send(route, ""); recorder.Code != http.StatusUnauthorized {
			t.Errorf("%s signed out: status %d; want 401", route, recorder.Code)
		}
		for role, token := range tokens {
			recorder := send(route, token)
			if recorder.Code == http.StatusUnauthorized {
				t.Errorf("%s as %s: status 401; the login was not accepted", route, role)
				continue
			}
			refused := recorder.Code == http.StatusForbidden
			if refused == admits[role] {
				t.Errorf("%s as %s: status %d %s; admitted=%t, want %t", route, role, recorder.Code, recorder.Body.String(), !refused, admits[role])
			}
		}
	}
	for _, route := range adminOnly {
		check(route, map[string]bool{"main admin": true, "admin": true, "editor": false})
	}
	for _, route := range editorToo {
		check(route, map[string]bool{"main admin": true, "admin": true, "editor": true})
	}

	if registered["GET /api/v1/google/oauth/status"] {
		t.Error("GET /api/v1/google/oauth/status is registered; nothing calls it")
	}
}
