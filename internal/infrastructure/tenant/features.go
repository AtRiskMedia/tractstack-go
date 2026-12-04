package tenant

import (
	"fmt"
	"strings"
)

// Module is something the owner connects: an outside service whose keys or grant are
// stored in the tenant config.
type Module string

const (
	ModuleShopify  Module = "shopify"
	ModuleCalendar Module = "calendar"
	ModuleResend   Module = "resend"
	ModuleBunny    Module = "bunny"
	ModuleAAI      Module = "aai"
	ModuleYouTube  Module = "youtube"
)

// Modules lists every module, in the order they are reported.
var Modules = []Module{ModuleShopify, ModuleCalendar, ModuleResend, ModuleBunny, ModuleAAI, ModuleYouTube}

// Feature is something the owner enables. It works only while every module it needs is
// connected.
type Feature string

const (
	FeatureStore    Feature = "store"
	FeatureBookings Feature = "bookings"
	FeatureVideo    Feature = "video"
	FeatureYouTube  Feature = "youtube"
)

// Features lists every feature, in the order they are reported.
var Features = []Feature{FeatureStore, FeatureBookings, FeatureVideo, FeatureYouTube}

// ModuleConnected is the one rule that says whether a module is connected for a tenant.
func ModuleConnected(cfg *Config, m Module) bool {
	if cfg == nil {
		return false
	}
	switch m {
	case ModuleShopify:
		return cfg.ShopifyStorefrontToken != "" && cfg.ShopifyAPISecret != "" &&
			cfg.ShopifyStoreDomain != "" && cfg.ShopifyAPIVersion != "" &&
			cfg.ShopifyAdminSlug != "" && cfg.UserSetupWebhooks
	case ModuleCalendar:
		// An expired access token is refreshed from the refresh token, so the expiry
		// is not part of the rule.
		return cfg.GoogleOAuthClientID != "" && cfg.GoogleOAuthClientSecret != "" &&
			cfg.GoogleCalendarID != "" && cfg.GoogleRefreshToken != ""
	case ModuleResend:
		return strings.TrimSpace(cfg.ResendAPIKey) != "" && cfg.BrandConfig != nil &&
			strings.TrimSpace(cfg.BrandConfig.AdminEmail) != "" &&
			strings.TrimSpace(cfg.BrandConfig.AdminEmailName) != ""
	case ModuleBunny:
		return cfg.BunnyLibraryID != "" && cfg.BunnyLibraryAPIKey != "" && cfg.BunnyCDNHostname != ""
	case ModuleAAI:
		return cfg.AAIAPIKey != ""
	case ModuleYouTube:
		// The shared Google OAuth client, the owner's acceptance of the privacy
		// policy, a YouTube refresh token and a resolved channel.
		return cfg.GoogleOAuthClientID != "" && cfg.GoogleOAuthClientSecret != "" &&
			cfg.YouTubePrivacyAccepted &&
			cfg.YouTubeRefreshToken != "" && cfg.YouTubeChannelID != ""
	}
	return false
}

// FeaturePrerequisites returns the modules a feature needs, or nil for a name that is
// not a feature.
func FeaturePrerequisites(f Feature) []Module {
	switch f {
	case FeatureStore:
		return []Module{ModuleShopify}
	case FeatureBookings:
		return []Module{ModuleCalendar, ModuleResend}
	case FeatureVideo:
		return []Module{ModuleBunny}
	case FeatureYouTube:
		return []Module{ModuleYouTube}
	}
	return nil
}

// MissingModules returns the prerequisites of a feature that are not connected, in the
// order FeaturePrerequisites gives them. It is never nil.
func MissingModules(cfg *Config, f Feature) []Module {
	missing := make([]Module, 0)
	for _, m := range FeaturePrerequisites(f) {
		if !ModuleConnected(cfg, m) {
			missing = append(missing, m)
		}
	}
	return missing
}

// featureSwitch returns the stored switch of a feature, or nil for a name that is not a
// feature.
func featureSwitch(cfg *Config, f Feature) *bool {
	switch f {
	case FeatureStore:
		return &cfg.EnableStore
	case FeatureBookings:
		return &cfg.EnableBookings
	case FeatureVideo:
		return &cfg.EnableVideo
	case FeatureYouTube:
		return &cfg.EnableYouTube
	}
	return nil
}

// FeatureSwitchOn reports the stored switch of a feature. The switch stays stored when
// a prerequisite is later disconnected.
func FeatureSwitchOn(cfg *Config, f Feature) bool {
	if cfg == nil {
		return false
	}
	stored := featureSwitch(cfg, f)
	return stored != nil && *stored
}

// SetFeatureSwitch sets the stored switch of a feature in cfg. It is the body of a
// ConfigService.UpdateAdvanced apply, which persists and publishes it.
func SetFeatureSwitch(cfg *Config, f Feature, on bool) error {
	stored := featureSwitch(cfg, f)
	if stored == nil {
		return fmt.Errorf("unknown feature %q", f)
	}
	*stored = on
	return nil
}

// FeatureEnabled reports whether a feature is in use: its switch is on and every module
// it needs is connected.
func FeatureEnabled(cfg *Config, f Feature) bool {
	return FeatureSwitchOn(cfg, f) && len(MissingModules(cfg, f)) == 0
}
