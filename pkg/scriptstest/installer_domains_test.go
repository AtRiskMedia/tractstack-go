package scriptstest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
)

// The installer's functions for a site's names: its redirect domains, the certificate
// that covers them, and the checks a name has to pass. t8k-domains.sh takes the same
// functions by name, so these tests are the tests of both.

// runNames runs installer functions with nothing of the system replaced but what the
// body replaces itself. It returns the output and the exit code.
func runNames(t *testing.T, functions []string, body string, env ...string) (string, int) {
	t.Helper()
	script := "set -euo pipefail\nRED='' GREEN='' BLUE='' YELLOW='' WHITE='' RESET=''\n" +
		installerFunctions(t, functions...) + body
	return runBashScript(t, t.TempDir(), "names.sh", script, env)
}

// certificate_order: every name and its wildcard, less the one plain name another name's
// wildcard already covers; the first line is the certificate's name.
func TestCertificateOrder(t *testing.T) {
	cases := []struct{ names, want string }{
		// The installer's order of today, when there is no redirect domain.
		{"example.com", "example.com *.example.com"},
		{"example.com other.org", "example.com other.org *.example.com *.other.org"},
		{"example.com a.com b.ca", "example.com a.com b.ca *.example.com *.a.com *.b.ca"},
		// A redirect domain that is the domain's parent: the domain is left out, and the
		// certificate is named for the parent.
		{"app.example.com example.com", "example.com *.app.example.com *.example.com"},
		// A redirect domain that is the domain's child: the child is left out.
		{"example.com app.example.com", "example.com *.example.com *.app.example.com"},
		{"example.com app.example.com x.app.example.com", "example.com *.example.com *.app.example.com *.x.app.example.com"},
		// The domain two levels under a redirect domain, with the name between them too.
		{"a.b.example.com b.example.com example.com", "example.com *.a.b.example.com *.b.example.com *.example.com"},
		// Two levels apart with nothing between: no wildcard covers the lower name.
		{"a.b.example.com example.com", "a.b.example.com example.com *.a.b.example.com *.example.com"},
		// A name that only ends like another is not under it.
		{"notexample.com example.com", "notexample.com example.com *.notexample.com *.example.com"},
		{"localhost", "localhost *.localhost"},
	}
	for _, c := range cases {
		out, code := runNames(t, []string{"certificate_order"}, "certificate_order "+c.names+" | paste -sd' '\n")
		if code != 0 || strings.TrimSpace(out) != c.want {
			t.Errorf("certificate_order %s: exit %d\n got %s\nwant %s", c.names, code, strings.TrimSpace(out), c.want)
		}
	}
	// No plain name of an order sits one label under a wildcard of the same order: what
	// Let's Encrypt refuses ("redundant with a wildcard domain in the same request").
	for _, c := range cases {
		names := strings.Fields(c.want)
		for _, name := range names {
			if strings.HasPrefix(name, "*.") {
				continue
			}
			if dot := strings.Index(name, "."); dot > 0 {
				for _, other := range names {
					if other == "*."+name[dot+1:] {
						t.Errorf("certificate_order %s: %s is covered by %s in the same order", c.names, name, other)
					}
				}
			}
		}
	}
	out, code := runNames(t, []string{"certificate_order", "certificate_name"},
		"DOMAIN=app.example.com REDIRECT_DOMAINS=(example.com)\ncertificate_name\nDOMAIN=example.com REDIRECT_DOMAINS=()\ncertificate_name\n")
	if code != 0 || out != "example.com\nexample.com\n" {
		t.Errorf("certificate_name: exit %d\n%s", code, out)
	}
}

// certificate_holds: a plain name is held as itself or through the wildcard one label
// above it; a wildcard only as itself.
func TestCertificateHolds(t *testing.T) {
	cases := []struct {
		sans, names string
		held        bool
	}{
		{"example.com *.example.com", "example.com *.example.com", true},
		{"example.com *.example.com", "example.com", true},
		{"example.com *.example.com", "www.example.com", true},
		{"example.com *.example.com", "a.b.example.com", false},
		{"example.com *.example.com", "example.com *.example.com a.com", false},
		{"example.com *.example.com *.app.example.com", "example.com *.app.example.com *.example.com", true},
		{"example.com *.example.com", "*.app.example.com", false},
		{"example.com", "*.example.com", false},
		{"", "example.com", false},
	}
	for _, c := range cases {
		body := "certificate_sans() { tr ' ' '\\n' <<<\"$SANS\"; }\n" +
			"if certificate_holds /no/such/file " + quoteWords(c.names) + "; then echo HELD; else echo LACKS; fi\n"
		out, _ := runNames(t, []string{"certificate_holds"}, body, "SANS="+c.sans)
		if want := map[bool]string{true: "HELD\n", false: "LACKS\n"}[c.held]; out != want {
			t.Errorf("a certificate for %q, asked for %q: %s", c.sans, c.names, out)
		}
	}

	// certificate_sans reads a real certificate.
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl not available")
	}
	dir := t.TempDir()
	gen := exec.Command("openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
		"-keyout", filepath.Join(dir, "key.pem"), "-out", filepath.Join(dir, "cert.pem"), "-subj", "/CN=example.com",
		"-addext", "subjectAltName=DNS:example.com,DNS:*.example.com,DNS:other.org")
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("openssl: %v\n%s", err, out)
	}
	out, code := runNames(t, []string{"certificate_sans", "certificate_holds"},
		"sudo() { \"$@\"; }\ncertificate_sans \"$CERT\" | paste -sd' '\n"+
			"certificate_holds \"$CERT\" example.com other.org www.example.com && echo HELD\n"+
			"certificate_holds \"$CERT\" '*.other.org' || echo LACKS\n",
		"CERT="+filepath.Join(dir, "cert.pem"))
	if code != 0 || out != "example.com *.example.com other.org\nHELD\nLACKS\n" {
		t.Errorf("a real certificate: exit %d\n%s", code, out)
	}
}

