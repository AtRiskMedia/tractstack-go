package scriptstest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tenantHost is a multi-tenant site "mysite" at example.com, brought up to date, with
// three tenants in its registry: acme and beta are active, gone is not. It has the
// site's Go binary and the certificate hook as stand-ins.
func tenantHost(t *testing.T) *domainsHost {
	t.Helper()
	h := promoteHost(t, "multi")
	h.env["RESOLVED"] = "example.com 203.0.113.10\na.com 203.0.113.10\ncustomer.com 203.0.113.10\nold.net 203.0.113.10\nproxied.org 104.16.0.1"
	h.env["ZONES"] = "example.com a.com customer.com old.net proxied.org"
	h.write("home/sites/mysite/t8k-go-server/config/t8k/tenants.json",
		`{"tenants":{"default":{"domains":["example.com"],"status":"active"},`+
			`"acme":{"domains":["acme.example.com","example.com"],"status":"active"},`+
			`"beta":{"domains":["beta.example.com","example.com"],"status":"active"},`+
			`"gone":{"domains":["gone.example.com","example.com"],"status":"reserved"}}}`, 0o644)
	h.write("home/sites/mysite/t8k-go-server/config/acme/brand.json", `{"SITE_URL": "https://acme.example.com"}`, 0o644)
	// The Go binary: it records its call, and marks the tenant in the registry file with
	// the domain it was moved to, enough for the tests to see the file change.
	h.write("home/sites/mysite/bin/tractstack-go", `#!/bin/bash
echo "go $*" >>"$CALLS"
if [[ -n "${GO_OLD:-}" ]]; then echo "flag provided but not defined" >&2; exit 2; fi
if [[ " $* " != *" --dry-run "* && -n "${GO_FAILS:-}" ]]; then exit 1; fi
if [[ " $* " != *" --dry-run "* ]]; then
  tenant="${2%%=*}"
  sed -i "s/\"${tenant}\":{/\"${tenant}\":{\"moved\":\"${2#*=}\",/" "$T8K_HOME/sites/mysite/t8k-go-server/config/t8k/tenants.json"
fi
`, 0o755)
	// The hook as the installer writes it today: a third word is a tenant.
	h.write("etc-t8k/cert-hook.sh", `#!/bin/bash
tenant="${3:-}"
echo "cert-hook $*" >>"$CALLS"
live="$T8K_HOME/sites/$2/certs${tenant:+/tenants/$tenant}"
mkdir -p "$live"
cp "$T8K_CERT_STORE/$1/fullchain.pem" "$T8K_CERT_STORE/$1/privkey.pem" "$live/"
`, 0o755)
	return h
}

// siteFiles are the site's own files, which nothing of a tenant's may touch.
func (h *domainsHost) siteFiles() map[string]string {
	files := map[string]string{}
	for _, file := range []string{"home/sites/mysite/site.env", "nginx/sites-available/t8k-mysite.conf",
		"nginx/sites-available/t8k-mysite-redirects.conf", "home/sites/mysite/certs/fullchain.pem",
		"etc-t8k/certs/example.com/fullchain.pem", "home/sites/mysite/src/my-tractstack/.env"} {
		files[file] = h.read(file)
	}
	return files
}

func (h *domainsHost) sameSiteFiles(t *testing.T, what string, before map[string]string) {
	t.Helper()
	for file, was := range before {
		if got := h.read(file); got != was {
			t.Errorf("%s: the site's own %s was changed:\n%s\nwas:\n%s", what, file, got, was)
		}
	}
}

// tenantFile is the installer's file for tenant acme of this host's site.
func tenantFileFor(t *testing.T, domain, redirects string) string {
	t.Helper()
	out, code := runNames(t, []string{"nginx_tenant_file"},
		"SITE_ID=mysite DOMAIN=example.com ALLOCATED_ASTRO_PORT=20001 TENANT_ID=acme\n"+
			"read -ra TENANT_REDIRECT_DOMAINS <<<\"${REDIRECTS:-}\"\nnginx_tenant_file\n",
		"TENANT_DOMAIN="+domain, "REDIRECTS="+redirects)
	if code != 0 {
		t.Fatalf("nginx_tenant_file: exit %d\n%s", code, out)
	}
	return out
}

