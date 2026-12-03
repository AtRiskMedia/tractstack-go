// Package handlers provides HTTP request handlers for the presentation layer.
package handlers

import (
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/performance"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

// AdvancedConfigStatusResponse represents the response structure for advanced config status
type AdvancedConfigStatusResponse struct {
	TursoConfigured            bool                 `json:"tursoConfigured"`
	TursoTokenSet              bool                 `json:"tursoTokenSet"`
	AdminPasswordSet           bool                 `json:"adminPasswordSet"`
	AAIAPIKeySet               bool                 `json:"aaiAPIKeySet"`
	TursoEnabled               bool                 `json:"tursoEnabled"`
	ShopifyStorefrontTokenSet  bool                 `json:"shopifyStorefrontTokenSet"`
	ShopifyAPISecretSet        bool                 `json:"shopifyApiSecretSet"`
	ShopifyStoreDomainSet      bool                 `json:"shopifyStoreDomainSet"`
	ShopifyAPIVersion          string               `json:"shopifyApiVersion"`
	ShopifyAdminSlugSet        bool                 `json:"shopifyAdminSlugSet"`
	UserSetupWebhooks          bool                 `json:"userSetupWebhooks"`
	ResendAPIKeySet            bool                 `json:"resendApiKeySet"`
	GoogleOauthClientIDSet     bool                 `json:"googleOauthClientIdSet"`
	GoogleOauthClientSecretSet bool                 `json:"googleOauthClientSecretSet"`
	GoogleCalendarIDSet        bool                 `json:"googleCalendarIdSet"`
	GoogleAccessTokenSet       bool                 `json:"googleAccessTokenSet"`
	GoogleRefreshTokenSet      bool                 `json:"googleRefreshTokenSet"`
	GoogleTokenExpirySet       bool                 `json:"googleTokenExpirySet"`
	HasGoogleSync              bool                 `json:"hasGoogleSync"`
	HasResend                  bool                 `json:"hasResend"`
	BunnyAPIKeySet             bool                 `json:"bunnyApiKeySet"`
	BunnyLibraryID             string               `json:"bunnyLibraryId"`
	BunnyLibraryName           string               `json:"bunnyLibraryName"`
	BunnyReadOnlyKeySet        bool                 `json:"bunnyReadOnlyKeySet"`
	HasYouTube                 bool                 `json:"hasYouTube"`
	YouTubeRefreshTokenSet     bool                 `json:"youtubeRefreshTokenSet"`
	YouTubePrivacyAccepted     bool                 `json:"youtubePrivacyAccepted"`
	YouTubeChannel             YouTubeChannelStatus `json:"youtubeChannel"`
	YouTubePurgeAt             string               `json:"youtubePurgeAt"`
	YouTubeWebSubStatus        string               `json:"youtubeWebSubStatus"`
	YouTubeWebSubExpiresAt     string               `json:"youtubeWebSubExpiresAt"`
	YouTubeWebSubLastNotice    string               `json:"youtubeWebSubLastNotificationAt"`
}

// YouTubeChannelStatus is the connected channel as StoryKeep shows it. Its fields are
// empty when no channel is stored.
type YouTubeChannelStatus struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Avatar string `json:"avatar"`
}

// ConfigHandlers contains all config-related HTTP handlers
type ConfigHandlers struct {
	configService *services.ConfigService
	bunnyService  *services.BunnyService
	logger        *logging.ChanneledLogger
	perfTracker   *performance.Tracker
}

// NewConfigHandlers creates config handlers with injected dependencies
func NewConfigHandlers(
	configService *services.ConfigService,
	bunnyService *services.BunnyService,
	logger *logging.ChanneledLogger,
	perfTracker *performance.Tracker,
) *ConfigHandlers {
	return &ConfigHandlers{
		configService: configService,
		bunnyService:  bunnyService,
		logger:        logger,
		perfTracker:   perfTracker,
	}
}

