//go:build fts5

package handlers

import (
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/gin-gonic/gin"
	_ "github.com/mattn/go-sqlite3"
)

// newAnalyticsTestRouter serves the analytics routes for one tenant whose database
// has the full schema and the given epinet ids. It returns the router, the warming
// service the handlers use and the tenant context (to seed bins).
func newAnalyticsTestRouter(t *testing.T, tenantID string, epinetIDs ...string) (*gin.Engine, *services.WarmingService, *tenant.Context) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if err := database.NewTableCreator().CreateSchema(db); err != nil {
		t.Fatalf("schema creation failed: %v", err)
	}
	for _, id := range epinetIDs {
		if _, err := db.Exec(`INSERT INTO epinets (id, title, options_payload) VALUES (?, ?, ?)`, id, "Epinet "+id, "[]"); err != nil {
			t.Fatal(err)
		}
	}

	logger, err := logging.NewChanneledLogger(&logging.LoggerConfig{
		OutputToFile:    false,
		OutputToConsole: false,
		DefaultLevel:    slog.LevelError,
		ChannelLevels:   make(map[logging.Channel]slog.Level),
		TimestampFormat: time.RFC3339,
	})
	if err != nil {
		t.Fatal(err)
	}
	cm := manager.NewManager(logger)
	cm.InitializeTenant(tenantID)
	tenantCtx := &tenant.Context{
		TenantID:     tenantID,
		Config:       &tenant.Config{TenantID: tenantID},
		Database:     &tenant.Database{Conn: db, TenantID: tenantID},
		CacheManager: cm,
		Logger:       logger,
	}

	warming := &services.WarmingService{}
	h := NewAnalyticsHandlers(
		services.NewAnalyticsService(nil, logger),
		services.NewDashboardAnalyticsService(logger),
		services.NewEpinetAnalyticsService(logger),
		services.NewLeadAnalyticsService(logger),
		services.NewContentAnalyticsService(logger),
		warming,
		nil,
		logger,
	)
	router := gin.New()
	setTenant := func(c *gin.Context) { c.Set("tenant", tenantCtx) }
	router.GET("/analytics/epinet/:id", setTenant, h.HandleEpinetSankey)
	router.GET("/analytics/dashboard", setTenant, h.HandleDashboardAnalytics)
	router.GET("/analytics/storyfragments", setTenant, h.HandleStoryfragmentAnalytics)
	router.GET("/analytics/leads", setTenant, h.HandleLeadMetrics)
	router.GET("/analytics/all", setTenant, h.HandleAllAnalytics)
	router.GET("/analytics/content-summary", setTenant, h.HandleContentSummary)
	return router, warming, tenantCtx
}

func getJSON(t *testing.T, router *gin.Engine, path string) (int, map[string]any) {
	t.Helper()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("%s: body %q is not JSON: %v", path, w.Body.String(), err)
	}
	return w.Code, body
}

// assertNoWarmStarted checks that the requests started no warm for the tenant: a
// started warm would still hold the tenant's lock (running) or, having failed with no
// tenant manager, be backing off.
func assertNoWarmStarted(t *testing.T, warming *services.WarmingService, tenantID string) {
	t.Helper()
	if got := warming.StartWarm(tenantID, types.RangeCacheStatus{}, func() error { return nil }); got != services.WarmStarted {
		t.Errorf("a warm was started by the requests (StartWarm now gives %v)", got)
	}
}

// An unknown epinet id gets 404 before any cache check, and starts no warm.
func TestEpinetSankeyUnknownID404(t *testing.T) {
	tenantID := "epinet-404-tenant"
	router, warming, _ := newAnalyticsTestRouter(t, tenantID, "known-epinet")

	code, body := getJSON(t, router, "/analytics/epinet/no-such-epinet")
	if code != http.StatusNotFound || body["error"] != "epinet not found" {
		t.Errorf("unknown epinet: %d %v; want 404 epinet not found", code, body)
	}
	assertNoWarmStarted(t, warming, tenantID)
}

// A tenant with no epinets gets 200 with the empty results (leads still computed)
// from every range handler, and no warm starts.
func TestAllAnalyticsNoEpinets(t *testing.T) {
	tenantID := "no-epinets-tenant"
	router, warming, _ := newAnalyticsTestRouter(t, tenantID)

	code, body := getJSON(t, router, "/analytics/all")
	if code != http.StatusOK {
		t.Fatalf("/all: %d %v; want 200", code, body)
	}
	dashboard, _ := body["dashboard"].(map[string]any)
	if _, ok := dashboard["stats"]; !ok {
		t.Errorf("/all dashboard %v; want the empty dashboard with stats", body["dashboard"])
	}
	leads, _ := body["leads"].(map[string]any)
	if _, ok := leads["totalLeads"]; !ok {
		t.Errorf("/all leads %v; want computed lead metrics", body["leads"])
	}
	epinet, _ := body["epinet"].(map[string]any)
	if nodes, ok := epinet["nodes"].([]any); !ok || len(nodes) != 0 {
		t.Errorf("/all epinet %v; want an empty sankey", body["epinet"])
	}
	if uc, ok := body["userCounts"].([]any); !ok || len(uc) != 0 {
		t.Errorf("/all userCounts %v; want []", body["userCounts"])
	}
	if activity, ok := body["hourlyNodeActivity"].(map[string]any); !ok || activity["visitors"] == nil || activity["hours"] == nil {
		t.Errorf("/all hourlyNodeActivity %v; want {visitors: [], hours: {}}", body["hourlyNodeActivity"])
	}
	if af, ok := body["availableFilters"].([]any); !ok || len(af) != 0 {
		t.Errorf("/all availableFilters %v; want []", body["availableFilters"])
	}

	for path, key := range map[string]string{
		"/analytics/dashboard":       "dashboard",
		"/analytics/storyfragments":  "storyfragments",
		"/analytics/leads":           "leads",
		"/analytics/content-summary": "hotContent",
	} {
		code, body := getJSON(t, router, path)
		if code != http.StatusOK {
			t.Errorf("%s: %d %v; want 200", path, code, body)
			continue
		}
		if body[key] == nil {
			t.Errorf("%s: %q is null", path, key)
		}
		if m, ok := body[key].(map[string]any); ok && m["status"] == "loading" {
			t.Errorf("%s: answered loading", path)
		}
	}
	assertNoWarmStarted(t, warming, tenantID)
}
