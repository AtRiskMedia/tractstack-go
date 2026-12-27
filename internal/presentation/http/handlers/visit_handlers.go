// Package handlers provides HTTP request handlers for the presentation layer.
package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/user"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/messaging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

// VisitHandlers manages HTTP requests related to visitor tracking and profiles.
type VisitHandlers struct {
	sessionService *services.SessionService
	authService    *services.AuthService
	broadcaster    messaging.Broadcaster
	logger         *logging.ChanneledLogger
}

// ProfileRequest defines the payload for creating or updating a visitor profile.
type ProfileRequest struct {
	SessionID      *string `json:"sessionId,omitempty"`
	EncryptedEmail *string `json:"encryptedEmail,omitempty"`
	EncryptedCode  *string `json:"encryptedCode,omitempty"`
	Email          string  `json:"email,omitempty"`
	Codeword       string  `json:"codeword,omitempty"`
	FirstName      string  `json:"firstName,omitempty"`
	ContactPersona string  `json:"contactPersona,omitempty"`
	ShortBio       string  `json:"shortBio,omitempty"`
	IsUpdate       bool    `json:"isUpdate"`
	// SaveProfile, with IsUpdate, stores the name, bio and preference sent; without it an
	// update is a sign-in and stores nothing.
	SaveProfile bool `json:"saveProfile"`
	// Source is "checkout" for a profile made while buying.
	Source string `json:"source"`
}

// ProfileResponse defines the data returned after a profile operation.
type ProfileResponse struct {
	Success        bool          `json:"success"`
	Profile        *user.Profile `json:"profile,omitempty"`
	Token          string        `json:"token,omitempty"`
	EncryptedEmail string        `json:"encryptedEmail,omitempty"`
	EncryptedCode  string        `json:"encryptedCode,omitempty"`
	Fingerprint    string        `json:"fingerprint,omitempty"`
	VisitID        string        `json:"visitId,omitempty"`
	HasProfile     bool          `json:"hasProfile"`
	Consent        string        `json:"consent,omitempty"`
	Error          string        `json:"error,omitempty"`
}

// SSEMessage defines the structure for data pushed via Server-Sent Events.
type SSEMessage struct {
	Type      string `json:"type"`
	SessionID string `json:"sessionId,omitempty"`
	Data      any    `json:"data,omitempty"`
	Timestamp string `json:"timestamp"`
}

// NewVisitHandlers initializes a new VisitHandlers instance with required services.
func NewVisitHandlers(sessionService *services.SessionService, authService *services.AuthService, broadcaster messaging.Broadcaster, logger *logging.ChanneledLogger) *VisitHandlers {
	return &VisitHandlers{
		sessionService: sessionService,
		authService:    authService,
		broadcaster:    broadcaster,
		logger:         logger,
	}
}

type safeSSEConnection struct {
	ch     chan string
	closed int32
}

func (sc *safeSSEConnection) SafeClose() bool {
	if atomic.CompareAndSwapInt32(&sc.closed, 0, 1) {
		close(sc.ch)
		return true
	}
	return false
}

