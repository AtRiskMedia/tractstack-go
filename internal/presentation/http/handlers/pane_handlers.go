// Package handlers provides HTTP handlers for pane endpoints
package handlers

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// BulkFilePaneRequest represents the request body for bulk file-pane relationship updates
type BulkFilePaneRequest struct {
	Relationships []struct {
		PaneID  string   `json:"paneId" binding:"required"`
		FileIDs []string `json:"fileIds"`
	} `json:"relationships" binding:"required"`
}

// PaneIDsRequest represents the request body for bulk pane loading
type PaneIDsRequest struct {
	PaneIDs []string `json:"paneIds" binding:"required"`
}

// BulkPaneRequest represents the request body for bulk pane processing
type BulkPaneRequest struct {
	Panes []map[string]interface{} `json:"panes" binding:"required"`
}

// PaneHandlers contains all pane-related HTTP handlers
type PaneHandlers struct {
	paneService *services.PaneService
	logger      *logging.ChanneledLogger
}

// NewPaneHandlers creates pane handlers with injected dependencies
func NewPaneHandlers(paneService *services.PaneService, logger *logging.ChanneledLogger) *PaneHandlers {
	return &PaneHandlers{
		paneService: paneService,
		logger:      logger,
	}
}

// BulkProcessPanes handles the creation and updating of multiple panes in a single request
func (h *PaneHandlers) BulkProcessPanes(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	start := time.Now()
	h.logger.Content().Debug("Received bulk process panes request", "method", c.Request.Method, "path", c.Request.URL.Path)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	var req BulkPaneRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body", "details": err.Error()})
		return
	}

	if len(req.Panes) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "panes array cannot be empty"})
		return
	}

	processedIDs, err := h.paneService.BulkProcessPanes(tenantCtx, req.Panes, c.Request)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	h.logger.Content().Info("Bulk process panes request completed", "processedCount", len(processedIDs), "duration", time.Since(start))
	h.logger.Perf().Info("Performance for BulkProcessPanes request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "paneCount", len(req.Panes))

	c.JSON(http.StatusOK, gin.H{
		"message":      "panes processed successfully",
		"processedIds": processedIDs,
	})
}

// GetAllPaneIDs returns all pane IDs using cache-first pattern
func (h *PaneHandlers) GetAllPaneIDs(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	start := time.Now()
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	paneIDs, err := h.paneService.GetAllIDs(tenantCtx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	view, ok := visitorView(c)
	if !ok {
		return
	}
	paneIDs = visiblePanes(view, paneIDs)

	h.logger.Content().Info("Get pane IDs request completed", "foundCount", len(paneIDs), "duration", time.Since(start))
	h.logger.Perf().Info("Performance for GetAllPaneIDs request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	c.JSON(http.StatusOK, gin.H{
		"paneIds": paneIDs,
		"count":   len(paneIDs),
	})
}

// GetPanesByIDs returns multiple panes by IDs using cache-first pattern
func (h *PaneHandlers) GetPanesByIDs(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	start := time.Now()
	h.logger.Content().Debug("Received get all pane IDs request", "method", c.Request.Method, "path", c.Request.URL.Path)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	var req PaneIDsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body", "details": err.Error()})
		return
	}

	if len(req.PaneIDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "paneIds array cannot be empty"})
		return
	}

	view, ok := visitorView(c)
	if !ok {
		return
	}
	panes, err := h.paneService.GetByIDs(tenantCtx, visiblePanes(view, req.PaneIDs))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	h.logger.Content().Info("Get panes by IDs request completed", "requestedCount", len(req.PaneIDs), "foundCount", len(panes), "duration", time.Since(start))
	h.logger.Perf().Info("Performance for GetPanesByIDs request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "requestedCount", len(req.PaneIDs))

	c.JSON(http.StatusOK, gin.H{
		"panes": panes,
		"count": len(panes),
	})
}

// GetPaneByID returns a specific pane by ID using cache-first pattern
func (h *PaneHandlers) GetPaneByID(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	start := time.Now()
	h.logger.Content().Debug("Received get pane by ID request", "method", c.Request.Method, "path", c.Request.URL.Path, "paneId", c.Param("id"))
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	paneID := c.Param("id")
	if paneID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "pane ID is required"})
		return
	}

	if !seesPane(c, paneID) {
		return
	}
	paneNode, err := h.paneService.GetByID(tenantCtx, paneID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if paneNode == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "pane not found"})
		return
	}

	h.logger.Content().Info("Get pane by ID request completed", "paneId", paneID, "found", paneNode != nil, "duration", time.Since(start))
	h.logger.Perf().Info("Performance for GetPaneByID request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "paneId", paneID)

	c.JSON(http.StatusOK, paneNode)
}

