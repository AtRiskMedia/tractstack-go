package tenant

import (
	"reflect"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// connectedConfig returns a config with every module connected and every switch off.
func connectedConfig() *Config {
	return &Config{
		ShopifyStorefrontToken:  "shpat",
		ShopifyAPISecret:        "shpss",
		ShopifyStoreDomain:      "shop.myshopify.com",
		ShopifyAPIVersion:       "2026-01",
		ShopifyAdminSlug:        "shop",
		UserSetupWebhooks:       true,
		GoogleOAuthClientID:     "client",
		GoogleOAuthClientSecret: "secret",
		GoogleCalendarID:        "cal@example.com",
		GoogleRefreshToken:      "calendar-refresh",
		ResendAPIKey:            "re_key",
		BunnyLibraryID:          "123",
		BunnyLibraryAPIKey:      "library-key",
		BunnyCDNHostname:        "vz-1.b-cdn.net",
		AAIAPIKey:               "aai",
		ClaudeAPIKey:            "claude",
		OpenAIAPIKey:            "openai",
		GeminiAPIKey:            "gemini",
		SaaSEndpoint:            "http://127.0.0.1:8081/api/local",
		YouTubePrivacyAccepted:  true,
		YouTubeRefreshToken:     "youtube-refresh",
		YouTubeChannelID:        "UC1",
		BrandConfig:             &types.BrandConfig{AdminEmail: "a@example.com", AdminEmailName: "Site", Scheduling: types.Scheduling{Timezone: "UTC"}},
	}
}

func TestModuleConnected(t *testing.T) {
	secret := config.ProvisioningSecret
	config.ProvisioningSecret = "secret"
	t.Cleanup(func() { config.ProvisioningSecret = secret })
	for _, module := range Modules {
		if !ModuleConnected(connectedConfig(), module) {
			t.Errorf("%s: want connected with every key set", module)
		}
		if ModuleConnected(&Config{}, module) {
			t.Errorf("%s: want not connected on an empty config", module)
		}
		if ModuleConnected(nil, module) {
			t.Errorf("%s: want not connected without a config", module)
		}
	}
	if ModuleConnected(connectedConfig(), Module("nothing")) {
		t.Error("an unknown module must not be connected")
	}

	// Removing any one key of a module's rule disconnects that module and no other.
	cases := []struct {
		name   string
		module Module
		remove func(*Config)
	}{
		{"shopify storefront token", ModuleShopify, func(c *Config) { c.ShopifyStorefrontToken = "" }},
		{"shopify api secret", ModuleShopify, func(c *Config) { c.ShopifyAPISecret = "" }},
		{"shopify store domain", ModuleShopify, func(c *Config) { c.ShopifyStoreDomain = "" }},
		{"shopify api version", ModuleShopify, func(c *Config) { c.ShopifyAPIVersion = "" }},
		{"shopify admin slug", ModuleShopify, func(c *Config) { c.ShopifyAdminSlug = "" }},
		{"shopify webhooks switch", ModuleShopify, func(c *Config) { c.UserSetupWebhooks = false }},
		{"calendar id", ModuleCalendar, func(c *Config) { c.GoogleCalendarID = "" }},
		{"calendar refresh token", ModuleCalendar, func(c *Config) { c.GoogleRefreshToken = "" }},
		{"resend key", ModuleResend, func(c *Config) { c.ResendAPIKey = "" }},
		{"resend key of spaces", ModuleResend, func(c *Config) { c.ResendAPIKey = "  " }},
		{"resend from email", ModuleResend, func(c *Config) { c.BrandConfig.AdminEmail = "" }},
		{"resend from email of spaces", ModuleResend, func(c *Config) { c.BrandConfig.AdminEmail = " " }},
		{"resend from name", ModuleResend, func(c *Config) { c.BrandConfig.AdminEmailName = "" }},
		{"resend without brand config", ModuleResend, func(c *Config) { c.BrandConfig = nil }},
		{"bunny library id", ModuleBunny, func(c *Config) { c.BunnyLibraryID = "" }},
		{"bunny library key", ModuleBunny, func(c *Config) { c.BunnyLibraryAPIKey = "" }},
		{"bunny cdn hostname", ModuleBunny, func(c *Config) { c.BunnyCDNHostname = "" }},
		{"aai key", ModuleAAI, func(c *Config) { c.AAIAPIKey = "" }},
		{"claude key", ModuleClaude, func(c *Config) { c.ClaudeAPIKey = "" }},
		{"claude key of spaces", ModuleClaude, func(c *Config) { c.ClaudeAPIKey = "  " }},
		{"openai key", ModuleOpenAI, func(c *Config) { c.OpenAIAPIKey = " " }},
		{"gemini key", ModuleGemini, func(c *Config) { c.GeminiAPIKey = "" }},
		{"the host's address", ModuleIncluded, func(c *Config) { c.SaaSEndpoint = " " }},
		{"youtube privacy acceptance", ModuleYouTube, func(c *Config) { c.YouTubePrivacyAccepted = false }},
		{"youtube refresh token", ModuleYouTube, func(c *Config) { c.YouTubeRefreshToken = "" }},
		{"youtube channel", ModuleYouTube, func(c *Config) { c.YouTubeChannelID = "" }},
	}
	for _, tc := range cases {
		cfg := connectedConfig()
		tc.remove(cfg)
		for _, module := range Modules {
			want := module != tc.module
			if got := ModuleConnected(cfg, module); got != want {
				t.Errorf("without %s: %s connected = %v, want %v", tc.name, module, got, want)
			}
		}
	}

	// The Google OAuth client is shared: without it neither Google module is connected.
	for _, remove := range []func(*Config){
		func(c *Config) { c.GoogleOAuthClientID = "" },
		func(c *Config) { c.GoogleOAuthClientSecret = "" },
	} {
		cfg := connectedConfig()
		remove(cfg)
		for _, module := range Modules {
			want := module != ModuleCalendar && module != ModuleYouTube
			if got := ModuleConnected(cfg, module); got != want {
				t.Errorf("without the Google OAuth client: %s connected = %v, want %v", module, got, want)
			}
		}
	}

	// A plan on an install with no provisioning secret is a copy of a hosted site.
	config.ProvisioningSecret = ""
	if ModuleConnected(connectedConfig(), ModuleIncluded) {
		t.Error("included must not be connected without a provisioning secret")
	}
	config.ProvisioningSecret = "secret"

	// Calendar does not depend on the access token or its expiry.
	cfg := connectedConfig()
	cfg.GoogleAccessToken, cfg.GoogleTokenExpiry = "", ""
	if !ModuleConnected(cfg, ModuleCalendar) {
		t.Error("calendar must be connected without an access token or expiry")
	}
}

func TestFeatureRules(t *testing.T) {
	wantPrerequisites := map[Feature][]Module{
		FeatureStore:    {ModuleShopify},
		FeatureBookings: {ModuleCalendar, ModuleResend},
		FeatureVideo:    {ModuleBunny},
		FeatureYouTube:  {ModuleYouTube},
	}
	if len(Features) != len(wantPrerequisites) {
		t.Fatalf("Features has %d entries, want %d", len(Features), len(wantPrerequisites))
	}
	for _, feature := range Features {
		if got := FeaturePrerequisites(feature); !reflect.DeepEqual(got, wantPrerequisites[feature]) {
			t.Errorf("%s prerequisites = %v, want %v", feature, got, wantPrerequisites[feature])
		}

		// Switch off, everything connected: not enabled.
		cfg := connectedConfig()
		if FeatureSwitchOn(cfg, feature) || FeatureEnabled(cfg, feature) {
			t.Errorf("%s: want off while its switch is off", feature)
		}

		// Switch on, everything connected: enabled, and only this feature.
		if err := SetFeatureSwitch(cfg, feature, true); err != nil {
			t.Fatal(err)
		}
		for _, other := range Features {
			want := other == feature
			if FeatureSwitchOn(cfg, other) != want || FeatureEnabled(cfg, other) != want {
				t.Errorf("after switching %s on: %s switch/enabled, want %v", feature, other, want)
			}
		}
		if got := MissingModules(cfg, feature); len(got) != 0 {
			t.Errorf("%s: missing = %v, want none", feature, got)
		}

		// Switch on, nothing connected: the switch stays stored, the feature is off
		// and every prerequisite is named, in order.
		empty := &Config{}
		if err := SetFeatureSwitch(empty, feature, true); err != nil {
			t.Fatal(err)
		}
		if !FeatureSwitchOn(empty, feature) || FeatureEnabled(empty, feature) {
			t.Errorf("%s: want switch on and feature off with nothing connected", feature)
		}
		if got := MissingModules(empty, feature); !reflect.DeepEqual(got, wantPrerequisites[feature]) {
			t.Errorf("%s: missing = %v, want %v", feature, got, wantPrerequisites[feature])
		}

		// Switched off again.
		if err := SetFeatureSwitch(cfg, feature, false); err != nil {
			t.Fatal(err)
		}
		if FeatureSwitchOn(cfg, feature) {
			t.Errorf("%s: want switch off after switching it off", feature)
		}
	}

	// Bookings needs both of its modules: one missing is enough to turn it off.
	cfg := connectedConfig()
	cfg.EnableBookings = true
	cfg.ResendAPIKey = ""
	if FeatureEnabled(cfg, FeatureBookings) {
		t.Error("bookings must be off without Resend")
	}
	if got := MissingModules(cfg, FeatureBookings); !reflect.DeepEqual(got, []Module{ModuleResend}) {
		t.Errorf("bookings missing = %v, want [resend]", got)
	}

	// Video does not need AssemblyAI.
	cfg = connectedConfig()
	cfg.EnableVideo = true
	cfg.AAIAPIKey = ""
	if !FeatureEnabled(cfg, FeatureVideo) {
		t.Error("video must be enabled without AssemblyAI")
	}

	unknown := Feature("nothing")
	if FeaturePrerequisites(unknown) != nil || FeatureSwitchOn(connectedConfig(), unknown) || FeatureEnabled(connectedConfig(), unknown) {
		t.Error("an unknown feature has no prerequisites and is never on")
	}
	if err := SetFeatureSwitch(connectedConfig(), unknown, true); err == nil {
		t.Error("setting the switch of an unknown feature must fail")
	}
	if FeatureSwitchOn(nil, FeatureVideo) || FeatureEnabled(nil, FeatureVideo) {
		t.Error("no feature is on without a config")
	}
}

// Bookings is in use only with a stored booking time zone that loads; no other feature
// needs one.
func TestBookingsNeedsTimezone(t *testing.T) {
	for _, c := range []struct {
		timezone string
		want     bool
	}{
		{"", false},
		{"  ", false},
		{"Not/AZone", false},
		{"UTC", true},
		{"America/Vancouver", true},
	} {
		cfg := connectedConfig()
		cfg.BrandConfig.Scheduling.Timezone = c.timezone
		cfg.EnableBookings = true
		if got := FeatureEnabled(cfg, FeatureBookings); got != c.want {
			t.Errorf("timezone %q: enabled = %v, want %v", c.timezone, got, c.want)
		}
		wantMissing := []Setting{}
		if !c.want {
			wantMissing = []Setting{SettingTimezone}
		}
		if got := MissingSettings(cfg, FeatureBookings); !reflect.DeepEqual(got, wantMissing) {
			t.Errorf("timezone %q: missing settings = %v, want %v", c.timezone, got, wantMissing)
		}
	}

	cfg := connectedConfig()
	cfg.BrandConfig.Scheduling.Timezone = ""
	for _, feature := range []Feature{FeatureStore, FeatureVideo, FeatureYouTube} {
		if err := SetFeatureSwitch(cfg, feature, true); err != nil {
			t.Fatal(err)
		}
		if !FeatureEnabled(cfg, feature) || len(MissingSettings(cfg, feature)) != 0 {
			t.Errorf("%s needs no time zone", feature)
		}
	}
}
