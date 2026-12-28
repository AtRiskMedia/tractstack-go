// Package services provides application-level orchestration services
package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/mail"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/media"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"

	"golang.org/x/crypto/bcrypt"
)

// ConfigService handles configuration management operations
type ConfigService struct {
	logger *logging.ChanneledLogger
}

// NewConfigService creates a new configuration service
func NewConfigService(logger *logging.ChanneledLogger) *ConfigService {
	return &ConfigService{
		logger: logger,
	}
}

// BrandConfigUpdateRequest holds the request structure for brand config updates
type BrandConfigUpdateRequest struct {
	// Brand Styling Fields
	BrandColours string `json:"BRAND_COLOURS,omitempty"`
	Theme        string `json:"THEME,omitempty"`

	// Site Configuration Fields
	SiteInit           *bool   `json:"SITE_INIT,omitempty"`
	WordmarkMode       string  `json:"WORDMARK_MODE,omitempty"`
	HomeSlug           string  `json:"HOME_SLUG,omitempty"`
	TractStackHomeSlug string  `json:"TRACTSTACK_HOME_SLUG,omitempty"`
	OpenDemo           *bool   `json:"OPEN_DEMO,omitempty"`
	SiteURL            string  `json:"SITE_URL,omitempty"`
	SiteLang           string  `json:"SITE_LANG,omitempty"`
	Slogan             *string `json:"SLOGAN,omitempty"`
	Footer             *string `json:"FOOTER,omitempty"`
	AdminEmail         string  `json:"ADMIN_EMAIL,omitempty"`
	AdminEmailName     string  `json:"ADMIN_EMAIL_NAME,omitempty"`

	// SEO and Social Fields
	OGTitle  string `json:"OGTITLE,omitempty"`
	OGAuthor string `json:"OGAUTHOR,omitempty"`
	OGDesc   string `json:"OGDESC,omitempty"`
	// The site's social card: the title card drawn for a page with no share image
	// of its own. Two colours as #rrggbb, and "true" or "false" for whether the
	// Open Graph logo is drawn on it.
	OGCardBg   string `json:"OGCARD_BG,omitempty"`
	OGCardText string `json:"OGCARD_TEXT,omitempty"`
	OGCardLogo string `json:"OGCARD_LOGO,omitempty"`
	GTag       string `json:"GTAG,omitempty"`
	Socials    string `json:"SOCIALS,omitempty"`

	// Existing Asset URL Fields (when not uploading new). Omitted (nil) keeps the
	// asset, "" removes it, and any other value must equal the stored one.
	Logo     *string `json:"LOGO,omitempty"`
	Wordmark *string `json:"WORDMARK,omitempty"`
	OG       *string `json:"OG,omitempty"`
	OGLogo   *string `json:"OGLOGO,omitempty"`
	Favicon  *string `json:"FAVICON,omitempty"`

	// Base64 Upload Fields (new uploads)
	LogoBase64     string `json:"LOGO_BASE64,omitempty"`
	WordmarkBase64 string `json:"WORDMARK_BASE64,omitempty"`
	OGBase64       string `json:"OG_BASE64,omitempty"`
	OGLogoBase64   string `json:"OGLOGO_BASE64,omitempty"`
	FaviconBase64  string `json:"FAVICON_BASE64,omitempty"`

	// Version Tracking Field
	StylesVer int64 `json:"STYLES_VER,omitempty"`

	// Known Resources Field
	KnownResources *types.KnownResourcesConfig `json:"KNOWN_RESOURCES,omitempty"`

	// Design Library Field
	DesignLibrary *types.DesignLibraryConfig `json:"DESIGN_LIBRARY,omitempty"`

	// Shopify booking sub-system
	Scheduling *types.Scheduling `json:"SCHEDULING,omitempty"`

	// The Shopify page's setup helper; "dismiss" stores false
	ShowShopifyHelper *bool `json:"SHOW_SHOPIFY_HELPER,omitempty"`

	// The answer to the setup question, and the setup steps marked "Not for me".
	// Omitted (nil) keeps what is stored, which may be no answer at all.
	StorykeeperKinds *[]string `json:"STORYKEEPER_KINDS,omitempty"`
	SetupSkipped     *[]string `json:"SETUP_SKIPPED,omitempty"`
}

