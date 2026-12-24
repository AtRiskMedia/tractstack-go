package routes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

var previewRoutes = []string{
	"POST /api/v1/fragments/preview",
	"POST /api/v1/fragments/ast-preview",
	"POST /api/v1/fragments/ast-check",
}

// sendPreview sends a JSON request to a route with the given cookie or Authorization
// header (either may be empty).
func (s *routesTestSite) sendPreview(route, cookie, authorization string) *httptest.ResponseRecorder {
	s.t.Helper()
	method, path, _ := strings.Cut(route, " ")
	path = routeParamPattern.ReplaceAllString(path, "x")
	request := httptest.NewRequest(method, path, strings.NewReader("{}"))
	request.Header.Set("Content-Type", "application/json")
	if cookie != "" {
		request.AddCookie(&http.Cookie{Name: loginCookieName("default"), Value: cookie})
	}
	if authorization != "" {
		request.Header.Set("Authorization", authorization)
	}
	recorder := httptest.NewRecorder()
	s.router.ServeHTTP(recorder, request)
	return recorder
}

func TestPreviewRoutesRefuseSignedOut(t *testing.T) {
	site := newRoutesTestSite(t, allConnectedEnv())
	for _, route := range previewRoutes {
		if got := site.sendPreview(route, "", "").Code; got != http.StatusUnauthorized {
			t.Errorf("%s signed out: status %d, want 401", route, got)
		}
	}
}

// TestPreviewRoutesAcceptSession sends the admin token as StoryKeep does: the session
// cookie, since the preview routes take a Bearer header only as the sandbox secret.
func TestPreviewRoutesAcceptSession(t *testing.T) {
	site := newRoutesTestSite(t, allConnectedEnv())
	for _, route := range previewRoutes {
		if got := site.sendPreview(route, site.token, "").Code; got == http.StatusUnauthorized {
			t.Errorf("%s with an admin session: status 401", route)
		}
	}
}

func TestPreviewRoutesAcceptSandboxSecret(t *testing.T) {
	previous := config.SandboxSecret
	config.SandboxSecret = "sandbox-test-secret"
	t.Cleanup(func() { config.SandboxSecret = previous })

	site := newRoutesTestSite(t, allConnectedEnv())
	for _, route := range previewRoutes {
		if got := site.sendPreview(route, "", "Bearer sandbox-test-secret").Code; got == http.StatusUnauthorized {
			t.Errorf("%s with the sandbox secret: status 401", route)
		}
		if got := site.sendPreview(route, "", "Bearer wrong-secret").Code; got != http.StatusUnauthorized {
			t.Errorf("%s with a wrong secret: status %d, want 401", route, got)
		}
	}
}

// TestSandboxSecretRefusedMultiTenant: the secret is one per server, so on a
// multi-tenant server it opens no tenant's AI or preview route.
func TestSandboxSecretRefusedMultiTenant(t *testing.T) {
	previous := config.SandboxSecret
	config.SandboxSecret = "sandbox-test-secret"
	t.Cleanup(func() { config.SandboxSecret = previous })

	site := newSysOpTestSite(t, true, "alpha")
	for _, route := range append([]string{"POST /api/v1/llm/generate"}, previewRoutes...) {
		method, path, _ := strings.Cut(route, " ")
		request := httptest.NewRequest(method, path, strings.NewReader("{}"))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-Tenant-ID", "alpha")
		request.Header.Set("Authorization", "Bearer sandbox-test-secret")
		recorder := httptest.NewRecorder()
		site.router.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusUnauthorized {
			t.Errorf("%s with the sandbox secret on a multi-tenant server: status %d, want 401", route, recorder.Code)
		}
	}
}

func TestPaneRoutesStayPublic(t *testing.T) {
	site := newRoutesTestSite(t, allConnectedEnv())
	for _, route := range []string{
		"GET /api/v1/fragments/panes/:id",
		"GET /api/v1/fragments/panes/:id/static",
		"POST /api/v1/fragments/panes",
	} {
		if got := site.request(route, true).Code; got == http.StatusUnauthorized {
			t.Errorf("%s signed out: status 401", route)
		}
	}
}
