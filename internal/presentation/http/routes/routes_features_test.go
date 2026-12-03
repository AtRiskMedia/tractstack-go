package routes

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/container"
	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/performance"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/handlers"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

const (
	routesTestJWTSecret = "test-jwt-secret-at-least-32-bytes!!"
	routesTestHubSecret = "hub-secret"
	// statusHandlerPanicked marks a request that got past every middleware and into a
	// handler that then needed a service this test does not build.
	statusHandlerPanicked = 599
	youtubeHookRoute      = "POST /api/v1/hooks/youtube"
)

// featureGate is what a route of a feature answers while the feature is off: 403 with
// the feature named, or for a vendor's webhook the bare status that vendor expects.
type featureGate struct {
	feature tenant.Feature
	refusal int
}

// featureRoutes is every route that belongs to a feature.
var featureRoutes = map[string]featureGate{
	"GET /api/v1/bookings/availability":                {tenant.FeatureBookings, http.StatusForbidden},
	"POST /api/v1/bookings/hold":                       {tenant.FeatureBookings, http.StatusForbidden},
	"POST /api/v1/bookings/confirm":                    {tenant.FeatureBookings, http.StatusForbidden},
	"DELETE /api/v1/bookings/hold/:traceId":            {tenant.FeatureBookings, http.StatusForbidden},
	"GET /api/v1/bookings/list":                        {tenant.FeatureBookings, http.StatusForbidden},
	"GET /api/v1/bookings/metrics":                     {tenant.FeatureBookings, http.StatusForbidden},
	"POST /api/v1/bookings/:traceId/cancel":            {tenant.FeatureBookings, http.StatusForbidden},
	"GET /api/v1/shopify/products":                     {tenant.FeatureStore, http.StatusForbidden},
	"POST /api/v1/shopify/checkout":                    {tenant.FeatureStore, http.StatusForbidden},
	"GET /api/v1/sales/list":                           {tenant.FeatureStore, http.StatusForbidden},
	"GET /api/v1/sales/metrics":                        {tenant.FeatureStore, http.StatusForbidden},
	"POST /api/v1/hooks/shopify":                       {tenant.FeatureStore, http.StatusOK},
	"GET /api/v1/bunny/videos":                         {tenant.FeatureVideo, http.StatusForbidden},
	"POST /api/v1/bunny/import":                        {tenant.FeatureVideo, http.StatusForbidden},
	"POST /api/v1/bunny/uploads":                       {tenant.FeatureVideo, http.StatusForbidden},
	"DELETE /api/v1/bunny/uploads/:resourceId":         {tenant.FeatureVideo, http.StatusForbidden},
	"POST /api/v1/bunny/videos/:resourceId/transcribe": {tenant.FeatureVideo, http.StatusForbidden},
	"POST /api/v1/bunny/videos/:resourceId/page":       {tenant.FeatureVideo, http.StatusForbidden},
	"GET /api/v1/transcripts/:id":                      {tenant.FeatureVideo, http.StatusForbidden},
	"GET /api/v1/transcripts/:id/words":                {tenant.FeatureVideo, http.StatusForbidden},
	"PUT /api/v1/transcripts/:id/edits":                {tenant.FeatureVideo, http.StatusForbidden},
	"GET /api/v1/transcripts/:id/text":                 {tenant.FeatureVideo, http.StatusForbidden},
	"GET /api/v1/transcripts/:id/moments":              {tenant.FeatureVideo, http.StatusForbidden},
	"POST /api/v1/transcripts/:id/moments":             {tenant.FeatureVideo, http.StatusForbidden},
	"PUT /api/v1/transcripts/:id/moments/order":        {tenant.FeatureVideo, http.StatusForbidden},
	"PUT /api/v1/transcript-moments/:mid":              {tenant.FeatureVideo, http.StatusForbidden},
	"DELETE /api/v1/transcript-moments/:mid":           {tenant.FeatureVideo, http.StatusForbidden},
	"GET /api/v1/recipes/templates":                    {tenant.FeatureVideo, http.StatusForbidden},
	"GET /api/v1/recipes/templates/:category/:name":    {tenant.FeatureVideo, http.StatusForbidden},
	"POST /api/v1/recipes/templates/:category/:name":   {tenant.FeatureVideo, http.StatusForbidden},
	"DELETE /api/v1/recipes/templates/:category/:name": {tenant.FeatureVideo, http.StatusForbidden},
	"POST /api/v1/recipes/preview":                     {tenant.FeatureVideo, http.StatusForbidden},
	"POST /api/v1/recipes/run-section":                 {tenant.FeatureVideo, http.StatusForbidden},
	"POST /api/v1/hooks/bunny":                         {tenant.FeatureVideo, http.StatusForbidden},
	"POST /api/v1/hooks/aai":                           {tenant.FeatureVideo, http.StatusForbidden},
	"GET /api/v1/youtube/channel":                      {tenant.FeatureYouTube, http.StatusForbidden},
	"GET /api/v1/youtube/videos":                       {tenant.FeatureYouTube, http.StatusForbidden},
	"GET /api/v1/youtube/videos/resolve":               {tenant.FeatureYouTube, http.StatusForbidden},
	"GET /api/v1/youtube/playlists":                    {tenant.FeatureYouTube, http.StatusForbidden},
	"POST /api/v1/youtube/import":                      {tenant.FeatureYouTube, http.StatusForbidden},
	"POST /api/v1/youtube/sync/:videoId":               {tenant.FeatureYouTube, http.StatusForbidden},
	"POST /api/v1/youtube/reconcile":                   {tenant.FeatureYouTube, http.StatusForbidden},
	"POST /api/v1/youtube/websub/subscribe":            {tenant.FeatureYouTube, http.StatusForbidden},
	"GET /api/v1/youtube/settings":                     {tenant.FeatureYouTube, http.StatusForbidden},
	"PUT /api/v1/youtube/settings":                     {tenant.FeatureYouTube, http.StatusForbidden},
	youtubeHookRoute:                                   {tenant.FeatureYouTube, http.StatusNoContent},
}

