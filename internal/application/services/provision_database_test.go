package services

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// A token with a URL that is not a Turso database's own address is refused before
// anything is written: no env.json, no brand.json, no registry row.
func TestProvisionTenantRefusesFileURLWithToken(t *testing.T) {
	logger := testsupport.QuietLogger(t)
	useResilienceBackend(t)
	writeBackendFile(t, "t8k/tenants.json", `{"tenants":{"default":{"tenantId":"default","domains":["*"],"status":"active"}}}`)
	manager, err := tenant.NewManager(logger)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewMultiTenantService(manager, nil, NewConfigService(logger), logger)

	for _, databaseURL := range []string{"file:" + filepath.Join(pkgconfig.BackendPath, "db", "default", "tractstack.db"), "http://10.0.0.5", ""} {
		err := svc.ProvisionTenant(ProvisionRequest{
			TenantID:         "victim",
			AdminEmail:       "admin@example.com",
			AdminPassword:    "password-123",
			Domain:           "victim.example.com",
			TursoDatabaseURL: databaseURL,
			TursoAuthToken:   "token",
		})
		if !errors.Is(err, tenant.ErrTursoURL) && !errors.Is(err, tenant.ErrTursoURLMissing) {
			t.Fatalf("%q: got %v, want the database refusal", databaseURL, err)
		}
		if _, statErr := os.Stat(filepath.Join(pkgconfig.BackendPath, "config", "victim")); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("%q: the tenant folder was written (%v)", databaseURL, statErr)
		}
		registry, err := tenant.LoadTenantRegistry()
		if err != nil {
			t.Fatal(err)
		}
		if _, listed := registry.Tenants["victim"]; listed {
			t.Fatalf("%q: the tenant was registered", databaseURL)
		}
	}
}
