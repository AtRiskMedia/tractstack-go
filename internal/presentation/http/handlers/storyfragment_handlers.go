// Package handlers provides HTTP handlers for storyfragment endpoints
package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// StoryFragmentIDsRequest represents the request body for bulk storyfragment loading
type StoryFragmentIDsRequest struct {
	StoryFragmentIDs []string `json:"storyFragmentIds" binding:"required"`
}

// StoryFragmentHandlers contains all storyfragment-related HTTP handlers
type StoryFragmentHandlers struct {
	storyFragmentService  *services.StoryFragmentService
	fragmentService       *services.FragmentService
	beliefRegistryService *services.BeliefRegistryService
	logger                *logging.ChanneledLogger
}

// pageFor returns a page as the request may see it: whole for a signed-in
// admin or editor (the routes that call it run OptionalPrincipalMiddleware),
// and without its private meta for anyone else.
func pageFor(c *gin.Context, page *content.StoryFragmentNode) *content.StoryFragmentNode {
	if getPrincipal(c) != nil {
		return page
	}
	return page.ForPublic()
}

// withPaneMeta puts each pane's private meta (the record of what made it) on
// the panes of a payload the editor loads, for a signed-in admin or editor
// only; the routes that call it run OptionalPrincipalMiddleware. The panes
// given must be the payload's own copies, never the cached nodes. Anyone else
// gets the panes as they are, and no meta is read for them. A failed read
// leaves the panes without meta: the page still loads.
func withPaneMeta(c *gin.Context, panes []*content.PaneNode, find func(ids []string) (map[string]map[string]json.RawMessage, error)) {
	if getPrincipal(c) == nil {
		return
	}
	ids := make([]string, 0, len(panes))
	for _, pane := range panes {
		if pane != nil {
			ids = append(ids, pane.ID)
		}
	}
	metas, err := find(ids)
	if err != nil {
		return
	}
	for _, pane := range panes {
		if pane != nil && len(metas[pane.ID]) > 0 {
			pane.Meta = metas[pane.ID]
		}
	}
}

// NewStoryFragmentHandlers creates storyfragment handlers with injected dependencies
func NewStoryFragmentHandlers(
	storyFragmentService *services.StoryFragmentService,
	fragmentService *services.FragmentService,
	beliefRegistryService *services.BeliefRegistryService,
	logger *logging.ChanneledLogger,
) *StoryFragmentHandlers {
	return &StoryFragmentHandlers{
		storyFragmentService:  storyFragmentService,
		fragmentService:       fragmentService,
		beliefRegistryService: beliefRegistryService,
		logger:                logger,
	}
}

// GetAllStoryFragmentIDs returns all storyfragment IDs using cache-first pattern
func (h *StoryFragmentHandlers) GetAllStoryFragmentIDs(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	start := time.Now()
	h.logger.Content().Debug("Received get all story fragment IDs request", "method", c.Request.Method, "path", c.Request.URL.Path)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	storyFragmentIDs, err := h.storyFragmentService.GetAllIDs(tenantCtx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	view, ok := visitorView(c)
	if !ok {
		return
	}
	if view != nil {
		storyFragmentIDs = slices.DeleteFunc(slices.Clone(storyFragmentIDs), func(id string) bool { return !view.Page(id) })
	}

	h.logger.Content().Info("Get all story fragment IDs request completed", "count", len(storyFragmentIDs), "duration", time.Since(start))
	h.logger.Perf().Info("Performance for GetAllStoryFragmentIDs request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	c.JSON(http.StatusOK, gin.H{
		"storyFragmentIds": storyFragmentIDs,
		"count":            len(storyFragmentIDs),
	})
}