// openRoutes is every route that sits beside the feature routes and belongs to none:
// how a module gets connected, the Capabilities panel, and the hub's verification.
var openRoutes = []string{
	"GET /api/v1/hooks/youtube",
	"GET /api/v1/bunny/libraries",
	"GET /api/v1/bunny/library/status",
	"POST /api/v1/bunny/library/apply-recommended",
	"GET /api/v1/google/oauth/callback",
	"GET /api/v1/google/oauth/start",
	"GET /api/v1/google/oauth/status",
	"POST /api/v1/google/oauth/disconnect",
	"GET /api/v1/config/brand",
	"PUT /api/v1/config/brand",
	"GET /api/v1/config/advanced",
	"PUT /api/v1/config/advanced",
	"GET /api/v1/config/features",
	"PUT /api/v1/config/features",
}

// featureRoutePrefixes are the path prefixes under which every route must be listed in
// featureRoutes or openRoutes, so a route added later cannot go unclassified.
var featureRoutePrefixes = []string{
	"/api/v1/bookings", "/api/v1/shopify", "/api/v1/sales", "/api/v1/bunny", "/api/v1/youtube",
	"/api/v1/transcripts", "/api/v1/transcript-moments", "/api/v1/recipes", "/api/v1/hooks",
	"/api/v1/google", "/api/v1/config",
}

var routeParamPattern = regexp.MustCompile(`:[A-Za-z]+`)

// routesTestSite is a tenant on disk (env.json and brand.json in a temp backend folder)
// served by registerTenantRoutes, the function SetupRoutes calls. Only the tenant
// middleware is stood in for: every request gets a tenant context loaded from the files.
// The container holds the config and auth services and nothing else, so a request that
// gets past the middleware either is answered by its handler before any service is
// needed or ends as statusHandlerPanicked; no vendor is ever called.
type routesTestSite struct {
	t      *testing.T
	router *gin.Engine
	dir    string
	token  string
}