func quoteWords(words string) string {
	var quoted []string
	for _, w := range strings.Fields(words) {
		quoted = append(quoted, "'"+w+"'")
	}
	return strings.Join(quoted, " ")
}

// The certificate is ordered for the domain and its redirect domains in
// certificate_order's order, and installed under the certificate's name.
func TestCertificateForRedirectDomains(t *testing.T) {
	h := newCertHost(t)
	h.env["REDIRECTS"] = "a.com b.ca"
	out, code, calls := h.run("setup_ssl_certificates")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, calls)
	}
	wantAll(t, "calls", calls,
		"acme.sh --home $ROOT/acme-home --issue -d example.com -d a.com -d b.ca -d *.example.com -d *.a.com -d *.b.ca --dns dns_cf --server letsencrypt --dnssleep 30\n",
		"--install-cert --force -d example.com -d *.example.com --key-file $ROOT/etc-t8k/certs/example.com/privkey.pem",
		" --reloadcmd $ROOT/etc-t8k/cert-hook.sh example.com mysite\n")
	wantAll(t, "output", out, "Issuing the certificate for example.com a.com b.ca *.example.com *.a.com *.b.ca...")

	// A redirect domain that is the domain's parent: the certificate is named for the
	// parent, and so are root's folder for it and the hook's first word.
	h = newCertHost(t)
	h.env["DOMAIN"] = "app.example.com"
	h.env["REDIRECTS"] = "example.com"
	out, code, calls = h.run("setup_ssl_certificates")
	if code != 0 {
		t.Fatalf("parent: exit %d\n%s\n%s", code, out, calls)
	}
	wantAll(t, "calls", calls,
		"--issue -d example.com -d *.app.example.com -d *.example.com --dns dns_cf",
		"--install-cert --force -d example.com -d *.example.com --key-file $ROOT/etc-t8k/certs/example.com/privkey.pem"+
			" --fullchain-file $ROOT/etc-t8k/certs/example.com/fullchain.pem"+
			" --reloadcmd $ROOT/etc-t8k/cert-hook.sh example.com mysite\n")
	wantNone(t, "calls", calls, "-d app.example.com", "certs/app.example.com")

	// A held certificate that lacks a wanted name is ordered again; one that has them
	// all is not.
	for _, c := range []struct {
		sans   string
		issued bool
	}{
		{"example.com\n*.example.com\n", true},
		{"example.com\n*.example.com\na.com\n*.a.com\n", false},
	} {
		h = newCertHost(t)
		h.env["REDIRECTS"] = "a.com"
		h.write("etc-t8k/certs/example.com/fullchain.pem", "x", 0o644)
		h.write("etc-t8k/certs/example.com/privkey.pem", "x", 0o600)
		h.write("sans", c.sans, 0o644)
		out, code, calls = h.run("setup_ssl_certificates")
		if code != 0 || strings.Contains(calls, "--issue") != c.issued || strings.Count(calls, "--install-cert") != 1 {
			t.Errorf("held with %q: exit %d, want issued=%v\n%s\n%s", c.sans, code, c.issued, out, calls)
		}
	}
}

