// Package services provides application-level orchestration services
package services

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/mail"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/performance"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"

	"golang.org/x/crypto/bcrypt"
)

// ConfigService handles configuration management operations
type ConfigService struct {
	logger      *logging.ChanneledLogger
	perfTracker *performance.Tracker
}

// NewConfigService creates a new configuration service
func NewConfigService(logger *logging.ChanneledLogger, perfTracker *performance.Tracker) *ConfigService {
	return &ConfigService{
		logger:      logger,
		perfTracker: perfTracker,
	}
}

// BrandConfigUpdateRequest holds the request structure for brand config updates
type BrandConfigUpdateRequest struct {
	// Brand Styling Fields
	BrandColours string `json:"BRAND_COLOURS,omitempty"`
	Theme        string `json:"THEME,omitempty"`

	// Site Configuration Fields
	SiteInit           *bool  `json:"SITE_INIT,omitempty"`
	WordmarkMode       string `json:"WORDMARK_MODE,omitempty"`
	HomeSlug           string `json:"HOME_SLUG,omitempty"`
	TractStackHomeSlug string `json:"TRACTSTACK_HOME_SLUG,omitempty"`
	OpenDemo           *bool  `json:"OPEN_DEMO,omitempty"`
	SiteURL            string `json:"SITE_URL,omitempty"`
	Slogan             string `json:"SLOGAN,omitempty"`
	Footer             string `json:"FOOTER,omitempty"`
	AdminEmail         string `json:"ADMIN_EMAIL,omitempty"`
	AdminEmailName     string `json:"ADMIN_EMAIL_NAME,omitempty"`

	// SEO and Social Fields
	OGTitle  string `json:"OGTITLE,omitempty"`
	OGAuthor string `json:"OGAUTHOR,omitempty"`
	OGDesc   string `json:"OGDESC,omitempty"`
	GTag     string `json:"GTAG,omitempty"`
	Socials  string `json:"SOCIALS,omitempty"`

	// Existing Asset URL Fields (when not uploading new)
	Logo     string `json:"LOGO,omitempty"`
	Wordmark string `json:"WORDMARK,omitempty"`
	OG       string `json:"OG,omitempty"`
	OGLogo   string `json:"OGLOGO,omitempty"`
	Favicon  string `json:"FAVICON,omitempty"`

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
}

