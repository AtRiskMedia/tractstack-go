//go:build fts5

package services

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// useProvisioningAssets runs the test from a temp folder holding the pkg/ files
// ProvisionTenant copies (its source paths are relative to the working directory).
func useProvisioningAssets(t *testing.T) {
	t.Helper()
	designs, err := os.ReadFile(filepath.Join("..", "..", "..", "pkg", "designs", "designLibrary.json"))
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	files := map[string][]byte{
		"pkg/styles/frontend.css":        []byte(""),
		"pkg/styles/custom.css":          []byte(""),
		"pkg/styles/storykeep.css":       []byte(""),
		"pkg/fonts/Inter-Regular.woff2":  []byte(""),
		"pkg/fonts/Inter-Bold.woff2":     []byte(""),
		"pkg/fonts/Inter-Black.woff2":    []byte(""),
		"pkg/designs/designLibrary.json": designs,
	}
	for name, data := range files {
		path := filepath.Join(work, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(work)
}

// Re-initialising an inactive "default" whose old context is cached: activation must
// work on the config ProvisionTenant just wrote (A06-4).
func TestProvisionTenantReloadsCachedContext(t *testing.T) {
	logger := testsupport.QuietLogger(t)
	useResilienceBackend(t)
	useProvisioningAssets(t)
	writeBackendFile(t, "t8k/tenants.json", `{"tenants":{"default":{"tenantId":"default","domains":["*"],"status":"inactive"}}}`)
	writeBackendFile(t, "default/env.json", `{"JWT_SECRET":"left-by-an-earlier-attempt"}`)
	writeBackendFile(t, "default/brand.json", `{"ADMIN_EMAIL":"old@example.com"}`)

	manager, err := tenant.NewManager(logger)
	if err != nil {
		t.Fatal(err)
	}
	old, err := manager.NewContextFromID("default")
	if err != nil {
		t.Fatal(err)
	}
	svc := NewMultiTenantService(manager, nil, NewConfigService(logger), logger)

	if err := svc.ProvisionTenant(ProvisionRequest{
		TenantID:      "default",
		AdminEmail:    "admin@example.com",
		AdminPassword: "password-123",
	}); err != nil {
		t.Fatal(err)
	}
	stored, err := tenant.LoadTenantConfig("default", nil)
	if err != nil {
		t.Fatal(err)
	}

	// What ActivateTenant gets: the context built from the new files.
	activation, err := manager.NewContextFromID("default")
	if err != nil {
		t.Fatal(err)
	}
	if activation == old || activation.Config.JWTSecret != stored.JWTSecret || activation.Config.JWTSecret == "left-by-an-earlier-attempt" {
		t.Fatal("after ProvisionTenant the cached context still holds the old config")
	}
	wantPath := filepath.Join(pkgconfig.BackendPath, "db", "default", "tractstack.db")
	if activation.Config.SQLitePath != wantPath {
		t.Fatalf("SQLite path %q, want %q", activation.Config.SQLitePath, wantPath)
	}

	if err := svc.ActivateTenant("default"); err != nil {
		t.Fatal(err)
	}
	active, err := manager.NewContextFromID("default")
	if err != nil {
		t.Fatal(err)
	}
	if active.Status != "active" || active.Config.JWTSecret != stored.JWTSecret {
		t.Fatalf("after activation: status %q, new JWT secret %v", active.Status, active.Config.JWTSecret == stored.JWTSecret)
	}
}

// blockDatabaseFolder makes db/ unwritable, so the next tenant database cannot be
// created and activation fails after provisioning wrote its files. It returns the undo.
func blockDatabaseFolder(t *testing.T) func() {
	t.Helper()
	dir := filepath.Join(pkgconfig.BackendPath, "db")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	undo := func() {
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	return undo
}

func readBackendJSON(t *testing.T, rel string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(pkgconfig.BackendPath, "config", rel))
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func registryRow(t *testing.T, tenantID string) (tenant.Info, bool) {
	t.Helper()
	registry, err := tenant.LoadTenantRegistry()
	if err != nil {
		t.Fatal(err)
	}
	info, ok := registry.Tenants[tenantID]
	return info, ok
}

func TestInitializeSandboxShapeUsesLocalSQLite(t *testing.T) {
	svc := newInitTestService(t, true, testProvisioningSecret, sharedNodeRegistry)
	useRepoRoot(t)

	request := newTenantRequest("sandy")
	request.TursoDatabaseURL = "file:local.db"
	request.HydrationToken = testHydrationToken
	if err := svc.InitializeTenant(request, testProvisioningSecret); err != nil {
		t.Fatal(err)
	}

	env := readBackendJSON(t, "sandy/env.json")
	if env["TURSO_DATABASE_URL"] != "" || env["TURSO_AUTH_TOKEN"] != "" || env["TURSO_ENABLED"] != false {
		t.Fatalf("stored database settings: URL %q, token set %v, enabled %v", env["TURSO_DATABASE_URL"], env["TURSO_AUTH_TOKEN"] != "", env["TURSO_ENABLED"])
	}
	if env["HYDRATION_TOKEN"] != testHydrationToken {
		t.Fatal("the hydration token was not stored")
	}
	if info, ok := registryRow(t, "sandy"); !ok || info.Status != "active" {
		t.Fatalf("registry row %+v", info)
	}
	if _, err := os.Stat(filepath.Join(pkgconfig.BackendPath, "db", "sandy", "tractstack.db")); err != nil {
		t.Fatalf("local SQLite database missing: %v", err)
	}
	ctx, err := svc.tenantManager.NewContextFromID("sandy")
	if err != nil {
		t.Fatal(err)
	}
	if ctx.Database.UseTurso {
		t.Fatal("the sandbox tenant is on Turso")
	}
	var hello int
	if err := ctx.Database.Conn.QueryRow(`SELECT COUNT(*) FROM storyfragments WHERE slug = 'hello'`).Scan(&hello); err != nil || hello != 1 {
		t.Fatalf("seed content: %d hello pages (%v)", hello, err)
	}
}

func TestInitializeOmittedDomainKeepsDefaultDomains(t *testing.T) {
	svc := newInitTestService(t, false, "", `{"tenants":{"default":{"tenantId":"default","domains":["site.example.com"],"status":"inactive"}}}`)
	useRepoRoot(t)

	// The browser first-run form: no tenant id, no domain, no secret.
	firstRun := ProvisionRequest{TenantID: "default", AdminEmail: "  owner@example.com ", AdminPassword: "password-123"}
	if err := svc.InitializeTenant(firstRun, ""); err != nil {
		t.Fatal(err)
	}
	info, _ := registryRow(t, "default")
	if info.Status != "active" || len(info.Domains) != 1 || info.Domains[0] != "site.example.com" {
		t.Fatalf("registry row %+v, want active with its domain kept", info)
	}
	brand := readBackendJSON(t, "default/brand.json")
	if brand["SITE_URL"] != "" || brand["ADMIN_EMAIL"] != "owner@example.com" {
		t.Fatalf("brand.json SITE_URL %q, ADMIN_EMAIL %q", brand["SITE_URL"], brand["ADMIN_EMAIL"])
	}

	// A second run is refused and changes nothing.
	before := readBackendJSON(t, "default/env.json")["JWT_SECRET"]
	wantRefusal(t, svc.InitializeTenant(firstRun, ""), SetupConflict)
	if readBackendJSON(t, "default/env.json")["JWT_SECRET"] != before {
		t.Fatal("a refused second run rewrote env.json")
	}
}

func TestInitializeAllowsSharedParentDomain(t *testing.T) {
	registry := `{"tenants":{
		"default":{"tenantId":"default","domains":[],"status":"inactive"},
		"alpha":{"tenantId":"alpha","domains":["alpha.node.example","node.example"],"status":"active"}}}`
	svc := newInitTestService(t, true, testProvisioningSecret, registry)
	useRepoRoot(t)

	if err := svc.InitializeTenant(newTenantRequest("beta"), testProvisioningSecret); err != nil {
		t.Fatal(err)
	}
	info, _ := registryRow(t, "beta")
	if info.Status != "active" || len(info.Domains) != 2 || info.Domains[0] != "beta.node.example" || info.Domains[1] != "node.example" {
		t.Fatalf("registry row %+v, want the domain and the shared parent", info)
	}
	if got := readBackendJSON(t, "beta/brand.json")["SITE_URL"]; got != "https://beta.node.example" {
		t.Fatalf("SITE_URL %q", got)
	}
}

func TestInitializeConcurrentSameIDSerialized(t *testing.T) {
	svc := newInitTestService(t, true, testProvisioningSecret, sharedNodeRegistry)
	useRepoRoot(t)

	results := make(chan error, 2)
	for range 2 {
		go func() { results <- svc.InitializeTenant(newTenantRequest("alpha"), testProvisioningSecret) }()
	}
	first, second := <-results, <-results
	if (first == nil) == (second == nil) {
		t.Fatalf("want exactly one success: %v, %v", first, second)
	}
	refused := first
	if refused == nil {
		refused = second
	}
	wantRefusal(t, refused, SetupConflict)
	if info, ok := registryRow(t, "alpha"); !ok || info.Status != "active" {
		t.Fatalf("registry row %+v", info)
	}
}

func TestFailedActivationRollsBackNewTenant(t *testing.T) {
	svc := newInitTestService(t, true, testProvisioningSecret, sharedNodeRegistry)
	useRepoRoot(t)

	unblock := blockDatabaseFolder(t)
	err := svc.InitializeTenant(newTenantRequest("alpha"), testProvisioningSecret)
	var refusal *SetupRefusal
	if err == nil || errors.As(err, &refusal) {
		t.Fatalf("want a failed activation, got %v", err)
	}
	unblock()
	assertNothingWritten(t, "alpha")
	if info, _ := registryRow(t, "default"); info.Status != "inactive" {
		t.Fatalf("default changed: %+v", info)
	}

	// The same call can be retried.
	if err := svc.InitializeTenant(newTenantRequest("alpha"), testProvisioningSecret); err != nil {
		t.Fatalf("retry failed: %v", err)
	}
	if info, ok := registryRow(t, "alpha"); !ok || info.Status != "active" {
		t.Fatalf("registry row after retry %+v", info)
	}
}

func TestFailedActivationRestoresInactiveDefault(t *testing.T) {
	svc := newInitTestService(t, false, "", `{"tenants":{"default":{"tenantId":"default","domains":["site.example.com"],"status":"inactive"}}}`)
	useRepoRoot(t)
	firstRun := ProvisionRequest{TenantID: "default", AdminEmail: "owner@example.com", AdminPassword: "password-123"}

	unblock := blockDatabaseFolder(t)
	if err := svc.InitializeTenant(firstRun, ""); err == nil {
		t.Fatal("want a failed activation")
	}
	unblock()
	info, _ := registryRow(t, "default")
	if info.Status != "inactive" || len(info.Domains) != 1 || info.Domains[0] != "site.example.com" {
		t.Fatalf("registry row %+v, want it as before the call", info)
	}
	if _, err := os.Stat(filepath.Join(pkgconfig.BackendPath, "config", "default", "env.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("env.json kept: %v", err)
	}
	if status := svc.tenantManager.GetDetector().GetTenantStatus("default"); status != "inactive" {
		t.Fatalf("published status %q", status)
	}

	if err := svc.InitializeTenant(firstRun, ""); err != nil {
		t.Fatalf("retry failed: %v", err)
	}
	if info, _ := registryRow(t, "default"); info.Status != "active" {
		t.Fatalf("registry row after retry %+v", info)
	}
}

// An initialize that carries the domain the customer named sets the tenant up exactly as
// one without it, at <tenant>.<node domain>, and notes the name in the tenant's folder:
// nothing is registered for it. A name that is no hostname is not noted, and the tenant
// is set up all the same.
func TestInitializeNotesTheWantedDomain(t *testing.T) {
	registry := `{"tenants":{"default":{"tenantId":"default","domains":[],"status":"inactive"}}}`
	svc := newInitTestService(t, true, testProvisioningSecret, registry)
	useRepoRoot(t)

	request := newTenantRequest("beta")
	request.WantedDomain = "Customer.com"
	if err := svc.InitializeTenant(request, testProvisioningSecret); err != nil {
		t.Fatal(err)
	}
	note, err := os.ReadFile(WantedDomainPath(pkgconfig.BackendPath, "beta"))
	if err != nil || string(note) != "customer.com\n" {
		t.Fatalf("the note: %q, %v", note, err)
	}
	info, _ := registryRow(t, "beta")
	if info.Status != "active" || len(info.Domains) != 2 || info.Domains[0] != "beta.node.example" || info.Domains[1] != "node.example" {
		t.Fatalf("registry row %+v: the wanted domain must change nothing of it", info)
	}
	if got := readBackendJSON(t, "beta/brand.json")["SITE_URL"]; got != "https://beta.node.example" {
		t.Fatalf("SITE_URL %q", got)
	}

	request = newTenantRequest("gamma")
	request.WantedDomain = "not a domain"
	if err := svc.InitializeTenant(request, testProvisioningSecret); err != nil {
		t.Fatalf("a wanted domain that is no hostname stopped the set-up: %v", err)
	}
	if _, err := os.Stat(WantedDomainPath(pkgconfig.BackendPath, "gamma")); !os.IsNotExist(err) {
		t.Error("a name that is no hostname was noted")
	}
	if info, _ := registryRow(t, "gamma"); info.Status != "active" {
		t.Errorf("gamma: %+v", info)
	}
}
