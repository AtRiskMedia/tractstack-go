// Package tenant handles loading and providing tenant-specific configurations.
package tenant

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// Config represents the structure of a single tenant's configuration
type Config struct {
	TenantID                string             `json:"tenantId"`
	Status                  string             `json:"status"`
	DatabaseType            string             `json:"databaseType"`
	TursoDatabase           string             `json:"TURSO_DATABASE_URL"`
	TursoToken              string             `json:"TURSO_AUTH_TOKEN"`
	AAIAPIKey               string             `json:"AAI_API_KEY"`
	ClaudeAPIKey            string             `json:"CLAUDE_API_KEY"`
	OpenAIAPIKey            string             `json:"OPENAI_API_KEY,omitempty"`
	GeminiAPIKey            string             `json:"GEMINI_API_KEY,omitempty"`
	TextService             string             `json:"TEXT_SERVICE,omitempty"`
	HostedPlan              string             `json:"HOSTED_PLAN,omitempty"`    // the plan of a site tractstack-saas set up; empty on any other
	HostedEndsOn            string             `json:"HOSTED_ENDS_ON,omitempty"` // when its free days end, RFC 3339
	HostedOffline           bool               `json:"HOSTED_OFFLINE,omitempty"` // visitors are told that it is unavailable
	StagingMode             bool               `json:"STAGING_MODE,omitempty"`   // search engines are asked not to list the site
	YouTubeAPIKey           string             `json:"YOUTUBE_API_KEY"`
	AAIWebhookSecret        string             `json:"AAI_WEBHOOK_SECRET"`
	JWTSecret               string             `json:"JWT_SECRET"`
	AESKey                  string             `json:"AES_KEY"`
	TursoEnabled            bool               `json:"TURSO_ENABLED"`
	AdminPasswordHash       string             `json:"ADMIN_PASSWORD_HASH,omitempty"`
	HydrationToken          string             `json:"HYDRATION_TOKEN,omitempty"`
	ShopifyStorefrontToken  string             `json:"SHOPIFY_STOREFRONT_TOKEN"`
	ShopifyAPISecret        string             `json:"SHOPIFY_API_SECRET"`
	ShopifyStoreDomain      string             `json:"SHOPIFY_STORE_DOMAIN"`
	ShopifyAPIVersion       string             `json:"SHOPIFY_API_VERSION"`
	ShopifyAdminSlug        string             `json:"SHOPIFY_ADMIN_SLUG"`
	UserSetupWebhooks       bool               `json:"USER_SETUP_WEBHOOKS"`
	ResendAPIKey            string             `json:"RESEND_API_KEY"`
	GoogleOAuthClientID     string             `json:"GOOGLE_OAUTH_CLIENT_ID"`
	GoogleOAuthClientSecret string             `json:"GOOGLE_OAUTH_CLIENT_SECRET"`
	GoogleCalendarID        string             `json:"GOOGLE_CALENDAR_ID"`
	GoogleAccessToken       string             `json:"GOOGLE_ACCESS_TOKEN"`
	GoogleRefreshToken      string             `json:"GOOGLE_REFRESH_TOKEN"`
	GoogleTokenExpiry       string             `json:"GOOGLE_TOKEN_EXPIRY"`
	YouTubeAccessToken      string             `json:"YOUTUBE_ACCESS_TOKEN"`
	YouTubeRefreshToken     string             `json:"YOUTUBE_REFRESH_TOKEN"`
	YouTubeTokenExpiry      string             `json:"YOUTUBE_TOKEN_EXPIRY"`
	YouTubeChannelID        string             `json:"YOUTUBE_CHANNEL_ID"`
	YouTubeUploadsPlaylist  string             `json:"YOUTUBE_UPLOADS_PLAYLIST_ID"`
	YouTubeChannelTitle     string             `json:"YOUTUBE_CHANNEL_TITLE"`
	YouTubeChannelAvatar    string             `json:"YOUTUBE_CHANNEL_AVATAR"`
	YouTubePrivacyAccepted  bool               `json:"YOUTUBE_PRIVACY_ACCEPTED"`
	YouTubeDisconnectedAt   string             `json:"YOUTUBE_DISCONNECTED_AT"`
	YouTubeHubSecret        string             `json:"YOUTUBE_HUB_SECRET"`
	YouTubeWebhookBase      string             `json:"YOUTUBE_WEBHOOK_BASE"`
	YouTubeWebSubExpiresAt  string             `json:"YOUTUBE_WEBSUB_EXPIRES_AT"`
	YouTubeWebSubLastNotice string             `json:"YOUTUBE_WEBSUB_LAST_NOTIFICATION_AT"`
	YouTubeAutoImport       bool               `json:"YOUTUBE_AUTO_IMPORT"`
	YouTubeAutoImportGroup  string             `json:"YOUTUBE_AUTO_IMPORT_GROUP"`
	YouTubeTrackBroadcasts  bool               `json:"YOUTUBE_TRACK_BROADCASTS"`
	BunnyAPIKey             string             `json:"BUNNY_API_KEY"`
	BunnyLibraryID          string             `json:"BUNNY_LIBRARY_ID"`
	BunnyLibraryName        string             `json:"BUNNY_LIBRARY_NAME"`
	BunnyLibraryAPIKey      string             `json:"BUNNY_LIBRARY_API_KEY"`
	BunnyReadOnlyAPIKey     string             `json:"BUNNY_READONLY_API_KEY"`
	BunnyCDNHostname        string             `json:"BUNNY_CDN_HOSTNAME"`
	EnableStore             bool               `json:"ENABLE_STORE"`
	EnableBookings          bool               `json:"ENABLE_BOOKINGS"`
	EnableVideo             bool               `json:"ENABLE_VIDEO"`
	EnableYouTube           bool               `json:"ENABLE_YOUTUBE"`
	SQLitePath              string             `json:"-"`
	BrandConfig             *types.BrandConfig `json:"-"`
}

