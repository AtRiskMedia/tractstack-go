package routes

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/container"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/handlers"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

// newFullRouter builds the whole router the way the server does, on an empty backend
// folder with the default-only registry a fresh install gets. No database is opened.
func newFullRouter(t *testing.T) *gin.Engine {
	t.Helper()
	return newFullRouterWith(t, nil)
}

// newFullRouterWith is newFullRouter with a hook that runs after the tenant manager
// exists and before the routes are registered, so a test can add tenants and the
// container fields its routes use. The manager gets the logger: opening a tenant
// database logs through it.
func newFullRouterWith(t *testing.T, extend func(*container.Container)) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)

	previous := config.BackendPath
	config.BackendPath = t.TempDir()
	t.Cleanup(func() { config.BackendPath = previous })

	if _, err := tenant.EnsureTenantRegistry(); err != nil {
		t.Fatal(err)
	}
	loggerConfig := logging.DefaultLoggerConfig()
	loggerConfig.OutputToFile = false
	loggerConfig.OutputToConsole = false
	logger, err := logging.NewChanneledLogger(loggerConfig)
	if err != nil {
		t.Fatal(err)
	}
	tm, err := tenant.NewManager(logger)
	if err != nil {
		t.Fatal(err)
	}
	appContainer := &container.Container{TenantManager: tm, Logger: logger}
	if extend != nil {
		extend(appContainer)
	}
	return SetupRoutes(appContainer, context.Background())
}

func TestBodyCapTableMatchesRoutes(t *testing.T) {
	registered := map[string]bool{}
	for _, route := range newFullRouter(t).Routes() {
		registered[route.Method+" "+route.Path] = true
	}
	for key, limit := range bodyCaps {
		if !registered[key] {
			t.Errorf("body cap %q names no registered route; it would fall back to the default", key)
		}
		if limit.Max <= defaultBodyCap {
			t.Errorf("body cap %q (%d bytes) is not above the default", key, limit.Max)
		}
	}
}

func TestAuthVisitOver1MiBReturns413(t *testing.T) {
	router := newFullRouter(t)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/visit", bytes.NewReader(make([]byte, 5<<20)))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("5 MiB POST to /auth/visit: status %d, body %q; want 413", w.Code, w.Body.String())
	}
}

func TestRaisedRouteAcceptsTwoMiB(t *testing.T) {
	router := newFullRouter(t)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/nodes/panes/bulk", bytes.NewReader(make([]byte, 2<<20)))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code == http.StatusRequestEntityTooLarge {
		t.Fatalf("2 MiB POST to /nodes/panes/bulk got 413; its cap is %d bytes", bodyCaps["POST /api/v1/nodes/panes/bulk"].Max)
	}
}

func TestClientIPIgnoresForwardedFor(t *testing.T) {
	router := newFullRouter(t)
	router.GET("/client-ip-probe", func(c *gin.Context) { c.String(http.StatusOK, c.ClientIP()) })
	srv := httptest.NewServer(router)
	defer srv.Close()

	for _, header := range []string{"X-Forwarded-For", "X-Real-IP"} {
		req, err := http.NewRequest(http.MethodGet, srv.URL+"/client-ip-probe", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(header, "203.0.113.9")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if string(body) != "127.0.0.1" {
			t.Fatalf("with %s: ClientIP %q; want the TCP peer 127.0.0.1", header, body)
		}
	}
}

// Every route the must-change-password gate lets through is a registered route, so a
// renamed route cannot silently fall off the allow-list.
func TestMustChangeAllowListMatchesRoutes(t *testing.T) {
	registered := map[string]bool{}
	for _, route := range newFullRouter(t).Routes() {
		registered[route.Method+" "+route.Path] = true
	}
	for _, key := range handlers.MustChangeAllowedRoutes() {
		if !registered[key] {
			t.Errorf("must-change allow-list names %q, which is not a registered route", key)
		}
	}
}
