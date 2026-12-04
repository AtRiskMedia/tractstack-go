//go:build fts5

package services

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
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
	logger := workerTestLogger(t)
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
		Domains:       []string{"*"},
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
