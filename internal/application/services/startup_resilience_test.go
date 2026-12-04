package services

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/cleanup"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"
)

func resilienceLogger(t *testing.T) *logging.ChanneledLogger {
	t.Helper()
	logger, err := logging.NewChanneledLogger(&logging.LoggerConfig{
		OutputToFile:    false,
		OutputToConsole: false,
		DefaultLevel:    slog.LevelError,
		ChannelLevels:   make(map[logging.Channel]slog.Level),
		TimestampFormat: time.RFC3339,
	})
	if err != nil {
		t.Fatal(err)
	}
	return logger
}

func useResilienceBackend(t *testing.T) {
	t.Helper()
	previous := pkgconfig.BackendPath
	pkgconfig.BackendPath = t.TempDir()
	t.Cleanup(func() { pkgconfig.BackendPath = previous })
}

func writeBackendFile(t *testing.T, rel, content string) string {
	t.Helper()
	path := filepath.Join(pkgconfig.BackendPath, "config", rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func noTmpIn(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("temp file left: %s", e.Name())
		}
	}
}

func TestWarmAllTenantsSkipsUnavailableTenant(t *testing.T) {
	useResilienceBackend(t)
	writeBackendFile(t, "t8k/tenants.json", `{"tenants":{"bad":{"tenantId":"bad","domains":["*"],"status":"active"}}}`)
	writeBackendFile(t, "bad/env.json", `{`)

	logger := resilienceLogger(t)
	manager, err := tenant.NewManager(logger)
	if err != nil {
		t.Fatal(err)
	}
	manager.RunStartupMigrations()

	ws := &WarmingService{logger: logger}
	cache := manager.GetCacheManager()
	if err := ws.WarmAllTenants(manager, cache, nil, nil, cleanup.NewReporter(cache)); err != nil {
		t.Fatalf("warming failed because of an unavailable tenant: %v", err)
	}
	if got := manager.UnavailableTenants(); len(got) != 1 || got[0] != "bad" {
		t.Fatalf("unavailable = %v, want [bad]", got)
	}
}

func TestSaveAdvancedConfigKeeps0600(t *testing.T) {
	useResilienceBackend(t)
	svc := NewConfigService(resilienceLogger(t))
	tenantCtx := &tenant.Context{TenantID: "t1", Config: &tenant.Config{TenantID: "t1", JWTSecret: "s"}}

	if err := svc.SaveAdvancedConfig(tenantCtx); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(pkgconfig.BackendPath, "config", "t1", "env.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("new env.json mode = %v, want 0600", info.Mode().Perm())
	}
	loaded, err := tenant.LoadTenantConfig("t1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.JWTSecret != "s" {
		t.Fatal("saved env.json does not round-trip")
	}
	noTmpIn(t, filepath.Dir(path))
}

func TestSaveBrandConfigWritesValidJSON(t *testing.T) {
	useResilienceBackend(t)
	svc := NewConfigService(resilienceLogger(t))
	brand := &types.BrandConfig{
		AdminEmail:     "admin@example.com",
		HomeSlug:       "home",
		KnownResources: &types.KnownResourcesConfig{},
		DesignLibrary:  &types.DesignLibraryConfig{},
	}

	if err := svc.SaveBrandConfig("t1", brand); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(pkgconfig.BackendPath, "config", "t1")
	for _, name := range []string{"brand.json", "knownResources.json", "designLibrary.json"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if !json.Valid(data) {
			t.Fatalf("%s is not valid JSON: %s", name, data)
		}
	}
	loaded, err := tenant.LoadBrandConfig("t1")
	if err != nil {
		t.Fatal(err)
	}
	if loaded.AdminEmail != "admin@example.com" || loaded.HomeSlug != "home" {
		t.Fatalf("brand.json does not round-trip: %+v", loaded)
	}
	noTmpIn(t, dir)
}

func TestUpdateTenantRegistryReadsFileNotMemory(t *testing.T) {
	useResilienceBackend(t)
	registryPath := writeBackendFile(t, "t8k/tenants.json", `{"tenants":{"default":{"tenantId":"default","domains":["*"],"status":"active"}}}`)

	logger := resilienceLogger(t)
	manager, err := tenant.NewManager(logger)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewMultiTenantService(manager, nil, logger)

	// A row added to the file after the detector loaded it.
	writeBackendFile(t, "t8k/tenants.json", `{"tenants":{"default":{"tenantId":"default","domains":["*"],"status":"active"},"handmade":{"tenantId":"handmade","domains":["h.example"],"status":"active"}}}`)

	if err := svc.updateTenantRegistry("fresh", "reserved", []string{"fresh.example"}); err != nil {
		t.Fatal(err)
	}

	onDisk, err := tenant.LoadTenantRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []*tenant.Registry{onDisk, manager.GetDetector().GetRegistry()} {
		if len(r.Tenants) != 3 || r.Tenants["handmade"].Status != "active" || r.Tenants["fresh"].Status != "reserved" {
			t.Fatalf("want default, handmade and fresh, got %+v", r.Tenants)
		}
	}
	noTmpIn(t, filepath.Dir(registryPath))
}