// AdvancedConfigUpdateRequest is the body of PUT /config/advanced. An omitted or empty
// field keeps what is stored. The database settings, the main admin's password and the
// Google OAuth tokens are not part of it: they are set by setup, the account page and
// the OAuth flow.
type AdvancedConfigUpdateRequest struct {
	AAIAPIKey    string `json:"aai_api_key,omitempty"`
	ClaudeAPIKey string `json:"CLAUDE_API_KEY,omitempty"`
	// RemoveClaudeAPIKey clears the stored Claude key. An empty CLAUDE_API_KEY
	// keeps what is stored, so removal has a field of its own.
	RemoveClaudeAPIKey *bool  `json:"REMOVE_CLAUDE_API_KEY,omitempty"`
	OpenAIAPIKey       string `json:"OPENAI_API_KEY,omitempty"`
	RemoveOpenAIAPIKey *bool  `json:"REMOVE_OPENAI_API_KEY,omitempty"`
	GeminiAPIKey       string `json:"GEMINI_API_KEY,omitempty"`
	RemoveGeminiAPIKey *bool  `json:"REMOVE_GEMINI_API_KEY,omitempty"`
	// TextService is which of the services with a key writes designs and copy.
	TextService string `json:"TEXT_SERVICE,omitempty"`
	// YouTubeAPIKey lets this site's sandbox read public channels. It is no part of the
	// YouTube feature, which signs in to the owner's own channel.
	YouTubeAPIKey           string `json:"YOUTUBE_API_KEY,omitempty"`
	RemoveYouTubeAPIKey     *bool  `json:"REMOVE_YOUTUBE_API_KEY,omitempty"`
	ShopifyStorefrontToken  string `json:"SHOPIFY_STOREFRONT_TOKEN,omitempty"`
	ShopifyAPISecret        string `json:"SHOPIFY_API_SECRET,omitempty"`
	ShopifyStoreDomain      string `json:"SHOPIFY_STORE_DOMAIN,omitempty"`
	ShopifyAPIVersion       string `json:"SHOPIFY_API_VERSION,omitempty"`
	ShopifyAdminSlug        string `json:"SHOPIFY_ADMIN_SLUG,omitempty"`
	UserSetupWebhooks       *bool  `json:"USER_SETUP_WEBHOOKS,omitempty"`
	YouTubePrivacyAccepted  *bool  `json:"YOUTUBE_PRIVACY_ACCEPTED,omitempty"`
	ResendAPIKey            string `json:"RESEND_API_KEY,omitempty"`
	GoogleOAuthClientID     string `json:"GOOGLE_OAUTH_CLIENT_ID,omitempty"`
	GoogleOAuthClientSecret string `json:"GOOGLE_OAUTH_CLIENT_SECRET,omitempty"`
	GoogleCalendarID        string `json:"GOOGLE_CALENDAR_ID,omitempty"`
	BunnyAPIKey             string `json:"BUNNY_API_KEY,omitempty"`
	BunnyLibraryID          string `json:"BUNNY_LIBRARY_ID,omitempty"`
	// StagingMode asks search engines not to list the site. Any admin may change it.
	StagingMode *bool `json:"STAGING_MODE,omitempty"`
}

// ErrTextService is a choice of a service that has no key here.
var ErrTextService = errors.New("add a key for that service first")

// MainOnlyFieldSet reports whether the request changes a key, a credential or a field
// that decides where one is sent. Only the main admin may change those.
func (r *AdvancedConfigUpdateRequest) MainOnlyFieldSet() bool {
	return r.AAIAPIKey != "" ||
		r.ClaudeAPIKey != "" ||
		(r.RemoveClaudeAPIKey != nil && *r.RemoveClaudeAPIKey) ||
		r.OpenAIAPIKey != "" ||
		(r.RemoveOpenAIAPIKey != nil && *r.RemoveOpenAIAPIKey) ||
		r.GeminiAPIKey != "" ||
		(r.RemoveGeminiAPIKey != nil && *r.RemoveGeminiAPIKey) ||
		r.TextService != "" ||
		r.YouTubeAPIKey != "" ||
		(r.RemoveYouTubeAPIKey != nil && *r.RemoveYouTubeAPIKey) ||
		r.ShopifyStorefrontToken != "" ||
		r.ShopifyAPISecret != "" ||
		r.ShopifyStoreDomain != "" ||
		r.ResendAPIKey != "" ||
		r.GoogleOAuthClientID != "" ||
		r.GoogleOAuthClientSecret != "" ||
		r.BunnyAPIKey != "" ||
		r.BunnyLibraryID != ""
}

