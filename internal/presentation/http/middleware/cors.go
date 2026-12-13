package middleware

import (
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
)

// CORSMiddleware answers preflights and refuses foreign origins. It is the coarse form
// of the tenant origin rule (originAllowed): a preflight carries no tenant, so an origin
// passes when it could belong to some tenant, as "default" (same hostname as the API) or
// as any tenant's own registered host. TenantOriginMiddleware then checks the tenant.
func CORSMiddleware(tenantManager *tenant.Manager) gin.HandlerFunc {
	config := cors.Config{
		AllowOriginWithContextFunc: func(c *gin.Context, origin string) bool {
			var hosts []string
			for _, info := range tenantManager.GetDetector().GetRegistry().Tenants {
				hosts = append(hosts, ownDomains(info.Domains)...)
			}
			return originAllowed(origin, c.Request.Host, true, c.Request.TLS != nil, hosts)
		},
		AllowMethods: []string{
			"GET", "POST", "PUT", "DELETE", "OPTIONS",
		},
		AllowHeaders: []string{
			"Origin", "Content-Type", "Accept", "Authorization",
			"X-Hydration-Token",
			"X-Tenant-ID", "X-Requested-With", "X-TractStack-Session-ID", "X-StoryFragment-ID",
			"hx-current-url", "hx-request", "hx-target", "hx-trigger", "hx-boosted",
			// htmx 4 sends these two with every request
			"hx-source", "hx-request-type",
			"Cache-Control",
			"If-None-Match",
			"hx-trigger-name",
			"hx-active-element",
			"hx-active-element-name",
			"hx-active-element-value",
		},
		AllowCredentials: true,
		ExposeHeaders: []string{
			"Content-Type", "Cache-Control", "Connection", "ETag",
		},
	}

	return cors.New(config)
}