// GetBrandConfig handles GET /api/v1/config/brand
func (h *ConfigHandlers) GetBrandConfig(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()
	marker := h.perfTracker.StartOperation("get_brand_config_request", tenantCtx.TenantID)
	defer marker.Complete()
	h.logger.System().Debug("Received get brand config request", "method", c.Request.Method, "path", c.Request.URL.Path)

	// Return current brand configuration
	marker.SetSuccess(true)
	h.logger.Perf().Info("Performance for GetBrandConfig request", "duration", marker.Duration, "tenantId", tenantCtx.TenantID, "success", true)
	h.logger.System().Info("Get brand config request completed", "duration", time.Since(start))

	brandConfig := *tenantCtx.Config.BrandConfig
	brandConfig.HasAAI = tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleAAI)
	brandConfig.HasShopify = tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleShopify)
	brandConfig.HasBunny = tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleBunny)
	brandConfig.HasYouTube = tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleYouTube)
	brandConfig.HasYouTubeChannel = computeHasYouTubeChannel(tenantCtx.Config)
	brandConfig.HasYouTubeLive = computeHasYouTubeLive(tenantCtx)
	brandConfig.HasResend = tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleResend)
	brandConfig.HasCalendar = tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleCalendar)
	brandConfig.FeatureStore = tenant.FeatureEnabled(tenantCtx.Config, tenant.FeatureStore)
	brandConfig.FeatureBookings = tenant.FeatureEnabled(tenantCtx.Config, tenant.FeatureBookings)
	brandConfig.FeatureVideo = tenant.FeatureEnabled(tenantCtx.Config, tenant.FeatureVideo)
	brandConfig.FeatureYouTube = tenant.FeatureEnabled(tenantCtx.Config, tenant.FeatureYouTube)
	brandConfig.FeatureYouTubeViews = computeFeatureYouTubeViews(tenantCtx.Config)
	brandConfig.HasHydrationToken = tenantCtx.Config.HydrationToken != ""
	c.JSON(http.StatusOK, brandConfig)
}

// UpdateBrandConfig handles PUT /api/v1/config/brand
func (h *ConfigHandlers) UpdateBrandConfig(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()
	marker := h.perfTracker.StartOperation("update_brand_config_request", tenantCtx.TenantID)
	defer marker.Complete()
	h.logger.System().Debug("Received update brand config request", "method", c.Request.Method, "path", c.Request.URL.Path)

	// Parse request
	var request services.BrandConfigUpdateRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}

	if err := services.NormalizeBrandSender(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	currentConfig := tenantCtx.Config.BrandConfig
	if currentConfig == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Brand configuration not loaded"})
		return
	}

	// Get media path
	mediaPath := filepath.Join(config.BackendPath, "config", tenantCtx.Config.TenantID, "media")

	// Process brand config update through service
	updatedConfig, err := h.configService.ProcessBrandConfigUpdate(mediaPath, &request, currentConfig)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// Save configuration through service
	if err := h.configService.SaveBrandConfig(tenantCtx.Config.TenantID, updatedConfig); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// Update in-memory config
	tenantCtx.Config.BrandConfig = updatedConfig

	h.logger.System().Info("Update brand config request completed", "duration", time.Since(start))
	marker.SetSuccess(true)
	h.logger.Perf().Info("Performance for UpdateBrandConfig request", "duration", marker.Duration, "tenantId", tenantCtx.TenantID, "success", true)

	c.JSON(http.StatusOK, gin.H{"message": "Brand configuration updated successfully"})
}

