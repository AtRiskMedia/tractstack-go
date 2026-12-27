package startup

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// SetDomain moves a site from one domain to another in what the Go server keeps on disk:
// each tenant's registered domains (tenants.json) and each tenant's SITE_URL
// (brand.json). It prints one line for each change and nothing else; with dryRun it
// changes nothing. It starts no server.
//
// It is what t8k-domains.sh runs when a redirect domain is promoted to be the site's
// domain, and it must run while the site's Go server is stopped: the server holds the
// registry in memory and writes the file whole from there, so a change made under a
// running server would be lost at its next write.
//
// A name moves when it is oldDomain, or is under it: on a multi-tenant install every
// tenant's <tenant>.<old> becomes <tenant>.<new>. Nothing else is touched.
func SetDomain(oldDomain, newDomain string, dryRun bool) error {
	if err := config.Err(); err != nil {
		return fmt.Errorf("invalid configuration (.env or environment):\n%w", err)
	}
	if !services.ValidHostname(oldDomain) || !services.ValidHostname(newDomain) {
		return fmt.Errorf("both names must be hostnames: %q, %q", oldDomain, newDomain)
	}
	if oldDomain == newDomain {
		return fmt.Errorf("the two names are the same: %s", oldDomain)
	}

	registry, err := tenant.LoadTenantRegistry()
	if err != nil {
		return err
	}
	tenantIDs := make([]string, 0, len(registry.Tenants))
	for id := range registry.Tenants {
		tenantIDs = append(tenantIDs, id)
	}
	slices.Sort(tenantIDs)

	moved := map[string][]string{}
	for _, id := range tenantIDs {
		before := registry.Tenants[id].Domains
		after := MoveDomains(before, oldDomain, newDomain)
		if !slices.Equal(before, after) {
			moved[id] = after
			fmt.Printf("tenant %s: domains %v -> %v\n", id, before, after)
		}
	}
	if len(moved) > 0 && !dryRun {
		if _, err := tenant.UpdateRegistry(func(r *tenant.Registry) error {
			for id, domains := range moved {
				info := r.Tenants[id]
				info.Domains = domains
				r.Tenants[id] = info
			}
			return nil
		}); err != nil {
			return err
		}
	}

	for _, id := range tenantIDs {
		path := filepath.Join(config.BackendPath, "config", id, "brand.json")
		data, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return fmt.Errorf("tenant %s: %w", id, err)
		}
		after, was, now := moveSiteURL(string(data), oldDomain, newDomain)
		if was == now {
			continue
		}
		fmt.Printf("tenant %s: SITE_URL %s -> %s\n", id, was, now)
		if dryRun {
			continue
		}
		if err := utilities.WriteFileAtomic(path, []byte(after), 0o644); err != nil {
			return fmt.Errorf("tenant %s: %w", id, err)
		}
	}
	return nil
}

// moveHost returns where a host goes: oldDomain to newDomain, a name under oldDomain to
// the same name under newDomain. Any other host stays, and ok is false.
func moveHost(host, oldDomain, newDomain string) (string, bool) {
	host = strings.ToLower(host)
	if host == oldDomain {
		return newDomain, true
	}
	if prefix, under := strings.CutSuffix(host, "."+oldDomain); under {
		return prefix + "." + newDomain, true
	}
	return host, false
}

