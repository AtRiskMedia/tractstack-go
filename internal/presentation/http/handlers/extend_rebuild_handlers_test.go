package handlers

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

// publishHost points the services at a temp host tree whose site default can rebuild,
// and returns that site's folder.
func publishHost(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	base := filepath.Join(home, "sites", "default")
	for _, dir := range []string{
		filepath.Join(home, "state"),
		filepath.Join(home, "log"),
		filepath.Join(base, "jobs"),
		filepath.Join(base, "t8k-go-server", "config", "default"),
		filepath.Join(base, "src", "my-tractstack", "src", "custom"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	prevHome, prevBackend := services.T8KHome, config.BackendPath
	services.T8KHome = home
	config.BackendPath = filepath.Join(base, "t8k-go-server") + "/"
	t.Cleanup(func() { services.T8KHome, config.BackendPath = prevHome, prevBackend })
	if !services.PublishEnabled(config.BackendPath) {
		t.Fatal("setup: rebuilds are not available on the test host")
	}
	return base
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The public health answer says nothing about builds, even on an install that has a
// latest rebuild job.
func TestGeneralHealth_NoFrontendBuild(t *testing.T) {
	gin.SetMode(gin.TestMode)
	base := publishHost(t)
	writeFile(t, filepath.Join(base, "jobs", "latest.json"), `{"status":"succeeded","jobId":"JOB1","builtAt":"2026-12-01T10:00:03Z"}`)

	handlers := NewDBHandlers(nil, testsupport.QuietLogger(t), nil)
	tenantCtx := &tenant.Context{TenantID: "default", Status: "active", Config: &tenant.Config{TenantID: "default"}}
	router := gin.New()
	router.GET("/health", func(c *gin.Context) { c.Set("tenant", tenantCtx) }, handlers.GetGeneralHealth)

	recorder := serve(router, http.MethodGet, "/health", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["status"] != "ok" || body["tenantId"] != "default" {
		t.Fatalf("body = %v", body)
	}
	for _, key := range []string{"frontendBuild", "jobId", "builtAt"} {
		if _, ok := body[key]; ok {
			t.Fatalf("the health answer carries %q: %s", key, recorder.Body.String())
		}
	}
}

// The History list settles a finished build nobody polled, and each row carries the
// build time stored with the point and no status word.
func TestGetSitePoints_SettlesAndUsesStoredBuildTime(t *testing.T) {
	gin.SetMode(gin.TestMode)
	base := publishHost(t)
	writeFile(t, filepath.Join(base, "src", "my-tractstack", "src", "custom", "Keep.astro"), "keep")
	logger := testsupport.QuietLogger(t)
	history := services.NewExtendHistoryService(logger)
	rebuild := services.NewExtendRebuildService(logger)
	rebuild.SetHistory(history)
	handlers := NewExtendHistoryHandlers(history, nil, rebuild, nil, logger)
	tenantCtx := &tenant.Context{TenantID: "default", Config: &tenant.Config{TenantID: "default"}}
	router := gin.New()
	router.GET("/extend/history/site", func(c *gin.Context) { c.Set("tenant", tenantCtx) }, handlers.GetSitePoints)

	jobID, err := rebuild.QueueRebuild("default")
	if err != nil {
		t.Fatal(err)
	}
	// The concierge's final record: only its own fields.
	writeFile(t, filepath.Join(base, "jobs", jobID+".json"), `{"status":"succeeded","jobId":"`+jobID+`","startedAt":"2026-12-01T10:00:00Z","builtAt":"2026-12-01T10:00:03Z"}`)

	recorder := serve(router, http.MethodGet, "/extend/history/site", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	var body struct {
		Points []map[string]any `json:"points"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Points) != 1 || body.Points[0]["jobId"] != jobID {
		t.Fatalf("points = %v", body.Points)
	}
	if body.Points[0]["builtAt"] != "2026-12-01T10:00:03Z" {
		t.Fatalf("builtAt = %v", body.Points[0]["builtAt"])
	}
	if _, ok := body.Points[0]["status"]; ok {
		t.Fatalf("a site point carries a status: %v", body.Points[0])
	}

	// The build time is the point's own: it survives the job file.
	if err := os.Remove(filepath.Join(base, "jobs", jobID+".json")); err != nil {
		t.Fatal(err)
	}
	recorder = serve(router, http.MethodGet, "/extend/history/site", "")
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Points) != 1 || body.Points[0]["builtAt"] != "2026-12-01T10:00:03Z" {
		t.Fatalf("after the job file is pruned: %v", body.Points)
	}
}
