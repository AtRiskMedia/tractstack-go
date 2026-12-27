package handlers

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

// On the free plan nothing may be asked of the domains but the way back to the address
// the site began at. What gets past that is answered "not here", by a test install.
func TestAFreeSiteHasNoDomainOfItsOwn(t *testing.T) {
	gin.SetMode(gin.TestMode)
	backend, multi, secret := config.BackendPath, config.EnableMultiTenant, config.ProvisioningSecret
	t.Cleanup(func() {
		config.BackendPath, config.EnableMultiTenant, config.ProvisioningSecret = backend, multi, secret
	})
	base := t.TempDir()
	config.BackendPath, config.EnableMultiTenant, config.ProvisioningSecret = filepath.Join(base, "t8k-go-server"), true, "s"
	if err := os.WriteFile(filepath.Join(base, "site.env"), []byte("T8K_DOMAIN=install.example\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	logger := testsupport.QuietLogger(t)
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(529) }))
	defer host.Close()
	llm := services.NewLLMService(logger)
	llm.PointAtHost(host.URL)
	handlers := NewDomainsHandlers(services.NewDomainsService(logger), services.NewHostedService(llm, services.NewConfigService(logger), nil, logger), logger)
	ask := func(plan, body string) int {
		router := gin.New()
		router.Use(func(c *gin.Context) {
			c.Set("tenant", &tenant.Context{TenantID: "bikes", Config: &tenant.Config{TenantID: "bikes", HostedPlan: plan}})
		})
		router.POST("/domains/jobs", handlers.PostJob)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/domains/jobs", strings.NewReader(body)))
		return rec.Code
	}
	for _, tc := range []struct {
		name, plan, body string
		refused          bool
	}{
		{"a redirect domain", "free", `{"action":"redirects","names":["bikes.example"]}`, true},
		{"a domain of its own", "free", `{"action":"promote","names":["bikes.example"]}`, true},
		{"another site's address", "free", `{"action":"promote","names":["other.install.example"]}`, true},
		{"back, and one more", "free", `{"action":"promote","names":["bikes.install.example","x.example"]}`, true},
		{"back to its first address", "free", `{"action":"promote","names":["bikes.install.example"]}`, false},
		{"a Starter", "starter", `{"action":"promote","names":["bikes.example"]}`, false},
		{"a site that is not hosted", "", `{"action":"promote","names":["bikes.example"]}`, false},
	} {
		if got := ask(tc.plan, tc.body); (got == http.StatusForbidden) != tc.refused {
			t.Errorf("%s: %d", tc.name, got)
		}
	}
}
