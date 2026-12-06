package tenant

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"
)

func closePoolsUnder(dir string) {
	poolMutex.Lock()
	defer poolMutex.Unlock()
	for key, conn := range connectionPools {
		if strings.Contains(key, dir) {
			_ = conn.Close()
			delete(connectionPools, key)
		}
	}
}

// newCacheManager builds a Manager over a temp backend with one active tenant, "t1",
// whose env.json holds env. Pools opened under the backend are closed at the end.
func newCacheManager(t *testing.T, env string) *Manager {
	t.Helper()
	backend := useTestBackend(t)
	t.Cleanup(func() { closePoolsUnder(backend) })
	useMultiTenant(t, true)
	writeTestRegistry(t, map[string]string{"t1": "active"})
	writeTenantFile(t, "t1", "env.json", env)
	writeTenantFile(t, "t1", "brand.json", `{"ADMIN_EMAIL":"admin@example.com","SLOGAN":"before"}`)
	m, err := NewManager(quietLogger(t))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func mustContext(t *testing.T, m *Manager) *Context {
	t.Helper()
	ctx, err := m.NewContextFromID("t1")
	if err != nil {
		t.Fatal(err)
	}
	return ctx
}

// persistJSON writes the whole config to env.json, as ConfigService's writer does.
func persistJSON(cfg *Config) error {
	data, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return utilities.WriteFileAtomic(filepath.Join(pkgconfig.BackendPath, "config", cfg.TenantID, "env.json"), data, 0o600)
}

func noPersist(*Config) error { return nil }

func TestNewContextFromIDReturnsCachedContext(t *testing.T) {
	m := newCacheManager(t, `{"JWT_SECRET":"first"}`)
	first := mustContext(t, m)

	writeTenantFile(t, "t1", "env.json", `{"JWT_SECRET":"edited by hand"}`)
	second := mustContext(t, m)
	if second != first {
		t.Fatal("NewContextFromID built a new context instead of returning the cached one")
	}
	if second.Config.JWTSecret != "first" {
		t.Fatalf("a hand edit went live without a restart: %q", second.Config.JWTSecret)
	}
}

func TestNewContextFromIDConcurrentBuildsOnce(t *testing.T) {
	m := newCacheManager(t, `{}`)
	results := make([]*Context, 32)
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx, err := m.NewContextFromID("t1")
			if err != nil {
				t.Error(err)
				return
			}
			results[i] = ctx
		}(i)
	}
	wg.Wait()
	for i, ctx := range results {
		if ctx != results[0] {
			t.Fatalf("goroutine %d got another context", i)
		}
	}
}

func TestNewContextFromIDMissingConfigNotCached(t *testing.T) {
	backend := useTestBackend(t)
	t.Cleanup(func() { closePoolsUnder(backend) })
	writeTestRegistry(t, map[string]string{"default": "inactive"})
	m, err := NewManager(quietLogger(t))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := m.NewContextFromID("default"); err == nil {
		t.Fatal("want an error with no env.json")
	}
	if isCachedForTest(m, "default") {
		t.Fatal("a failed build was cached")
	}

	writeTenantFile(t, "default", "env.json", `{}`)
	if _, err := m.NewContextFromID("default"); err != nil {
		t.Fatalf("after env.json is written: %v", err)
	}
}

func isCachedForTest(m *Manager, tenantID string) bool {
	m.globalMutex.RLock()
	defer m.globalMutex.RUnlock()
	_, ok := m.contexts[tenantID]
	return ok
}

func TestReloadTenantPicksUpDiskChange(t *testing.T) {
	m := newCacheManager(t, `{"JWT_SECRET":"first"}`)
	first := mustContext(t, m)

	writeTenantFile(t, "t1", "env.json", `{"JWT_SECRET":"second"}`)
	m.ReloadTenant("t1")
	second := mustContext(t, m)
	if second == first || second.Config.JWTSecret != "second" {
		t.Fatalf("after ReloadTenant: JWT secret %q, same context %v", second.Config.JWTSecret, second == first)
	}
	if second.Database.Conn != first.Database.Conn {
		t.Fatal("an unchanged pool key got a new pool")
	}
}

func TestPreActivateDoesNotCacheStaleStatus(t *testing.T) {
	backend := useTestBackend(t)
	t.Cleanup(func() { closePoolsUnder(backend) })
	useMultiTenant(t, true)
	writeTestRegistry(t, map[string]string{"r1": "reserved"})
	writeTenantFile(t, "r1", "env.json", `{}`)
	m, err := NewManager(quietLogger(t))
	if err != nil {
		t.Fatal(err)
	}

	if err := m.PreActivateAllTenants(); err != nil {
		t.Fatal(err)
	}
	if isCachedForTest(m, "r1") {
		t.Fatal("pre-activation cached a context")
	}
	ctx, err := m.NewContextFromID("r1")
	if err != nil {
		t.Fatal(err)
	}
	if want := m.GetDetector().GetTenantStatus("r1"); ctx.Status != want {
		t.Fatalf("context status %q, registry status %q", ctx.Status, want)
	}
}