// The tenant forms' grammar, and who has tenants.
func TestDomainsTenantGrammar(t *testing.T) {
	h := tenantHost(t)
	for args, want := range map[string]string{
		"site mysite tenant":                                              "Tenant ID required after 'tenant'",
		"site mysite tenant Not_An_Id":                                    "Not a tenant ID",
		"site mysite tenant acme --verify":                                "are about a whole site",
		"site mysite tenant acme --rewrite-nginx":                         "are about a whole site",
		"site mysite tenant acme --standby --redirect-domain old.net":     "are about a whole site",
		"site mysite tenant acme --job J1 --non-interactive":              "A job names its tenant in its own file",
		"site mysite tenant acme --promote old.net --forget":              "give one at a time",
		"site mysite tenant acme --check old.net --redirect-domain a.com": "give one at a time",
		"site mysite --forget":                                            "--forget is for one tenant",
		"site mysite tenant default":                                      "The default tenant is the site itself",
		"site mysite tenant nobody":                                       "has no active tenant 'nobody'",
		"site mysite tenant gone":                                         "has no active tenant 'gone'",
	} {
		out, code, calls := h.run(args + " --non-interactive")
		if strings.Contains(args, "--non-interactive") {
			out, code, calls = h.run(args)
		}
		if code != 1 || !strings.Contains(out, want) {
			t.Errorf("%q: exit %d, want 1 with %q\n%s", args, code, want, out)
		}
		wantNone(t, args+" calls", calls, "acme.sh", "nginx -t", "systemctl")
	}

	// A single-tenant site has no tenants.
	single := promoteHost(t, "single")
	if out, code, _ := single.run("site mysite tenant acme"); code != 1 || !strings.Contains(out, "is not multi-tenant: it has no tenants") {
		t.Errorf("a single-tenant site: exit %d\n%s", code, out)
	}

	// Show, for a tenant with nothing of its own.
	out, code, _ := h.run("site mysite tenant acme")
	if code != 0 {
		t.Fatalf("show: exit %d\n%s", code, out)
	}
	wantAll(t, "show", out, "Tenant acme of site mysite", "Domain: acme.example.com", "its first address, under the site's own domain and certificate",
		"Redirect domains: none", "Certificate: none of its own (the site's covers acme.example.com)")
}

