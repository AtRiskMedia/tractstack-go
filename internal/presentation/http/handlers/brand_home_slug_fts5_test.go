//go:build fts5

package handlers

import (
	"database/sql"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/gin-gonic/gin"
	_ "github.com/mattn/go-sqlite3"
)

// A home slug change clears the tenant's cached pane HTML (its disclosure-widget links
// carry the home slug); a slug with no page is refused and clears nothing.
func TestUpdateBrandConfig_HomeSlugChange_InvalidatesHTMLChunks(t *testing.T) {
	dir := tempBackend(t)
	gin.SetMode(gin.TestMode)
	if err := os.WriteFile(filepath.Join(dir, "env.json"), []byte(`{"JWT_SECRET":"test-secret"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "brand.json"), []byte(`{"SITE_INIT":true,"HOME_SLUG":"home","ADMIN_EMAIL":"a@example.com","ADMIN_EMAIL_NAME":"Site"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if err := database.NewTableCreator().CreateSchema(t.Context(), db); err != nil {
		t.Fatalf("schema creation failed: %v", err)
	}
	for _, statement := range []string{
		`INSERT INTO tractstacks (id, title, slug) VALUES ('01JTS', 'T', 'HELLO')`,
		`INSERT INTO storyfragments (id, title, slug, tractstack_id) VALUES ('01JHOME', 'Home', 'home', '01JTS')`,
		`INSERT INTO storyfragments (id, title, slug, tractstack_id) VALUES ('01JABOUT', 'About', 'about', '01JTS')`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}

	logger := quietLogger(t)
	cm := manager.NewManager(logger)
	cm.InitializeTenant("default")
	cfg, err := tenant.LoadTenantConfig("default", nil)
	if err != nil {
		t.Fatal(err)
	}
	tenantCtx := &tenant.Context{
		TenantID:     "default",
		Config:       cfg,
		Database:     &tenant.Database{Conn: db, TenantID: "default"},
		CacheManager: cm,
		Logger:       logger,
		Domains:      []string{"*"},
	}
	router := gin.New()
	router.PUT("/config/brand", func(c *gin.Context) {
		c.Set("tenant", tenantCtx)
		setPrincipal(c, &services.AdminPrincipal{Role: "editor"})
	}, NewConfigHandlers(services.NewConfigService(logger), nil, logger).UpdateBrandConfig)

	variant := types.PaneVariant{}
	cached := func() bool {
		_, ok := cm.GetHTMLChunk("default", "01JPANE", variant)
		return ok
	}
	cm.SetHTMLChunk("default", "01JPANE", variant, "<a href=\"/home\">", nil, 0)
	if !cached() {
		t.Fatal("chunk not cached")
	}

	if recorder := serve(router, http.MethodPut, "/config/brand", `{"HOME_SLUG":"missing"}`); recorder.Code != http.StatusBadRequest {
		t.Errorf("unknown home slug = %d %s, want 400", recorder.Code, recorder.Body.String())
	}
	if recorder := serve(router, http.MethodPut, "/config/brand", `{"HOME_SLUG":"home","SLOGAN":"x"}`); recorder.Code != http.StatusOK {
		t.Fatalf("unchanged home slug = %d %s", recorder.Code, recorder.Body.String())
	}
	if !cached() {
		t.Error("a save that kept the home slug cleared the HTML chunks")
	}

	if recorder := serve(router, http.MethodPut, "/config/brand", `{"HOME_SLUG":"about"}`); recorder.Code != http.StatusOK {
		t.Fatalf("editor setting the home page = %d %s", recorder.Code, recorder.Body.String())
	}
	if cached() {
		t.Error("the home slug changed but the HTML chunks are still cached")
	}
	if tenantCtx.Config.BrandConfig.HomeSlug != "about" {
		t.Errorf("HOME_SLUG = %q, want about", tenantCtx.Config.BrandConfig.HomeSlug)
	}
}
