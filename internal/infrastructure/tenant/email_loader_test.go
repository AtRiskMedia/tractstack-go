package tenant

import (
	"os"
	"path/filepath"
	"testing"

	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// The loader reads and writes only under config/<tenant>/emails (and reads the
// pkg/emails fallback): a category or file name that leaves it is refused, and
// env.json is never read or replaced.
func TestEmailLoaderRefusesEscape(t *testing.T) {
	previous := pkgconfig.BackendPath
	pkgconfig.BackendPath = t.TempDir()
	t.Cleanup(func() { pkgconfig.BackendPath = previous })

	tenantDir := filepath.Join(pkgconfig.BackendPath, "config", "default")
	envPath := filepath.Join(tenantDir, "env.json")
	if err := os.MkdirAll(tenantDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(envPath, []byte(`{"JWT_SECRET":"keep"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	loader := NewLocalEmailConfigLoader()
	payload := []byte(`{"subject":"x","blocks":[]}`)
	for _, c := range []struct{ category, filename string }{
		{"..", "env.json"},
		{"../..", "default/env.json"},
		{"system", "../../env.json"},
		{"x/../..", "env.json"},
		{".", "env.json"},
		{"", "env.json"},
		{"system", ""},
		{"/etc", "passwd"},
	} {
		if err := loader.WriteTemplate("default", c.category, c.filename, payload); err == nil {
			t.Errorf("WriteTemplate(%q, %q) accepted", c.category, c.filename)
		}
		if data, err := loader.ReadTemplate("default", c.category, c.filename); err == nil {
			t.Errorf("ReadTemplate(%q, %q) = %s", c.category, c.filename, data)
		}
	}
	data, err := os.ReadFile(envPath)
	if err != nil || string(data) != `{"JWT_SECRET":"keep"}` {
		t.Fatalf("env.json = %q, %v; want it unchanged", data, err)
	}

	// A valid template still round-trips, and a tenant without an emails folder
	// still reads (it falls back).
	if err := loader.WriteTemplate("default", "system", "custom.json", payload); err != nil {
		t.Fatal(err)
	}
	if data, err := loader.ReadTemplate("default", "system", "custom.json"); err != nil || string(data) != string(payload) {
		t.Errorf("round trip: %q, %v", data, err)
	}
	if _, err := loader.ReadTemplate("other", "system", "missing.json"); err == nil {
		t.Error("missing template found")
	}
}