// PostVisit handles POST /api/v1/visit - processes session initialization, restoration, and handshakes
func (h *VisitHandlers) PostVisit(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()
	h.logger.Auth().Debug("Received post visit request", "method", c.Request.Method, "path", c.Request.URL.Path, "tenantId", tenantCtx.TenantID)

	var req services.VisitRequest
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			h.logger.Auth().Error("Visit request JSON binding failed", "tenantId", tenantCtx.TenantID, "error", err.Error())
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request format"})
			return
		}
	}

	storyfragmentID := "unknown"
	if req.StoryfragmentID != nil {
		storyfragmentID = *req.StoryfragmentID
	}

	if req.SessionID == nil {
		newSessionID := security.GenerateULID()
		req.SessionID = &newSessionID
		h.logger.Auth().Debug("No session ID in request, generated new one for warming", "sessionId", newSessionID, "tenantId", tenantCtx.TenantID)
	} else if !security.ValidSessionID(*req.SessionID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid session ID", "success": false})
		return
	}

	h.logger.Auth().Debug("Processing visit request",
		"tenantId", tenantCtx.TenantID,
		"storyfragmentId", storyfragmentID,
		"hasSessionId", req.SessionID != nil,
		"hasConsent", req.Consent != nil)

	result := h.sessionService.ProcessVisitRequest(&req, storyfragmentID, tenantCtx)

	if !result.Success {
		h.logger.Auth().Error("Visit processing failed",
			"tenantId", tenantCtx.TenantID,
			"error", result.Error,
			"duration", time.Since(start))
		h.logger.Perf().Info("Performance for PostVisit request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", false)

		status := http.StatusInternalServerError
		if result.Error == "session ID required" {
			status = http.StatusBadRequest
		}
		c.JSON(status, gin.H{"error": result.Error, "success": false})
		return
	}

	h.logger.Auth().Info("Visit processing completed",
		"tenantId", tenantCtx.TenantID,
		"sessionId", result.SessionID,
		"fingerprintId", result.FingerprintID,
		"visitId", result.VisitID,
		"wasRestored", result.Restored,
		"duration", time.Since(start))

	h.logger.Perf().Info("Performance for PostVisit request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	c.JSON(http.StatusOK, result)
}

