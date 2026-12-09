package services

import (
	"reflect"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// On a multi-tenant install the Extend source routes are refused, so the usage scan
// never reads another tenant's content: it scans the request's tenant only.
func TestUsageScanUsesRequestTenant(t *testing.T) {
	previousPath, previousMulti := config.BackendPath, config.EnableMultiTenant
	config.BackendPath = t.TempDir()
	config.EnableMultiTenant = true
	t.Cleanup(func() {
		config.BackendPath = previousPath
		config.EnableMultiTenant = previousMulti
	})

	if _, err := tenant.EnsureTenantRegistry(); err != nil {
		t.Fatal(err)
	}
	if _, err := tenant.UpdateRegistry(func(r *tenant.Registry) error {
		for _, id := range []string{"t1", "t2"} {
			r.Tenants[id] = tenant.Info{TenantID: id, Domains: []string{id + ".example.com"}, Status: "active"}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	tm, err := tenant.NewManager(nil)
	if err != nil {
		t.Fatal(err)
	}

	ids, err := NewExtendUsageService(tm, nil).tenantIDsForScan("t1")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ids, []string{"t1"}) {
		t.Fatalf("scan tenants %v; want [t1]", ids)
	}
}
