package services

import (
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// A changed account leaves no entry behind in the cache.
func TestInvalidatedAdminPrincipalLeavesNoEntry(t *testing.T) {
	tenantCtx := &tenant.Context{TenantID: "default", CacheManager: manager.NewManager(nil)}
	tenantCtx.CacheManager.SetGenericWithTTL("default", "admin_principal:1", "admin", time.Hour)
	(&AuthService{}).InvalidateAdminPrincipalCache(tenantCtx, "1")
	if _, ok := tenantCtx.CacheManager.GetGeneric("default", "admin_principal:1"); ok {
		t.Error("the account is still cached")
	}
	time.Sleep(time.Millisecond)
	if n := tenantCtx.CacheManager.PurgeExpiredGeneric("default"); n != 0 {
		t.Errorf("%d expired entries left behind", n)
	}
}
