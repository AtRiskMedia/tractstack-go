package services

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"
	"golang.org/x/crypto/bcrypt"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// swapDefaultTransport replaces http.DefaultTransport for one test. The Google token
// endpoint and the YouTube hub are fixed URLs, and their clients use the default
// transport, so this is where a test sees or answers their requests. Tests that swap it
// are not parallel.
func swapDefaultTransport(t *testing.T, rt http.RoundTripper) {
	t.Helper()
	previous := http.DefaultTransport
	http.DefaultTransport = rt
	t.Cleanup(func() { http.DefaultTransport = previous })
}

// failOnRequest answers no request: any call fails the test.
func failOnRequest(t *testing.T) http.RoundTripper {
	return roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Errorf("unexpected request to %s", r.URL)
		return nil, io.ErrUnexpectedEOF
	})
}

func jsonResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func siteContext(t *testing.T, site *workerTestSite) *tenant.Context {
	t.Helper()
	tenantCtx, err := site.manager.NewContextFromID(workerTestTenant)
	if err != nil {
		t.Fatal(err)
	}
	return tenantCtx
}

func loadSiteConfig(t *testing.T) *tenant.Config {
	t.Helper()
	cfg, err := tenant.LoadTenantConfig(workerTestTenant, nil)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// A main-password change and token writes through a context loaded before it race;
// env.json ends with both (A06-2's strongest case).
func TestUpdateAdvancedConcurrentWithTokenRefreshNoLostUpdate(t *testing.T) {
	logger := testsupport.QuietLogger(t)
	site := newWorkerTestSite(t, nil)
	svc := NewConfigService(logger)
	stale := siteContext(t, site)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if _, err := svc.UpdateAdvanced(stale, func(cfg *tenant.Config) error {
			return svc.SetMainAdminPassword(cfg, "new-password-123")
		}); err != nil {
			t.Error(err)
		}
	}()
	go func() {
		defer wg.Done()
		for i := range 20 {
			value := strconv.Itoa(i)
			if _, err := svc.UpdateAdvanced(stale, func(cfg *tenant.Config) error {
				cfg.GoogleAccessToken = value
				return nil
			}); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	wg.Wait()

	stored := loadSiteConfig(t)
	if bcrypt.CompareHashAndPassword([]byte(stored.AdminPasswordHash), []byte("new-password-123")) != nil {
		t.Fatal("the password change was lost")
	}
	if stored.GoogleAccessToken != "19" {
		t.Fatalf("token writes lost: %q", stored.GoogleAccessToken)
	}
	if published := siteContext(t, site).Config; published.AdminPasswordHash != stored.AdminPasswordHash || published.GoogleAccessToken != "19" {
		t.Fatal("the published config differs from env.json")
	}
}

// CompleteSetup clears the hydration token on disk and in the published config, so the
// next request sees it gone. The caller's proof is the admin session (the route), not
// the token.
func TestCompleteSetupClearsLiveHydrationToken(t *testing.T) {
	logger := testsupport.QuietLogger(t)
	site := newWorkerTestSite(t, map[string]any{"HYDRATION_TOKEN": "tok"})
	svc := NewMultiTenantService(site.manager, nil, NewConfigService(logger), logger)

	if err := svc.CompleteSetup(siteContext(t, site)); err != nil {
		t.Fatal(err)
	}
	if got := siteContext(t, site).Config.HydrationToken; got != "" {
		t.Fatalf("published hydration token %q", got)
	}
	if got := loadSiteConfig(t).HydrationToken; got != "" {
		t.Fatalf("env.json hydration token %q", got)
	}
}

// A feature switch stored as UpdateFeature stores it, then a YouTube token refresh
// through a context built before the switch: env.json keeps both.
func TestYouTubeTokenRefreshKeepsFeatureSwitch(t *testing.T) {
	logger := testsupport.QuietLogger(t)
	site := newWorkerTestSite(t, nil)
	configService := NewConfigService(logger)
	youtube := NewYouTubeService(logger, NewGoogleOAuthService(logger), configService, nil)
	stale := siteContext(t, site)

	// UpdateFeature's update, turning Bookings off.
	if _, err := configService.UpdateAdvanced(siteContext(t, site), func(cfg *tenant.Config) error {
		return tenant.SetFeatureSwitch(cfg, tenant.FeatureBookings, false)
	}); err != nil {
		t.Fatal(err)
	}

	swapDefaultTransport(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"access_token":"refreshed","expires_in":3600}`), nil
	}))
	token, err := youtube.ensureAccessToken(context.Background(), stale, true)
	if err != nil || token != "refreshed" {
		t.Fatalf("refresh: %q, %v", token, err)
	}

	stored := loadSiteConfig(t)
	if stored.EnableBookings {
		t.Fatal("the token refresh put the Bookings switch back on")
	}
	if stored.YouTubeAccessToken != "refreshed" {
		t.Fatalf("the refreshed token was not stored: %q", stored.YouTubeAccessToken)
	}
}

// The caller's snapshot holds an expired token; the published config holds a valid
// one. No refresh is attempted.
func TestYouTubeEnsureAccessTokenReadsPublishedToken(t *testing.T) {
	logger := testsupport.QuietLogger(t)
	expired := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	site := newWorkerTestSite(t, map[string]any{"YOUTUBE_ACCESS_TOKEN": "old", "YOUTUBE_TOKEN_EXPIRY": expired})
	configService := NewConfigService(logger)
	youtube := NewYouTubeService(logger, NewGoogleOAuthService(logger), configService, nil)
	snapshot := siteContext(t, site)

	valid := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	if _, err := configService.UpdateAdvanced(siteContext(t, site), func(cfg *tenant.Config) error {
		cfg.YouTubeAccessToken = "fresh"
		cfg.YouTubeTokenExpiry = valid
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	swapDefaultTransport(t, failOnRequest(t))
	token, err := youtube.ensureAccessToken(context.Background(), snapshot, false)
	if err != nil || token != "fresh" {
		t.Fatalf("got %q, %v; want the published token", token, err)
	}
}

func TestCalendarEnsureAccessTokenReadsPublishedToken(t *testing.T) {
	logger := testsupport.QuietLogger(t)
	expired := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	site := newWorkerTestSite(t, map[string]any{"GOOGLE_ACCESS_TOKEN": "old", "GOOGLE_TOKEN_EXPIRY": expired})
	configService := NewConfigService(logger)
	calendar := NewGoogleCalendarService(logger, NewGoogleOAuthService(logger), configService)
	snapshot := siteContext(t, site)

	valid := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	if _, err := configService.UpdateAdvanced(siteContext(t, site), func(cfg *tenant.Config) error {
		cfg.GoogleAccessToken = "fresh"
		cfg.GoogleTokenExpiry = valid
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	swapDefaultTransport(t, failOnRequest(t))
	token, err := calendar.ensureAccessToken(context.Background(), snapshot)
	if err != nil || token != "fresh" {
		t.Fatalf("got %q, %v; want the published token", token, err)
	}
}

// On a tenant with no hub secret, Subscribe stores one and posts that same secret.
func TestSubscribePostsStoredHubSecret(t *testing.T) {
	logger := testsupport.QuietLogger(t)
	site := newWorkerTestSite(t, nil)
	youtube := NewYouTubeService(logger, NewGoogleOAuthService(logger), NewConfigService(logger), nil)
	snapshot := siteContext(t, site)

	var posted url.Values
	swapDefaultTransport(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		posted, err = url.ParseQuery(string(body))
		if err != nil {
			return nil, err
		}
		return jsonResponse(http.StatusAccepted, ``), nil
	}))

	if err := youtube.Subscribe(context.Background(), snapshot, "https://backend.example.com"); err != nil {
		t.Fatal(err)
	}
	stored := loadSiteConfig(t).YouTubeHubSecret
	if stored == "" {
		t.Fatal("no hub secret was stored")
	}
	if got := posted.Get("hub.secret"); got != stored {
		t.Fatalf("posted hub.secret %q, stored %q", got, stored)
	}
	if got := siteContext(t, site).Config.YouTubeHubSecret; got != stored {
		t.Fatalf("published hub secret %q, stored %q", got, stored)
	}
}

// The inactive-tenant fallback context (no env.json, no database) is refused and
// nothing is written.
func TestCompleteSetupRefusesInactiveFallback(t *testing.T) {
	logger := testsupport.QuietLogger(t)
	useResilienceBackend(t)
	writeBackendFile(t, "t8k/tenants.json", `{"tenants":{"default":{"tenantId":"default","domains":["*"],"status":"inactive"}}}`)
	manager, err := tenant.NewManager(logger)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewMultiTenantService(manager, nil, NewConfigService(logger), logger)
	safeCtx := &tenant.Context{
		TenantID: "default",
		Status:   "inactive",
		Config:   &tenant.Config{TenantID: "default", Status: "inactive", BrandConfig: &types.BrandConfig{}},
	}

	if err := svc.CompleteSetup(safeCtx); err == nil {
		t.Fatal("the inactive fallback context was accepted")
	}
	if _, err := os.Stat(filepath.Join(pkgconfig.BackendPath, "config", "default", "env.json")); !os.IsNotExist(err) {
		t.Fatalf("env.json was written for a tenant that is not set up: %v", err)
	}
}

// One tenant's staging mode is not another's.
func TestStagingModeIsPerTenant(t *testing.T) {
	previous := pkgconfig.BackendPath
	pkgconfig.BackendPath = t.TempDir()
	t.Cleanup(func() { pkgconfig.BackendPath = previous })
	svc := NewConfigService(testsupport.QuietLogger(t))
	load := func(id string) *tenant.Config {
		t.Helper()
		cfg, err := tenant.LoadTenantConfig(id, nil)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	for _, id := range []string{"one", "two"} {
		if err := svc.saveAdvancedConfig(&tenant.Config{TenantID: id, JWTSecret: "s"}); err != nil {
			t.Fatal(err)
		}
	}
	on := true
	if _, err := svc.UpdateAdvanced(&tenant.Context{TenantID: "one", Config: load("one")}, func(cfg *tenant.Config) error {
		return svc.ProcessAdvancedConfigUpdate(&AdvancedConfigUpdateRequest{StagingMode: &on}, cfg)
	}); err != nil {
		t.Fatal(err)
	}
	if !load("one").StagingMode || load("two").StagingMode {
		t.Fatalf("one %t, two %t; want on, off", load("one").StagingMode, load("two").StagingMode)
	}
}
