package services

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

const workerTestTenant = "default"

// workerTestEnv is a tenant with every module connected and every feature switched on.
func workerTestEnv() map[string]any {
	return map[string]any{
		"RESEND_API_KEY":             "re_key",
		"SHOPIFY_STOREFRONT_TOKEN":   "token",
		"SHOPIFY_API_SECRET":         "secret",
		"SHOPIFY_STORE_DOMAIN":       "shop.example.com",
		"SHOPIFY_API_VERSION":        "2025-01",
		"SHOPIFY_ADMIN_SLUG":         "shop",
		"USER_SETUP_WEBHOOKS":        true,
		"GOOGLE_OAUTH_CLIENT_ID":     "client",
		"GOOGLE_OAUTH_CLIENT_SECRET": "secret",
		"GOOGLE_CALENDAR_ID":         "owner@example.com",
		"GOOGLE_REFRESH_TOKEN":       "calendar-refresh",
		"YOUTUBE_REFRESH_TOKEN":      "youtube-refresh",
		"YOUTUBE_CHANNEL_ID":         "UC1",
		"YOUTUBE_PRIVACY_ACCEPTED":   true,
		"YOUTUBE_TRACK_BROADCASTS":   true,
		"BUNNY_LIBRARY_ID":           "123",
		"BUNNY_LIBRARY_API_KEY":      "library-key",
		"BUNNY_CDN_HOSTNAME":         "vz-1.b-cdn.net",
		"ENABLE_STORE":               true,
		"ENABLE_BOOKINGS":            true,
		"ENABLE_VIDEO":               true,
		"ENABLE_YOUTUBE":             true,
	}
}