// A tenant's redirect domains: its own certificate, its own nginx file, its record; the
// site's files are not touched; and a name of another tenant or of the site is refused.
func TestDomainsTenantRedirectDomains(t *testing.T) {
	h := tenantHost(t)
	site := h.siteFiles()

	out, code, calls := h.run("site mysite tenant acme --redirect-domain old.net --non-interactive")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, calls)
	}
	wantAll(t, "calls", calls,
		// The tenant's own names only: nothing of the site's domain is in the order.
		"acme.sh --home $ROOT/acme-home --issue -d old.net -d *.old.net --dns dns_cf",
		"--install-cert --force -d old.net -d *.old.net --key-file $ROOT/etc-t8k/certs/old.net/privkey.pem",
		"--reloadcmd $ROOT/etc-t8k/cert-hook.sh old.net mysite acme\n",
		"nginx -t\n", "systemctl reload nginx\n", "https://old.net/t8k-check")
	wantNone(t, "calls", calls, "example.com --dns", "systemctl stop", "systemctl restart", "go --set")
	if got, want := h.read("nginx/sites-available/t8k-mysite-tenant-acme.conf"), tenantFileFor(t, "acme.example.com", "old.net"); got != want {
		t.Errorf("the tenant's nginx file:\n%s\nwant:\n%s", got, want)
	}
	if !h.exists("nginx/sites-enabled/t8k-mysite-tenant-acme.conf") {
		t.Error("the tenant's nginx file is not linked")
	}
	if got := h.read("home/sites/mysite/tenant-domains/acme.env"); got != "# Written by TractStack (t8k-domains.sh).\nT8K_DOMAIN=acme.example.com\nT8K_REDIRECT_DOMAINS=old.net\nT8K_CERT_NAME=old.net\n" {
		t.Errorf("the tenant's record:\n%s", got)
	}
	if got := h.read("home/sites/mysite/certs/tenants/acme/fullchain.pem"); got != "old.net\n*.old.net\n" {
		t.Errorf("the tenant's certificate: %q", got)
	}
	h.sameSiteFiles(t, "a tenant's redirect domain", site)

	// Show reads it back.
	out, _, _ = h.run("site mysite tenant acme")
	wantAll(t, "show", out, "Domain: acme.example.com", "old.net", "answers: redirects to https://acme.example.com", "Certificate (named old.net): old.net *.old.net")

	// Again: nothing to change, nothing ordered.
	out, code, calls = h.run("site mysite tenant acme --redirect-domain old.net --non-interactive")
	if code != 0 || !strings.Contains(out, "Nothing to change.") || strings.Contains(calls, "acme.sh") {
		t.Errorf("the same list again: exit %d\n%s\n%s", code, out, calls)
	}

	// Nobody else may have the name: another tenant, the site itself.
	for args, want := range map[string]string{
		"site mysite tenant beta --redirect-domain old.net":             "'old.net' belongs to tenant 'acme' of site 'mysite'",
		"site mysite tenant beta --redirect-domain sub.old.net":         "belongs to tenant 'acme' of site 'mysite'",
		"site mysite --redirect-domain a.com --redirect-domain old.net": "'old.net' belongs to tenant 'acme' of site 'mysite'",
		// A tenant may not have the site's names, another tenant's place, or its own first address.
		"site mysite tenant beta --redirect-domain a.com":            "'a.com' belongs to site 'mysite'",
		"site mysite tenant beta --redirect-domain acme.example.com": "belongs to site 'mysite'",
		"site mysite tenant beta --redirect-domain beta.example.com": "is the site's own domain",
		"site mysite tenant beta --redirect-domain proxied.org":      "proxied.org points at 104.16.0.1",
	} {
		out, code, calls := h.run(args + " --non-interactive")
		if code != 1 || !strings.Contains(out, want) {
			t.Errorf("%q: exit %d, want 1 with %q\n%s", args, code, want, out)
		}
		wantNone(t, args+" calls", calls, "acme.sh", "nginx -t")
	}
	// --check for a tenant says the same, and changes nothing.
	out, code, _ = h.run("site mysite tenant beta --check old.net --check customer.com")
	if code != 1 || !strings.Contains(out, "belongs to tenant 'acme' of site 'mysite'") || !strings.Contains(out, "ready") {
		t.Errorf("--check for a tenant: exit %d\n%s", code, out)
	}

	// The list is taken away: the file, the record and the certificate go, all kept.
	out, code, calls = h.run("site mysite tenant acme --no-redirect-domains --non-interactive")
	if code != 0 {
		t.Fatalf("--no-redirect-domains: exit %d\n%s", code, out)
	}
	wantAll(t, "calls", calls, "nginx -t\n", "acme.sh --home $ROOT/acme-home --remove -d old.net\n")
	for _, gone := range []string{"nginx/sites-available/t8k-mysite-tenant-acme.conf", "nginx/sites-enabled/t8k-mysite-tenant-acme.conf",
		"home/sites/mysite/tenant-domains/acme.env", "home/sites/mysite/certs/tenants/acme", "etc-t8k/certs/old.net", "acme-home/old.net_ecc"} {
		if h.exists(gone) {
			t.Errorf("%s is still there", gone)
		}
	}
	kept := strings.Join(h.kept(), " ")
	wantAll(t, "kept", kept, "t8k-mysite-tenant-acme.conf", "acme.env", "tenant-certs-acme/fullchain.pem")
	h.sameSiteFiles(t, "taking the list away", site)
}