// GetSSE establishes a long-running Server-Sent Events connection for real-time updates.
func (h *VisitHandlers) GetSSE(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()
	h.logger.SSE().Debug("Received SSE connection request", "method", c.Request.Method, "path", c.Request.URL.Path, "tenantId", tenantCtx.TenantID)

	sessionID := c.Query("sessionId")
	if sessionID == "" {
		h.logger.SSE().Error("SSE connection request missing session ID", "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusBadRequest, gin.H{"error": "Session ID required for SSE connection"})
		return
	}
	if !security.ValidSessionID(sessionID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid session ID"})
		return
	}

	storyfragmentID := c.Query("storyfragmentId")
	if storyfragmentID == "" {
		h.logger.SSE().Error("SSE connection request missing storyfragment ID", "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusBadRequest, gin.H{"error": "Storyfragment ID required for SSE connection"})
		return
	}

	// Only a session this tenant knows gets a stream.
	if _, known := tenantCtx.CacheManager.GetSession(tenantCtx.TenantID, sessionID); !known {
		c.JSON(http.StatusNotFound, gin.H{"error": "unknown session"})
		return
	}

	release, ok := sseStreams.Acquire(tenantCtx.TenantID)
	if !ok {
		h.logger.SSE().Debug("SSE connection limit reached",
			"tenantId", tenantCtx.TenantID,
			"sessionId", sessionID,
			"maxConnections", config.MaxSessionsPerTenant)
		c.JSON(http.StatusTooManyRequests, gin.H{
			"error": "SSE connection limit reached. Please try again later.",
		})
		return
	}

	// CORS headers come from the CORS middleware, for allowed origins only.
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")

	connectionStart := time.Now()
	sessionJSON, _ := json.Marshal(sessionID)
	tenantJSON, _ := json.Marshal(tenantCtx.TenantID)

	connection := &safeSSEConnection{
		ch: h.broadcaster.AddClientWithSession(tenantCtx.TenantID, sessionID),
	}

	defer func() {
		// Remove before close: every send happens under the broadcaster's lock, which
		// the remove takes, so once it returns no broadcast can reach the closed channel.
		h.broadcaster.RemoveClientWithSession(connection.ch, tenantCtx.TenantID, sessionID)
		connection.SafeClose()
		release()

		h.logger.SSE().Info("SSE connection cleanup completed",
			"tenantId", tenantCtx.TenantID,
			"sessionId", sessionID,
			"connectionDuration", time.Since(connectionStart),
			"remainingConnections", sseStreams.Count(tenantCtx.TenantID))
		h.logger.Perf().Info("Performance for GetSSE request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)
	}()

	h.logger.SSE().Info("SSE connection established",
		"tenantId", tenantCtx.TenantID,
		"sessionId", sessionID,
		"storyfragmentId", storyfragmentID,
		"totalConnections", sseStreams.Count(tenantCtx.TenantID))

	initialMessage := fmt.Sprintf("event: connected\ndata: {\"status\":\"ready\",\"sessionId\":%s,\"tenantId\":%s,\"connectionCount\":%d}\n\n",
		sessionJSON, tenantJSON, h.broadcaster.GetSessionConnectionCount(tenantCtx.TenantID, sessionID))
	if _, err := c.Writer.WriteString(initialMessage); err != nil {
		h.logger.SSE().Error("SSE initial message failed",
			"tenantId", tenantCtx.TenantID,
			"sessionId", sessionID,
			"error", err.Error())
		return
	}
	c.Writer.Flush()

	ticker := time.NewTicker(time.Duration(config.SSEHeartbeatIntervalSeconds) * time.Second)
	defer ticker.Stop()

	clientCtx, cancel := context.WithTimeout(c.Request.Context(), time.Duration(config.SSEConnectionTimeoutMinutes)*time.Minute)
	defer cancel()

	for {
		select {
		case <-clientCtx.Done():
			h.logger.SSE().Info("SSE connection closing",
				"tenantId", tenantCtx.TenantID,
				"sessionId", sessionID,
				"reason", clientCtx.Err().Error())
			return

		case message, ok := <-connection.ch:
			if !ok {
				h.logger.SSE().Info("SSE connection channel closed",
					"tenantId", tenantCtx.TenantID,
					"sessionId", sessionID)
				return
			}

			if _, err := c.Writer.WriteString(message); err != nil {
				h.logger.SSE().Error("SSE write failed",
					"tenantId", tenantCtx.TenantID,
					"sessionId", sessionID,
					"error", err.Error())
				return
			}
			c.Writer.Flush()

		case <-ticker.C:
			heartbeat := fmt.Sprintf("event: heartbeat\ndata: {\"timestamp\":%d,\"sessionId\":%s,\"tenantId\":%s}\n\n", time.Now().UTC().Unix(), sessionJSON, tenantJSON)
			if _, err := c.Writer.WriteString(heartbeat); err != nil {
				h.logger.SSE().Error("SSE heartbeat failed",
					"tenantId", tenantCtx.TenantID,
					"sessionId", sessionID,
					"error", err.Error())
				return
			}
			c.Writer.Flush()
		}
	}
}

// PostProfile processes visitor profile submissions and updates session state.
func (h *VisitHandlers) PostProfile(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	h.logger.Auth().Debug("Received post profile request", "method", c.Request.Method, "path", c.Request.URL.Path, "tenantId", tenantCtx.TenantID)

	var req ProfileRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		h.logger.Auth().Error("Profile request JSON binding failed", "tenantId", tenantCtx.TenantID, "error", err.Error())
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format", "details": err.Error()})
		return
	}

	if req.SessionID == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Session ID is required"})
		return
	}

	if req.EncryptedEmail != nil && req.EncryptedCode != nil {
		result, status := h.handleProfileValidation(&req, tenantCtx)
		if status == http.StatusTooManyRequests {
			tooManyAttempts(c, time.Second, gin.H{"success": false, "error": "Too many attempts"})
			return
		}
		c.JSON(status, result)
		return
	}

	if req.Email == "" || req.Codeword == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Email and codeword required"})
		return
	}

	if req.IsUpdate {
		// A codeword sign-in: counted per tenant, address and email; only failures count.
		identity := normaliseIdentity(req.Email)
		if ok, retryAfter := leadLimiter.Check(tenantCtx.TenantID, c.ClientIP(), identity); !ok {
			tooManyAttempts(c, retryAfter, gin.H{"success": false, "error": "Too many attempts"})
			return
		}
		lead, err := h.sessionService.ValidateLeadCredentials(req.Email, req.Codeword, tenantCtx)
		switch {
		case errors.Is(err, services.ErrLeadBusy):
			tooManyAttempts(c, time.Second, gin.H{"success": false, "error": "Too many attempts"})
			return
		case errors.Is(err, services.ErrInvalidLeadCredentials):
			leadLimiter.Fail(tenantCtx.TenantID, c.ClientIP(), identity)
			c.JSON(http.StatusUnauthorized, ProfileResponse{Success: false, Error: "Invalid credentials"})
			return
		case err != nil:
			c.JSON(http.StatusUnauthorized, ProfileResponse{Success: false, Error: "Invalid credentials"})
			return
		}
		leadLimiter.Succeed(tenantCtx.TenantID, c.ClientIP(), identity)
		if req.SaveProfile {
			if strings.TrimSpace(req.FirstName) == "" || !services.ValidPreference(req.ContactPersona) {
				c.JSON(http.StatusBadRequest, ProfileResponse{Success: false, Error: "A first name and a contact preference are required"})
				return
			}
			if err := h.authService.SaveProfile(tenantCtx, lead, strings.TrimSpace(req.FirstName), strings.TrimSpace(req.ShortBio), req.ContactPersona); err != nil {
				h.logger.Auth().Error("Profile save failed", "tenantId", tenantCtx.TenantID, "error", err)
				c.JSON(http.StatusInternalServerError, ProfileResponse{Success: false, Error: "Your profile could not be saved"})
				return
			}
		}
		result := h.leadSignIn(tenantCtx, lead, req.Codeword, *req.SessionID)
		if !result.Success {
			c.JSON(http.StatusUnauthorized, result)
			return
		}
		c.JSON(http.StatusOK, result)
	} else {
		if req.FirstName == "" || !services.ValidPreference(req.ContactPersona) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "FirstName and ContactPersona required for profile creation"})
			return
		}

		result, err := h.authService.CreateLead(req.FirstName, req.Email, req.Codeword, req.ContactPersona, req.ShortBio, tenantCtx)
		if errors.Is(err, services.ErrLeadExists) {
			// The same answer as any unique-email signup; no lead id, profile or token.
			c.JSON(http.StatusConflict, gin.H{"error": "profile could not be created"})
			return
		}
		if err != nil {
			h.logger.Auth().Error("Profile creation failed", "tenantId", tenantCtx.TenantID, "error", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "profile could not be created"})
			return
		}

		source := services.ConsentProfile
		if req.Source == services.ConsentCheckout {
			source = services.ConsentCheckout
		}
		if err := services.RecordConsent(tenantCtx, services.Consent{LeadID: result.Profile.LeadID, Preference: result.Profile.ContactPersona, Source: source}); err != nil {
			h.logger.Auth().Error("Consent not recorded", "tenantId", tenantCtx.TenantID, "error", err)
		}

		sessionResponse, err := h.sessionService.HandleProfileSession(tenantCtx, result.Profile, *req.SessionID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to handle profile session"})
			return
		}

		c.JSON(http.StatusOK, ProfileResponse{
			Success:        true,
			Profile:        result.Profile,
			Token:          result.Token,
			EncryptedEmail: result.EncryptedEmail,
			EncryptedCode:  result.EncryptedCode,
			Fingerprint:    sessionResponse.Fingerprint,
			VisitID:        sessionResponse.VisitID,
			HasProfile:     true,
			Consent:        "1",
		})
	}
}