// AdvancedConfigUpdateRequest holds the request structure for advanced config updates
type AdvancedConfigUpdateRequest struct {
	TursoDatabaseURL        string `json:"turso_database_url,omitempty"`
	TursoAuthToken          string `json:"turso_auth_token,omitempty"`
	EmailHost               string `json:"email_host,omitempty"`
	EmailPort               int    `json:"email_port,omitempty"`
	EmailUser               string `json:"email_user,omitempty"`
	EmailPass               string `json:"email_pass,omitempty"`
	EmailFrom               string `json:"email_from,omitempty"`
	AdminPassword           string `json:"admin_password,omitempty"`
	AAIAPIKey               string `json:"aai_api_key,omitempty"`
	ShopifyStorefrontToken  string `json:"SHOPIFY_STOREFRONT_TOKEN,omitempty"`
	ShopifyAPISecret        string `json:"SHOPIFY_API_SECRET,omitempty"`
	ShopifyStoreDomain      string `json:"SHOPIFY_STORE_DOMAIN,omitempty"`
	ShopifyAPIVersion       string `json:"SHOPIFY_API_VERSION,omitempty"`
	ShopifyAdminSlug        string `json:"SHOPIFY_ADMIN_SLUG,omitempty"`
	UserSetupWebhooks       *bool  `json:"USER_SETUP_WEBHOOKS,omitempty"`
	ResendAPIKey            string `json:"RESEND_API_KEY,omitempty"`
	GoogleOAuthClientID     string `json:"GOOGLE_OAUTH_CLIENT_ID,omitempty"`
	GoogleOAuthClientSecret string `json:"GOOGLE_OAUTH_CLIENT_SECRET,omitempty"`
	GoogleCalendarID        string `json:"GOOGLE_CALENDAR_ID,omitempty"`
	GoogleAccessToken       string `json:"GOOGLE_ACCESS_TOKEN,omitempty"`
	GoogleRefreshToken      string `json:"GOOGLE_REFRESH_TOKEN,omitempty"`
	GoogleTokenExpiry       string `json:"GOOGLE_TOKEN_EXPIRY,omitempty"`
	BunnyAPIKey             string `json:"BUNNY_API_KEY,omitempty"`
	BunnyLibraryID          string `json:"BUNNY_LIBRARY_ID,omitempty"`
	TursoEnabled            *bool  `json:"turso_enabled,omitempty"`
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

// ProcessBrandConfigUpdate processes brand configuration updates including base64 assets
func (c *ConfigService) ProcessBrandConfigUpdate(
	mediaPath string,
	request *BrandConfigUpdateRequest,
	currentConfig *types.BrandConfig,
) (*types.BrandConfig, error) {
	updatedConfig := *currentConfig

	// Process base64 assets
	processedConfig, err := c.processBase64Assets(mediaPath, request, &updatedConfig)
	if err != nil {
		return nil, err
	}

	// Update custom CSS if brand colors changed
	colorsChanged := request.BrandColours != "" && request.BrandColours != currentConfig.BrandColours
	if colorsChanged {
		if err := c.updateBrandColorsInCustomCSS(mediaPath, request.BrandColours); err != nil {
			return nil, fmt.Errorf("failed to update brand colors in CSS: %w", err)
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

	return finalConfig, nil
}

// ProcessAdvancedConfigUpdate processes advanced configuration updates
func (c *ConfigService) ProcessAdvancedConfigUpdate(
	request *AdvancedConfigUpdateRequest,
	tenantCtx *tenant.Context,
) error {
	if request.TursoDatabaseURL != "" {
		tenantCtx.Config.TursoDatabase = request.TursoDatabaseURL
	}
	if request.TursoAuthToken != "" {
		tenantCtx.Config.TursoToken = request.TursoAuthToken
	}
	if request.AdminPassword != "" {
		hash, err := bcrypt.GenerateFromPassword([]byte(request.AdminPassword), bcrypt.DefaultCost)
		if err != nil {
			return fmt.Errorf("failed to hash admin password: %w", err)
		}
		tenantCtx.Config.AdminPasswordHash = string(hash)
	}
	if request.AAIAPIKey != "" {
		tenantCtx.Config.AAIAPIKey = request.AAIAPIKey
	}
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
	if request.GoogleAccessToken != "" {
		tenantCtx.Config.GoogleAccessToken = request.GoogleAccessToken
	}
	if request.GoogleRefreshToken != "" {
		tenantCtx.Config.GoogleRefreshToken = request.GoogleRefreshToken
	}
	if request.GoogleTokenExpiry != "" {
		tenantCtx.Config.GoogleTokenExpiry = request.GoogleTokenExpiry
	}
	if request.BunnyAPIKey != "" {
		tenantCtx.Config.BunnyAPIKey = request.BunnyAPIKey
	}
	if request.BunnyLibraryID != "" {
		tenantCtx.Config.BunnyLibraryID = request.BunnyLibraryID
	}
	if request.TursoEnabled != nil {
		tenantCtx.Config.TursoEnabled = *request.TursoEnabled
	}
	return nil
}

// EnsureAAIWebhookSecret creates the secret AssemblyAI sends back on its webhook, once,
// when the tenant has a Bunny library and no secret yet. It only changes the in-memory
// config; the caller saves it with SaveAdvancedConfig. No endpoint returns the secret.
func (c *ConfigService) EnsureAAIWebhookSecret(tenantCtx *tenant.Context) error {
	cfg := tenantCtx.Config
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

// TestTursoConnection tests connectivity to a Turso database
func (c *ConfigService) TestTursoConnection(databaseURL, authToken string) error {
	if databaseURL == "" || authToken == "" {
		return fmt.Errorf("database URL and auth token are required")
	}

	// Create connection string
	connectionString := fmt.Sprintf("%s?authToken=%s", databaseURL, authToken)

	// Test connection
	db, err := sql.Open(tursoretry.DriverName, connectionString)
	if err != nil {
		return fmt.Errorf("failed to open database connection: %w", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			c.logger.Database().Error("Failed to close Turso connection test", "error", err)
		}
	}()

	// Test with simple query
	var result int
	err = db.QueryRow("SELECT 1").Scan(&result)
	if err != nil {
		return fmt.Errorf("connection test failed: %w", err)
	}

	if result != 1 {
		return fmt.Errorf("unexpected test result: %d", result)
	}

	return nil
}

// SaveBrandConfig saves brand configuration to disk
func (c *ConfigService) SaveBrandConfig(tenantID string, config *types.BrandConfig) error {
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

	if err := os.WriteFile(brandPath, data, 0o644); err != nil {
		return fmt.Errorf("failed to write brand config: %w", err)
	}

	return nil
}

// SaveAdvancedConfig saves advanced configuration to disk
func (c *ConfigService) SaveAdvancedConfig(tenantCtx *tenant.Context) error {
	configPath := filepath.Join(pkgconfig.BackendPath, "config", tenantCtx.Config.TenantID, "env.json")

	// Ensure config directory exists
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}

	// This matches the legacy pattern and prevents accidental exposure of computed fields
	configData := map[string]any{
		"TURSO_DATABASE_URL":                  tenantCtx.Config.TursoDatabase,
		"TURSO_AUTH_TOKEN":                    tenantCtx.Config.TursoToken,
		"ADMIN_PASSWORD_HASH":                 tenantCtx.Config.AdminPasswordHash,
		"AAI_API_KEY":                         tenantCtx.Config.AAIAPIKey,
		"AAI_WEBHOOK_SECRET":                  tenantCtx.Config.AAIWebhookSecret,
		"JWT_SECRET":                          tenantCtx.Config.JWTSecret,
		"AES_KEY":                             tenantCtx.Config.AESKey,
		"TURSO_ENABLED":                       tenantCtx.Config.TursoEnabled,
		"SHOPIFY_STOREFRONT_TOKEN":            tenantCtx.Config.ShopifyStorefrontToken,
		"SHOPIFY_API_SECRET":                  tenantCtx.Config.ShopifyAPISecret,
		"SHOPIFY_STORE_DOMAIN":                tenantCtx.Config.ShopifyStoreDomain,
		"SHOPIFY_API_VERSION":                 tenantCtx.Config.ShopifyAPIVersion,
		"SHOPIFY_ADMIN_SLUG":                  tenantCtx.Config.ShopifyAdminSlug,
		"USER_SETUP_WEBHOOKS":                 tenantCtx.Config.UserSetupWebhooks,
		"RESEND_API_KEY":                      tenantCtx.Config.ResendAPIKey,
		"GOOGLE_OAUTH_CLIENT_ID":              tenantCtx.Config.GoogleOAuthClientID,
		"GOOGLE_OAUTH_CLIENT_SECRET":          tenantCtx.Config.GoogleOAuthClientSecret,
		"GOOGLE_CALENDAR_ID":                  tenantCtx.Config.GoogleCalendarID,
		"GOOGLE_ACCESS_TOKEN":                 tenantCtx.Config.GoogleAccessToken,
		"GOOGLE_REFRESH_TOKEN":                tenantCtx.Config.GoogleRefreshToken,
		"GOOGLE_TOKEN_EXPIRY":                 tenantCtx.Config.GoogleTokenExpiry,
		"YOUTUBE_ACCESS_TOKEN":                tenantCtx.Config.YouTubeAccessToken,
		"YOUTUBE_REFRESH_TOKEN":               tenantCtx.Config.YouTubeRefreshToken,
		"YOUTUBE_TOKEN_EXPIRY":                tenantCtx.Config.YouTubeTokenExpiry,
		"YOUTUBE_CHANNEL_ID":                  tenantCtx.Config.YouTubeChannelID,
		"YOUTUBE_UPLOADS_PLAYLIST_ID":         tenantCtx.Config.YouTubeUploadsPlaylist,
		"YOUTUBE_CHANNEL_TITLE":               tenantCtx.Config.YouTubeChannelTitle,
		"YOUTUBE_CHANNEL_AVATAR":              tenantCtx.Config.YouTubeChannelAvatar,
		"YOUTUBE_PRIVACY_ACCEPTED":            tenantCtx.Config.YouTubePrivacyAccepted,
		"YOUTUBE_DISCONNECTED_AT":             tenantCtx.Config.YouTubeDisconnectedAt,
		"YOUTUBE_HUB_SECRET":                  tenantCtx.Config.YouTubeHubSecret,
		"YOUTUBE_WEBHOOK_BASE":                tenantCtx.Config.YouTubeWebhookBase,
		"YOUTUBE_WEBSUB_EXPIRES_AT":           tenantCtx.Config.YouTubeWebSubExpiresAt,
		"YOUTUBE_WEBSUB_LAST_NOTIFICATION_AT": tenantCtx.Config.YouTubeWebSubLastNotice,
		"YOUTUBE_AUTO_IMPORT":                 tenantCtx.Config.YouTubeAutoImport,
		"YOUTUBE_AUTO_IMPORT_GROUP":           tenantCtx.Config.YouTubeAutoImportGroup,
		"YOUTUBE_TRACK_BROADCASTS":            tenantCtx.Config.YouTubeTrackBroadcasts,
		"BUNNY_API_KEY":                       tenantCtx.Config.BunnyAPIKey,
		"BUNNY_LIBRARY_ID":                    tenantCtx.Config.BunnyLibraryID,
		"BUNNY_LIBRARY_NAME":                  tenantCtx.Config.BunnyLibraryName,
		"BUNNY_LIBRARY_API_KEY":               tenantCtx.Config.BunnyLibraryAPIKey,
		"BUNNY_READONLY_API_KEY":              tenantCtx.Config.BunnyReadOnlyAPIKey,
		"BUNNY_CDN_HOSTNAME":                  tenantCtx.Config.BunnyCDNHostname,
		"ENABLE_STORE":                        tenantCtx.Config.EnableStore,
		"ENABLE_BOOKINGS":                     tenantCtx.Config.EnableBookings,
		"ENABLE_VIDEO":                        tenantCtx.Config.EnableVideo,
		"ENABLE_YOUTUBE":                      tenantCtx.Config.EnableYouTube,
	}
	// HYDRATION_TOKEN is loaded with omitempty, so it is only written while it is set.
	if tenantCtx.Config.HydrationToken != "" {
		configData["HYDRATION_TOKEN"] = tenantCtx.Config.HydrationToken
	}

	data, err := json.MarshalIndent(configData, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}

	if err := os.WriteFile(configPath, data, 0o600); err != nil {
		return fmt.Errorf("failed to write config: %w", err)
	}

	return nil
}

// Private helper methods

func (c *ConfigService) processBase64Assets(mediaPath string, request *BrandConfigUpdateRequest, currentConfig *types.BrandConfig) (*types.BrandConfig, error) {
	config := *currentConfig

	if err := os.MkdirAll(filepath.Join(mediaPath, "images/brand"), 0o755); err != nil {
		return nil, fmt.Errorf("failed to create media directory: %w", err)
	}

	// Logo processing
	if request.LogoBase64 == "" && request.Logo == "" {
		// Remove file
		if config.Logo != "" {
			oldPath := filepath.Join(mediaPath, strings.TrimPrefix(config.Logo, "/media/"))
			go func() { _ = os.Remove(oldPath) }()
		}
		config.Logo = ""
	} else if request.LogoBase64 != "" {
		// Add file (remove old if exists)
		if config.Logo != "" {
			oldPath := filepath.Join(mediaPath, strings.TrimPrefix(config.Logo, "/media/"))
			go func() { _ = os.Remove(oldPath) }()
		}
		filename := "logo" + c.getExtensionFromBase64(request.LogoBase64)
		targetDir := filepath.Join(mediaPath, "images/brand")

		if strings.Contains(request.LogoBase64, "data:image/svg+xml") {
			relativePath, err := c.processSVG(request.LogoBase64, filename, targetDir)
			if err != nil {
				return nil, fmt.Errorf("failed to process logo SVG: %w", err)
			}
			config.Logo = relativePath
		} else {
			relativePath, err := c.processBinaryImage(request.LogoBase64, filename, targetDir)
			if err != nil {
				return nil, fmt.Errorf("failed to process logo: %w", err)
			}
			config.Logo = relativePath
		}
	}

	// Wordmark processing
	if request.WordmarkBase64 == "" && request.Wordmark == "" {
		// Remove file
		if config.Wordmark != "" {
			oldPath := filepath.Join(mediaPath, strings.TrimPrefix(config.Wordmark, "/media/"))
			go func() { _ = os.Remove(oldPath) }()
		}
		config.Wordmark = ""
	} else if request.WordmarkBase64 != "" {
		// Add file (remove old if exists)
		if config.Wordmark != "" {
			oldPath := filepath.Join(mediaPath, strings.TrimPrefix(config.Wordmark, "/media/"))
			go func() { _ = os.Remove(oldPath) }()
		}
		filename := "wordmark" + c.getExtensionFromBase64(request.WordmarkBase64)
		targetDir := filepath.Join(mediaPath, "images/brand")

		if strings.Contains(request.WordmarkBase64, "data:image/svg+xml") {
			relativePath, err := c.processSVG(request.WordmarkBase64, filename, targetDir)
			if err != nil {
				return nil, fmt.Errorf("failed to process wordmark SVG: %w", err)
			}
			config.Wordmark = relativePath
		} else {
			relativePath, err := c.processBinaryImage(request.WordmarkBase64, filename, targetDir)
			if err != nil {
				return nil, fmt.Errorf("failed to process wordmark: %w", err)
			}
			config.Wordmark = relativePath
		}
	}

	// Favicon processing
	if request.FaviconBase64 == "" && request.Favicon == "" {
		// Remove file
		if config.Favicon != "" {
			oldPath := filepath.Join(mediaPath, strings.TrimPrefix(config.Favicon, "/media/"))
			go func() { _ = os.Remove(oldPath) }()
		}
		config.Favicon = ""
	} else if request.FaviconBase64 != "" {
		// Add file (remove old if exists)
		if config.Favicon != "" {
			oldPath := filepath.Join(mediaPath, strings.TrimPrefix(config.Favicon, "/media/"))
			go func() { _ = os.Remove(oldPath) }()
		}
		filename := "favicon" + c.getExtensionFromBase64(request.FaviconBase64)
		targetDir := filepath.Join(mediaPath, "images/brand")

		relativePath, err := c.processBinaryImage(request.FaviconBase64, filename, targetDir)
		if err != nil {
			return nil, fmt.Errorf("failed to process favicon: %w", err)
		}
		config.Favicon = relativePath
	}

	// OG Image processing
	if request.OGBase64 == "" && request.OG == "" {
		// Remove file
		if config.OG != "" {
			oldPath := filepath.Join(mediaPath, strings.TrimPrefix(config.OG, "/media/"))
			go func() { _ = os.Remove(oldPath) }()
		}
		config.OG = ""
	} else if request.OGBase64 != "" {
		// Add file (remove old if exists)
		if config.OG != "" {
			oldPath := filepath.Join(mediaPath, strings.TrimPrefix(config.OG, "/media/"))
			go func() { _ = os.Remove(oldPath) }()
		}
		newVersion := time.Now().Unix()
		filename := fmt.Sprintf("og-v%d%s", newVersion, c.getExtensionFromBase64(request.OGBase64))
		targetDir := filepath.Join(mediaPath, "images/brand")

		relativePath, err := c.processBinaryImage(request.OGBase64, filename, targetDir)
		if err != nil {
			return nil, fmt.Errorf("failed to process OG image: %w", err)
		}
		config.OG = relativePath
		config.StylesVer = newVersion
	}

	// OG Logo processing
	if request.OGLogoBase64 == "" && request.OGLogo == "" {
		// Remove file
		if config.OGLogo != "" {
			oldPath := filepath.Join(mediaPath, strings.TrimPrefix(config.OGLogo, "/media/"))
			go func() { _ = os.Remove(oldPath) }()
		}
		config.OGLogo = ""
	} else if request.OGLogoBase64 != "" {
		// Add file (remove old if exists)
		if config.OGLogo != "" {
			oldPath := filepath.Join(mediaPath, strings.TrimPrefix(config.OGLogo, "/media/"))
			go func() { _ = os.Remove(oldPath) }()
		}
		newVersion := time.Now().Unix()
		filename := fmt.Sprintf("oglogo-v%d%s", newVersion, c.getExtensionFromBase64(request.OGLogoBase64))
		targetDir := filepath.Join(mediaPath, "images/brand")

		relativePath, err := c.processBinaryImage(request.OGLogoBase64, filename, targetDir)
		if err != nil {
			return nil, fmt.Errorf("failed to process OG logo: %w", err)
		}
		config.OGLogo = relativePath
		config.StylesVer = newVersion
	}

	return &config, nil
}

func (c *ConfigService) getExtensionFromBase64(data string) string {
	switch {
	case strings.Contains(data, "data:image/svg+xml"):
		return ".svg"
	case strings.Contains(data, "data:image/png"):
		return ".png"
	case strings.Contains(data, "data:image/jpeg") || strings.Contains(data, "data:image/jpg"):
		return ".jpg"
	case strings.Contains(data, "data:image/x-icon") || strings.Contains(data, "data:image/vnd.microsoft.icon"):
		return ".ico"
	case strings.Contains(data, "data:image/webp"):
		return ".webp"
	default:
		return ".png" // Fallback
	}
}

func (c *ConfigService) processSVG(data, filename, targetDir string) (string, error) {
	svgPattern := regexp.MustCompile(`^data:image/svg\+xml;base64,`)
	if !svgPattern.MatchString(data) {
		return "", fmt.Errorf("invalid SVG base64 format")
	}

	// Strip prefix and decode
	b64Data := svgPattern.ReplaceAllString(data, "")
	decoded, err := base64.StdEncoding.DecodeString(b64Data)
	if err != nil {
		return "", fmt.Errorf("failed to decode base64: %w", err)
	}

	// Write as UTF-8 text
	fullPath := filepath.Join(targetDir, filename)
	if err := os.WriteFile(fullPath, decoded, 0o644); err != nil {
		return "", fmt.Errorf("failed to write SVG file: %w", err)
	}

	return "/media/" + filepath.Join("images/brand", filename), nil
}

func (c *ConfigService) processBinaryImage(data, filename, targetDir string) (string, error) {
	binaryPattern := regexp.MustCompile(`^data:image/[^;]+;base64,`)
	if !binaryPattern.MatchString(data) {
		return "", fmt.Errorf("invalid binary image base64 format")
	}

	// Strip prefix and decode
	b64Data := binaryPattern.ReplaceAllString(data, "")
	decoded, err := base64.StdEncoding.DecodeString(b64Data)
	if err != nil {
		return "", fmt.Errorf("failed to decode base64: %w", err)
	}

	// Write as binary
	fullPath := filepath.Join(targetDir, filename)
	if err := os.WriteFile(fullPath, decoded, 0o644); err != nil {
		return "", fmt.Errorf("failed to write binary file: %w", err)
	}

	return "/media/" + filepath.Join("images/brand", filename), nil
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
	if request.Slogan != "" {
		config.Slogan = request.Slogan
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
	if request.Footer != "" {
		config.Footer = request.Footer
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
	if request.GTag != "" {
		config.Gtag = request.GTag
	}
	if request.Socials != "" {
		config.Socials = request.Socials
	}

	// Handle asset URLs only when not uploading new files (strings protected with != "")
	if request.Logo != "" && request.LogoBase64 == "" {
		config.Logo = request.Logo
	}
	if request.Wordmark != "" && request.WordmarkBase64 == "" {
		config.Wordmark = request.Wordmark
	}
	if request.OG != "" && request.OGBase64 == "" {
		config.OG = request.OG
	}
	if request.OGLogo != "" && request.OGLogoBase64 == "" {
		config.OGLogo = request.OGLogo
	}
	if request.Favicon != "" && request.FaviconBase64 == "" {
		config.Favicon = request.Favicon
	}

	if request.SiteInit != nil {
		config.SiteInit = *request.SiteInit
	}
	if request.OpenDemo != nil {
		config.OpenDemo = *request.OpenDemo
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

	if err := os.WriteFile(knownResourcesPath, data, 0o644); err != nil {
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

	if err := os.WriteFile(designLibraryPath, data, 0o644); err != nil {
		return fmt.Errorf("failed to write design library config: %w", err)
	}

	return nil
}

func (c *ConfigService) updateBrandColorsInCustomCSS(mediaPath, brandColours string) error {
	// Parse comma-separated colors
	colors := strings.Split(brandColours, ",")
	if len(colors) != 8 {
		return fmt.Errorf("expected 8 brand colors, got %d", len(colors))
	}

	// Validate colors are valid hex
	hexPattern := regexp.MustCompile("^[a-fA-F0-9]{6}$")
	for i, color := range colors {
		color = strings.TrimSpace(color)
		if len(color) != 6 {
			return fmt.Errorf("invalid hex color at position %d: %s", i+1, color)
		}
		// Validate hex characters
		if !hexPattern.MatchString(color) {
			return fmt.Errorf("invalid hex color at position %d: %s", i+1, color)
		}
		colors[i] = color
	}

	// CSS file paths
	cssPath := filepath.Join(mediaPath, "css", "custom.css")
	tmpPath := cssPath + ".tmp"
	goodPath := cssPath + ".good"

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

	// Write to temp file
	if err := os.WriteFile(tmpPath, []byte(updatedContent), 0o644); err != nil {
		return fmt.Errorf("failed to write temp CSS: %w", err)
	}

	// Verify temp file can be read
	if _, err := os.ReadFile(tmpPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("failed to verify temp CSS: %w", err)
	}

	// Atomic replacement: backup original, activate new
	if err := os.Rename(cssPath, goodPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("failed to backup CSS: %w", err)
	}

	if err := os.Rename(tmpPath, cssPath); err != nil {
		// Restore from backup on failure. This MUST be synchronous.
		_ = os.Rename(goodPath, cssPath)
		_ = os.Remove(tmpPath)
		return fmt.Errorf("failed to activate new CSS: %w", err)
	}

	return nil
}