// A tenant's promote: no build; the Go server is stopped for the switch; the tenant's
// first address becomes a redirect domain under the site's certificate.
func TestDomainsTenantPromote(t *testing.T) {
	h := tenantHost(t)
	if out, code, _ := h.run("site mysite tenant acme --redirect-domain customer.com --redirect-domain old.net --non-interactive"); code != 0 {
		t.Fatalf("adding the names: exit %d\n%s", code, out)
	}
	site := h.siteFiles()

	out, code, calls := h.run("site mysite tenant acme --promote customer.com --non-interactive")
	if code != 0 {
		t.Fatalf("promote: exit %d\n%s\n%s", code, out, calls)
	}
	wantAll(t, "output", out, "Promote customer.com to be the domain of tenant acme", "Nothing is built.", "every tenant of site mysite is away for some seconds",
		"Tenant acme is now at customer.com. acme.example.com redirects to it.")
	order := []string{"go --set-tenant-domain acme=customer.com --dry-run", "systemctl stop tractstack-go@mysite", "go --set-tenant-domain acme=customer.com\n",
		"nginx -t", "systemctl reload nginx", "systemctl start tractstack-go@mysite", "https://customer.com:10001/health", "https://customer.com/\n",
		"https://acme.example.com/t8k-check"}
	last := -1
	for _, step := range order {
		at := strings.Index(calls, step)
		if at < 0 || at < last {
			t.Errorf("%q is missing or out of its place:\n%s", step, calls)
		}
		last = at
	}
	// Nothing is built, the frontend is not restarted, and the names are the same two
	// under the same certificate name: nothing is ordered.
	wantNone(t, "calls", calls, "tractstack-astro", "acme.sh", "tractstack-build")
	if got := h.read("home/sites/mysite/tenant-domains/acme.env"); !strings.HasSuffix(got, "T8K_DOMAIN=customer.com\nT8K_REDIRECT_DOMAINS=acme.example.com,old.net\nT8K_CERT_NAME=customer.com\n") {
		t.Errorf("the record after the promote:\n%s", got)
	}
	if got, want := h.read("nginx/sites-available/t8k-mysite-tenant-acme.conf"), tenantFileFor(t, "customer.com", "acme.example.com old.net"); got != want {
		t.Errorf("the tenant's nginx file after the promote:\n%s\nwant:\n%s", got, want)
	}
	if h.exists("etc-t8k/domains/mysite") {
		t.Error("the promote's folder is left")
	}
	h.sameSiteFiles(t, "a tenant's promote", site)

	// The first address stays a redirect domain whatever list is given next.
	if out, code, _ := h.run("site mysite tenant acme --no-redirect-domains --non-interactive"); code != 0 {
		t.Fatalf("--no-redirect-domains on its own domain: exit %d\n%s", code, out)
	}
	if got := h.read("home/sites/mysite/tenant-domains/acme.env"); !strings.HasSuffix(got, "T8K_DOMAIN=customer.com\nT8K_REDIRECT_DOMAINS=acme.example.com\nT8K_CERT_NAME=customer.com\n") {
		t.Errorf("the record with the list taken away:\n%s", got)
	}

	// Back to its first address: customer.com becomes a redirect domain.
	out, code, calls = h.run("site mysite tenant acme --promote acme.example.com --non-interactive")
	if code != 0 {
		t.Fatalf("promoting back: exit %d\n%s\n%s", code, out, calls)
	}
	if got := h.read("home/sites/mysite/tenant-domains/acme.env"); !strings.HasSuffix(got, "T8K_DOMAIN=acme.example.com\nT8K_REDIRECT_DOMAINS=customer.com\nT8K_CERT_NAME=customer.com\n") {
		t.Errorf("the record after promoting back:\n%s", got)
	}
	wantAll(t, "calls", calls, "go --set-tenant-domain acme=acme.example.com\n", "https://customer.com/t8k-check")
	h.sameSiteFiles(t, "promoting back", site)
}

