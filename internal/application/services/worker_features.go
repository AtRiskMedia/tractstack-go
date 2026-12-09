package services

import (
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// tenantFeatureEnabled reports whether a feature is in use for a tenant. It reads the
// tenant's published config from its cached context, so a worker asks it before any
// database query or vendor call: a tenant whose feature is off costs neither. A
// context that cannot be had counts as off.
func tenantFeatureEnabled(manager *tenant.Manager, tenantID string, feature tenant.Feature, logger *logging.ChanneledLogger) bool {
	tenantCtx, err := manager.NewContextFromID(tenantID)
	if err != nil {
		logger.System().Error("Failed to get tenant context for a feature check", "tenantId", tenantID, "feature", feature, "error", err)
		return false
	}
	return tenant.FeatureEnabled(tenantCtx.Config, feature)
}
