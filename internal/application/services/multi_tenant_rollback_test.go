//go:build !fts5

package services

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// Without FTS5 the schema step fails after activation opened the tenant's pool, so the
// rollback must close that pool: a retry would otherwise reuse a handle to the deleted
// database file (plan 18 step 7's trap).
func TestFailedActivationEvictsPool(t *testing.T) {
	svc := newInitTestService(t, true, testProvisioningSecret, sharedNodeRegistry)
	useRepoRoot(t)

	err := svc.InitializeTenant(newTenantRequest("alpha"), testProvisioningSecret)
	var refusal *SetupRefusal
	if err == nil || errors.As(err, &refusal) {
		t.Fatalf("want a failed activation, got %v", err)
	}
	assertNothingWritten(t, "alpha")
	databasePath := filepath.Join(pkgconfig.BackendPath, "db", "alpha")
	for key := range tenant.GetPoolStats() {
		if strings.Contains(key, databasePath) {
			t.Fatalf("pool %s kept after the rollback", key)
		}
	}
}
