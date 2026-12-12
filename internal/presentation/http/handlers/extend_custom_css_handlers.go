package handlers

import (
	"errors"
	"net/http"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// ExtendCustomCSSHandlers serves /api/v1/extend/custom-css.
type ExtendCustomCSSHandlers struct {
	service *services.ExtendCustomCSSService
	logger  *logging.ChanneledLogger
}

// NewExtendCustomCSSHandlers constructs custom.css handlers.
func NewExtendCustomCSSHandlers(
	service *services.ExtendCustomCSSService,
	logger *logging.ChanneledLogger,
) *ExtendCustomCSSHandlers {
	return &ExtendCustomCSSHandlers{
		service: service,
		logger:  logger,
	}
}

func (h *ExtendCustomCSSHandlers) writeError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, services.ErrCustomCSSNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, services.ErrCustomCSSTooLarge):
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": err.Error()})
	case errors.Is(err, services.ErrCustomCSSNotText):
		c.JSON(http.StatusUnsupportedMediaType, gin.H{"error": err.Error()})
	case errors.Is(err, services.ErrCustomCSSConflict):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	default:
		h.logger.System().Error("extend custom.css error", "error", err.Error(), "path", c.Request.URL.Path)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
	}
}

// Get handles GET /api/v1/extend/custom-css
func (h *ExtendCustomCSSHandlers) Get(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	content, mtime, hash, err := h.service.Get(tenantCtx.TenantID)
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"path":    services.CustomCSSPublicPath,
		"content": content,
		"mtime":   mtime,
		"hash":    hash,
	})
}

type putCustomCSSBody struct {
	Content *string `json:"content" binding:"required"`
	// BaseHash is the hash from the GET the editor loaded; when set, a file changed
	// since then is refused with 409 instead of overwritten.
	BaseHash string `json:"baseHash"`
}

// Put handles PUT /api/v1/extend/custom-css
func (h *ExtendCustomCSSHandlers) Put(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	var body putCustomCSSBody
	if err := c.ShouldBindJSON(&body); err != nil || body.Content == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "content required"})
		return
	}
	stylesVer, hash, err := h.service.PutIfMatch(tenantCtx, *body.Content, body.BaseHash)
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "stylesVer": stylesVer, "hash": hash})
}