// allConnectedEnv is a site with every module connected and every feature switched on.
func allConnectedEnv() map[string]any {
	return map[string]any{
		"JWT_SECRET":                 routesTestJWTSecret,
		"AAI_API_KEY":                "aai",
		"RESEND_API_KEY":             "re_key",
		"SHOPIFY_STOREFRONT_TOKEN":   "token",
		"SHOPIFY_API_SECRET":         "secret",
		"SHOPIFY_STORE_DOMAIN":       "shop.example.com",
		"SHOPIFY_API_VERSION":        "2025-01",
		"SHOPIFY_ADMIN_SLUG":         "shop",
		"USER_SETUP_WEBHOOKS":        true,
		"GOOGLE_OAUTH_CLIENT_ID":     "client",
		"GOOGLE_OAUTH_CLIENT_SECRET": "secret",
		"GOOGLE_CALENDAR_ID":         "owner@example.com",
		"GOOGLE_REFRESH_TOKEN":       "calendar-refresh",
		"YOUTUBE_REFRESH_TOKEN":      "youtube-refresh",
		"YOUTUBE_CHANNEL_ID":         "UC1",
		"YOUTUBE_PRIVACY_ACCEPTED":   true,
		"YOUTUBE_HUB_SECRET":         routesTestHubSecret,
		"BUNNY_LIBRARY_ID":           "123",
		"BUNNY_LIBRARY_API_KEY":      "library-key",
		"BUNNY_CDN_HOSTNAME":         "vz-1.b-cdn.net",
		"ENABLE_STORE":               true,
		"ENABLE_BOOKINGS":            true,
		"ENABLE_VIDEO":               true,
		"ENABLE_YOUTUBE":             true,
	}
}

func switchKey(feature tenant.Feature) string {
	return "ENABLE_" + strings.ToUpper(string(feature))
}

func newRoutesTestSite(t *testing.T, env map[string]any) *routesTestSite {
	t.Helper()
	return newRoutesTestSiteWith(t, env, nil)
}

// newRoutesTestSiteWith lets a test add a service to the container before the routes
// are registered.
func newRoutesTestSiteWith(t *testing.T, env map[string]any, extend func(*container.Container)) *routesTestSite {
	t.Helper()
	gin.SetMode(gin.TestMode)

	previous := config.BackendPath
	config.BackendPath = t.TempDir()
	t.Cleanup(func() { config.BackendPath = previous })

	site := &routesTestSite{t: t, dir: filepath.Join(config.BackendPath, "config", "default")}
	if err := os.MkdirAll(site.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	site.writeJSON("env.json", env)
	site.writeJSON("brand.json", map[string]any{"ADMIN_EMAIL": "a@example.com", "ADMIN_EMAIL_NAME": "Site"})

	loggerConfig := logging.DefaultLoggerConfig()
	loggerConfig.OutputToFile = false
	loggerConfig.OutputToConsole = false
	logger, err := logging.NewChanneledLogger(loggerConfig)
	if err != nil {
		t.Fatal(err)
	}
	perfTracker := performance.NewTracker(performance.DefaultTrackerConfig())
	configService := services.NewConfigService(logger, perfTracker)
	appContainer := &container.Container{
		Logger:        logger,
		PerfTracker:   perfTracker,
		ConfigService: configService,
		AuthService:   services.NewAuthService(logger, perfTracker, nil, configService),
	}
	if extend != nil {
		extend(appContainer)
	}

	// An admin's token, as StoryKeep sends it.
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"type":     "admin_auth",
		"tenantId": "default",
		"role":     "admin",
		"sub":      "sysop",
		"exp":      time.Now().Add(time.Hour).Unix(),
	}).SignedString([]byte(routesTestJWTSecret))
	if err != nil {
		t.Fatal(err)
	}
	site.token = token

	site.router = gin.New()
	site.router.Use(func(c *gin.Context) {
		defer func() {
			if recovered := recover(); recovered != nil {
				c.AbortWithStatus(statusHandlerPanicked)
			}
		}()
		c.Next()
	})
	loadTenant := func(c *gin.Context) {
		cfg, err := tenant.LoadTenantConfig("default", nil)
		if err != nil {
			t.Fatalf("load tenant config: %v", err)
		}
		c.Set("tenant", &tenant.Context{TenantID: "default", Config: cfg})
	}
	hooksAPI := site.router.Group("/api/v1/hooks")
	hooksAPI.Use(loadTenant)
	api := site.router.Group("/api/v1")
	api.Use(loadTenant)
	registerTenantRoutes(
		hooksAPI, api, appContainer,
		handlers.NewSysOpHandlers(appContainer),
		handlers.NewMultiTenantHandlers(nil, logger, perfTracker),
	)
	return site
}

