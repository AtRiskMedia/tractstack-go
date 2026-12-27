package tenant

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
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
	ModuleClaude   Module = "claude"
	ModuleYouTube  Module = "youtube"
	ModuleOpenAI   Module = "openai"
	ModuleGemini   Module = "gemini"
	// ModuleIncluded is the writing that comes with a site tractstack-saas set up: its
	// tractstack-saas makes the calls and counts them as points. No key is on the site.
	ModuleIncluded Module = "included"
)

// Modules lists every module, in the order they are reported.
var Modules = []Module{ModuleShopify, ModuleCalendar, ModuleResend, ModuleBunny, ModuleAAI, ModuleClaude, ModuleYouTube, ModuleOpenAI, ModuleGemini, ModuleIncluded}

// HostedPlans are the plans tractstack-saas gives a site.
var HostedPlans = []string{"free", "starter", "pro", "business"}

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
	case ModuleClaude:
		return strings.TrimSpace(cfg.ClaudeAPIKey) != ""
	case ModuleIncluded:
		// The secret is what the site proves itself with. A plan without one is a copy.
		return cfg.HostedPlan != "" && config.ProvisioningSecret != ""
	case ModuleOpenAI:
		return strings.TrimSpace(cfg.OpenAIAPIKey) != ""
	case ModuleGemini:
		return strings.TrimSpace(cfg.GeminiAPIKey) != ""
	case ModuleYouTube:
		// The shared Google OAuth client, the owner's acceptance of the privacy
		// policy, a YouTube refresh token and a resolved channel.
		return cfg.GoogleOAuthClientID != "" && cfg.GoogleOAuthClientSecret != "" &&
			cfg.YouTubePrivacyAccepted &&
			cfg.YouTubeRefreshToken != "" && cfg.YouTubeChannelID != ""
	}
	return false
}

// TextVendors are the services that can write designs and copy, in the order they are
// taken when the owner chose none. Included is first, so an AssemblyAI key added for
// transcripts does not take the writing over; saving a key in the form chooses it.
var TextVendors = []Module{ModuleIncluded, ModuleClaude, ModuleAAI, ModuleOpenAI, ModuleGemini}

// TextVendor says which service writes designs and copy for a tenant: the one the owner
// chose while its key is set, else the first of TextVendors with a key, else none. A
// failed call is never retried on another vendor. Transcription does not ask this: it
// needs AssemblyAI (ModuleAAI) whatever writes the text.
func TextVendor(cfg *Config) (Module, bool) {
	if cfg == nil {
		return "", false
	}
	if chosen := Module(cfg.TextService); slices.Contains(TextVendors, chosen) && ModuleConnected(cfg, chosen) {
		return chosen, true
	}
	for _, vendor := range TextVendors {
		if ModuleConnected(cfg, vendor) {
			return vendor, true
		}
	}
	return "", false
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

// Setting is something the owner sets for a feature to work, besides its modules.
type Setting string

// SettingTimezone is the booking time zone (SCHEDULING.timezone): bookings are offered
// in it, so Bookings works only once one is stored.
const SettingTimezone Setting = "timezone"

// ScheduleTimezoneSet reports whether the brand config stores a booking time zone that
// loads.
func ScheduleTimezoneSet(cfg *Config) bool {
	if cfg == nil || cfg.BrandConfig == nil {
		return false
	}
	tz := strings.TrimSpace(cfg.BrandConfig.Scheduling.Timezone)
	if tz == "" {
		return false
	}
	_, err := time.LoadLocation(tz)
	return err == nil
}

// SettingOpeningHours is the weekly opening hours (SCHEDULING.businessHours). Bookings
// stays on without them, so a site that was switched on before they were asked for is
// not switched off; but nobody can book, and StoryKeep says so.
const SettingOpeningHours Setting = "openingHours"

// Weekdays are the keys of SCHEDULING.businessHours.
var Weekdays = []string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"}

// OpenDay reports whether a day's hours leave any time to book: both are clock times
// and the day closes after it opens.
func OpenDay(hours types.TimeBlock) bool {
	open, errOpen := time.Parse("15:04", strings.TrimSpace(hours.Start))
	closing, errClose := time.Parse("15:04", strings.TrimSpace(hours.End))
	return errOpen == nil && errClose == nil && closing.After(open)
}

// ScheduleHoursSet reports whether the brand config stores at least one open day.
func ScheduleHoursSet(cfg *Config) bool {
	if cfg == nil || cfg.BrandConfig == nil {
		return false
	}
	for _, day := range Weekdays {
		if hours, ok := cfg.BrandConfig.Scheduling.BusinessHours[day]; ok && OpenDay(hours) {
			return true
		}
	}
	return false
}

// UnusableWithout returns the settings a feature is not switched off for lacking, but
// is of no use without. It is never nil.
func UnusableWithout(cfg *Config, f Feature) []Setting {
	missing := make([]Setting, 0)
	if f == FeatureBookings && !ScheduleHoursSet(cfg) {
		missing = append(missing, SettingOpeningHours)
	}
	return missing
}

// MissingSettings returns the settings a feature needs that are not set. It is never nil.
func MissingSettings(cfg *Config, f Feature) []Setting {
	missing := make([]Setting, 0)
	if f == FeatureBookings && !ScheduleTimezoneSet(cfg) {
		missing = append(missing, SettingTimezone)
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

// FeatureEnabled reports whether a feature is in use: its switch is on, every module it
// needs is connected and every setting it needs is set.
func FeatureEnabled(cfg *Config, f Feature) bool {
	return FeatureSwitchOn(cfg, f) && len(MissingModules(cfg, f)) == 0 && len(MissingSettings(cfg, f)) == 0
}