// What stops a tenant's promote before anything is changed, and what a failure in the
// switch puts back.
func TestDomainsTenantPromoteFailures(t *testing.T) {
	setup := func() *domainsHost {
		h := tenantHost(t)
		if out, code, _ := h.run("site mysite tenant acme --redirect-domain customer.com --non-interactive"); code != 0 {
			t.Fatalf("adding the name: exit %d\n%s", code, out)
		}
		return h
	}
	tenantFiles := []string{"home/sites/mysite/tenant-domains/acme.env", "nginx/sites-available/t8k-mysite-tenant-acme.conf",
		"home/sites/mysite/t8k-go-server/config/t8k/tenants.json", "home/sites/mysite/t8k-go-server/config/acme/brand.json",
		"home/sites/mysite/certs/tenants/acme/fullchain.pem"}

	refusals := []struct {
		name  string
		spoil func(h *domainsHost)
		args  string
		want  string
	}{
		{"not a redirect domain of the tenant", nil, "--promote old.net", "old.net is not a redirect domain of tenant acme"},
		{"a certificate that lacks the name", func(h *domainsHost) {
			h.write("home/sites/mysite/certs/tenants/acme/fullchain.pem", "other.io\n", 0o644)
		}, "--promote customer.com", "The tenant's certificate does not hold customer.com and its wildcard."},
		{"a name behind a proxy", func(h *domainsHost) {
			h.env["RESOLVED"] = "example.com 203.0.113.10\ncustomer.com 104.16.0.1"
		}, "--promote customer.com", "turn the proxy off for customer.com"},
		{"a Go server that cannot", func(h *domainsHost) { h.env["GO_OLD"] = "yes" }, "--promote customer.com", "--set-tenant-domain acme=customer.com --dry-run"},
		{"an earlier promote left half-way", func(h *domainsHost) {
			h.write("etc-t8k/domains/mysite/record", "job=EARLIER\nold=a\nnew=b\n", 0o600)
		}, "--promote customer.com", "An earlier promote on this site stopped half-way (job EARLIER"},
	}
	for _, c := range refusals {
		h := setup()
		if c.spoil != nil {
			c.spoil(h)
		}
		before := map[string]string{}
		for _, file := range tenantFiles {
			before[file] = h.read(file)
		}
		out, code, calls := h.run("site mysite tenant acme " + c.args + " --non-interactive")
		if code != 1 || !strings.Contains(out, c.want) {
			t.Errorf("%s: exit %d, want 1 with %q\n%s", c.name, code, c.want, out)
		}
		wantNone(t, c.name+" calls", calls, "systemctl stop", "nginx -t", "go --set-tenant-domain acme=customer.com\n")
		for file, was := range before {
			if c.name == "a certificate that lacks the name" && strings.HasSuffix(file, "fullchain.pem") {
				continue
			}
			if h.read(file) != was {
				t.Errorf("%s: %s was changed", c.name, file)
			}
		}
	}

	failures := []struct {
		name   string
		break_ func(h *domainsHost)
		want   string
	}{
		{"the Go server's domains cannot be changed", func(h *domainsHost) { h.env["GO_FAILS"] = "yes" }, "The Go server's registered domains could not be changed."},
		{"nginx refuses", func(h *domainsHost) { h.env["NGINX_REFUSES"] = "once" }, "nginx refused the new configuration"},
		{"the Go server does not answer", func(h *domainsHost) { h.env["SITE_DOWN"] = "yes" }, "does not answer under the tenant's new domain"},
		{"the page goes to maintenance", func(h *domainsHost) { h.env["SITE_MAINT"] = "yes" }, "sends the visitor to its maintenance page"},
		{"the old address does not redirect", func(h *domainsHost) { h.env["WRONG_REDIRECT"] = "acme.example.com" }, "The tenant's old domain does not redirect to the new one"},
		{"an unforeseen stop", func(h *domainsHost) { os.Chmod(filepath.Join(h.dir, "nginx/sites-available"), 0o555) }, "The promote stopped before its end."},
	}
	for _, c := range failures {
		h := setup()
		site := h.siteFiles()
		before := map[string]string{}
		for _, file := range tenantFiles {
			before[file] = h.read(file)
		}
		c.break_(h)
		out, code, calls := h.run("site mysite tenant acme --promote customer.com --non-interactive")
		os.Chmod(filepath.Join(h.dir, "nginx/sites-available"), 0o755)
		if code != 1 || !strings.Contains(out, c.want) || !strings.Contains(out, "Putting back what was replaced") {
			t.Fatalf("%s: exit %d, want 1 with %q\n%s\n%s", c.name, code, c.want, out, calls)
		}
		for file, was := range before {
			if got := h.read(file); got != was {
				t.Errorf("%s: %s is not as it was:\n%s\nwas:\n%s", c.name, file, got, was)
			}
		}
		h.sameSiteFiles(t, c.name, site)
		if strings.LastIndex(calls, "systemctl start tractstack-go@mysite") < strings.LastIndex(calls, "systemctl stop tractstack-go@mysite") {
			t.Errorf("%s: the Go server was left stopped:\n%s", c.name, calls)
		}
		if h.exists("etc-t8k/domains/mysite") {
			t.Errorf("%s: the promote's folder is left", c.name)
		}
		// A second promote can be started, and works.
		for _, key := range []string{"GO_FAILS", "NGINX_REFUSES", "SITE_DOWN", "SITE_MAINT", "WRONG_REDIRECT"} {
			delete(h.env, key)
		}
		if out, code, _ := h.run("site mysite tenant acme --promote customer.com --non-interactive"); code != 0 {
			t.Errorf("%s: a promote after the put-back: exit %d\n%s", c.name, code, out)
		}
	}
}

