//go:build fts5

package handlers

import (
	"database/sql"
	"net/http"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/gin-gonic/gin"
	_ "github.com/mattn/go-sqlite3"
)

// All three storyfragment writers refuse a socialImagePath the server did not
// generate, before anything is stored.
func TestSocialImagePathCheckedOnEveryWriter(t *testing.T) {
	tempBackend(t)
	gin.SetMode(gin.TestMode)

	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if err := database.NewTableCreator().CreateSchema(t.Context(), db); err != nil {
		t.Fatalf("schema creation failed: %v", err)
	}
	logger := quietLogger(t)
	cm := manager.NewManager(logger)
	cm.InitializeTenant("default")
	tenantCtx := &tenant.Context{
		TenantID:     "default",
		Config:       &tenant.Config{TenantID: "default"},
		Database:     &tenant.Database{Conn: db, TenantID: "default"},
		CacheManager: cm,
		Logger:       logger,
	}

	handlers := NewStoryFragmentHandlers(services.NewStoryFragmentService(logger, nil, nil, nil), nil, nil, logger)
	router := gin.New()
	setTenant := func(c *gin.Context) { c.Set("tenant", tenantCtx) }
	router.POST("/storyfragments/create", setTenant, handlers.CreateStoryFragment)
	router.PUT("/storyfragments/:id", setTenant, handlers.UpdateStoryFragment)
	router.PUT("/storyfragments/:id/complete", setTenant, handlers.UpdateStoryFragmentComplete)

	body := `{"id":"01JSF","title":"T","slug":"t","tractStackId":"01JTS","socialImagePath":"/media/images/og/../../../env.json"}`
	for _, route := range []struct{ method, target string }{
		{http.MethodPost, "/storyfragments/create"},
		{http.MethodPut, "/storyfragments/01JSF"},
		{http.MethodPut, "/storyfragments/01JSF/complete"},
	} {
		recorder := serve(router, route.method, route.target, body)
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("%s %s = %d, want 400: %s", route.method, route.target, recorder.Code, recorder.Body.String())
		}
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM storyfragments`).Scan(&count); err != nil || count != 0 {
		t.Errorf("storyfragments rows = %d, %v; want none", count, err)
	}
}