// GetPaneBySlug returns a specific pane by slug using cache-first pattern
func (h *PaneHandlers) GetPaneBySlug(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	start := time.Now()
	h.logger.Content().Debug("Received get pane by slug request", "method", c.Request.Method, "path", c.Request.URL.Path, "slug", c.Param("slug"))
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	slug := c.Param("slug")
	if slug == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "pane slug is required"})
		return
	}

	view, ok := visitorView(c)
	if !ok {
		return
	}
	if view != nil && !view.PaneSlug(slug) {
		c.JSON(http.StatusNotFound, gin.H{"error": "pane not found"})
		return
	}
	paneNode, err := h.paneService.GetBySlug(tenantCtx, slug)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if paneNode == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "pane not found"})
		return
	}

	h.logger.Content().Info("Get pane by slug request completed", "slug", slug, "found", paneNode != nil, "duration", time.Since(start))
	h.logger.Perf().Info("Performance for GetPaneBySlug request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "slug", slug)

	c.JSON(http.StatusOK, paneNode)
}

// GetContextPanes returns all context panes using cache-first pattern
func (h *PaneHandlers) GetContextPanes(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	start := time.Now()
	h.logger.Content().Debug("Received get context panes request", "method", c.Request.Method, "path", c.Request.URL.Path)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	contextPanes, err := h.paneService.GetContextPanes(tenantCtx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	h.logger.Content().Info("Get context panes request completed", "count", len(contextPanes), "duration", time.Since(start))
	h.logger.Perf().Info("Performance for GetContextPanes request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	c.JSON(http.StatusOK, gin.H{
		"contextPanes": contextPanes,
		"count":        len(contextPanes),
	})
}

// GetPaneTemplate returns a pane template in the same format as full-payload
func (h *PaneHandlers) GetPaneTemplate(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	start := time.Now()
	h.logger.Content().Debug("Received get pane template request", "method", c.Request.Method, "path", c.Request.URL.Path, "paneId", c.Param("id"))

	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	paneID := c.Param("id")
	if paneID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "pane ID is required"})
		return
	}

	if !seesPane(c, paneID) {
		return
	}
	templatePayload, err := h.paneService.GetPaneTemplate(tenantCtx, paneID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if templatePayload == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "pane not found"})
		return
	}

	h.logger.Content().Info("Get pane template request completed", "paneId", paneID, "duration", time.Since(start))
	h.logger.Perf().Info("Performance for GetPaneTemplate request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "paneId", paneID)

	c.JSON(http.StatusOK, templatePayload)
}

