package scriptstest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// renderTenantFile prints the nginx file of tenant "acme" of the multi-tenant site
// "default" at install.com.
func renderTenantFile(t *testing.T, domain, redirects string) string {
	t.Helper()
	out, code := runNames(t, []string{"nginx_tenant_file"},
		"SITE_ID=default DOMAIN=install.com ALLOCATED_ASTRO_PORT=20001 TENANT_ID=acme\n"+
			"read -ra TENANT_REDIRECT_DOMAINS <<<\"${REDIRECTS:-}\"\nnginx_tenant_file\n",
		"TENANT_DOMAIN="+domain, "REDIRECTS="+redirects)
	if code != 0 {
		t.Fatalf("nginx_tenant_file %s %q: exit %d\n%s", domain, redirects, code, out)
	}
	return out
}

// A tenant's nginx file: nothing for a tenant with no names of its own; the tenant's
// own domain served with the tenant's folders and certificate; its redirect domains;
// and its first address, once it has left it, redirecting under the site's certificate.
func TestNginxTenantFile(t *testing.T) {
	siteCerts := "    ssl_certificate /home/t8k/sites/default/certs/fullchain.pem;\n" +
		"    ssl_certificate_key /home/t8k/sites/default/certs/privkey.pem;\n"
	tenantCerts := "    ssl_certificate /home/t8k/sites/default/certs/tenants/acme/fullchain.pem;\n" +
		"    ssl_certificate_key /home/t8k/sites/default/certs/tenants/acme/privkey.pem;\n"
	redirect := func(names, certs, target string) string {
		return "\nserver {\n    listen 80;\n    server_name " + names + ";\n    return 301 https://" + target + "$request_uri;\n}\n\n" +
			"server {\n    listen 443 ssl;\n    http2 on;\n    server_name " + names + ";\n" + certs +
			"    return 301 https://" + target + "$request_uri;\n}\n"
	}
	header := "# Written by TractStack (t8k-domains.sh). It is written again whole: do not edit it.\n"

	// No names of its own: the site's own file answers the tenant.
	if out := renderTenantFile(t, "acme.install.com", ""); out != "" {
		t.Errorf("a tenant with no names of its own prints:\n%s", out)
	}

	// Redirect domains only: the tenant stays at its first address.
	if got, want := renderTenantFile(t, "acme.install.com", "old.net other.org"),
		header+redirect("old.net *.old.net other.org *.other.org", tenantCerts, "acme.install.com"); got != want {
		t.Errorf("redirect domains only:\n%s\nwant:\n%s", got, want)
	}

	// A domain of its own, with its first address and one more name redirecting to it.
	out := renderTenantFile(t, "customer.com", "acme.install.com old.net")
	for _, want := range []string{
		header,
		redirect("www.customer.com", tenantCerts, "customer.com"),
		"server {\n    listen 80;\n    server_name customer.com;\n    return 301 https://$host$request_uri;\n}\n",
		"    server_name customer.com;\n" + tenantCerts + "\n    location / {\n        proxy_pass http://127.0.0.1:20001;\n        proxy_set_header Host $host;\n",
		"        alias /home/t8k/sites/default/t8k-go-server/config/acme/media/;\n",
		"        alias /home/t8k/sites/default/t8k-go-server/config/acme/custom/;\n",
		"        add_header Content-Security-Policy $t8k_default_upload_csp always;\n",
		redirect("old.net *.old.net", tenantCerts, "customer.com"),
		// The first address is one exact name, under the site's own certificate.
		redirect("acme.install.com", siteCerts, "customer.com"),
	} {
		if !strings.Contains(out, want) {
			t.Errorf("a tenant on its own domain: the file lacks:\n%s\nin:\n%s", want, out)
		}
	}
	// No block of the tenant's answers anything else under the install's domain.
	for _, refused := range []string{"*.install.com", "$tenant_dir", "server_name install.com"} {
		if strings.Contains(out, refused) {
			t.Errorf("a tenant's file holds %q:\n%s", refused, out)
		}
	}
	if strings.Count(out, "server_name") != 8 {
		t.Errorf("a tenant on its own domain: %d server_name lines, want 8:\n%s", strings.Count(out, "server_name"), out)
	}

	// A domain of its own and nothing else.
	out = renderTenantFile(t, "customer.com", "")
	if strings.Count(out, "server_name") != 4 || strings.Contains(out, "install.com") {
		t.Errorf("a tenant on its own domain alone:\n%s", out)
	}
}

