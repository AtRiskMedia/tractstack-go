// Package handlers provides HTTP handlers for orphan analysis endpoints
package handlers

import (
	"net/http"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// OrphanAnalysisHandlers contains all orphan analysis-related HTTP handlers
type OrphanAnalysisHandlers struct {
	orphanAnalysisService *services.OrphanAnalysisService
	logger                *logging.ChanneledLogger
}

// NewOrphanAnalysisHandlers creates orphan analysis handlers with injected dependencies
func NewOrphanAnalysisHandlers(orphanAnalysisService *services.OrphanAnalysisService, logger *logging.ChanneledLogger) *OrphanAnalysisHandlers {
	return &OrphanAnalysisHandlers{
		orphanAnalysisService: orphanAnalysisService,
		logger:                logger,
	}
}

// GetOrphanAnalysis handles GET /api/v1/admin/orphan-analysis
func (h *OrphanAnalysisHandlers) GetOrphanAnalysis(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()
	h.logger.Content().Debug("Received get orphan analysis request", "method", c.Request.Method, "path", c.Request.URL.Path)

	// Get client's ETag for cache validation
	clientETag := c.GetHeader("If-None-Match")
	payload, etag, err := h.orphanAnalysisService.GetOrphanAnalysis(tenantCtx, clientETag, tenantCtx.CacheManager)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// Set ETag header if available
	if etag != "" {
		c.Header("ETag", etag)
		c.Header("Cache-Control", "private, must-revalidate")
	}

	// No payload means the client's If-None-Match matched: its copy is current. A
	// browser then hands its cached copy to fetch; a 200 would have to carry a body.
	if payload == nil {
		c.Status(http.StatusNotModified)
		return
	}

	h.logger.Content().Info("Get orphan analysis request completed", "duration", time.Since(start))
	h.logger.Perf().Info("Performance for GetOrphanAnalysis request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	c.JSON(http.StatusOK, payload)
}
