package services

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	mediapkg "github.com/AtRiskMedia/tractstack-go/internal/infrastructure/media"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
)

func strPtr(s string) *string { return &s }

// onePixelPNG is a valid 1x1 PNG.
func onePixelPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// brandMedia makes a media root holding the five brand assets named in current and
// returns it with the brand directory.
func brandMedia(t *testing.T) (media, brandDir string, current *types.BrandConfig) {
	t.Helper()
	media = filepath.Join(t.TempDir(), "media")
	brandDir = filepath.Join(media, "images", "brand")
	if err := os.MkdirAll(brandDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"logo.svg", "wordmark.png", "favicon.ico", "og-v1.png", "oglogo-v1.png"} {
		if err := os.WriteFile(filepath.Join(brandDir, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	current = &types.BrandConfig{
		Logo:     "/media/images/brand/logo.svg",
		Wordmark: "/media/images/brand/wordmark.png",
		Favicon:  "/media/images/brand/favicon.ico",
		OG:       "/media/images/brand/og-v1.png",
		OGLogo:   "/media/images/brand/oglogo-v1.png",
	}
	return media, brandDir, current
}

func sameBrandAssets(a, b *types.BrandConfig) bool {
	return a.Logo == b.Logo && a.Wordmark == b.Wordmark && a.Favicon == b.Favicon &&
		a.OG == b.OG && a.OGLogo == b.OGLogo && a.StylesVer == b.StylesVer
}

func assertBrandFiles(t *testing.T, brandDir string, want ...string) {
	t.Helper()
	for _, name := range want {
		if _, err := os.Stat(filepath.Join(brandDir, name)); err != nil {
			t.Errorf("%s: %v, want it kept", name, err)
		}
	}
}

// A brand save that omits the five asset fields keeps every file and every path.
func TestProcessBase64AssetsOmittedFieldKeepsFile(t *testing.T) {
	media, brandDir, current := brandMedia(t)
	service := NewConfigService(testsupport.QuietLogger(t))

	got, replaced, err := service.processBase64Assets(media, &BrandConfigUpdateRequest{}, current)
	if err != nil {
		t.Fatal(err)
	}
	service.RemoveBrandAssets(media, replaced)

	if len(replaced) != 0 {
		t.Errorf("replaced = %v, want none", replaced)
	}
	if !sameBrandAssets(got, current) {
		t.Errorf("asset paths changed: %+v", got)
	}
	assertBrandFiles(t, brandDir, "logo.svg", "wordmark.png", "favicon.ico", "og-v1.png", "oglogo-v1.png")
}

// A brand save that echoes the stored values keeps every file.
func TestProcessBase64AssetsUnchangedValueKeepsFile(t *testing.T) {
	media, brandDir, current := brandMedia(t)
	service := NewConfigService(testsupport.QuietLogger(t))
	request := &BrandConfigUpdateRequest{
		Logo:     strPtr(current.Logo),
		Wordmark: strPtr(current.Wordmark),
		Favicon:  strPtr(current.Favicon),
		OG:       strPtr(current.OG),
		OGLogo:   strPtr(current.OGLogo),
	}

	got, replaced, err := service.processBase64Assets(media, request, current)
	if err != nil {
		t.Fatal(err)
	}
	service.RemoveBrandAssets(media, replaced)

	if len(replaced) != 0 || !sameBrandAssets(got, current) {
		t.Errorf("replaced = %v, config = %+v; want nothing changed", replaced, got)
	}
	assertBrandFiles(t, brandDir, "logo.svg", "wordmark.png", "favicon.ico", "og-v1.png", "oglogo-v1.png")
}

// "" removes the asset: the path is cleared, and the file goes once the caller removes
// the returned paths (after the config is saved).
func TestProcessBase64AssetsEmptyFieldRemovesFile(t *testing.T) {
	media, brandDir, current := brandMedia(t)
	service := NewConfigService(testsupport.QuietLogger(t))
	request := &BrandConfigUpdateRequest{Logo: strPtr(""), OG: strPtr("")}

	got, replaced, err := service.processBase64Assets(media, request, current)
	if err != nil {
		t.Fatal(err)
	}
	if got.Logo != "" || got.OG != "" {
		t.Errorf("Logo = %q, OG = %q; want both cleared", got.Logo, got.OG)
	}
	// Nothing is removed before the caller says so.
	assertBrandFiles(t, brandDir, "logo.svg", "og-v1.png")

	service.RemoveBrandAssets(media, replaced)
	for _, name := range []string{"logo.svg", "og-v1.png"} {
		if _, err := os.Stat(filepath.Join(brandDir, name)); !os.IsNotExist(err) {
			t.Errorf("%s still there (err %v)", name, err)
		}
	}
	assertBrandFiles(t, brandDir, "wordmark.png", "favicon.ico", "oglogo-v1.png")
}

// A value that is neither empty nor the stored one is refused before anything is
// written, and a stored path outside images/brand is never removed.
func TestBrandAssetForeignPathRejected(t *testing.T) {
	media, brandDir, current := brandMedia(t)
	service := NewConfigService(testsupport.QuietLogger(t))
	outside := filepath.Join(filepath.Dir(media), "env.json")
	if err := os.WriteFile(outside, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, value := range []string{"/media/../env.json", "/media/images/brand/other.png", "../env.json", outside} {
		request := &BrandConfigUpdateRequest{Logo: strPtr(value)}
		_, _, err := service.processBase64Assets(media, request, current)
		if !errors.Is(err, ErrBrandAssetValue) {
			t.Errorf("LOGO %q: err = %v, want ErrBrandAssetValue", value, err)
		}
	}

	// A legacy stored value pointing outside the brand directory, cleared with "":
	// the field is cleared, the file stays.
	legacy := *current
	legacy.Logo = "/media/../env.json"
	_, replaced, err := service.processBase64Assets(media, &BrandConfigUpdateRequest{Logo: strPtr("")}, &legacy)
	if err != nil {
		t.Fatal(err)
	}
	service.RemoveBrandAssets(media, replaced)
	if _, err := os.Stat(outside); err != nil {
		t.Errorf("file outside the media root removed: %v", err)
	}
	assertBrandFiles(t, brandDir, "logo.svg", "wordmark.png", "favicon.ico", "og-v1.png", "oglogo-v1.png")
}

// An SVG favicon goes through the same sanitiser as the logo: the type, not the field,
// decides. Its file keeps the drawing and loses the script.
func TestBrandFaviconSVGIsSanitised(t *testing.T) {
	media, brandDir, current := brandMedia(t)
	service := NewConfigService(testsupport.QuietLogger(t))
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" onload="alert(1)"><script>alert(2)</script><foreignObject><p>x</p></foreignObject><rect width="16" height="16" fill="red"/></svg>`
	request := &BrandConfigUpdateRequest{FaviconBase64: "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg))}

	got, replaced, err := service.processBase64Assets(media, request, current)
	if err != nil {
		t.Fatal(err)
	}
	if got.Favicon != "/media/images/brand/favicon.svg" || len(replaced) != 1 || replaced[0] != current.Favicon {
		t.Fatalf("FAVICON = %q, replaced %v", got.Favicon, replaced)
	}
	data, err := os.ReadFile(filepath.Join(brandDir, "favicon.svg"))
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"script", "onload", "foreignObject", "alert"} {
		if strings.Contains(string(data), banned) {
			t.Errorf("favicon.svg contains %q: %s", banned, data)
		}
	}
	if !strings.Contains(string(data), `viewBox="0 0 16 16"`) || !strings.Contains(string(data), `fill="red"`) {
		t.Errorf("favicon.svg lost the drawing: %s", data)
	}

	// A favicon whose bytes are not what its data URL says is refused before any write.
	bad := &BrandConfigUpdateRequest{FaviconBase64: "data:image/x-icon;base64," + base64.StdEncoding.EncodeToString([]byte(svg))}
	if _, _, err := service.processBase64Assets(media, bad, current); !errors.Is(err, mediapkg.ErrInvalidImage) {
		t.Errorf("mismatched favicon: err = %v, want mediapkg.ErrInvalidImage", err)
	}
}
