// Package handlers provides HTTP handlers for campaigns, the links an author shares.
package handlers

import (
	"errors"
	"net/http"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// CampaignHandlers contains the campaign HTTP handlers.
type CampaignHandlers struct {
	svc *services.CampaignService
}

// NewCampaignHandlers creates campaign handlers with injected dependencies.
func NewCampaignHandlers(svc *services.CampaignService) *CampaignHandlers {
	return &CampaignHandlers{svc: svc}
}

// respondCampaignError answers what the author can put right with a 400, and the rest
// with a 500.
func respondCampaignError(c *gin.Context, err error) {
	for _, refused := range []error{
		services.ErrCampaignName, services.ErrCampaignCode, services.ErrCampaignTaken,
		services.ErrCampaignPage, services.ErrCampaignPath,
	} {
		if errors.Is(err, refused) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}
	c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
}

// List handles GET /api/v1/admin/campaigns.
func (h *CampaignHandlers) List(c *gin.Context) {
	tenantCtx, ok := middleware.GetTenantContext(c)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	list, err := h.svc.List(tenantCtx)
	if err != nil {
		respondCampaignError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"campaigns": list})
}

// Create handles POST /api/v1/admin/campaigns.
func (h *CampaignHandlers) Create(c *gin.Context) {
	tenantCtx, ok := middleware.GetTenantContext(c)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	var req services.Campaign
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	campaign, err := h.svc.Create(tenantCtx, req)
	if err != nil {
		respondCampaignError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"campaign": campaign})
}

// Update handles PUT /api/v1/admin/campaigns/:id.
func (h *CampaignHandlers) Update(c *gin.Context) {
	tenantCtx, ok := middleware.GetTenantContext(c)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	var req services.Campaign
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	found, err := h.svc.Update(tenantCtx, c.Param("id"), req)
	if err != nil {
		respondCampaignError(c, err)
		return
	}
	if !found {
		c.JSON(http.StatusNotFound, gin.H{"error": "campaign not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