// NormalizeBrandSender trims the From email and From name of a brand update and refuses
// values Resend's "Name <email>" sender cannot carry. Empty values are left alone: an
// empty field keeps what is stored.
func NormalizeBrandSender(request *BrandConfigUpdateRequest) error {
	request.AdminEmail = strings.TrimSpace(request.AdminEmail)
	request.AdminEmailName = strings.TrimSpace(request.AdminEmailName)
	if request.AdminEmail != "" {
		parsed, err := mail.ParseAddress(request.AdminEmail)
		if err != nil || parsed.Address != request.AdminEmail {
			return fmt.Errorf("From Email must be one email address, like name@example.com")
		}
	}
	if strings.ContainsAny(request.AdminEmailName, "<>\r\n") {
		return fmt.Errorf("From Name must not contain < or > or a line break")
	}
	return nil
}

var hexColourPattern = regexp.MustCompile("^[a-fA-F0-9]{6}$")

// ErrBrandAssetValue marks a brand asset field whose value is neither empty nor the
// stored one: stored asset paths are only ever the ones the server wrote.
var ErrBrandAssetValue = errors.New("must be empty or the stored value")

// ProcessBrandConfigUpdate processes brand configuration updates including base64
// assets. It also returns the media paths of assets the update replaced or removed;
// the caller removes them with RemoveBrandAssets once the new config is saved.
func (c *ConfigService) ProcessBrandConfigUpdate(
	mediaPath string,
	request *BrandConfigUpdateRequest,
	currentConfig *types.BrandConfig,
) (*types.BrandConfig, []string, error) {
	updatedConfig := *currentConfig

	// Process base64 assets
	processedConfig, replaced, err := c.processBase64Assets(mediaPath, request, &updatedConfig)
	if err != nil {
		return nil, nil, err
	}

	// Update custom CSS if brand colors changed
	colorsChanged := request.BrandColours != "" && request.BrandColours != currentConfig.BrandColours
	if colorsChanged {
		if err := c.updateBrandColorsInCustomCSS(mediaPath, request.BrandColours); err != nil {
			return nil, nil, fmt.Errorf("failed to update brand colors in CSS: %w", err)
		}
	}

	// Asset processing may have bumped StylesVer; capture before field updates.
	assetVer := processedConfig.StylesVer

	// Update configuration fields with proper protection
	finalConfig := c.updateBrandConfigFields(processedConfig, request)

	// STYLES_VER never decreases: clients echo the value they loaded, which may be stale.
	ver := currentConfig.StylesVer
	if assetVer > ver {
		ver = assetVer
	}
	if request.StylesVer > ver {
		ver = request.StylesVer
	}
	if colorsChanged {
		now := time.Now().Unix()
		if now <= ver {
			now = ver + 1
		}
		ver = now
	}
	finalConfig.StylesVer = ver

	// This preserves existing SiteInit state when not specified
	if request.SiteInit != nil && *request.SiteInit {
		finalConfig.SiteInit = true
	}

	return finalConfig, replaced, nil
}

