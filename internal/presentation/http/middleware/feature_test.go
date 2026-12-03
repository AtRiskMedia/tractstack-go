package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/gin-gonic/gin"
)

// serveWithFeature sends one request through the given middleware with the tenant
// config set (nil for a request the tenant middleware never saw) and reports the answer
// and whether the handler behind the middleware ran.
func serveWithFeature(t *testing.T, cfg *tenant.Config, gate gin.HandlerFunc) (*httptest.ResponseRecorder, bool) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	reached := false
	router := gin.New()
	router.Use(func(c *gin.Context) {
		if cfg != nil {
			c.Set("tenant", &tenant.Context{TenantID: "default", Config: cfg})
		}
	})
	router.GET("/gated", gate, func(c *gin.Context) {
		reached = true
		c.Status(http.StatusTeapot)
	})

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/gated", nil))
	return recorder, reached
}

func videoConfig(switchOn, connected bool) *tenant.Config {
	cfg := &tenant.Config{TenantID: "default", EnableVideo: switchOn}
	if connected {
		cfg.BunnyLibraryID = "123"
		cfg.BunnyLibraryAPIKey = "library-key"
		cfg.BunnyCDNHostname = "vz-1.b-cdn.net"
	}
	return cfg
}

func TestRequireFeature(t *testing.T) {
	cases := []struct {
		name      string
		cfg       *tenant.Config
		wantReach bool
	}{
		{"switch on and module connected", videoConfig(true, true), true},
		{"switch off", videoConfig(false, true), false},
		{"switch on, module not connected", videoConfig(true, false), false},
		{"nothing set", videoConfig(false, false), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder, reached := serveWithFeature(t, tc.cfg, RequireFeature(tenant.FeatureVideo))
			if reached != tc.wantReach {
				t.Fatalf("handler reached = %v, want %v", reached, tc.wantReach)
			}
			if tc.wantReach {
				if recorder.Code != http.StatusTeapot {
					t.Errorf("status = %d, want the handler's", recorder.Code)
				}
				return
			}
			if recorder.Code != http.StatusForbidden {
				t.Errorf("status = %d, want 403", recorder.Code)
			}
			var body map[string]string
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatalf("body %q: %v", recorder.Body.String(), err)
			}
			if body["error"] != "video is not enabled for this site" || body["feature"] != "video" {
				t.Errorf("body = %v", body)
			}
		})
	}
}

func TestRequireFeatureWebhook(t *testing.T) {
	for _, refusal := range []int{http.StatusOK, http.StatusNoContent, http.StatusForbidden} {
		recorder, reached := serveWithFeature(t, videoConfig(false, true), RequireFeatureWebhook(tenant.FeatureVideo, refusal))
		if reached || recorder.Code != refusal || recorder.Body.Len() != 0 {
			t.Errorf("feature off, refusal %d: reached = %v, status = %d, body = %q", refusal, reached, recorder.Code, recorder.Body.String())
		}
	}

	recorder, reached := serveWithFeature(t, videoConfig(true, true), RequireFeatureWebhook(tenant.FeatureVideo, http.StatusOK))
	if !reached || recorder.Code != http.StatusTeapot {
		t.Errorf("feature on: reached = %v, status = %d", reached, recorder.Code)
	}
}

// Without a tenant context neither middleware lets the request through.
func TestRequireFeatureWithoutTenantContext(t *testing.T) {
	for name, gate := range map[string]gin.HandlerFunc{
		"RequireFeature":        RequireFeature(tenant.FeatureVideo),
		"RequireFeatureWebhook": RequireFeatureWebhook(tenant.FeatureVideo, http.StatusOK),
	} {
		recorder, reached := serveWithFeature(t, nil, gate)
		if reached || recorder.Code != http.StatusInternalServerError {
			t.Errorf("%s: reached = %v, status = %d, want 500", name, reached, recorder.Code)
		}
	}
}
