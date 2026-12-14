package tenant

import (
	"os"
	"path/filepath"
	"testing"

	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// A schedule with no Max Duration value (no brand.json, no SCHEDULING, SCHEDULING null
// or without the key) loads 180; a stored 0 (no limit) and a stored value stay.
func TestLoadBrandConfigMaxLengthDefault(t *testing.T) {
	previous := pkgconfig.BackendPath
	pkgconfig.BackendPath = t.TempDir()
	t.Cleanup(func() { pkgconfig.BackendPath = previous })

	tenantDir := filepath.Join(pkgconfig.BackendPath, "config", "default")
	if err := os.MkdirAll(tenantDir, 0o755); err != nil {
		t.Fatal(err)
	}
	brandPath := filepath.Join(tenantDir, "brand.json")

	brand, err := LoadBrandConfig("default")
	if err != nil {
		t.Fatal(err)
	}
	if got := brand.Scheduling.MaxLengthMinutes; got != DefaultMaxLengthMinutes {
		t.Errorf("no brand.json: %d, want %d", got, DefaultMaxLengthMinutes)
	}

	for _, c := range []struct {
		name, body string
		want       int
	}{
		{"no SCHEDULING", `{"THEME":"light-bold"}`, DefaultMaxLengthMinutes},
		{"SCHEDULING null", `{"SCHEDULING":null}`, DefaultMaxLengthMinutes},
		{"no maxLengthMinutes", `{"SCHEDULING":{"timezone":"UTC","bufferGapsMinutes":15}}`, DefaultMaxLengthMinutes},
		{"stored 0", `{"SCHEDULING":{"maxLengthMinutes":0}}`, 0},
		{"stored 90", `{"SCHEDULING":{"maxLengthMinutes":90}}`, 90},
	} {
		if err := os.WriteFile(brandPath, []byte(c.body), 0o644); err != nil {
			t.Fatal(err)
		}
		brand, err := LoadBrandConfig("default")
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := brand.Scheduling.MaxLengthMinutes; got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

// A site that never chose a language (no brand.json, no SITE_LANG, an empty one) loads
// English; a stored language stays.
func TestLoadBrandConfigSiteLangDefault(t *testing.T) {
	previous := pkgconfig.BackendPath
	pkgconfig.BackendPath = t.TempDir()
	t.Cleanup(func() { pkgconfig.BackendPath = previous })

	tenantDir := filepath.Join(pkgconfig.BackendPath, "config", "default")
	if err := os.MkdirAll(tenantDir, 0o755); err != nil {
		t.Fatal(err)
	}
	brandPath := filepath.Join(tenantDir, "brand.json")

	brand, err := LoadBrandConfig("default")
	if err != nil {
		t.Fatal(err)
	}
	if brand.SiteLang != "en" {
		t.Errorf("no brand.json: %q, want en", brand.SiteLang)
	}

	for _, c := range []struct{ name, body, want string }{
		{"no SITE_LANG", `{"THEME":"light-bold"}`, "en"},
		{"empty SITE_LANG", `{"SITE_LANG":""}`, "en"},
		{"stored fr-CA", `{"SITE_LANG":"fr-CA"}`, "fr-CA"},
	} {
		if err := os.WriteFile(brandPath, []byte(c.body), 0o644); err != nil {
			t.Fatal(err)
		}
		brand, err := LoadBrandConfig("default")
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if brand.SiteLang != c.want {
			t.Errorf("%s: %q, want %s", c.name, brand.SiteLang, c.want)
		}
	}
}
