package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/handlers"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

// The public page-read routes note who is asking and never refuse: a request with a
// valid admin or editor token is known as that account, and any other request (no
// token, a forged one, a token for an account that does not exist) goes through as a
// visitor.
func TestOptionalPrincipalMiddleware(t *testing.T) {
	previous := config.EnableMultiTenant
	config.EnableMultiTenant = false
	t.Cleanup(func() { config.EnableMultiTenant = previous })

	site := newRoutesTestSite(t, allConnectedEnv())
	insertAdmin(t, site.admins, "an-editor", "editor", false)

	loggerConfig := logging.DefaultLoggerConfig()
	loggerConfig.OutputToFile = false
	loggerConfig.OutputToConsole = false
	logger, err := logging.NewChanneledLogger(loggerConfig)
	if err != nil {
		t.Fatal(err)
	}
	configService := services.NewConfigService(logger)
	authHandlers := handlers.NewAuthHandlers(services.NewAuthService(logger, nil, configService), logger)

	router := gin.New()
	router.GET("/page", func(c *gin.Context) {
		cfg, err := tenant.LoadTenantConfig("default", nil)
		if err != nil {
			t.Fatalf("load tenant config: %v", err)
		}
		c.Set("tenant", &tenant.Context{TenantID: "default", Config: cfg, Database: &tenant.Database{Conn: site.admins}})
	}, authHandlers.OptionalPrincipalMiddleware(), func(c *gin.Context) {
		if _, known := c.Get("principal"); known {
			c.String(http.StatusOK, "editor of the site")
			return
		}
		c.String(http.StatusOK, "visitor")
	})

	for name, test := range map[string]struct {
		token string
		want  string
	}{
		"no token":           {"", "visitor"},
		"the main admin":     {site.token, "editor of the site"},
		"an editor":          {signAdminToken(t, routesTestJWTSecret, "default", "an-editor", "editor", false), "editor of the site"},
		"a forged token":     {signAdminToken(t, "another-secret-that-is-32-bytes-long!!", "default", "main-admin", "admin", true), "visitor"},
		"an unknown account": {signAdminToken(t, routesTestJWTSecret, "default", "nobody", "admin", false), "visitor"},
		"another tenant":     {signAdminToken(t, routesTestJWTSecret, "other", "main-admin", "admin", true), "visitor"},
		"not a token":        {"garbage", "visitor"},
	} {
		request := httptest.NewRequest(http.MethodGet, "/page", nil)
		if test.token != "" {
			request.Header.Set("Authorization", "Bearer "+test.token)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, request)
		if w.Code != http.StatusOK || w.Body.String() != test.want {
			t.Errorf("%s: %d %q, want 200 %q", name, w.Code, w.Body.String(), test.want)
		}
	}

	// The five page-read routes that answer with a page run it; the visitor's page
	// payload and the id list do not need it.
	registered := map[string]int{}
	for _, info := range site.router.Routes() {
		registered[info.Method+" "+info.Path]++
	}
	for _, route := range []string{
		"GET /api/v1/nodes/storyfragments/slug/:slug/full-payload",
		"POST /api/v1/nodes/storyfragments",
		"GET /api/v1/nodes/storyfragments/:id",
		"GET /api/v1/nodes/storyfragments/slug/:slug",
		"GET /api/v1/nodes/storyfragments/home",
	} {
		if registered[route] != 1 {
			t.Errorf("%s is registered %d times, want once", route, registered[route])
		}
	}
}
