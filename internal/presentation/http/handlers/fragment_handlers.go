package handlers

import (
	"fmt"
	"net/http"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/rendering"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/templates"
	"github.com/gin-gonic/gin"
)

// Caps on the preview and batch routes; the per-pane node cap is services.MaxPreviewPaneNodes.
const (
	maxPreviewPanes      = 200
	maxPreviewTotalNodes = 50000
	maxBatchPaneIDs      = 200
)

// requireJSON answers 415 unless the request says it is JSON. A cross-site HTML form
// cannot send application/json, and ShouldBindJSON would parse its body anyway.
func requireJSON(c *gin.Context) bool {
	if c.ContentType() != "application/json" {
		c.JSON(http.StatusUnsupportedMediaType, gin.H{"error": "Content-Type must be application/json"})
		return false
	}
	return true
}

// FragmentHandlers handles HTTP requests for fragment endpoints
// This is a thin wrapper around FragmentService following the established pattern
type FragmentHandlers struct {
	fragmentService *services.FragmentService
	logger          *logging.ChanneledLogger
}

// NewFragmentHandlers creates a new fragment handlers instance
func NewFragmentHandlers(fragmentService *services.FragmentService, logger *logging.ChanneledLogger) *FragmentHandlers {
	return &FragmentHandlers{
		fragmentService: fragmentService,
		logger:          logger,
	}
}

// PreviewFromPayloadRequest represents the request body for preview generation
type PreviewFromPayloadRequest struct {
	Panes []PreviewPaneData `json:"panes"`
}

// PreviewPaneData represents the request body for standard preview generation
// Used by GeneratePreviewFromPayload (Standard Editor)
type PreviewPaneData struct {
	ID             string         `json:"id"`
	Title          string         `json:"title"`
	OptionsPayload map[string]any `json:"optionsPayload"`
}

// PreviewCreativePaneData represents the request body for AST-based preview generation
// Used by GenerateASTPreview (Creative Editor)
type PreviewCreativePaneData struct {
	ID               string                  `json:"id"`
	Title            string                  `json:"title"`
	Tree             []rendering.HTMLASTNode `json:"tree"`
	SimulateFrontend bool                    `json:"simulateFrontend"`
}

// GetPaneFragment handles GET /api/v1/fragments/panes/:id
func (h *FragmentHandlers) GetPaneFragment(c *gin.Context) {
	start := time.Now()
	h.logger.Content().Debug("Received get fragment request", "method", c.Request.Method, "path", c.Request.URL.Path)
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Tenant context not found"})
		return
	}

	// Extract path parameter
	paneID := c.Param("id")
	if paneID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Pane ID is required"})
		return
	}

	if !seesPane(c, paneID) {
		return
	}

	// Extract headers for personalization context
	sessionID := c.GetHeader("X-TractStack-Session-ID")
	storyfragmentID := c.GetHeader("X-StoryFragment-ID")

	// Generate fragment using service
	html, err := h.fragmentService.GenerateFragment(tenantCtx, paneID, sessionID, storyfragmentID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	h.logger.Content().Info("Get fragment request completed", "duration", time.Since(start))

	c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
	c.Header("Pragma", "no-cache")
	c.Header("Expires", "0")

	h.logger.Perf().Info("Performance for GetPaneFragment request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "paneId", paneID)
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(html))
}

// BatchFragmentRequest represents the request body for batch fragment operations
type BatchFragmentRequest struct {
	PaneIDs []string `json:"paneIds" binding:"required"`
}

// GetPaneFragmentBatch handles POST /api/v1/fragments/panes
func (h *FragmentHandlers) GetPaneFragmentBatch(c *gin.Context) {
	// Extract tenant context from middleware
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Tenant context not found"})
		return
	}

	start := time.Now()

	// Parse request body
	var req BatchFragmentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	// Validate pane IDs
	if len(req.PaneIDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "At least one pane ID is required"})
		return
	}
	if len(req.PaneIDs) > maxBatchPaneIDs {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("At most %d pane IDs are allowed", maxBatchPaneIDs)})
		return
	}

	// Extract headers for personalization context
	sessionID := c.GetHeader("X-TractStack-Session-ID")
	storyfragmentID := c.GetHeader("X-StoryFragment-ID")

	view, ok := visitorView(c)
	if !ok {
		return
	}

	// Generate fragments using service
	results, errors, err := h.fragmentService.GenerateFragmentBatch(
		tenantCtx, visiblePanes(view, req.PaneIDs), sessionID, storyfragmentID,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// Build response matching legacy format
	response := gin.H{
		"fragments": results,
	}

	// Include errors if any occurred
	if len(errors) > 0 {
		response["errors"] = errors
	}

	h.logger.Perf().Info("Performance for GetPaneFragmentBatch request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "paneCount", len(req.PaneIDs))
	c.JSON(http.StatusOK, response)
}

// GetPaneFragmentStatic handles GET /api/v1/fragments/panes/:id/static
// Cache-first, non-personalized fragment generation for context panes
func (h *FragmentHandlers) GetPaneFragmentStatic(c *gin.Context) {
	start := time.Now()
	h.logger.Content().Debug("Received get static pane fragment request", "method", c.Request.Method, "path", c.Request.URL.Path)

	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Tenant context not found"})
		return
	}

	// Extract path parameter
	paneID := c.Param("id")
	if paneID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Pane ID is required"})
		return
	}

	if !seesPane(c, paneID) {
		return
	}

	// Force static generation - no session/storyfragment context
	html, err := h.fragmentService.GenerateFragment(tenantCtx, paneID, "", "")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	h.logger.Content().Info("Get static fragment request completed", "duration", time.Since(start))

	c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
	c.Header("Pragma", "no-cache")
	c.Header("Expires", "0")

	h.logger.Perf().Info("Performance for GetPaneFragmentStatic request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "paneId", paneID)
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(html))
}