// redirect_names_fault refuses a name only when it is not a hostname or already belongs
// to something. A redirect domain may be the parent or the child of the domain.
func TestRedirectNamesFault(t *testing.T) {
	others := "other single other.org old-other.org,second.net\n" +
		"shared multi shared.io -\n" +
		"mysite single example.com a.com\n" + // the site's own line is not held against it
		"empty single - -\n"
	cases := []struct {
		kind, names, want string
	}{
		{"single", "", ""},
		{"single", "a.com b.ca", ""},
		// Parent and child of the domain, and of each other.
		{"single", "app.example.com", ""},
		{"single", "a.b.c.example.com", ""},
		{"single", "sub.a.com a.com", ""},
		{"single", "Bad.com", "'Bad.com' is not a hostname"},
		{"single", "a_b.com", "'a_b.com' is not a hostname"},
		{"single", "a.com a.com", "'a.com' is named twice"},
		{"single", "example.com", "'example.com' is the site's own domain"},
		{"single", "www.example.com", "'www.example.com' already redirects to example.com"},
		{"multi", "tenant1.example.com", "'tenant1.example.com' is under example.com, where this multi-tenant site's tenants live"},
		// Another site's names.
		{"single", "other.org", "'other.org' belongs to site 'other' of this server (its domain is other.org)"},
		{"single", "www.other.org", "'www.other.org' belongs to site 'other'"},
		{"single", "old-other.org", "'old-other.org' belongs to site 'other' of this server (old-other.org is one of its redirect domains)"},
		{"single", "x.second.net", "'x.second.net' belongs to site 'other' of this server (second.net is one of its redirect domains)"},
		{"single", "shared.io", "'shared.io' belongs to site 'shared'"},
		{"single", "tenant.shared.io", "'tenant.shared.io' belongs to site 'shared'"},
		// Under a single-tenant site's domain there is nothing of that site's but www.
		{"single", "shop.other.org", ""},
		// A name that only ends like another's is not that site's.
		{"single", "notother.org", ""},
	}
	for _, c := range cases {
		body := "sites_names() { printf '%s' \"$OTHERS\"; }\n" +
			"redirect_names_fault mysite example.com " + c.kind + " " + quoteWords(c.names) + "\necho END\n"
		out, code := runNames(t, []string{"valid_hostname", "redirect_names_fault"}, body, "OTHERS="+others)
		if code != 0 {
			t.Errorf("%s %q: exit %d\n%s", c.kind, c.names, code, out)
			continue
		}
		fault := strings.TrimSuffix(out, "END\n")
		if c.want == "" && fault != "" {
			t.Errorf("%s %q is refused: %s", c.kind, c.names, fault)
		}
		if c.want != "" && (!strings.Contains(fault, c.want) || strings.Count(fault, "\n") != 1) {
			t.Errorf("%s %q: want one line with %q, got %q", c.kind, c.names, c.want, fault)
		}
	}
	// With no name to judge, the other sites are not even read.
	out, _ := runNames(t, []string{"valid_hostname", "redirect_names_fault"},
		"sites_names() { echo READ; }\nredirect_names_fault mysite example.com single\necho END\n")
	if out != "END\n" {
		t.Errorf("no names: %s", out)
	}
}

