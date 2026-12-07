package config

import (
	"os"
	"strings"
	"testing"
)

// locationBlock returns the text of "location <path> {" up to its closing "    }".
func locationBlock(t *testing.T, variant, path string) string {
	t.Helper()
	start := strings.Index(variant, "location "+path+" {")
	if start < 0 {
		t.Fatalf("no location %s block", path)
	}
	end := strings.Index(variant[start:], "\n    }")
	if end < 0 {
		t.Fatalf("location %s block not closed", path)
	}
	return variant[start : start+end]
}

// Each of the installer's three nginx variants serves /media/ and /custom/ with
// nosniff, the per-install upload CSP and their Cache-Control, and /custom/ keeps the
// standard type map (a bare types block would replace it, and nosniff would then
// refuse every custom .js and .css).
func TestInstallerNginxMediaCustomHeaders(t *testing.T) {
	data, err := os.ReadFile("../scripts/t8k-install.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(data)

	for _, want := range []string{
		`csp_var="t8k_${SITE_ID//-/_}_upload_csp"`,
		`csp_var="t8k_default_upload_csp"`,
		`map \$uri \$${csp_var} {`,
		`~*^/media/.+\.svg\$ "sandbox";`,
		`~*^/custom/.+\.(svg|html?)\$ "sandbox";`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("installer lacks %s", want)
		}
	}

	for _, name := range []string{`"prod")`, `"multi")`, `"dedicated")`} {
		start := strings.Index(script, "  "+name+"\n    nginx_config=$(")
		if start < 0 {
			t.Fatalf("no %s variant", name)
		}
		end := strings.Index(script[start:], "\nEOF\n")
		variant := script[start : start+end]

		if !strings.Contains(variant, "cat <<EOF\n${csp_map}\n") {
			t.Errorf("%s: the upload CSP map is not at the top", name)
		}
		csp := `add_header Content-Security-Policy \$${csp_var} always;`
		nosniff := "add_header X-Content-Type-Options nosniff always;"

		media := locationBlock(t, variant, "/media/")
		for _, want := range []string{nosniff, csp, `add_header Cache-Control "public, immutable";`} {
			if !strings.Contains(media, want) {
				t.Errorf("%s /media/: lacks %s", name, want)
			}
		}

		custom := locationBlock(t, variant, "/custom/")
		for _, want := range []string{nosniff, csp, `add_header Cache-Control "no-cache";`, "include mime.types;\n        types { application/wasm wasm; }"} {
			if !strings.Contains(custom, want) {
				t.Errorf("%s /custom/: lacks %s", name, want)
			}
		}
		if strings.Count(custom, "types {") != 1 || strings.Index(custom, "include mime.types;") > strings.Index(custom, "types {") {
			t.Errorf("%s /custom/: types block without the standard map before it", name)
		}
	}
}

// Each variant lets the site's own 10 MiB request limit decide (the editor's CSS compile
// carries a picked photo in its body): without the line nginx refuses a body over its
// 1 MiB default before the site sees it.
func TestInstallerNginxProxyBodyLimit(t *testing.T) {
	data, err := os.ReadFile("../scripts/t8k-install.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(data)

	for _, name := range []string{`"prod")`, `"multi")`, `"dedicated")`} {
		start := strings.Index(script, "  "+name+"\n    nginx_config=$(")
		if start < 0 {
			t.Fatalf("no %s variant", name)
		}
		end := strings.Index(script[start:], "\nEOF\n")
		variant := script[start : start+end]

		site := locationBlock(t, variant, "/")
		if !strings.Contains(site, "proxy_pass http://127.0.0.1:${ALLOCATED_ASTRO_PORT};") {
			t.Fatalf("%s: location / does not proxy to the site", name)
		}
		if strings.Count(site, "client_max_body_size 10m;") != 1 {
			t.Errorf("%s: location / lacks client_max_body_size 10m", name)
		}
		if strings.Count(variant, "client_max_body_size") != 1 {
			t.Errorf("%s: a body limit outside location /", name)
		}
	}
}
