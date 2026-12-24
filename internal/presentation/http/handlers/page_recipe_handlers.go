// Package handlers provides HTTP route handlers for the presentation layer.
package handlers

import (
	"errors"
	"net/http"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// PageRecipeHandlers provides REST endpoints for the page recipe editor.
type PageRecipeHandlers struct {
	pageRecipeService *services.PageRecipeService
	logger            *logging.ChanneledLogger
}

// NewPageRecipeHandlers creates a new instance of PageRecipeHandlers.
func NewPageRecipeHandlers(
	pageRecipeService *services.PageRecipeService,
	logger *logging.ChanneledLogger,
) *PageRecipeHandlers {
	return &PageRecipeHandlers{
		pageRecipeService: pageRecipeService,
		logger:            logger,
	}
}

// recipePathParams reads and validates :category and :name before they are
// used as file paths. It answers 400 itself when either is unsafe.
func (h *PageRecipeHandlers) recipePathParams(c *gin.Context) (string, string, bool) {
	category := c.Param("category")
	name := c.Param("name")
	if !services.IsValidRecipePathParam(category) || !services.IsValidRecipePathParam(name) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid recipe category or name"})
		return "", "", false
	}
	return category, name, true
}

// HandleListRecipes returns merged system + tenant recipe manifests (names and titles).
func (h *PageRecipeHandlers) HandleListRecipes(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	recipes, err := h.pageRecipeService.ListRecipes(tenantCtx.TenantID)
	if err != nil {
		h.logger.System().Error("Failed to list page recipes", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list recipes"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"data": recipes})
}

// HandleGetRecipe returns one recipe (the tenant's file or the system default)
// together with its validation result.
func (h *PageRecipeHandlers) HandleGetRecipe(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	category, name, ok := h.recipePathParams(c)
	if !ok {
		return
	}

	recipe, err := h.pageRecipeService.GetRecipe(tenantCtx.TenantID, category, name)
	if err != nil {
		if services.IsRecipeNotFound(err) {
			c.JSON(http.StatusNotFound, gin.H{"error": "recipe not found"})
			return
		}
		h.logger.System().Error("Failed to get page recipe", "error", err, "tenantId", tenantCtx.TenantID, "category", category, "name", name)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "the recipe file can't be read"})
		return
	}

	validation := h.pageRecipeService.Validate(tenantCtx, category, name, recipe)

	c.JSON(http.StatusOK, gin.H{"data": gin.H{"recipe": recipe, "validation": validation}})
}

// HandleSaveRecipe validates a recipe, then stores it in the tenant's
// configuration directory. With any validation error nothing is stored.
func (h *PageRecipeHandlers) HandleSaveRecipe(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	category, name, ok := h.recipePathParams(c)
	if !ok {
		return
	}

	var recipe services.PageRecipe
	if err := c.ShouldBindJSON(&recipe); err != nil {
		h.logger.System().Warn("Invalid page recipe payload", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid payload structure"})
		return
	}

	validation := h.pageRecipeService.Validate(tenantCtx, category, name, &recipe)
	if validation.HasErrors() {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "validation failed",
			"data":  gin.H{"validation": validation},
		})
		return
	}

	if err := h.pageRecipeService.SaveRecipe(tenantCtx.TenantID, category, name, &recipe); err != nil {
		h.logger.System().Error("Failed to save page recipe", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to persist recipe"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"data": gin.H{"validation": validation}})
}

// HandleDeleteRecipe removes a tenant recipe. A system default can't be deleted.
func (h *PageRecipeHandlers) HandleDeleteRecipe(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	category, name, ok := h.recipePathParams(c)
	if !ok {
		return
	}

	if err := h.pageRecipeService.DeleteRecipe(tenantCtx.TenantID, category, name); err != nil {
		switch {
		case services.IsDefaultRecipe(err):
			c.JSON(http.StatusBadRequest, gin.H{"error": "A default recipe can't be deleted"})
		case services.IsRecipeNotFound(err):
			c.JSON(http.StatusNotFound, gin.H{"error": "recipe not found"})
		default:
			h.logger.System().Error("Failed to delete page recipe", "error", err, "tenantId", tenantCtx.TenantID, "category", category, "name", name)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete recipe"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true})
}

// HandlePreviewSection test-runs one section's prompt against sample values.
// Nothing is saved.
func (h *PageRecipeHandlers) HandlePreviewSection(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	var req services.RecipePreviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		h.logger.System().Warn("Invalid recipe preview payload", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid payload structure"})
		return
	}

	result, err := h.pageRecipeService.PreviewSection(tenantCtx, &req)
	if err != nil {
		var requestErr *services.RecipeRequestError
		if errors.As(err, &requestErr) {
			c.JSON(requestErr.Status, gin.H{"error": requestErr.Message})
			return
		}
		if respondLLMError(c, err) {
			return
		}
		h.logger.System().Error("Recipe preview failed", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"data": result})
}

// HandleRunSection generates the copy of one instance of a recipe section for
// a video. Nothing is saved.
func (h *PageRecipeHandlers) HandleRunSection(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	var req services.RecipeRunRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		h.logger.System().Warn("Invalid recipe run payload", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid payload structure"})
		return
	}

	result, err := h.pageRecipeService.RunSection(tenantCtx, &req)
	if err != nil {
		var requestErr *services.RecipeRequestError
		if errors.As(err, &requestErr) {
			c.JSON(requestErr.Status, gin.H{"error": requestErr.Message})
			return
		}
		if respondLLMError(c, err) {
			return
		}
		h.logger.System().Error("Recipe run failed", "error", err, "tenantId", tenantCtx.TenantID, "recipe", req.Recipe, "sectionId", req.SectionID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"data": result})
}

// HandleInputHashes returns the current input hash of each named instance of a
// recipe run against a video: what its copy would be written from now. It calls
// no model and saves nothing.
func (h *PageRecipeHandlers) HandleInputHashes(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	var req services.RecipeInputHashesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		h.logger.System().Warn("Invalid recipe input-hashes payload", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid payload structure"})
		return
	}

	hashes, err := h.pageRecipeService.InputHashes(tenantCtx, &req)
	if err != nil {
		var requestErr *services.RecipeRequestError
		if errors.As(err, &requestErr) {
			c.JSON(requestErr.Status, gin.H{"error": requestErr.Message})
			return
		}
		h.logger.System().Error("Recipe input hashes failed", "error", err, "tenantId", tenantCtx.TenantID, "recipe", req.Recipe)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"data": gin.H{"hashes": hashes}})
}
