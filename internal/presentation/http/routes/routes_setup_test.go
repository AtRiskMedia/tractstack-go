package routes

import (
	"net/http"
	"testing"
)

// The suitcase and setup-complete routes need the tenant's signed-in admin: signed out,
// both answer 401 and reach no handler (the harness's setup handlers have no service,
// so a reached complete handler would panic and answer 599).
func TestSetupSuitcaseAndCompleteNeedAdmin(t *testing.T) {
	site := newRoutesTestSite(t, map[string]any{"JWT_SECRET": routesTestJWTSecret})

	for _, route := range []string{"GET /api/v1/setup/suitcase", "POST /api/v1/setup/complete"} {
		if recorder := site.request(route, true); recorder.Code != http.StatusUnauthorized {
			t.Fatalf("%s signed out: status %d, want 401", route, recorder.Code)
		}
	}

	// The main admin reaches the suitcase handler: no stored token, no suitcase.
	if recorder := site.request("GET /api/v1/setup/suitcase", false); recorder.Code != http.StatusNotFound {
		t.Fatalf("main admin: status %d, want the handler's 404", recorder.Code)
	}
}
