// Package handlers provides HTTP request handlers for the presentation layer.
package handlers

import (
	"net/http"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

// LookupLeadRequest contains the email for the frictionless lead lookup
type LookupLeadRequest struct {
	Email string `json:"email" binding:"required,email"`
}

// AuthHandlers contains all authentication-related HTTP handlers
type AuthHandlers struct {
	authService *services.AuthService
	logger      *logging.ChanneledLogger
}

// VerifyLeadRequest contains auth fields for lead verification request
type VerifyLeadRequest struct {
	Email    string `json:"email" binding:"required,email"`
	Codeword string `json:"codeword" binding:"required"`
}

// LoginRequest represents the structure for login requests
type LoginRequest struct {
	Password string `json:"password" binding:"required"`
}

// LoginResponse represents the response structure for login requests
type LoginResponse struct {
	Success bool   `json:"success"`
	Role    string `json:"role,omitempty"`
	Token   string `json:"token,omitempty"`
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
}

// AuthStatusResponse represents the response structure for auth status requests
type AuthStatusResponse struct {
	Authenticated bool      `json:"authenticated"`
	Method        string    `json:"method,omitempty"`
	Role          string    `json:"role,omitempty"`
	TenantID      string    `json:"tenantId,omitempty"`
	ExpiresAt     time.Time `json:"expiresAt,omitempty"`
}

// RefreshTokenResponse represents the response structure for token refresh requests
type RefreshTokenResponse struct {
	Success bool   `json:"success"`
	Role    string `json:"role,omitempty"`
	Token   string `json:"token,omitempty"`
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
}

// NewAuthHandlers creates auth handlers with injected dependencies
func NewAuthHandlers(authService *services.AuthService, logger *logging.ChanneledLogger) *AuthHandlers {
	return &AuthHandlers{
		authService: authService,
		logger:      logger,
	}
}

// GetDecodeProfile handles GET /api/v1/auth/profile/decode - decodes and validates profile JWT tokens
func (h *AuthHandlers) GetDecodeProfile(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()
	h.logger.Auth().Debug("Received decode profile request", "method", c.Request.Method, "path", c.Request.URL.Path, "tenantId", tenantCtx.TenantID)

	// Get Authorization header
	authHeader := c.GetHeader("Authorization")
	if authHeader == "" || len(authHeader) < 7 || authHeader[:7] != "Bearer " {
		h.logger.Auth().Debug("Decode profile request with no valid authorization header", "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusOK, gin.H{"profile": nil})
		return
	}

	token := authHeader[7:]

	// Use auth service to decode the profile token
	result := h.authService.DecodeProfileToken(token, tenantCtx)

	if !result.Valid {
		h.logger.Auth().Debug("Profile token decode failed or invalid", "tenantId", tenantCtx.TenantID, "duration", time.Since(start))
		c.JSON(http.StatusOK, gin.H{"profile": nil})
		return
	}

	h.logger.Auth().Info("Profile token decoded successfully", "tenantId", tenantCtx.TenantID, "hasProfile", result.Profile != nil, "duration", time.Since(start))
	h.logger.Perf().Info("Performance for GetDecodeProfile request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	c.JSON(http.StatusOK, gin.H{"profile": result.Profile})
}

// GetAuthStatus handles GET /api/v1/auth/status - checks current authentication status
func (h *AuthHandlers) GetAuthStatus(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()
	h.logger.Auth().Debug("Received auth status request", "method", c.Request.Method, "path", c.Request.URL.Path, "tenantId", tenantCtx.TenantID)

	token := extractAuthToken(c, tenantCtx.TenantID)
	authMethod := ""
	if c.GetHeader("Authorization") != "" {
		authMethod = "bearer"
	} else if token != "" {
		authMethod = "cookie"
	}
	p, authenticated := h.authService.ValidateTokenWithRolesPrincipal(token, tenantCtx, []string{"admin", "editor"})
	if !authenticated {
		authMethod = ""
	}

	response := gin.H{
		"authenticated": authenticated,
		"method":        authMethod,
	}

	if authenticated && p != nil {
		response["role"] = p.Role
		response["tenantId"] = tenantCtx.TenantID
		response["sub"] = p.Sub
		response["email"] = p.Email
		response["username"] = p.Username
		response["isMain"] = p.IsMain
		response["mustChangePassword"] = p.MustChangePassword
	}

	h.logger.Auth().Info("Auth status check completed", "tenantId", tenantCtx.TenantID, "authenticated", authenticated, "method", authMethod, "duration", time.Since(start))
	h.logger.Perf().Info("Performance for GetAuthStatus request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	c.JSON(http.StatusOK, response)
}

// AuthMiddleware provides general authentication middleware for admin or editor
func (h *AuthHandlers) AuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantCtx, exists := middleware.GetTenantContext(c)
		if !exists {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
			c.Abort()
			return
		}

		p, ok := resolvePrincipal(h, c, tenantCtx, []string{"admin", "editor"})
		if !ok {
			h.logger.Auth().Warn("Unauthorized access attempt", "tenantId", tenantCtx.TenantID, "path", c.Request.URL.Path)
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
			c.Abort()
			return
		}
		if mustChangeBlocked(c, p) {
			return
		}
		setPrincipal(c, p)
		c.Next()
	}
}

// AdminOnlyMiddleware provides admin-only authentication middleware
func (h *AuthHandlers) AdminOnlyMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantCtx, exists := middleware.GetTenantContext(c)
		if !exists {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
			c.Abort()
			return
		}

		p, ok := resolvePrincipal(h, c, tenantCtx, []string{"admin"})
		if !ok {
			h.logger.Auth().Warn("Unauthorized admin access attempt", "tenantId", tenantCtx.TenantID, "path", c.Request.URL.Path)
			c.JSON(http.StatusForbidden, gin.H{"error": "Admin access required"})
			c.Abort()
			return
		}
		if mustChangeBlocked(c, p) {
			return
		}
		setPrincipal(c, p)
		c.Next()
	}
}