// ProcessAdvancedConfigUpdate applies advanced configuration updates to cfg. It is
// the body of an UpdateAdvanced apply.
func (c *ConfigService) ProcessAdvancedConfigUpdate(
	request *AdvancedConfigUpdateRequest,
	cfg *tenant.Config,
) error {
	if request.AAIAPIKey != "" {
		cfg.AAIAPIKey = request.AAIAPIKey
	}
	if request.RemoveClaudeAPIKey != nil && *request.RemoveClaudeAPIKey {
		cfg.ClaudeAPIKey = ""
	}
	if request.ClaudeAPIKey != "" {
		cfg.ClaudeAPIKey = request.ClaudeAPIKey
	}
	if request.RemoveOpenAIAPIKey != nil && *request.RemoveOpenAIAPIKey {
		cfg.OpenAIAPIKey = ""
	}
	if request.OpenAIAPIKey != "" {
		cfg.OpenAIAPIKey = request.OpenAIAPIKey
	}
	if request.RemoveGeminiAPIKey != nil && *request.RemoveGeminiAPIKey {
		cfg.GeminiAPIKey = ""
	}
	if request.GeminiAPIKey != "" {
		cfg.GeminiAPIKey = request.GeminiAPIKey
	}
	if request.TextService != "" {
		chosen := tenant.Module(request.TextService)
		if !slices.Contains(tenant.TextVendors, chosen) || !tenant.ModuleConnected(cfg, chosen) {
			return ErrTextService
		}
		cfg.TextService = request.TextService
	}
	if request.RemoveYouTubeAPIKey != nil && *request.RemoveYouTubeAPIKey {
		cfg.YouTubeAPIKey = ""
	}
	if request.YouTubeAPIKey != "" {
		cfg.YouTubeAPIKey = request.YouTubeAPIKey
	}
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
	if request.UserSetupWebhooks != nil {
		cfg.UserSetupWebhooks = *request.UserSetupWebhooks
	}
	// The acceptance cannot be withdrawn while a channel is stored; Disconnect YouTube
	// clears it together with everything else.
	if request.YouTubePrivacyAccepted != nil && cfg.YouTubeChannelID == "" {
		cfg.YouTubePrivacyAccepted = *request.YouTubePrivacyAccepted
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
	if request.BunnyAPIKey != "" {
		cfg.BunnyAPIKey = request.BunnyAPIKey
	}
	if request.BunnyLibraryID != "" {
		cfg.BunnyLibraryID = request.BunnyLibraryID
	}
	if request.StagingMode != nil {
		cfg.StagingMode = *request.StagingMode
	}
	return nil
}

// SetMainAdminPassword stores the bcrypt hash of the main admin's new password in cfg.
// It is the body of an UpdateAdvanced apply; the caller has checked the password.
func (c *ConfigService) SetMainAdminPassword(cfg *tenant.Config, password string) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("failed to hash admin password: %w", err)
	}
	cfg.AdminPasswordHash = string(hash)
	return nil
}

// EnsureAAIWebhookSecret creates the secret AssemblyAI sends back on its webhook, once,
// when the tenant has a Bunny library and no secret yet. It is the body of an
// UpdateAdvanced apply. No endpoint returns the secret.
func (c *ConfigService) EnsureAAIWebhookSecret(cfg *tenant.Config) error {
	if cfg.AAIWebhookSecret != "" {
		return nil
	}
	if !tenant.ModuleConnected(cfg, tenant.ModuleBunny) {
		return nil
	}
	secret, err := security.GenerateSecureToken(32)
	if err != nil {
		return fmt.Errorf("failed to generate the AssemblyAI webhook secret: %w", err)
	}
	cfg.AAIWebhookSecret = secret
	return nil
}

// UpdateAdvanced changes the tenant's env.json settings through Context.UpdateConfig:
// apply runs on a copy of the published config, the copy is written whole to env.json,
// and only then published. It returns the stored config.
func (c *ConfigService) UpdateAdvanced(tenantCtx *tenant.Context, apply func(*tenant.Config) error) (*tenant.Config, error) {
	return tenantCtx.UpdateConfig(apply, c.saveAdvancedConfig)
}

// UpdateBrand changes the tenant's brand config through Context.UpdateConfig: apply
// sets the copy's BrandConfig, which is written to brand.json, knownResources.json and
// designLibrary.json, and only then published. It returns the stored config.
func (c *ConfigService) UpdateBrand(tenantCtx *tenant.Context, apply func(*tenant.Config) error) (*tenant.Config, error) {
	return tenantCtx.UpdateConfig(apply, func(cfg *tenant.Config) error {
		return c.saveBrandConfig(cfg.TenantID, cfg.BrandConfig)
	})
}

// saveBrandConfig saves brand configuration to disk. Callers go through UpdateBrand.
func (c *ConfigService) saveBrandConfig(tenantID string, config *types.BrandConfig) error {
	configPath := filepath.Join(pkgconfig.BackendPath, "config", tenantID)

	// Ensure config directory exists
	if err := os.MkdirAll(configPath, 0o755); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}

	// Save knownResources separately
	if err := c.saveKnownResources(tenantID, config.KnownResources); err != nil {
		return err
	}

	// Save designLibrary separately
	if err := c.saveDesignLibrary(tenantID, config.DesignLibrary); err != nil {
		return err
	}

	// Create copy without KnownResources or DesignLibrary for brand.json
	brandConfigForFile := *config
	brandConfigForFile.KnownResources = nil
	brandConfigForFile.DesignLibrary = nil

	// Write brand config
	brandPath := filepath.Join(configPath, "brand.json")
	data, err := json.MarshalIndent(brandConfigForFile, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal brand config: %w", err)
	}

	if err := utilities.WriteFileAtomic(brandPath, data, 0o644); err != nil {
		return fmt.Errorf("failed to write brand config: %w", err)
	}

	return nil
}