// GetAdvancedConfig handles GET /api/v1/config/advanced
func (h *ConfigHandlers) GetAdvancedConfig(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()
	marker := h.perfTracker.StartOperation("get_advanced_config_request", tenantCtx.TenantID)
	defer marker.Complete()
	h.logger.System().Debug("Received get advanced config request", "method", c.Request.Method, "path", c.Request.URL.Path)

	// Check configuration status (never expose actual values)
	status := AdvancedConfigStatusResponse{
		TursoConfigured:            tenantCtx.Config.TursoDatabase != "",
		TursoTokenSet:              tenantCtx.Config.TursoToken != "",
		AdminPasswordSet:           tenantCtx.Config.AdminPasswordHash != "",
		AAIAPIKeySet:               tenantCtx.Config.AAIAPIKey != "",
		TursoEnabled:               tenantCtx.Config.TursoEnabled,
		ShopifyStorefrontTokenSet:  tenantCtx.Config.ShopifyStorefrontToken != "",
		ShopifyAPISecretSet:        tenantCtx.Config.ShopifyAPISecret != "",
		ShopifyStoreDomainSet:      tenantCtx.Config.ShopifyStoreDomain != "",
		ShopifyAPIVersion:          tenantCtx.Config.ShopifyAPIVersion,
		ShopifyAdminSlugSet:        tenantCtx.Config.ShopifyAdminSlug != "",
		UserSetupWebhooks:          tenantCtx.Config.UserSetupWebhooks,
		ResendAPIKeySet:            tenantCtx.Config.ResendAPIKey != "",
		GoogleOauthClientIDSet:     tenantCtx.Config.GoogleOAuthClientID != "",
		GoogleOauthClientSecretSet: tenantCtx.Config.GoogleOAuthClientSecret != "",
		GoogleCalendarIDSet:        tenantCtx.Config.GoogleCalendarID != "",
		GoogleAccessTokenSet:       tenantCtx.Config.GoogleAccessToken != "",
		GoogleRefreshTokenSet:      tenantCtx.Config.GoogleRefreshToken != "",
		GoogleTokenExpirySet:       tenantCtx.Config.GoogleTokenExpiry != "",
		BunnyAPIKeySet:             tenantCtx.Config.BunnyAPIKey != "",
		BunnyLibraryID:             tenantCtx.Config.BunnyLibraryID,
		BunnyLibraryName:           tenantCtx.Config.BunnyLibraryName,
		BunnyReadOnlyKeySet:        tenantCtx.Config.BunnyReadOnlyAPIKey != "",
	}
	status.HasGoogleSync = tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleCalendar)
	status.HasResend = tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleResend)
	status.HasYouTube = tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleYouTube)
	status.YouTubeRefreshTokenSet = tenantCtx.Config.YouTubeRefreshToken != ""
	status.YouTubePrivacyAccepted = tenantCtx.Config.YouTubePrivacyAccepted
	status.YouTubeChannel = youtubeChannelStatus(tenantCtx.Config)
	status.YouTubePurgeAt = youtubePurgeAt(tenantCtx.Config)
	status.YouTubeWebSubStatus = services.YouTubeWebSubStatus(tenantCtx.Config, time.Now())
	status.YouTubeWebSubExpiresAt = tenantCtx.Config.YouTubeWebSubExpiresAt
	status.YouTubeWebSubLastNotice = tenantCtx.Config.YouTubeWebSubLastNotice

	h.logger.System().Info("Get advanced config request completed", "duration", time.Since(start))
	marker.SetSuccess(true)
	h.logger.Perf().Info("Performance for GetAdvancedConfig request", "duration", marker.Duration, "tenantId", tenantCtx.TenantID, "success", true)

	c.JSON(http.StatusOK, gin.H{"data": status})
}