// AaiAuthMiddleware provides specific authentication for the aai endpoint.
// It allows access for EITHER a standard admin/editor user OR a request
// from the sandbox proxy authenticated with a shared secret.
func (h *AuthHandlers) AaiAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantCtx, exists := middleware.GetTenantContext(c)
		if !exists {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
			c.Abort()
			return
		}

		// Path 1: the tenant's admin or editor session cookie (cookie only: the
		// Authorization header carries the sandbox secret, not a JWT).
		// This authenticates a real user logged into the editor.
		if token, _ := authCookieToken(c, tenantCtx.TenantID); token != "" {
			if p, ok := h.authService.ValidateTokenWithRolesPrincipal(token, tenantCtx, []string{"admin", "editor"}); ok {
				if mustChangeBlocked(c, p) {
					return
				}
				c.Next()
				return
			}
		}

		// Path 2: Check for the sandbox proxy's shared secret in the Authorization header.
		// This authenticates the server-to-server request from the Astro BFF.
		authHeader := c.GetHeader("Authorization")
		if len(authHeader) > 7 && strings.HasPrefix(authHeader, "Bearer ") {
			token := authHeader[7:]
			// The secret must be configured on the server and must match the token.
			if config.SandboxSecret != "" && token == config.SandboxSecret {
				c.Next()
				return
			}
		}

		// If neither authentication path succeeded, deny access.
		h.logger.Auth().Warn("Unauthorized aai access attempt", "tenantId", tenantCtx.TenantID, "path", c.Request.URL.Path)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		c.Abort()
	}
}

// PostLogin handles POST /api/v1/auth/login - admin/editor authentication
func (h *AuthHandlers) PostLogin(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()
	h.logger.Auth().Debug("Received login request", "method", c.Request.Method, "path", c.Request.URL.Path, "tenantId", tenantCtx.TenantID)

	var loginReq struct {
		Username string `json:"username" binding:"required"`
		Password string `json:"password" binding:"required"`
	}

	if err := c.ShouldBindJSON(&loginReq); err != nil {
		h.logger.Auth().Error("Login request JSON binding failed", "tenantId", tenantCtx.TenantID, "error", err.Error())
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}

	clientIP := c.ClientIP()
	identity := normaliseIdentity(loginReq.Username)
	if ok, retryAfter := authLimiter.Check(tenantCtx.TenantID, clientIP, identity); !ok {
		tooManyAttempts(c, retryAfter, gin.H{"error": "Too many attempts"})
		return
	}

	result := h.authService.AuthenticateAdminUsername(loginReq.Username, loginReq.Password, tenantCtx)

	if !result.Success {
		authLimiter.Fail(tenantCtx.TenantID, clientIP, identity)
		h.logger.Auth().Warn("Login attempt failed", "tenantId", tenantCtx.TenantID, "clientIP", clientIP, "error", result.Error, "duration", time.Since(start))
		h.logger.Perf().Info("Performance for PostLogin request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", false)

		c.JSON(http.StatusUnauthorized, gin.H{"error": result.Error})
		return
	}

	authLimiter.Succeed(tenantCtx.TenantID, clientIP, identity)
	setAuthCookie(c, tenantCtx, result.Role, result.Token)

	h.logger.Auth().Info("Login successful", "tenantId", tenantCtx.TenantID, "role", result.Role, "domain", authCookieDomain(tenantCtx), "duration", time.Since(start))
	h.logger.Perf().Info("Performance for PostLogin request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	// No token in the body: the browser calls this route directly, and the session
	// lives only in the HttpOnly cookie.
	resp := gin.H{
		"status": "ok",
		"role":   result.Role,
	}
	if result.Principal != nil {
		resp["mustChangePassword"] = result.Principal.MustChangePassword
		resp["isMain"] = result.Principal.IsMain
		resp["sub"] = result.Principal.Sub
		resp["email"] = result.Principal.Email
	}
	c.JSON(http.StatusOK, resp)
}

// PostLogout handles POST /api/v1/auth/logout - clears authentication cookies
func (h *AuthHandlers) PostLogout(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()
	h.logger.Auth().Debug("Received logout request", "method", c.Request.Method, "path", c.Request.URL.Path, "tenantId", tenantCtx.TenantID)

	clearAuthCookies(c, tenantCtx)

	h.logger.Auth().Info("Logout completed", "tenantId", tenantCtx.TenantID, "domain", authCookieDomain(tenantCtx), "duration", time.Since(start))
	h.logger.Perf().Info("Performance for PostLogout request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Logout successful",
	})
}