// handleProfileValidation is the fast pass: the browser's encrypted copy of the
// credentials. It returns the answer and its status.
func (h *VisitHandlers) handleProfileValidation(req *ProfileRequest, tenantCtx *tenant.Context) (*ProfileResponse, int) {
	profile, err := h.authService.ValidateEncryptedCredentials(*req.EncryptedEmail, *req.EncryptedCode, tenantCtx)
	if errors.Is(err, services.ErrLeadBusy) {
		return nil, http.StatusTooManyRequests
	}
	if profile == nil {
		return &ProfileResponse{
			Success: false,
			Error:   "Invalid credentials",
		}, http.StatusUnauthorized
	}

	sessionResponse, err := h.sessionService.HandleProfileSession(tenantCtx, profile, *req.SessionID)
	if err != nil {
		return &ProfileResponse{
			Success: false,
			Error:   fmt.Sprintf("Session handling failed: %v", err),
		}, http.StatusUnauthorized
	}

	token, err := h.authService.GenerateJWT(map[string]any{
		"leadId":         profile.LeadID,
		"fingerprint":    profile.Fingerprint,
		"email":          profile.Email,
		"firstName":      profile.Firstname,
		"contactPersona": profile.ContactPersona,
		"type":           "profile",
		"exp":            time.Now().Add(7 * 24 * time.Hour).Unix(),
		"iat":            time.Now().Unix(),
	}, tenantCtx.Config.JWTSecret)
	if err != nil {
		return &ProfileResponse{
			Success: false,
			Error:   "Token generation failed",
		}, http.StatusUnauthorized
	}

	return &ProfileResponse{
		Success:        true,
		Profile:        profile,
		Token:          token,
		EncryptedEmail: *req.EncryptedEmail,
		EncryptedCode:  *req.EncryptedCode,
		Fingerprint:    sessionResponse.Fingerprint,
		VisitID:        sessionResponse.VisitID,
		HasProfile:     true,
		Consent:        "1",
	}, http.StatusOK
}