// LoadTenantConfig loads configuration for a specific tenant from its env.json file.
func LoadTenantConfig(tenantID string, _ *logging.ChanneledLogger) (*Config, error) {
	configPath := filepath.Join(config.BackendPath, "config", tenantID, "env.json")
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		return nil, fmt.Errorf("tenant config file not found at %s", configPath)
	}

	configFile, err := os.ReadFile(configPath)
	if err != nil {
		return nil, fmt.Errorf("could not read tenant config file: %w", err)
	}

	var tenantConfig Config
	if err := json.Unmarshal(configFile, &tenantConfig); err != nil {
		return nil, fmt.Errorf("could not parse tenant config json: %w", err)
	}

	// Set computed fields
	tenantConfig.TenantID = tenantID
	tenantConfig.SQLitePath = filepath.Join(config.BackendPath, "db", tenantID, "tractstack.db")

	// Load brand configuration
	brandConfig, err := LoadBrandConfig(tenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to load brand config: %w", err)
	}
	tenantConfig.BrandConfig = brandConfig

	// Ensure tailwindWhitelist.json exists
	whitelistPath := filepath.Join(config.BackendPath, "config", tenantID, "tailwindWhitelist.json")
	if _, err := os.Stat(whitelistPath); os.IsNotExist(err) {
		emptyWhitelist := map[string][]string{"safelist": {}}
		whitelistData, err := json.MarshalIndent(emptyWhitelist, "", "  ")
		if err != nil {
			return nil, fmt.Errorf("failed to marshal empty tailwind whitelist: %w", err)
		}

		if err := utilities.WriteFileAtomic(whitelistPath, whitelistData, 0o644); err != nil {
			return nil, fmt.Errorf("failed to create tailwind whitelist file: %w", err)
		}
	}

	return &tenantConfig, nil
}

// DefaultMaxLengthMinutes is the booking Max Duration of a schedule with no value for it
// (a site that never saved one). A saved 0 means no limit.
const DefaultMaxLengthMinutes = 180

// DefaultSiteLang is the language of a site that never chose one.
const DefaultSiteLang = "en"

