package handlers

import (
	"net/http"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// visitorViewKey is where VisitorView leaves the visitor's view for the handlers.
const visitorViewKey = "visitorView"

// VisitorView goes on every public route that answers with pages, panes or what names
// them. It notes who is asking and, for anyone but a signed-in admin or editor, puts
// what they may see on the request; the handlers leave out the rest. It includes
// OptionalPrincipalMiddleware, so a route needs only this.
func VisitorView(auth *AuthHandlers, contentMap *services.ContentMapService) gin.HandlerFunc {
	note := auth.OptionalPrincipalMiddleware()
	return func(c *gin.Context) {
		c.Set(visitorViewKey, func(tenantCtx *tenant.Context) (*services.PublicView, error) {
			return contentMap.PublicView(tenantCtx)
		})
		note(c)
	}
}

// visitorView returns what the caller may see, or nil for a signed-in admin or editor,
// who may see everything. When it cannot be worked out it answers 500 and ok is false:
// a visitor is never shown more because a read failed.
func visitorView(c *gin.Context) (view *services.PublicView, ok bool) {
	if getPrincipal(c) != nil {
		return nil, true
	}
	tenantCtx, exists := middleware.GetTenantContext(c)
	load, has := c.Get(visitorViewKey)
	if !exists || !has {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "the request has no view of the site"})
		return nil, false
	}
	view, err := load.(func(*tenant.Context) (*services.PublicView, error))(tenantCtx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the site's pages"})
		return nil, false
	}
	return view, true
}

// seesPage reports whether the caller may see a page: anyone a published one, and only
// a signed-in admin or editor a draft. A draft must be answered as a page that does not
// exist.
func seesPage(c *gin.Context, page *content.StoryFragmentNode) bool {
	return page != nil && (page.IsPublished || getPrincipal(c) != nil)
}

// seesPane reports whether the caller may see a pane. When not, it has answered as for a
// pane that does not exist.
func seesPane(c *gin.Context, id string) bool {
	view, ok := visitorView(c)
	if !ok {
		return false
	}
	if view != nil && !view.Pane(id) {
		c.JSON(http.StatusNotFound, gin.H{"error": "pane not found"})
		return false
	}
	return true
}

// visiblePanes keeps the ids of the panes the caller may see.
func visiblePanes(view *services.PublicView, ids []string) []string {
	if view == nil {
		return ids
	}
	kept := make([]string, 0, len(ids))
	for _, id := range ids {
		if view.Pane(id) {
			kept = append(kept, id)
		}
	}
	return kept
}

// pageLinkField is where a video's record names the page made from it.
const pageLinkField = "pageStoryFragmentId"

// resourceFor returns a resource as the caller may see it: without its link to a page
// that is a draft. The resource given may be the cached one and is not changed.
func resourceFor(view *services.PublicView, resource *content.ResourceNode) *content.ResourceNode {
	if view == nil || resource == nil {
		return resource
	}
	page, _ := resource.OptionsPayload[pageLinkField].(string)
	if page == "" || view.Page(page) {
		return resource
	}
	public := *resource
	public.OptionsPayload = make(map[string]any, len(resource.OptionsPayload))
	for key, value := range resource.OptionsPayload {
		if key != pageLinkField {
			public.OptionsPayload[key] = value
		}
	}
	return &public
}
