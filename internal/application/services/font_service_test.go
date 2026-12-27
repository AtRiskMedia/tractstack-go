package services

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/AtRiskMedia/tractstack-go/pkg/fonts"
)

type fontSite struct {
	*testing.T
	svc *FontService
	ctx *tenant.Context
}

func newFontSite(t *testing.T) *fontSite {
	t.Helper()
	previous, multi := config.BackendPath, config.EnableMultiTenant
	config.BackendPath, config.EnableMultiTenant = t.TempDir(), false
	t.Cleanup(func() { config.BackendPath, config.EnableMultiTenant = previous, multi })
	logger := testsupport.QuietLogger(t)
	site := &fontSite{T: t, svc: NewFontService(NewConfigService(logger), logger), ctx: &tenant.Context{
		TenantID: "fonts", Logger: logger,
		Config: &tenant.Config{TenantID: "fonts", BrandConfig: &types.BrandConfig{HomeSlug: "hello", StylesVer: 4000000000}},
	}}
	for name, content := range map[string]string{"css/custom.css": "body{}", "fonts/Inter-Regular.woff2": "inter"} {
		path := filepath.Join(tenant.MediaPath("fonts"), name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return site
}

func (s *fontSite) read(name string) string {
	data, err := os.ReadFile(filepath.Join(tenant.MediaPath("fonts"), name))
	if err != nil && !os.IsNotExist(err) {
		s.Fatal(err)
	}
	return string(data)
}

func (s *fontSite) files() []string {
	entries, err := os.ReadDir(fontsDir("fonts"))
	if err != nil {
		s.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func (s *fontSite) choose(choice FontChoice) *types.BrandFonts {
	s.Helper()
	chosen, err := s.svc.Choose(s.ctx, choice)
	if err != nil {
		s.Fatalf("%+v: %v", choice, err)
	}
	return chosen
}

// woff2 is the smallest file the check takes for a font.
func woff2(fill byte) []byte {
	data := bytes.Repeat([]byte{fill}, 100)
	copy(data, "wOF2")
	binary.BigEndian.PutUint32(data[8:], 100)
	return data
}

func TestCoreSetIsWhole(t *testing.T) {
	if len(fonts.Set.Pairs) != 10 {
		t.Errorf("%d pairs", len(fonts.Set.Pairs))
	}
	for _, family := range fonts.Set.Families {
		for _, face := range family.Faces {
			data, ok := fonts.Read(face.File)
			if !ok || checkFontFile(data) != nil || !fontRange.MatchString(face.Range) {
				t.Errorf("%s: %d bytes, range %q", face.File, len(data), face.Range)
			}
		}
	}
	for _, name := range []string{"../core.json", "anton-LICENSE.txt", "", "x"} {
		if _, ok := fonts.Read(name); ok {
			t.Errorf("%q is served", name)
		}
	}
	for _, pair := range fonts.Set.Pairs {
		heading, text := familyByID(pair.Heading, fonts.Set.Families), familyByID(pair.Text, fonts.Set.Families)
		if heading == nil || text == nil || headingWeight(heading, pair.HeadingWeight) != pair.HeadingWeight {
			t.Errorf("pair %+v names a font or weight that is not there", pair)
		}
	}
}

func TestChooseFonts(t *testing.T) {
	site := newFontSite(t)
	for _, pair := range fonts.Set.Pairs {
		before := site.ctx.Config.BrandConfig.StylesVer
		chosen := site.choose(FontChoice{Pair: pair.ID})
		css := site.read("css/fonts.css")
		for _, file := range fontCopyInCSS.FindAllString(css, -1) {
			if !strings.HasPrefix(site.read("fonts/"+file), "wOF2") {
				t.Errorf("%s: fonts.css names %s, which is not there", pair.ID, file)
			}
		}
		// Two ranges of the heading's one weight, two of each of the text's two.
		if n := strings.Count(css, "@font-face"); n != 6 || strings.Count(css, "font-weight: 1 1000;") != 2 || !strings.Contains(css, ".site-fonts {") {
			t.Errorf("%s: %d faces\n%s", pair.ID, n, css)
		}
		if chosen.Pair != pair.ID || chosen.HeadingWeight != pair.HeadingWeight || chosen.HeadingName == "" || *site.ctx.Config.BrandConfig.BrandFonts != *chosen {
			t.Errorf("%s: stored %+v", pair.ID, chosen)
		}
		if after := site.ctx.Config.BrandConfig.StylesVer; after <= before {
			t.Errorf("%s: STYLES_VER went from %d to %d", pair.ID, before, after)
		}
	}
	// This choice's six files, the six before them, which open pages still name, and Inter.
	if n := len(site.files()); n != 13 {
		t.Errorf("%d font files are kept: %v", n, site.files())
	}

	if chosen := site.choose(FontChoice{}); chosen != nil || site.ctx.Config.BrandConfig.BrandFonts != nil || site.read("css/fonts.css") != "" {
		t.Errorf("back to the site's own fonts: %+v, %q", chosen, site.read("css/fonts.css"))
	}
	site.choose(FontChoice{})
	if files := site.files(); len(files) != 1 || files[0] != "Inter-Regular.woff2" || site.read("css/custom.css") != "body{}" {
		t.Errorf("left behind: %v, custom.css %q", files, site.read("css/custom.css"))
	}
	for _, wrong := range []FontChoice{{Pair: "no-such"}, {Heading: "anton"}, {Heading: "anton", Text: "nope"}} {
		if _, err := site.svc.Choose(site.ctx, wrong); !errors.Is(err, ErrFontUnknown) {
			t.Errorf("%+v: %v", wrong, err)
		}
	}
}

func TestFontsOfASharedServer(t *testing.T) {
	site := newFontSite(t)
	config.EnableMultiTenant = true
	site.choose(FontChoice{Pair: "anton-epilogue"})
	if _, err := site.svc.Choose(site.ctx, FontChoice{Heading: "anton", Text: "inter"}); !errors.Is(err, ErrFontUnknown) {
		t.Errorf("families chosen one by one: %v", err)
	}
	if options, err := site.svc.Options(site.ctx); err != nil || options.CanAdd || options.Chosen.Pair != "anton-epilogue" {
		t.Errorf("options %+v, %v", options, err)
	}
}

func TestUploadFont(t *testing.T) {
	site := newFontSite(t)
	short := woff2(1)
	binary.BigEndian.PutUint32(short[8:], 99)
	for why, refused := range map[string]struct {
		name string
		data []byte
		want error
	}{
		"no name":          {" ", woff2(1), ErrFontName},
		"css in the name":  {"A'; } body {", woff2(1), ErrFontName},
		"a long name":      {strings.Repeat("a", 61), woff2(1), ErrFontName},
		"another file":     {"Mine", []byte("<svg onload=alert(1)>" + strings.Repeat(" ", 100)), ErrFontFile},
		"nothing":          {"Mine", nil, ErrFontFile},
		"a cut file":       {"Mine", short, ErrFontFile},
		"a file too large": {"Mine", make([]byte, MaxFontBytes+1), ErrFontSize},
	} {
		if _, err := site.svc.Upload(site.ctx, refused.name, refused.data); !errors.Is(err, refused.want) {
			t.Errorf("%s: %v, want %v", why, err, refused.want)
		}
	}

	mine, err := site.svc.Upload(site.ctx, "  Écriture  2 ", woff2(1))
	if err != nil || mine.Name != "Écriture 2" {
		t.Fatalf("%+v, %v", mine, err)
	}
	chosen := site.choose(FontChoice{Heading: "anton", Text: mine.ID})
	css := site.read("css/fonts.css")
	if chosen.TextName != "Écriture 2" || chosen.HeadingWeight != 400 || !strings.Contains(css, mine.Faces[0].File) || strings.Contains(css, "Écriture") {
		t.Errorf("%+v\n%s", chosen, css)
	}
	if err := site.svc.Remove(site.ctx, mine.ID); !errors.Is(err, ErrFontInUse) {
		t.Errorf("removed while in use: %v", err)
	}
	twin, _ := site.svc.Upload(site.ctx, "Twin", woff2(1))
	site.choose(FontChoice{Pair: "space-grotesk"})
	if err := site.svc.Remove(site.ctx, mine.ID); err != nil || site.read("fonts/"+twin.Faces[0].File) == "" {
		t.Errorf("removing one of two with the same file: %v", err)
	}
	if err := site.svc.Remove(site.ctx, twin.ID); err != nil || site.read("fonts/"+twin.Faces[0].File) != "" {
		t.Errorf("removing the last: %v", err)
	}
	for i := range maxAddedFonts {
		if _, err := site.svc.Upload(site.ctx, fmt.Sprint("Font ", i), woff2(byte(i))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := site.svc.Upload(site.ctx, "One more", woff2(1)); !errors.Is(err, ErrFontLimit) {
		t.Errorf("past the limit: %v", err)
	}
}

func TestFindAndInstallAFont(t *testing.T) {
	site := newFontSite(t)
	asked := 0
	broken := false
	library := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case broken:
			w.WriteHeader(http.StatusBadGateway)
		case r.URL.Path == "/list":
			asked++
			_, _ = w.Write([]byte(`[
				{"id":"lora","family":"Lora","subsets":["latin","latin-ext"],"weights":[400,500,600],"styles":["normal"],"category":"serif","license":"OFL-1.1"},
				{"id":"explora","family":"Explora","subsets":["latin"],"weights":[300],"styles":["normal"],"category":"handwriting","license":"OFL-1.1"},
				{"id":"lora-shop","family":"Lora Shop","subsets":["latin"],"weights":[400],"styles":["normal"],"category":"serif","license":"Commercial"},
				{"id":"../x","family":"Lora Path","subsets":["latin"],"weights":[400],"styles":["normal"],"category":"serif","license":"OFL-1.1"},
				{"id":"lora-ar","family":"Lora Arabic","subsets":["arabic"],"weights":[400],"styles":["normal"],"category":"serif","license":"OFL-1.1"}]`))
		case strings.HasSuffix(r.URL.Path, "/package.json"):
			_, _ = w.Write([]byte(`{"version":"5.1.2"}`))
		case strings.HasSuffix(r.URL.Path, ".css"):
			weight := strings.TrimSuffix(filepath.Base(r.URL.Path), ".css")
			_, _ = fmt.Fprintf(w, "@font-face { src: url(./files/lora-latin-ext-%[1]s-normal.woff2); unicode-range: U+0100-02BA; }\n@font-face { src: url(./files/lora-latin-%[1]s-normal.woff2); unicode-range: U+0000-00FF,U+0131; }", weight)
		case strings.HasSuffix(r.URL.Path, ".woff2"):
			_, _ = w.Write(woff2(byte(len(r.URL.Path))))
		}
	}))
	defer library.Close()
	site.svc.web.Hosts = nil
	site.svc.web.ForTest(library.Client().Transport.(*http.Transport).TLSClientConfig)
	site.svc.api, site.svc.cdn = library.URL+"/list", library.URL+"/"

	found, err := site.svc.Find(t.Context(), "LORA")
	if err != nil || len(found) != 2 || found[0].ID != "lora" || found[1].ID != "explora" {
		t.Fatalf("found %+v, %v", found, err)
	}
	if found, _ := site.svc.Find(t.Context(), " "); len(found) != 0 || asked != 1 {
		t.Errorf("an empty search found %d; the list was read %d times", len(found), asked)
	}
	lora, err := site.svc.Install(t.Context(), site.ctx, "lora")
	if err != nil || len(lora.Faces) != 4 || lora.Faces[0].Range != "U+0000-00FF,U+0131" || lora.Faces[2].Weight != 600 || lora.Generic != "serif" {
		t.Fatalf("installed %+v, %v", lora, err)
	}
	if chosen := site.choose(FontChoice{Heading: lora.ID, Text: lora.ID}); chosen.HeadingWeight != 600 {
		t.Errorf("chosen %+v", chosen)
	}
	if css := site.read("css/fonts.css"); strings.Count(css, "@font-face") != 6 || !strings.Contains(css, "'Font-Main', serif;") {
		t.Errorf("fonts.css\n%s", css)
	}
	if again, err := site.svc.Install(t.Context(), site.ctx, "lora"); err != nil || again.ID != lora.ID {
		t.Errorf("installed twice: %+v, %v", again, err)
	}
	for _, id := range []string{"lora-shop", "../x", "none"} {
		if _, err := site.svc.Install(t.Context(), site.ctx, id); !errors.Is(err, ErrFontUnknown) {
			t.Errorf("%s: %v", id, err)
		}
	}
	broken = true
	if _, err := site.svc.Install(t.Context(), site.ctx, "explora"); !errors.Is(err, ErrFontSource) {
		t.Errorf("with the library down: %v", err)
	}
	if options, _ := site.svc.Options(site.ctx); len(options.Added) != 1 {
		t.Errorf("added %+v", options.Added)
	}
}

func TestPairCSS(t *testing.T) {
	css := PairCSS("anton-epilogue", "/x/")
	if strings.Contains(css, "../fonts/") || !strings.Contains(css, "url('/x/anton-latin-400-normal.woff2')") || !strings.Contains(css, "Site-Text") {
		t.Errorf("css: %s", css)
	}
	if PairCSS("none", "/x/") != "" {
		t.Error("an unknown pair has css")
	}
}
