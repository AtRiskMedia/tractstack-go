package startup

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// MoveDomains: an entry that is the old domain, or under it, moves; the parent that
// provisioning registered beside a name of three labels follows that name; nothing else
// is touched.
func TestMoveDomains(t *testing.T) {
	cases := []struct {
		name      string
		domains   []string
		oldDomain string
		newDomain string
		want      []string
	}{
		{"a single-tenant site's domain", []string{"example.com"}, "example.com", "new.org", []string{"new.org"}},
		// Four of the five production sites: the Go server reads "*" as no registered domain.
		{"no registered domain", []string{"*"}, "example.com", "new.org", []string{"*"}},
		{"none at all", []string{}, "example.com", "new.org", []string{}},
		{"nil", nil, "example.com", "new.org", nil},
		// renees on mx0: three labels, registered without the parent. None is added.
		{"three labels and no parent", []string{"renees.freewebpress.com"}, "renees.freewebpress.com", "shop.example.com", []string{"shop.example.com"}},
		{"three labels and no parent, to two labels", []string{"renees.freewebpress.com"}, "renees.freewebpress.com", "renees.com", []string{"renees.com"}},
		// A dedicated site on a SaaS node, as provisioning registers it: the node's name
		// goes when the site moves to a name of its own.
		{"a dedicated site's pair, to two labels", []string{"tenant.node.com", "node.com"}, "tenant.node.com", "customer.com", []string{"customer.com"}},
		{"a dedicated site's pair, to three labels", []string{"tenant.node.com", "node.com"}, "tenant.node.com", "shop.customer.com", []string{"shop.customer.com", "customer.com"}},
		{"back again: no parent is made up", []string{"customer.com"}, "customer.com", "tenant.node.com", []string{"tenant.node.com"}},
		// A multi-tenant install: every tenant moves with the install's domain.
		{"a tenant of a multi-tenant install", []string{"t1.old.com", "old.com"}, "old.com", "new.org", []string{"t1.new.org", "new.org"}},
		{"the default tenant of a multi-tenant install", []string{"old.com"}, "old.com", "new.org", []string{"new.org"}},
		{"a multi-tenant install under three labels", []string{"t1.app.old.com", "app.old.com"}, "app.old.com", "new.org", []string{"t1.new.org", "new.org"}},
		// A tenant with a domain of its own keeps it when the install's domain moves.
		{"a tenant on its own domain", []string{"customer.com"}, "old.com", "new.org", []string{"customer.com"}},
		{"an entry with a scheme and a port", []string{"https://example.com:10001", "example.com"}, "example.com", "new.org", []string{"https://new.org:10001", "new.org"}},
		{"upper case", []string{"Example.COM"}, "example.com", "new.org", []string{"new.org"}},
		{"a name that only ends like the old one", []string{"notexample.com", "example.com.au"}, "example.com", "new.org", []string{"notexample.com", "example.com.au"}},
		{"localhost and a star stay", []string{"http://localhost:4321", "*", "example.com"}, "example.com", "new.org", []string{"http://localhost:4321", "*", "new.org"}},
		{"another name of the tenant stays", []string{"example.com", "other.net"}, "example.com", "new.org", []string{"new.org", "other.net"}},
		{"two entries that come to the same name are one", []string{"www.example.com", "example.com"}, "example.com", "www.example.com", []string{"www.www.example.com", "www.example.com"}},
	}
	for _, c := range cases {
		got := MoveDomains(c.domains, c.oldDomain, c.newDomain)
		if !slices.Equal(got, c.want) || (c.domains == nil) != (got == nil) {
			t.Errorf("%s: MoveDomains(%v, %s, %s) = %v, want %v", c.name, c.domains, c.oldDomain, c.newDomain, got, c.want)
		}
	}
}

func TestMoveSiteURL(t *testing.T) {
	brand := "{\n  \"SITE_INIT\": true,\n  \"SITE_URL\": \"%s\",\n  \"SLOGAN\": \"example.com is in here too\"\n}"
	cases := []struct{ was, want string }{
		{"https://example.com", "https://new.org"},
		{"https://example.com/", "https://new.org/"},
		{"https://t1.example.com", "https://t1.new.org"},
		{"https://example.com:8443", "https://new.org:8443"},
		{"https://Example.com", "https://new.org"},
		{"https://notexample.com", "https://notexample.com"},
		{"https://other.net", "https://other.net"},
		{"", ""},
	}
	for _, c := range cases {
		text := strings.Replace(brand, "%s", c.was, 1)
		got, was, now := moveSiteURL(text, "example.com", "new.org")
		if was != c.was || now != c.want || got != strings.Replace(brand, "%s", c.want, 1) {
			t.Errorf("SITE_URL %q: was %q, now %q, want %q\n%s", c.was, was, now, c.want, got)
		}
	}
	// A brand.json with no SITE_URL is left alone.
	if got, was, now := moveSiteURL(`{"SLOGAN": "x"}`, "example.com", "new.org"); got != `{"SLOGAN": "x"}` || was != now {
		t.Errorf("no SITE_URL: %q %q %q", got, was, now)
	}
}