// saveAdvancedConfig writes cfg whole to env.json. Callers go through UpdateAdvanced.
func (c *ConfigService) saveAdvancedConfig(cfg *tenant.Config) error {
	configPath := filepath.Join(pkgconfig.BackendPath, "config", cfg.TenantID, "env.json")

	// Ensure config directory exists
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}

	// This matches the legacy pattern and prevents accidental exposure of computed fields
	configData := map[string]any{
		"TURSO_DATABASE_URL":                  cfg.TursoDatabase,
		"TURSO_AUTH_TOKEN":                    cfg.TursoToken,
		"ADMIN_PASSWORD_HASH":                 cfg.AdminPasswordHash,
		"AAI_API_KEY":                         cfg.AAIAPIKey,
		"CLAUDE_API_KEY":                      cfg.ClaudeAPIKey,
		"OPENAI_API_KEY":                      cfg.OpenAIAPIKey,
		"GEMINI_API_KEY":                      cfg.GeminiAPIKey,
		"TEXT_SERVICE":                        cfg.TextService,
		"STAGING_MODE":                        cfg.StagingMode,
		"YOUTUBE_API_KEY":                     cfg.YouTubeAPIKey,
		"AAI_WEBHOOK_SECRET":                  cfg.AAIWebhookSecret,
		"JWT_SECRET":                          cfg.JWTSecret,
		"AES_KEY":                             cfg.AESKey,
		"TURSO_ENABLED":                       cfg.TursoEnabled,
		"SHOPIFY_STOREFRONT_TOKEN":            cfg.ShopifyStorefrontToken,
		"SHOPIFY_API_SECRET":                  cfg.ShopifyAPISecret,
		"SHOPIFY_STORE_DOMAIN":                cfg.ShopifyStoreDomain,
		"SHOPIFY_API_VERSION":                 cfg.ShopifyAPIVersion,
		"SHOPIFY_ADMIN_SLUG":                  cfg.ShopifyAdminSlug,
		"USER_SETUP_WEBHOOKS":                 cfg.UserSetupWebhooks,
		"RESEND_API_KEY":                      cfg.ResendAPIKey,
		"GOOGLE_OAUTH_CLIENT_ID":              cfg.GoogleOAuthClientID,
		"GOOGLE_OAUTH_CLIENT_SECRET":          cfg.GoogleOAuthClientSecret,
		"GOOGLE_CALENDAR_ID":                  cfg.GoogleCalendarID,
		"GOOGLE_ACCESS_TOKEN":                 cfg.GoogleAccessToken,
		"GOOGLE_REFRESH_TOKEN":                cfg.GoogleRefreshToken,
		"GOOGLE_TOKEN_EXPIRY":                 cfg.GoogleTokenExpiry,
		"YOUTUBE_ACCESS_TOKEN":                cfg.YouTubeAccessToken,
		"YOUTUBE_REFRESH_TOKEN":               cfg.YouTubeRefreshToken,
		"YOUTUBE_TOKEN_EXPIRY":                cfg.YouTubeTokenExpiry,
		"YOUTUBE_CHANNEL_ID":                  cfg.YouTubeChannelID,
		"YOUTUBE_UPLOADS_PLAYLIST_ID":         cfg.YouTubeUploadsPlaylist,
		"YOUTUBE_CHANNEL_TITLE":               cfg.YouTubeChannelTitle,
		"YOUTUBE_CHANNEL_AVATAR":              cfg.YouTubeChannelAvatar,
		"YOUTUBE_PRIVACY_ACCEPTED":            cfg.YouTubePrivacyAccepted,
		"YOUTUBE_DISCONNECTED_AT":             cfg.YouTubeDisconnectedAt,
		"YOUTUBE_HUB_SECRET":                  cfg.YouTubeHubSecret,
		"YOUTUBE_WEBHOOK_BASE":                cfg.YouTubeWebhookBase,
		"YOUTUBE_WEBSUB_EXPIRES_AT":           cfg.YouTubeWebSubExpiresAt,
		"YOUTUBE_WEBSUB_LAST_NOTIFICATION_AT": cfg.YouTubeWebSubLastNotice,
		"YOUTUBE_AUTO_IMPORT":                 cfg.YouTubeAutoImport,
		"YOUTUBE_AUTO_IMPORT_GROUP":           cfg.YouTubeAutoImportGroup,
		"YOUTUBE_TRACK_BROADCASTS":            cfg.YouTubeTrackBroadcasts,
		"BUNNY_API_KEY":                       cfg.BunnyAPIKey,
		"BUNNY_LIBRARY_ID":                    cfg.BunnyLibraryID,
		"BUNNY_LIBRARY_NAME":                  cfg.BunnyLibraryName,
		"BUNNY_LIBRARY_API_KEY":               cfg.BunnyLibraryAPIKey,
		"BUNNY_READONLY_API_KEY":              cfg.BunnyReadOnlyAPIKey,
		"BUNNY_CDN_HOSTNAME":                  cfg.BunnyCDNHostname,
		"ENABLE_STORE":                        cfg.EnableStore,
		"ENABLE_BOOKINGS":                     cfg.EnableBookings,
		"ENABLE_VIDEO":                        cfg.EnableVideo,
		"ENABLE_YOUTUBE":                      cfg.EnableYouTube,
	}
	// HYDRATION_TOKEN is loaded with omitempty, so it is only written while it is set.
	if cfg.HydrationToken != "" {
		configData["HYDRATION_TOKEN"] = cfg.HydrationToken
	}
	// The host's address is in the file of a site a host set up, and of no other. No
	// request can set it (it is not in AdvancedConfigUpdateRequest): the site's secret is
	// sent to it.
	if cfg.SaaSEndpoint != "" {
		configData["TRACTSTACK_SAAS_ENDPOINT"] = cfg.SaaSEndpoint
	}

	data, err := json.MarshalIndent(configData, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}

	if err := utilities.WriteFileAtomic(configPath, data, 0o600); err != nil {
		return fmt.Errorf("failed to write config: %w", err)
	}

	return nil
}

