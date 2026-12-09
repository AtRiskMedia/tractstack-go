package middleware

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/gin-gonic/gin"
)

// originAllowed decides whether a request that carries an Origin header may act for a
// tenant. host is the request's Host header, isDefault says the tenant is "default",
// serverTLS says Go itself serves TLS, and ownHosts are the tenant's own registered
// hosts (ownDomains). A request without an Origin is the caller's case: it is allowed.
//
//	(b) null, unparsable or not http/https: refused;
//	(c) the API's own origin (Go serves the SysOp page itself): allowed;
//	(d) a loopback origin: allowed only when the API is addressed as loopback too;
//	(e) tenant default: allowed when the origin's hostname is the API's hostname;
//	(f) one of the tenant's own hosts, over https (or http when Go serves plain HTTP).
func originAllowed(origin, host string, isDefault, serverTLS bool, ownHosts []string) bool {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	if strings.EqualFold(origin, "http://"+host) || strings.EqualFold(origin, "https://"+host) {
		return true
	}
	originHost := strings.ToLower(u.Hostname())
	hostName := strings.ToLower((&url.URL{Host: host}).Hostname())
	if isLoopback(originHost) {
		return isLoopback(hostName)
	}
	if isDefault && hostName != "" && originHost == hostName {
		return true
	}
	if u.Scheme == "http" && serverTLS {
		return false
	}
	for _, own := range ownHosts {
		if originHost == own {
			return true
		}
	}
	return false
}

func isLoopback(hostname string) bool {
	return hostname == "localhost" || hostname == "127.0.0.1" || hostname == "::1"
}

// ownDomains returns the lower-case hosts a tenant serves its own site on: its
// registered domains without "*" and without an infrastructure parent, a domain that is
// a dot-suffix of another of its domains (the rule ResolveTenantByDomain uses). An entry
// may carry a scheme and port ("http://localhost:4321").
func ownDomains(domains []string) []string {
	hosts := RegisteredHosts(domains)
	var own []string
	for _, h := range hosts {
		parent := false
		for _, other := range hosts {
			if strings.HasSuffix(other, "."+h) {
				parent = true
				break
			}
		}
		if !parent {
			own = append(own, h)
		}
	}
	return own
}

// RegisteredHosts returns the lower-case host of each registered domain entry, skipping
// "*" and entries without a host. An entry may carry a scheme and port.
func RegisteredHosts(domains []string) []string {
	var hosts []string
	for _, d := range domains {
		if host := domainHost(d); host != "" {
			hosts = append(hosts, host)
		}
	}
	return hosts
}

// domainHost is the lower-case host of a registered domain entry, or "" for "*" and
// entries without a host.
func domainHost(entry string) string {
	entry = strings.TrimSpace(entry)
	if entry == "" || entry == "*" {
		return ""
	}
	if !strings.Contains(entry, "://") {
		entry = "https://" + entry
	}
	u, err := url.Parse(entry)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// TenantOriginMiddleware refuses a request whose Origin is not one of the resolved
// tenant's (originAllowed). It runs on the api group after TenantMiddleware, for every
// method: a cross-origin credentialed GET can read admin data.
func TenantOriginMiddleware(logger *logging.ChanneledLogger) gin.HandlerFunc {
	return func(c *gin.Context) {
		origin := c.GetHeader("Origin")
		if origin == "" {
			c.Next()
			return
		}
		tenantCtx, exists := GetTenantContext(c)
		if !exists {
			c.JSON(http.StatusForbidden, gin.H{"error": "tenant context required"})
			c.Abort()
			return
		}
		if !originAllowed(origin, c.Request.Host, tenantCtx.TenantID == "default", c.Request.TLS != nil, ownDomains(tenantCtx.Domains)) {
			logger.System().Warn("Origin refused", "path", c.Request.URL.Path, "tenantId", tenantCtx.TenantID, "origin", origin)
			c.JSON(http.StatusForbidden, gin.H{"error": "origin not allowed for tenant"})
			c.Abort()
			return
		}
		c.Next()
	}
}
