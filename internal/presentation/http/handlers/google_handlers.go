// Package handlers provides HTTP handlers for the presentation layer.
package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/performance"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// GoogleHandlers manages oauth lifecycle endpoints for Google integration.
type GoogleHandlers struct {
	oauthService   *services.GoogleOAuthService
	youtubeService *services.YouTubeService
	configService  *services.ConfigService
	logger         *logging.ChanneledLogger
	perfTracker    *performance.Tracker
}

// NewGoogleHandlers creates google oauth handlers.
func NewGoogleHandlers(
	oauthService *services.GoogleOAuthService,
	youtubeService *services.YouTubeService,
	configService *services.ConfigService,
	logger *logging.ChanneledLogger,
	perfTracker *performance.Tracker,
) *GoogleHandlers {
	return &GoogleHandlers{
		oauthService:   oauthService,
		youtubeService: youtubeService,
		configService:  configService,
		logger:         logger,
		perfTracker:    perfTracker,
	}
}

func deriveBackendCallbackURI(c *gin.Context) string {
	proto := c.Request.Header.Get("X-Forwarded-Proto")
	if strings.Contains(proto, ",") {
		proto = strings.TrimSpace(strings.Split(proto, ",")[0])
	}
	if proto == "" {
		if c.Request.TLS != nil {
			proto = "https"
		} else {
			proto = "http"
		}
	}

	host := c.Request.Header.Get("X-Forwarded-Host")
	if strings.Contains(host, ",") {
		host = strings.TrimSpace(strings.Split(host, ",")[0])
	}
	if host == "" {
		host = c.Request.Host
	}

	return fmt.Sprintf("%s://%s/api/google/oauth/callback", proto, host)
}

// storyKeepRedirectTarget is where a purpose's callback lands in StoryKeep and the query
// key its status is reported under.
func storyKeepRedirectTarget(purpose string) (string, string) {
	if purpose == services.GoogleOAuthPurposeYouTube {
		return "/storykeep/advanced", "youtube"
	}
	return "/storykeep", "google"
}

func deriveStoryKeepRedirectURL(c *gin.Context, tenantCtx any, purpose, googleStatus string) string {
	redirectPath, statusKey := storyKeepRedirectTarget(purpose)

	type brandConfigCarrier struct {
		BrandConfig interface {
			GetSiteURL() string
		}
	}

	siteURL := ""
	if typed, ok := tenantCtx.(interface {
		GetBrandSiteURL() string
	}); ok {
		siteURL = typed.GetBrandSiteURL()
	}

	// Fallback path: use concrete tenant context structure fields when available.
	if siteURL == "" {
		if ctx, ok := tenantCtx.(interface {
			BrandSiteURL() string
		}); ok {
			siteURL = ctx.BrandSiteURL()
		}
	}

	// Direct access path for current tenant context type.
	if siteURL == "" {
		if ctx, ok := tenantCtx.(interface {
			GetConfigSiteURL() string
		}); ok {
			siteURL = ctx.GetConfigSiteURL()
		}
	}

	// Current implementation path: access the expected struct fields.
	if siteURL == "" {
		if ctx, ok := tenantCtx.(*middlewareTenantContextShim); ok {
			siteURL = ctx.siteURL
		}
	}

	siteURL = strings.TrimSpace(siteURL)
	if siteURL != "" {
		if !strings.HasPrefix(siteURL, "http://") && !strings.HasPrefix(siteURL, "https://") {
			siteURL = "https://" + siteURL
		}
		base, err := url.Parse(siteURL)
		if err == nil {
			base.Path = redirectPath
			base.RawQuery = url.Values{statusKey: []string{googleStatus}}.Encode()
			base.Fragment = ""
			return base.String()
		}
	}

	// Safe fallback for environments without configured SITE_URL.
	return redirectPath + "?" + statusKey + "=" + url.QueryEscape(googleStatus)
}

type middlewareTenantContextShim struct {
	siteURL string
}

