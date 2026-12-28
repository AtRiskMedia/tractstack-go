// Package handlers provides HTTP request handlers for the presentation layer.
package handlers

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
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
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

// AdvancedConfigStatusResponse represents the response structure for advanced config status
type AdvancedConfigStatusResponse struct {
	TursoConfigured bool `json:"tursoConfigured"`
	TursoTokenSet   bool `json:"tursoTokenSet"`
	AAIAPIKeySet    bool `json:"aaiAPIKeySet"`
	ClaudeAPIKeySet bool `json:"claudeAPIKeySet"`
	// YouTubeAPIKeySet says a key for reading public channels is stored.
	YouTubeAPIKeySet bool `json:"youtubeAPIKeySet"`
	OpenAIAPIKeySet  bool `json:"openaiAPIKeySet"`
	GeminiAPIKeySet  bool `json:"geminiAPIKeySet"`
	// Spend is what each text service has cost this month.
	Spend []services.LLMSpend `json:"spend"`
	// Hosted says a host set the site up, so its points are among the text services.
	// How the site stands there is GET /config/host.
	Hosted bool `json:"hosted,omitempty"`
	// TextVendor is the service that writes designs and copy: "included", "claude", "aai",
	// "openai", "gemini" or "".
	TextVendor                 string               `json:"textVendor"`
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
	StagingMode                bool                 `json:"stagingMode"`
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
	llmService    *services.LLMService
	// keys asks Resend and AssemblyAI whether they accept a key, before it is stored.
	keys   *services.VendorKeyChecker
	logger *logging.ChanneledLogger
}

// NewConfigHandlers creates config handlers with injected dependencies
func NewConfigHandlers(
	configService *services.ConfigService,
	bunnyService *services.BunnyService,
	llmService *services.LLMService,
	logger *logging.ChanneledLogger,
) *ConfigHandlers {
	return &ConfigHandlers{
		configService: configService,
		bunnyService:  bunnyService,
		llmService:    llmService,
		keys:          services.NewVendorKeyChecker(),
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
	SiteLang            string                     `json:"SITE_LANG"`
	StylesVer           int64                      `json:"STYLES_VER"`
	Favicon             string                     `json:"FAVICON"`
	OG                  string                     `json:"OG"`
	OGLogo              string                     `json:"OGLOGO"`
	OGTitle             string                     `json:"OGTITLE"`
	OGAuthor            string                     `json:"OGAUTHOR"`
	OGDesc              string                     `json:"OGDESC"`
	OGCardBg            string                     `json:"OGCARD_BG"`
	OGCardText          string                     `json:"OGCARD_TEXT"`
	OGCardLogo          string                     `json:"OGCARD_LOGO"`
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
	BrandFonts          *types.BrandFonts          `json:"BRAND_FONTS,omitempty"`
	DesignLibrary       *types.DesignLibraryConfig `json:"DESIGN_LIBRARY,omitempty"`
	Scheduling          PublicSchedulingConfig     `json:"SCHEDULING"`
	HasAAI              bool                       `json:"HAS_AAI"`
	HasLLM              bool                       `json:"HAS_LLM"`
	StagingMode         bool                       `json:"STAGING_MODE,omitempty"`
	HasBunny            bool                       `json:"HAS_BUNNY"`
	HasResend           bool                       `json:"HAS_RESEND"`
	HasYouTubeChannel   bool                       `json:"HAS_YOUTUBE_CHANNEL"`
	HasYouTubeLive      bool                       `json:"HAS_YOUTUBE_LIVE"`
	FeatureStore        bool                       `json:"FEATURE_STORE"`
	FeatureBookings     bool                       `json:"FEATURE_BOOKINGS"`
	FeatureYouTube      bool                       `json:"FEATURE_YOUTUBE"`
	FeatureYouTubeViews bool                       `json:"FEATURE_YOUTUBE_VIEWS"`
}

// textVendorName is the service that writes designs and copy for a tenant, as the
// settings screen names it: "claude", "aai" or "".
func textVendorName(cfg *tenant.Config) string {
	vendor, _ := tenant.TextVendor(cfg)
	return string(vendor)
}

// fullBrandConfig is the stored brand config with the computed module and feature flags.
func fullBrandConfig(tenantCtx *tenant.Context) types.BrandConfig {
	brandConfig := *tenantCtx.Config.BrandConfig
	brandConfig.HasAAI = tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleAAI)
	_, brandConfig.HasLLM = tenant.TextVendor(tenantCtx.Config)
	// From the site's settings alone: no page waits for a host to answer.
	brandConfig.HasHost = tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleIncluded)
	brandConfig.StagingMode = tenantCtx.Config.StagingMode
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
		SiteLang:      full.SiteLang,
		StylesVer:     full.StylesVer,
		Favicon:       full.Favicon,
		OG:            full.OG,
		OGLogo:        full.OGLogo,
		OGTitle:       full.OGTitle,
		OGAuthor:      full.OGAuthor,
		OGDesc:        full.OGDesc,
		OGCardBg:      full.OGCardBg,
		OGCardText:    full.OGCardText,
		OGCardLogo:    full.OGCardLogo,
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
		BrandFonts:    full.BrandFonts,
		DesignLibrary: full.DesignLibrary,
		Scheduling: PublicSchedulingConfig{
			MaxLengthMinutes: full.Scheduling.MaxLengthMinutes,
			AllowRemote:      full.Scheduling.AllowRemote,
			RemoteOnly:       full.Scheduling.RemoteOnly,
		},
		HasAAI:              full.HasAAI,
		HasLLM:              full.HasLLM,
		StagingMode:         full.StagingMode,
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
			return node != nil && node.IsPublished, err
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