// UpdateAdvancedConfig handles PUT /api/v1/config/advanced
func (h *ConfigHandlers) UpdateAdvancedConfig(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()
	marker := h.perfTracker.StartOperation("update_advanced_config_request", tenantCtx.TenantID)
	defer marker.Complete()
	h.logger.System().Debug("Received update advanced config request", "method", c.Request.Method, "path", c.Request.URL.Path)

	// Define local request struct to include new fields without modifying service interface yet
	var request struct {
		services.AdvancedConfigUpdateRequest
		ShopifyStorefrontToken  string `json:"SHOPIFY_STOREFRONT_TOKEN"`
		ShopifyAPISecret        string `json:"SHOPIFY_API_SECRET"`
		ShopifyStoreDomain      string `json:"SHOPIFY_STORE_DOMAIN"`
		ShopifyAPIVersion       string `json:"SHOPIFY_API_VERSION"`
		ShopifyAdminSlug        string `json:"SHOPIFY_ADMIN_SLUG"`
		UserSetupWebhooks       bool   `json:"USER_SETUP_WEBHOOKS"`
		ResendAPIKey            string `json:"RESEND_API_KEY"`
		GoogleOAuthClientID     string `json:"GOOGLE_OAUTH_CLIENT_ID"`
		GoogleOAuthClientSecret string `json:"GOOGLE_OAUTH_CLIENT_SECRET"`
		GoogleCalendarID        string `json:"GOOGLE_CALENDAR_ID"`
		YouTubePrivacyAccepted  bool   `json:"YOUTUBE_PRIVACY_ACCEPTED"`
	}

	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}

	if request.AdminPassword != "" {
		p := getPrincipal(c)
		if p == nil || !p.IsMain {
			c.JSON(http.StatusForbidden, gin.H{"error": "Only the main site admin can change the main admin password"})
			return
		}
	}

	// Validate Turso pair requirement
	hasTursoURL := request.TursoDatabaseURL != ""
	hasTursoToken := request.TursoAuthToken != ""
	if hasTursoURL != hasTursoToken {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Both Turso Database URL and Auth Token must be provided together"})
		return
	}

	// Test Turso connection if credentials provided
	if hasTursoURL && hasTursoToken {
		if err := h.configService.TestTursoConnection(request.TursoDatabaseURL, request.TursoAuthToken); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Turso connection test failed: " + err.Error()})
			return
		}
	}

	// A Resend API key is stored trimmed and never with whitespace inside it
	request.ResendAPIKey = strings.TrimSpace(request.ResendAPIKey)
	if strings.ContainsAny(request.ResendAPIKey, " \t\r\n") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Resend API Key must not contain spaces or line breaks"})
		return
	}

	// Validate shopify API version
	if request.ShopifyAPIVersion != "" {
		matched, _ := regexp.MatchString(`^\d{4}-\d{2}$`, request.ShopifyAPIVersion)
		if !matched {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Shopify API Version must match YYYY-MM format (e.g., 2026-01)"})
			return
		}
	}

	// Resolve the Bunny library before anything is applied to the shared in-memory
	// config, so a failed lookup returns 400 with nothing applied and nothing saved.
	// Runs only when the request carries BUNNY_LIBRARY_ID.
	var bunnyLibrary *services.BunnyResolvedLibrary
	if request.BunnyLibraryID != "" {
		accountKey := request.BunnyAPIKey
		if accountKey == "" {
			accountKey = tenantCtx.Config.BunnyAPIKey
		}
		resolved, err := h.bunnyService.ResolveLibrary(accountKey, request.BunnyLibraryID)
		if err != nil {
			h.logger.System().Warn("Bunny library resolution failed", "error", err, "tenantId", tenantCtx.TenantID)
			c.JSON(http.StatusBadRequest, gin.H{"error": "Bunny library lookup failed: " + err.Error()})
			return
		}
		bunnyLibrary = resolved
	}

	// Manually update new fields in context config
	if request.ShopifyStorefrontToken != "" {
		tenantCtx.Config.ShopifyStorefrontToken = request.ShopifyStorefrontToken
	}
	if request.ShopifyAPISecret != "" {
		tenantCtx.Config.ShopifyAPISecret = request.ShopifyAPISecret
	}
	if request.ShopifyStoreDomain != "" {
		tenantCtx.Config.ShopifyStoreDomain = request.ShopifyStoreDomain
	}
	if request.ShopifyAPIVersion != "" {
		tenantCtx.Config.ShopifyAPIVersion = request.ShopifyAPIVersion
	}
	if request.ShopifyAdminSlug != "" {
		tenantCtx.Config.ShopifyAdminSlug = request.ShopifyAdminSlug
	}
	tenantCtx.Config.UserSetupWebhooks = request.UserSetupWebhooks
	// The acceptance cannot be withdrawn while a channel is stored; Disconnect YouTube
	// clears it together with everything else.
	if tenantCtx.Config.YouTubeChannelID == "" {
		tenantCtx.Config.YouTubePrivacyAccepted = request.YouTubePrivacyAccepted
	}
	if request.ResendAPIKey != "" {
		tenantCtx.Config.ResendAPIKey = request.ResendAPIKey
	}
	if request.GoogleOAuthClientID != "" {
		tenantCtx.Config.GoogleOAuthClientID = request.GoogleOAuthClientID
	}
	if request.GoogleOAuthClientSecret != "" {
		tenantCtx.Config.GoogleOAuthClientSecret = request.GoogleOAuthClientSecret
	}
	if request.GoogleCalendarID != "" {
		tenantCtx.Config.GoogleCalendarID = request.GoogleCalendarID
	}

	// Process legacy advanced config update through service
	if err := h.configService.ProcessAdvancedConfigUpdate(&request.AdvancedConfigUpdateRequest, tenantCtx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// Store the resolved Bunny library fields alongside the two request fields
	if bunnyLibrary != nil {
		h.bunnyService.StoreResolvedLibrary(tenantCtx, bunnyLibrary)
	}

	// Create the AssemblyAI webhook secret once Bunny is connected (video pipeline)
	if err := h.configService.EnsureAAIWebhookSecret(tenantCtx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// Save configuration through service
	if err := h.configService.SaveAdvancedConfig(tenantCtx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	h.logger.System().Info("Update advanced config request completed", "duration", time.Since(start))
	marker.SetSuccess(true)
	h.logger.Perf().Info("Performance for UpdateAdvancedConfig request", "duration", marker.Duration, "tenantId", tenantCtx.TenantID, "success", true)

	c.JSON(http.StatusOK, gin.H{"message": "Configuration updated successfully"})
}

// computeHasYouTubeChannel reports whether a YouTube channel is stored for the tenant,
// connected or waiting to be reconnected. Imported videos stay on the site's pages for
// as long as it is, so the public YouTube statements are shown on the same condition.
func computeHasYouTubeChannel(cfg *tenant.Config) bool {
	return cfg != nil && cfg.YouTubeChannelID != ""
}

// computeFeatureYouTubeViews reports whether the site's pages show the imported YouTube
// videos: the YouTube switch is on and a channel is stored. It does not ask for a working
// connection, so the videos keep playing while the channel waits to be reconnected, and
// stop only when the owner switches YouTube off or disconnects.
func computeFeatureYouTubeViews(cfg *tenant.Config) bool {
	return tenant.FeatureSwitchOn(cfg, tenant.FeatureYouTube) && computeHasYouTubeChannel(cfg)
}

// computeHasYouTubeLive reports whether the stored liveStatus of the tenant's videos is
// being kept fresh: YouTube is active, the owner has broadcast tracking on, and a
// tracking pass completed recently. Only then may a site say that the channel is live.
func computeHasYouTubeLive(tenantCtx *tenant.Context) bool {
	return tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleYouTube) && tenantCtx.Config.YouTubeTrackBroadcasts &&
		services.YouTubeBroadcastsFresh(tenantCtx)
}

// youtubePurgeAt returns when the imported YouTube videos will be deleted because access
// to the channel is gone, as RFC 3339, or "" while no deletion is pending.
func youtubePurgeAt(cfg *tenant.Config) string {
	deadline, pending := services.YouTubePurgeDeadline(cfg)
	if !pending {
		return ""
	}
	return deadline.UTC().Format(time.RFC3339)
}

// youtubeChannelStatus returns the stored channel for the status responses.
func youtubeChannelStatus(cfg *tenant.Config) YouTubeChannelStatus {
	if cfg == nil {
		return YouTubeChannelStatus{}
	}
	return YouTubeChannelStatus{
		ID:     cfg.YouTubeChannelID,
		Title:  cfg.YouTubeChannelTitle,
		Avatar: cfg.YouTubeChannelAvatar,
	}
}
