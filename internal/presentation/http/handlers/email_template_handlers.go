// Package handlers provides HTTP route handlers for the presentation layer.
package handlers

import (
	"errors"
	"html/template"
	"net/http"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// EmailTemplateHandlers provides REST endpoints for the parallel email builder UI.
type EmailTemplateHandlers struct {
	emailTemplateService *services.EmailTemplateService
	logger               *logging.ChanneledLogger
}

// NewEmailTemplateHandlers creates a new instance of EmailTemplateHandlers.
func NewEmailTemplateHandlers(
	emailTemplateService *services.EmailTemplateService,
	logger *logging.ChanneledLogger,
) *EmailTemplateHandlers {
	return &EmailTemplateHandlers{
		emailTemplateService: emailTemplateService,
		logger:               logger,
	}
}

// HandleListTemplates returns merged system + tenant email manifests (names and administrative titles).
func (h *EmailTemplateHandlers) HandleListTemplates(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		h.logger.System().Error("EMAIL ABORT: No tenant context found", "path", c.Request.URL.Path)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	templates, err := h.emailTemplateService.ListTemplates(tenantCtx.TenantID)
	if err != nil {
		h.logger.System().Error("Failed to list email templates", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list templates"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"data": templates})
}

// HandleGetTemplate fetches a specific template configuration, returning either the tenant override or the system fallback.
func (h *EmailTemplateHandlers) HandleGetTemplate(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	category, templateName, ok := emailTemplatePathParams(c)
	if !ok {
		return
	}

	template, err := h.emailTemplateService.GetTemplate(tenantCtx.TenantID, category, templateName)
	if err != nil {
		h.logger.System().Error("Failed to get email template", "error", err, "tenantId", tenantCtx.TenantID, "category", category, "template", templateName)
		c.JSON(http.StatusNotFound, gin.H{"error": "template not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"data": template})
}

// HandleSaveTemplate stores a modified email template configuration directly to the tenant's configuration directory.
func (h *EmailTemplateHandlers) HandleSaveTemplate(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	category, templateName, ok := emailTemplatePathParams(c)
	if !ok {
		return
	}

	var templateData services.EmailTemplate // Renamed to templateData to avoid shadowing the "html/template" package
	if err := c.ShouldBindJSON(&templateData); err != nil {
		h.logger.System().Warn("Invalid email template payload", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid payload structure"})
		return
	}

	siteURL := services.TenantSiteBase(tenantCtx)
	rawHTML, err := services.ParseEmailBlocks(templateData.Blocks, siteURL, map[string]any{})
	if err != nil {
		h.logger.System().Warn("Pre-flight validation failed: invalid blocks", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid template blocks"})
		return
	}

	if _, err := template.New("validate").Parse(rawHTML); err != nil {
		h.logger.System().Warn("Pre-flight validation failed: malformed HTML/template", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusBadRequest, gin.H{"error": "template compilation error"})
		return
	}

	if err := h.emailTemplateService.CheckImages(&templateData, map[string]any{}, siteURL); err != nil {
		if errors.Is(err, services.ErrEmailImageVariable) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "An image cannot use a variable. Remove the variable from the image, or put the link in a button."})
			return
		}
		h.logger.System().Warn("Pre-flight validation failed: image check", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusBadRequest, gin.H{"error": "template compilation error"})
		return
	}

	if err := h.emailTemplateService.SaveTemplate(tenantCtx.TenantID, category, templateName, &templateData); err != nil {
		h.logger.System().Error("Failed to save email template", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to persist template"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true})
}

// HandlePreviewTemplate takes an unsaved template and mock data to return a compiled HTML preview.
func (h *EmailTemplateHandlers) HandlePreviewTemplate(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	var req struct {
		Template services.EmailTemplate `json:"template"`
		Data     map[string]any         `json:"data"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		h.logger.System().Warn("Invalid email preview payload", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid payload structure"})
		return
	}

	subject, body, err := h.emailTemplateService.Compile(&req.Template, req.Data, tenantCtx.Config.BrandConfig, services.TenantSiteBase(tenantCtx))
	if errors.Is(err, services.ErrEmailImageVariable) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "An image cannot use a variable. Remove the variable from the image, or put the link in a button."})
		return
	}
	if err != nil {
		h.logger.System().Error("Failed to compile email preview", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to compile preview"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"subject": subject,
			"html":    body,
		},
	})
}

// emailTemplatePathParams reads and validates :category and :template before they
// reach the file system, as the recipe routes do. It answers 400 and returns false
// for a value that is not lowercase letters, digits and hyphens.
func emailTemplatePathParams(c *gin.Context) (string, string, bool) {
	category := c.Param("category")
	templateName := c.Param("template")
	if !services.IsValidRecipePathParam(category) || !services.IsValidRecipePathParam(templateName) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid template category or name"})
		return "", "", false
	}
	return category, templateName, true
}
