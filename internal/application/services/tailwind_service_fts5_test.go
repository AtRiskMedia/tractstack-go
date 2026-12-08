//go:build fts5

package services

import (
	"slices"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
)

// The save builds live CSS from the stored panes alone (excludePaneIds empty), after
// the pane save, so the class read must see the panes just written: a new pane and
// the new version of an updated one, not its old classes.
func TestGetTailwindClassesIncludesJustSavedPane(t *testing.T) {
	_, tenantCtx := setupBunnyResourceTest(t)
	if err := database.NewTableCreator().CreateSchema(t.Context(), tenantCtx.Database.Conn); err != nil {
		t.Fatalf("schema creation failed: %v", err)
	}
	logger := tenantCtx.Logger
	panes := NewPaneService(logger, NewContentMapService(logger), nil, nil, nil)
	tailwind := NewTailwindService(panes, NewConfigService(logger), logger)

	pane := func(css string) map[string]any {
		return map[string]any{
			"id":    "pane-css-1",
			"title": "Letter spacing",
			"slug":  "letter-spacing",
			"optionsPayload": map[string]any{
				"nodes": []any{
					map[string]any{"id": "md-1", "nodeType": "Markdown", "parentId": "pane-css-1", "parentCss": []any{"px-4"}},
					map[string]any{"id": "p-1", "nodeType": "TagElement", "parentId": "md-1", "tagName": "p", "elementCss": css},
				},
			},
		}
	}

	if _, err := panes.BulkProcessPanes(tenantCtx, []map[string]any{pane("tracking-tight")}, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	classes, err := tailwind.GetTailwindClasses(tenantCtx, []string{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(classes, "tracking-tight") || !slices.Contains(classes, "px-4") {
		t.Fatalf("new pane's classes missing: %v", classes)
	}

	if _, err := panes.BulkProcessPanes(tenantCtx, []map[string]any{pane("tracking-widest")}, nil); err != nil {
		t.Fatalf("update: %v", err)
	}
	classes, err = tailwind.GetTailwindClasses(tenantCtx, []string{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(classes, "tracking-widest") {
		t.Fatalf("updated pane's new class missing: %v", classes)
	}
	if slices.Contains(classes, "tracking-tight") {
		t.Fatalf("updated pane's old class still read: %v", classes)
	}
}
