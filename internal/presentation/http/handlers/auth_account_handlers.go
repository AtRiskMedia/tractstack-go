package handlers

import (
	"net/http"
	"strings"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// GetMe returns the current principal's account fields.
func (h *AuthHandlers) GetMe(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	p := getPrincipal(c)
	if p == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}
	admin, err := tenantCtx.AdminRepo().FindByID(p.Sub)
	if err != nil || admin == nil {
		c.JSON(http.StatusOK, gin.H{
			"sub":                p.Sub,
			"username":           p.Username,
			"email":              p.Email,
			"displayName":        p.Name,
			"role":               p.Role,
			"isMain":             p.IsMain,
			"mustChangePassword": p.MustChangePassword,
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"sub":                admin.ID,
		"username":           admin.Username,
		"email":              admin.Email,
		"displayName":        admin.DisplayName,
		"role":               admin.Role,
		"isMain":             admin.IsMain,
		"mustChangePassword": admin.MustChangePassword,
	})
}

// PutMe updates the current user's display name and email. It needs the caller's
// current password, and when the email changed it issues the new session, since the old
// one no longer validates.
func (h *AuthHandlers) PutMe(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	p := getPrincipal(c)
	if p == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}
	var body struct {
		DisplayName     *string `json:"displayName"`
		Email           *string `json:"email"`
		CurrentPassword string  `json:"currentPassword"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}
	svc := services.NewAdminAccountService(h.logger, h.authService)
	admin, emailChanged, err := svc.UpdateMe(p, body.DisplayName, body.Email, body.CurrentPassword, tenantCtx)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	response := gin.H{
		"sub":                admin.ID,
		"username":           admin.Username,
		"email":              admin.Email,
		"displayName":        admin.DisplayName,
		"role":               admin.Role,
		"isMain":             admin.IsMain,
		"mustChangePassword": admin.MustChangePassword,
	}
	if emailChanged {
		token, err := h.authService.MintTokenForPrincipal(p, tenantCtx)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Token generation failed"})
			return
		}
		setAuthCookie(c, tenantCtx, admin.Role, token)
	}
	c.JSON(http.StatusOK, response)
}

// PostChangePassword changes the current user's password and re-sets the cookie.
func (h *AuthHandlers) PostChangePassword(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	p := getPrincipal(c)
	if p == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}
	var body struct {
		CurrentPassword string `json:"currentPassword" binding:"required"`
		NewPassword     string `json:"newPassword" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}
	token, err := h.authService.ChangeOwnPassword(p, body.CurrentPassword, body.NewPassword, tenantCtx)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	setAuthCookie(c, tenantCtx, p.Role, token)
	c.JSON(http.StatusOK, gin.H{"success": true, "token": token})
}

// DeleteMe deletes the caller's own account (non-main only).
func (h *AuthHandlers) DeleteMe(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	p := getPrincipal(c)
	svc := services.NewAdminAccountService(h.logger, h.authService)
	if err := svc.DeleteSelf(p, tenantCtx); err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return
	}
	clearAuthCookies(c, tenantCtx)
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// PostForgotPassword always returns 200.
func (h *AuthHandlers) PostForgotPassword(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	var body struct {
		Email string `json:"email"`
	}
	_ = c.ShouldBindJSON(&body)
	// A reset request has no outcome to judge, so each one counts: this caps the reset
	// emails one address can ask for. A limited request answers as any other.
	identity := normaliseIdentity(body.Email)
	if ok, _ := authLimiter.Check(tenantCtx.TenantID, c.ClientIP(), identity); !ok {
		c.JSON(http.StatusOK, gin.H{"success": true})
		return
	}
	authLimiter.Fail(tenantCtx.TenantID, c.ClientIP(), identity)
	h.authService.RequestPasswordReset(body.Email, tenantCtx, tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleResend))
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// PostResetPassword consumes a reset token (no cookie).
func (h *AuthHandlers) PostResetPassword(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	var body struct {
		Token       string `json:"token" binding:"required"`
		NewPassword string `json:"newPassword" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}
	identity := strings.TrimSpace(body.Token)
	if ok, retryAfter := authLimiter.Check(tenantCtx.TenantID, c.ClientIP(), identity); !ok {
		tooManyAttempts(c, retryAfter, gin.H{"error": "Too many attempts"})
		return
	}
	if err := h.authService.ConsumePasswordReset(body.Token, body.NewPassword, tenantCtx); err != nil {
		authLimiter.Fail(tenantCtx.TenantID, c.ClientIP(), identity)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// GetPasswordTokenStatus checks a reset token.
func (h *AuthHandlers) GetPasswordTokenStatus(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	token := c.Query("token")
	if token == "" {
		c.JSON(http.StatusBadRequest, gin.H{"valid": false})
		return
	}
	identity := strings.TrimSpace(token)
	if ok, retryAfter := authLimiter.Check(tenantCtx.TenantID, c.ClientIP(), identity); !ok {
		tooManyAttempts(c, retryAfter, gin.H{"valid": false})
		return
	}
	valid, purpose := h.authService.PasswordTokenStatus(token, tenantCtx)
	if !valid {
		authLimiter.Fail(tenantCtx.TenantID, c.ClientIP(), identity)
	}
	c.JSON(http.StatusOK, gin.H{"valid": valid, "purpose": purpose})
}