// PostRefreshToken handles POST /api/v1/auth/refresh - refreshes authentication tokens
func (h *AuthHandlers) PostRefreshToken(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()
	h.logger.Auth().Debug("Received refresh token request", "method", c.Request.Method, "path", c.Request.URL.Path, "tenantId", tenantCtx.TenantID)

	var currentToken string
	var tokenSource string

	authHeader := c.GetHeader("Authorization")
	if authHeader != "" && len(authHeader) > 7 && authHeader[:7] == "Bearer " {
		currentToken = authHeader[7:]
		tokenSource = "bearer"
	} else if token, role := authCookieToken(c, tenantCtx.TenantID); token != "" {
		currentToken = token
		tokenSource = role + "_cookie"
	}

	if currentToken == "" {
		h.logger.Auth().Warn("Refresh token request with no current token", "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "No valid token found"})
		return
	}

	p, ok := h.authService.ValidateTokenWithRolesPrincipal(currentToken, tenantCtx, []string{"admin", "editor"})
	if !ok {
		h.logger.Auth().Warn("Refresh token request with invalid current token", "tenantId", tenantCtx.TenantID, "source", tokenSource)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid token"})
		return
	}

	newToken, err := h.authService.MintTokenForPrincipal(p, tenantCtx)
	if err != nil {
		h.logger.Auth().Error("Token refresh failed", "tenantId", tenantCtx.TenantID, "error", err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Token refresh failed"})
		return
	}

	if tokenSource == "admin_cookie" || tokenSource == "editor_cookie" {
		setAuthCookie(c, tenantCtx, p.Role, newToken)
	}

	h.logger.Auth().Info("Token refresh successful", "tenantId", tenantCtx.TenantID, "role", p.Role, "source", tokenSource, "duration", time.Since(start))
	h.logger.Perf().Info("Performance for PostRefreshToken request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"role":    p.Role,
		"token":   newToken,
		"message": "Token refreshed successfully",
	})
}

// HandleVerifyLead authenticates a lead using their email and codeword
func (h *AuthHandlers) HandleVerifyLead(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	var req VerifyLeadRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}

	leadID, err := h.authService.VerifyLeadIdentity(tenantCtx, req.Email, req.Codeword)
	if err != nil {
		h.logger.System().Warn("Lead verification failed", "email", req.Email, "error", err)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid credentials"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"leadId": leadID})
}

// HandleLookupLead checks if a lead exists by email and returns their ID if so.
func (h *AuthHandlers) HandleLookupLead(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	var req LookupLeadRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request format"})
		return
	}

	leadRepo := tenantCtx.LeadRepo()
	lead, err := leadRepo.FindByEmail(req.Email)
	if err != nil {
		h.logger.System().Warn("Database error during lead lookup", "error", err, "email", req.Email)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "lookup failed"})
		return
	}

	// Email not found
	if lead == nil {
		c.JSON(http.StatusOK, gin.H{"exists": false})
		return
	}

	// Email found, return the linking ID for the booking handshake
	c.JSON(http.StatusOK, gin.H{
		"exists": true,
		"leadId": lead.ID,
	})
}
