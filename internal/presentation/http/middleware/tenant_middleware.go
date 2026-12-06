// Package middleware provides HTTP middleware for the presentation layer.
package middleware

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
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

		if cookieFingerprint != "" && cookieSessionID != "" && tenantCtx.Database != nil && tenantCtx.Config != nil {
			cookieFingerprintID, signed := security.VerifyFingerprintToken(tenantCtx.TenantID, cookieFingerprint, tenantCtx.Config.JWTSecret)
			_, sessionExists := tenantCtx.CacheManager.GetSession(tenantCtx.TenantID, cookieSessionID)

			if signed && !sessionExists {
				var dbFingerprintID string
				var dbLeadID sql.NullString
				var latestVisitID string

				query := `
					SELECT f.id, f.lead_id, v.id 
					FROM fingerprints f 
					JOIN visits v ON f.id = v.fingerprint_id 
					WHERE f.id = ? 
					ORDER BY v.created_at DESC 
					LIMIT 1`

				err := tenantCtx.Database.Conn.QueryRowContext(c.Request.Context(), query, cookieFingerprintID).Scan(&dbFingerprintID, &dbLeadID, &latestVisitID)

				if err == nil && dbFingerprintID == cookieFingerprintID {
					// The session comes back with its belief state, as a new session
					// has: without it every belief the visitor sets would be dropped.
					var leadID *string
					if dbLeadID.Valid && dbLeadID.String != "" {
						leadID = &dbLeadID.String
					}
					services.CacheVisitorSession(tenantCtx, logger, cookieSessionID, cookieFingerprintID, latestVisitID, leadID)

					logger.Tenant().Info("Restored session from fingerprint cookie",
						"sessionId", cookieSessionID,
						"fingerprintId", cookieFingerprintID,
						"visitId", latestVisitID,
						"tenantId", tenantCtx.TenantID)
				}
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
