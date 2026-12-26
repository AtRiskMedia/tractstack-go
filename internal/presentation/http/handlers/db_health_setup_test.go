package handlers

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

// The first-run form asks for a setup code only where the installer made one.
func TestHealthSaysWhetherASetupCodeIsNeeded(t *testing.T) {
	gin.SetMode(gin.TestMode)
	code, secret := config.SetupCode, config.ProvisioningSecret
	t.Cleanup(func() { config.SetupCode, config.ProvisioningSecret = code, secret })
	router := gin.New()
	router.GET("/health", func(c *gin.Context) {
		c.Set("tenant", &tenant.Context{TenantID: "default", Status: "inactive"})
	}, (&DatabaseHandlers{}).GetGeneralHealth)
	for _, tc := range []struct {
		code, secret string
		want         bool
	}{{"", "", false}, {"abc", "", true}, {"abc", "hub", false}} {
		config.SetupCode, config.ProvisioningSecret = tc.code, tc.secret
		var answer map[string]any
		if err := json.Unmarshal(serve(router, http.MethodGet, "/health", "").Body.Bytes(), &answer); err != nil {
			t.Fatal(err)
		}
		if answer["needsSetup"] != true || answer["setupCodeNeeded"] != tc.want {
			t.Errorf("code %q, secret %q: %v, want setupCodeNeeded %v", tc.code, tc.secret, answer, tc.want)
		}
	}
}
