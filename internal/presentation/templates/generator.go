// Package templates provides the main HTML generator entry point
package templates

import (
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/rendering"
)

// Generator is the main entry point for HTML generation, matching AstroNodesRenderer.astro
type Generator struct {
	ctx      *rendering.RenderContext
	renderer *NodeRendererImpl
}

// NewGenerator creates a new HTML generator
func NewGenerator(ctx *rendering.RenderContext) *Generator {
	return &Generator{
		ctx:      ctx,
		renderer: NewNodeRenderer(ctx),
	}
}

// Render generates HTML for a given node ID, matching AstroNodesRenderer.astro behavior
// If no ID provided, uses the root node ID from context
func (g *Generator) Render(id string) string {
	rootID := id
	if rootID == "" {
		rootID = g.getRootNodeID()
	}

	return g.renderer.RenderNode(rootID)
}

// RenderPaneFragment renders a pane fragment by ID - main entry point for /api/v1/fragments/panes/{id}
func (g *Generator) RenderPaneFragment(paneID string) string {
	// This is the primary function for the Stage 4 API endpoint
	return g.renderer.RenderNode(paneID)
}

// Cuts returns the render edges the renderer did not follow: a node inside itself, or
// one deeper than MaxRenderDepth.
func (g *Generator) Cuts() []TreeCut {
	return g.renderer.cuts
}

// getRootNodeID gets the root node ID from context, defaulting to empty string
func (g *Generator) getRootNodeID() string {
	// For Stage 2, return empty string - will integrate with actual context in Stage 4
	return ""
}