func TestUpdateConfigPublishesOnSuccess(t *testing.T) {
	m := newCacheManager(t, `{"JWT_SECRET":"old"}`)
	old := mustContext(t, m)

	persisted := 0
	updated, err := old.UpdateConfig(func(cfg *Config) error {
		cfg.JWTSecret = "new"
		return nil
	}, func(cfg *Config) error {
		persisted++
		return persistJSON(cfg)
	})
	if err != nil {
		t.Fatal(err)
	}
	if persisted != 1 || updated.JWTSecret != "new" {
		t.Fatalf("persisted %d times, returned %q", persisted, updated.JWTSecret)
	}

	published := mustContext(t, m)
	if published == old || published.Config != updated {
		t.Fatal("the update was not published as a new context holding the returned config")
	}
	if published.Database != old.Database {
		t.Fatal("the new context must keep the same database")
	}
	if old.CurrentConfig() != updated {
		t.Fatal("CurrentConfig on the old context does not return the published config")
	}
	loaded, err := LoadTenantConfig("t1", nil)
	if err != nil || loaded.JWTSecret != "new" {
		t.Fatalf("env.json: %v, %q", err, loaded.JWTSecret)
	}
}

func TestUpdateConfigFailedPersistKeepsOldConfig(t *testing.T) {
	m := newCacheManager(t, `{"JWT_SECRET":"old"}`)
	old := mustContext(t, m)

	failed := errors.New("disk full")
	if _, err := old.UpdateConfig(func(cfg *Config) error {
		cfg.JWTSecret = "new"
		return nil
	}, func(*Config) error { return failed }); !errors.Is(err, failed) {
		t.Fatalf("want the persist error, got %v", err)
	}
	refused := errors.New("refused")
	if _, err := old.UpdateConfig(func(cfg *Config) error {
		cfg.JWTSecret = "new"
		return refused
	}, persistJSON); !errors.Is(err, refused) {
		t.Fatalf("want the apply error, got %v", err)
	}

	if mustContext(t, m) != old || old.Config.JWTSecret != "old" {
		t.Fatal("a failed update changed the published context")
	}
	loaded, err := LoadTenantConfig("t1", nil)
	if err != nil || loaded.JWTSecret != "old" {
		t.Fatalf("env.json: %v, %q", err, loaded.JWTSecret)
	}
}

func TestUpdateConfigLeavesOldSnapshotUntouched(t *testing.T) {
	m := newCacheManager(t, `{"JWT_SECRET":"old"}`)
	old := mustContext(t, m)
	oldConfig := old.Config
	oldBrand := old.Config.BrandConfig

	if _, err := old.UpdateConfig(func(cfg *Config) error {
		cfg.JWTSecret = "new"
		cfg.BrandConfig.Slogan = "after"
		return nil
	}, noPersist); err != nil {
		t.Fatal(err)
	}
	if old.Config != oldConfig || oldConfig.JWTSecret != "old" {
		t.Fatal("the old context's Config was changed")
	}
	if oldConfig.BrandConfig != oldBrand || oldBrand.Slogan != "before" {
		t.Fatal("the old context's BrandConfig was changed")
	}
	if got := mustContext(t, m).Config.BrandConfig.Slogan; got != "after" {
		t.Fatalf("published slogan %q", got)
	}
}

func TestUpdateConfigConcurrentWritersNoLostUpdate(t *testing.T) {
	m := newCacheManager(t, `{}`)
	stale := mustContext(t, m)

	var wg sync.WaitGroup
	for _, field := range []string{"google", "youtube"} {
		wg.Add(1)
		go func(field string) {
			defer wg.Done()
			for i := range 50 {
				// Each writer goes through whatever context it holds, often a stale one.
				ctx := stale
				if i%2 == 0 {
					fresh, err := m.NewContextFromID("t1")
					if err != nil {
						t.Error(err)
						return
					}
					ctx = fresh
				}
				value := strconv.Itoa(i)
				if _, err := ctx.UpdateConfig(func(cfg *Config) error {
					if field == "google" {
						cfg.GoogleAccessToken = value
					} else {
						cfg.YouTubeAccessToken = value
					}
					return nil
				}, persistJSON); err != nil {
					t.Error(err)
					return
				}
				_ = ctx.CurrentConfig().GoogleAccessToken
			}
		}(field)
	}
	wg.Wait()

	published := mustContext(t, m).Config
	if published.GoogleAccessToken != "49" || published.YouTubeAccessToken != "49" {
		t.Fatalf("published: google %q, youtube %q", published.GoogleAccessToken, published.YouTubeAccessToken)
	}
	loaded, err := LoadTenantConfig("t1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.GoogleAccessToken != "49" || loaded.YouTubeAccessToken != "49" {
		t.Fatalf("env.json: google %q, youtube %q", loaded.GoogleAccessToken, loaded.YouTubeAccessToken)
	}
}

