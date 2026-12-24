package services

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// A stored product whose image is a JSON array, synced with no main image URL, used to
// panic comparing []any with []any. Now it is compared as JSON: no panic, no error.
func TestUpsertShopifyResourceUncomparableImage(t *testing.T) {
	resourceService, tenantCtx := setupBunnyResourceTest(t)
	previous := config.BackendPath
	config.BackendPath = t.TempDir()
	t.Cleanup(func() { config.BackendPath = previous })

	const gid = "gid://shopify/Product/1"
	insertBunnyTestResource(t, tenantCtx, "product-1", "product-1", "product", map[string]any{
		"gid":           gid,
		"image":         []any{"a"},
		"shopifyStatus": "available",
	})

	// Same title and status as stored, so the comparison under test decides alone:
	// the stored image is copied into the payload and compares equal, nothing changes.
	incoming := &content.ResourceNode{
		Title:          "A video",
		OptionsPayload: map[string]any{"gid": gid},
	}
	operation, err := resourceService.UpsertShopifyResource(tenantCtx, incoming)
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if operation != "none" {
		t.Errorf("operation = %q, want none (the stored image compares equal)", operation)
	}

	for _, tc := range []struct {
		a, b any
		want bool
	}{
		{"x", "x", true},
		{"x", "y", false},
		{[]any{"a"}, []any{"a"}, true},
		{[]any{"a"}, []any{"b"}, false},
		{map[string]any{"k": 1.0}, map[string]any{"k": 1.0}, true},
		{"a", []any{"a"}, false},
		{nil, nil, true},
		{nil, "", false},
	} {
		if got := optionValuesEqual(tc.a, tc.b); got != tc.want {
			t.Errorf("optionValuesEqual(%v, %v) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

// Replacing a brand asset with one of the same name and extension keeps the new file;
// one with another extension removes the old file.
func TestProcessBase64AssetsReplaceSameNameKeepsFile(t *testing.T) {
	media := t.TempDir()
	brandDir := filepath.Join(media, "images", "brand")
	if err := os.MkdirAll(brandDir, 0o755); err != nil {
		t.Fatal(err)
	}
	oldLogo := filepath.Join(brandDir, "logo.png")
	oldWordmark := filepath.Join(brandDir, "wordmark.png")
	for _, path := range []string{oldLogo, oldWordmark} {
		if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// A real 1x1 PNG and a minimal SVG: uploads are checked by content (plan 12).
	newPNGBytes := onePixelPNG(t)
	svgSource := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><rect width="1" height="1"/></svg>`
	newPNG := "data:image/png;base64," + base64.StdEncoding.EncodeToString(newPNGBytes)
	newSVG := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svgSource))
	request := &BrandConfigUpdateRequest{
		LogoBase64:     newPNG,
		WordmarkBase64: newSVG,
		Favicon:        strPtr("/media/images/brand/favicon.ico"),
		OG:             strPtr("/media/images/brand/og.png"),
		OGLogo:         strPtr("/media/images/brand/oglogo.png"),
	}
	current := &types.BrandConfig{
		Logo:     "/media/images/brand/logo.png",
		Wordmark: "/media/images/brand/wordmark.png",
		Favicon:  "/media/images/brand/favicon.ico",
		OG:       "/media/images/brand/og.png",
		OGLogo:   "/media/images/brand/oglogo.png",
	}

	// With one P, a goroutine the call starts runs only once the call has returned and the
	// test sleeps, which is the order that used to delete the new file (the old remove ran
	// in a goroutine, after the write). The synchronous remove has nothing left to run.
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	service := NewConfigService(testsupport.QuietLogger(t))
	got, replaced, err := service.processBase64Assets(media, request, current)
	if err != nil {
		t.Fatal(err)
	}
	// The replaced files are removed once the config is saved (plan 12).
	service.RemoveBrandAssets(media, replaced)
	time.Sleep(50 * time.Millisecond)

	data, err := os.ReadFile(oldLogo)
	if err != nil || string(data) != string(newPNGBytes) {
		t.Errorf("logo.png = %q, %v; want the new file kept", data, err)
	}
	if got.Logo != "/media/images/brand/logo.png" || got.Wordmark != "/media/images/brand/wordmark.svg" {
		t.Errorf("config paths = %s, %s", got.Logo, got.Wordmark)
	}
	if _, err := os.Stat(oldWordmark); !os.IsNotExist(err) {
		t.Errorf("old wordmark.png still there (err %v)", err)
	}
	// The SVG as SanitizeSVG writes it (nothing in it is removed).
	if data, err := os.ReadFile(filepath.Join(brandDir, "wordmark.svg")); err != nil || string(data) != `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><rect width="1" height="1"></rect></svg>` {
		t.Errorf("wordmark.svg = %q, %v", data, err)
	}
}

// A search goroutine that panics turns into the request's error: RetrieveFullResults
// returns it and does not hang. A tenant context with no database makes every search
// goroutine panic.
func TestFanOutPanicReturnsError(t *testing.T) {
	logger := testsupport.QuietLogger(t)
	cacheManager := manager.NewManager(logger)
	cacheManager.InitializeTenant(workerTestTenant)
	cacheManager.SetFullContentMap(workerTestTenant, []types.FullContentMapItem{{ID: "sf-1", Type: "StoryFragment"}}, types.ContentVersion{})
	tenantCtx := &tenant.Context{TenantID: workerTestTenant, CacheManager: cacheManager, Logger: logger}
	search := NewSearchService(logger, nil, nil, nil, NewContentMapService(logger))

	type result struct {
		results *CategorizedResults
		err     error
	}
	done := make(chan result, 1)
	go func() {
		results, err := search.RetrieveFullResults(tenantCtx, "term", false)
		done <- result{results, err}
	}()

	select {
	case r := <-done:
		if r.err == nil || !strings.Contains(r.err.Error(), "panic in search") {
			t.Errorf("results = %v, err = %v; want a panic error", r.results, r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RetrieveFullResults hung after a panicking search goroutine")
	}
}

// broadcastLoopRunning reports whether a goroutine is in YouTubeWorker.runBroadcastLoop.
func broadcastLoopRunning() bool {
	buf := make([]byte, 1<<20)
	n := runtime.Stack(buf, true)
	return strings.Contains(string(buf[:n]), "(*YouTubeWorker).runBroadcastLoop")
}

// Start returns only after its broadcast loop has returned. The registry is a named
// pipe, so the loop's first pass blocks reading it: after the cancel, Start must still
// be waiting until the test lets that pass finish. Start waits through one deferred
// Wait, so this covers both of its return paths; the second case checks the
// reconciliation loop's return path too.
func TestYouTubeWorkerStartWaitsForBroadcastLoop(t *testing.T) {
	setup := func(t *testing.T, delay time.Duration) string {
		t.Helper()
		previous := config.BackendPath
		config.BackendPath = t.TempDir()
		previousDelay := config.YouTubeReconcileStartupDelay
		config.YouTubeReconcileStartupDelay = delay
		t.Cleanup(func() {
			config.BackendPath = previous
			config.YouTubeReconcileStartupDelay = previousDelay
		})
		registry := filepath.Join(config.BackendPath, "config", "t8k", "tenants.json")
		if err := os.MkdirAll(filepath.Dir(registry), 0o755); err != nil {
			t.Fatal(err)
		}
		return registry
	}
	start := func(t *testing.T) (context.CancelFunc, chan struct{}) {
		t.Helper()
		worker := NewYouTubeWorker(nil, nil, testsupport.QuietLogger(t))
		ctx, cancel := context.WithCancel(context.Background())
		returned := make(chan struct{})
		go func() {
			worker.Start(ctx)
			close(returned)
		}()
		return cancel, returned
	}

	t.Run("blocked broadcast pass holds Start", func(t *testing.T) {
		registry := setup(t, time.Hour)
		if err := syscall.Mkfifo(registry, 0o644); err != nil {
			t.Fatal(err)
		}
		cancel, returned := start(t)

		deadline := time.Now().Add(5 * time.Second)
		for !broadcastLoopRunning() {
			if time.Now().After(deadline) {
				t.Fatal("broadcast loop never started")
			}
			time.Sleep(5 * time.Millisecond)
		}
		time.Sleep(50 * time.Millisecond) // the loop is now blocked opening the pipe
		cancel()
		select {
		case <-returned:
			t.Fatal("Start returned while its broadcast pass was still running")
		case <-time.After(200 * time.Millisecond):
		}

		// Let the pass finish: a writer opens the pipe, writes an empty registry, closes.
		if err := os.WriteFile(registry, []byte(`{"tenants":{}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		select {
		case <-returned:
		case <-time.After(5 * time.Second):
			t.Fatal("Start did not return after the broadcast loop could finish")
		}
		if broadcastLoopRunning() {
			t.Error("Start returned while the broadcast loop was still running")
		}
	})

	t.Run("cancelled in the reconciliation loop", func(t *testing.T) {
		registry := setup(t, 0)
		if err := os.WriteFile(registry, []byte(`{"tenants":{}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		cancel, returned := start(t)
		deadline := time.Now().Add(5 * time.Second)
		for !broadcastLoopRunning() {
			if time.Now().After(deadline) {
				t.Fatal("broadcast loop never started")
			}
			time.Sleep(5 * time.Millisecond)
		}
		time.Sleep(50 * time.Millisecond) // Start is now in its reconciliation loop
		cancel()
		select {
		case <-returned:
		case <-time.After(5 * time.Second):
			t.Fatal("Start did not return after cancel")
		}
		if broadcastLoopRunning() {
			t.Error("Start returned while the broadcast loop was still running")
		}
	})
}
