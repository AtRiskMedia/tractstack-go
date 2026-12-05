package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

func useMultiTenant(t *testing.T, on bool) {
	t.Helper()
	previous := config.EnableMultiTenant
	config.EnableMultiTenant = on
	t.Cleanup(func() { config.EnableMultiTenant = previous })
}

// setCookieFor runs setAuthCookie on a fresh request and returns the one Set-Cookie line.
func setCookieFor(t *testing.T, tenantCtx *tenant.Context, role string) *http.Cookie {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	setAuthCookie(c, tenantCtx, role, "token-value")
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("want one cookie, got %v", w.Header().Values("Set-Cookie"))
	}
	return cookies[0]
}

func TestAuthCookieNamePerTenant(t *testing.T) {
	useMultiTenant(t, true)
	alpha := &tenant.Context{TenantID: "alpha"}
	if got := setCookieFor(t, alpha, "admin").Name; got != "admin_auth_alpha" {
		t.Errorf("admin cookie %q, want admin_auth_alpha", got)
	}
	if got := setCookieFor(t, alpha, "editor").Name; got != "editor_auth_alpha" {
		t.Errorf("editor cookie %q, want editor_auth_alpha", got)
	}
	if authCookieName("beta", "admin") == authCookieName("alpha", "admin") {
		t.Error("two tenants share a cookie name")
	}
}

func TestAuthCookieSameSiteLaxHttpOnly(t *testing.T) {
	useMultiTenant(t, false)
	cookie := setCookieFor(t, &tenant.Context{TenantID: "default"}, "admin")
	if cookie.SameSite != http.SameSiteLaxMode || !cookie.HttpOnly || cookie.Path != "/" || cookie.MaxAge != 86400 {
		t.Fatalf("cookie %+v; want SameSite=Lax, HttpOnly, Path=/, Max-Age=86400", cookie)
	}
	if cookie.Secure {
		t.Fatal("Secure set on a plain-HTTP request")
	}
	if cookie.Value != "token-value" {
		t.Fatalf("value %q", cookie.Value)
	}
}

func TestAuthCookieNoDomainSingleTenant(t *testing.T) {
	useMultiTenant(t, false)
	// A dedicated site registers its host and the fqdn; the cookie stays host-only.
	ctx := &tenant.Context{TenantID: "default", Domains: []string{"site.node.example", "node.example"}}
	if got := setCookieFor(t, ctx, "admin").Domain; got != "" {
		t.Fatalf("single-tenant Domain %q, want none", got)
	}
}

func TestAuthCookieDomainMultiTenantParent(t *testing.T) {
	useMultiTenant(t, true)
	ctx := &tenant.Context{TenantID: "alpha", Domains: []string{"alpha.node.example", "node.example"}}
	if got := setCookieFor(t, ctx, "admin").Domain; got != "node.example" {
		t.Fatalf("Domain %q, want node.example", got)
	}
	// No parent (default on a node, or "*"): host-only.
	for _, domains := range [][]string{{"*"}, {"alpha.node.example"}, nil} {
		if got := authCookieDomain(&tenant.Context{TenantID: "alpha", Domains: domains}); got != "" {
			t.Errorf("domains %q: Domain %q, want none", domains, got)
		}
	}
}

func TestAuthCookieNoDomainForPublicSuffix(t *testing.T) {
	useMultiTenant(t, true)
	// example.co.uk registers co.uk as its parent; browsers refuse Domain=co.uk.
	ctx := &tenant.Context{TenantID: "shop", Domains: []string{"example.co.uk", "co.uk"}}
	if got := authCookieDomain(ctx); got != "" {
		t.Fatalf("Domain %q, want none for a public suffix", got)
	}
}

func TestAuthCookieTokenIgnoresOtherTenant(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/auth/status", nil)
	c.Request.AddCookie(&http.Cookie{Name: "admin_auth_beta", Value: "beta-token"})
	if token, _ := authCookieToken(c, "alpha"); token != "" {
		t.Fatalf("alpha read beta's cookie: %q", token)
	}
	c.Request.AddCookie(&http.Cookie{Name: "editor_auth_alpha", Value: "alpha-editor"})
	if token, role := authCookieToken(c, "alpha"); token != "alpha-editor" || role != "editor" {
		t.Fatalf("got %q %q, want alpha's editor cookie", token, role)
	}
	c.Request.AddCookie(&http.Cookie{Name: "admin_auth_alpha", Value: "alpha-admin"})
	if token, role := authCookieToken(c, "alpha"); token != "alpha-admin" || role != "admin" {
		t.Fatalf("got %q %q, want alpha's admin cookie first", token, role)
	}
	// The old shared names are not read at all.
	c.Request.Header.Del("Cookie")
	c.Request.Header.Set("Cookie", strings.Join([]string{"admin_auth=old", "editor_auth=old"}, "; "))
	if token := extractAuthToken(c, "default"); token != "" {
		t.Fatalf("old cookie name read: %q", token)
	}
}