// ExportContent handles GET /api/v1/config/export: a zip of the site's content and
// settings files, for the admin to download.
func (h *ConfigHandlers) ExportContent(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	// The zip is built in a temporary file and sent only when it is whole, so a failure
	// partway answers 500 instead of a 200 with a broken zip.
	configDir := filepath.Join(config.BackendPath, "config", tenantCtx.TenantID)
	zipFile, err := os.CreateTemp("", "content-export-*.zip")
	if err != nil {
		h.logger.System().Error("Content export failed", "tenantId", tenantCtx.TenantID, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "content export failed"})
		return
	}
	defer os.Remove(zipFile.Name())
	defer zipFile.Close()
	if err := services.WriteContentExport(zipFile, tenantCtx.Database.Conn, configDir); err != nil {
		h.logger.System().Error("Content export failed", "tenantId", tenantCtx.TenantID, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "content export failed"})
		return
	}
	c.Header("Content-Type", "application/zip")
	c.FileAttachment(zipFile.Name(), "content-export.zip")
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
		AAIAPIKeySet:               tenantCtx.Config.AAIAPIKey != "",
		ClaudeAPIKeySet:            tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleClaude),
		YouTubeAPIKeySet:           strings.TrimSpace(tenantCtx.Config.YouTubeAPIKey) != "",
		TextVendor:                 textVendorName(tenantCtx.Config),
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
	status.OpenAIAPIKeySet = tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleOpenAI)
	status.GeminiAPIKeySet = tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleGemini)
	if spend, err := services.SpentThisMonth(tenantCtx); err != nil {
		h.logger.System().Error("Could not read what the text models cost", "error", err, "tenantId", tenantCtx.TenantID)
	} else {
		status.Spend = spend
	}
	status.Hosted = tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleIncluded)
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
	status.StagingMode = tenantCtx.Config.StagingMode

	h.logger.System().Info("Get advanced config request completed", "duration", time.Since(start))
	h.logger.Perf().Info("Performance for GetAdvancedConfig request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	c.JSON(http.StatusOK, gin.H{"data": status})
}

