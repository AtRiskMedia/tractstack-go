package middleware

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

// corsRouter builds CORSMiddleware over a temporary backend whose tenants.json is
// registry, with multi-tenant mode as given.
func corsRouter(t *testing.T, multiTenant bool, registry string) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	previous := pkgconfig.BackendPath
	pkgconfig.BackendPath = t.TempDir()
	t.Cleanup(func() { pkgconfig.BackendPath = previous })
	previousMultiTenant := pkgconfig.EnableMultiTenant
	pkgconfig.EnableMultiTenant = multiTenant
	t.Cleanup(func() { pkgconfig.EnableMultiTenant = previousMultiTenant })

	path := filepath.Join(pkgconfig.BackendPath, "config", "t8k", "tenants.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(registry), 0o600); err != nil {
		t.Fatal(err)
	}
	manager, err := tenant.NewManager(testsupport.QuietLogger(t))
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.Use(CORSMiddleware(manager))
	router.GET("/api/v1/config/brand", func(c *gin.Context) { c.Status(http.StatusOK) })
	return router
}

// corsAnswer sends a preflight and a GET from origin to host and returns both statuses
// and the GET's Access-Control-Allow-Origin.
func corsAnswer(router *gin.Engine, host, origin string) (preflight, get int, allowOrigin string) {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodOptions, "/api/v1/config/brand", nil)
	req.Host = host
	req.Header.Set("Origin", origin)
	req.Header.Set("Access-Control-Request-Method", http.MethodGet)
	req.Header.Set("Access-Control-Request-Headers", "x-tenant-id")
	router.ServeHTTP(w, req)
	preflight = w.Code

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/config/brand", nil)
	req.Host = host
	req.Header.Set("Origin", origin)
	router.ServeHTTP(w, req)
	return preflight, w.Code, w.Header().Get("Access-Control-Allow-Origin")
}

const wildcardDefault = `{"tenants":{"default":{"tenantId":"default","domains":["*"],"status":"active"}}}`

func TestCORSRejectsLookalikeLocalhost(t *testing.T) {
	router := corsRouter(t, false, wildcardDefault)
	for _, origin := range []string{"http://localhost.example.com", "http://127.0.0.1.evil.example", "null", "https://evil.example"} {
		preflight, get, _ := corsAnswer(router, "localhost:8080", origin)
		if preflight != http.StatusForbidden || get != http.StatusForbidden {
			t.Errorf("%s: preflight %d, GET %d; want 403 and 403", origin, preflight, get)
		}
	}
}

func TestCORSAllowsLoopbackDev(t *testing.T) {
	router := corsRouter(t, false, wildcardDefault)
	preflight, get, allow := corsAnswer(router, "localhost:8080", "http://localhost:4321")
	if preflight != http.StatusNoContent || get != http.StatusOK || allow != "http://localhost:4321" {
		t.Fatalf("dev site: preflight %d, GET %d, allow-origin %q; want 204, 200, the origin", preflight, get, allow)
	}
	// The same loopback origin to a production API host is refused.
	if preflight, get, _ := corsAnswer(router, "site.example:8443", "http://localhost:4321"); preflight != http.StatusForbidden || get != http.StatusForbidden {
		t.Fatalf("loopback to a production host: preflight %d, GET %d; want 403 and 403", preflight, get)
	}
}

func TestCORSAllowsRegisteredTenantDomain(t *testing.T) {
	router := corsRouter(t, true, `{"tenants":{
		"default":{"tenantId":"default","domains":[],"status":"inactive"},
		"alpha":{"tenantId":"alpha","domains":["alpha.node.example","node.example"],"status":"active"},
		"beta":{"tenantId":"beta","domains":["beta.node.example","node.example"],"status":"active"}}}`)
	for _, origin := range []string{"https://alpha.node.example", "https://beta.node.example", "https://node.example"} {
		preflight, get, allow := corsAnswer(router, "node.example:8443", origin)
		if preflight != http.StatusNoContent || get != http.StatusOK || allow != origin {
			t.Errorf("%s: preflight %d, GET %d, allow-origin %q; want 204, 200, the origin", origin, preflight, get, allow)
		}
	}
	for _, origin := range []string{"https://gamma.node.example", "https://evil.example"} {
		preflight, get, _ := corsAnswer(router, "node.example:8443", origin)
		if preflight != http.StatusForbidden || get != http.StatusForbidden {
			t.Errorf("%s: preflight %d, GET %d; want 403 and 403", origin, preflight, get)
		}
	}
}
