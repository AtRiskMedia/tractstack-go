//go:build fts5

package services

import (
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
)

// A pane save that failed may have landed, so the rendered pane is dropped with the
// cached one: visitors would get the old text for up to an hour.
func TestFailedPaneSaveDropsTheRenderedPane(t *testing.T) {
	_, tenantCtx := setupBunnyResourceTest(t)
	db := tenantCtx.Database.Conn
	if err := database.NewTableCreator().CreateSchema(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	panes := NewPaneService(tenantCtx.Logger, NewContentMapService(tenantCtx.Logger), nil, nil, nil)
	for _, statement := range []string{
		`INSERT INTO panes (id, title, slug, options_payload, pane_type) VALUES ('pane', 'Old', 'pane', '{}', 'component')`,
		`CREATE TRIGGER refuse BEFORE UPDATE ON panes BEGIN SELECT RAISE(ABORT, 'refused'); END`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	variant := types.PaneVariant{}
	tenantCtx.CacheManager.SetHTMLChunk(tenantCtx.TenantID, "pane", variant, "<p>Old</p>", []string{"pane"})
	if _, cached := tenantCtx.CacheManager.GetHTMLChunk(tenantCtx.TenantID, "pane", variant); !cached {
		t.Fatal("setup: the rendered pane is not cached")
	}
	if err := panes.Update(tenantCtx, &content.PaneNode{ID: "pane", Title: "New", Slug: "pane", OptionsPayload: map[string]any{}}); err == nil {
		t.Fatal("the refused save succeeded")
	}
	if _, cached := tenantCtx.CacheManager.GetHTMLChunk(tenantCtx.TenantID, "pane", variant); cached {
		t.Error("the old rendered pane is still served")
	}
}