// --forget takes everything of a tenant's own names off the server, deletes nothing,
// and leaves the Go server and the site alone.
func TestDomainsTenantForget(t *testing.T) {
	h := tenantHost(t)
	// Nothing of its own: nothing done, no error.
	out, code, calls := h.run("site mysite tenant beta --forget --non-interactive")
	if code != 0 || !strings.Contains(out, "nothing to forget") {
		t.Errorf("a tenant with nothing: exit %d\n%s", code, out)
	}
	wantNone(t, "calls", calls, "nginx", "acme.sh", "systemctl")

	if out, code, _ := h.run("site mysite tenant acme --redirect-domain customer.com --non-interactive"); code != 0 {
		t.Fatalf("adding the name: exit %d\n%s", code, out)
	}
	if out, code, _ := h.run("site mysite tenant acme --promote customer.com --non-interactive"); code != 0 {
		t.Fatalf("promote: exit %d\n%s", code, out)
	}
	site := h.siteFiles()
	registry := h.read("home/sites/mysite/t8k-go-server/config/t8k/tenants.json")

	// At a terminal, anything but yes changes nothing.
	out, code, calls = h.run("site mysite tenant acme --forget <<<no")
	if code != 1 || !strings.Contains(out, "Its site stops answering there") || !strings.Contains(out, "Nothing was changed.") || strings.Contains(calls, "nginx -t") {
		t.Errorf("answering no: exit %d\n%s", code, out)
	}

	out, code, calls = h.run("site mysite tenant acme --forget --non-interactive")
	if code != 0 {
		t.Fatalf("--forget: exit %d\n%s", code, out)
	}
	wantAll(t, "calls", calls, "nginx -t\n", "systemctl reload nginx\n", "acme.sh --home $ROOT/acme-home --remove -d customer.com\n")
	wantNone(t, "calls", calls, "tractstack-go@", "go --set")
	for _, gone := range []string{"nginx/sites-available/t8k-mysite-tenant-acme.conf", "nginx/sites-enabled/t8k-mysite-tenant-acme.conf",
		"home/sites/mysite/tenant-domains/acme.env", "home/sites/mysite/certs/tenants/acme", "etc-t8k/certs/customer.com"} {
		if h.exists(gone) {
			t.Errorf("%s is still there", gone)
		}
	}
	wantAll(t, "kept", strings.Join(h.kept(), " "), "t8k-mysite-tenant-acme.conf", "acme.env", "tenant-certs-acme/fullchain.pem", "certificate-certs/customer.com")
	if h.read("home/sites/mysite/t8k-go-server/config/t8k/tenants.json") != registry {
		t.Error("--forget touched the Go server's registry")
	}
	h.sameSiteFiles(t, "--forget", site)
}