// HandleOAuthStart creates state and returns oauth consent URL.
func (h *GoogleHandlers) HandleOAuthStart(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	purpose, err := services.NormalizeGoogleOAuthPurpose(c.Query("purpose"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Connect YouTube carries the owner's acceptance of the privacy policy when the switch
	// is on but not yet saved, so accepting and connecting is one click.
	if purpose == services.GoogleOAuthPurposeYouTube && c.Query("privacyAccepted") == "true" && !tenantCtx.Config.YouTubePrivacyAccepted {
		tenantCtx.Config.YouTubePrivacyAccepted = true
		if err := h.configService.SaveAdvancedConfig(tenantCtx); err != nil {
			tenantCtx.Config.YouTubePrivacyAccepted = false
			h.logger.System().Error("Failed to persist YouTube privacy acceptance", "tenantId", tenantCtx.TenantID, "error", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save the privacy policy acceptance"})
			return
		}
	}

	// YouTube is not connected until the owner has accepted the privacy policy.
	if purpose == services.GoogleOAuthPurposeYouTube && !tenantCtx.Config.YouTubePrivacyAccepted {
		c.JSON(http.StatusBadRequest, gin.H{"error": "accept the privacy policy before connecting YouTube"})
		return
	}

	state, err := h.oauthService.GenerateState(tenantCtx.TenantID, purpose)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to initialize oauth state"})
		return
	}

	callbackURI := deriveBackendCallbackURI(c)
	authURL, err := h.oauthService.BuildAuthorizeURL(tenantCtx, purpose, callbackURI, state)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success":       true,
		"authorization": authURL,
		"callbackUri":   callbackURI,
	})
}

// HandleOAuthCallback validates state and exchanges code for tokens.
func (h *GoogleHandlers) HandleOAuthCallback(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.String(http.StatusInternalServerError, "tenant context not found")
		return
	}

	redirectTo := func(purpose, status string) string {
		siteURL := ""
		if tenantCtx.Config != nil && tenantCtx.Config.BrandConfig != nil {
			siteURL = tenantCtx.Config.BrandConfig.SiteURL
		}
		return deriveStoryKeepRedirectURL(c, &middlewareTenantContextShim{siteURL: siteURL}, purpose, status)
	}

	state := c.Query("state")

	if oauthError := c.Query("error"); oauthError != "" {
		h.logger.System().Warn("Google OAuth callback returned error", "tenantId", tenantCtx.TenantID, "error", oauthError)
		// The round trip is over: consume the state to learn which integration it was for.
		purpose := services.GoogleOAuthPurposeCalendar
		if state != "" {
			if statePurpose, err := h.oauthService.ValidateAndConsumeState(tenantCtx.TenantID, state); err == nil {
				purpose = statePurpose
			}
		}
		c.Redirect(http.StatusFound, redirectTo(purpose, "oauth_error"))
		return
	}

	code := c.Query("code")
	if state == "" || code == "" {
		c.Redirect(http.StatusFound, redirectTo(services.GoogleOAuthPurposeCalendar, "invalid_callback"))
		return
	}
	purpose, err := h.oauthService.ValidateAndConsumeState(tenantCtx.TenantID, state)
	if err != nil {
		h.logger.System().Warn("Google OAuth state validation failed", "tenantId", tenantCtx.TenantID, "error", err)
		c.Redirect(http.StatusFound, redirectTo(services.GoogleOAuthPurposeCalendar, "invalid_state"))
		return
	}

	callbackURI := deriveBackendCallbackURI(c)
	payload, err := h.oauthService.ExchangeCode(c.Request.Context(), tenantCtx, purpose, code, callbackURI)
	if err != nil {
		h.logger.System().Error("Google OAuth code exchange failed", "tenantId", tenantCtx.TenantID, "purpose", purpose, "error", err)
		c.Redirect(http.StatusFound, redirectTo(purpose, "token_exchange_failed"))
		return
	}
	tokenExpiry := time.Now().Add(time.Duration(payload.ExpiresIn) * time.Second).UTC().Format(time.RFC3339)

	if purpose == services.GoogleOAuthPurposeYouTube {
		// Resolve the channel before anything is stored, so a failed connect leaves no tokens.
		channel, err := h.youtubeService.ResolveChannel(c.Request.Context(), payload.AccessToken)
		if err != nil {
			status := "channel_lookup_failed"
			if errors.Is(err, services.ErrYouTubeNoChannel) {
				status = "no_channel"
			}
			h.logger.System().Error("YouTube channel resolve failed", "tenantId", tenantCtx.TenantID, "error", err)
			c.Redirect(http.StatusFound, redirectTo(purpose, status))
			return
		}

		tenantCtx.Config.YouTubeAccessToken = payload.AccessToken
		tenantCtx.Config.YouTubeRefreshToken = payload.RefreshToken
		tenantCtx.Config.YouTubeTokenExpiry = tokenExpiry
		tenantCtx.Config.YouTubeChannelID = channel.ID
		tenantCtx.Config.YouTubeUploadsPlaylist = channel.UploadsPlaylistID
		tenantCtx.Config.YouTubeChannelTitle = channel.Title
		tenantCtx.Config.YouTubeChannelAvatar = channel.Avatar
		// Connecting again cancels the pending deletion of the imported videos.
		tenantCtx.Config.YouTubeDisconnectedAt = ""
		if err := h.configService.SaveAdvancedConfig(tenantCtx); err != nil {
			h.logger.System().Error("Failed to persist YouTube OAuth tokens", "tenantId", tenantCtx.TenantID, "error", err)
			c.Redirect(http.StatusFound, redirectTo(purpose, "persist_failed"))
			return
		}

		c.Redirect(http.StatusFound, redirectTo(purpose, "connected"))
		return
	}

	tenantCtx.Config.GoogleAccessToken = payload.AccessToken
	tenantCtx.Config.GoogleRefreshToken = payload.RefreshToken
	tenantCtx.Config.GoogleTokenExpiry = tokenExpiry
	if err := h.configService.SaveAdvancedConfig(tenantCtx); err != nil {
		h.logger.System().Error("Failed to persist Google OAuth tokens", "tenantId", tenantCtx.TenantID, "error", err)
		c.Redirect(http.StatusFound, redirectTo(purpose, "persist_failed"))
		return
	}

	c.Redirect(http.StatusFound, redirectTo(purpose, "connected"))
}

