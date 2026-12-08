//go:build fts5

package handlers

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/repositories"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/gin-gonic/gin"
	_ "github.com/mattn/go-sqlite3"
)

// The delete routes answer an item in use with 409 and its users, the writers answer a
// missing id with 400 naming it, and any other error keeps its 500.
func TestDeleteHandlersReturn409OnErrInUse(t *testing.T) {
	tempBackend(t)
	gin.SetMode(gin.TestMode)

	db, err := sql.Open("sqlite3", database.SQLiteDSN(filepath.Join(t.TempDir(), "tractstack.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.NewTableCreator().CreateSchema(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO tractstacks (id, title, slug) VALUES ('ts', 'Stack', 'ts')`,
		`INSERT INTO menus (id, title, theme, options_payload) VALUES ('m', 'Main', 'default', '[]')`,
		`INSERT INTO storyfragments (id, title, slug, tractstack_id, menu_id) VALUES ('sf', 'About us', 'about', 'ts', 'm')`,
		`INSERT INTO panes (id, title, slug, options_payload, pane_type) VALUES ('p', 'Intro', 'intro', '{"heldBeliefs":{"likes-tea":["BELIEVES_YES"]}}', 'component')`,
		`INSERT INTO files (id, filename, alt_description, url) VALUES ('f', 'f.webp', '', '/media/images/f.webp')`,
		`INSERT INTO file_panes (id, file_id, pane_id) VALUES ('fp', 'f', 'p')`,
		`INSERT INTO beliefs (id, title, slug, scale) VALUES ('b', 'Likes tea', 'likes-tea', 'yn')`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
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
	contentMap := services.NewContentMapService(logger)
	setTenant := func(c *gin.Context) { c.Set("tenant", tenantCtx) }
	router := gin.New()
	router.DELETE("/menus/:id", setTenant, NewMenuHandlers(services.NewMenuService(logger, contentMap), logger).DeleteMenu)
	router.DELETE("/tractstacks/:id", setTenant, NewTractStackHandlers(services.NewTractStackService(logger, contentMap), logger).DeleteTractStack)
	router.DELETE("/beliefs/:id", setTenant, NewBeliefHandlers(services.NewBeliefService(logger, contentMap), logger).DeleteBelief)
	router.DELETE("/files/:id", setTenant, NewImageFileHandlers(services.NewImageFileService(logger, contentMap), logger).DeleteFile)
	router.GET("/other", func(c *gin.Context) {
		if !respondReferenceError(c, fmt.Errorf("failed to delete: %w", sql.ErrConnDone)) {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "kept"})
		}
	})
	router.GET("/missing", func(c *gin.Context) {
		respondReferenceError(c, fmt.Errorf("failed to save: %w", &repositories.MissingReferenceError{Kind: "pane", IDs: []string{"a", "b"}}))
	})

	type answer struct {
		Error  string                  `json:"error"`
		UsedBy []repositories.UsageRef `json:"usedBy"`
	}
	for _, tc := range []struct {
		target, wantError, wantID, wantTitle string
	}{
		{"/menus/m", "menu is in use", "sf", "About us"},
		{"/tractstacks/ts", "tractstack is in use", "sf", "About us"},
		{"/beliefs/b", "belief is in use", "p", "Intro"},
		{"/files/f", "file is in use", "p", "Intro"},
	} {
		recorder := serve(router, http.MethodDelete, tc.target, "")
		var got answer
		if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
			t.Fatalf("%s: %v: %s", tc.target, err, recorder.Body.String())
		}
		if recorder.Code != http.StatusConflict || got.Error != tc.wantError ||
			len(got.UsedBy) != 1 || got.UsedBy[0].ID != tc.wantID || got.UsedBy[0].Title != tc.wantTitle {
			t.Errorf("DELETE %s = %d %s; want 409 %q used by %s %q", tc.target, recorder.Code, recorder.Body.String(), tc.wantError, tc.wantID, tc.wantTitle)
		}
	}
	var rows int
	if err := db.QueryRow(`SELECT (SELECT COUNT(*) FROM menus) + (SELECT COUNT(*) FROM tractstacks) + (SELECT COUNT(*) FROM beliefs) + (SELECT COUNT(*) FROM files)`).Scan(&rows); err != nil || rows != 4 {
		t.Errorf("rows left after the refused deletes = %d, %v; want 4", rows, err)
	}

	if recorder := serve(router, http.MethodGet, "/other", ""); recorder.Code != http.StatusInternalServerError {
		t.Errorf("another error = %d, want the caller's 500", recorder.Code)
	}
	recorder := serve(router, http.MethodGet, "/missing", "")
	var got answer
	_ = json.Unmarshal(recorder.Body.Bytes(), &got)
	if recorder.Code != http.StatusBadRequest || got.Error != "unknown pane id: a, b" {
		t.Errorf("missing ids = %d %s; want 400 naming them", recorder.Code, recorder.Body.String())
	}

	// Once nothing uses them, the same routes delete.
	for _, statement := range []string{`DELETE FROM file_panes`, `DELETE FROM panes`, `DELETE FROM storyfragments`} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	for _, target := range []string{"/menus/m", "/tractstacks/ts", "/beliefs/b", "/files/f"} {
		if recorder := serve(router, http.MethodDelete, target, ""); recorder.Code != http.StatusOK {
			t.Errorf("DELETE %s once unused = %d %s; want 200", target, recorder.Code, recorder.Body.String())
		}
	}
}