// LoadBrandConfig loads brand configuration for a specific tenant
func LoadBrandConfig(tenantID string) (*types.BrandConfig, error) {
	brandPath := filepath.Join(config.BackendPath, "config", tenantID, "brand.json")

	// Return defaults if file doesn't exist
	if _, err := os.Stat(brandPath); os.IsNotExist(err) {
		return &types.BrandConfig{
			SiteInit:           false,
			WordmarkMode:       "",
			OpenDemo:           false,
			HomeSlug:           "hello",
			TractStackHomeSlug: "HELLO",
			Theme:              "light-bold",
			BrandColours:       "10120d,fcfcfc,f58333,c8df8c,293f58,a7b1b7,393d34,e3e3e3",
			Socials:            "",
			SiteURL:            "",
			SiteLang:           DefaultSiteLang,
			Slogan:             "",
			Footer:             "",
			OGTitle:            "",
			OGAuthor:           "",
			OGDesc:             "",
			Gtag:               "",
			StylesVer:          1,
			Logo:               "",
			Wordmark:           "",
			Favicon:            "",
			OG:                 "",
			OGLogo:             "",
			KnownResources:     &types.KnownResourcesConfig{},
			DesignLibrary:      &types.DesignLibraryConfig{},
			ShowShopifyHelper:  true,
			Scheduling: types.Scheduling{
				MaxLengthMinutes: DefaultMaxLengthMinutes,
				AllowRemote:      false,
				RemoteOnly:       false,
			},
			AdminEmailName: "",
		}, nil
	}

	data, err := os.ReadFile(brandPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read brand config: %w", err)
	}

	var brand types.BrandConfig
	if err := json.Unmarshal(data, &brand); err != nil {
		return nil, fmt.Errorf("failed to parse brand config: %w", err)
	}
	if brand.SiteLang == "" {
		brand.SiteLang = DefaultSiteLang
	}
	// A schedule with no Max Duration value starts at the default; a stored 0 stays 0.
	var stored struct {
		Scheduling *struct {
			MaxLengthMinutes *int `json:"maxLengthMinutes"`
		} `json:"SCHEDULING"`
	}
	if err := json.Unmarshal(data, &stored); err == nil &&
		(stored.Scheduling == nil || stored.Scheduling.MaxLengthMinutes == nil) {
		brand.Scheduling.MaxLengthMinutes = DefaultMaxLengthMinutes
	}

	// Load known resources separately
	knownResources, err := LoadKnownResources(tenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to load known resources: %w", err)
	}
	brand.KnownResources = knownResources

	// Load design library separately
	designLibrary, err := LoadDesignLibrary(tenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to load design library: %w", err)
	}
	brand.DesignLibrary = designLibrary

	return &brand, nil
}

// LoadKnownResources loads known resources configuration for a specific tenant
func LoadKnownResources(tenantID string) (*types.KnownResourcesConfig, error) {
	knownResourcesPath := filepath.Join(config.BackendPath, "config", tenantID, "knownResources.json")

	// Return empty config if file doesn't exist
	if _, err := os.Stat(knownResourcesPath); os.IsNotExist(err) {
		return &types.KnownResourcesConfig{}, nil
	}

	data, err := os.ReadFile(knownResourcesPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read known resources config: %w", err)
	}

	var knownResources types.KnownResourcesConfig
	if err := json.Unmarshal(data, &knownResources); err != nil {
		return nil, fmt.Errorf("failed to parse known resources config: %w", err)
	}

	return &knownResources, nil
}

// LoadDesignLibrary loads the design library configuration for a specific tenant
func LoadDesignLibrary(tenantID string) (*types.DesignLibraryConfig, error) {
	designLibraryPath := filepath.Join(config.BackendPath, "config", tenantID, "designLibrary.json")

	// Return empty config if file doesn't exist
	if _, err := os.Stat(designLibraryPath); os.IsNotExist(err) {
		return &types.DesignLibraryConfig{}, nil
	}

	data, err := os.ReadFile(designLibraryPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read design library config: %w", err)
	}

	var designLibrary types.DesignLibraryConfig
	if err := json.Unmarshal(data, &designLibrary); err != nil {
		return nil, fmt.Errorf("failed to parse design library config: %w", err)
	}

	return &designLibrary, nil
}

// Registry holds the global tenant configuration
type Registry struct {
	Tenants map[string]Info `json:"tenants"`
}

// Info holds tenant metadata
type Info struct {
	TenantID     string   `json:"tenantId"`
	Domains      []string `json:"domains"`
	Status       string   `json:"status"`       // stored: "inactive" (awaiting setup), "reserved" (provisioned, awaiting activation), "active". "unknown" is only a runtime not-in-map return from GetTenantStatus, never persisted.
	DatabaseType string   `json:"databaseType"` // "turso", "sqlite3"
}

