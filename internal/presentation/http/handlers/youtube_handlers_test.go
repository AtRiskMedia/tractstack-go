package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

// youtubeTestSite is a tenant with channel UC1 connected, served by the real YouTube and
// Google handlers with contexts from a real tenant manager: as on a running site, a
// request keeps the config it started with while a save publishes a new one.
type youtubeTestSite struct {
	t      *testing.T
	router *gin.Engine
	oauth  *services.GoogleOAuthService
	// channelID is the channel Google's stand-in says was signed in to.
	channelID string
	// hubPosts are the forms posted to YouTube's hub.
	hubPosts []url.Values
}

func newYouTubeTestSite(t *testing.T, changes map[string]any) *youtubeTestSite {
	t.Helper()
	gin.SetMode(gin.TestMode)
	previous := config.BackendPath
	config.BackendPath = t.TempDir()
	t.Cleanup(func() { config.BackendPath = previous })

	env := map[string]any{
		"GOOGLE_OAUTH_CLIENT_ID":     "client",
		"GOOGLE_OAUTH_CLIENT_SECRET": "secret",
		"YOUTUBE_REFRESH_TOKEN":      "youtube-refresh",
		"YOUTUBE_CHANNEL_ID":         "UC1",
		"YOUTUBE_PRIVACY_ACCEPTED":   true,
		"YOUTUBE_TRACK_BROADCASTS":   true,
		"ENABLE_YOUTUBE":             true,
	}
	for key, value := range changes {
		env[key] = value
	}
	for name, value := range map[string]any{
		"t8k/tenants.json":   map[string]any{"tenants": map[string]any{"default": map[string]any{"tenantId": "default", "domains": []string{"*"}, "status": "active"}}},
		"default/env.json":   env,
		"default/brand.json": map[string]any{},
	} {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(config.BackendPath, "config", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	loggerConfig := logging.DefaultLoggerConfig()
	loggerConfig.OutputToFile = false
	loggerConfig.OutputToConsole = false
	logger, err := logging.NewChanneledLogger(loggerConfig)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := tenant.NewManager(logger)
	if err != nil {
		t.Fatal(err)
	}

	site := &youtubeTestSite{t: t, oauth: services.NewGoogleOAuthService(logger), channelID: "UC1"}
	transport := http.DefaultTransport
	http.DefaultTransport = site
	t.Cleanup(func() { http.DefaultTransport = transport })

	configService := services.NewConfigService(logger)
	youtube := services.NewYouTubeService(logger, site.oauth, configService, nil)
	youtubeHandlers := NewYouTubeHandlers(youtube, logger)
	googleHandlers := NewGoogleHandlers(site.oauth, youtube, configService, logger)

	site.router = gin.New()
	site.router.Use(func(c *gin.Context) {
		tenantCtx, err := manager.NewContextFromID("default")
		if err != nil {
			t.Fatal(err)
		}
		c.Set("tenant", tenantCtx)
	})
	site.router.GET("/api/v1/hooks/youtube", youtubeHandlers.HandleWebSubVerify)
	site.router.POST("/youtube/websub/subscribe", youtubeHandlers.HandleSubscribe)
	site.router.PUT("/youtube/settings", youtubeHandlers.HandleUpdateSettings)
	site.router.GET("/google/oauth/callback", googleHandlers.HandleOAuthCallback)
	return site
}

// RoundTrip stands in for Google: the hub, the token endpoint and channels.list.
func (s *youtubeTestSite) RoundTrip(r *http.Request) (*http.Response, error) {
	answer := func(status int, body string) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	switch {
	case r.URL.Host == "pubsubhubbub.appspot.com":
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		form, err := url.ParseQuery(string(body))
		if err != nil {
			return nil, err
		}
		s.hubPosts = append(s.hubPosts, form)
		return answer(http.StatusAccepted, "")
	case r.URL.Host == "oauth2.googleapis.com":
		return answer(http.StatusOK, `{"access_token":"new-access","refresh_token":"new-refresh","expires_in":3600}`)
	case strings.HasSuffix(r.URL.Path, "/channels"):
		return answer(http.StatusOK, `{"items":[{"id":"`+s.channelID+`","snippet":{"title":"Channel"},"contentDetails":{"relatedPlaylists":{"uploads":"UU1"}}}]}`)
	}
	s.t.Errorf("unexpected request to %s", r.URL)
	return nil, io.ErrUnexpectedEOF
}

func (s *youtubeTestSite) do(method, path, body string) *httptest.ResponseRecorder {
	s.t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	s.router.ServeHTTP(recorder, request)
	return recorder
}

func (s *youtubeTestSite) stored() *tenant.Config {
	s.t.Helper()
	cfg, err := tenant.LoadTenantConfig("default", nil)
	if err != nil {
		s.t.Fatal(err)
	}
	return cfg
}

// connect signs in to YouTube as channelID and returns where StoryKeep is sent.
func (s *youtubeTestSite) connect(channelID string) string {
	s.t.Helper()
	s.channelID = channelID
	state, err := s.oauth.GenerateState("default", services.GoogleOAuthPurposeYouTube)
	if err != nil {
		s.t.Fatal(err)
	}
	recorder := s.do(http.MethodGet, "/google/oauth/callback?code=x&state="+url.QueryEscape(state), "")
	if recorder.Code != http.StatusFound {
		s.t.Fatalf("callback answered %d", recorder.Code)
	}
	return recorder.Header().Get("Location")
}

// The whole round trip by URL: the first subscribe answers pending, the hub's request to
// the posted callback gets its challenge back, and the same request without the code
// gets 404 and moves nothing.
func TestYouTubeSubscribeAndHubVerification(t *testing.T) {
	site := newYouTubeTestSite(t, nil)

	recorder := site.do(http.MethodPost, "/youtube/websub/subscribe", `{"webhookBase":"https://backend.example.com"}`)
	var answer map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil || recorder.Code != http.StatusOK {
		t.Fatalf("subscribe answered %d %s", recorder.Code, recorder.Body)
	}
	if got := answer["youtubeWebSubStatus"]; got != services.YouTubeWebSubPending {
		t.Errorf("the first subscribe answered status %q, want pending", got)
	}

	callback, err := url.Parse(site.hubPosts[0].Get("hub.callback"))
	if err != nil {
		t.Fatal(err)
	}
	hub := url.Values{"hub.mode": {"subscribe"}, "hub.topic": {site.hubPosts[0].Get("hub.topic")}, "hub.challenge": {"echo-me"}}

	hub.Set("hub.lease_seconds", "315360000")
	if recorder := site.do(http.MethodGet, callback.Path+"?tenantId=default&"+hub.Encode(), ""); recorder.Code != http.StatusNotFound {
		t.Errorf("a stranger was answered %d", recorder.Code)
	}
	if got := site.stored().YouTubeWebSubExpiresAt; got != "" {
		t.Errorf("a stranger stored the expiry %s", got)
	}

	hub.Set("hub.lease_seconds", "432000")
	recorder = site.do(http.MethodGet, callback.RequestURI()+"&"+hub.Encode(), "")
	if recorder.Code != http.StatusOK || recorder.Body.String() != "echo-me" {
		t.Errorf("the hub was answered %d %q", recorder.Code, recorder.Body)
	}
	if got := services.YouTubeWebSubStatus(site.stored(), time.Now()); got != services.YouTubeWebSubSubscribed {
		t.Errorf("status after the verification = %q", got)
	}
}

// Saving the YouTube settings answers what was stored, which the Settings tab shows and
// sends back with the next change.
func TestYouTubeSettingsAnswerWhatIsStored(t *testing.T) {
	site := newYouTubeTestSite(t, nil)
	recorder := site.do(http.MethodPut, "/youtube/settings", `{"autoImport":true,"autoImportGroup":" news ","trackBroadcasts":true}`)
	var answer services.YouTubeSettings
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil || recorder.Code != http.StatusOK {
		t.Fatalf("settings answered %d %s", recorder.Code, recorder.Body)
	}
	if want := (services.YouTubeSettings{AutoImport: true, AutoImportGroup: "news", TrackBroadcasts: true}); answer != want {
		t.Errorf("answer = %+v, want %+v", answer, want)
	}
}

// After access was removed at Google, signing in with another channel stores nothing;
// the same channel reconnects, and a site with no channel takes any.
func TestYouTubeReconnectKeepsTheChannel(t *testing.T) {
	const disconnectedAt = "2026-12-01T00:00:00Z"
	site := newYouTubeTestSite(t, map[string]any{"YOUTUBE_REFRESH_TOKEN": "", "YOUTUBE_DISCONNECTED_AT": disconnectedAt})

	if got := site.connect("UC2"); got != "/storykeep/advanced?youtube=other_channel" {
		t.Errorf("another channel landed on %s", got)
	}
	if cfg := site.stored(); cfg.YouTubeChannelID != "UC1" || cfg.YouTubeRefreshToken != "" || cfg.YouTubeAccessToken != "" || cfg.YouTubeDisconnectedAt != disconnectedAt {
		t.Error("a refused sign-in changed what is stored")
	}

	if got := site.connect("UC1"); got != "/storykeep/advanced?youtube=connected" {
		t.Errorf("the same channel landed on %s", got)
	}
	if cfg := site.stored(); cfg.YouTubeRefreshToken != "new-refresh" || cfg.YouTubeDisconnectedAt != "" {
		t.Error("the same channel was not reconnected")
	}

	fresh := newYouTubeTestSite(t, map[string]any{"YOUTUBE_REFRESH_TOKEN": "", "YOUTUBE_CHANNEL_ID": ""})
	if got := fresh.connect("UC2"); got != "/storykeep/advanced?youtube=connected" || fresh.stored().YouTubeChannelID != "UC2" {
		t.Errorf("a first connect landed on %s", got)
	}
}