// domainSite is a backend folder with a registry and each tenant's brand.json.
func domainSite(t *testing.T, tenants map[string][]string, siteURLs map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	previous := config.BackendPath
	config.BackendPath = dir
	t.Cleanup(func() { config.BackendPath = previous })
	registry := tenant.Registry{Tenants: map[string]tenant.Info{}}
	for id, domains := range tenants {
		registry.Tenants[id] = tenant.Info{TenantID: id, Domains: domains, Status: "active", DatabaseType: "sqlite3"}
	}
	write := func(rel, content string) {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := json.MarshalIndent(registry, "", "  ")
	write("config/t8k/tenants.json", string(data))
	for id, siteURL := range siteURLs {
		write("config/"+id+"/brand.json", "{\n  \"SITE_INIT\": true,\n  \"SITE_URL\": \""+siteURL+"\",\n  \"SLOGAN\": \"kept\"\n}")
	}
	return dir
}

// captured runs fn and returns what it printed.
func captured(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	previous := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	runErr := fn()
	w.Close()
	os.Stdout = previous
	out, _ := io.ReadAll(r)
	return string(out), runErr
}

func registryDomains(t *testing.T) map[string][]string {
	t.Helper()
	registry, err := tenant.LoadTenantRegistry()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for id, info := range registry.Tenants {
		out[id] = info.Domains
	}
	return out
}

func TestSetDomain(t *testing.T) {
	// A multi-tenant install with two tenants, one of them on a domain of its own.
	dir := domainSite(t,
		map[string][]string{"default": {"old.com"}, "t1": {"t1.old.com", "old.com"}, "t2": {"customer.com"}},
		map[string]string{"default": "https://old.com", "t1": "https://t1.old.com", "t2": "https://customer.com"})
	registryBefore, _ := os.ReadFile(filepath.Join(dir, "config/t8k/tenants.json"))
	brandBefore, _ := os.ReadFile(filepath.Join(dir, "config/t1/brand.json"))

	// The dry run says everything and changes nothing.
	out, err := captured(t, func() error { return SetDomain("old.com", "new.org", true) })
	if err != nil {
		t.Fatal(err)
	}
	want := "tenant default: domains [old.com] -> [new.org]\n" +
		"tenant t1: domains [t1.old.com old.com] -> [t1.new.org new.org]\n" +
		"tenant default: SITE_URL https://old.com -> https://new.org\n" +
		"tenant t1: SITE_URL https://t1.old.com -> https://t1.new.org\n"
	if out != want {
		t.Errorf("the dry run printed:\n%s\nwant:\n%s", out, want)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "config/t8k/tenants.json")); string(after) != string(registryBefore) {
		t.Error("the dry run changed the registry")
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "config/t1/brand.json")); string(after) != string(brandBefore) {
		t.Error("the dry run changed a brand.json")
	}

	out, err = captured(t, func() error { return SetDomain("old.com", "new.org", false) })
	if err != nil || out != want {
		t.Fatalf("the real run: %v\n%s", err, out)
	}
	domains := registryDomains(t)
	if !slices.Equal(domains["default"], []string{"new.org"}) || !slices.Equal(domains["t1"], []string{"t1.new.org", "new.org"}) || !slices.Equal(domains["t2"], []string{"customer.com"}) {
		t.Errorf("the registry after: %v", domains)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "config/t1/brand.json")); string(after) != strings.Replace(string(brandBefore), "https://t1.old.com", "https://t1.new.org", 1) {
		t.Errorf("t1's brand.json:\n%s", after)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "config/t2/brand.json")); !strings.Contains(string(after), "https://customer.com") {
		t.Errorf("t2's brand.json was touched:\n%s", after)
	}
	// Again: there is nothing left to move, and that is not an error.
	if out, err = captured(t, func() error { return SetDomain("old.com", "new.org", false) }); err != nil || out != "" {
		t.Errorf("a second run: %v, printed %q", err, out)
	}

	// A site with no registered domain (four of the five production sites): only
	// SITE_URL moves.
	dir = domainSite(t, map[string][]string{"default": {"*"}}, map[string]string{"default": "https://old.com"})
	out, err = captured(t, func() error { return SetDomain("old.com", "new.org", false) })
	if err != nil || out != "tenant default: SITE_URL https://old.com -> https://new.org\n" {
		t.Errorf("no registered domain: %v\n%s", err, out)
	}
	if domains := registryDomains(t); !slices.Equal(domains["default"], []string{"*"}) {
		t.Errorf("the registry of a site with no registered domain: %v", domains)
	}
	// A tenant with no brand.json is not an error.
	domainSite(t, map[string][]string{"default": {"old.com"}}, nil)
	if _, err = captured(t, func() error { return SetDomain("old.com", "new.org", false) }); err != nil {
		t.Errorf("no brand.json: %v", err)
	}

	for _, pair := range [][2]string{{"old.com", "old.com"}, {"Not A Host", "new.org"}, {"old.com", "new.org; id"}, {"", "new.org"}} {
		if _, err := captured(t, func() error { return SetDomain(pair[0], pair[1], false) }); err == nil {
			t.Errorf("SetDomain(%q, %q) was accepted", pair[0], pair[1])
		}
	}
}