// zoneHost is a pretend host for cloudflare_zone_of: a Cloudflare file, and a curl that
// answers as Cloudflare does for the zones in $ZONES. The root shell is run for real.
func zoneOf(t *testing.T, secrets, zones, name string) (string, string, string) {
	t.Helper()
	dir := t.TempDir()
	write := func(rel, content string, mode os.FileMode) {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("cloudflare.ini", secrets, 0o600)
	write("calls", "", 0o644)
	write("curl-stdin", "", 0o644)
	write("bin/curl", `#!/bin/bash
echo "curl $*" >>"$ROOT/calls"
cat >>"$ROOT/curl-stdin"
url="${*: -1}"
name="${url#*name=}"
name="${name%%&*}"
if [[ -n "${NOT_JSON:-}" ]]; then
  echo "<html>error</html>"
elif [[ " ${ZONES:-} " == *" $name "* ]]; then
  echo "{\"success\":true,\"result\":[{\"id\":\"z1\",\"name\":\"$name\"}],\"result_info\":{\"total_count\":1}}"
else
  echo "{\"success\":true,\"result\":[],\"result_info\":{\"total_count\":0}}"
fi
`, 0o755)
	body := "CLOUDFLARE_SECRETS_FILE=\"$ROOT/cloudflare.ini\"\nsudo() { \"${@:2}\"; }\n" +
		"echo \"ZONE=$(cloudflare_zone_of " + name + ")\"\n"
	script := "set -euo pipefail\n" + installerFunctions(t, "cloudflare_zone_of") + body
	out, code := runBashScript(t, dir, "zone.sh", script,
		[]string{"ROOT=" + dir, "ZONES=" + zones, "PATH=" + filepath.Join(dir, "bin") + ":" + os.Getenv("PATH")})
	if code != 0 {
		t.Fatalf("cloudflare_zone_of %s: exit %d\n%s", name, code, out)
	}
	calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
	stdin, _ := os.ReadFile(filepath.Join(dir, "curl-stdin"))
	return strings.TrimSpace(out), string(calls), string(stdin)
}

// cloudflare_zone_of asks as acme.sh's dns_cf does: the name, then the name without its
// first label, down to two labels. The token never reaches a command line.
func TestCloudflareZoneOf(t *testing.T) {
	token := "dns_cloudflare_api_token = tok-123\n"

	out, calls, stdin := zoneOf(t, token, "example.com", "example.com")
	if out != "ZONE=example.com" || strings.Count(calls, "curl ") != 1 {
		t.Errorf("the zone at the name: %s\n%s", out, calls)
	}
	wantAll(t, "calls", calls, "https://api.cloudflare.com/client/v4/zones?name=example.com\n", "curl -s -K - ")
	wantNone(t, "calls", calls, "tok-123", "account.id")
	if stdin != "header = \"Authorization: Bearer tok-123\"\n" {
		t.Errorf("curl's configuration on standard input: %q", stdin)
	}

	out, calls, _ = zoneOf(t, token, "example.com", "a.b.example.com")
	if out != "ZONE=example.com" {
		t.Errorf("the zone at a parent: %s", out)
	}
	wantAll(t, "calls", calls, "zones?name=a.b.example.com\n", "zones?name=b.example.com\n", "zones?name=example.com\n")
	wantNone(t, "calls", calls, "zones?name=com\n")

	out, calls, _ = zoneOf(t, token, "other.org", "a.example.com")
	if out != "ZONE=" || strings.Count(calls, "curl ") != 2 {
		t.Errorf("no zone: %s\n%s", out, calls)
	}

	// The account id, when the file has one, narrows the question as acme.sh's does.
	_, calls, _ = zoneOf(t, "dns_cloudflare_account_id = acct-9\n"+token, "example.com", "example.com")
	wantAll(t, "calls", calls, "zones?name=example.com&account.id=acct-9\n")

	// No token: nothing is asked. An answer that is not Cloudflare's: no zone.
	out, calls, _ = zoneOf(t, "dns_cloudflare_api_token =\n", "example.com", "example.com")
	if out != "ZONE=" || calls != "" {
		t.Errorf("no token: %s\n%s", out, calls)
	}
	t.Setenv("NOT_JSON", "yes")
	if out, _, _ = zoneOf(t, token, "example.com", "example.com"); out != "ZONE=" {
		t.Errorf("an answer that is not JSON: %s", out)
	}
}

// namesScript runs the functions that ask where a name points, with resolve_name
// answering from $RESOLVED: lines of "<name> <address> [<address>...]".
func namesScript(t *testing.T, resolved, body string) (string, int) {
	t.Helper()
	stub := `resolve_name() {
  local line found=1
  while read -r line; do
    set -- $line
    if [[ "${1:-}" == "$WANT" || ( "${1:-}" == '*.'* && "$WANT" == *".${1#\*.}" ) ]]; then
      shift
      printf 'v4 %s\n' "$@"
      found=0
      break
    fi
  done <<<"$RESOLVED"
  return $found
}
`
	// resolve_name takes the name as $1: the stub reads it through WANT.
	stub = strings.Replace(stub, "resolve_name() {\n", "resolve_name() {\n  local WANT=\"$1\"\n", 1)
	return runNames(t, []string{"name_points_here", "name_extras"}, stub+body, "RESOLVED="+resolved)
}

// name_points_here asks for the name itself: it resolves, and to nothing but addresses
// the domain has. A name with no wildcard record passes.
func TestNamePointsHere(t *testing.T) {
	resolved := "example.com 203.0.113.10 2001:db8::10\n" +
		"a.com 203.0.113.10\n" +
		"both.com 203.0.113.10 2001:db8::10\n" +
		"proxied.com 104.16.0.1 104.16.0.2\n" +
		"half.com 203.0.113.10 198.51.100.7\n" +
		"www.a.com 203.0.113.10\n" +
		"wild.com 203.0.113.10\n*.wild.com 203.0.113.10\n"
	cases := []struct{ name, want string }{
		{"a.com", ""},
		{"both.com", ""},
		{"wild.com", ""},
		{"nowhere.com", "nowhere.com does not resolve to an address. It must point where example.com does: 2001:db8::10 203.0.113.10."},
		{"proxied.com", "proxied.com points at 104.16.0.1 104.16.0.2, not where example.com does (2001:db8::10 203.0.113.10). If it is at Cloudflare, set it to \"DNS only\"."},
		{"half.com", "half.com points at 198.51.100.7 203.0.113.10, not where example.com does"},
	}
	for _, c := range cases {
		out, _ := namesScript(t, resolved, "if name_points_here "+c.name+" example.com; then echo HERE; else echo AWAY; fi\n")
		if c.want == "" && out != "HERE\n" {
			t.Errorf("%s: %s", c.name, out)
		}
		if c.want != "" && (!strings.Contains(out, c.want) || !strings.HasSuffix(out, "AWAY\n") || strings.Count(out, "\n") != 2) {
			t.Errorf("%s: want one line with %q and AWAY, got:\n%s", c.name, c.want, out)
		}
	}
	out, _ := namesScript(t, "a.com 203.0.113.10\n", "name_points_here a.com gone.example || echo AWAY\n")
	wantAll(t, "a domain that does not resolve", out, "gone.example does not resolve to an address, so there is nothing to compare a.com with.", "AWAY")

	// name_extras reports www and the wildcard, and judges nothing.
	for _, c := range []struct{ name, want string }{
		{"a.com", "www yes\nwildcard no\n"},
		{"both.com", "www no\nwildcard no\n"},
		{"wild.com", "www yes\nwildcard yes\n"},
	} {
		if out, code := namesScript(t, resolved, "name_extras "+c.name+" example.com\n"); code != 0 || out != c.want {
			t.Errorf("name_extras %s: exit %d\n%s", c.name, code, out)
		}
	}
}

// redirect_answers: 301 to the same path of the domain, or one line saying what came
// instead; no connection at all is its own answer.
func TestRedirectAnswers(t *testing.T) {
	cases := []struct {
		answer string
		status int
		want   string
	}{
		{"301 https://example.com/t8k-check", 0, ""},
		{"301 https://elsewhere.org/t8k-check", 1, "a.com answers HTTP 301 to https://elsewhere.org/t8k-check, not 301 to https://example.com/t8k-check."},
		{"301 https://example.com/", 1, "a.com answers HTTP 301 to https://example.com/, not 301"},
		{"302 https://example.com/t8k-check", 1, "a.com answers HTTP 302"},
		{"200 ", 1, "a.com answers HTTP 200, not 301 to https://example.com/t8k-check."},
		{"000 ", 2, "a.com could not be reached over https."},
		{"", 2, "a.com could not be reached over https."},
	}
	for _, c := range cases {
		body := "curl() { echo \"curl $*\" >>\"$CALLS\"; printf '%s' \"$ANSWER\"; [[ -n \"$ANSWER\" ]]; }\n" +
			"status=0\nredirect_answers a.com example.com --resolve a.com:443:127.0.0.1 || status=$?\necho \"STATUS=$status\"\n"
		calls := filepath.Join(t.TempDir(), "calls")
		out, _ := runNames(t, []string{"redirect_answers"}, body, "ANSWER="+c.answer, "CALLS="+calls)
		if !strings.HasSuffix(out, "STATUS="+string(rune('0'+c.status))+"\n") || !strings.Contains(out, c.want) {
			t.Errorf("answer %q: want status %d with %q, got:\n%s", c.answer, c.status, c.want, out)
		}
		if c.status == 0 && strings.Count(out, "\n") != 1 {
			t.Errorf("answer %q: a redirect that answers says nothing:\n%s", c.answer, out)
		}
		b, _ := os.ReadFile(calls)
		wantAll(t, "curl", string(b), "--resolve a.com:443:127.0.0.1 https://a.com/t8k-check\n")
	}
}

// renderRedirects runs nginx_redirects_file for a site with the given redirect domains.
func renderRedirects(t *testing.T, installType, redirects string) string {
	t.Helper()
	out, code := runNames(t, []string{"nginx_redirects_file"},
		"SITE_ID=mysite DOMAIN=example.com\nread -ra REDIRECT_DOMAINS <<<\"${REDIRECTS:-}\"\nnginx_redirects_file\n",
		"INSTALL_TYPE="+installType, "REDIRECTS="+redirects)
	if code != 0 {
		t.Fatalf("nginx_redirects_file %s %q: exit %d\n%s", installType, redirects, code, out)
	}
	return out
}

// The redirects file: on a single-tenant site a redirect domain and everything under it
// go to the domain; on a multi-tenant site a subdomain goes to the same subdomain of the
// domain. Nothing is printed for a site with no redirect domain.
func TestNginxRedirectsFile(t *testing.T) {
	header := "# Written by TractStack (t8k-install.sh and t8k-domains.sh). It is written again whole: do not edit it.\n"
	certs := "    ssl_certificate /home/t8k/sites/mysite/certs/fullchain.pem;\n" +
		"    ssl_certificate_key /home/t8k/sites/mysite/certs/privkey.pem;\n"
	block := func(names, target string) string {
		return "server {\n    listen 80;\n    server_name " + names + ";\n    return 301 https://" + target + "$request_uri;\n}\n\n" +
			"server {\n    listen 443 ssl;\n    http2 on;\n    server_name " + names + ";\n" + certs +
			"    return 301 https://" + target + "$request_uri;\n}\n"
	}

	for _, installType := range []string{"prod", "dedicated", "multi"} {
		if out := renderRedirects(t, installType, ""); out != "" {
			t.Errorf("%s with no redirect domain prints:\n%s", installType, out)
		}
	}
	for _, installType := range []string{"prod", "dedicated"} {
		if got, want := renderRedirects(t, installType, "a.com"), header+block("a.com *.a.com", "example.com"); got != want {
			t.Errorf("%s, one redirect domain:\n%s\nwant:\n%s", installType, got, want)
		}
		if got, want := renderRedirects(t, installType, "a.com b.ca"), header+block("a.com *.a.com b.ca *.b.ca", "example.com"); got != want {
			t.Errorf("%s, two redirect domains:\n%s\nwant:\n%s", installType, got, want)
		}
	}
	want := header + block("a.com www.a.com b.ca www.b.ca", "example.com") +
		"\n" + block(`~^([^.]+)\.a\.com$`, "$1.example.com") +
		"\n" + block(`~^([^.]+)\.b\.ca$`, "$1.example.com")
	if got := renderRedirects(t, "multi", "a.com b.ca"); got != want {
		t.Errorf("multi, two redirect domains:\n%s\nwant:\n%s", got, want)
	}
}

// The site's file is exactly what nginx_site_file prints, and the installer writes the
// redirects file beside it only when there are redirect domains.
func TestInstallerWritesBothNginxFiles(t *testing.T) {
	for _, v := range installVariants {
		alone, code := runNames(t, []string{"nginx_site_file"},
			"DOMAIN=example.com ALLOCATED_ASTRO_PORT=20000\nnginx_site_file\n", "INSTALL_TYPE="+v.installType, "SITE_ID="+v.siteID)
		if code != 0 {
			t.Fatalf("nginx_site_file %s: exit %d\n%s", v.installType, code, alone)
		}
		if written := renderNginx(t, v.installType, v.siteID); written != alone {
			t.Errorf("%s: configure_nginx wrote something other than nginx_site_file prints", v.installType)
		}
	}

	run := func(redirects, nginxTest string) (map[string]string, string, int) {
		out := t.TempDir()
		calls := filepath.Join(out, "calls")
		script := standardStubs + `
DOMAIN=example.com ALLOCATED_ASTRO_PORT=20000 SITE_ID=mysite INSTALL_TYPE=dedicated
read -ra REDIRECT_DOMAINS <<<"${REDIRECTS:-}"
sudo() {
  echo "sudo $*" >>"$CALLS"
  case "$1" in
  tee) cat >"$OUT/$(basename "$2")" ;;
  nginx) ` + nginxTest + ` ;;
  esac
}
` + installerFunctions(t, "nginx_site_file", "nginx_redirects_file", "configure_nginx") + "configure_nginx >/dev/null\n"
		_, code := runBashScript(t, t.TempDir(), "nginx.sh", script, []string{"OUT=" + out, "CALLS=" + calls, "REDIRECTS=" + redirects})
		files := map[string]string{}
		for _, name := range []string{"t8k-mysite.conf", "t8k-mysite-redirects.conf"} {
			if b, err := os.ReadFile(filepath.Join(out, name)); err == nil {
				files[name] = string(b)
			}
		}
		b, _ := os.ReadFile(calls)
		return files, string(b), code
	}

	files, calls, code := run("", "true")
	if code != 0 || len(files) != 1 || strings.Contains(calls, "redirects") {
		t.Errorf("no redirect domains: exit %d, files %d\n%s", code, len(files), calls)
	}

	files, calls, code = run("a.com", "true")
	if code != 0 || files["t8k-mysite-redirects.conf"] != renderRedirects(t, "dedicated", "a.com") {
		t.Errorf("one redirect domain: exit %d\n%s", code, files["t8k-mysite-redirects.conf"])
	}
	wantAll(t, "calls", calls,
		"sudo ln -sf /etc/nginx/sites-available/t8k-mysite.conf /etc/nginx/sites-enabled/t8k-mysite.conf\n",
		"sudo ln -sf /etc/nginx/sites-available/t8k-mysite-redirects.conf /etc/nginx/sites-enabled/t8k-mysite-redirects.conf\n")
	// Both files are in place before the one test of the configuration.
	if strings.Count(calls, "sudo nginx -t") != 1 || strings.Index(calls, "sudo nginx -t") < strings.Index(calls, "t8k-mysite-redirects.conf") {
		t.Errorf("nginx is tested before both files are written, or more than once:\n%s", calls)
	}

	// nginx refuses: neither link is left.
	_, calls, code = run("a.com", "false")
	if code != 1 {
		t.Errorf("a refused configuration: exit %d\n%s", code, calls)
	}
	wantAll(t, "calls", calls, "sudo rm -f /etc/nginx/sites-enabled/t8k-mysite.conf /etc/nginx/sites-enabled/t8k-mysite-redirects.conf\n")
	wantNone(t, "calls", calls, "reload nginx")
}

// The preflight judges the redirect domains before anything is created.
func TestPreflightRedirectDomains(t *testing.T) {
	ready := func() *preflightHost {
		h := newPreflightHost(t)
		h.env["REDIRECTS"] = "a.com b.ca"
		h.resolve("a.com", "v4 203.0.113.10\n")
		h.resolve("b.ca", "v4 203.0.113.10\n")
		return h
	}

	h := ready()
	out, code, calls := h.run("preflight_production")
	if code != 0 {
		t.Fatalf("two good redirect domains: exit %d\n%s", code, out)
	}
	wantAll(t, "calls", calls, "zone example.com\n", "zone a.com\n", "zone b.ca\n", "resolve a.com\n", "resolve b.ca\n")
	// Only the names themselves are asked: no made-up subdomain, no www.
	wantNone(t, "calls", calls, "resolve www.", "resolve t8k-probe")

	// A broken rule is reported, and nothing more is asked about the names.
	h = ready()
	h.env["REDIRECTS"] = "a.com www.example.com"
	out, code, calls = h.run("preflight_production")
	if code != 1 || !strings.Contains(out, "--redirect-domain: 'www.example.com' already redirects to example.com") {
		t.Errorf("a refused name: exit %d\n%s", code, out)
	}
	wantAll(t, "output", out, "Nothing was created or changed on this host.")
	wantNone(t, "calls", calls, "zone ", "resolve a.com")

	// Another site's name.
	h = ready()
	h.write("sites", "other single a.com -\n", 0o644)
	h.env["SITES_NAMES"] = filepath.Join(h.dir, "sites")
	if out, code, _ = h.run("preflight_production"); code != 1 || !strings.Contains(out, "'a.com' belongs to site 'other'") {
		t.Errorf("another site's name: exit %d\n%s", code, out)
	}

	// The token sees no zone for a name.
	h = ready()
	h.env["NO_ZONE"] = "b.ca"
	if out, code, _ = h.run("preflight_production"); code != 1 || !strings.Contains(out, "No certificate can be issued for b.ca: b.ca is in no zone the Cloudflare token of this server sees") || !strings.Contains(out, "(1 found)") {
		t.Errorf("no zone: exit %d\n%s", code, out)
	}
	// The domain itself is asked too.
	h = newPreflightHost(t)
	h.env["NO_ZONE"] = "example.com"
	if out, code, _ = h.run("preflight_production"); code != 1 || !strings.Contains(out, "No certificate can be issued for example.com: example.com is in no zone the Cloudflare token of this server sees") {
		t.Errorf("no zone for the domain: exit %d\n%s", code, out)
	}
	// A redirect domain that points elsewhere, and one that does not resolve.
	h = ready()
	h.resolve("a.com", "v4 198.51.100.7\n")
	os.Remove(filepath.Join(h.dir, "resolve", "b.ca"))
	out, code, _ = h.run("preflight_production")
	if code != 1 || !strings.Contains(out, "(2 found)") {
		t.Errorf("names that do not point here: exit %d\n%s", code, out)
	}
	wantAll(t, "output", out,
		"--redirect-domain a.com: a.com points at 198.51.100.7, not where example.com does (203.0.113.10).",
		"--redirect-domain b.ca: b.ca does not resolve to an address.")

	// A standby's names point at the live server: where they point is not asked.
	h = ready()
	h.env["STANDBY"] = "true"
	h.resolve("a.com", "v4 198.51.100.7\n")
	if out, code, calls = h.run("preflight_production"); code != 0 || strings.Contains(calls, "resolve a.com") {
		t.Errorf("standby: exit %d\n%s\n%s", code, out, calls)
	}
	wantAll(t, "standby calls", calls, "zone a.com\n")

	// A certificate that already has every name: nothing is asked of Cloudflare or DNS.
	h = ready()
	h.env["EXISTING"] += " /etc/t8k/certs/example.com/fullchain.pem /etc/t8k/certs/example.com/privkey.pem"
	h.write("sans", "example.com\n*.example.com\na.com\n*.a.com\nb.ca\n*.b.ca\n", 0o644)
	h.env["SANS"] = filepath.Join(h.dir, "sans")
	if out, code, calls = h.run("preflight_production"); code != 0 || strings.Contains(calls, "zone ") || strings.Contains(calls, "resolve a.com") {
		t.Errorf("a held certificate with every name: exit %d\n%s\n%s", code, out, calls)
	}
	// One that lacks a name is not enough.
	h.write("sans", "example.com\n*.example.com\n", 0o644)
	if _, _, calls = h.run("preflight_production"); !strings.Contains(calls, "zone a.com\n") {
		t.Errorf("a held certificate that lacks a name: the names are not asked about\n%s", calls)
	}
}

// site.env records the redirect domains and the certificate's name, and the install
// proves each redirect domain on this machine.
func TestInstallRecordsAndProvesRedirectDomains(t *testing.T) {
	h := newServiceHost(t)
	h.env["REDIRECTS"] = "a.com b.ca"
	if out, code, _ := h.run("configure_systemd_services"); code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if got := h.read("home/sites/mysite/site.env"); !strings.HasSuffix(got, "T8K_DOMAIN=example.com\nT8K_REDIRECT_DOMAINS=a.com,b.ca\nT8K_CERT_NAME=example.com\n") {
		t.Errorf("site.env:\n%s", got)
	}

	// A redirect domain that is the domain's parent: the certificate's name is the parent.
	h = newServiceHost(t)
	h.env["DOMAIN"] = "app.example.com"
	h.env["REDIRECTS"] = "example.com"
	if out, code, _ := h.run("configure_systemd_services"); code != 0 {
		t.Fatalf("parent: exit %d\n%s", code, out)
	}
	if got := h.read("home/sites/mysite/site.env"); !strings.HasSuffix(got, "T8K_DOMAIN=app.example.com\nT8K_REDIRECT_DOMAINS=example.com\nT8K_CERT_NAME=example.com\n") {
		t.Errorf("site.env, parent:\n%s", got)
	}
}

// challenge_record_of reads what _acme-challenge.<name> is a CNAME to from a public
// resolver, and tells "no record" from "no resolver".
func TestChallengeRecordOf(t *testing.T) {
	run := func(dig string) (string, string) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "bin", "dig"), []byte("#!/bin/bash\necho \"dig $*\" >>\""+dir+"/calls\"\n"+dig), 0o755); err != nil {
			t.Fatal(err)
		}
		out, _ := runNames(t, []string{"challenge_record_of"},
			"status=0\nrecord=$(challenge_record_of example.org) || status=$?\necho \"RECORD=[$record] STATUS=$status\"\n",
			"PATH="+filepath.Join(dir, "bin")+":"+os.Getenv("PATH"))
		calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
		return strings.TrimSpace(out), string(calls)
	}

	out, calls := run("echo '_acme-challenge.TractStack.com.'\n")
	if out != "RECORD=[_acme-challenge.tractstack.com] STATUS=0" {
		t.Errorf("a record: %s", out)
	}
	if calls != "dig +short +time=3 +tries=1 CNAME _acme-challenge.example.org @1.1.1.1\n" {
		t.Errorf("the question: %q", calls)
	}
	if out, _ = run("exit 0\n"); out != "RECORD=[] STATUS=0" {
		t.Errorf("no record: %s", out)
	}
	// The first resolver cannot be reached: the second is asked.
	out, calls = run("if [[ \"${*: -1}\" == @1.1.1.1 ]]; then echo ';; communications error to 1.1.1.1#53: timed out'; exit 9; fi\necho 'target.example.'\n")
	if out != "RECORD=[target.example] STATUS=0" || !strings.Contains(calls, "@8.8.8.8\n") {
		t.Errorf("the second resolver: %s\n%s", out, calls)
	}
	if out, _ = run("echo ';; no servers could be reached'\nexit 9\n"); out != "RECORD=[] STATUS=3" {
		t.Errorf("no resolver at all: %s", out)
	}
}