// leadSignIn binds the session to a lead whose codeword was just checked and builds the
// sign-in answer: the profile, a profile token, and the browser's fast-pass copy (made
// from the codeword itself; the server keeps none). The codeword reset answers the same.
func (h *VisitHandlers) leadSignIn(tenantCtx *tenant.Context, lead *user.Lead, codeword, sessionID string) *ProfileResponse {
	profile := &user.Profile{
		LeadID:         lead.ID,
		Firstname:      lead.FirstName,
		Email:          lead.Email,
		ContactPersona: lead.ContactPersona,
		ShortBio:       lead.ShortBio,
	}

	// The browser's fast-pass copy is made from the codeword just checked; the server
	// keeps no reversible copy of it.
	encryptedCode, err := security.Encrypt(codeword, tenantCtx.Config.AESKey)
	if err != nil {
		return &ProfileResponse{
			Success: false,
			Error:   "Credential encryption failed",
		}
	}

	sessionResponse, err := h.sessionService.HandleProfileSession(tenantCtx, profile, sessionID)
	if err != nil {
		return &ProfileResponse{
			Success: false,
			Error:   fmt.Sprintf("Session handling failed: %v", err),
		}
	}

	token, err := h.authService.GenerateJWT(map[string]any{
		"leadId":         profile.LeadID,
		"fingerprint":    profile.Fingerprint,
		"email":          profile.Email,
		"firstName":      profile.Firstname,
		"contactPersona": profile.ContactPersona,
		"type":           "profile",
		"exp":            time.Now().Add(7 * 24 * time.Hour).Unix(),
		"iat":            time.Now().Unix(),
	}, tenantCtx.Config.JWTSecret)
	if err != nil {
		return &ProfileResponse{
			Success: false,
			Error:   "Token generation failed",
		}
	}

	return &ProfileResponse{
		Success:        true,
		Profile:        profile,
		Token:          token,
		EncryptedEmail: lead.EncryptedEmail,
		EncryptedCode:  encryptedCode,
		Fingerprint:    sessionResponse.Fingerprint,
		VisitID:        sessionResponse.VisitID,
		HasProfile:     true,
		Consent:        "1",
	}
}
