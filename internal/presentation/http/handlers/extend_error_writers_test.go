package handlers

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

// An error no typed branch names is answered with a fixed message: the Go error, which
// carries absolute paths, goes to the log only.
func TestExtendErrorWriters_DefaultBranchGeneric(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logger := testsupport.QuietLogger(t)
	leak := &os.PathError{Op: "open", Path: "/home/t8k/t8k-go-server/config/default/extend-history/files/e1/custom/a.css", Err: os.ErrNotExist}
	writers := map[string]func(*gin.Context, error){
		"assets":     (&ExtendAssetHandlers{logger: logger}).writeAssetError,
		"history":    (&ExtendHistoryHandlers{logger: logger}).writeError,
		"rebuild":    (&ExtendRebuildHandlers{logger: logger}).writeRebuildError,
		"source":     (&ExtendSourceHandlers{logger: logger}).writeSourceError,
		"custom.css": (&ExtendCustomCSSHandlers{logger: logger}).writeError,
	}
	for name, write := range writers {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/extend/x", nil)
		write(c, leak)
		if recorder.Code != http.StatusInternalServerError {
			t.Errorf("%s: status %d, want 500", name, recorder.Code)
		}
		if body := strings.TrimSpace(recorder.Body.String()); body != `{"error":"internal error"}` {
			t.Errorf("%s: body %s", name, body)
		}
	}
}

// The asset-history routes refuse a path that leaves the asset namespace, and a failing
// history read answers without the path of the file it could not read.
func TestAssetHistoryRoutes_NamespaceAndGenericError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dir := tempBackend(t)
	history := services.NewExtendHistoryService(testsupport.QuietLogger(t))
	handlers := NewExtendHistoryHandlers(history, nil, services.NewExtendRebuildService(testsupport.QuietLogger(t)), nil, testsupport.QuietLogger(t))
	tenantCtx := &tenant.Context{TenantID: "default", Config: &tenant.Config{TenantID: "default"}}
	setTenant := func(c *gin.Context) { c.Set("tenant", tenantCtx) }
	router := gin.New()
	router.GET("/extend/history/assets", setTenant, handlers.GetAssetSlots)
	router.POST("/extend/history/assets/restore", setTenant, handlers.RestoreAsset)
	router.GET("/extend/history/source", setTenant, handlers.GetSourceSlots)
	router.POST("/extend/history/source/restore", setTenant, handlers.RestoreSource)

	for _, request := range []struct{ method, target, body string }{
		{http.MethodGet, "/extend/history/assets?path=../src/custom/x.ts", ""},
		{http.MethodPost, "/extend/history/assets/restore", `{"path":"../src/custom/x.ts","jobId":"e1"}`},
		{http.MethodGet, "/extend/history/source?path=custom/a.css", ""},
		{http.MethodGet, "/extend/history/source?path=media/css/custom.css", ""},
		{http.MethodPost, "/extend/history/source/restore", `{"path":"custom/a.css","jobId":"e1"}`},
	} {
		recorder := serve(router, request.method, request.target, request.body)
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("%s %s = %d, want 400: %s", request.method, request.target, recorder.Code, recorder.Body.String())
		}
	}

	// meta.json is a folder: the read fails with an error that names it.
	if err := os.MkdirAll(filepath.Join(dir, "extend-history", "meta.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := history.ListFileSlots("default", "custom/a.css"); err == nil || errors.Is(err, services.ErrHistoryInvalidPath) || !strings.Contains(err.Error(), config.BackendPath) {
		t.Fatalf("setup: want a read error naming the path, got %v", err)
	}
	recorder := serve(router, http.MethodGet, "/extend/history/assets?path=a.css", "")
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status %d, want 500: %s", recorder.Code, recorder.Body.String())
	}
	if body := strings.TrimSpace(recorder.Body.String()); body != `{"error":"internal error"}` {
		t.Fatalf("body %s", body)
	}
}
