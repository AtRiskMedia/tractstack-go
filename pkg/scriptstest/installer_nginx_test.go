package scriptstest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// renderNginx runs the installer's configure_nginx for one install type with every
// system command replaced (the harness's standard stand-ins, with sudo keeping what
// "sudo tee" is given), and returns the nginx config it would write.
func renderNginx(t *testing.T, installType, siteID string) string {
	t.Helper()
	out := t.TempDir()
	script := standardStubs + `
DOMAIN=example.com ALLOCATED_ASTRO_PORT=20000
read -ra REDIRECT_DOMAINS <<<"${REDIRECTS:-}"
sudo() { if [[ "$1" == tee ]]; then cat >"$OUT/$(basename "$2")"; fi; }
` + installerFunctions(t, "nginx_site_file", "nginx_redirects_file", "configure_nginx") + `
configure_nginx >/dev/null
`
	if b, code := runBashScript(t, t.TempDir(), "nginx.sh", script,
		[]string{"OUT=" + out, "INSTALL_TYPE=" + installType, "SITE_ID=" + siteID}); code != 0 {
		t.Fatalf("configure_nginx %s: exit %d\n%s", installType, code, b)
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
		// The file says first that it is written whole, then the map, before any server.
		header := "# Written by TractStack (t8k-install.sh and t8k-domains.sh). It is written again whole: do not edit it.\n"
		if !strings.HasPrefix(config, header+cspMap) {
			t.Errorf("%s: the file does not start with its header and the upload CSP map:\n%s", v.installType, config)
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
		for _, want := range []string{nosniff, csp, `add_header Cache-Control "no-cache";`, "include mime.types;\n"} {
			if !strings.Contains(custom, want) {
				t.Errorf("%s /custom/: lacks %s", v.installType, want)
			}
		}
		// nginx's own map already has .wasm; naming it again is a warning at every reload.
		if strings.Contains(custom, "types {") || strings.Contains(config, "wasm") {
			t.Errorf("%s /custom/: a type is declared beside the standard map", v.installType)
		}
		// The form nginx asks for since 1.25.1; "listen ... http2" is a warning at every reload.
		if strings.Contains(config, "ssl http2") || strings.Count(config, "    listen 443 ssl;\n    http2 on;\n") != strings.Count(config, "listen 443") {
			t.Errorf("%s: an HTTPS block does not turn HTTP/2 on with its own line:\n%s", v.installType, config)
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
		// The site's certificate is in the site's own folder.
		if n := strings.Count(config, "ssl_certificate /home/t8k/sites/"+v.siteID+"/certs/fullchain.pem;"); n != 2 {
			t.Errorf("%s: %d server blocks use the site's own certificate, want 2", v.installType, n)
		}
		if n := strings.Count(config, "ssl_certificate_key /home/t8k/sites/"+v.siteID+"/certs/privkey.pem;"); n != 2 {
			t.Errorf("%s: %d server blocks use the site's own key, want 2", v.installType, n)
		}
		if strings.Contains(config, "letsencrypt") {
			t.Errorf("%s: the config names the old certificate folder", v.installType)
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