// The certificate hook with a tenant hands the pair to that tenant's folder in the
// site, made by the t8k user; without one it is as it was; a tenant that is no id is
// refused before anything is touched.
func TestCertHookForATenant(t *testing.T) {
	h, hook, local := renderCertHook(t)
	for _, want := range []string{"tenant=\"${3:-}\"", "live+=\"/tenants/${tenant}\"", "runuser -u t8k -- mkdir -p -m 700"} {
		if !strings.Contains(hook, want) {
			t.Errorf("the hook lacks %q", want)
		}
	}
	h.write("store/customer.com/privkey.pem", "KEY", 0o600)
	h.write("store/customer.com/fullchain.pem", "CERT", 0o600)
	if err := os.MkdirAll(filepath.Join(h.dir, "t8k-sites/default/certs"), 0o755); err != nil {
		t.Fatal(err)
	}
	h.write("t8k-sites/default/certs/fullchain.pem", "THE SITE'S", 0o600)

	out, code, calls := h.runHook(local, "customer.com", "default", "acme")
	if code != 0 {
		t.Fatalf("the hook with a tenant: exit %d\n%s", code, out)
	}
	for _, file := range []string{"privkey.pem", "fullchain.pem"} {
		if _, err := os.Stat(filepath.Join(h.dir, "t8k-sites/default/certs/tenants/acme", file)); err != nil {
			t.Errorf("the tenant's %s: %v", file, err)
		}
	}
	if got, _ := os.ReadFile(filepath.Join(h.dir, "t8k-sites/default/certs/tenants/acme/fullchain.pem")); string(got) != "CERT" {
		t.Errorf("the tenant's certificate: %q", got)
	}
	// The site's own pair is not touched.
	if got, _ := os.ReadFile(filepath.Join(h.dir, "t8k-sites/default/certs/fullchain.pem")); string(got) != "THE SITE'S" {
		t.Errorf("the site's own certificate was replaced: %q", got)
	}
	if !strings.Contains(calls, "runuser -u t8k --") || !strings.HasSuffix(calls, "systemctl reload nginx\n") {
		t.Errorf("the hook's calls:\n%s", calls)
	}
	if info, err := os.Stat(filepath.Join(h.dir, "t8k-sites/default/certs/tenants/acme")); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the tenant's folder: %v, %v", info, err)
	}

	for _, tenant := range []string{"../other", "a", "Acme", "acme/x", "-acme"} {
		out, code, calls := h.runHook(local, "customer.com", "default", tenant)
		if code == 0 || !strings.Contains(out, "not a tenant id") || calls != "" {
			t.Errorf("tenant %q: exit %d, calls %q\n%s", tenant, code, calls, out)
		}
	}
}

// The certificate of a tenant is installed with the tenant as the hook's third word;
// a site's own has two words, as before.
func TestInstallCertificateNamesTheTenant(t *testing.T) {
	body := `
sudo() { shift 4; printf '%s\n' "reload: $4 $2 $5${6:+ $6}"; cat >/dev/null; }
ACME_HOME=/root/.acme.sh CERT_STORE=/etc/t8k/certs CERT_HOOK=/etc/t8k/cert-hook.sh SITE_ID=default
DOMAIN=customer.com REDIRECT_DOMAINS=()
install_certificate
TENANT_ID=acme
install_certificate
`
	out, code := runNames(t, []string{"certificate_order", "certificate_name", "install_certificate"}, body)
	want := "reload: /etc/t8k/cert-hook.sh customer.com default\nreload: /etc/t8k/cert-hook.sh customer.com default acme\n"
	if code != 0 || out != want {
		t.Errorf("exit %d\n%s\nwant:\n%s", code, out, want)
	}
}

