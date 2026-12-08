// Package middleware provides HTTP middleware for the presentation layer.
package middleware

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/gin-gonic/gin"
)

// GetTenantContext retrieves the tenant context from gin context.
func GetTenantContext(c *gin.Context) (*tenant.Context, bool) {
	tenantCtx, exists := c.Get("tenant")
	if !exists {
		return nil, false
	}

	ctx, ok := tenantCtx.(*tenant.Context)
	return ctx, ok
}

func isBotUserAgent(ua string) bool {
	if ua == "" {
		return true
	}
	uaLower := strings.ToLower(ua)
	botKeywords := []string{
		"bot", "crawler", "spider", "ping", "scanner", "curl", "wget",
		"httpclient", "python-requests", "go-http-client", "nmap", "zgrab",
	}
	for _, kw := range botKeywords {
		if strings.Contains(uaLower, kw) {
			return true
		}
	}
	return false
}

// TenantMiddleware creates middleware that extracts tenant information and creates a full tenant context.
func TenantMiddleware(tenantManager *tenant.Manager) gin.HandlerFunc {
	logger := tenantManager.GetLogger()

	return func(c *gin.Context) {
		start := time.Now()

		// 1. Explicit Identity
		tenantID := c.GetHeader("X-Tenant-ID")
		if tenantID == "" {
			tenantID = c.Query("tenantId")
		}

		// 2. Implicit Identity via Domain Resolution
		if tenantID == "" {
			host := c.Request.Host
			if strings.Contains(host, ":") {
				host = strings.Split(host, ":")[0]
			}

			if resolvedTenant, err := tenantManager.GetDetector().ResolveTenantByDomain(host); err == nil && resolvedTenant != "" {
				tenantID = resolvedTenant
			}
		}

		if tenantID == "" {
			// 3. Stateful Verification & Bot Silencing
			hasState := false
			if _, err := c.Cookie("tractstack_session_id"); err == nil {
				hasState = true
			}

			if !hasState && isBotUserAgent(c.Request.UserAgent()) {
				c.AbortWithStatus(http.StatusForbidden)
				return
			}

			errMsg := "X-Tenant-ID header or registered domain is required"
			logger.Tenant().Warn(errMsg, "path", c.Request.URL.Path, "host", c.Request.Host)
			c.JSON(http.StatusBadRequest, gin.H{"error": errMsg})
			c.Abort()
			return
		}

		tenantCtx, err := tenantManager.GetContext(c)
		if err != nil {
			// A tenant that failed its boot steps waits for its next retry: 503 with
			// Retry-After, and no error detail in the response.
			var unavailable *tenant.UnavailableError
			if errors.As(err, &unavailable) {
				retryAfter := max(1, int(math.Ceil(time.Until(unavailable.RetryAt).Seconds())))
				logger.Tenant().Warn("Tenant unavailable", "tenantId", tenantID, "retryAfterSeconds", retryAfter)
				c.Header("Retry-After", strconv.Itoa(retryAfter))
				c.JSON(http.StatusServiceUnavailable, gin.H{"error": "tenant unavailable"})
				c.Abort()
				return
			}

			if tenantID == "default" {
				detector := tenantManager.GetDetector()
				if detector.GetTenantStatus("default") == "inactive" {
					brandConfig, _ := tenant.LoadBrandConfig("default")

					safeConfig := &tenant.Config{
						TenantID:    "default",
						Status:      "inactive",
						BrandConfig: brandConfig,
					}

					safeCtx := &tenant.Context{
						TenantID: "default",
						Status:   "inactive",
						Config:   safeConfig,
						Logger:   logger,
					}

					c.Set("tenant", safeCtx)
					c.Set("setupNeeded", true)
					c.Set("tenantId", "default")
					c.Next()
					return
				}
			}

			errMsg := fmt.Sprintf("tenant '%s' not found or failed to initialize", tenantID)
			logger.Tenant().Error(errMsg, "error", err, "tenantId", tenantID)
			c.JSON(http.StatusNotFound, gin.H{"error": "tenant not found"})
			c.Abort()
			return
		}

		// Hybrid Restoration: a session missing from memory is restored from the
		// fingerprint cookie, but only when the cookie is the fingerprint id signed for
		// this tenant. An unsigned or tampered value is ignored: no query, nothing set.
		cookieSessionID, _ := c.Cookie("tractstack_session_id")
		cookieFingerprint, _ := c.Cookie("tractstack_fingerprint")

		if cookieFingerprint != "" && cookieSessionID != "" {
			if _, sessionExists := tenantCtx.CacheManager.GetSession(tenantCtx.TenantID, cookieSessionID); !sessionExists {
				// A failed lookup is logged there; the request goes on without a session.
				_, _ = services.RestoreVisitorSession(tenantCtx, logger, cookieSessionID, cookieFingerprint)
			}
		}

		logger.Tenant().Debug("Tenant context resolved successfully",
			"tenantId", tenantCtx.TenantID,
			"duration", time.Since(start),
			"database", tenantCtx.GetDatabaseInfo(),
		)

		c.Set("tenant", tenantCtx)

		c.Next()
	}
}