// GetStoryFragmentsByIDs returns multiple storyfragments by IDs using cache-first pattern
func (h *StoryFragmentHandlers) GetStoryFragmentsByIDs(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	start := time.Now()
	h.logger.Content().Debug("Received get story fragments by IDs request", "method", c.Request.Method, "path", c.Request.URL.Path)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	var req StoryFragmentIDsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body", "details": err.Error()})
		return
	}

	if len(req.StoryFragmentIDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "storyFragmentIds array cannot be empty"})
		return
	}

	storyFragments, err := h.storyFragmentService.GetByIDs(tenantCtx, req.StoryFragmentIDs)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	h.logger.Content().Info("Get story fragments by IDs request completed", "requestedCount", len(req.StoryFragmentIDs), "foundCount", len(storyFragments), "duration", time.Since(start))
	h.logger.Perf().Info("Performance for GetStoryFragmentsByIDs request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "requestedCount", len(req.StoryFragmentIDs))

	visible := make([]*content.StoryFragmentNode, 0, len(storyFragments))
	for _, storyFragment := range storyFragments {
		if seesPage(c, storyFragment) {
			visible = append(visible, pageFor(c, storyFragment))
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"storyFragments": visible,
		"count":          len(visible),
	})
}

// GetStoryFragmentByID returns a specific storyfragment by ID using cache-first pattern
func (h *StoryFragmentHandlers) GetStoryFragmentByID(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	start := time.Now()
	h.logger.Content().Debug("Received get story fragment by ID request", "method", c.Request.Method, "path", c.Request.URL.Path, "storyFragmentId", c.Param("id"))
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	storyFragmentID := c.Param("id")
	if storyFragmentID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "storyfragment ID is required"})
		return
	}

	storyFragmentNode, err := h.storyFragmentService.GetByID(tenantCtx, storyFragmentID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if !seesPage(c, storyFragmentNode) {
		c.JSON(http.StatusNotFound, gin.H{"error": "storyfragment not found"})
		return
	}

	h.logger.Content().Info("Get story fragment by ID request completed", "storyFragmentId", storyFragmentID, "found", storyFragmentNode != nil, "duration", time.Since(start))
	h.logger.Perf().Info("Performance for GetStoryFragmentByID request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "storyFragmentId", storyFragmentID)

	c.JSON(http.StatusOK, pageFor(c, storyFragmentNode))
}

// GetStoryFragmentBySlug returns a specific storyfragment by slug using cache-first pattern
func (h *StoryFragmentHandlers) GetStoryFragmentBySlug(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	start := time.Now()
	h.logger.Content().Debug("Received get story fragment by slug request", "method", c.Request.Method, "path", c.Request.URL.Path, "slug", c.Param("slug"))
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	slug := c.Param("slug")
	if slug == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "storyfragment slug is required"})
		return
	}

	storyFragmentNode, err := h.storyFragmentService.GetBySlug(tenantCtx, slug)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if !seesPage(c, storyFragmentNode) {
		c.JSON(http.StatusNotFound, gin.H{"error": "storyfragment not found"})
		return
	}

	sessionID := c.GetHeader("X-TractStack-Session-ID")
	storyFragmentNode = h.storyFragmentService.EnrichWithMetadata(tenantCtx, storyFragmentNode, sessionID)

	h.logger.Content().Info("Get story fragment by slug request completed", "slug", slug, "found", storyFragmentNode != nil, "duration", time.Since(start))
	h.logger.Perf().Info("Performance for GetStoryFragmentBySlug request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "slug", slug)

	c.JSON(http.StatusOK, pageFor(c, storyFragmentNode))
}

