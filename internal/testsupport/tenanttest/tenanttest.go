// Package tenanttest builds a tenant context over a test database. It imports the tenant
// package, so the tests of tenant itself and of the packages tenant imports cannot use it.
package tenanttest

import (
	"database/sql"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
)

// Context is a tenant context over db with a cache manager of its own and a quiet logger.
func Context(t testing.TB, tenantID string, db *sql.DB) *tenant.Context {
	t.Helper()
	logger := testsupport.QuietLogger(t)
	cm := manager.NewManager(logger)
	cm.InitializeTenant(tenantID)
	return &tenant.Context{
		TenantID:     tenantID,
		Config:       &tenant.Config{TenantID: tenantID},
		Database:     &tenant.Database{Conn: db, TenantID: tenantID},
		CacheManager: cm,
		Logger:       logger,
	}
}