// entryHost returns the host of one registered domain, which may be a bare name or
// carry a scheme and a port ("https://example.com:10001"). "*" and what is not a name
// give "".
func entryHost(entry string) string {
	entry = strings.TrimSpace(entry)
	if entry == "" || entry == "*" {
		return ""
	}
	if !strings.Contains(entry, "://") {
		entry = "https://" + entry
	}
	u, err := url.Parse(entry)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// parentOf returns a name without its first label when it has three labels or more: the
// parent that provisioning registers beside such a name (services.provisionDomains).
func parentOf(host string) string {
	if parts := strings.Split(host, "."); len(parts) >= 3 {
		return strings.Join(parts[1:], ".")
	}
	return ""
}

// replaceHost puts a new host into an entry in place of its old one, keeping the
// entry's scheme and port.
func replaceHost(entry, oldHost, newHost string) string {
	at := strings.Index(strings.ToLower(entry), oldHost)
	if at < 0 {
		return entry
	}
	return entry[:at] + newHost + entry[at+len(oldHost):]
}

// MoveDomains returns a tenant's registered domains after the site's domain has moved
// from oldDomain to newDomain.
//
// An entry that is oldDomain, or under it, moves with it. Provisioning registers a name
// of three or more labels together with its parent, so that the session cookie of a
// tenant on a shared server can be shared with the server's own name. When a tenant has
// such an entry and that parent beside it, the parent follows the entry: it becomes the
// parent of the entry's new name, or goes when the new name has none (two labels). A
// tenant that has no such parent gets none. Every other entry, "*" among them, is kept
// as it is.
func MoveDomains(domains []string, oldDomain, newDomain string) []string {
	if len(domains) == 0 {
		return domains
	}
	hosts := make([]string, len(domains))
	for i, entry := range domains {
		hosts[i] = entryHost(entry)
	}

	// Which entry is the derived parent of an entry that moves, and what it becomes
	// ("" for: it goes).
	parentBecomes := map[int]string{}
	for i, host := range hosts {
		if host == "" {
			continue
		}
		moved, ok := moveHost(host, oldDomain, newDomain)
		if !ok {
			continue
		}
		if parent := parentOf(host); parent != "" {
			for j, other := range hosts {
				if j != i && other == parent {
					parentBecomes[j] = parentOf(moved)
				}
			}
		}
	}

	out := make([]string, 0, len(domains))
	seen := map[string]bool{}
	add := func(entry string) {
		if !seen[entry] {
			seen[entry] = true
			out = append(out, entry)
		}
	}
	for i, entry := range domains {
		host := hosts[i]
		if becomes, isParent := parentBecomes[i]; isParent {
			if becomes != "" {
				add(replaceHost(entry, host, becomes))
			}
			continue
		}
		if host == "" {
			add(entry)
			continue
		}
		if moved, ok := moveHost(host, oldDomain, newDomain); ok {
			add(replaceHost(entry, host, moved))
			continue
		}
		add(entry)
	}
	return out
}

var siteURLPattern = regexp.MustCompile(`("SITE_URL"\s*:\s*")([^"\\]*)(")`)

// moveSiteURL moves the SITE_URL of a brand.json, in the file's own text, when its host
// is oldDomain or under it. Everything else in the file is left byte for byte. It
// returns the new text, and the address before and after.
func moveSiteURL(text, oldDomain, newDomain string) (string, string, string) {
	match := siteURLPattern.FindStringSubmatch(text)
	if match == nil {
		return text, "", ""
	}
	was := match[2]
	u, err := url.Parse(was)
	if err != nil || u.Hostname() == "" {
		return text, was, was
	}
	moved, ok := moveHost(u.Hostname(), oldDomain, newDomain)
	if !ok {
		return text, was, was
	}
	now := replaceHost(was, strings.ToLower(u.Hostname()), moved)
	return strings.Replace(text, match[0], match[1]+now+match[3], 1), was, now
}

// TenantDomains returns what a tenant of a multi-tenant install is registered under when
// its domain is domain. At its first address, <tenant>.<install domain>, that is the
// pair provisioning writes: the address, and the install's domain as its parent, which
// lets the tenant's session cookie reach the Go server under the install's name. Under
// a domain of its own it is that domain alone: it has no parent to share anything with.
func TenantDomains(tenantID, installDomain, domain string) []string {
	if domain == tenantID+"."+installDomain {
		return []string{domain, installDomain}
	}
	return []string{domain}
}

// SetTenantDomain registers one tenant of a multi-tenant install under a domain: the
// tenant's registered domains (tenants.json) and its SITE_URL (brand.json), when that
// named the domain it had. It prints one line for each change and nothing else; with
// dryRun it changes nothing. It starts no server.
//
// It is what t8k-domains.sh runs when a tenant's redirect domain is promoted to be the
// tenant's domain, and like SetDomain it must run while the Go server is stopped.
// Redirect domains are not registered: nginx answers them, and the Go server never sees
// them.
func SetTenantDomain(tenantID, domain string, dryRun bool) error {
	if err := config.Err(); err != nil {
		return fmt.Errorf("invalid configuration (.env or environment):\n%w", err)
	}
	if !config.EnableMultiTenant {
		return fmt.Errorf("this is not a multi-tenant install: its one site's domain is moved with --set-domain")
	}
	if !services.ValidHostname(domain) {
		return fmt.Errorf("not a hostname: %q", domain)
	}
	installDomain, _ := services.SiteNames()
	if installDomain == "" {
		return fmt.Errorf("the install's domain could not be read from site.env")
	}
	if tenantID == "default" {
		return fmt.Errorf("the default tenant is the install itself: its domain is moved with --set-domain")
	}
	if domain == installDomain || (strings.HasSuffix(domain, "."+installDomain) && domain != tenantID+"."+installDomain) {
		return fmt.Errorf("%s is the install's own domain or another tenant's place under it", domain)
	}

	registry, err := tenant.LoadTenantRegistry()
	if err != nil {
		return err
	}
	info, ok := registry.Tenants[tenantID]
	if !ok || info.Status != "active" {
		return fmt.Errorf("no active tenant %q", tenantID)
	}
	for otherID, other := range registry.Tenants {
		if otherID == tenantID {
			continue
		}
		for _, entry := range other.Domains {
			if entryHost(entry) == domain {
				return fmt.Errorf("%s is already registered to another tenant", domain)
			}
		}
	}

	before := info.Domains
	after := TenantDomains(tenantID, installDomain, domain)
	if !slices.Equal(before, after) {
		fmt.Printf("tenant %s: domains %v -> %v\n", tenantID, before, after)
		if !dryRun {
			if _, err := tenant.UpdateRegistry(func(r *tenant.Registry) error {
				current := r.Tenants[tenantID]
				current.Domains = after
				r.Tenants[tenantID] = current
				return nil
			}); err != nil {
				return err
			}
		}
	}

	oldHost := ""
	if len(before) > 0 {
		oldHost = entryHost(before[0])
	}
	if oldHost == "" || oldHost == domain {
		return nil
	}
	path := filepath.Join(config.BackendPath, "config", tenantID, "brand.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("tenant %s: %w", tenantID, err)
	}
	text, was, now := moveSiteURL(string(data), oldHost, domain)
	if was == now {
		return nil
	}
	fmt.Printf("tenant %s: SITE_URL %s -> %s\n", tenantID, was, now)
	if dryRun {
		return nil
	}
	if err := utilities.WriteFileAtomic(path, []byte(text), 0o644); err != nil {
		return fmt.Errorf("tenant %s: %w", tenantID, err)
	}
	return nil
}

// RemoveTenant takes one tenant of a multi-tenant install out of the registry, so that the
// server neither answers for it nor counts its place. Its folders are left where they are:
// t8k-uninstall.sh, which runs this, moves them away. Like SetDomain it must run while the
// Go server is stopped, prints one line for the change, and changes nothing with dryRun.
func RemoveTenant(tenantID string, dryRun bool) error {
	if err := config.Err(); err != nil {
		return fmt.Errorf("invalid configuration (.env or environment):\n%w", err)
	}
	if !config.EnableMultiTenant {
		return fmt.Errorf("this is not a multi-tenant install: its one site is removed with t8k-uninstall.sh")
	}
	if tenantID == "default" {
		return fmt.Errorf("the default tenant is the install itself")
	}
	registry, err := tenant.LoadTenantRegistry()
	if err != nil {
		return err
	}
	info, ok := registry.Tenants[tenantID]
	if !ok {
		return fmt.Errorf("no tenant %q", tenantID)
	}
	fmt.Printf("tenant %s: removed, with domains %v\n", tenantID, info.Domains)
	if dryRun {
		return nil
	}
	_, err = tenant.UpdateRegistry(func(r *tenant.Registry) error {
		delete(r.Tenants, tenantID)
		return nil
	})
	return err
}