// Private helper methods

// brandAsset is one of the five brand asset fields of an update.
type brandAsset struct {
	key      string  // JSON name, for errors
	value    *string // the URL field: nil keeps, "" removes, else must equal current
	upload   string  // the base64 twin
	current  *string // the field in the config being built
	filename func(ext string) string
	versions bool // OG and OG logo: a new upload bumps STYLES_VER
	mime     string
	raw      []byte
}

// processBase64Assets applies the five asset fields to the config. It checks every
// URL field and every upload (media.ParseImageDataURL) before writing anything, writes
// the uploads (an SVG sanitised, whichever field it is), and returns the media paths
// of the assets they replaced (unless the same path was written) and of the assets set
// to "". Nothing is removed here: the caller removes them once the config is saved.
func (c *ConfigService) processBase64Assets(mediaPath string, request *BrandConfigUpdateRequest, currentConfig *types.BrandConfig) (*types.BrandConfig, []string, error) {
	config := *currentConfig

	newVersion := time.Now().Unix()
	assets := []*brandAsset{
		{key: "LOGO", value: request.Logo, upload: request.LogoBase64, current: &config.Logo,
			filename: func(ext string) string { return "logo." + ext }},
		{key: "WORDMARK", value: request.Wordmark, upload: request.WordmarkBase64, current: &config.Wordmark,
			filename: func(ext string) string { return "wordmark." + ext }},
		{key: "FAVICON", value: request.Favicon, upload: request.FaviconBase64, current: &config.Favicon,
			filename: func(ext string) string { return "favicon." + ext }},
		{key: "OG", value: request.OG, upload: request.OGBase64, current: &config.OG, versions: true,
			filename: func(ext string) string { return fmt.Sprintf("og-v%d.%s", newVersion, ext) }},
		{key: "OGLOGO", value: request.OGLogo, upload: request.OGLogoBase64, current: &config.OGLogo, versions: true,
			filename: func(ext string) string { return fmt.Sprintf("oglogo-v%d.%s", newVersion, ext) }},
	}

	// Check every URL field and every upload before writing anything.
	for _, asset := range assets {
		if asset.upload != "" {
			mime, raw, err := media.ParseImageDataURL(asset.upload)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: %w", asset.key, err)
			}
			asset.mime, asset.raw = mime, raw
			continue
		}
		if asset.value != nil && *asset.value != "" && *asset.value != *asset.current {
			return nil, nil, fmt.Errorf("%s %w", asset.key, ErrBrandAssetValue)
		}
	}

	targetDir := filepath.Join(mediaPath, "images/brand")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return nil, nil, fmt.Errorf("failed to create media directory: %w", err)
	}

	var replaced []string
	for _, asset := range assets {
		old := *asset.current
		switch {
		case asset.upload != "":
			filename := asset.filename(media.ExtensionForMIME(asset.mime))
			if _, err := media.WriteImageFile(targetDir, filename, asset.mime, asset.raw); err != nil {
				return nil, nil, fmt.Errorf("failed to process %s: %w", asset.key, err)
			}
			relativePath := "/media/" + filepath.ToSlash(filepath.Join("images/brand", filename))
			*asset.current = relativePath
			if asset.versions {
				config.StylesVer = newVersion
			}
			// The old file goes unless the upload was written over it (same name and
			// extension).
			if old != "" && old != relativePath {
				replaced = append(replaced, old)
			}
		case asset.value != nil && *asset.value == "":
			*asset.current = ""
			if old != "" {
				replaced = append(replaced, old)
			}
		}
	}

	return &config, replaced, nil
}