// BulkUpdateFilePaneRelationships handles bulk updates of file-pane relationships
func (h *PaneHandlers) BulkUpdateFilePaneRelationships(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	start := time.Now()
	h.logger.Content().Debug("Received bulk update file-pane relationships request", "method", c.Request.Method, "path", c.Request.URL.Path)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	var req BulkFilePaneRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body", "details": err.Error()})
		return
	}

	if len(req.Relationships) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "relationships array cannot be empty"})
		return
	}

	relationships := make(map[string][]string)
	for _, rel := range req.Relationships {
		relationships[rel.PaneID] = rel.FileIDs
	}

	if err := h.paneService.BulkUpdateFilePaneRelationships(tenantCtx, relationships); err != nil {
		if respondReferenceError(c, err) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	h.logger.Content().Info("Bulk update file-pane relationships completed", "paneCount", len(req.Relationships), "duration", time.Since(start))
	h.logger.Perf().Info("Performance for BulkUpdateFilePaneRelationships request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "paneCount", len(req.Relationships))

	c.JSON(http.StatusOK, gin.H{
		"message":   "file-pane relationships updated successfully",
		"paneCount": len(req.Relationships),
	})
}

// GetContextPaneFullPayload returns a context pane with full editorial payload
func (h *PaneHandlers) GetContextPaneFullPayload(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	start := time.Now()
	h.logger.Content().Debug("Received get context pane full payload request", "method", c.Request.Method, "path", c.Request.URL.Path, "slug", c.Param("slug"))
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	slug := c.Param("slug")
	if slug == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "context pane slug is required"})
		return
	}

	paneRepo := tenantCtx.PaneRepo()
	contextPane, err := paneRepo.FindBySlug(tenantCtx.TenantID, slug)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if contextPane == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "context pane not found"})
		return
	}

	if !contextPane.IsContextPane && getPrincipal(c) == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "context pane not found"})
		return
	}
	if !contextPane.IsContextPane {
		c.JSON(http.StatusBadRequest, gin.H{"error": "pane is not a context pane"})
		return
	}

	var allChildNodes []any

	if contextPane.OptionsPayload != nil {
		if nodes, exists := contextPane.OptionsPayload["nodes"]; exists {
			if nodesArray, ok := nodes.([]any); ok {
				allChildNodes = append(allChildNodes, nodesArray...)
			}
		}
	}

	cleanedPane := *contextPane
	cleanedPane.OptionsPayload = make(map[string]any)

	if contextPane.OptionsPayload != nil {
		for k, v := range contextPane.OptionsPayload {
			if k != "nodes" {
				cleanedPane.OptionsPayload[k] = v
			}
		}
	}

	withPaneMeta(c, []*content.PaneNode{&cleanedPane}, func(ids []string) (map[string]map[string]json.RawMessage, error) {
		return tenantCtx.PaneRepo().FindMeta(tenantCtx.TenantID, ids)
	})

	response := gin.H{
		"storyfragmentNodes": []*content.StoryFragmentNode{},
		"paneNodes":          []*content.PaneNode{&cleanedPane},
		"childNodes":         allChildNodes,
		"tractstackNodes":    []*content.TractStackNode{},
	}

	h.logger.Content().Info("Get context pane full payload request completed", "slug", slug, "found", contextPane != nil, "childNodeCount", len(allChildNodes), "duration", time.Since(start))
	h.logger.Perf().Info("Performance for GetContextPaneFullPayload request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "slug", slug)

	c.JSON(http.StatusOK, response)
}

// BulkDeletePanes handles the deletion of multiple panes
func (h *PaneHandlers) BulkDeletePanes(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	start := time.Now()
	h.logger.Content().Debug("Received bulk delete panes request", "method", c.Request.Method, "path", c.Request.URL.Path)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	var req PaneIDsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body", "details": err.Error()})
		return
	}

	if len(req.PaneIDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "paneIds array cannot be empty"})
		return
	}

	if err := h.paneService.BulkDelete(tenantCtx, req.PaneIDs); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	h.logger.Content().Info("Bulk delete panes request completed", "deletedCount", len(req.PaneIDs), "duration", time.Since(start))
	h.logger.Perf().Info("Performance for BulkDeletePanes request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "deletedCount", len(req.PaneIDs))

	c.JSON(http.StatusOK, gin.H{
		"message":      "panes deleted successfully",
		"deletedCount": len(req.PaneIDs),
	})
}

// UpdatePaneSEO handles PUT /api/v1/nodes/panes/:id/seo: the narrow save of a
// context page's description and social image. It changes those, whichever are
// sent, and the pane's changed date, and nothing else of the pane. A pane that
// is not a context pane has no address of its own, and is refused.
func (h *PaneHandlers) UpdatePaneSEO(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	id := c.Param("id")
	if id == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "pane ID is required"})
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
	if update.Topics != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "a context page has no topics"})
		return
	}

	_, storedPath, err := tenantCtx.PaneRepo().FindDetails(tenantCtx.TenantID, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	var stored *string
	if storedPath != "" {
		stored = &storedPath
	}
	if err := checkSocialImagePath(tenantCtx.TenantID, update.SocialImagePath, stored); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	found, err := tenantCtx.PaneRepo().UpdateSEO(tenantCtx.TenantID, id, update, time.Now().UTC())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !found {
		c.JSON(http.StatusNotFound, gin.H{"error": "context pane not found"})
		return
	}
	if cleaned, err := cleanupReplacedSocialImage(tenantCtx.TenantID, stored, update.SocialImagePath); cleaned && err != nil {
		h.logger.Content().Warn("Failed to cleanup old OG image", "error", err, "paneId", id)
	}
	h.logger.Content().Info("Updated a context page's search and share details", "paneId", id, "tenantId", tenantCtx.TenantID)
	c.JSON(http.StatusOK, gin.H{"message": "search and share details updated", "paneId": id})
}