// GetStoryFragmentFullPayloadBySlug returns a storyfragment with full editorial payload
func (h *StoryFragmentHandlers) GetStoryFragmentFullPayloadBySlug(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	start := time.Now()
	h.logger.Content().Debug("Received get story fragment full payload request", "method", c.Request.Method, "path", c.Request.URL.Path, "slug", c.Param("slug"))
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	slug := c.Param("slug")
	if slug == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "storyfragment slug is required"})
		return
	}

	fullPayload, err := h.storyFragmentService.GetFullPayloadBySlug(tenantCtx, slug)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if fullPayload == nil || !seesPage(c, fullPayload.StoryFragment) {
		c.JSON(http.StatusNotFound, gin.H{"error": "storyfragment not found"})
		return
	}

	allChildNodes := make([]any, 0)
	cleanedPanes := make([]*content.PaneNode, len(fullPayload.Panes))

	for i, pane := range fullPayload.Panes {
		if pane == nil {
			continue
		}

		// Extract child nodes for the separate 'childNodes' array
		if pane.OptionsPayload != nil {
			if nodes, exists := pane.OptionsPayload["nodes"]; exists {
				if nodesArray, ok := nodes.([]any); ok {
					allChildNodes = append(allChildNodes, nodesArray...)
				}
			}
		}

		// Create a true cleaned copy
		cleanedPane := *pane
		cleanedPane.OptionsPayload = nil
		cleanedPanes[i] = &cleanedPane
	}

	withPaneMeta(c, cleanedPanes, func(ids []string) (map[string]map[string]json.RawMessage, error) {
		return tenantCtx.PaneRepo().FindMeta(tenantCtx.TenantID, ids)
	})

	var tractStackNodes []*content.TractStackNode
	if fullPayload.TractStack != nil {
		tractStackNodes = []*content.TractStackNode{fullPayload.TractStack}
	}

	response := gin.H{
		"storyfragmentNodes": []*content.StoryFragmentNode{pageFor(c, fullPayload.StoryFragment)},
		"paneNodes":          cleanedPanes,
		"childNodes":         allChildNodes,
		"tractstackNodes":    tractStackNodes,
	}

	// Add menu nodes if they exist
	if fullPayload.Menu != nil {
		response["menuNodes"] = []*content.MenuNode{fullPayload.Menu}
	}

	h.logger.Content().Info("Get story fragment full payload request completed", "slug", slug, "found", fullPayload != nil, "duration", time.Since(start))
	h.logger.Perf().Info("Performance for GetStoryFragmentFullPayloadBySlug request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "slug", slug)

	c.JSON(http.StatusOK, response)
}