// tenantSite is a multi-tenant install at install.com: the backend folder domainSite
// makes, inside a site's folder that has the site.env the installer writes.
func tenantSite(t *testing.T, tenants map[string][]string, siteURLs map[string]string) string {
	t.Helper()
	dir := domainSite(t, tenants, siteURLs)
	// The backend is <site>/t8k-go-server: move what domainSite made there.
	site := t.TempDir()
	backend := filepath.Join(site, "t8k-go-server")
	if err := os.Rename(dir, backend); err != nil {
		t.Fatal(err)
	}
	config.BackendPath = backend
	if err := os.WriteFile(filepath.Join(site, "site.env"), []byte("PORT=20001\nT8K_DOMAIN=install.com\nT8K_REDIRECT_DOMAINS=\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	previous := config.EnableMultiTenant
	config.EnableMultiTenant = true
	t.Cleanup(func() { config.EnableMultiTenant = previous })
	return backend
}

func TestTenantDomains(t *testing.T) {
	for _, c := range []struct {
		domain string
		want   []string
	}{
		{"t1.install.com", []string{"t1.install.com", "install.com"}},
		{"customer.com", []string{"customer.com"}},
		// A domain of its own with three labels gets no parent: the tenant has nothing
		// to share with customer.com.
		{"shop.customer.com", []string{"shop.customer.com"}},
		{"t1.customer.com", []string{"t1.customer.com"}},
	} {
		if got := TenantDomains("t1", "install.com", c.domain); !slices.Equal(got, c.want) {
			t.Errorf("TenantDomains(t1, install.com, %s) = %v, want %v", c.domain, got, c.want)
		}
	}
}

func TestSetTenantDomain(t *testing.T) {
	backend := tenantSite(t,
		map[string][]string{"default": {"install.com"}, "t1": {"t1.install.com", "install.com"}, "t2": {"t2.install.com", "install.com"}, "t3": {"taken.org"}},
		map[string]string{"t1": "https://t1.install.com", "t2": "https://t2.install.com"})
	registryBefore, _ := os.ReadFile(filepath.Join(backend, "config/t8k/tenants.json"))
	t2Before, _ := os.ReadFile(filepath.Join(backend, "config/t2/brand.json"))

	// The dry run says everything and changes nothing.
	want := "tenant t1: domains [t1.install.com install.com] -> [customer.com]\n" +
		"tenant t1: SITE_URL https://t1.install.com -> https://customer.com\n"
	out, err := captured(t, func() error { return SetTenantDomain("t1", "customer.com", true) })
	if err != nil || out != want {
		t.Fatalf("the dry run: %v\n%s", err, out)
	}
	if after, _ := os.ReadFile(filepath.Join(backend, "config/t8k/tenants.json")); string(after) != string(registryBefore) {
		t.Error("the dry run changed the registry")
	}

	// To a domain of its own: registered under exactly that; SITE_URL follows.
	if out, err = captured(t, func() error { return SetTenantDomain("t1", "customer.com", false) }); err != nil || out != want {
		t.Fatalf("to its own domain: %v\n%s", err, out)
	}
	domains := registryDomains(t)
	if !slices.Equal(domains["t1"], []string{"customer.com"}) {
		t.Errorf("t1 after: %v", domains["t1"])
	}
	// Nobody else's entry is touched.
	if !slices.Equal(domains["t2"], []string{"t2.install.com", "install.com"}) || !slices.Equal(domains["default"], []string{"install.com"}) || !slices.Equal(domains["t3"], []string{"taken.org"}) {
		t.Errorf("the other tenants after: %v", domains)
	}
	if after, _ := os.ReadFile(filepath.Join(backend, "config/t2/brand.json")); string(after) != string(t2Before) {
		t.Error("t2's brand.json was touched")
	}
	if after, _ := os.ReadFile(filepath.Join(backend, "config/t1/brand.json")); !strings.Contains(string(after), `"SITE_URL": "https://customer.com"`) || !strings.Contains(string(after), `"SLOGAN": "kept"`) {
		t.Errorf("t1's brand.json:\n%s", after)
	}
	// Again: nothing left to do, and no error.
	if out, err = captured(t, func() error { return SetTenantDomain("t1", "customer.com", false) }); err != nil || out != "" {
		t.Errorf("a second run: %v, printed %q", err, out)
	}

	// Back to its first address: the pair provisioning writes.
	out, err = captured(t, func() error { return SetTenantDomain("t1", "t1.install.com", false) })
	if err != nil || out != "tenant t1: domains [customer.com] -> [t1.install.com install.com]\ntenant t1: SITE_URL https://customer.com -> https://t1.install.com\n" {
		t.Fatalf("back: %v\n%s", err, out)
	}
	if after, _ := os.ReadFile(filepath.Join(backend, "config/t8k/tenants.json")); string(after) != string(registryBefore) {
		t.Errorf("the registry is not what it was at the start:\n%s", after)
	}

	// A SITE_URL the admin has set to something else is left alone.
	if err := os.WriteFile(filepath.Join(backend, "config/t2/brand.json"), []byte(`{"SITE_URL": "https://elsewhere.net"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err = captured(t, func() error { return SetTenantDomain("t2", "second.org", false) }); err != nil || out != "tenant t2: domains [t2.install.com install.com] -> [second.org]\n" {
		t.Errorf("a SITE_URL of its own: %v\n%s", err, out)
	}

	for name, call := range map[string]func() error{
		"a domain another tenant has":       func() error { return SetTenantDomain("t1", "taken.org", false) },
		"a domain another tenant just took": func() error { return SetTenantDomain("t1", "second.org", false) },
		"the install's domain":              func() error { return SetTenantDomain("t1", "install.com", false) },
		"another tenant's first address":    func() error { return SetTenantDomain("t1", "t2.install.com", false) },
		"a made-up place under the install": func() error { return SetTenantDomain("t1", "www.install.com", false) },
		"the default tenant":                func() error { return SetTenantDomain("default", "customer.com", false) },
		"a tenant there is none of":         func() error { return SetTenantDomain("nobody", "customer.com", false) },
		"no hostname":                       func() error { return SetTenantDomain("t1", "Not A Host", false) },
	} {
		before, _ := os.ReadFile(filepath.Join(backend, "config/t8k/tenants.json"))
		if _, err := captured(t, call); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if after, _ := os.ReadFile(filepath.Join(backend, "config/t8k/tenants.json")); string(after) != string(before) {
			t.Errorf("%s: the registry was changed", name)
		}
	}

	// A tenant that is not active is refused, and so is a single-tenant install.
	if _, err := tenant.UpdateRegistry(func(r *tenant.Registry) error {
		info := r.Tenants["t3"]
		info.Status = "reserved"
		r.Tenants["t3"] = info
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := captured(t, func() error { return SetTenantDomain("t3", "third.org", false) }); err == nil {
		t.Error("a reserved tenant: accepted")
	}
	config.EnableMultiTenant = false
	if _, err := captured(t, func() error { return SetTenantDomain("t1", "customer.com", false) }); err == nil {
		t.Error("a single-tenant install: accepted")
	}
}

// RemoveTenant takes out the one tenant it is told, and nobody else's entry changes.
func TestRemoveTenant(t *testing.T) {
	backend := tenantSite(t, map[string][]string{"default": {"install.com"}, "t1": {"t1.install.com", "install.com"}, "t2": {"t2.install.com", "install.com"}}, nil)
	path := filepath.Join(backend, "config/t8k/tenants.json")
	before, _ := os.ReadFile(path)
	want := "tenant t1: removed, with domains [t1.install.com install.com]\n"
	if out, err := captured(t, func() error { return RemoveTenant("t1", true) }); err != nil || out != want {
		t.Fatalf("the dry run: %v\n%s", err, out)
	}
	for _, id := range []string{"default", "nobody", "", "../t2"} {
		if _, err := captured(t, func() error { return RemoveTenant(id, false) }); err == nil {
			t.Errorf("%q: accepted", id)
		}
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("the registry was changed")
	}
	if out, err := captured(t, func() error { return RemoveTenant("t1", false) }); err != nil || out != want {
		t.Fatalf("%v\n%s", err, out)
	}
	domains := registryDomains(t)
	if _, there := domains["t1"]; there || len(domains) != 2 || !slices.Equal(domains["t2"], []string{"t2.install.com", "install.com"}) {
		t.Errorf("after: %v", domains)
	}
	config.EnableMultiTenant = false
	if _, err := captured(t, func() error { return RemoveTenant("t2", false) }); err == nil {
		t.Error("a single-tenant install: accepted")
	}
}