// RemoveBrandAssets deletes brand asset files that a saved update replaced or removed.
// Each media path must lie under images/brand of mediaPath; anything else is left in
// place and logged. A file already gone counts as removed; any other failure is
// logged at Warn.
func (c *ConfigService) RemoveBrandAssets(mediaPath string, mediaURLs []string) {
	for _, mediaURL := range mediaURLs {
		path, err := utilities.ResolveMediaURL(mediaPath, mediaURL, "images/brand")
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				c.logger.Content().Warn("Refused to remove brand asset outside the brand images directory", "path", mediaURL, "error", err)
			}
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			c.logger.Content().Warn("Failed to remove old brand asset", "path", path, "error", err)
		}
	}
}

func (c *ConfigService) updateBrandConfigFields(config *types.BrandConfig, request *BrandConfigUpdateRequest) *types.BrandConfig {
	// Update brand styling fields (strings protected with != "")
	if request.BrandColours != "" {
		config.BrandColours = request.BrandColours
	}
	if request.Theme != "" {
		config.Theme = request.Theme
	}
	if request.SiteURL != "" {
		config.SiteURL = request.SiteURL
	}
	// The language tag is written into every page's html element, so it is stored trimmed.
	if lang := strings.TrimSpace(request.SiteLang); lang != "" {
		config.SiteLang = lang
	}
	// Slogan and footer may be empty, so "" clears them; only an omitted one is kept.
	if request.Slogan != nil {
		config.Slogan = strings.TrimSpace(*request.Slogan)
	}

	// Update site configuration fields (strings protected with != "")
	if request.WordmarkMode != "" {
		config.WordmarkMode = request.WordmarkMode
	}
	if request.HomeSlug != "" {
		config.HomeSlug = request.HomeSlug
	}
	if request.TractStackHomeSlug != "" {
		config.TractStackHomeSlug = request.TractStackHomeSlug
	}
	if request.Footer != nil {
		config.Footer = strings.TrimSpace(*request.Footer)
	}
	if request.AdminEmail != "" {
		config.AdminEmail = request.AdminEmail
	}
	if request.AdminEmailName != "" {
		config.AdminEmailName = request.AdminEmailName
	}

	// Update SEO and social fields (strings protected with != "")
	if request.OGTitle != "" {
		config.OGTitle = request.OGTitle
	}
	if request.OGAuthor != "" {
		config.OGAuthor = request.OGAuthor
	}
	if request.OGDesc != "" {
		config.OGDesc = request.OGDesc
	}
	if request.OGCardBg != "" {
		config.OGCardBg = request.OGCardBg
	}
	if request.OGCardText != "" {
		config.OGCardText = request.OGCardText
	}
	if request.OGCardLogo != "" {
		config.OGCardLogo = request.OGCardLogo
	}
	if request.GTag != "" {
		config.Gtag = request.GTag
	}
	if request.Socials != "" {
		config.Socials = request.Socials
	}

	// The five asset fields are applied by processBase64Assets.

	// SITE_INIT is one-way: ProcessBrandConfigUpdate sets it when the request sends
	// true, and false is ignored (the hydration home-slug step echoes it).
	if request.OpenDemo != nil {
		config.OpenDemo = *request.OpenDemo
	}
	if request.ShowShopifyHelper != nil {
		config.ShowShopifyHelper = *request.ShowShopifyHelper
	}
	if request.StorykeeperKinds != nil {
		kinds := append([]string{}, *request.StorykeeperKinds...)
		config.StorykeeperKinds = &kinds
	}
	if request.SetupSkipped != nil {
		config.SetupSkipped = append([]string{}, *request.SetupSkipped...)
	}

	// Update known resources (already properly protected with != nil)
	if request.KnownResources != nil {
		config.KnownResources = request.KnownResources
	}

	// Update design library (already properly protected with != nil)
	if request.DesignLibrary != nil {
		config.DesignLibrary = request.DesignLibrary
	}

	// Update shopify scheduling config
	if request.Scheduling != nil {
		if request.Scheduling.RemoteOnly {
			request.Scheduling.AllowRemote = true
		}
		config.Scheduling = *request.Scheduling
	}

	return config
}