func TestUpdateConfigFromStaleContextUsesPublished(t *testing.T) {
	m := newCacheManager(t, `{}`)
	stale := mustContext(t, m)

	if _, err := mustContext(t, m).UpdateConfig(func(cfg *Config) error {
		cfg.EnableBookings = true
		return nil
	}, persistJSON); err != nil {
		t.Fatal(err)
	}
	updated, err := stale.UpdateConfig(func(cfg *Config) error {
		cfg.GoogleAccessToken = "token"
		return nil
	}, persistJSON)
	if err != nil {
		t.Fatal(err)
	}
	if !updated.EnableBookings || updated.GoogleAccessToken != "token" {
		t.Fatalf("an update through a stale context lost the newer change: %+v", updated)
	}
	loaded, err := LoadTenantConfig("t1", nil)
	if err != nil || !loaded.EnableBookings || loaded.GoogleAccessToken != "token" {
		t.Fatalf("env.json lost a change: %v", err)
	}
}

func TestUpdateConfigRacingReload(t *testing.T) {
	m := newCacheManager(t, `{"GOOGLE_ACCESS_TOKEN":"0"}`)
	holder := mustContext(t, m)

	const updates = 40
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range updates {
			// Each update increments the stored counter: a lost update shows as a gap.
			if _, err := holder.UpdateConfig(func(cfg *Config) error {
				n, err := strconv.Atoi(cfg.GoogleAccessToken)
				if err != nil {
					return err
				}
				cfg.GoogleAccessToken = strconv.Itoa(n + 1)
				return nil
			}, persistJSON); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for range updates {
			m.ReloadTenant("t1")
			if _, err := m.NewContextFromID("t1"); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	wg.Wait()

	want := fmt.Sprint(updates)
	if got := mustContext(t, m).Config.GoogleAccessToken; got != want {
		t.Fatalf("published counter %q, want %q", got, want)
	}
	loaded, err := LoadTenantConfig("t1", nil)
	if err != nil || loaded.GoogleAccessToken != want {
		t.Fatalf("env.json counter %q, want %q (%v)", loaded.GoogleAccessToken, want, err)
	}
}

func TestUpdateConfigWithoutCachedContextPersistsOnly(t *testing.T) {
	m := newCacheManager(t, `{"JWT_SECRET":"old"}`)
	holder := mustContext(t, m)
	m.ReloadTenant("t1")

	updated, err := holder.UpdateConfig(func(cfg *Config) error {
		cfg.JWTSecret = "new"
		return nil
	}, persistJSON)
	if err != nil {
		t.Fatal(err)
	}
	if updated.JWTSecret != "new" {
		t.Fatalf("returned %q", updated.JWTSecret)
	}
	if isCachedForTest(m, "t1") {
		t.Fatal("an update with no cached context published one")
	}
	if got := mustContext(t, m).Config.JWTSecret; got != "new" {
		t.Fatalf("the next get built %q from disk", got)
	}
}

func TestUpdateConfigWithoutManagerSetsOwnConfig(t *testing.T) {
	ctx := &Context{TenantID: "t1", Config: &Config{TenantID: "t1", JWTSecret: "old"}}
	old := ctx.Config
	updated, err := ctx.UpdateConfig(func(cfg *Config) error {
		cfg.JWTSecret = "new"
		return nil
	}, noPersist)
	if err != nil {
		t.Fatal(err)
	}
	if ctx.Config != updated || updated.JWTSecret != "new" || old.JWTSecret != "old" {
		t.Fatal("a context with no manager must take the copy and leave the old config alone")
	}
}

func TestReloadTenantRetiresChangedPool(t *testing.T) {
	previous := poolCloseGrace
	poolCloseGrace = 10 * time.Millisecond
	t.Cleanup(func() { poolCloseGrace = previous })

	m := newCacheManager(t, `{}`)
	old := mustContext(t, m)
	oldConn := old.Database.Conn

	// The config now maps to a Turso pool key; nothing is opened by the reload.
	writeTenantFile(t, "t1", "env.json", `{"TURSO_ENABLED":true,"TURSO_DATABASE_URL":"libsql://db.example.turso.io","TURSO_AUTH_TOKEN":"token"}`)
	m.ReloadTenant("t1")

	poolMutex.RLock()
	_, stillPooled := connectionPools[old.Database.poolKey]
	poolMutex.RUnlock()
	if stillPooled {
		t.Fatal("the old pool is still in the pool map")
	}
	if err := oldConn.Ping(); err != nil {
		t.Fatalf("the old pool was closed before the grace period: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for oldConn.Ping() == nil {
		if time.Now().After(deadline) {
			t.Fatal("the old pool was not closed after the grace period")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestReloadTenantKeepsUnchangedPool(t *testing.T) {
	m := newCacheManager(t, `{}`)
	old := mustContext(t, m)
	writeTenantFile(t, "t1", "env.json", `{"JWT_SECRET":"changed"}`)
	m.ReloadTenant("t1")

	poolMutex.RLock()
	conn := connectionPools[old.Database.poolKey]
	poolMutex.RUnlock()
	if conn != old.Database.Conn {
		t.Fatal("a reload with an unchanged pool key replaced the pool")
	}
	if err := conn.Ping(); err != nil {
		t.Fatalf("the unchanged pool was closed: %v", err)
	}
}
