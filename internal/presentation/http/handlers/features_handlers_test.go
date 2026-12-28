package handlers

import (
	"encoding/json"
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

// featuresTestSite is a tenant on disk (env.json and brand.json in a temp backend
// folder) served by the real config and Google handlers. Every request gets a tenant
// context loaded from those files, so each answer shows what was stored.
// claudeKeyServer stands in for the Claude API's model list, which is what a
// key is checked against. It accepts exactly the key "sk-good".
func claudeKeyServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer sk-good" {
			w.Header().Set("x-should-retry", "false")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"type":"model","id":"claude-sonnet-5-5","display_name":"Sonnet 5.5","created_at":"2026-09-01T00:00:00Z"}],"has_more":false,"first_id":"claude-sonnet-5-5","last_id":"claude-sonnet-5-5"}`))
	}))
	t.Cleanup(server.Close)
	return server
}

type featuresTestSite struct {
	keys   *services.VendorKeyChecker
	t      *testing.T
	router *gin.Engine
	dir    string
	// principal is the signed-in caller every request carries: the main admin unless a
	// test sets another (nil is signed out).
	principal *services.AdminPrincipal
	// claude stands in for the Claude API when a key is checked.
	claude *httptest.Server
	// vendors stands in for Resend and AssemblyAI when a key is checked.
	vendors *httptest.Server
}

func newFeaturesTestSite(t *testing.T, env map[string]any, brand map[string]any) *featuresTestSite {
	t.Helper()
	gin.SetMode(gin.TestMode)

	previous := config.BackendPath
	config.BackendPath = t.TempDir()
	t.Cleanup(func() { config.BackendPath = previous })

	site := &featuresTestSite{
		t:         t,
		dir:       filepath.Join(config.BackendPath, "config", "default"),
		principal: &services.AdminPrincipal{Role: "admin", IsMain: true, Username: "admin"},
	}
	if err := os.MkdirAll(site.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	site.writeJSON("env.json", env)
	site.writeJSON("brand.json", brand)

	logger := testsupport.QuietLogger(t)
	configService := services.NewConfigService(logger)
	site.claude = claudeKeyServer(t)
	llmService := services.NewLLMServiceWithEndpoints(logger, "", site.claude.URL)
	configHandlers := NewConfigHandlers(configService, nil, llmService, logger)
	site.vendors = vendorKeyServer(t)
	site.keys = &services.VendorKeyChecker{ResendBase: site.vendors.URL, AssemblyAIBase: site.vendors.URL, YouTubeBase: site.vendors.URL, Client: site.vendors.Client()}
	configHandlers.keys = site.keys
	googleHandlers := NewGoogleHandlers(nil, nil, configService, logger)

	site.router = gin.New()
	site.router.Use(func(c *gin.Context) {
		cfg, err := tenant.LoadTenantConfig("default", nil)
		if err != nil {
			t.Fatalf("load tenant config: %v", err)
		}
		c.Set("tenant", &tenant.Context{TenantID: "default", Config: cfg})
		if site.principal != nil {
			setPrincipal(c, site.principal)
		}
	})
	site.router.GET("/config/features", configHandlers.GetFeatures)
	site.router.PUT("/config/features", configHandlers.UpdateFeature)
	site.router.GET("/config/brand", configHandlers.GetBrandConfig)
	site.router.GET("/config/brand/full", configHandlers.GetFullBrandConfig)
	site.router.PUT("/config/brand", configHandlers.UpdateBrandConfig)
	site.router.GET("/config/advanced", configHandlers.GetAdvancedConfig)
	site.router.PUT("/config/advanced", configHandlers.UpdateAdvancedConfig)
	site.router.GET("/config/host", configHandlers.GetHost)
	site.router.POST("/config/buy", configHandlers.Buy)
	site.router.GET("/google/oauth/callback", googleHandlers.HandleOAuthCallback)
	return site
}

func (s *featuresTestSite) writeJSON(name string, value map[string]any) {
	s.t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.dir, name), data, 0o600); err != nil {
		s.t.Fatal(err)
	}
}

func (s *featuresTestSite) readJSON(name string) map[string]any {
	s.t.Helper()
	data, err := os.ReadFile(filepath.Join(s.dir, name))
	if err != nil {
		s.t.Fatal(err)
	}
	var value map[string]any
	if err := json.Unmarshal(data, &value); err != nil {
		s.t.Fatal(err)
	}
	return value
}

func (s *featuresTestSite) do(method, path, body string) *httptest.ResponseRecorder {
	s.t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	s.router.ServeHTTP(recorder, request)
	return recorder
}

func (s *featuresTestSite) features() FeaturesResponse {
	s.t.Helper()
	recorder := s.do(http.MethodGet, "/config/features", "")
	if recorder.Code != http.StatusOK {
		s.t.Fatalf("GET /config/features = %d: %s", recorder.Code, recorder.Body.String())
	}
	return decodeFeatures(s.t, recorder)
}

func decodeFeatures(t *testing.T, recorder *httptest.ResponseRecorder) FeaturesResponse {
	t.Helper()
	var response FeaturesResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode features: %v: %s", err, recorder.Body.String())
	}
	return response
}

func featureByID(t *testing.T, response FeaturesResponse, id tenant.Feature) FeatureStatus {
	t.Helper()
	for _, feature := range response.Features {
		if feature.ID == id {
			return feature
		}
	}
	t.Fatalf("feature %s is not in the response", id)
	return FeatureStatus{}
}

func moduleNames(modules []tenant.Module) string {
	names := make([]string, 0, len(modules))
	for _, module := range modules {
		names = append(names, string(module))
	}
	return strings.Join(names, ",")
}

// devLikeEnv is a site with Bunny, AssemblyAI, Resend and YouTube connected and no
// Shopify and no Calendar, as dev tractstack is.
func devLikeEnv() map[string]any {
	return map[string]any{
		"AAI_API_KEY":                "aai",
		"RESEND_API_KEY":             "re_key",
		"GOOGLE_OAUTH_CLIENT_ID":     "client",
		"GOOGLE_OAUTH_CLIENT_SECRET": "secret",
		"YOUTUBE_REFRESH_TOKEN":      "youtube-refresh",
		"YOUTUBE_CHANNEL_ID":         "UC1",
		"YOUTUBE_PRIVACY_ACCEPTED":   true,
		"BUNNY_LIBRARY_ID":           "123",
		"BUNNY_LIBRARY_API_KEY":      "library-key",
		"BUNNY_CDN_HOSTNAME":         "vz-1.b-cdn.net",
	}
}

func devLikeBrand() map[string]any {
	return map[string]any{"ADMIN_EMAIL": "a@example.com", "ADMIN_EMAIL_NAME": "Site", "SCHEDULING": map[string]any{"timezone": "UTC", "maxLengthMinutes": 180}}
}

func TestGetFeatures(t *testing.T) {
	site := newFeaturesTestSite(t, devLikeEnv(), devLikeBrand())
	response := site.features()

	wantModules := map[tenant.Module]bool{
		tenant.ModuleShopify: false, tenant.ModuleCalendar: false, tenant.ModuleResend: true,
		tenant.ModuleBunny: true, tenant.ModuleAAI: true, tenant.ModuleClaude: false, tenant.ModuleYouTube: true,
		tenant.ModuleOpenAI: false, tenant.ModuleGemini: false,
	}
	if len(response.Modules) != len(wantModules) {
		t.Fatalf("modules = %v", response.Modules)
	}
	for module, want := range wantModules {
		if got, ok := response.Modules[module]; !ok || got != want {
			t.Errorf("module %s = %v (present %v), want %v", module, got, ok, want)
		}
	}

	wantOrder := []tenant.Feature{tenant.FeatureStore, tenant.FeatureBookings, tenant.FeatureVideo, tenant.FeatureYouTube}
	if len(response.Features) != len(wantOrder) {
		t.Fatalf("features = %v", response.Features)
	}
	wantPrerequisites := []string{"shopify", "calendar,resend", "bunny", "youtube"}
	wantMissing := []string{"shopify", "calendar", "", ""}
	for i, feature := range response.Features {
		if feature.ID != wantOrder[i] {
			t.Errorf("feature %d = %s, want %s", i, feature.ID, wantOrder[i])
		}
		if feature.Enabled || feature.SwitchOn {
			t.Errorf("%s: want off before any switch is set", feature.ID)
		}
		if got := moduleNames(feature.Prerequisites); got != wantPrerequisites[i] {
			t.Errorf("%s prerequisites = %q, want %q", feature.ID, got, wantPrerequisites[i])
		}
		if got := moduleNames(feature.Missing); got != wantMissing[i] {
			t.Errorf("%s missing = %q, want %q", feature.ID, got, wantMissing[i])
		}
	}

	// "missing" is an empty list, never null, so the panel can read its length.
	if !strings.Contains(site.do(http.MethodGet, "/config/features", "").Body.String(), `"missing":[]`) {
		t.Error(`want "missing":[] for a feature with nothing missing`)
	}
}

func TestUpdateFeature(t *testing.T) {
	site := newFeaturesTestSite(t, devLikeEnv(), devLikeBrand())

	// On, with its module connected: stored, and the answer is the new state.
	recorder := site.do(http.MethodPut, "/config/features", `{"feature":"video","enabled":true}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("enable video = %d: %s", recorder.Code, recorder.Body.String())
	}
	video := featureByID(t, decodeFeatures(t, recorder), tenant.FeatureVideo)
	if !video.Enabled || !video.SwitchOn {
		t.Errorf("video after enabling = %+v", video)
	}
	if site.readJSON("env.json")["ENABLE_VIDEO"] != true {
		t.Error("ENABLE_VIDEO is not true in env.json")
	}
	// A later request, which reads the file again, still sees it on.
	if video := featureByID(t, site.features(), tenant.FeatureVideo); !video.Enabled {
		t.Error("video is not enabled on the next request")
	}
	// The other switches were written as off, and no other key was lost.
	env := site.readJSON("env.json")
	for _, key := range []string{"ENABLE_STORE", "ENABLE_BOOKINGS", "ENABLE_YOUTUBE"} {
		if env[key] != false {
			t.Errorf("%s = %v, want false", key, env[key])
		}
	}
	for key, want := range devLikeEnv() {
		if env[key] != want {
			t.Errorf("%s = %v after a switch save, want %v", key, env[key], want)
		}
	}

	// On, with a module missing: refused, named, nothing stored.
	recorder = site.do(http.MethodPut, "/config/features", `{"feature":"bookings","enabled":true}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("enable bookings without Calendar = %d, want 400", recorder.Code)
	}
	var refusal struct {
		Error   string   `json:"error"`
		Missing []string `json:"missing"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &refusal); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(refusal.Error, "calendar") || strings.Contains(refusal.Error, "resend") {
		t.Errorf("refusal error = %q, want it to name calendar and not resend", refusal.Error)
	}
	if strings.Join(refusal.Missing, ",") != "calendar" {
		t.Errorf("refusal missing = %v, want [calendar]", refusal.Missing)
	}
	if site.readJSON("env.json")["ENABLE_BOOKINGS"] != false {
		t.Error("a refused switch was stored")
	}

	// Off is always allowed, also for a feature whose module is missing.
	for _, feature := range []string{"video", "store"} {
		recorder = site.do(http.MethodPut, "/config/features", `{"feature":"`+feature+`","enabled":false}`)
		if recorder.Code != http.StatusOK {
			t.Errorf("disable %s = %d: %s", feature, recorder.Code, recorder.Body.String())
		}
	}
	if site.readJSON("env.json")["ENABLE_VIDEO"] != false {
		t.Error("ENABLE_VIDEO is not false after switching it off")
	}

	// Refused requests.
	for _, body := range []string{
		`{"feature":"nothing","enabled":true}`,
		`{"feature":"nothing","enabled":false}`,
		`{"feature":"video"}`,
		`{"enabled":true}`,
		`not json`,
	} {
		if recorder := site.do(http.MethodPut, "/config/features", body); recorder.Code != http.StatusBadRequest {
			t.Errorf("PUT %s = %d, want 400", body, recorder.Code)
		}
	}
}