// ErrRegistryMissing is returned by LoadTenantRegistry and UpdateRegistry when
// tenants.json does not exist. Only EnsureTenantRegistry, at boot, creates it.
var ErrRegistryMissing = errors.New("tenant registry tenants.json is missing")

// registryMu serialises every write of tenants.json in this process.
var registryMu sync.Mutex

func registryPath() string {
	return filepath.Join(config.BackendPath, "config", "t8k", "tenants.json")
}

// LoadTenantRegistry reads the global tenant registry. It never writes: a missing
// file is ErrRegistryMissing, an unparsable file is an error, and a null tenants map
// is returned as an empty map.
func LoadTenantRegistry() (*Registry, error) {
	data, err := os.ReadFile(registryPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrRegistryMissing
		}
		return nil, fmt.Errorf("failed to read tenant registry: %w", err)
	}

	var registry Registry
	if err := json.Unmarshal(data, &registry); err != nil {
		return nil, fmt.Errorf("failed to parse tenant registry: %w", err)
	}
	if registry.Tenants == nil {
		registry.Tenants = make(map[string]Info)
	}

	return &registry, nil
}

// UpdateRegistry reads tenants.json from disk under the registry lock, applies fn to
// it, and writes the result atomically. It returns the registry as written. It never
// creates the file: a missing registry is ErrRegistryMissing. fn must not call
// UpdateRegistry, EnsureTenantRegistry or Detector.RefreshRegistry.
func UpdateRegistry(fn func(*Registry) error) (*Registry, error) {
	registryMu.Lock()
	defer registryMu.Unlock()

	registry, err := LoadTenantRegistry()
	if err != nil {
		return nil, err
	}
	if err := fn(registry); err != nil {
		return nil, err
	}
	if err := writeRegistry(registry); err != nil {
		return nil, err
	}
	return registry, nil
}

// EnsureTenantRegistry is called once at boot, before the tenant manager is built.
// When tenants.json is missing, or holds no tenants, it seeds a registry with only
// "default" as "inactive" (awaiting setup) with no domains ("*" is not seeded: no
// origin rule reads it as "any"), but only on a fresh install: if any
// tenant config directory holds an env.json, it returns an error naming them and
// writes nothing, so a lost registry stops boot instead of exposing setup.
func EnsureTenantRegistry() (*Registry, error) {
	registryMu.Lock()
	defer registryMu.Unlock()

	registry, err := LoadTenantRegistry()
	if err != nil && !errors.Is(err, ErrRegistryMissing) {
		return nil, err
	}
	if err == nil && len(registry.Tenants) > 0 {
		return registry, nil
	}

	configured, err := configuredTenantDirs()
	if err != nil {
		return nil, err
	}
	if len(configured) > 0 {
		return nil, fmt.Errorf("tenant registry %s is missing or empty, but tenant config directories exist: %s; restore tenants.json before starting",
			registryPath(), strings.Join(configured, ", "))
	}

	seeded := &Registry{
		Tenants: map[string]Info{
			"default": {
				TenantID:     "default",
				Domains:      []string{},
				Status:       "inactive",
				DatabaseType: "",
			},
		},
	}
	if err := writeRegistry(seeded); err != nil {
		return nil, err
	}
	return seeded, nil
}

// configuredTenantDirs lists the config directories that hold an env.json, which only
// provisioning writes. config/t8k holds the registry itself and is never a tenant.
func configuredTenantDirs() ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(config.BackendPath, "config", "*", "env.json"))
	if err != nil {
		return nil, fmt.Errorf("failed to scan tenant config directories: %w", err)
	}
	dirs := make([]string, 0, len(matches))
	for _, m := range matches {
		name := filepath.Base(filepath.Dir(m))
		if name == "t8k" {
			continue
		}
		dirs = append(dirs, name)
	}
	sort.Strings(dirs)
	return dirs, nil
}

func writeRegistry(registry *Registry) error {
	data, err := json.MarshalIndent(registry, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal registry: %w", err)
	}
	if err := utilities.WriteFileAtomic(registryPath(), data, 0o644); err != nil {
		return fmt.Errorf("failed to write registry: %w", err)
	}
	return nil
}
