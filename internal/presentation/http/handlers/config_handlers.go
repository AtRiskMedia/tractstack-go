// Package handlers provides HTTP request handlers for the presentation layer.
package handlers

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/media"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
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
}

// NewConfigHandlers creates config handlers with injected dependencies
func NewConfigHandlers(
	configService *services.ConfigService,
	bunnyService *services.BunnyService,
	logger *logging.ChanneledLogger,
) *ConfigHandlers {
	return &ConfigHandlers{
		configService: configService,
		bunnyService:  bunnyService,
		logger:        logger,
	}
}

// PublicSchedulingConfig is the part of the booking schedule public pages read: the
// header's cart and checkout, and the cart page.
type PublicSchedulingConfig struct {
	MaxLengthMinutes int  `json:"maxLengthMinutes"`
	AllowRemote      bool `json:"allowRemote"`
	RemoteOnly       bool `json:"remoteOnly"`
}

// PublicBrandConfig is GET /api/v1/config/brand: only the fields public pages, blades
// and the no-login /sandbox editor read. StoryKeep reads the whole brand config from
// GET /api/v1/config/brand/full.
type PublicBrandConfig struct {
	SiteInit            bool                       `json:"SITE_INIT"`
	HomeSlug            string                     `json:"HOME_SLUG"`
	SiteURL             string                     `json:"SITE_URL"`
	StylesVer           int64                      `json:"STYLES_VER"`
	Favicon             string                     `json:"FAVICON"`
	OG                  string                     `json:"OG"`
	OGLogo              string                     `json:"OGLOGO"`
	OGTitle             string                     `json:"OGTITLE"`
	OGAuthor            string                     `json:"OGAUTHOR"`
	OGDesc              string                     `json:"OGDESC"`
	Gtag                string                     `json:"GTAG"`
	Logo                string                     `json:"LOGO"`
	Wordmark            string                     `json:"WORDMARK"`
	WordmarkMode        string                     `json:"WORDMARK_MODE"`
	Footer              string                     `json:"FOOTER"`
	Socials             string                     `json:"SOCIALS"`
	Slogan              string                     `json:"SLOGAN"`
	Theme               string                     `json:"THEME"`
	OpenDemo            bool                       `json:"OPEN_DEMO"`
	BrandColours        string                     `json:"BRAND_COLOURS"`
	DesignLibrary       *types.DesignLibraryConfig `json:"DESIGN_LIBRARY,omitempty"`
	Scheduling          PublicSchedulingConfig     `json:"SCHEDULING"`
	HasAAI              bool                       `json:"HAS_AAI"`
	HasBunny            bool                       `json:"HAS_BUNNY"`
	HasResend           bool                       `json:"HAS_RESEND"`
	HasYouTubeChannel   bool                       `json:"HAS_YOUTUBE_CHANNEL"`
	HasYouTubeLive      bool                       `json:"HAS_YOUTUBE_LIVE"`
	FeatureStore        bool                       `json:"FEATURE_STORE"`
	FeatureBookings     bool                       `json:"FEATURE_BOOKINGS"`
	FeatureYouTube      bool                       `json:"FEATURE_YOUTUBE"`
	FeatureYouTubeViews bool                       `json:"FEATURE_YOUTUBE_VIEWS"`
}

// fullBrandConfig is the stored brand config with the computed module and feature flags.
func fullBrandConfig(tenantCtx *tenant.Context) types.BrandConfig {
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
	return brandConfig
}