func (s *routesTestSite) writeJSON(name string, value map[string]any) {
	s.t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.dir, name), data, 0o600); err != nil {
		s.t.Fatal(err)
	}
}

func (s *routesTestSite) env() map[string]any {
	s.t.Helper()
	data, err := os.ReadFile(filepath.Join(s.dir, "env.json"))
	if err != nil {
		s.t.Fatal(err)
	}
	var value map[string]any
	if err := json.Unmarshal(data, &value); err != nil {
		s.t.Fatal(err)
	}
	return value
}

// set changes keys of the tenant's env.json. The next request reads the file again.
func (s *routesTestSite) set(changes map[string]any) {
	s.t.Helper()
	env := s.env()
	for key, value := range changes {
		env[key] = value
	}
	s.writeJSON("env.json", env)
}

// request sends one request to a route ("METHOD /path/:param"), signed in as an admin
// unless signedOut. The YouTube notification is an empty feed with a valid signature.
func (s *routesTestSite) request(route string, signedOut bool) *httptest.ResponseRecorder {
	s.t.Helper()
	method, path, _ := strings.Cut(route, " ")
	path = routeParamPattern.ReplaceAllString(path, "x")

	body := "{}"
	if route == youtubeHookRoute {
		body = `<feed xmlns="http://www.w3.org/2005/Atom"></feed>`
	}
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if !signedOut {
		request.Header.Set("Authorization", "Bearer "+s.token)
	}
	if route == youtubeHookRoute {
		mac := hmac.New(sha1.New, []byte(routesTestHubSecret))
		mac.Write([]byte(body))
		request.Header.Set(services.YouTubeWebSubSignatureHeader, "sha1="+hex.EncodeToString(mac.Sum(nil)))
	}
	recorder := httptest.NewRecorder()
	s.router.ServeHTTP(recorder, request)
	return recorder
}

// refused sends a request to a route and reports whether the feature middleware refused
// it, and what was answered. A 403 is the middleware's when it names the feature. A
// vendor's webhook is refused with a bare status that its handler does not give these
// requests: Shopify's has no topic (400), Bunny's and AssemblyAI's are unsigned (401),
// and the YouTube notification is signed, so its handler goes on to record it.
func (s *routesTestSite) refused(route string) (bool, *httptest.ResponseRecorder) {
	s.t.Helper()
	recorder := s.request(route, false)
	if os.Getenv("ROUTES_TEST_TRACE") != "" {
		s.t.Logf("TRACE %s = %d", route, recorder.Code)
	}

	gate, gated := featureRoutes[route]
	if gated && isWebhook(route) {
		return recorder.Code == gate.refusal && recorder.Body.Len() == 0, recorder
	}
	if recorder.Code != http.StatusForbidden {
		return false, recorder
	}
	var body map[string]any
	_ = json.Unmarshal(recorder.Body.Bytes(), &body)
	_, namesFeature := body["feature"]
	return namesFeature, recorder
}

func isWebhook(route string) bool {
	return strings.HasPrefix(route, "POST /api/v1/hooks/")
}

func sortedFeatureRoutes() []string {
	routes := make([]string, 0, len(featureRoutes))
	for route := range featureRoutes {
		routes = append(routes, route)
	}
	sort.Strings(routes)
	return routes
}

// Every route under a feature's paths is listed here as a feature route or an open one,
// and every listed route exists.
func TestFeatureRouteTablesMatchTheRouter(t *testing.T) {
	site := newRoutesTestSite(t, allConnectedEnv())

	open := make(map[string]bool, len(openRoutes))
	for _, route := range openRoutes {
		open[route] = true
		if _, both := featureRoutes[route]; both {
			t.Errorf("%s is listed as both a feature route and an open route", route)
		}
	}

	registered := make(map[string]bool)
	for _, info := range site.router.Routes() {
		route := info.Method + " " + info.Path
		registered[route] = true
		for _, prefix := range featureRoutePrefixes {
			if info.Path != prefix && !strings.HasPrefix(info.Path, prefix+"/") {
				continue
			}
			if _, gated := featureRoutes[route]; !gated && !open[route] {
				t.Errorf("%s is registered but is in neither featureRoutes nor openRoutes", route)
			}
		}
	}
	for route := range featureRoutes {
		if !registered[route] {
			t.Errorf("feature route %s is not registered", route)
		}
	}
	for route := range open {
		if !registered[route] {
			t.Errorf("open route %s is not registered", route)
		}
	}
}