// GetHomeStoryFragment returns the home storyfragment using cache-first pattern
func (h *StoryFragmentHandlers) GetHomeStoryFragment(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	start := time.Now()
	h.logger.Content().Debug("Received get home story fragment request", "method", c.Request.Method, "path", c.Request.URL.Path)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	sessionID := c.GetHeader("X-TractStack-Session-ID")
	storyFragmentNode, err := h.storyFragmentService.GetHome(tenantCtx, sessionID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if !seesPage(c, storyFragmentNode) {
		c.JSON(http.StatusNotFound, gin.H{"error": "home storyfragment not found"})
		return
	}

	h.logger.Content().Info("Get home story fragment request completed", "found", storyFragmentNode != nil, "duration", time.Since(start))
	h.logger.Perf().Info("Performance for GetHomeStoryFragment request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	c.JSON(http.StatusOK, pageFor(c, storyFragmentNode))
}

// CreateStoryFragment creates a new storyfragment
func (h *StoryFragmentHandlers) CreateStoryFragment(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	start := time.Now()
	h.logger.Content().Debug("Received create story fragment request", "method", c.Request.Method, "path", c.Request.URL.Path)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	var sf content.StoryFragmentNode
	if err := c.ShouldBindJSON(&sf); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body", "details": err.Error()})
		return
	}
	h.logger.Content().Debug("CreateStoryFragment payload received",
		"storyFragmentId", sf.ID,
		"paneIDsCount", len(sf.PaneIDs),
		"paneIDs", sf.PaneIDs)

	if err := checkSocialImagePath(tenantCtx.TenantID, sf.SocialImagePath, nil); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if err := h.storyFragmentService.Create(tenantCtx, &sf); err != nil {
		if respondReferenceError(c, err) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	h.logger.Content().Info("Create story fragment request completed", "storyFragmentId", sf.ID, "title", sf.Title, "duration", time.Since(start))
	h.logger.Perf().Info("Performance for CreateStoryFragment request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "storyFragmentId", sf.ID)

	c.JSON(http.StatusCreated, gin.H{
		"message":         "storyfragment created successfully",
		"storyFragmentId": sf.ID,
	})
}

// DeleteStoryFragment deletes a storyfragment
func (h *StoryFragmentHandlers) DeleteStoryFragment(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	start := time.Now()
	h.logger.Content().Debug("Received delete story fragment request", "method", c.Request.Method, "path", c.Request.URL.Path, "storyFragmentId", c.Param("id"))
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	storyFragmentID := c.Param("id")
	if storyFragmentID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "storyfragment ID is required"})
		return
	}

	if err := h.storyFragmentService.Delete(tenantCtx, storyFragmentID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	h.logger.Content().Info("Delete story fragment request completed", "storyFragmentId", storyFragmentID, "duration", time.Since(start))
	h.logger.Perf().Info("Performance for DeleteStoryFragment request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "storyFragmentId", storyFragmentID)

	c.JSON(http.StatusOK, gin.H{
		"message":         "storyfragment deleted successfully",
		"storyFragmentId": storyFragmentID,
	})
}

// GetStoryFragmentPersonalizedPayloadBySlug returns content tailored to the visitor's current belief state.
func (h *StoryFragmentHandlers) GetStoryFragmentPersonalizedPayloadBySlug(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	start := time.Now()
	h.logger.Content().Debug("Received get story fragment personalized payload request", "method", c.Request.Method, "path", c.Request.URL.Path, "slug", c.Param("slug"))
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	slug := c.Param("slug")
	sessionID := c.GetHeader("X-TractStack-Session-ID")

	var storyFragment *content.StoryFragmentNode
	var err error

	if slug == "" {
		storyFragment, err = h.storyFragmentService.GetHome(tenantCtx, sessionID)
	} else {
		storyFragment, err = h.storyFragmentService.GetBySlug(tenantCtx, slug)
		if err == nil && seesPage(c, storyFragment) {
			storyFragment = h.storyFragmentService.EnrichWithMetadata(tenantCtx, storyFragment, sessionID)
		}
	}

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if !seesPage(c, storyFragment) {
		c.JSON(http.StatusNotFound, gin.H{"error": "storyfragment not found"})
		return
	}

	h.logger.Content().Debug("=== HANDLER IMPRESSIONS DEBUG ===", "storyfragmentID", storyFragment.ID, "paneIDsCount", len(storyFragment.PaneIDs))

	var fragmentsData map[string]string
	if len(storyFragment.PaneIDs) > 0 {
		results, errors, err := h.fragmentService.GenerateFragmentBatch(
			tenantCtx, storyFragment.PaneIDs, sessionID, storyFragment.ID,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		fragmentsData = results

		if len(errors) > 0 {
			for paneID, errMsg := range errors {
				fragmentsData[paneID] = fmt.Sprintf(`<div class="error">Failed to load pane %s: %s</div>`, paneID, errMsg)
			}
		}
	} else {
		fragmentsData = make(map[string]string)
	}

	h.logger.Content().Debug("About to call GetImpressionsByPaneIDs", "paneIDsCount", len(storyFragment.PaneIDs))

	var impressions []map[string]any
	if len(storyFragment.PaneIDs) > 0 {
		impressions, err = h.storyFragmentService.GetImpressionsByPaneIDs(tenantCtx, storyFragment.PaneIDs)
		if err != nil {
			h.logger.Content().Debug("Failed to fetch impressions", "error", err.Error())
			impressions = []map[string]any{}
		} else {
			h.logger.Content().Debug("Successfully fetched impressions", "count", len(impressions))
		}
	} else {
		h.logger.Content().Debug("No pane IDs to fetch impressions for")
		impressions = []map[string]any{}
	}

	codeHookVisibility := h.calculateInitialCodeHookVisibility(tenantCtx, sessionID, storyFragment)

	h.logger.Content().Debug("Final impressions before response", "count", len(impressions), "impressions", impressions)

	response := gin.H{
		"id":                 storyFragment.ID,
		"title":              storyFragment.Title,
		"slug":               storyFragment.Slug,
		"paneIds":            storyFragment.PaneIDs,
		"codeHookTargets":    storyFragment.CodeHookTargets,
		"codeHookVisibility": codeHookVisibility,
		"menu":               storyFragment.Menu,
		"isHome":             storyFragment.IsHome,
		"isPublished":        storyFragment.IsPublished,
		"created":            storyFragment.Created,
		"fragments":          fragmentsData,
		"impressions":        impressions,
		"socialImagePath":    storyFragment.SocialImagePath,
	}

	// A striped page also carries its two colours and what the striping rule
	// needs to know about each pane. Any other page has neither field.
	stripePanes, err := h.storyFragmentService.StripePanes(tenantCtx, storyFragment)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if stripePanes != nil {
		response["striping"] = storyFragment.Meta[content.MetaKeyStriping]
		response["stripePanes"] = stripePanes
	}

	h.logger.Content().Info("Get story fragment personalized payload request completed", "slug", slug, "sessionId", sessionID, "paneCount", len(storyFragment.PaneIDs), "impressionCount", len(impressions), "duration", time.Since(start))
	h.logger.Perf().Info("Performance for GetStoryFragmentPersonalizedPayloadBySlug request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "slug", slug)

	c.JSON(http.StatusOK, response)
}

// UpdateStoryFragmentComplete updates a storyfragment with full payload
func (h *StoryFragmentHandlers) UpdateStoryFragmentComplete(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	start := time.Now()
	h.logger.Content().Debug("Received update storyfragment complete request", "method", c.Request.Method, "path", c.Request.URL.Path)

	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	storyFragmentID := c.Param("id")
	if storyFragmentID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "storyfragment ID is required"})
		return
	}

	var payload content.StoryFragmentCompletePayload
	if err := c.ShouldBindJSON(&payload); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body", "details": err.Error()})
		return
	}
	payload.ID = storyFragmentID
	if err := content.ValidateMeta(payload.Meta); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	h.logger.Content().Debug("UpdateStoryFragmentComplete received",
		"storyFragmentId", payload.ID,
		"paneIDsCount", len(payload.PaneIDs),
		"paneIDs", payload.PaneIDs)

	// Get existing StoryFragment to compare socialImagePath for cleanup
	existingFragment, err := h.storyFragmentService.GetByID(tenantCtx, storyFragmentID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get existing storyfragment", "details": err.Error()})
		return
	}

	// A copy of the stored value: the fragment may be the cached node.
	var storedSocialImagePath *string
	if existingFragment != nil && existingFragment.SocialImagePath != nil {
		stored := *existingFragment.SocialImagePath
		storedSocialImagePath = &stored
	}
	if err := checkSocialImagePath(tenantCtx.TenantID, payload.SocialImagePath, storedSocialImagePath); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Update the storyfragment
	if err := h.storyFragmentService.UpdateComplete(tenantCtx, &payload); err != nil {
		if respondReferenceError(c, err) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// Only once the page no longer points at it: remove the replaced OG image and its
	// thumbnails (a failed cleanup does not fail the save).
	cleaned, err := cleanupReplacedSocialImage(tenantCtx.TenantID, storedSocialImagePath, payload.SocialImagePath)
	if cleaned {
		if err != nil {
			h.logger.Content().Warn("Failed to cleanup old OG image", "error", err, "path", *storedSocialImagePath, "storyFragmentId", storyFragmentID)
		} else {
			h.logger.Content().Info("Cleaned up old OG image", "storyFragmentId", storyFragmentID, "oldPath", *storedSocialImagePath, "newPath", *payload.SocialImagePath)
		}
	}

	h.logger.Content().Info("Update storyfragment complete request completed", "storyFragmentId", payload.ID, "title", payload.Title, "slug", payload.Slug, "duration", time.Since(start))
	h.logger.Perf().Info("Performance for UpdateStoryFragmentComplete request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "storyFragmentId", payload.ID)

	c.JSON(http.StatusOK, gin.H{
		"message":         "storyfragment updated successfully",
		"storyFragmentId": payload.ID,
	})
}

// UpdateStoryFragmentSEO handles PUT /api/v1/nodes/storyfragments/:id/seo: the
// narrow save of a page's description, topics and social image. It changes
// those, whichever are sent, and the page's changed date, and nothing else.
// The whole-page save (.../complete) replaces a page's panes with what it is
// sent; a screen that lists many pages must never use it for this.
func (h *StoryFragmentHandlers) UpdateStoryFragmentSEO(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	id := c.Param("id")
	if id == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "storyfragment ID is required"})
		return
	}
	var update content.SEOUpdate
	if err := c.ShouldBindJSON(&update); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body", "details": err.Error()})
		return
	}
	if err := update.Valid(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	existing, err := h.storyFragmentService.GetByID(tenantCtx, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get existing storyfragment", "details": err.Error()})
		return
	}
	if existing == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "storyfragment not found"})
		return
	}
	// A copy of the stored value: the fragment may be the cached node.
	var stored *string
	if existing.SocialImagePath != nil {
		value := *existing.SocialImagePath
		stored = &value
	}
	if err := checkSocialImagePath(tenantCtx.TenantID, update.SocialImagePath, stored); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	found, err := tenantCtx.StoryFragmentRepo().UpdateSEO(tenantCtx.TenantID, id, update, time.Now().UTC())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !found {
		c.JSON(http.StatusNotFound, gin.H{"error": "storyfragment not found"})
		return
	}
	// Only once the page no longer points at it: remove the replaced image.
	if cleaned, err := cleanupReplacedSocialImage(tenantCtx.TenantID, stored, update.SocialImagePath); cleaned && err != nil {
		h.logger.Content().Warn("Failed to cleanup old OG image", "error", err, "storyFragmentId", id)
	}
	h.logger.Content().Info("Updated a page's search and share details", "storyFragmentId", id, "tenantId", tenantCtx.TenantID)
	c.JSON(http.StatusOK, gin.H{"message": "search and share details updated", "storyFragmentId": id})
}

