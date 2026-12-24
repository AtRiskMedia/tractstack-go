package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	"github.com/gin-gonic/gin"
)

func TestOriginAllowed(t *testing.T) {
	// A shared node tenant: its site and the node's own domain (infrastructure parent).
	alpha := ownDomains([]string{"alpha.node.example", "node.example"})
	cases := []struct {
		name      string
		origin    string
		host      string
		isDefault bool
		tls       bool
		own       []string
		want      bool
	}{
		{"lookalike localhost", "http://localhost.example.com", "localhost:8080", true, false, nil, false},
		{"lookalike 127.0.0.1", "http://127.0.0.1.evil.example", "localhost:8080", true, false, nil, false},
		{"null origin", "null", "localhost:8080", true, false, nil, false},
		{"unparsable", "http://%zz", "localhost:8080", true, false, nil, false},
		{"other scheme", "file://localhost", "localhost:8080", true, false, nil, false},
		{"origin with a path", "http://localhost:4321/x", "localhost:8080", true, false, nil, false},
		{"loopback to loopback", "http://localhost:4321", "localhost:8080", true, false, nil, true},
		{"loopback ipv4 to loopback", "http://127.0.0.1:4321", "127.0.0.1:8080", true, false, nil, true},
		{"loopback ipv6 to loopback", "http://[::1]:4321", "[::1]:8080", true, false, nil, true},
		{"loopback to a non-loopback host", "http://localhost:4321", "site.example:8443", true, true, nil, false},
		{"single-tenant same hostname, other port", "https://site.example", "site.example:8443", true, true, nil, true},
		{"single-tenant other hostname", "https://evil.example", "site.example:8443", true, true, nil, false},
		{"star is not any", "https://evil.example", "site.example:8443", true, true, ownDomains([]string{"*"}), false},
		{"default on a node: node's own hostname", "https://node.example", "node.example:8443", true, true, nil, true},
		{"API's own origin", "https://node.example:8443", "node.example:8443", false, true, nil, true},
		{"multi-tenant own domain", "https://alpha.node.example", "node.example:8443", false, true, alpha, true},
		{"multi-tenant own domain, any case", "https://Alpha.Node.Example", "node.example:8443", false, true, alpha, true},
		{"multi-tenant sibling", "https://beta.node.example", "node.example:8443", false, true, alpha, false},
		{"non-default tenant: node's hostname", "https://node.example", "node.example:8443", false, true, alpha, false},
		{"infrastructure parent", "https://node.example", "other.example:8443", false, true, alpha, false},
		{"http refused when Go serves TLS", "http://alpha.node.example", "node.example:8443", false, true, alpha, false},
		{"http allowed when Go serves plain HTTP", "http://alpha.node.example", "node.example:8080", false, false, alpha, true},
		{"entry with scheme and port", "https://shop.example", "api.example:8443", false, true, ownDomains([]string{"https://shop.example:443"}), true},
	}
	for _, tc := range cases {
		if got := originAllowed(tc.origin, tc.host, tc.isDefault, tc.tls, tc.own); got != tc.want {
			t.Errorf("%s: originAllowed(%q, %q) = %v, want %v", tc.name, tc.origin, tc.host, got, tc.want)
		}
	}
}

func TestOwnDomainsDropsWildcardAndParent(t *testing.T) {
	got := ownDomains([]string{"*", "alpha.node.example", "node.example", "http://localhost:4321", ""})
	want := []string{"alpha.node.example", "localhost"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("ownDomains = %q, want %q", got, want)
	}
}

// originRouter is a bare engine: a stub sets the resolved tenant, then the middleware.
func originRouter(t *testing.T, ctx *tenant.Context) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("tenant", ctx) })
	router.Use(TenantOriginMiddleware(testsupport.QuietLogger(t)))
	router.Any("/api/v1/thing", func(c *gin.Context) { c.Status(http.StatusOK) })
	return router
}

func serveOrigin(router *gin.Engine, method, host, origin, tenantHeader string) int {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, "/api/v1/thing", nil)
	req.Host = host
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if tenantHeader != "" {
		req.Header.Set("X-Tenant-ID", tenantHeader)
	}
	router.ServeHTTP(w, req)
	return w.Code
}

func TestTenantOriginMiddlewareRefusesSibling(t *testing.T) {
	// The tenant comes from the resolved context, never from the header.
	victim := &tenant.Context{TenantID: "beta", Domains: []string{"beta.node.example", "node.example"}}
	router := originRouter(t, victim)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if code := serveOrigin(router, method, "node.example:8443", "https://alpha.node.example", "beta"); code != http.StatusForbidden {
			t.Errorf("%s from sibling alpha: status %d, want 403", method, code)
		}
		// The node's own hostname is default's site, not beta's.
		if code := serveOrigin(router, method, "node.example:8443", "https://node.example", "beta"); code != http.StatusForbidden {
			t.Errorf("%s from the node's own hostname: status %d, want 403", method, code)
		}
		if code := serveOrigin(router, method, "node.example:8443", "https://beta.node.example", "alpha"); code != http.StatusOK {
			t.Errorf("%s from beta's own site: status %d, want 200", method, code)
		}
	}
}

func TestTenantOriginMiddlewareAllowsNoOrigin(t *testing.T) {
	router := originRouter(t, &tenant.Context{TenantID: "default", Domains: []string{"*"}})
	if code := serveOrigin(router, http.MethodPost, "site.example:8443", "", ""); code != http.StatusOK {
		t.Fatalf("no Origin: status %d, want 200", code)
	}
	if code := serveOrigin(router, http.MethodGet, "site.example:8443", "https://evil.example", ""); code != http.StatusForbidden {
		t.Fatalf("foreign Origin with * domains: status %d, want 403", code)
	}
}