// No name is claimed twice on a server, by a site or by a tenant: a tenant's domain and
// redirect domains are refused to everyone else, in words that name the tenant.
func TestRedirectNamesFaultKnowsTenants(t *testing.T) {
	others := "default multi install.com -\n" +
		"default/acme tenant customer.com acme.install.com,old.net\n" +
		"default/beta tenant beta.install.com beta-old.org\n" +
		"other single other.org -\n"
	cases := []struct {
		site, domain, kind, names, want string
	}{
		// Another site, the install itself, and another tenant are all refused a tenant's names.
		{"other", "other.org", "single", "customer.com", "'customer.com' belongs to tenant 'acme' of site 'default' of this server (its domain is customer.com)."},
		{"other", "other.org", "single", "www.customer.com", "belongs to tenant 'acme' of site 'default'"},
		{"default", "install.com", "multi", "old.net", "'old.net' belongs to tenant 'acme' of site 'default' of this server (old.net is one of its redirect domains)."},
		{"default/beta", "beta.install.com", "single", "sub.old.net", "belongs to tenant 'acme' of site 'default'"},
		{"default/beta", "beta.install.com", "single", "customer.com", "belongs to tenant 'acme' of site 'default'"},
		// A tenant is refused the install's names and another site's.
		{"default/beta", "beta.install.com", "single", "install.com", "belongs to site 'default'"},
		{"default/beta", "beta.install.com", "single", "gamma.install.com", "belongs to site 'default'"},
		{"default/beta", "beta.install.com", "single", "other.org", "belongs to site 'other'"},
		// A tenant's own names are its own: its present list is not held against it.
		{"default/acme", "customer.com", "single", "old.net", ""},
		{"default/beta", "beta.install.com", "single", "beta-old.org new.io", ""},
		// A name nobody has.
		{"default", "install.com", "multi", "free.io", ""},
	}
	for _, c := range cases {
		body := "sites_names() { printf '%s' \"$OTHERS\"; }\n" +
			"redirect_names_fault " + c.site + " " + c.domain + " " + c.kind + " " + quoteWords(c.names) + "\necho END\n"
		out, code := runNames(t, []string{"valid_hostname", "redirect_names_fault"}, body, "OTHERS="+others)
		if code != 0 {
			t.Errorf("%s %q: exit %d\n%s", c.site, c.names, code, out)
			continue
		}
		fault := strings.TrimSuffix(out, "END\n")
		if c.want == "" && fault != "" {
			t.Errorf("%s %q is refused: %s", c.site, c.names, fault)
		}
		if c.want != "" && (!strings.Contains(fault, c.want) || strings.Count(fault, "\n") != 1) {
			t.Errorf("%s %q: want one line with %q, got %q", c.site, c.names, c.want, fault)
		}
	}
}

// sites_names lists, after a multi-tenant site, each tenant that has a record.
func TestSitesNamesListsTenants(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, content string) {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("sites/default/site.env", "T8K_DOMAIN=install.com\nT8K_REDIRECT_DOMAINS=\n")
	write("sites/default/src/tractstack-go/.env", "ENABLE_MULTI_TENANT=true\n")
	write("sites/default/tenant-domains/acme.env", "T8K_DOMAIN=customer.com\nT8K_REDIRECT_DOMAINS=acme.install.com,old.net\nT8K_CERT_NAME=customer.com\n")
	write("sites/default/tenant-domains/beta.env", "T8K_DOMAIN=beta.install.com\nT8K_REDIRECT_DOMAINS=beta-old.org\n")
	write("sites/default/tenant-domains/notes.txt", "not a record\n")
	write("sites/other/site.env", "T8K_DOMAIN=other.org\nT8K_REDIRECT_DOMAINS=a.com\n")

	// sites_names reads /home/t8k/sites as root: here the folder is the test's and sudo
	// is the shell itself.
	source := strings.Replace(installerFunctions(t, "sites_names"), "/home/t8k/sites", filepath.Join(dir, "sites"), 1)
	out, code := runBashScript(t, dir, "names.sh", "sudo() { \"$@\"; }\n"+source+"\nsites_names\n", nil)
	want := "default multi install.com -\n" +
		"default/acme tenant customer.com acme.install.com,old.net\n" +
		"default/beta tenant beta.install.com beta-old.org\n" +
		"other single other.org a.com\n"
	if code != 0 || out != want {
		t.Errorf("exit %d\n%s\nwant:\n%s", code, out, want)
	}
}