// HandleOAuthStatus returns google connection status for StoryKeep.
func (h *GoogleHandlers) HandleOAuthStatus(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	hasGoogleSync := tenantCtx.Config.GoogleOAuthClientID != "" &&
		tenantCtx.Config.GoogleOAuthClientSecret != "" &&
		tenantCtx.Config.GoogleCalendarID != "" &&
		tenantCtx.Config.GoogleRefreshToken != "" &&
		tenantCtx.Config.GoogleTokenExpiry != ""

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"hasGoogleSync":                   hasGoogleSync,
			"googleOauthClientIdSet":          tenantCtx.Config.GoogleOAuthClientID != "",
			"googleOauthClientSecretSet":      tenantCtx.Config.GoogleOAuthClientSecret != "",
			"googleCalendarIdSet":             tenantCtx.Config.GoogleCalendarID != "",
			"googleAccessTokenSet":            tenantCtx.Config.GoogleAccessToken != "",
			"googleRefreshTokenSet":           tenantCtx.Config.GoogleRefreshToken != "",
			"googleTokenExpirySet":            tenantCtx.Config.GoogleTokenExpiry != "",
			"hasYouTube":                      computeHasYouTube(tenantCtx.Config),
			"youtubeRefreshTokenSet":          tenantCtx.Config.YouTubeRefreshToken != "",
			"youtubePrivacyAccepted":          tenantCtx.Config.YouTubePrivacyAccepted,
			"youtubeChannel":                  youtubeChannelStatus(tenantCtx.Config),
			"youtubePurgeAt":                  youtubePurgeAt(tenantCtx.Config),
			"youtubeWebSubStatus":             services.YouTubeWebSubStatus(tenantCtx.Config, time.Now()),
			"youtubeWebSubExpiresAt":          tenantCtx.Config.YouTubeWebSubExpiresAt,
			"youtubeWebSubLastNotificationAt": tenantCtx.Config.YouTubeWebSubLastNotice,
		},
	})
}

// HandleOAuthDisconnect clears oauth token state for tenant. With purpose=youtube it
// deletes every imported YouTube video, revokes the YouTube token at Google and clears
// everything stored about the channel; the calendar slot is left alone.
func (h *GoogleHandlers) HandleOAuthDisconnect(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	purpose, err := services.NormalizeGoogleOAuthPurpose(c.Query("purpose"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if purpose == services.GoogleOAuthPurposeYouTube {
		deleted, err := h.youtubeService.Disconnect(c.Request.Context(), tenantCtx)
		if err != nil {
			h.logger.System().Error("Failed to disconnect youtube", "tenantId", tenantCtx.TenantID, "error", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to disconnect youtube"})
			return
		}
		h.logger.System().Info("YouTube disconnected", "tenantId", tenantCtx.TenantID, "deletedVideos", deleted)

		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": "YouTube disconnected",
		})
		return
	}

	tenantCtx.Config.GoogleAccessToken = ""
	tenantCtx.Config.GoogleRefreshToken = ""
	tenantCtx.Config.GoogleTokenExpiry = ""
	if err := h.configService.SaveAdvancedConfig(tenantCtx); err != nil {
		h.logger.System().Error("Failed to disconnect google oauth", "tenantId", tenantCtx.TenantID, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to disconnect google integration"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Google integration disconnected",
	})
}

func sanitizeOAuthScope(scope string) string {
	return strings.TrimSpace(scope)
}
