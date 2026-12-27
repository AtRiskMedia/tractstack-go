// Package handlers provides HTTP handlers for a site's fonts.
package handlers

import (
	"errors"
	"io"
	"net/http"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/AtRiskMedia/tractstack-go/pkg/fonts"
	"github.com/gin-gonic/gin"
)

// FontHandlers contains the font HTTP handlers.
type FontHandlers struct {
	svc *services.FontService
}

// NewFontHandlers creates font handlers with injected dependencies.
func NewFontHandlers(svc *services.FontService) *FontHandlers {
	return &FontHandlers{svc: svc}
}

func fontTenant(c *gin.Context) (*tenant.Context, bool) {
	tenantCtx, ok := middleware.GetTenantContext(c)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
	}
	return tenantCtx, ok
}

func respondFont(c *gin.Context, body any, err error) {
	if err == nil {
		c.JSON(http.StatusOK, body)
		return
	}
	for _, refused := range []error{
		services.ErrFontUnknown, services.ErrFontFile, services.ErrFontSize, services.ErrFontName,
		services.ErrFontLimit, services.ErrFontInUse,
	} {
		if errors.Is(err, refused) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}
	if errors.Is(err, services.ErrFontSource) {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"error": "the fonts could not be saved"})
}

// CoreFile handles GET /api/v1/fonts/core/:file: a file of the core set, for the samples a
// font is chosen from. It belongs to no site, so any site's page may use it.
func (h *FontHandlers) CoreFile(c *gin.Context) {
	data, ok := fonts.Read(c.Param("file"))
	if !ok {
		c.Status(http.StatusNotFound)
		return
	}
	c.Header("Access-Control-Allow-Origin", "*")
	c.Header("Cache-Control", "public, max-age=86400")
	c.Data(http.StatusOK, "font/woff2", data)
}

// Options handles GET /api/v1/config/fonts.
func (h *FontHandlers) Options(c *gin.Context) {
	if tenantCtx, ok := fontTenant(c); ok {
		options, err := h.svc.Options(tenantCtx)
		respondFont(c, options, err)
	}
}

// Choose handles PUT /api/v1/config/fonts.
func (h *FontHandlers) Choose(c *gin.Context) {
	tenantCtx, ok := fontTenant(c)
	if !ok {
		return
	}
	var choice services.FontChoice
	if err := c.ShouldBindJSON(&choice); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	chosen, err := h.svc.Choose(tenantCtx, choice)
	respondFont(c, gin.H{"chosen": chosen}, err)
}

// Find handles GET /api/v1/config/fonts/find?q=.
func (h *FontHandlers) Find(c *gin.Context) {
	found, err := h.svc.Find(c.Request.Context(), c.Query("q"))
	respondFont(c, gin.H{"found": found}, err)
}

// Install handles POST /api/v1/config/fonts/install.
func (h *FontHandlers) Install(c *gin.Context) {
	tenantCtx, ok := fontTenant(c)
	if !ok {
		return
	}
	var request struct {
		ID string `json:"id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	family, err := h.svc.Install(c.Request.Context(), tenantCtx, request.ID)
	respondFont(c, gin.H{"family": family}, err)
}

// Upload handles POST /api/v1/config/fonts/upload: a form with the font's name and file.
func (h *FontHandlers) Upload(c *gin.Context) {
	tenantCtx, ok := fontTenant(c)
	if !ok {
		return
	}
	header, err := c.FormFile("file")
	if err != nil {
		respondFont(c, nil, services.ErrFontFile)
		return
	}
	file, err := header.Open()
	if err != nil {
		respondFont(c, nil, err)
		return
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, services.MaxFontBytes+1))
	if err != nil {
		respondFont(c, nil, err)
		return
	}
	family, err := h.svc.Upload(tenantCtx, c.PostForm("name"), data)
	respondFont(c, gin.H{"family": family}, err)
}

// Remove handles DELETE /api/v1/config/fonts/:id.
func (h *FontHandlers) Remove(c *gin.Context) {
	if tenantCtx, ok := fontTenant(c); ok {
		respondFont(c, gin.H{"success": true}, h.svc.Remove(tenantCtx, c.Param("id")))
	}
}
