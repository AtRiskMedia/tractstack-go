package services

import (
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// tenantFeatureEnabled reports whether a feature is in use for a tenant. It reads the
// tenant's config file and nothing else, so a worker asks it before building a tenant
// context: a tenant whose feature is off costs no database call. A config that cannot
// be read counts as off.
func tenantFeatureEnabled(tenantID string, feature tenant.Feature, logger *logging.ChanneledLogger) bool {
	tenantConfig, err := tenant.LoadTenantConfig(tenantID, logger)
	if err != nil {
		logger.System().Error("Failed to load tenant config for a feature check", "tenantId", tenantID, "feature", feature, "error", err)
		return false
	}
	return tenant.FeatureEnabled(tenantConfig, feature)
}
