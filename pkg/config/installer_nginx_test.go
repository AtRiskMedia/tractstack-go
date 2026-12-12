package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// renderNginx runs the installer's configure_nginx for one install type with every
// system command stubbed, and returns the nginx config it would write.
func renderNginx(t *testing.T, installType, siteID string) string {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	installer, err := filepath.Abs("../scripts/t8k-install.sh")
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	harness := `
set -euo pipefail
DOMAIN=example.com ALLOCATED_ASTRO_PORT=20000
RED='' GREEN='' BLUE='' YELLOW='' WHITE='' RESET=''
sudo() { if [[ "$1" == tee ]]; then cat >"$OUT/$(basename "$2")"; fi; }
systemctl() { return 0; }
cleanup_lock() { :; }
eval "$(awk '$0 == "configure_nginx() {" {p=1; print; next} p && /^[a-zA-Z_]+\(\) \{$/ {exit} p {print}' "$INSTALLER")"
configure_nginx >/dev/null
`
	cmd := exec.Command("bash", "-c", harness)
	cmd.Env = append(os.Environ(), "INSTALLER="+installer, "OUT="+out,
		"INSTALL_TYPE="+installType, "SITE_ID="+siteID)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("configure_nginx %s: %v\n%s", installType, err, b)
	}
	config, err := os.ReadFile(filepath.Join(out, "t8k-"+siteID+".conf"))
	if err != nil {
		t.Fatalf("configure_nginx %s wrote no t8k-%s.conf: %v", installType, siteID, err)
	}
	return string(config)
}

// locationBlock returns the text of "location <path> {" up to its closing "    }".
func locationBlock(t *testing.T, config, path string) string {
	t.Helper()
	start := strings.Index(config, "location "+path+" {")
	if start < 0 {
		t.Fatalf("no location %s block", path)
	}
	end := strings.Index(config[start:], "\n    }")
	if end < 0 {
		t.Fatalf("location %s block not closed", path)
	}
	return config[start : start+end]
}

// installVariants are the install types with the site each one is installed as.
var installVariants = []struct{ installType, siteID, cspVar string }{
	{"prod", "default", "t8k_default_upload_csp"},
	{"multi", "default", "t8k_default_upload_csp"},
	{"dedicated", "sneaky-psg1", "t8k_sneaky_psg1_upload_csp"},
}

// Every install type serves /media/ and /custom/ with nosniff, the per-site upload CSP
// and their Cache-Control, and /custom/ keeps the standard type map (a bare types block
// would replace it, and nosniff would then refuse every custom .js and .css).
func TestInstallerNginxMediaCustomHeaders(t *testing.T) {
	for _, v := range installVariants {
		config := renderNginx(t, v.installType, v.siteID)

		cspMap := "map $uri $" + v.cspVar + " {\n" +
			"    default \"\";\n" +
			"    ~*^/media/.+\\.svg$ \"sandbox\";\n" +
			"    ~*^/custom/.+\\.(svg|html?)$ \"sandbox\";\n}\n"
		if !strings.HasPrefix(config, cspMap) {
			t.Errorf("%s: the upload CSP map is not at the top:\n%s", v.installType, config)
		}
		csp := "add_header Content-Security-Policy $" + v.cspVar + " always;"
		nosniff := "add_header X-Content-Type-Options nosniff always;"

		media := locationBlock(t, config, "/media/")
		for _, want := range []string{nosniff, csp, `add_header Cache-Control "public, immutable";`} {
			if !strings.Contains(media, want) {
				t.Errorf("%s /media/: lacks %s", v.installType, want)
			}
		}

		custom := locationBlock(t, config, "/custom/")
		for _, want := range []string{nosniff, csp, `add_header Cache-Control "no-cache";`, "include mime.types;\n        types { application/wasm wasm; }"} {
			if !strings.Contains(custom, want) {
				t.Errorf("%s /custom/: lacks %s", v.installType, want)
			}
		}
		if strings.Count(custom, "types {") != 1 || strings.Index(custom, "include mime.types;") > strings.Index(custom, "types {") {
			t.Errorf("%s /custom/: types block without the standard map before it", v.installType)
		}
	}
}

// Every site serves files from its own data folder under sites/<site>. Only a multi-tenant
// site answers for subdomains and picks each tenant's folder from the host name.
func TestInstallerNginxSiteFolders(t *testing.T) {
	for _, v := range installVariants {
		config := renderNginx(t, v.installType, v.siteID)
		data := "/home/t8k/sites/" + v.siteID + "/t8k-go-server/config/"
		tenant := "default"
		if v.installType == "multi" {
			tenant = "$tenant_dir"
		}
		for _, path := range []string{"media", "custom"} {
			block := locationBlock(t, config, "/"+path+"/")
			if want := "alias " + data + tenant + "/" + path + "/;"; !strings.Contains(block, want) {
				t.Errorf("%s /%s/: lacks %s\n%s", v.installType, path, want, block)
			}
			selects := strings.Contains(block, `set $tenant_dir "default";`) &&
				strings.Contains(block, `if ($host ~* ^([^.]+)\.example\.com$) {`)
			if selects != (v.installType == "multi") {
				t.Errorf("%s /%s/: per-tenant folder selection = %v", v.installType, path, selects)
			}
		}
		wildcard := strings.Contains(config, "server_name example.com *.example.com;")
		if wildcard != (v.installType == "multi") {
			t.Errorf("%s: answers for subdomains = %v", v.installType, wildcard)
		}
		if strings.Contains(config, "/home/t8k/t8k-go-server") {
			t.Errorf("%s: serves files from /home/t8k/t8k-go-server", v.installType)
		}
	}
}

// Every install type lets the site's own 10 MiB request limit decide (the editor's CSS
// compile carries a picked photo in its body): without the line nginx refuses a body
// over its 1 MiB default before the site sees it.
func TestInstallerNginxProxyBodyLimit(t *testing.T) {
	for _, v := range installVariants {
		config := renderNginx(t, v.installType, v.siteID)

		site := locationBlock(t, config, "/")
		if !strings.Contains(site, "proxy_pass http://127.0.0.1:20000;") {
			t.Fatalf("%s: location / does not proxy to the site", v.installType)
		}
		if strings.Count(site, "client_max_body_size 10m;") != 1 {
			t.Errorf("%s: location / lacks client_max_body_size 10m", v.installType)
		}
		if strings.Count(config, "client_max_body_size") != 1 {
			t.Errorf("%s: a body limit outside location /", v.installType)
		}
	}
}
