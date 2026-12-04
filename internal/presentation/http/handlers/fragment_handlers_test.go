package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/gin-gonic/gin"
)

// newFragmentTestRouter serves the three fragment POST routes with a real fragment
// service and no database: the requests here are answered before any pane is loaded.
func newFragmentTestRouter(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	loggerConfig := logging.DefaultLoggerConfig()
	loggerConfig.OutputToFile = false
	loggerConfig.OutputToConsole = false
	logger, err := logging.NewChanneledLogger(loggerConfig)
	if err != nil {
		t.Fatal(err)
	}
	h := NewFragmentHandlers(services.NewFragmentService(nil, nil, nil, logger, nil, nil), logger)

	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("tenant", &tenant.Context{TenantID: "default", Config: &tenant.Config{BrandConfig: &types.BrandConfig{}}})
	})
	router.POST("/fragments/panes", h.GetPaneFragmentBatch)
	router.POST("/fragments/preview", h.GeneratePreviewFromPayload)
	router.POST("/fragments/ast-preview", h.GenerateASTPreview)
	return router
}

func postFragment(router *gin.Engine, path, contentType string, body any) *httptest.ResponseRecorder {
	var payload string
	if s, ok := body.(string); ok {
		payload = s
	} else {
		data, _ := json.Marshal(body)
		payload = string(data)
	}
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(payload))
	request.Header.Set("Content-Type", contentType)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func previewPanes(count, nodesEach int) map[string]any {
	panes := make([]any, count)
	for i := range panes {
		nodes := make([]any, nodesEach)
		for j := range nodes {
			nodes[j] = map[string]any{"id": fmt.Sprintf("n%d", j), "nodeType": "TagElement", "tagName": "p", "parentId": "missing"}
		}
		panes[i] = map[string]any{"id": fmt.Sprintf("p%d", i), "optionsPayload": map[string]any{"nodes": nodes}}
	}
	return map[string]any{"panes": panes}
}

func TestGeneratePreviewFromPayloadRejectsTooManyPanes(t *testing.T) {
	router := newFragmentTestRouter(t)
	if got := postFragment(router, "/fragments/preview", "application/json", previewPanes(maxPreviewPanes+1, 0)).Code; got != http.StatusBadRequest {
		t.Fatalf("%d panes: status %d, want 400", maxPreviewPanes+1, got)
	}
	if got := postFragment(router, "/fragments/preview", "application/json", previewPanes(maxPreviewPanes, 0)).Code; got != http.StatusOK {
		t.Fatalf("%d panes: status %d, want 200", maxPreviewPanes, got)
	}
}

func TestGeneratePreviewFromPayloadRejectsTooManyNodes(t *testing.T) {
	router := newFragmentTestRouter(t)
	panes := maxPreviewTotalNodes/services.MaxPreviewPaneNodes + 1
	recorder := postFragment(router, "/fragments/preview", "application/json", previewPanes(panes, services.MaxPreviewPaneNodes))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("%d nodes: status %d, want 400", panes*services.MaxPreviewPaneNodes, recorder.Code)
	}
}

func TestGeneratePreviewFromPayloadRejectsNonJSON(t *testing.T) {
	router := newFragmentTestRouter(t)
	for _, path := range []string{"/fragments/preview", "/fragments/ast-preview"} {
		form := postFragment(router, path, "application/x-www-form-urlencoded", `{"panes":[{"id":"p"}],"tree":[]}`)
		if form.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("%s form post: status %d, want 415", path, form.Code)
		}
		plain := postFragment(router, path, "text/plain", `{"panes":[{"id":"p"}],"tree":[]}`)
		if plain.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("%s text/plain post: status %d, want 415", path, plain.Code)
		}
		jsonPost := postFragment(router, path, "application/json; charset=utf-8", map[string]any{"id": "p", "tree": []any{}, "panes": []any{map[string]any{"id": "p"}}})
		if jsonPost.Code != http.StatusOK {
			t.Fatalf("%s JSON post: status %d, want 200", path, jsonPost.Code)
		}
	}
}

func TestGetPaneFragmentBatchRejectsTooManyIDs(t *testing.T) {
	router := newFragmentTestRouter(t)
	ids := make([]string, maxBatchPaneIDs+1)
	for i := range ids {
		ids[i] = fmt.Sprintf("p%d", i)
	}
	if got := postFragment(router, "/fragments/panes", "application/json", map[string]any{"paneIds": ids}).Code; got != http.StatusBadRequest {
		t.Fatalf("%d ids: status %d, want 400", len(ids), got)
	}
}