// Uninstalling a multi-tenant site takes every tenant's nginx file with it and ends
// every tenant's certificate, by the name in the tenant's record. Another site's files
// stay.
func TestUninstallSiteWithTenantDomains(t *testing.T) {
	home := uninstallHome(t)
	write := func(rel, content string) {
		path := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("sites/mysite/site.env", "PORT=20001\nT8K_DOMAIN=install.com\nT8K_REDIRECT_DOMAINS=\nT8K_CERT_NAME=install.com\n")
	// acme is on a domain of its own; beta has a redirect domain only; gamma's record
	// names no certificate.
	write("sites/mysite/tenant-domains/acme.env", "T8K_DOMAIN=customer.com\nT8K_REDIRECT_DOMAINS=acme.install.com\nT8K_CERT_NAME=customer.com\n")
	write("sites/mysite/tenant-domains/beta.env", "T8K_DOMAIN=beta.install.com\nT8K_REDIRECT_DOMAINS=beta-old.org\nT8K_CERT_NAME=beta-old.org\n")
	write("sites/mysite/tenant-domains/gamma.env", "T8K_DOMAIN=gamma.install.com\nT8K_REDIRECT_DOMAINS=\n")
	for _, name := range []string{"install.com", "customer.com", "beta-old.org", "stranger.net"} {
		write("etc-t8k/certs/"+name+"/privkey.pem", "KEY\n")
		write("root-acme/"+name+"_ecc/"+name+".key", "KEY\n")
	}
	for _, dir := range []string{"sites-available", "sites-enabled"} {
		write("nginx/"+dir+"/t8k-mysite.conf", "site\n")
		write("nginx/"+dir+"/t8k-mysite-tenant-acme.conf", "acme\n")
		write("nginx/"+dir+"/t8k-mysite-tenant-beta.conf", "beta\n")
		write("nginx/"+dir+"/t8k-other-tenant-acme.conf", "another site's\n")
	}
	acme := "#!/bin/bash\necho \"acme.sh $*\" >>\"$CALLS\"\n"
	if err := os.WriteFile(filepath.Join(home, "root-acme/acme.sh"), []byte(acme), 0o755); err != nil {
		t.Fatal(err)
	}
	out, code := runUninstallerFunctions(t, home, "remove_site mysite\n")
	if code != 0 {
		t.Fatalf("remove_site: exit %d\n%s", code, out)
	}
	calls, _ := os.ReadFile(filepath.Join(home, "calls"))
	acmeHome := filepath.Join(home, "root-acme")
	want := "acme.sh --home " + acmeHome + " --remove -d install.com\n" +
		"acme.sh --home " + acmeHome + " --remove -d customer.com\n" +
		"acme.sh --home " + acmeHome + " --remove -d beta-old.org\n"
	if string(calls) != want {
		t.Errorf("acme.sh calls:\n%s\nwant:\n%s", calls, want)
	}
	for _, gone := range []string{"sites/mysite", "etc-t8k/certs/install.com", "etc-t8k/certs/customer.com", "etc-t8k/certs/beta-old.org",
		"root-acme/customer.com_ecc", "root-acme/beta-old.org_ecc",
		"nginx/sites-available/t8k-mysite-tenant-acme.conf", "nginx/sites-enabled/t8k-mysite-tenant-acme.conf",
		"nginx/sites-available/t8k-mysite-tenant-beta.conf", "nginx/sites-enabled/t8k-mysite-tenant-beta.conf"} {
		if exists(filepath.Join(home, gone)) {
			t.Errorf("%s is still there", gone)
		}
	}
	for _, stays := range []string{"etc-t8k/certs/stranger.net/privkey.pem", "root-acme/stranger.net_ecc/stranger.net.key",
		"nginx/sites-available/t8k-other-tenant-acme.conf", "nginx/sites-enabled/t8k-other-tenant-acme.conf"} {
		if !exists(filepath.Join(home, stays)) {
			t.Errorf("%s was taken away", stays)
		}
	}
	// Everything taken is kept, not deleted.
	for _, pattern := range []string{"nginx/sites-available/t8k-mysite-tenant-acme.conf", "certificate/store/customer.com/privkey.pem", "certificate/acme/beta-old.org_ecc"} {
		if kept, _ := filepath.Glob(filepath.Join(home, "removed", "mysite-*", pattern)); len(kept) != 1 {
			t.Errorf("%s is not kept in removed/: %v", pattern, kept)
		}
	}
}
