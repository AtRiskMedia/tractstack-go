package routes

import (
	"net/http"
	"testing"
)

// The draft a hosted site was ordered with is for the tenant's signed-in main admin.
func TestSetupSuitcaseNeedsAdmin(t *testing.T) {
	site := newRoutesTestSite(t, map[string]any{"JWT_SECRET": routesTestJWTSecret})
	const route = "POST /api/v1/setup/suitcase"
	if recorder := site.request(route, true); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("signed out: status %d, want 401", recorder.Code)
	}
	// The main admin reaches the handler: no stored token, no draft.
	if recorder := site.request(route, false); recorder.Code != http.StatusNotFound {
		t.Fatalf("main admin: status %d, want the handler's 404", recorder.Code)
	}
}
