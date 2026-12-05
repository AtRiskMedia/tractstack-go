package handlers

import (
	"errors"
	"net/http"
	"strings"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// PostCodewordForgot handles POST /api/v1/auth/codeword/forgot. It always answers 200
// with the same body. Every request counts against the lead limiter, which caps the
// reset emails one address can ask for; a limited request answers as any other.
func (h *VisitHandlers) PostCodewordForgot(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	var body struct {
		Email string `json:"email"`
	}
	_ = c.ShouldBindJSON(&body)
	identity := normaliseIdentity(body.Email)
	if ok, _ := leadLimiter.Check(tenantCtx.TenantID, c.ClientIP(), identity); !ok {
		c.JSON(http.StatusOK, gin.H{"success": true})
		return
	}
	leadLimiter.Fail(tenantCtx.TenantID, c.ClientIP(), identity)
	h.authService.RequestCodewordReset(body.Email, tenantCtx, tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleResend))
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// GetCodewordTokenStatus handles GET /api/v1/auth/codeword/token?token=. A refused token
// counts against the lead limiter.
func (h *VisitHandlers) GetCodewordTokenStatus(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	token := strings.TrimSpace(c.Query("token"))
	if token == "" {
		c.JSON(http.StatusBadRequest, gin.H{"valid": false})
		return
	}
	if ok, retryAfter := leadLimiter.Check(tenantCtx.TenantID, c.ClientIP(), token); !ok {
		tooManyAttempts(c, retryAfter, gin.H{"valid": false})
		return
	}
	valid := h.authService.CodewordTokenStatus(token, tenantCtx)
	if !valid {
		leadLimiter.Fail(tenantCtx.TenantID, c.ClientIP(), token)
	}
	c.JSON(http.StatusOK, gin.H{"valid": valid})
}

// PostCodewordReset handles POST /api/v1/auth/codeword/reset ({token, codeword,
// sessionId}). It sets the new codeword and signs the lead in, answering as a codeword
// sign-in does. A refused reset counts against the lead limiter.
func (h *VisitHandlers) PostCodewordReset(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	var body struct {
		Token     string `json:"token" binding:"required"`
		Codeword  string `json:"codeword"`
		SessionID string `json:"sessionId" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || !security.ValidSessionID(body.SessionID) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid request"})
		return
	}
	token := strings.TrimSpace(body.Token)
	if ok, retryAfter := leadLimiter.Check(tenantCtx.TenantID, c.ClientIP(), token); !ok {
		tooManyAttempts(c, retryAfter, gin.H{"success": false, "error": "Too many attempts"})
		return
	}
	lead, err := h.authService.ConsumeCodewordReset(token, body.Codeword, tenantCtx)
	if err != nil {
		leadLimiter.Fail(tenantCtx.TenantID, c.ClientIP(), token)
		message := "This link is invalid or has expired."
		switch {
		case errors.Is(err, services.ErrCodewordRequired):
			message = "Choose a codeword."
		case !errors.Is(err, services.ErrCodewordResetInvalid):
			message = "Your codeword could not be saved. Please try again."
		}
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": message})
		return
	}
	result := h.leadSignIn(tenantCtx, lead, body.Codeword, body.SessionID)
	if !result.Success {
		c.JSON(http.StatusInternalServerError, result)
		return
	}
	c.JSON(http.StatusOK, result)
}
