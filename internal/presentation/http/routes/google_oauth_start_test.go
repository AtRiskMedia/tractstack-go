package routes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/container"
	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
)

// Connect YouTube's start records the privacy acceptance, so it must not be a GET: an
// image tag or link on a same-site page would otherwise record it for a signed-in admin.
func TestGoogleOAuthStartIsPostOnly(t *testing.T) {
	site := newRoutesTestSiteWith(t, allConnectedEnv(), func(c *container.Container) {
		c.GoogleOAuthService = services.NewGoogleOAuthService(c.Logger)
	})
	site.set(map[string]any{"YOUTUBE_PRIVACY_ACCEPTED": false})
	const target = "/api/v1/google/oauth/start?purpose=youtube&privacyAccepted=true"

	send := func(method string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, target, nil)
		request.Header.Set("Authorization", "Bearer "+site.token)
		recorder := httptest.NewRecorder()
		site.router.ServeHTTP(recorder, request)
		return recorder
	}

	if got := send(http.MethodGet); got.Code != http.StatusNotFound {
		t.Fatalf("GET: status %d, want 404 (no GET route)", got.Code)
	}
	if accepted, _ := site.env()["YOUTUBE_PRIVACY_ACCEPTED"].(bool); accepted {
		t.Fatal("GET recorded the privacy acceptance")
	}

	got := send(http.MethodPost)
	if got.Code != http.StatusOK {
		t.Fatalf("POST: status %d (%s), want 200", got.Code, got.Body.String())
	}
	var body struct {
		Authorization string `json:"authorization"`
	}
	if err := json.Unmarshal(got.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if u, err := url.Parse(body.Authorization); err != nil || u.Host != "accounts.google.com" {
		t.Fatalf("POST: authorization %q, want an accounts.google.com URL", body.Authorization)
	}
	if accepted, _ := site.env()["YOUTUBE_PRIVACY_ACCEPTED"].(bool); !accepted {
		t.Fatal("POST did not record the privacy acceptance in env.json")
	}
}
