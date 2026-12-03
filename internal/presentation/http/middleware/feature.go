package middleware

import (
	"fmt"
	"net/http"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/gin-gonic/gin"
)

// featureEnabled reports whether a feature is in use for the tenant of a request. It
// answers the request itself when the tenant middleware did not run.
func featureEnabled(c *gin.Context, feature tenant.Feature) (enabled bool, answered bool) {
	tenantCtx, exists := GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		c.Abort()
		return false, true
	}
	return tenant.FeatureEnabled(tenantCtx.Config, feature), false
}

// RequireFeature refuses a request with 403 unless the feature is in use for the tenant:
// its switch is on and every module it needs is connected.
func RequireFeature(feature tenant.Feature) gin.HandlerFunc {
	return func(c *gin.Context) {
		enabled, answered := featureEnabled(c, feature)
		if answered {
			return
		}
		if !enabled {
			c.JSON(http.StatusForbidden, gin.H{
				"error":   fmt.Sprintf("%s is not enabled for this site", feature),
				"feature": feature,
			})
			c.Abort()
			return
		}
		c.Next()
	}
}

// RequireFeatureWebhook is RequireFeature for a vendor's webhook. The vendor reads only
// the status, so the refusal is the bare status that vendor takes as "not for me"
// without retrying or dropping the subscription.
func RequireFeatureWebhook(feature tenant.Feature, refusal int) gin.HandlerFunc {
	return func(c *gin.Context) {
		enabled, answered := featureEnabled(c, feature)
		if answered {
			return
		}
		if !enabled {
			c.AbortWithStatus(refusal)
			return
		}
		c.Next()
	}
}
