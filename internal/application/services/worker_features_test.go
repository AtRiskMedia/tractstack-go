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

// workerTestSite is a temp backend holding the test tenant, active in the registry,
// and a tenant manager over it.
type workerTestSite struct {
	t       *testing.T
	manager *tenant.Manager
	dir     string
}

// newWorkerTestSite puts the test tenant on disk with workerTestEnv and the changes
// given, and builds a manager over it.
func newWorkerTestSite(t *testing.T, changes map[string]any) *workerTestSite {
	t.Helper()
	previous := config.BackendPath
	config.BackendPath = t.TempDir()
	t.Cleanup(func() { config.BackendPath = previous })

	registry := filepath.Join(config.BackendPath, "config", "t8k", "tenants.json")
	if err := os.MkdirAll(filepath.Dir(registry), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(registry, []byte(`{"tenants":{"default":{"tenantId":"default","domains":["*"],"status":"active"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	site := &workerTestSite{t: t, dir: filepath.Join(config.BackendPath, "config", workerTestTenant)}
	site.write(changes)
	manager, err := tenant.NewManager(workerTestLogger(t))
	if err != nil {
		t.Fatal(err)
	}
	site.manager = manager
	return site
}

// write puts the tenant's config on disk: workerTestEnv with the changes applied on top.
func (s *workerTestSite) write(changes map[string]any) {
	s.t.Helper()
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		s.t.Fatal(err)
	}
	merged := workerTestEnv()
	for key, value := range changes {
		merged[key] = value
	}
	for name, value := range map[string]map[string]any{
		"env.json":   merged,
		"brand.json": {"ADMIN_EMAIL": "a@example.com", "ADMIN_EMAIL_NAME": "Site", "SCHEDULING": map[string]any{"timezone": "UTC"}},
	} {
		data, err := json.Marshal(value)
		if err != nil {
			s.t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(s.dir, name), data, 0o600); err != nil {
			s.t.Fatal(err)
		}
	}
}

// rewrite puts a new config on disk and reloads the tenant: the manager caches the
// context, so without the reload the workers would see the previous config.
func (s *workerTestSite) rewrite(changes map[string]any) {
	s.t.Helper()
	s.write(changes)
	s.manager.ReloadTenant(workerTestTenant)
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

// reachesWork runs one worker pass for a tenant and reports whether it went on to its
// work. The workers here have nil services, so a pass that is not skipped panics at its
// service call; a skipped pass makes no service call and no query.
func reachesWork(pass func()) (reached bool) {
	defer func() {
		if recover() != nil {
			reached = true
		}
	}()
	pass()
	return false
}

func TestTenantFeatureEnabled(t *testing.T) {
	logger := workerTestLogger(t)
	site := newWorkerTestSite(t, nil)

	for _, feature := range tenant.Features {
		if !tenantFeatureEnabled(site.manager, workerTestTenant, feature, logger) {
			t.Errorf("%s: want enabled with its switch on and its modules connected", feature)
		}
	}

	// The switch off, one feature at a time: only that feature is off.
	switches := map[tenant.Feature]string{
		tenant.FeatureStore: "ENABLE_STORE", tenant.FeatureBookings: "ENABLE_BOOKINGS",
		tenant.FeatureVideo: "ENABLE_VIDEO", tenant.FeatureYouTube: "ENABLE_YOUTUBE",
	}
	for off, key := range switches {
		site.rewrite(map[string]any{key: false})
		for _, feature := range tenant.Features {
			if got := tenantFeatureEnabled(site.manager, workerTestTenant, feature, logger); got != (feature != off) {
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
		site.rewrite(map[string]any{key: ""})
		for _, feature := range tenant.Features {
			if got := tenantFeatureEnabled(site.manager, workerTestTenant, feature, logger); got != (feature != off) {
				t.Errorf("%s disconnected: %s enabled = %v", off, feature, got)
			}
		}
	}

	// A context error counts as off: here, a config file that cannot be read.
	if err := os.WriteFile(filepath.Join(site.dir, "env.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	site.manager.ReloadTenant(workerTestTenant)
	for _, feature := range tenant.Features {
		if tenantFeatureEnabled(site.manager, workerTestTenant, feature, logger) {
			t.Errorf("%s: want off when the tenant context cannot be had", feature)
		}
	}
}

// Each worker skips a tenant whose feature is off before any service call or query, and
// goes on to its work when the feature is on. The booking worker queries its repository
// directly; its case is TestBookingCleanupSkipsATenantWhoseFeatureIsOff (fts5 build).
func TestWorkersSkipATenantWhoseFeatureIsOff(t *testing.T) {
	logger := workerTestLogger(t)
	site := newWorkerTestSite(t, nil)
	shopifyWorker := NewShopifyReconciliationWorker(nil, site.manager, logger)
	// The reconcile pass reads when the tenant last succeeded before it calls the service.
	syncCtx, err := site.manager.NewContextFromID(workerTestTenant)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := syncCtx.Database.Conn.Exec(`CREATE TABLE IF NOT EXISTS shopify_sync_state (id INTEGER PRIMARY KEY CHECK (id = 1), last_success_at TEXT)`); err != nil {
		t.Fatal(err)
	}
	videoWorker := NewVideoPipelineWorker(nil, site.manager, logger)
	youtubeWorker := NewYouTubeWorker(nil, site.manager, logger)

	passes := []struct {
		name      string
		switchKey string
		moduleKey string
		pass      func()
	}{
		{"shopify reconciliation", "ENABLE_STORE", "SHOPIFY_STOREFRONT_TOKEN", func() { shopifyWorker.performReconciliation(context.Background(), workerTestTenant) }},
		{"video pipeline", "ENABLE_VIDEO", "BUNNY_LIBRARY_ID", func() { videoWorker.processTenant(workerTestTenant, false) }},
		{"youtube broadcast tracking", "ENABLE_YOUTUBE", "YOUTUBE_REFRESH_TOKEN", func() { youtubeWorker.trackTenantBroadcasts(context.Background(), workerTestTenant) }},
	}
	for _, tc := range passes {
		t.Run(tc.name, func(t *testing.T) {
			site.rewrite(nil)
			if !reachesWork(tc.pass) {
				t.Errorf("feature on: the pass was skipped")
			}
			site.rewrite(map[string]any{tc.switchKey: false})
			if reachesWork(tc.pass) {
				t.Errorf("switch off: the pass was not skipped")
			}
			site.rewrite(map[string]any{tc.moduleKey: ""})
			if reachesWork(tc.pass) {
				t.Errorf("module disconnected: the pass was not skipped")
			}
		})
	}

	// Broadcast tracking also needs its own switch.
	site.rewrite(map[string]any{"YOUTUBE_TRACK_BROADCASTS": false})
	if reachesWork(func() { youtubeWorker.trackTenantBroadcasts(context.Background(), workerTestTenant) }) {
		t.Errorf("tracking off: the broadcast pass was not skipped")
	}
}

// What is stored about a channel is refreshed or deleted whether or not the YouTube
// feature is on; only the push renewal follows the feature.
func TestYouTubeReconciliationFollowsTheModule(t *testing.T) {
	logger := workerTestLogger(t)
	// Past the purge window, so a deletion pass goes on to delete (and reaches the
	// service) instead of waiting.
	disconnectedAt := time.Now().UTC().Add(-config.YouTubeRevokedPurgeAfter - time.Hour).Format(time.RFC3339)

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
			site := newWorkerTestSite(t, tc.changes)
			tenantCtx, err := site.manager.NewContextFromID(workerTestTenant)
			if err != nil {
				t.Fatal(err)
			}
			tenantConfig := tenantCtx.Config

			worker := NewYouTubeWorker(nil, site.manager, logger)
			deletion, reconcile, renew := worker.youtubePassWork(workerTestTenant, tenantConfig)
			if deletion != tc.wantDeletion || reconcile != tc.wantReconcile || renew != tc.wantRenew {
				t.Errorf("deletion, reconcile, renew = %v, %v, %v; want %v, %v, %v",
					deletion, reconcile, renew, tc.wantDeletion, tc.wantReconcile, tc.wantRenew)
			}
			// The pass reaches the YouTube service exactly when there is work.
			wantWork := tc.wantDeletion || tc.wantReconcile
			if got := reachesWork(func() { worker.processTenant(context.Background(), workerTestTenant) }); got != wantWork {
				t.Errorf("pass reaches the YouTube service = %v, want %v", got, wantWork)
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