// GeneratePreviewFromPayload handles POST /api/v1/fragments/preview
// Uses PreviewPaneData with OptionsPayload (Map)
func (h *FragmentHandlers) GeneratePreviewFromPayload(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()

	if !requireJSON(c) {
		return
	}

	var req PreviewFromPayloadRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body", "details": err.Error()})
		return
	}

	if len(req.Panes) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "at least one pane is required"})
		return
	}
	if len(req.Panes) > maxPreviewPanes {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("at most %d panes are allowed", maxPreviewPanes)})
		return
	}
	totalNodes := 0
	for _, paneData := range req.Panes {
		totalNodes += services.PayloadNodeCount(paneData.OptionsPayload)
	}
	if totalNodes > maxPreviewTotalNodes {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("at most %d nodes are allowed in one request", maxPreviewTotalNodes)})
		return
	}

	results := make(map[string]string)
	errors := make(map[string]string)

	for _, paneData := range req.Panes {
		// Pass the options map directly to the service
		html, err := h.fragmentService.GenerateHTMLFromPayload(tenantCtx, paneData.ID, paneData.OptionsPayload)
		if err != nil {
			errors[paneData.ID] = err.Error()
			continue
		}
		results[paneData.ID] = html
	}

	response := gin.H{"fragments": results}
	if len(errors) > 0 {
		response["errors"] = errors
	}

	h.logger.Perf().Info("Performance for GeneratePreviewFromPayload request",
		"duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "paneCount", len(req.Panes))

	c.JSON(http.StatusOK, response)
}

// GenerateASTPreview handles POST /api/v1/fragments/ast-preview
// Uses PreviewCreativePaneData with Tree (AST)
func (h *FragmentHandlers) GenerateASTPreview(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()

	if !requireJSON(c) {
		return
	}

	// Use the new struct that expects "tree"
	var req PreviewCreativePaneData
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body", "details": err.Error()})
		return
	}

	// Create a minimal AST container for the service layer
	astPayload := &rendering.HTMLAST{
		Tree: req.Tree,
	}

	// Call the new AST-specific service method
	// If SimulateFrontend is true, we want 'isEditorPreview' to be false (render like live site)
	html, err := h.fragmentService.GenerateHTMLFromAST(tenantCtx, req.ID, astPayload, !req.SimulateFrontend)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	h.logger.Perf().Info("Performance for GenerateASTPreview request",
		"duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "paneId", req.ID)

	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(html))
}

// CreativeCheckResponse is the answer of POST /api/v1/fragments/ast-check: the
// pane as it will be served, what in it will be lost or out of the editor's
// reach, and the tree with everything the live page removes taken out, which is
// the tree the editor stores (templates.ServedTree).
type CreativeCheckResponse struct {
	HTML   string                  `json:"html"`
	Report templates.CreativeCheck `json:"report"`
	Tree   []rendering.HTMLASTNode `json:"tree"`
}

// CheckAST handles POST /api/v1/fragments/ast-check. It takes the body of
// ast-preview and answers with the same HTML, the report of
// templates.CheckCreativeTree and the tree of templates.ServedTree, so an editor
// step can show the first two before a creative pane is used and store the third.
func (h *FragmentHandlers) CheckAST(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()

	if !requireJSON(c) {
		return
	}

	var req PreviewCreativePaneData
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body", "details": err.Error()})
		return
	}

	html, err := h.fragmentService.GenerateHTMLFromAST(tenantCtx, req.ID, &rendering.HTMLAST{Tree: req.Tree}, !req.SimulateFrontend)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	h.logger.Perf().Info("Performance for CheckAST request",
		"duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "paneId", req.ID)

	c.JSON(http.StatusOK, CreativeCheckResponse{HTML: html, Report: templates.CheckCreativeTree(req.Tree), Tree: templates.ServedTree(req.Tree)})
}