// SetStoryFragmentPublished handles PUT /api/v1/nodes/storyfragments/:id/published:
// {"published": true} publishes a page, and false makes it a draft again. It writes
// nothing else. The home page cannot be made a draft.
func (h *StoryFragmentHandlers) SetStoryFragmentPublished(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	var request struct {
		Published *bool `json:"published"`
	}
	if err := c.ShouldBindJSON(&request); err != nil || request.Published == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "published must be true or false"})
		return
	}
	id := c.Param("id")
	found, err := h.storyFragmentService.SetPublished(tenantCtx, id, *request.Published)
	if errors.Is(err, services.ErrHomePageIsPublic) {
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !found {
		c.JSON(http.StatusNotFound, gin.H{"error": "storyfragment not found"})
		return
	}
	h.logger.Content().Info("Set whether a page is published", "storyFragmentId", id, "published", *request.Published, "tenantId", tenantCtx.TenantID)
	c.JSON(http.StatusOK, gin.H{"storyFragmentId": id, "isPublished": *request.Published})
}

func (h *StoryFragmentHandlers) calculateInitialCodeHookVisibility(tenantCtx *tenant.Context, sessionID string, storyFragment *content.StoryFragmentNode) map[string]any {
	return h.beliefRegistryService.ComputeCodeHookVisibility(tenantCtx, sessionID, storyFragment, nil)
}
