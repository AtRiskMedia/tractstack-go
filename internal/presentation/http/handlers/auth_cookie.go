package handlers

import (
	"net/http"
	"sort"
	"strings"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
	"golang.org/x/net/publicsuffix"
)

// authCookieMaxAge is a session's lifetime in seconds; the token's exp is the same 24 h.
const authCookieMaxAge = 86400

// authCookieName is the session cookie of one tenant and role: admin_auth_<tenant> or
// editor_auth_<tenant>. Tenants on one node share a cookie domain, so each needs its own
// name. (The token's type claim is unchanged: it is not a cookie name.)
func authCookieName(tenantID, role string) string {
	if role == "editor" {
		return "editor_auth_" + tenantID
	}
	return "admin_auth_" + tenantID
}

// authCookieDomain is the cookie's Domain attribute. Single-tenant installs set none: the
// cookie is host-only on the site's host, which is also Go's host (cookies ignore
// ports). On a multi-tenant node the site (<id>.<fqdn>) and the API (<fqdn>) are
// different hosts, so the cookie names the tenant's infrastructure parent (a registered
// domain that is a dot-suffix of another of its domains; the shortest if several), or
// none when the tenant has no parent or the parent is a public suffix, which browsers
// refuse as a Domain.
func authCookieDomain(tenantCtx *tenant.Context) string {
	if !config.EnableMultiTenant {
		return ""
	}
	hosts := middleware.RegisteredHosts(tenantCtx.Domains)
	parent := ""
	for _, h := range hosts {
		for _, other := range hosts {
			if strings.HasSuffix(other, "."+h) {
				if parent == "" || len(h) < len(parent) {
					parent = h
				}
				break
			}
		}
	}
	if parent == "" {
		return ""
	}
	if suffix, _ := publicsuffix.PublicSuffix(parent); suffix == parent {
		return ""
	}
	return parent
}

func cookieSecure(c *gin.Context) bool {
	return c.Request.TLS != nil
}

// setAuthCookie writes the session cookie for a role: HttpOnly, SameSite=Lax, Path=/,
// 24 h, Secure when Go serves TLS.
func setAuthCookie(c *gin.Context, tenantCtx *tenant.Context, role, token string) {
	c.SetCookieData(authCookie(c, tenantCtx, authCookieName(tenantCtx.TenantID, role), token, authCookieMaxAge))
}

// clearAuthCookies expires both of the tenant's session cookies, with the same Domain
// they were written with.
func clearAuthCookies(c *gin.Context, tenantCtx *tenant.Context) {
	for _, role := range []string{"admin", "editor"} {
		c.SetCookieData(authCookie(c, tenantCtx, authCookieName(tenantCtx.TenantID, role), "", -1))
	}
}

func authCookie(c *gin.Context, tenantCtx *tenant.Context, name, value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		Domain:   authCookieDomain(tenantCtx),
		MaxAge:   maxAge,
		Secure:   cookieSecure(c),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}
}

// authCookieToken returns the tenant's session cookie and its role, the admin cookie
// first. Another tenant's cookies are never read.
func authCookieToken(c *gin.Context, tenantID string) (token, role string) {
	for _, r := range []string{"admin", "editor"} {
		if value, err := c.Cookie(authCookieName(tenantID, r)); err == nil && value != "" {
			return value, r
		}
	}
	return "", ""
}

// extractAuthToken returns the Authorization bearer token, else the tenant's session
// cookie.
func extractAuthToken(c *gin.Context, tenantID string) string {
	authHeader := c.GetHeader("Authorization")
	if authHeader != "" {
		return strings.TrimPrefix(authHeader, "Bearer ")
	}
	token, _ := authCookieToken(c, tenantID)
	return token
}

func setPrincipal(c *gin.Context, p *services.AdminPrincipal) {
	c.Set("principal", p)
}

func getPrincipal(c *gin.Context) *services.AdminPrincipal {
	v, ok := c.Get("principal")
	if !ok {
		return nil
	}
	p, _ := v.(*services.AdminPrincipal)
	return p
}

func resolvePrincipal(h *AuthHandlers, c *gin.Context, tenantCtx *tenant.Context, roles []string) (*services.AdminPrincipal, bool) {
	token := extractAuthToken(c, tenantCtx.TenantID)
	return h.authService.ValidateTokenWithRolesPrincipal(token, tenantCtx, roles)
}

// mustChangeAllowed lists the routes a principal who must change their password may
// call: exactly what the StoryKeep account page calls (the frontend gate's allowed page).
var mustChangeAllowed = map[string]bool{
	"GET /api/v1/auth/me":           true,
	"PUT /api/v1/auth/me":           true,
	"DELETE /api/v1/auth/me":        true,
	"POST /api/v1/auth/password":    true,
	"GET /api/v1/config/brand/full": true,
}

// MustChangeAllowedRoutes lists the allowed routes ("METHOD /full/path"), sorted, so the
// routes package can check each one is registered.
func MustChangeAllowedRoutes() []string {
	routes := make([]string, 0, len(mustChangeAllowed))
	for route := range mustChangeAllowed {
		routes = append(routes, route)
	}
	sort.Strings(routes)
	return routes
}

// mustChangeBlocked answers 403 and aborts when the principal must change their
// password and the route is not on mustChangeAllowed. The flag comes from the account
// row (the principal), not from the token's mcp claim.
func mustChangeBlocked(c *gin.Context, p *services.AdminPrincipal) bool {
	if p == nil || !p.MustChangePassword || mustChangeAllowed[c.Request.Method+" "+c.FullPath()] {
		return false
	}
	c.JSON(http.StatusForbidden, gin.H{"error": "Password change required", "mustChangePassword": true})
	c.Abort()
	return true
}