// challenge_domain_fault, and the setting itself: the file keeps its other lines.
func TestServerChallengeDomainFunctions(t *testing.T) {
	dir := t.TempDir()
	body := `SERVER_ENV_FILE="$DIR/etc-t8k/server.env" CLOUDFLARE_SECRETS_FILE=/root/x CHALLENGE_DOMAIN=""
sudo() { "$@"; }
cloudflare_zone_of() { if [[ "$1" == tractstack.com ]]; then echo tractstack.com; fi; }
echo "none=[$(server_challenge_domain)]"
echo "fault1=[$(challenge_domain_fault Bad_Name)]"
echo "fault2=[$(challenge_domain_fault nowhere.example)]"
echo "fault3=[$(challenge_domain_fault tractstack.com)]"
set_server_challenge_domain tractstack.com
echo "set=[$(server_challenge_domain)]"
echo "OTHER=kept" >>"$SERVER_ENV_FILE"
set_server_challenge_domain other.example
cat "$SERVER_ENV_FILE"
# An install that was given --challenge carries it before it is written down.
CHALLENGE_DOMAIN=carried.example
echo "carried=[$(server_challenge_domain)]"
`
	out, code := runNames(t, []string{"valid_hostname", "server_challenge_domain", "challenge_domain_fault", "set_server_challenge_domain"}, body, "DIR="+dir)
	want := "none=[]\n" +
		"fault1=['Bad_Name' is not a hostname: lowercase letters, digits, '-' and '.' only.]\n" +
		"fault2=[The Cloudflare token in /root/x sees no zone that holds nowhere.example, so it could not answer a certificate challenge there.]\n" +
		"fault3=[]\nset=[tractstack.com]\n" +
		"# Written by TractStack (t8k-install.sh and t8k-domains.sh).\nOTHER=kept\nT8K_CHALLENGE_DOMAIN=other.example\n" +
		"carried=[carried.example]\n"
	if code != 0 || out != want {
		t.Errorf("exit %d\n%s\nwant:\n%s", code, out, want)
	}
}