// A tenant's jobs from StoryKeep: the request names the tenant; a promote is one call.
func TestDomainsTenantJobs(t *testing.T) {
	h := tenantHost(t)
	site := h.siteFiles()

	state, out, code, _ := h.job("T1", `{"action":"check","names":["customer.com","a.com"],"tenant":"acme"}`)
	if code != 0 || state["status"] != "succeeded" {
		t.Fatalf("a tenant's check: exit %d, %v\n%s", code, state, out)
	}
	result, _ := json.Marshal(state["result"])
	wantAll(t, "the check's result", string(result), `"name":"customer.com"`, `"ready":"yes"`, `belongs to site 'mysite'`)

	state, out, code, calls := h.job("T2", `{"action":"set","names":["customer.com"],"tenant":"acme"}`)
	if code != 0 || state["status"] != "succeeded" {
		t.Fatalf("a tenant's set: exit %d, %v\n%s", code, state, out)
	}
	if got, _ := state["result"].(map[string]any); got["domain"] != "acme.example.com" || got["redirectDomains"] != "customer.com" {
		t.Errorf("the set's result: %v", state["result"])
	}
	wantAll(t, "calls", calls, "--reloadcmd $ROOT/etc-t8k/cert-hook.sh customer.com mysite acme\n")
	wantAll(t, "the job's log", h.read("home/sites/mysite/domain-jobs/T2.log"), "Job T2: set customer.com (tenant acme)")

	// The promote: one call, status 0, no build asked for.
	state, out, code, calls = h.job("T3", `{"action":"promote","names":["customer.com"],"tenant":"acme"}`)
	if code != 0 || state["status"] != "succeeded" {
		t.Fatalf("a tenant's promote: exit %d, %v\n%s", code, state, out)
	}
	if got, _ := state["result"].(map[string]any); got["domain"] != "customer.com" || got["redirectDomains"] != "acme.example.com" || got["oldDomain"] != "acme.example.com" {
		t.Errorf("the promote's result: %v", state["result"])
	}
	wantAll(t, "calls", calls, "go --set-tenant-domain acme=customer.com\n")
	h.sameSiteFiles(t, "a tenant's jobs", site)

	// A promote that fails ends as failed, with everything put back.
	h.env["SITE_DOWN"] = "yes"
	state, _, code, _ = h.job("T4", `{"action":"promote","names":["acme.example.com"],"tenant":"acme"}`)
	message, _ := state["message"].(string)
	if code != 1 || state["status"] != "failed" || !strings.Contains(message, "Everything was put back: tenant acme is under customer.com again.") {
		t.Errorf("a failed promote: exit %d, %v", code, state)
	}
	delete(h.env, "SITE_DOWN")

	// A request whose tenant is no id, or is not a tenant of the site, changes nothing.
	for _, request := range []string{
		`{"action":"set","names":["old.net"],"tenant":"../other"}`, `{"action":"set","names":["old.net"],"tenant":["acme"]}`,
		`{"action":"set","names":["old.net"],"tenant":"nobody"}`, `{"action":"set","names":["old.net"],"tenant":"default"}`,
	} {
		state, _, code, calls := h.job("T5", request)
		if code != 1 || state["status"] != "failed" || strings.Contains(calls, "acme.sh") {
			t.Errorf("%s: exit %d, %v", request, code, state)
		}
	}
}