func TestFeatureSwitchOutlivesItsModule(t *testing.T) {
	env := devLikeEnv()
	env["ENABLE_YOUTUBE"] = true
	env["ENABLE_VIDEO"] = true
	env["YOUTUBE_REFRESH_TOKEN"] = "" // access removed at Google: Reconnect required
	site := newFeaturesTestSite(t, env, devLikeBrand())

	response := site.features()
	youtube := featureByID(t, response, tenant.FeatureYouTube)
	if youtube.Enabled || !youtube.SwitchOn || moduleNames(youtube.Missing) != "youtube" {
		t.Errorf("youtube = %+v, want switch on, not enabled, youtube missing", youtube)
	}
	if video := featureByID(t, response, tenant.FeatureVideo); !video.Enabled {
		t.Errorf("video = %+v, want enabled", video)
	}
}

func TestAdvancedSaveKeepsFeatureSwitches(t *testing.T) {
	env := devLikeEnv()
	env["ENABLE_VIDEO"] = true
	env["ENABLE_YOUTUBE"] = true
	site := newFeaturesTestSite(t, env, devLikeBrand())

	// What the Advanced form sends: its own fields, and no switch.
	recorder := site.do(http.MethodPut, "/config/advanced", `{"USER_SETUP_WEBHOOKS":false,"YOUTUBE_PRIVACY_ACCEPTED":true,"GOOGLE_CALENDAR_ID":"cal@example.com"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("PUT /config/advanced = %d: %s", recorder.Code, recorder.Body.String())
	}
	stored := site.readJSON("env.json")
	if stored["ENABLE_VIDEO"] != true || stored["ENABLE_YOUTUBE"] != true {
		t.Errorf("switches after an Advanced save: video %v, youtube %v, want both true", stored["ENABLE_VIDEO"], stored["ENABLE_YOUTUBE"])
	}
	if stored["ENABLE_STORE"] != false || stored["ENABLE_BOOKINGS"] != false {
		t.Error("an Advanced save turned a switch on")
	}
	if stored["GOOGLE_CALENDAR_ID"] != "cal@example.com" {
		t.Error("the Advanced save itself was not stored")
	}
}

func TestBrandFlags(t *testing.T) {
	env := devLikeEnv()
	env["ENABLE_VIDEO"] = true
	env["ENABLE_BOOKINGS"] = true // stored on, but Calendar is not connected
	site := newFeaturesTestSite(t, env, devLikeBrand())

	// The flags as StoryKeep reads them (/config/brand/full); every flag the public
	// response also carries must give the same answer there.
	read := func(path string) map[string]any {
		recorder := site.do(http.MethodGet, path, "")
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", path, recorder.Code)
		}
		var brand map[string]any
		if err := json.Unmarshal(recorder.Body.Bytes(), &brand); err != nil {
			t.Fatal(err)
		}
		return brand
	}
	flags := func() map[string]any {
		full, public := read("/config/brand/full"), read("/config/brand")
		for key, value := range public {
			if strings.HasPrefix(key, "HAS_") || strings.HasPrefix(key, "FEATURE_") {
				if full[key] != value {
					t.Errorf("public %s = %v, full = %v", key, value, full[key])
				}
			}
		}
		return full
	}
	check := func(brand map[string]any, want map[string]bool) {
		t.Helper()
		for key, value := range want {
			if brand[key] != value {
				t.Errorf("%s = %v, want %v", key, brand[key], value)
			}
		}
	}

	check(flags(), map[string]bool{
		"HAS_AAI": true, "HAS_SHOPIFY": false, "HAS_BUNNY": true, "HAS_YOUTUBE": true,
		"HAS_YOUTUBE_CHANNEL": true, "HAS_RESEND": true, "HAS_CALENDAR": false,
		"FEATURE_STORE": false, "FEATURE_BOOKINGS": false, "FEATURE_VIDEO": true, "FEATURE_YOUTUBE": false,
		"FEATURE_YOUTUBE_VIEWS": false,
	})

	// Calendar connected: the stored Bookings switch takes effect. No token expiry is
	// stored, which the Calendar rule does not ask for.
	env["GOOGLE_CALENDAR_ID"] = "cal@example.com"
	env["GOOGLE_REFRESH_TOKEN"] = "calendar-refresh"
	site.writeJSON("env.json", env)
	check(flags(), map[string]bool{"HAS_CALENDAR": true, "FEATURE_BOOKINGS": true})

	// The status endpoint gives the same Calendar answer as the flag.
	var advanced struct {
		Data struct {
			HasGoogleSync bool `json:"hasGoogleSync"`
			HasResend     bool `json:"hasResend"`
			HasYouTube    bool `json:"hasYouTube"`
		} `json:"data"`
	}
	if err := json.Unmarshal(site.do(http.MethodGet, "/config/advanced", "").Body.Bytes(), &advanced); err != nil {
		t.Fatal(err)
	}
	if !advanced.Data.HasGoogleSync || !advanced.Data.HasYouTube {
		t.Errorf("/config/advanced: hasGoogleSync %v, hasYouTube %v, want both true", advanced.Data.HasGoogleSync, advanced.Data.HasYouTube)
	}
	if !advanced.Data.HasResend {
		t.Error("hasResend = false, want true")
	}

	// The pages show the imported YouTube videos while the switch is on and a channel is
	// stored, connected or not.
	env["ENABLE_YOUTUBE"] = true
	site.writeJSON("env.json", env)
	check(flags(), map[string]bool{"FEATURE_YOUTUBE": true, "FEATURE_YOUTUBE_VIEWS": true})

	// Access removed at Google: the feature is off, the videos keep showing.
	env["YOUTUBE_REFRESH_TOKEN"] = ""
	site.writeJSON("env.json", env)
	check(flags(), map[string]bool{
		"HAS_YOUTUBE": false, "HAS_YOUTUBE_CHANNEL": true, "FEATURE_YOUTUBE": false, "FEATURE_YOUTUBE_VIEWS": true,
	})

	// Switched off by the owner: they stop.
	env["ENABLE_YOUTUBE"] = false
	site.writeJSON("env.json", env)
	check(flags(), map[string]bool{"HAS_YOUTUBE_CHANNEL": true, "FEATURE_YOUTUBE_VIEWS": false})

	// Disconnected with the switch left on: no channel, nothing to show.
	env["ENABLE_YOUTUBE"] = true
	env["YOUTUBE_CHANNEL_ID"] = ""
	site.writeJSON("env.json", env)
	check(flags(), map[string]bool{"HAS_YOUTUBE_CHANNEL": false, "FEATURE_YOUTUBE_VIEWS": false})
}

func TestResendValuesAreValidatedOnSave(t *testing.T) {
	site := newFeaturesTestSite(t, devLikeEnv(), devLikeBrand())

	// The API key: trimmed, and refused with whitespace inside it.
	for _, key := range []string{"re_new key", "re_new\tkey", "re_new\nkey"} {
		body, _ := json.Marshal(map[string]any{"RESEND_API_KEY": key, "YOUTUBE_PRIVACY_ACCEPTED": true})
		if recorder := site.do(http.MethodPut, "/config/advanced", string(body)); recorder.Code != http.StatusBadRequest {
			t.Errorf("Resend key %q = %d, want 400", key, recorder.Code)
		}
	}
	if site.readJSON("env.json")["RESEND_API_KEY"] != "re_key" {
		t.Error("a refused Resend key changed what is stored")
	}
	if recorder := site.do(http.MethodPut, "/config/advanced", `{"RESEND_API_KEY":"  re_new  ","YOUTUBE_PRIVACY_ACCEPTED":true}`); recorder.Code != http.StatusOK {
		t.Fatalf("a padded Resend key = %d: %s", recorder.Code, recorder.Body.String())
	}
	if got := site.readJSON("env.json")["RESEND_API_KEY"]; got != "re_new" {
		t.Errorf("stored Resend key = %q, want it trimmed", got)
	}
	// A key of only spaces keeps the stored key, as an empty field does.
	if recorder := site.do(http.MethodPut, "/config/advanced", `{"RESEND_API_KEY":"   ","YOUTUBE_PRIVACY_ACCEPTED":true}`); recorder.Code != http.StatusOK {
		t.Fatalf("a blank Resend key = %d", recorder.Code)
	}
	if got := site.readJSON("env.json")["RESEND_API_KEY"]; got != "re_new" {
		t.Errorf("stored Resend key after a blank one = %q, want re_new", got)
	}

	// From Email and From Name.
	refused := []string{
		`{"ADMIN_EMAIL":"not an email"}`,
		`{"ADMIN_EMAIL":"Site <a@example.com>"}`,
		`{"ADMIN_EMAIL":"a@example.com, b@example.com"}`,
		`{"ADMIN_EMAIL_NAME":"Site <owner>"}`,
		`{"ADMIN_EMAIL_NAME":"Site\nBcc: x@example.com"}`,
	}
	for _, body := range refused {
		if recorder := site.do(http.MethodPut, "/config/brand", body); recorder.Code != http.StatusBadRequest {
			t.Errorf("PUT /config/brand %s = %d, want 400", body, recorder.Code)
		}
	}
	brand := site.readJSON("brand.json")
	if brand["ADMIN_EMAIL"] != "a@example.com" || brand["ADMIN_EMAIL_NAME"] != "Site" {
		t.Errorf("a refused sender changed what is stored: %v / %v", brand["ADMIN_EMAIL"], brand["ADMIN_EMAIL_NAME"])
	}

	if recorder := site.do(http.MethodPut, "/config/brand", `{"ADMIN_EMAIL":"  owner@example.com ","ADMIN_EMAIL_NAME":"  My Site  "}`); recorder.Code != http.StatusOK {
		t.Fatalf("a padded sender = %d: %s", recorder.Code, recorder.Body.String())
	}
	brand = site.readJSON("brand.json")
	if brand["ADMIN_EMAIL"] != "owner@example.com" || brand["ADMIN_EMAIL_NAME"] != "My Site" {
		t.Errorf("stored sender = %q / %q, want both trimmed", brand["ADMIN_EMAIL"], brand["ADMIN_EMAIL_NAME"])
	}
	// Fields of only spaces keep what is stored, as empty fields do.
	if recorder := site.do(http.MethodPut, "/config/brand", `{"ADMIN_EMAIL":"  ","ADMIN_EMAIL_NAME":" "}`); recorder.Code != http.StatusOK {
		t.Fatalf("a blank sender = %d", recorder.Code)
	}
	brand = site.readJSON("brand.json")
	if brand["ADMIN_EMAIL"] != "owner@example.com" || brand["ADMIN_EMAIL_NAME"] != "My Site" {
		t.Errorf("a blank sender changed what is stored: %q / %q", brand["ADMIN_EMAIL"], brand["ADMIN_EMAIL_NAME"])
	}
}

func TestGoogleRoundTripLandsOnAdvanced(t *testing.T) {
	if got := storyKeepRedirect(services.GoogleOAuthPurposeCalendar, "connected"); got != "/storykeep/advanced?google=connected" {
		t.Errorf("calendar return = %q", got)
	}
	if got := storyKeepRedirect(services.GoogleOAuthPurposeYouTube, "no_channel"); got != "/storykeep/advanced?youtube=no_channel" {
		t.Errorf("youtube return = %q", got)
	}

	// The callback's own redirects, for the cases that need nothing from Google.
	site := newFeaturesTestSite(t, devLikeEnv(), devLikeBrand())
	for query, want := range map[string]string{
		"?error=access_denied": "/storykeep/advanced?google=oauth_error",
		"":                     "/storykeep/advanced?google=invalid_callback",
		"?state=abc":           "/storykeep/advanced?google=invalid_callback",
	} {
		recorder := site.do(http.MethodGet, "/google/oauth/callback"+query, "")
		if recorder.Code != http.StatusFound || recorder.Header().Get("Location") != want {
			t.Errorf("callback%s = %d to %q, want 302 to %q", query, recorder.Code, recorder.Header().Get("Location"), want)
		}
	}
}