var (
	shopifyStoreDomainPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*\.myshopify\.com$`)
	shopifyAdminSlugPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
)

// GetHost handles GET /api/v1/config/host: how a hosted site stands, asked of its host at
// this moment and passed on as the host says it. Nothing of it is kept.
func (h *ConfigHandlers) GetHost(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	if !tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleIncluded) {
		c.JSON(http.StatusNotFound, gin.H{"error": "This site has no host."})
		return
	}
	state, err := h.llmService.Hosted(tenantCtx)
	if err != nil {
		h.logger.System().Warn("A site's host did not say how the site stands", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Your host does not answer just now."})
		return
	}
	c.JSON(http.StatusOK, state)
}

// offerID is what a host may call a thing a site can buy. The host decides which there are.
var offerID = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// Buy handles POST /api/v1/config/buy: the main admin of a hosted site is given the address
// to pay at for one of the offers its host made.
func (h *ConfigHandlers) Buy(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	if p := getPrincipal(c); p == nil || !p.IsMain {
		c.JSON(http.StatusForbidden, gin.H{"error": "Ask your main admin."})
		return
	}
	var request struct {
		What string `json:"what"`
	}
	if err := c.ShouldBindJSON(&request); err != nil || !offerID.MatchString(request.What) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}
	if !tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleIncluded) {
		c.JSON(http.StatusNotFound, gin.H{"error": "This site has no host."})
		return
	}
	url, err := h.llmService.Buy(tenantCtx, request.What)
	if err != nil {
		h.logger.System().Error("No address to pay at", "error", err, "tenantId", tenantCtx.TenantID, "what", request.What)
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "The payment page does not open just now. Try again in a few minutes."})
		return
	}
	c.JSON(http.StatusOK, gin.H{"url": url})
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

	var request services.AdvancedConfigUpdateRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}

	// Keys, credentials and the fields that decide where they are sent are the main
	// admin's. Checked before anything else runs.
	if request.MainOnlyFieldSet() {
		p := getPrincipal(c)
		if p == nil || !p.IsMain {
			c.JSON(http.StatusForbidden, gin.H{"error": "Only the main site admin can change keys and credentials"})
			return
		}
	}

	// A Claude key is checked with Claude before it is stored, so a wrong key fails
	// here and not at the first generation. The check runs before the update: a
	// refused or uncheckable key returns with nothing applied and nothing saved.
	request.ClaudeAPIKey = strings.TrimSpace(request.ClaudeAPIKey)
	if request.ClaudeAPIKey != "" {
		if request.RemoveClaudeAPIKey != nil && *request.RemoveClaudeAPIKey {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Send a Claude key or remove it, not both", "field": "CLAUDE_API_KEY"})
			return
		}
		if err := h.llmService.CheckClaudeKey(request.ClaudeAPIKey); err != nil {
			h.logger.System().Warn("Claude key check failed", "error", err, "tenantId", tenantCtx.TenantID)
			if llmErr, ok := services.AsLLMError(err); ok && llmErr.Kind == services.LLMKey {
				c.JSON(http.StatusBadRequest, gin.H{"error": "Claude did not accept this key.", "field": "CLAUDE_API_KEY"})
				return
			}
			c.JSON(http.StatusBadGateway, gin.H{"error": "Could not reach Claude to check the key. Nothing was saved. Try again.", "field": "CLAUDE_API_KEY"})
			return
		}
	}

	// A Resend API key is stored trimmed and never with whitespace inside it
	request.ResendAPIKey = strings.TrimSpace(request.ResendAPIKey)
	if strings.ContainsAny(request.ResendAPIKey, " \t\r\n") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Resend API Key must not contain spaces or line breaks"})
		return
	}
	request.AAIAPIKey = strings.TrimSpace(request.AAIAPIKey)
	request.YouTubeAPIKey = strings.TrimSpace(request.YouTubeAPIKey)
	request.OpenAIAPIKey = strings.TrimSpace(request.OpenAIAPIKey)
	request.GeminiAPIKey = strings.TrimSpace(request.GeminiAPIKey)

	// Each is checked with its vendor before anything is stored, as Claude's is.
	for _, check := range []struct {
		key, vendor, field string
		ask                func(string) error
	}{
		{request.ResendAPIKey, "Resend", "RESEND_API_KEY", h.keys.CheckResendKey},
		{request.AAIAPIKey, "AssemblyAI", "AAI_API_KEY", h.keys.CheckAssemblyAIKey},
		{request.YouTubeAPIKey, "YouTube", "YOUTUBE_API_KEY", h.keys.CheckYouTubeKey},
		{request.OpenAIAPIKey, "OpenAI", "OPENAI_API_KEY", func(key string) error { return h.llmService.CheckKey(tenant.ModuleOpenAI, key) }},
		{request.GeminiAPIKey, "Google", "GEMINI_API_KEY", func(key string) error { return h.llmService.CheckKey(tenant.ModuleGemini, key) }},
	} {
		if check.key == "" {
			continue
		}
		err := check.ask(check.key)
		if err == nil {
			continue
		}
		h.logger.System().Warn("Key check failed", "vendor", check.vendor, "error", err, "tenantId", tenantCtx.TenantID)
		if errors.Is(err, services.ErrKeyRejected) {
			c.JSON(http.StatusBadRequest, gin.H{"error": check.vendor + " did not accept this key. Nothing was saved.", "field": check.field})
			return
		}
		c.JSON(http.StatusBadGateway, gin.H{"error": "Could not reach " + check.vendor + " to check the key. Nothing was saved. Try again.", "field": check.field})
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

	// The store domain decides where the Shopify tokens are sent: only a myshopify.com
	// store. Both identifiers are stored trimmed and in lower case.
	if request.ShopifyStoreDomain != "" {
		request.ShopifyStoreDomain = strings.ToLower(strings.TrimSpace(request.ShopifyStoreDomain))
		if !shopifyStoreDomainPattern.MatchString(request.ShopifyStoreDomain) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Shopify Store Domain must look like your-shop.myshopify.com"})
			return
		}
	}
	if request.ShopifyAdminSlug != "" {
		request.ShopifyAdminSlug = strings.ToLower(strings.TrimSpace(request.ShopifyAdminSlug))
		if !shopifyAdminSlugPattern.MatchString(request.ShopifyAdminSlug) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Shopify Admin Slug must be only the store slug: letters, digits and hyphens"})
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
		if err := h.configService.ProcessAdvancedConfigUpdate(&request, cfg); err != nil {
			return err
		}

		// Store the resolved Bunny library fields alongside the two request fields
		if bunnyLibrary != nil {
			h.bunnyService.StoreResolvedLibrary(cfg, bunnyLibrary)
		}

		// Create the AssemblyAI webhook secret once Bunny is connected (video pipeline)
		return h.configService.EnsureAAIWebhookSecret(cfg)
	}); errors.Is(err, services.ErrTextService) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Add a key for that service first.", "field": "TEXT_SERVICE"})
		return
	} else if err != nil {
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