// writeWorkerTestTenant puts a tenant's config on disk in a new temp backend folder: the
// env given, with the changes applied on top.
func writeWorkerTestTenant(t *testing.T, env map[string]any, changes map[string]any) {
	t.Helper()
	previous := config.BackendPath
	config.BackendPath = t.TempDir()
	t.Cleanup(func() { config.BackendPath = previous })
	dir := filepath.Join(config.BackendPath, "config", workerTestTenant)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	merged := map[string]any{}
	for key, value := range env {
		merged[key] = value
	}
	for key, value := range changes {
		merged[key] = value
	}
	for name, value := range map[string]map[string]any{
		"env.json":   merged,
		"brand.json": {"ADMIN_EMAIL": "a@example.com", "ADMIN_EMAIL_NAME": "Site"},
	} {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func workerTestLogger(t *testing.T) *logging.ChanneledLogger {
	t.Helper()
	loggerConfig := logging.DefaultLoggerConfig()
	loggerConfig.OutputToFile = false
	loggerConfig.OutputToConsole = false
	logger, err := logging.NewChanneledLogger(loggerConfig)
	if err != nil {
		t.Fatal(err)
	}
	return logger
}

// buildsTenantContext runs one worker pass for a tenant and reports whether it went on
// to build a tenant context. The workers here have no tenant manager, so the pass that
// is not skipped stops at the manager, before any database or vendor is touched.
func buildsTenantContext(pass func()) (built bool) {
	defer func() {
		if recover() != nil {
			built = true
		}
	}()
	pass()
	return false
}

func TestTenantFeatureEnabled(t *testing.T) {
	logger := workerTestLogger(t)

	writeWorkerTestTenant(t, workerTestEnv(), nil)
	for _, feature := range tenant.Features {
		if !tenantFeatureEnabled(workerTestTenant, feature, logger) {
			t.Errorf("%s: want enabled with its switch on and its modules connected", feature)
		}
	}

	// The switch off, one feature at a time: only that feature is off.
	switches := map[tenant.Feature]string{
		tenant.FeatureStore: "ENABLE_STORE", tenant.FeatureBookings: "ENABLE_BOOKINGS",
		tenant.FeatureVideo: "ENABLE_VIDEO", tenant.FeatureYouTube: "ENABLE_YOUTUBE",
	}
	for off, key := range switches {
		writeWorkerTestTenant(t, workerTestEnv(), map[string]any{key: false})
		for _, feature := range tenant.Features {
			if got := tenantFeatureEnabled(workerTestTenant, feature, logger); got != (feature != off) {
				t.Errorf("%s switched off: %s enabled = %v", off, feature, got)
			}
		}
	}

	// The switch left on with a module disconnected.
	disconnected := map[tenant.Feature]string{
		tenant.FeatureStore: "SHOPIFY_API_SECRET", tenant.FeatureBookings: "GOOGLE_REFRESH_TOKEN",
		tenant.FeatureVideo: "BUNNY_CDN_HOSTNAME", tenant.FeatureYouTube: "YOUTUBE_CHANNEL_ID",
	}
	for off, key := range disconnected {
		writeWorkerTestTenant(t, workerTestEnv(), map[string]any{key: ""})
		for _, feature := range tenant.Features {
			if got := tenantFeatureEnabled(workerTestTenant, feature, logger); got != (feature != off) {
				t.Errorf("%s disconnected: %s enabled = %v", off, feature, got)
			}
		}
	}

	// A config file that cannot be read counts as off.
	if err := os.WriteFile(filepath.Join(config.BackendPath, "config", workerTestTenant, "env.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, feature := range tenant.Features {
		if tenantFeatureEnabled(workerTestTenant, feature, logger) {
			t.Errorf("%s: want off when the config cannot be read", feature)
		}
	}
}

// Each worker skips a tenant whose feature is off before it builds a tenant context,
// and goes on to build one when the feature is on.
func TestWorkersSkipATenantWhoseFeatureIsOff(t *testing.T) {
	logger := workerTestLogger(t)
	bookingWorker := NewBookingReconciliationWorker(nil, logger)
	shopifyWorker := NewShopifyReconciliationWorker(nil, nil, logger)
	videoWorker := NewVideoPipelineWorker(nil, nil, logger)
	youtubeWorker := NewYouTubeWorker(nil, nil, logger)

	passes := []struct {
		name      string
		switchKey string
		moduleKey string
		pass      func()
	}{
		{"booking cleanup", "ENABLE_BOOKINGS", "RESEND_API_KEY", func() { bookingWorker.performCleanup(workerTestTenant) }},
		{"shopify reconciliation", "ENABLE_STORE", "SHOPIFY_STOREFRONT_TOKEN", func() { shopifyWorker.performReconciliation(workerTestTenant) }},
		{"video pipeline", "ENABLE_VIDEO", "BUNNY_LIBRARY_ID", func() { videoWorker.processTenant(workerTestTenant, false) }},
		{"youtube broadcast tracking", "ENABLE_YOUTUBE", "YOUTUBE_REFRESH_TOKEN", func() { youtubeWorker.trackTenantBroadcasts(context.Background(), workerTestTenant) }},
	}
	for _, tc := range passes {
		t.Run(tc.name, func(t *testing.T) {
			writeWorkerTestTenant(t, workerTestEnv(), nil)
			if !buildsTenantContext(tc.pass) {
				t.Errorf("feature on: the pass was skipped")
			}
			writeWorkerTestTenant(t, workerTestEnv(), map[string]any{tc.switchKey: false})
			if buildsTenantContext(tc.pass) {
				t.Errorf("switch off: the pass was not skipped")
			}
			writeWorkerTestTenant(t, workerTestEnv(), map[string]any{tc.moduleKey: ""})
			if buildsTenantContext(tc.pass) {
				t.Errorf("module disconnected: the pass was not skipped")
			}
		})
	}

	// Broadcast tracking also needs its own switch.
	writeWorkerTestTenant(t, workerTestEnv(), map[string]any{"YOUTUBE_TRACK_BROADCASTS": false})
	if buildsTenantContext(func() { youtubeWorker.trackTenantBroadcasts(context.Background(), workerTestTenant) }) {
		t.Errorf("tracking off: the broadcast pass was not skipped")
	}
}

// What is stored about a channel is refreshed or deleted whether or not the YouTube
// feature is on; only the push renewal follows the feature.
func TestYouTubeReconciliationFollowsTheModule(t *testing.T) {
	logger := workerTestLogger(t)
	disconnectedAt := time.Now().UTC().Format(time.RFC3339)

	cases := []struct {
		name          string
		changes       map[string]any
		wantDeletion  bool
		wantReconcile bool
		wantRenew     bool
	}{
		{"feature on", nil, false, true, true},
		{"feature switched off, channel connected", map[string]any{"ENABLE_YOUTUBE": false}, false, true, false},
		{"access removed at Google, feature switch on", map[string]any{"YOUTUBE_REFRESH_TOKEN": "", "YOUTUBE_DISCONNECTED_AT": disconnectedAt}, true, false, false},
		{"access removed at Google, feature switched off", map[string]any{"ENABLE_YOUTUBE": false, "YOUTUBE_REFRESH_TOKEN": "", "YOUTUBE_DISCONNECTED_AT": disconnectedAt}, true, false, false},
		{"never connected", map[string]any{"YOUTUBE_REFRESH_TOKEN": "", "YOUTUBE_CHANNEL_ID": "", "YOUTUBE_PRIVACY_ACCEPTED": false}, false, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			writeWorkerTestTenant(t, workerTestEnv(), tc.changes)
			tenantConfig, err := tenant.LoadTenantConfig(workerTestTenant, logger)
			if err != nil {
				t.Fatal(err)
			}

			worker := NewYouTubeWorker(nil, nil, logger)
			deletion, reconcile, renew := worker.youtubePassWork(workerTestTenant, tenantConfig)
			if deletion != tc.wantDeletion || reconcile != tc.wantReconcile || renew != tc.wantRenew {
				t.Errorf("deletion, reconcile, renew = %v, %v, %v; want %v, %v, %v",
					deletion, reconcile, renew, tc.wantDeletion, tc.wantReconcile, tc.wantRenew)
			}
			// The pass builds a tenant context exactly when there is work.
			wantContext := tc.wantDeletion || tc.wantReconcile
			if got := buildsTenantContext(func() { worker.processTenant(context.Background(), workerTestTenant) }); got != wantContext {
				t.Errorf("pass builds a tenant context = %v, want %v", got, wantContext)
			}

			// Reconciled a moment ago: nothing is due, and nothing is renewed.
			worker.lastSync[workerTestTenant] = time.Now()
			_, reconcile, renew = worker.youtubePassWork(workerTestTenant, tenantConfig)
			if reconcile || renew {
				t.Errorf("just reconciled: reconcile, renew = %v, %v; want false, false", reconcile, renew)
			}
		})
	}
}
