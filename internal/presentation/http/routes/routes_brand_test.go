package routes

import (
	"encoding/json"
	"net/http"
	"testing"
)

// The full brand config needs a session; the public subset stays public. Both are
// wired through registerTenantRoutes with the real AuthMiddleware.
func TestBrandFullRouteNeedsSession(t *testing.T) {
	site := newRoutesTestSite(t, allConnectedEnv())

	if recorder := site.request("GET /api/v1/config/brand/full", true); recorder.Code != http.StatusUnauthorized {
		t.Errorf("signed out GET /config/brand/full = %d %s, want 401", recorder.Code, recorder.Body.String())
	}
	recorder := site.request("GET /api/v1/config/brand", true)
	if recorder.Code != http.StatusOK {
		t.Fatalf("signed out GET /config/brand = %d %s, want 200", recorder.Code, recorder.Body.String())
	}
	var public map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &public); err != nil {
		t.Fatal(err)
	}
	if _, ok := public["ADMIN_EMAIL"]; ok {
		t.Error("public GET /config/brand carries ADMIN_EMAIL")
	}

	recorder = site.request("GET /api/v1/config/brand/full", false)
	if recorder.Code != http.StatusOK {
		t.Fatalf("signed in GET /config/brand/full = %d %s, want 200", recorder.Code, recorder.Body.String())
	}
	var full map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &full); err != nil {
		t.Fatal(err)
	}
	if _, ok := full["ADMIN_EMAIL"]; !ok {
		t.Error("GET /config/brand/full lacks ADMIN_EMAIL")
	}
}
