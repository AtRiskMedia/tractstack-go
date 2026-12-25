package routes

import (
	"net/http"
	"strings"
	"testing"
)

// The domains routes lead to root ordering a certificate and changing nginx. Only a
// tenant's main admin passes, and acts on their own tenant: the default tenant's on the
// site, and on a multi-tenant server another tenant's on that tenant. Everyone else is
// refused on every route.
func TestDomainsRoutesAreAMainAdmins(t *testing.T) {
	routes := []struct{ method, path string }{
		{http.MethodGet, "/api/v1/domains"},
		{http.MethodPost, "/api/v1/domains/lookup"},
		{http.MethodPost, "/api/v1/domains/jobs"},
		{http.MethodGet, "/api/v1/domains/jobs/01JFA8ZK3Q9XW2R5T7V6B4N1M0"},
		{http.MethodDelete, "/api/v1/domains/wanted"},
	}
	for _, multiTenant := range []bool{false, true} {
		tenants := []string{"default"}
		if multiTenant {
			tenants = append(tenants, "t2")
		}
		site := newSysOpTestSite(t, multiTenant, tenants...)
		refused := []struct{ name, tenantID, account string }{
			{"an editor", "default", "editor"},
			{"an admin who is not main", "default", "admin"},
		}
		if multiTenant {
			refused = append(refused,
				struct{ name, tenantID, account string }{"another tenant's admin who is not main", "t2", "admin"},
				struct{ name, tenantID, account string }{"another tenant's editor", "t2", "editor"})
		}
		for _, route := range routes {
			if w := site.request(route.method, route.path, "default", ""); w.Code != http.StatusUnauthorized && w.Code != http.StatusForbidden {
				t.Errorf("multi=%v %s %s signed out: status %d", multiTenant, route.method, route.path, w.Code)
			}
			for _, who := range refused {
				w := site.request(route.method, route.path, who.tenantID, site.token(who.tenantID, who.account))
				if w.Code != http.StatusForbidden {
					t.Errorf("multi=%v %s %s as %s: status %d, body %q; want 403", multiTenant, route.method, route.path, who.name, w.Code, w.Body.String())
				}
			}
			// The main admin of default passes the guard. This test's server is not a
			// production install, where no job could run: there the routes answer "not found".
			w := site.request(route.method, route.path, "default", site.token("default", "main"))
			if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "domains unavailable") {
				t.Errorf("multi=%v %s %s as the main admin of default: status %d, body %q; want the service's 404", multiTenant, route.method, route.path, w.Code, w.Body.String())
			}
			// So does the main admin of another tenant, for that tenant.
			if multiTenant {
				w := site.request(route.method, route.path, "t2", site.token("t2", "main"))
				if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "domains unavailable") {
					t.Errorf("%s %s as the main admin of t2: status %d, body %q; want the service's 404", route.method, route.path, w.Code, w.Body.String())
				}
				// A token of one tenant is no key to another's.
				if w := site.request(route.method, route.path, "default", site.token("t2", "main")); w.Code != http.StatusUnauthorized && w.Code != http.StatusForbidden {
					t.Errorf("%s %s on default with t2's token: status %d", route.method, route.path, w.Code)
				}
			}
		}
	}
}
