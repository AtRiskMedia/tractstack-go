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
	}, NewConfigHandlers(services.NewConfigService(quietLogger(t)), nil, quietLogger(t)).UpdateBrandConfig)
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