// When the site's own domain is promoted, a tenant that has a record moves with it
// where the record names its first address; a failure puts the tenants' files back too.
func TestDomainsSitePromoteCarriesItsTenants(t *testing.T) {
	setup := func() *domainsHost {
		h := tenantHost(t)
		h.env["RESOLVED"] += "\n*.a.com 203.0.113.10"
		// acme is on its own domain; beta has a redirect domain only.
		if out, code, _ := h.run("site mysite tenant acme --redirect-domain customer.com --non-interactive"); code != 0 {
			t.Fatalf("acme's name: exit %d\n%s", code, out)
		}
		if out, code, _ := h.run("site mysite tenant acme --promote customer.com --non-interactive"); code != 0 {
			t.Fatalf("acme's promote: exit %d\n%s", code, out)
		}
		if out, code, _ := h.run("site mysite tenant beta --redirect-domain old.net --non-interactive"); code != 0 {
			t.Fatalf("beta's name: exit %d\n%s", code, out)
		}
		// The registry as the real Go server would have left it, for the site's promote.
		h.write("home/sites/mysite/t8k-go-server/config/t8k/tenants.json", `{"tenants":{"default":{"domains":["example.com"]}}}`, 0o644)
		return h
	}
	files := []string{"home/sites/mysite/tenant-domains/acme.env", "home/sites/mysite/tenant-domains/beta.env",
		"nginx/sites-available/t8k-mysite-tenant-acme.conf", "nginx/sites-available/t8k-mysite-tenant-beta.conf"}

	h := setup()
	if _, out, code, _ := h.job("P1", `{"action":"promote","names":["a.com"]}`); code != 10 {
		t.Fatalf("turn 1: exit %d\n%s", code, out)
	}
	if out, code, calls := h.run("site mysite --job P1 --non-interactive --built"); code != 0 {
		t.Fatalf("turn 3: exit %d\n%s\n%s", code, out, calls)
	}
	if got := h.read("home/sites/mysite/tenant-domains/acme.env"); !strings.HasSuffix(got, "T8K_DOMAIN=customer.com\nT8K_REDIRECT_DOMAINS=acme.a.com\nT8K_CERT_NAME=customer.com\n") {
		t.Errorf("acme's record:\n%s", got)
	}
	if got := h.read("home/sites/mysite/tenant-domains/beta.env"); !strings.HasSuffix(got, "T8K_DOMAIN=beta.a.com\nT8K_REDIRECT_DOMAINS=old.net\nT8K_CERT_NAME=old.net\n") {
		t.Errorf("beta's record:\n%s", got)
	}
	acme := h.read("nginx/sites-available/t8k-mysite-tenant-acme.conf")
	wantAll(t, "acme's nginx file", acme, "    server_name acme.a.com;\n", "server_name customer.com;")
	wantNone(t, "acme's nginx file", acme, "example.com")
	beta := h.read("nginx/sites-available/t8k-mysite-tenant-beta.conf")
	wantAll(t, "beta's nginx file", beta, "return 301 https://beta.a.com$request_uri;")
	wantNone(t, "beta's nginx file", beta, "example.com")

	// A failure in the switch puts the tenants' files back with the site's.
	h = setup()
	before := map[string]string{}
	for _, file := range files {
		before[file] = h.read(file)
	}
	if _, out, code, _ := h.job("P1", `{"action":"promote","names":["a.com"]}`); code != 10 {
		t.Fatalf("turn 1: exit %d\n%s", code, out)
	}
	h.env["SITE_DOWN"] = "yes"
	if out, code, _ := h.run("site mysite --job P1 --non-interactive --built"); code != 11 {
		t.Fatalf("a failing turn 3: exit %d\n%s", code, out)
	}
	for file, was := range before {
		if got := h.read(file); got != was {
			t.Errorf("after the put-back %s is not as it was:\n%s\nwas:\n%s", file, got, was)
		}
	}
}