// With one feature switched off, each of its routes refuses with its own answer and no
// route of another feature does. Switched on again, they all pass.
func TestFeatureRoutesFollowTheSwitch(t *testing.T) {
	for _, feature := range tenant.Features {
		t.Run(string(feature), func(t *testing.T) {
			site := newRoutesTestSite(t, allConnectedEnv())
			site.set(map[string]any{switchKey(feature): false})

			for _, route := range sortedFeatureRoutes() {
				gate := featureRoutes[route]
				refused, recorder := site.refused(route)
				if refused != (gate.feature == feature) {
					t.Errorf("%s off: %s refused = %v (%d %s)", feature, route, refused, recorder.Code, recorder.Body.String())
					continue
				}
				if !refused {
					continue
				}
				if recorder.Code != gate.refusal {
					t.Errorf("%s off: %s = %d, want %d", feature, route, recorder.Code, gate.refusal)
				}
				if isWebhook(route) {
					continue
				}
				var body map[string]string
				if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
					t.Errorf("%s: body %q: %v", route, recorder.Body.String(), err)
					continue
				}
				if body["feature"] != string(feature) || body["error"] != string(feature)+" is not enabled for this site" {
					t.Errorf("%s: body = %v", route, body)
				}
			}

			site.set(map[string]any{switchKey(feature): true})
			for _, route := range sortedFeatureRoutes() {
				if refused, recorder := site.refused(route); refused {
					t.Errorf("%s on: %s is still refused (%d %s)", feature, route, recorder.Code, recorder.Body.String())
				}
			}
		})
	}
}

// A switch left on does not keep a feature's routes open once a module it needs is
// disconnected.
func TestFeatureRoutesRefuseWithoutTheModule(t *testing.T) {
	disconnect := map[tenant.Feature]map[string]any{
		tenant.FeatureStore:    {"SHOPIFY_STOREFRONT_TOKEN": ""},
		tenant.FeatureBookings: {"RESEND_API_KEY": ""},
		tenant.FeatureVideo:    {"BUNNY_LIBRARY_API_KEY": ""},
		tenant.FeatureYouTube:  {"YOUTUBE_REFRESH_TOKEN": ""},
	}
	for _, feature := range tenant.Features {
		t.Run(string(feature), func(t *testing.T) {
			site := newRoutesTestSite(t, allConnectedEnv())
			site.set(disconnect[feature])

			for _, route := range sortedFeatureRoutes() {
				gate := featureRoutes[route]
				if refused, recorder := site.refused(route); refused != (gate.feature == feature) {
					t.Errorf("%s disconnected: %s refused = %v (%d %s)", feature, route, refused, recorder.Code, recorder.Body.String())
				}
			}
		})
	}
}

