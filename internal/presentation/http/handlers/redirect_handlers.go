// Package handlers provides HTTP handlers for the redirects for moved pages.
package handlers

import (
	"errors"
	"net/http"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// RedirectHandlers contains the redirect HTTP handlers.
type RedirectHandlers struct {
	svc    *services.RedirectService
	logger *logging.ChanneledLogger
}

// NewRedirectHandlers creates redirect handlers with injected dependencies.
func NewRedirectHandlers(svc *services.RedirectService, logger *logging.ChanneledLogger) *RedirectHandlers {
	return &RedirectHandlers{svc: svc, logger: logger}
}

type addRedirectRequest struct {
	FromSlug string `json:"fromSlug" binding:"required"`
	ToSlug   string `json:"toSlug" binding:"required"`
}

// Resolve handles GET /api/v1/redirects/:slug: the slug an old page slug moved to.
func (h *RedirectHandlers) Resolve(c *gin.Context) {
	tenantCtx, ok := middleware.GetTenantContext(c)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	to, err := h.svc.Resolve(tenantCtx, c.Param("slug"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if to == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "redirect not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"toSlug": to})
}

// List handles GET /api/v1/admin/redirects.
func (h *RedirectHandlers) List(c *gin.Context) {
	tenantCtx, ok := middleware.GetTenantContext(c)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	list, err := h.svc.List(tenantCtx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"redirects": list})
}

// Add handles POST /api/v1/admin/redirects.
func (h *RedirectHandlers) Add(c *gin.Context) {
	tenantCtx, ok := middleware.GetTenantContext(c)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	var req addRedirectRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "fromSlug and toSlug are required"})
		return
	}
	rd, err := h.svc.Add(tenantCtx, req.FromSlug, req.ToSlug)
	if err != nil {
		if errors.Is(err, services.ErrRedirectSlug) || errors.Is(err, services.ErrRedirectSelf) ||
			errors.Is(err, services.ErrRedirectShadow) || errors.Is(err, services.ErrRedirectNoTarget) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"redirect": rd})
}

// Delete handles DELETE /api/v1/admin/redirects/:slug.
func (h *RedirectHandlers) Delete(c *gin.Context) {
	tenantCtx, ok := middleware.GetTenantContext(c)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	found, err := h.svc.Delete(tenantCtx, c.Param("slug"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !found {
		c.JSON(http.StatusNotFound, gin.H{"error": "redirect not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
