package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/gin-gonic/gin"
)

// mustChangeRouter registers routes behind a stub that sets the principal, then the gate,
// the way the auth middlewares call it.
func mustChangeRouter(p *services.AdminPrincipal, routes ...string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	gate := func(c *gin.Context) {
		if mustChangeBlocked(c, p) {
			return
		}
		c.Next()
	}
	for _, route := range routes {
		method, path := splitRoute(route)
		router.Handle(method, path, gate, func(c *gin.Context) { c.Status(http.StatusOK) })
	}
	return router
}

func splitRoute(route string) (string, string) {
	method, path, _ := strings.Cut(route, " ")
	return method, path
}

func serveRoute(router *gin.Engine, method, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w
}

func TestMustChangeGateBlocksOtherRoutes(t *testing.T) {
	routes := []string{"GET /api/v1/config/advanced", "POST /api/v1/admins", "PUT /api/v1/config/brand", "GET /api/v1/admins/:id"}
	router := mustChangeRouter(&services.AdminPrincipal{Sub: "e1", Role: "editor", MustChangePassword: true}, routes...)
	for _, path := range [][2]string{{"GET", "/api/v1/config/advanced"}, {"POST", "/api/v1/admins"}, {"PUT", "/api/v1/config/brand"}, {"GET", "/api/v1/admins/x"}} {
		w := serveRoute(router, path[0], path[1])
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if w.Code != http.StatusForbidden || body["error"] != "Password change required" || body["mustChangePassword"] != true {
			t.Errorf("%s %s: %d %s; want 403 Password change required", path[0], path[1], w.Code, w.Body.String())
		}
	}
	// Without the flag nothing is blocked.
	open := mustChangeRouter(&services.AdminPrincipal{Sub: "e1", Role: "editor"}, routes...)
	if w := serveRoute(open, "GET", "/api/v1/config/advanced"); w.Code != http.StatusOK {
		t.Fatalf("no flag: %d, want 200", w.Code)
	}
}

func TestMustChangeGateAllowsAccountRoutes(t *testing.T) {
	routes := MustChangeAllowedRoutes()
	router := mustChangeRouter(&services.AdminPrincipal{Sub: "e1", Role: "editor", MustChangePassword: true}, routes...)
	for _, route := range routes {
		method, path := splitRoute(route)
		if w := serveRoute(router, method, path); w.Code != http.StatusOK {
			t.Errorf("%s: %d, want 200", route, w.Code)
		}
	}
	if len(routes) != 5 {
		t.Fatalf("allow-list %q, want the five account-page routes", routes)
	}
}