// The Go server judges a name with a copy of the installer's rules for what it can see:
// the name's form and the site's own names. Both are given the same cases here, and
// must agree on every one, word for word.
func TestGoAndInstallerAgreeOnANamesRules(t *testing.T) {
	cases := []struct {
		multi bool
		names string
	}{
		{false, "a.com"}, {false, "a.com b.ca"}, {false, "app.example.com"}, {false, "a.b.c.example.com"},
		{false, "notexample.com"}, {false, "Bad.com"}, {false, "a_b.com"}, {false, "-a.com"}, {false, "a..com"},
		{false, "a.com a.com"}, {false, "example.com"}, {false, "www.example.com"}, {false, "tenant1.example.com"},
		{true, "tenant1.example.com"}, {true, "a.b.example.com"}, {true, "a.com"}, {true, "www.example.com"},
		{false, "a.com Bad.com"}, {false, "xn--bcher-kva.example"}, {false, strings.Repeat("a", 64) + ".com"},
	}
	for _, c := range cases {
		kind := "single"
		if c.multi {
			kind = "multi"
		}
		// The installer's function, with no other site on the server.
		out, code := runNames(t, []string{"valid_hostname", "redirect_names_fault"},
			"sites_names() { :; }\nredirect_names_fault mysite example.com "+kind+" "+quoteWords(c.names)+"\n")
		if code != 0 {
			t.Fatalf("%s %q: exit %d\n%s", kind, c.names, code, out)
		}
		if got := services.RedirectNamesFault("example.com", c.multi, strings.Fields(c.names)); got != strings.TrimSuffix(out, "\n") {
			t.Errorf("%s %q:\n       Go says %q\nthe installer %q", kind, c.names, got, strings.TrimSuffix(out, "\n"))
		}
	}
	// And on what a hostname is.
	for _, name := range []string{"example.com", "a-b.example.com", "localhost", "Example.com", "a_b.com", "-a.com", "a-.com", "a..com", ".a.com", "a.com.", "*.a.com",
		strings.Repeat("a", 63) + ".com", strings.Repeat("a", 64) + ".com", strings.Repeat("a.", 126) + "a", strings.Repeat("a.", 126) + "aa"} {
		out, _ := runNames(t, []string{"valid_hostname"}, "if valid_hostname '"+name+"'; then echo yes; else echo no; fi\n")
		if want := map[bool]string{true: "yes\n", false: "no\n"}[services.ValidHostname(name)]; out != want {
			t.Errorf("%q: the installer says %q, Go says %v", name, strings.TrimSpace(out), services.ValidHostname(name))
		}
	}
}
