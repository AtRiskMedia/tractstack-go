package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/gin-gonic/gin"
)

// A client whose If-None-Match matches the cached analysis gets 304 and no body (a
// browser then serves its cached copy); any other client gets the payload.
func TestOrphanAnalysisNotModifiedOnMatchingETag(t *testing.T) {
	gin.SetMode(gin.TestMode)
	loggerConfig := logging.DefaultLoggerConfig()
	loggerConfig.OutputToFile = false
	loggerConfig.OutputToConsole = false
	logger, err := logging.NewChanneledLogger(loggerConfig)
	if err != nil {
		t.Fatal(err)
	}
	cm := manager.NewManager(logger)
	cm.InitializeTenant("default")
	cm.SetOrphanAnalysis("default", &types.OrphanAnalysisPayload{Status: "complete"}, `"v1"`, types.ContentVersion{})

	h := NewOrphanAnalysisHandlers(services.NewOrphanAnalysisService(logger), logger)
	router := gin.New()
	router.GET("/orphan-analysis", func(c *gin.Context) {
		c.Set("tenant", &tenant.Context{TenantID: "default", CacheManager: cm})
	}, h.GetOrphanAnalysis)

	for _, tc := range []struct {
		ifNoneMatch string
		want        int
		wantBody    bool
	}{
		{"", http.StatusOK, true},
		{`"old"`, http.StatusOK, true},
		{`"v1"`, http.StatusNotModified, false},
	} {
		req := httptest.NewRequest(http.MethodGet, "/orphan-analysis", nil)
		if tc.ifNoneMatch != "" {
			req.Header.Set("If-None-Match", tc.ifNoneMatch)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Errorf("If-None-Match %q: status %d; want %d", tc.ifNoneMatch, w.Code, tc.want)
		}
		if got := w.Body.Len() > 0; got != tc.wantBody {
			t.Errorf("If-None-Match %q: body %q", tc.ifNoneMatch, w.Body.String())
		}
		if w.Header().Get("ETag") != `"v1"` {
			t.Errorf("If-None-Match %q: ETag %q; want \"v1\"", tc.ifNoneMatch, w.Header().Get("ETag"))
		}
	}
}
