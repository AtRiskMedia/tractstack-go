package handlers

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

func quietLogger(t *testing.T) *logging.ChanneledLogger {
	t.Helper()
	loggerConfig := logging.DefaultLoggerConfig()
	loggerConfig.OutputToFile = false
	loggerConfig.OutputToConsole = false
	logger, err := logging.NewChanneledLogger(loggerConfig)
	if err != nil {
		t.Fatal(err)
	}
	return logger
}

// tempBackend points config.BackendPath at a temp folder holding config/default.
func tempBackend(t *testing.T) string {
	t.Helper()
	previous := config.BackendPath
	config.BackendPath = t.TempDir()
	t.Cleanup(func() { config.BackendPath = previous })
	dir := filepath.Join(config.BackendPath, "config", "default")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func smallPNGDataURL(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func serve(router *gin.Engine, method, target, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

// readOnly makes dir read-only for the rest of the test.
func readOnly(t *testing.T, dir string) {
	t.Helper()
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
}

// The email template routes, on an engine built as routes.go builds it, answer 400
// for a dot-dot category or template, raw or percent-encoded, and write nothing.
func TestEmailTemplateRoutesRejectDotDot(t *testing.T) {
	dir := tempBackend(t)
	envPath := filepath.Join(dir, "env.json")
	if err := os.WriteFile(envPath, []byte(`{"JWT_SECRET":"keep"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	logger := quietLogger(t)
	handlers := NewEmailTemplateHandlers(services.NewEmailTemplateService(tenant.NewLocalEmailConfigLoader(), logger), logger)
	router := gin.Default()
	tenantCtx := &tenant.Context{TenantID: "default", Config: &tenant.Config{TenantID: "default", BrandConfig: nil}}
	group := router.Group("/api/v1/emails", func(c *gin.Context) { c.Set("tenant", tenantCtx) })
	group.GET("/templates/:category/:template", handlers.HandleGetTemplate)
	group.POST("/templates/:category/:template", handlers.HandleSaveTemplate)

	body := `{"subject":"x","blocks":[]}`
	for _, target := range []string{
		"/api/v1/emails/templates/../env",
		"/api/v1/emails/templates/%2e%2e/env",
		"/api/v1/emails/templates/system/..",
		"/api/v1/emails/templates/system/%2e%2e",
		"/api/v1/emails/templates/System/env",
	} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			recorder := serve(router, method, target, body)
			if recorder.Code != http.StatusBadRequest {
				t.Errorf("%s %s = %d, want 400: %s", method, target, recorder.Code, recorder.Body.String())
			}
		}
	}
	data, err := os.ReadFile(envPath)
	if err != nil || string(data) != `{"JWT_SECRET":"keep"}` {
		t.Fatalf("env.json = %q, %v; want it unchanged", data, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "emails")); !os.IsNotExist(err) {
		t.Errorf("emails folder created by a refused request (err %v)", err)
	}
}

func imageFileRouter(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	handlers := NewImageFileHandlers(nil, quietLogger(t))
	router := gin.New()
	tenantCtx := &tenant.Context{TenantID: "default", Config: &tenant.Config{TenantID: "default"}}
	setTenant := func(c *gin.Context) { c.Set("tenant", tenantCtx) }
	router.POST("/nodes/images/og", setTenant, handlers.UploadOGImage)
	router.POST("/nodes/files/create", setTenant, handlers.CreateFile)
	return router
}

// An OG upload whose node id is not a plain id is refused before anything is written.
func TestUploadOGImageRejectsUnsafeNodeID(t *testing.T) {
	tempBackend(t)
	router := imageFileRouter(t)
	data := smallPNGDataURL(t)
	for _, filename := range []string{"../../b/custom/x-1.png", "../x-1.png", "a/b-1.png", ".-1.png", "-1.png"} {
		body, _ := json.Marshal(map[string]string{"data": data, "filename": filename})
		recorder := serve(router, http.MethodPost, "/nodes/images/og", string(body))
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("filename %q = %d, want 400: %s", filename, recorder.Code, recorder.Body.String())
		}
	}
	var written []string
	_ = filepath.Walk(config.BackendPath, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			written = append(written, path)
		}
		return nil
	})
	if len(written) != 0 {
		t.Errorf("refused uploads wrote %v", written)
	}
}

// A failed image write answers with a generic message: the body does not carry the
// server's file paths.
func TestImageHandlerErrorsHaveNoPaths(t *testing.T) {
	dir := tempBackend(t)
	media := filepath.Join(dir, "media")
	if err := os.MkdirAll(media, 0o755); err != nil {
		t.Fatal(err)
	}
	readOnly(t, media)
	router := imageFileRouter(t)
	data := smallPNGDataURL(t)

	ogBody, _ := json.Marshal(map[string]string{"data": data, "filename": "01JABCDEFGHJKMNPQRSTVWXYZ0-1.png"})
	fileBody, _ := json.Marshal(map[string]string{"base64Data": data})
	for _, request := range []struct{ target, body string }{
		{"/nodes/images/og", string(ogBody)},
		{"/nodes/files/create", string(fileBody)},
	} {
		recorder := serve(router, http.MethodPost, request.target, request.body)
		if recorder.Code != http.StatusInternalServerError {
			t.Errorf("%s = %d, want 500: %s", request.target, recorder.Code, recorder.Body.String())
		}
		if strings.Contains(recorder.Body.String(), config.BackendPath) || strings.Contains(recorder.Body.String(), "permission denied") {
			t.Errorf("%s body leaks the error: %s", request.target, recorder.Body.String())
		}
	}
}

// A failed brand save answers with a generic message, and a foreign asset path is a
// 400 that names the field, not a path.
func TestBrandUpdateErrorsHaveNoPaths(t *testing.T) {
	site := newFeaturesTestSite(t, devLikeEnv(), devLikeBrand())
	if recorder := site.do(http.MethodGet, "/config/brand", ""); recorder.Code != http.StatusOK {
		t.Fatalf("GET /config/brand = %d", recorder.Code)
	}

	recorder := site.do(http.MethodPut, "/config/brand", `{"LOGO":"/media/../env.json"}`)
	if recorder.Code != http.StatusBadRequest || strings.Contains(recorder.Body.String(), "env.json") {
		t.Errorf("foreign LOGO = %d: %s; want 400 without the path", recorder.Code, recorder.Body.String())
	}

	readOnly(t, site.dir)
	body, _ := json.Marshal(map[string]string{"LOGO_BASE64": smallPNGDataURL(t)})
	recorder = site.do(http.MethodPut, "/config/brand", string(body))
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("PUT /config/brand = %d, want 500: %s", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), config.BackendPath) || strings.Contains(recorder.Body.String(), "permission denied") {
		t.Errorf("body leaks the error: %s", recorder.Body.String())
	}
}

// The social-image cleanup works under BackendPath, not the working directory, and
// refuses a stored path outside the tenant's images/og.
func TestSocialImageCleanupUsesBackendPath(t *testing.T) {
	dir := tempBackend(t)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(config.BackendPath, cwd) {
		t.Fatal("BackendPath must differ from the working directory")
	}
	og := filepath.Join(dir, "media", "images", "og")
	thumbs := filepath.Join(dir, "media", "images", "thumbs")
	for _, path := range []string{
		filepath.Join(og, "node1-1.png"),
		filepath.Join(thumbs, "node1-1_1200px.webp"),
		filepath.Join(thumbs, "node1-1_600px.webp"),
		filepath.Join(thumbs, "node1-1_300px.webp"),
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	oldPath, newPath := "/media/images/og/node1-1.png", "/media/images/og/node1-2.png"
	cleaned, err := cleanupReplacedSocialImage("default", &oldPath, &newPath)
	if !cleaned || err != nil {
		t.Fatalf("cleaned %v, err %v", cleaned, err)
	}
	entries, _ := os.ReadDir(og)
	thumbEntries, _ := os.ReadDir(thumbs)
	if len(entries) != 0 || len(thumbEntries) != 0 {
		t.Errorf("left %d originals and %d thumbnails", len(entries), len(thumbEntries))
	}

	envPath := filepath.Join(dir, "env.json")
	if err := os.WriteFile(envPath, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	traversal, empty := "/media/images/og/../../../env.json", ""
	if cleaned, err := cleanupReplacedSocialImage("default", &traversal, &empty); !cleaned || err == nil {
		t.Errorf("traversal: cleaned %v, err %v; want refused", cleaned, err)
	}
	if _, err := os.Stat(envPath); err != nil {
		t.Errorf("env.json removed: %v", err)
	}

	// No new value sent, or the same file name: nothing to clean up.
	if cleaned, _ := cleanupReplacedSocialImage("default", &oldPath, nil); cleaned {
		t.Error("cleanup without a new value")
	}
	same := "/media/images/og/node1-1.png"
	if cleaned, _ := cleanupReplacedSocialImage("default", &oldPath, &same); cleaned {
		t.Error("cleanup with the same file")
	}
}

func TestSocialImagePathRule(t *testing.T) {
	dir := tempBackend(t)
	if err := os.MkdirAll(filepath.Join(dir, "media", "images", "og"), 0o755); err != nil {
		t.Fatal(err)
	}
	stored := "/images/og/legacy-1.png"
	for _, value := range []string{"", "/media/images/og/01JABC-1.png", stored} {
		if err := checkSocialImagePath("default", &value, &stored); err != nil {
			t.Errorf("%q refused: %v", value, err)
		}
	}
	if err := checkSocialImagePath("default", nil, &stored); err != nil {
		t.Errorf("nil refused: %v", err)
	}
	for _, value := range []string{
		"/media/images/og/../../env.json",
		"/media/images/brand/logo.svg",
		"/images/og/new-1.png",
		"../../env.json",
		"/etc/passwd",
		"https://example.com/a.png",
	} {
		if err := checkSocialImagePath("default", &value, &stored); err == nil {
			t.Errorf("%q accepted", value)
		}
	}
}

// The branding page's save: it sends back what GET /config/brand/full returned (all five
// asset paths, empty upload fields) with one field changed. The save succeeds, the
// asset paths stay, and every asset file stays.
func TestBrandSaveEchoKeepsAssets(t *testing.T) {
	brand := devLikeBrand()
	assets := map[string]string{
		"LOGO":     "/media/images/brand/logo.svg",
		"WORDMARK": "/media/images/brand/wordmark.svg",
		"FAVICON":  "/media/images/brand/favicon.ico",
		"OG":       "/media/images/brand/og-v1766206989.png",
		"OGLOGO":   "/media/images/brand/oglogo-v1759258333.png",
	}
	for key, value := range assets {
		brand[key] = value
	}
	brand["SLOGAN"] = "Build Smart Tracts"
	site := newFeaturesTestSite(t, devLikeEnv(), brand)
	brandDir := filepath.Join(site.dir, "media", "images", "brand")
	if err := os.MkdirAll(brandDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, value := range assets {
		if err := os.WriteFile(filepath.Join(brandDir, filepath.Base(value)), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	recorder := site.do(http.MethodGet, "/config/brand/full", "")
	var payload map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	payload["SLOGAN"] = "Build Smart Tracts (plan 12)"
	for _, key := range []string{"LOGO_BASE64", "WORDMARK_BASE64", "OG_BASE64", "OGLOGO_BASE64", "FAVICON_BASE64"} {
		payload[key] = ""
	}
	body, _ := json.Marshal(payload)
	if recorder := site.do(http.MethodPut, "/config/brand", string(body)); recorder.Code != http.StatusOK {
		t.Fatalf("PUT /config/brand = %d: %s", recorder.Code, recorder.Body.String())
	}

	saved := site.readJSON("brand.json")
	if saved["SLOGAN"] != "Build Smart Tracts (plan 12)" {
		t.Errorf("SLOGAN = %v", saved["SLOGAN"])
	}
	for key, value := range assets {
		if saved[key] != value {
			t.Errorf("%s = %v, want %s", key, saved[key], value)
		}
		if _, err := os.Stat(filepath.Join(brandDir, filepath.Base(value))); err != nil {
			t.Errorf("%s file: %v", key, err)
		}
	}
}

// Every upload route answers 400 "unsupported or invalid image data" for a type that
// does not match the bytes, too many bytes or too many pixels, and writes nothing.
func TestImageUploadRefusalsAre400(t *testing.T) {
	site := newFeaturesTestSite(t, devLikeEnv(), devLikeBrand())
	logger := quietLogger(t)
	imageHandlers := NewImageFileHandlers(nil, logger)
	resourceHandlers := NewResourceHandlers(nil, nil, logger)
	tenantCtx := &tenant.Context{TenantID: "default", Config: &tenant.Config{TenantID: "default"}}
	setTenant := func(c *gin.Context) { c.Set("tenant", tenantCtx) }
	site.router.POST("/nodes/images/og", setTenant, imageHandlers.UploadOGImage)
	site.router.POST("/nodes/files/create", setTenant, imageHandlers.CreateFile)
	site.router.POST("/nodes/resources/create", setTenant, resourceHandlers.CreateResource)

	// A 1x1 PNG whose header claims 20000x1 pixels (IHDR CRC recomputed).
	var tall bytes.Buffer
	if err := png.Encode(&tall, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	wide := tall.Bytes()
	binary.BigEndian.PutUint32(wide[16:20], 20000)
	binary.BigEndian.PutUint32(wide[29:33], crc32.ChecksumIEEE(wide[12:29]))
	big := make([]byte, 10<<20+1)
	copy(big, wide)

	for name, data := range map[string]string{
		"mismatch": "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("<html><script>alert(1)</script></html>")),
		"pixels":   "data:image/png;base64," + base64.StdEncoding.EncodeToString(wide),
		"bytes":    "data:image/png;base64," + base64.StdEncoding.EncodeToString(big),
	} {
		og, _ := json.Marshal(map[string]string{"data": data, "filename": "01JABCDEFGHJKMNPQRSTVWXYZ0-1.png"})
		file, _ := json.Marshal(map[string]string{"base64Data": data})
		resource, _ := json.Marshal(map[string]any{"title": "R", "slug": "r", "oneliner": "x", "categorySlug": "people", "optionsPayload": map[string]any{"image": data}})
		brand, _ := json.Marshal(map[string]string{"LOGO_BASE64": data})
		for _, request := range []struct{ method, target, body string }{
			{http.MethodPost, "/nodes/images/og", string(og)},
			{http.MethodPost, "/nodes/files/create", string(file)},
			{http.MethodPost, "/nodes/resources/create", string(resource)},
			{http.MethodPut, "/config/brand", string(brand)},
		} {
			recorder := site.do(request.method, request.target, request.body)
			if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "unsupported or invalid image data") {
				t.Errorf("%s %s = %d: %s; want 400 unsupported or invalid image data", name, request.target, recorder.Code, recorder.Body.String())
			}
		}
	}
	if _, err := os.Stat(filepath.Join(site.dir, "media", "images", "og")); !os.IsNotExist(err) {
		t.Errorf("a refused upload wrote media (err %v)", err)
	}
}