// With every feature off, the routes that connect a module, the Capabilities panel's
// routes and the hub's verification are still answered by their handlers.
func TestOpenRoutesStayReachableWithEveryFeatureOff(t *testing.T) {
	site := newRoutesTestSite(t, allConnectedEnv())
	off := map[string]any{}
	for _, feature := range tenant.Features {
		off[switchKey(feature)] = false
	}
	site.set(off)

	for _, route := range sortedFeatureRoutes() {
		if refused, recorder := site.refused(route); !refused {
			t.Errorf("every feature off: %s is not refused (%d %s)", route, recorder.Code, recorder.Body.String())
		}
	}
	for _, route := range openRoutes {
		refused, recorder := site.refused(route)
		if refused || recorder.Code == http.StatusUnauthorized || recorder.Code == http.StatusForbidden {
			t.Errorf("every feature off: %s = %d %s", route, recorder.Code, recorder.Body.String())
		}
	}

	// The panel's own answers, from their real handlers.
	if recorder := site.request("GET /api/v1/config/features", false); recorder.Code != http.StatusOK {
		t.Errorf("GET /config/features = %d %s", recorder.Code, recorder.Body.String())
	}
	if recorder := site.request("GET /api/v1/config/advanced", false); recorder.Code != http.StatusOK {
		t.Errorf("GET /config/advanced = %d %s", recorder.Code, recorder.Body.String())
	}
	if recorder := site.request("GET /api/v1/config/brand", true); recorder.Code != http.StatusOK {
		t.Errorf("GET /config/brand = %d %s", recorder.Code, recorder.Body.String())
	}
	if recorder := site.request("GET /api/v1/google/oauth/status", false); recorder.Code != http.StatusOK {
		t.Errorf("GET /google/oauth/status = %d %s", recorder.Code, recorder.Body.String())
	}
	// Turning a feature back on is how the owner gets out of this state.
	request := httptest.NewRequest(http.MethodPut, "/api/v1/config/features", strings.NewReader(`{"feature":"video","enabled":true}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+site.token)
	recorder := httptest.NewRecorder()
	site.router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || site.env()["ENABLE_VIDEO"] != true {
		t.Errorf("PUT /config/features = %d %s, ENABLE_VIDEO = %v", recorder.Code, recorder.Body.String(), site.env()["ENABLE_VIDEO"])
	}
}

// On a route that needs a login the login is asked first: a signed-out caller gets 401
// whether the feature is on or off.
func TestSignedOutCallerGets401BeforeTheFeatureIsAsked(t *testing.T) {
	publicRoutes := map[string]bool{
		"GET /api/v1/bookings/availability":     true,
		"POST /api/v1/bookings/hold":            true,
		"POST /api/v1/bookings/confirm":         true,
		"DELETE /api/v1/bookings/hold/:traceId": true,
		"POST /api/v1/shopify/checkout":         true,
		"POST /api/v1/hooks/shopify":            true,
		"POST /api/v1/hooks/bunny":              true,
		"POST /api/v1/hooks/aai":                true,
		youtubeHookRoute:                        true,
	}
	site := newRoutesTestSite(t, allConnectedEnv())
	for _, feature := range tenant.Features {
		site.set(map[string]any{switchKey(feature): false})
	}

	for _, route := range sortedFeatureRoutes() {
		recorder := site.request(route, true)
		if publicRoutes[route] {
			if recorder.Code != featureRoutes[route].refusal {
				t.Errorf("signed out, feature off: public %s = %d, want %d", route, recorder.Code, featureRoutes[route].refusal)
			}
			continue
		}
		if recorder.Code != http.StatusUnauthorized {
			t.Errorf("signed out, feature off: %s = %d, want 401", route, recorder.Code)
		}
	}
}

// The hub's verification is answered by its handler with every feature off: 404 for
// what this tenant did not ask for, never the feature middleware's answer.
func TestYouTubeHubVerificationHasNoFeature(t *testing.T) {
	// Only the hub's verification is requested here, and it calls no vendor.
	site := newRoutesTestSiteWith(t, allConnectedEnv(), func(c *container.Container) {
		c.YouTubeService = services.NewYouTubeService(c.Logger, nil, c.ConfigService, nil)
	})
	site.set(map[string]any{"ENABLE_YOUTUBE": false, "YOUTUBE_WEBHOOK_BASE": "https://backend.example.com"})

	topic := "https://www.youtube.com/xml/feeds/videos.xml?channel_id=UC1"
	path := "/api/v1/hooks/youtube?hub.mode=subscribe&hub.challenge=abc&hub.lease_seconds=60&hub.topic=" + strings.ReplaceAll(strings.ReplaceAll(topic, "?", "%3F"), "=", "%3D")
	recorder := httptest.NewRecorder()
	site.router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "abc" {
		t.Errorf("verification of this tenant's own topic = %d %q, want 200 abc", recorder.Code, recorder.Body.String())
	}

	recorder = httptest.NewRecorder()
	site.router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/hooks/youtube?hub.mode=unsubscribe&hub.challenge=abc&hub.topic=other", nil))
	if recorder.Code != http.StatusNotFound {
		t.Errorf("verification of an unsubscribe nobody asked for = %d, want 404", recorder.Code)
	}
}