func (c *ConfigService) saveKnownResources(tenantID string, knownResources *types.KnownResourcesConfig) error {
	if knownResources == nil {
		return nil // Nothing to save
	}

	configPath := filepath.Join(pkgconfig.BackendPath, "config", tenantID)

	// Ensure config directory exists
	if err := os.MkdirAll(configPath, 0o755); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}

	// Write known resources config
	knownResourcesPath := filepath.Join(configPath, "knownResources.json")
	data, err := json.MarshalIndent(knownResources, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal known resources config: %w", err)
	}

	if err := utilities.WriteFileAtomic(knownResourcesPath, data, 0o644); err != nil {
		return fmt.Errorf("failed to write known resources config: %w", err)
	}

	return nil
}

func (c *ConfigService) saveDesignLibrary(tenantID string, designLibrary *types.DesignLibraryConfig) error {
	if designLibrary == nil {
		return nil // Nothing to save
	}

	configPath := filepath.Join(pkgconfig.BackendPath, "config", tenantID)

	// Ensure config directory exists
	if err := os.MkdirAll(configPath, 0o755); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}

	// Write design library config
	designLibraryPath := filepath.Join(configPath, "designLibrary.json")
	data, err := json.MarshalIndent(designLibrary, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal design library config: %w", err)
	}

	if err := utilities.WriteFileAtomic(designLibraryPath, data, 0o644); err != nil {
		return fmt.Errorf("failed to write design library config: %w", err)
	}

	return nil
}

func (c *ConfigService) updateBrandColorsInCustomCSS(mediaPath, brandColours string) error {
	// AuthoriseBrandUpdate has already refused an invalid value with a 400; this
	// parse only trims the eight colours.
	colors, err := parseBrandColours(brandColours)
	if err != nil {
		return err
	}

	// CSS file paths
	cssPath := filepath.Join(mediaPath, "css", "custom.css")
	// The same locks ExtendCustomCSSService and a site restore take for this file: the
	// write mutex keeps an Extend save from landing between this read and write.
	lock := pathLock(cssPath)
	lock.RLock()
	defer lock.RUnlock()
	mu := writeMutex(cssPath)
	mu.Lock()
	defer mu.Unlock()

	// Read current CSS
	content, err := os.ReadFile(cssPath)
	if err != nil {
		return fmt.Errorf("failed to read custom.css: %w", err)
	}

	// Replace brand color values
	updatedContent := string(content)
	for i, color := range colors {
		pattern := fmt.Sprintf(`(--brand-%d:\s*)#[a-fA-F0-9]{6}(;)`, i+1)
		replacement := fmt.Sprintf("${1}#%s${2}", color)
		re := regexp.MustCompile(pattern)
		updatedContent = re.ReplaceAllString(updatedContent, replacement)
	}

	if err := utilities.WriteFileAtomic(cssPath, []byte(updatedContent), 0o644); err != nil {
		return fmt.Errorf("failed to write custom.css: %w", err)
	}

	return nil
}
