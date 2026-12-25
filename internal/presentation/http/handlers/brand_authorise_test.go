package handlers

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	"github.com/gin-gonic/gin"
)

const brandTestColours = "10120d,fcfcfc,f58333,c8df8c,293f58,a7b1b7,393d34,e3e3e3"

// brandTestSite is the features harness with a site's brand, its logo file and a
// custom.css carrying the eight brand colours.
func brandTestSite(t *testing.T) (*featuresTestSite, string, string) {
	t.Helper()
	brand := devLikeBrand()
	brand["SITE_INIT"] = true
	brand["SITE_URL"] = "http://localhost:4321"
	brand["SLOGAN"] = "Build Smart Tracts"
	brand["THEME"] = "light-bold"
	brand["BRAND_COLOURS"] = brandTestColours
	brand["LOGO"] = "/media/images/brand/logo.svg"
	site := newFeaturesTestSite(t, devLikeEnv(), brand)

	brandDir := filepath.Join(site.dir, "media", "images", "brand")
	cssPath := filepath.Join(site.dir, "media", "css", "custom.css")
	for _, dir := range []string{brandDir, filepath.Dir(cssPath)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(brandDir, "logo.svg"), []byte("<svg/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	var css strings.Builder
	for i, colour := range strings.Split(brandTestColours, ",") {
		css.WriteString("--brand-" + string(rune('1'+i)) + ": #" + colour + ";\n")
	}
	if err := os.WriteFile(cssPath, []byte(css.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return site, brandDir, cssPath
}

// The branding page's save as an editor sends: the whole stored config back, here with
// the admin-only SITE_URL changed alongside a new slogan, colours and logo upload.
func editorTakeoverBody(t *testing.T, site *featuresTestSite) string {
	t.Helper()
	payload := site.readJSON("brand.json")
	payload["SITE_INIT"] = true
	payload["SLOGAN"] = "Build Smart Tracts smoke"
	payload["BRAND_COLOURS"] = "000000,fcfcfc,f58333,c8df8c,293f58,a7b1b7,393d34,e3e3e3"
	payload["LOGO_BASE64"] = smallPNGDataURL(t)
	payload["SITE_URL"] = "https://attacker.example"
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func listDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestUpdateBrandConfig_EditorForbidden_NothingWritten(t *testing.T) {
	site, brandDir, cssPath := brandTestSite(t)
	site.principal = &services.AdminPrincipal{Role: "editor", Username: "smoke-editor"}
	brandBefore, _ := os.ReadFile(filepath.Join(site.dir, "brand.json"))
	cssBefore, _ := os.ReadFile(cssPath)
	filesBefore := strings.Join(listDir(t, brandDir), ",")

	body := editorTakeoverBody(t, site)
	recorder := site.do(http.MethodPut, "/config/brand", body)
	if recorder.Code != http.StatusForbidden || !strings.Contains(recorder.Body.String(), "SITE_URL") {
		t.Fatalf("editor changing SITE_URL = %d %s; want 403 naming SITE_URL", recorder.Code, recorder.Body.String())
	}
	brandAfter, _ := os.ReadFile(filepath.Join(site.dir, "brand.json"))
	cssAfter, _ := os.ReadFile(cssPath)
	if string(brandAfter) != string(brandBefore) {
		t.Error("brand.json changed")
	}
	if string(cssAfter) != string(cssBefore) {
		t.Error("custom.css changed")
	}
	if files := strings.Join(listDir(t, brandDir), ","); files != filesBefore {
		t.Errorf("brand images = %s, want %s", files, filesBefore)
	}

	// The published config is not swapped either.
	cfg, err := tenant.LoadTenantConfig("default", nil)
	if err != nil {
		t.Fatal(err)
	}
	tenantCtx := &tenant.Context{TenantID: "default", Config: cfg}
	brandPointer := cfg.BrandConfig
	router := gin.New()
	router.PUT("/config/brand", func(c *gin.Context) {
		c.Set("tenant", tenantCtx)
		setPrincipal(c, site.principal)
	}, NewConfigHandlers(services.NewConfigService(testsupport.QuietLogger(t)), nil, nil, testsupport.QuietLogger(t)).UpdateBrandConfig)
	if recorder := serve(router, http.MethodPut, "/config/brand", body); recorder.Code != http.StatusForbidden {
		t.Fatalf("second router = %d", recorder.Code)
	}
	if tenantCtx.Config != cfg || tenantCtx.Config.BrandConfig != brandPointer {
		t.Error("the in-memory brand config was replaced")
	}

	// The same editor's save without the SITE_URL change goes through.
	var payload map[string]any
	_ = json.Unmarshal([]byte(body), &payload)
	payload["SITE_URL"] = "http://localhost:4321"
	allowed, _ := json.Marshal(payload)
	if recorder := site.do(http.MethodPut, "/config/brand", string(allowed)); recorder.Code != http.StatusOK {
		t.Fatalf("editor save without admin fields = %d %s", recorder.Code, recorder.Body.String())
	}
	if saved := site.readJSON("brand.json"); saved["SLOGAN"] != "Build Smart Tracts smoke" || saved["SITE_URL"] != "http://localhost:4321" {
		t.Errorf("saved SLOGAN %v, SITE_URL %v", saved["SLOGAN"], saved["SITE_URL"])
	}

	// A refused value is a 400 before anything is written.
	cssBefore, _ = os.ReadFile(cssPath)
	if recorder := site.do(http.MethodPut, "/config/brand", `{"THEME":"Default","BRAND_COLOURS":"111111,fcfcfc,f58333,c8df8c,293f58,a7b1b7,393d34,e3e3e3"}`); recorder.Code != http.StatusBadRequest {
		t.Errorf("invalid THEME = %d %s, want 400", recorder.Code, recorder.Body.String())
	}
	if cssAfter, _ := os.ReadFile(cssPath); string(cssAfter) != string(cssBefore) {
		t.Error("a refused update rewrote custom.css")
	}
}

// The site language is English until it is set; an editor's save stores it and both
// brand answers carry it; a value that is not a language tag is a 400.
func TestUpdateBrandConfig_SiteLang(t *testing.T) {
	site, _, _ := brandTestSite(t)
	site.principal = &services.AdminPrincipal{Role: "editor", Username: "smoke-editor"}
	siteLang := func(path string) any {
		var answer map[string]any
		if err := json.Unmarshal(site.do(http.MethodGet, path, "").Body.Bytes(), &answer); err != nil {
			t.Fatal(err)
		}
		return answer["SITE_LANG"]
	}
	if got := siteLang("/config/brand"); got != "en" {
		t.Errorf("public SITE_LANG before any save = %v, want en", got)
	}
	if got := siteLang("/config/brand/full"); got != "en" {
		t.Errorf("full SITE_LANG before any save = %v, want en", got)
	}

	if recorder := site.do(http.MethodPut, "/config/brand", `{"SITE_LANG":"fr-CA"}`); recorder.Code != http.StatusOK {
		t.Fatalf("editor setting SITE_LANG = %d %s", recorder.Code, recorder.Body.String())
	}
	if saved := site.readJSON("brand.json"); saved["SITE_LANG"] != "fr-CA" {
		t.Errorf("saved SITE_LANG = %v, want fr-CA", saved["SITE_LANG"])
	}
	if got := siteLang("/config/brand"); got != "fr-CA" {
		t.Errorf("public SITE_LANG = %v, want fr-CA", got)
	}
	if got := siteLang("/config/brand/full"); got != "fr-CA" {
		t.Errorf("full SITE_LANG = %v, want fr-CA", got)
	}

	recorder := site.do(http.MethodPut, "/config/brand", `{"SITE_LANG":"french"}`)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "SITE_LANG") {
		t.Errorf("invalid SITE_LANG = %d %s, want 400 naming SITE_LANG", recorder.Code, recorder.Body.String())
	}
	if saved := site.readJSON("brand.json"); saved["SITE_LANG"] != "fr-CA" {
		t.Errorf("SITE_LANG after a refused save = %v, want fr-CA", saved["SITE_LANG"])
	}
}

// GET /config/brand carries only what public pages, blades and /sandbox read; the
// full config, with every flag, is on /config/brand/full.
func TestGetBrandConfig_PublicSubsetOnly(t *testing.T) {
	brand := devLikeBrand()
	brand["KNOWN_RESOURCES"] = map[string]any{"people": map[string]any{}}
	brand["SHOW_SHOPIFY_HELPER"] = true
	brand["SCHEDULING"] = map[string]any{"timezone": "America/Toronto", "bufferGapsMinutes": 15, "maxLengthMinutes": 60,
		"allowRemote": true, "remoteOnly": false, "businessHours": map[string]any{"mon": map[string]any{"start": "09:00", "end": "17:00"}}}
	brand["DESIGN_LIBRARY"] = []any{map[string]any{"category": "c", "title": "t"}}
	site := newFeaturesTestSite(t, devLikeEnv(), brand)
	site.writeJSON("env.json", func() map[string]any { e := devLikeEnv(); e["HYDRATION_TOKEN"] = "hydrate-me"; return e }())

	recorder := site.do(http.MethodGet, "/config/brand", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /config/brand = %d", recorder.Code)
	}
	var public map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &public); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"ADMIN_EMAIL", "ADMIN_EMAIL_NAME", "KNOWN_RESOURCES", "HAS_HYDRATION_TOKEN", "SHOW_SHOPIFY_HELPER",
		"TRACTSTACK_HOME_SLUG", "HAS_SHOPIFY", "HAS_YOUTUBE", "HAS_CALENDAR", "FEATURE_VIDEO"} {
		if _, ok := public[key]; ok {
			t.Errorf("public response carries %s", key)
		}
	}
	for _, key := range []string{"SITE_INIT", "HOME_SLUG", "SITE_URL", "SITE_LANG", "STYLES_VER", "FAVICON", "OG", "OGLOGO", "OGTITLE",
		"OGAUTHOR", "OGDESC", "OGCARD_BG", "OGCARD_TEXT", "OGCARD_LOGO", "GTAG", "LOGO", "WORDMARK", "WORDMARK_MODE", "FOOTER", "SOCIALS", "SLOGAN", "THEME", "OPEN_DEMO",
		"BRAND_COLOURS", "DESIGN_LIBRARY", "HAS_AAI", "HAS_LLM", "HAS_BUNNY", "HAS_RESEND", "HAS_YOUTUBE_CHANNEL", "HAS_YOUTUBE_LIVE",
		"FEATURE_STORE", "FEATURE_BOOKINGS", "FEATURE_YOUTUBE", "FEATURE_YOUTUBE_VIEWS", "SCHEDULING"} {
		if _, ok := public[key]; !ok {
			t.Errorf("public response lacks %s", key)
		}
	}
	scheduling, _ := public["SCHEDULING"].(map[string]any)
	if len(scheduling) != 3 || scheduling["maxLengthMinutes"] != float64(60) || scheduling["allowRemote"] != true {
		t.Errorf("public SCHEDULING = %v, want maxLengthMinutes, allowRemote, remoteOnly only", scheduling)
	}

	var full map[string]any
	if err := json.Unmarshal(site.do(http.MethodGet, "/config/brand/full", "").Body.Bytes(), &full); err != nil {
		t.Fatal(err)
	}
	if full["ADMIN_EMAIL"] != "a@example.com" || full["KNOWN_RESOURCES"] == nil || full["SHOW_SHOPIFY_HELPER"] != true {
		t.Errorf("full response lacks the editor fields: %v", full)
	}
	if fullScheduling, _ := full["SCHEDULING"].(map[string]any); fullScheduling["timezone"] != "America/Toronto" {
		t.Errorf("full SCHEDULING = %v", full["SCHEDULING"])
	}
	if _, ok := full["HAS_HYDRATION_TOKEN"]; ok {
		t.Error("full response carries HAS_HYDRATION_TOKEN")
	}
}