func publicBrandConfig(full types.BrandConfig) PublicBrandConfig {
	return PublicBrandConfig{
		SiteInit:      full.SiteInit,
		HomeSlug:      full.HomeSlug,
		SiteURL:       full.SiteURL,
		StylesVer:     full.StylesVer,
		Favicon:       full.Favicon,
		OG:            full.OG,
		OGLogo:        full.OGLogo,
		OGTitle:       full.OGTitle,
		OGAuthor:      full.OGAuthor,
		OGDesc:        full.OGDesc,
		Gtag:          full.Gtag,
		Logo:          full.Logo,
		Wordmark:      full.Wordmark,
		WordmarkMode:  full.WordmarkMode,
		Footer:        full.Footer,
		Socials:       full.Socials,
		Slogan:        full.Slogan,
		Theme:         full.Theme,
		OpenDemo:      full.OpenDemo,
		BrandColours:  full.BrandColours,
		DesignLibrary: full.DesignLibrary,
		Scheduling: PublicSchedulingConfig{
			MaxLengthMinutes: full.Scheduling.MaxLengthMinutes,
			AllowRemote:      full.Scheduling.AllowRemote,
			RemoteOnly:       full.Scheduling.RemoteOnly,
		},
		HasAAI:              full.HasAAI,
		HasBunny:            full.HasBunny,
		HasResend:           full.HasResend,
		HasYouTubeChannel:   full.HasYouTubeChannel,
		HasYouTubeLive:      full.HasYouTubeLive,
		FeatureStore:        full.FeatureStore,
		FeatureBookings:     full.FeatureBookings,
		FeatureYouTube:      full.FeatureYouTube,
		FeatureYouTubeViews: full.FeatureYouTubeViews,
	}
}

