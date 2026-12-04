package middleware

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

func TestTenantMiddlewareUnavailableReturns503(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previous := pkgconfig.BackendPath
	pkgconfig.BackendPath = t.TempDir()
	t.Cleanup(func() { pkgconfig.BackendPath = previous })
	previousMultiTenant := pkgconfig.EnableMultiTenant
	pkgconfig.EnableMultiTenant = true
	t.Cleanup(func() { pkgconfig.EnableMultiTenant = previousMultiTenant })

	write := func(rel, content string) {
		path := filepath.Join(pkgconfig.BackendPath, "config", rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("t8k/tenants.json", `{"tenants":{"broken":{"tenantId":"broken","domains":["*"],"status":"active"}}}`)
	write("broken/env.json", `{`)

	logger, err := logging.NewChanneledLogger(&logging.LoggerConfig{
		DefaultLevel:    slog.LevelError,
		ChannelLevels:   make(map[logging.Channel]slog.Level),
		TimestampFormat: time.RFC3339,
	})
	if err != nil {
		t.Fatal(err)
	}
	manager, err := tenant.NewManager(logger)
	if err != nil {
		t.Fatal(err)
	}
	manager.RunStartupMigrations()

	reached := false
	router := gin.New()
	router.Use(TenantMiddleware(manager))
	router.GET("/api/v1/health", func(c *gin.Context) {
		reached = true
		c.Status(http.StatusOK)
	})

	serve := func(tenantID string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
		req.Header.Set("X-Tenant-ID", tenantID)
		router.ServeHTTP(w, req)
		return w
	}

	w := serve("broken")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("unavailable tenant: want 503, got %d", w.Code)
	}
	retryAfter, err := strconv.Atoi(w.Header().Get("Retry-After"))
	if err != nil || retryAfter < 1 || retryAfter > 30 {
		t.Fatalf("Retry-After = %q, want 1-30 seconds", w.Header().Get("Retry-After"))
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body) != 1 || body["error"] != "tenant unavailable" {
		t.Fatalf("body = %s, want only {\"error\":\"tenant unavailable\"}", w.Body.String())
	}
	if reached {
		t.Fatal("handler ran for an unavailable tenant")
	}

	// Any other context error keeps today's 404.
	w = serve("ghost")
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown tenant: want 404, got %d", w.Code)
	}
}