// GetBrandConfig handles GET /api/v1/config/brand: the public subset.
func (h *ConfigHandlers) GetBrandConfig(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()
	h.logger.System().Debug("Received get brand config request", "method", c.Request.Method, "path", c.Request.URL.Path)
	response := publicBrandConfig(fullBrandConfig(tenantCtx))
	h.logger.Perf().Info("Performance for GetBrandConfig request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)
	h.logger.System().Info("Get brand config request completed", "duration", time.Since(start))
	c.JSON(http.StatusOK, response)
}

// GetFullBrandConfig handles GET /api/v1/config/brand/full (signed in): the whole brand
// config with the module and feature flags, for StoryKeep and the editor.
func (h *ConfigHandlers) GetFullBrandConfig(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()
	h.logger.System().Debug("Received get full brand config request", "method", c.Request.Method, "path", c.Request.URL.Path)
	response := fullBrandConfig(tenantCtx)
	h.logger.Perf().Info("Performance for GetFullBrandConfig request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)
	h.logger.System().Info("Get full brand config request completed", "duration", time.Since(start))
	c.JSON(http.StatusOK, response)
}

// UpdateBrandConfig handles PUT /api/v1/config/brand
func (h *ConfigHandlers) UpdateBrandConfig(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()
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

	// Get media path
	mediaPath := tenant.MediaPath(tenantCtx.Config.TenantID)

	// The update is applied to the published brand config, and the asset and CSS files
	// are written, inside UpdateBrand, which serialises brand saves. Replaced or
	// removed asset files are deleted only once the new brand.json is saved.
	// Each changed field is checked against the caller's role and its rule first, on
	// the published config, so a refused update writes nothing.
	principal := getPrincipal(c)
	lookups := services.BrandLookups{
		StoryFragmentSlugExists: func(slug string) (bool, error) {
			node, err := tenantCtx.StoryFragmentRepo().FindBySlug(tenantCtx.TenantID, slug)
			return node != nil, err
		},
		TractStackSlugExists: func(slug string) (bool, error) {
			node, err := tenantCtx.TractStackRepo().FindBySlug(tenantCtx.TenantID, slug)
			return node != nil, err
		},
	}
	var replacedAssets []string
	homeSlugChanged := false
	if _, err := h.configService.UpdateBrand(tenantCtx, func(cfg *tenant.Config) error {
		if cfg.BrandConfig == nil {
			return errors.New("Brand configuration not loaded")
		}
		changed, err := services.AuthoriseBrandUpdate(principal, cfg.BrandConfig, &request, tenantCtx.Domains, lookups)
		if err != nil {
			return err
		}
		homeSlugChanged = slices.Contains(changed, "HOME_SLUG")
		updatedConfig, replaced, err := h.configService.ProcessBrandConfigUpdate(mediaPath, &request, cfg.BrandConfig)
		if err != nil {
			return err
		}
		cfg.BrandConfig = updatedConfig
		replacedAssets = replaced
		return nil
	}); err != nil {
		if refused, ok := services.IsBrandUpdateError(err); ok {
			status := http.StatusBadRequest
			if refused.Forbidden {
				status = http.StatusForbidden
			}
			c.JSON(status, gin.H{"error": refused.Message})
			return
		}
		if errors.Is(err, services.ErrBrandAssetValue) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if errors.Is(err, media.ErrInvalidImage) {
			h.logger.System().Warn("Refused brand asset upload", "error", err, "tenantId", tenantCtx.TenantID)
			c.JSON(http.StatusBadRequest, gin.H{"error": media.ErrInvalidImage.Error()})
			return
		}
		h.logger.System().Error("Failed to update brand config", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update brand config"})
		return
	}
	h.configService.RemoveBrandAssets(mediaPath, replacedAssets)
	// The home slug is baked into cached disclosure-widget links.
	if homeSlugChanged && tenantCtx.CacheManager != nil {
		tenantCtx.CacheManager.InvalidateHTMLChunkCache(tenantCtx.TenantID)
	}

	h.logger.System().Info("Update brand config request completed", "duration", time.Since(start))
	h.logger.Perf().Info("Performance for UpdateBrandConfig request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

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
	h.logger.Perf().Info("Performance for GetAdvancedConfig request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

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

	// Resolve the Bunny library before the update, so a failed lookup returns 400 with
	// nothing applied and nothing saved, and no network call runs inside it.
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

	// Every change is applied to a copy of the published config and saved in one write.
	if _, err := h.configService.UpdateAdvanced(tenantCtx, func(cfg *tenant.Config) error {
		if request.ShopifyStorefrontToken != "" {
			cfg.ShopifyStorefrontToken = request.ShopifyStorefrontToken
		}
		if request.ShopifyAPISecret != "" {
			cfg.ShopifyAPISecret = request.ShopifyAPISecret
		}
		if request.ShopifyStoreDomain != "" {
			cfg.ShopifyStoreDomain = request.ShopifyStoreDomain
		}
		if request.ShopifyAPIVersion != "" {
			cfg.ShopifyAPIVersion = request.ShopifyAPIVersion
		}
		if request.ShopifyAdminSlug != "" {
			cfg.ShopifyAdminSlug = request.ShopifyAdminSlug
		}
		cfg.UserSetupWebhooks = request.UserSetupWebhooks
		// The acceptance cannot be withdrawn while a channel is stored; Disconnect YouTube
		// clears it together with everything else.
		if cfg.YouTubeChannelID == "" {
			cfg.YouTubePrivacyAccepted = request.YouTubePrivacyAccepted
		}
		if request.ResendAPIKey != "" {
			cfg.ResendAPIKey = request.ResendAPIKey
		}
		if request.GoogleOAuthClientID != "" {
			cfg.GoogleOAuthClientID = request.GoogleOAuthClientID
		}
		if request.GoogleOAuthClientSecret != "" {
			cfg.GoogleOAuthClientSecret = request.GoogleOAuthClientSecret
		}
		if request.GoogleCalendarID != "" {
			cfg.GoogleCalendarID = request.GoogleCalendarID
		}

		// Legacy advanced config fields
		if err := h.configService.ProcessAdvancedConfigUpdate(&request.AdvancedConfigUpdateRequest, cfg); err != nil {
			return err
		}

		// Store the resolved Bunny library fields alongside the two request fields
		if bunnyLibrary != nil {
			h.bunnyService.StoreResolvedLibrary(cfg, bunnyLibrary)
		}

		// Create the AssemblyAI webhook secret once Bunny is connected (video pipeline)
		return h.configService.EnsureAAIWebhookSecret(cfg)
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	h.logger.System().Info("Update advanced config request completed", "duration", time.Since(start))
	h.logger.Perf().Info("Performance for UpdateAdvancedConfig request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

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
