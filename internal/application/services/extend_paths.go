package services

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
)

// T8KHome is the host directory that holds every production install, each in
// sites/<site> under it. The concierge names the same directory T8K_HOME. A variable
// so tests can point it at a temp directory.
var T8KHome = "/home/t8k"

// StateDir is the concierge CSV trigger mailbox, shared by every install on the host.
// Watched by t8k-build-watcher.path: any write there starts the concierge, so it must
// hold nothing but trigger files.
func StateDir() string {
	return filepath.Join(T8KHome, "state")
}

// HeartbeatPath is the file the concierge touches every 10 s while it runs. It is
// outside StateDir, so touching it starts nothing.
func HeartbeatPath() string {
	return filepath.Join(T8KHome, "log", "concierge.heartbeat")
}

// JobsDir is this install's own rebuild job directory (job JSON, logs, latest.json):
// <T8KHome>/sites/<site>/jobs.
func JobsDir(backendPath string) string {
	return filepath.Join(InstallBase(backendPath), "jobs")
}

// DomainJobsDir is this install's own folder of domains jobs: what the site's main admin
// asked for (a request the Go server writes), and how it went (a state and a log that
// t8k-domains.sh writes): <T8KHome>/sites/<site>/domain-jobs.
func DomainJobsDir(backendPath string) string {
	return filepath.Join(InstallBase(backendPath), "domain-jobs")
}

// SiteEnvPath is the install's site.env, where the installer and t8k-domains.sh record
// the site's domain and its redirect domains: <T8KHome>/sites/<site>/site.env.
func SiteEnvPath(backendPath string) string {
	return filepath.Join(InstallBase(backendPath), "site.env")
}

// SiteCertificatePath is the certificate the site's Go server and nginx serve.
func SiteCertificatePath(backendPath string) string {
	return filepath.Join(InstallBase(backendPath), "certs", "fullchain.pem")
}

// TenantDomainsPath is the record of one tenant's own names on a multi-tenant install
// (t8k-domains.sh writes it); a tenant with no names of its own has none.
func TenantDomainsPath(backendPath, tenantID string) string {
	return filepath.Join(InstallBase(backendPath), "tenant-domains", tenantID+".env")
}

// TenantCertificatePath is the certificate of one tenant's own names.
func TenantCertificatePath(backendPath, tenantID string) string {
	return filepath.Join(InstallBase(backendPath), "certs", "tenants", tenantID, "fullchain.pem")
}

// WantedDomainPath is the note of the domain a customer named when they ordered, in the
// tenant's own configuration folder, beside its brand.json. One line, the name.
func WantedDomainPath(backendPath, tenantID string) string {
	return filepath.Join(backendPath, "config", tenantID, "wanted-domain")
}

// siteID is the site id rule, as tenantIDPattern in multi_tenant_service.go.
var siteID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,10}[a-z0-9]$`)

// PublishTarget names the install a rebuild trigger is for: its site id, the
// directory under <T8KHome>/sites that holds it.
type PublishTarget struct {
	Site string
}

// InstallBase returns the install root: parent of BackendPath (trailing slash stripped).
func InstallBase(backendPath string) string {
	return filepath.Dir(strings.TrimSuffix(backendPath, "/"))
}

// SourceRoot is <InstallBase>/src/my-tractstack.
func SourceRoot(backendPath string) string {
	return filepath.Join(InstallBase(backendPath), "src", "my-tractstack")
}

// AssetRoot is BackendPath + "config/" + tenantID + "/custom".
func AssetRoot(backendPath, tenantID string) string {
	base := strings.TrimSuffix(backendPath, "/") + "/"
	return base + "config/" + tenantID + "/custom"
}

// ResolvePublishTarget maps InstallBase to a publish target, or none for an install
// outside <T8KHome>/sites (a quick install).
func ResolvePublishTarget(installBase string) (PublishTarget, bool) {
	if site, ok := strings.CutPrefix(installBase, T8KHome+"/sites/"); ok && siteID.MatchString(site) {
		return PublishTarget{Site: site}, true
	}
	return PublishTarget{}, false
}

// PublishTargetFromBackend derives PublishTarget from GO_BACKEND_PATH.
func PublishTargetFromBackend(backendPath string) (PublishTarget, bool) {
	return ResolvePublishTarget(InstallBase(backendPath))
}

// ExtendEnabled is true when SourceRoot exists.
func ExtendEnabled(backendPath string) bool {
	info, err := os.Stat(SourceRoot(backendPath))
	return err == nil && info.IsDir()
}

// PublishEnabled is true when PublishTarget is set and StateDir is a writable directory.
func PublishEnabled(backendPath string) bool {
	if _, ok := PublishTargetFromBackend(backendPath); !ok {
		return false
	}
	return isWritableDir(StateDir())
}

// isWritableDir reports whether the process may create files in dir. It asks
// the kernel and creates nothing: StateDir is watched by the build watcher, so
// any file made there, even one deleted at once, would start the concierge.
func isWritableDir(dir string) bool {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return false
	}
	const writeAndSearch = 0x2 | 0x1 // W_OK | X_OK
	return syscall.Access(dir, writeAndSearch) == nil
}

// ResolveUnderRoot cleans relPath, rejects absolute paths and "..", EvalSymlinks the
// root, and requires the result to stay under that root. It is
// utilities.ResolveUnderRoot, kept here for the extend callers.
func ResolveUnderRoot(root, relPath string) (string, error) {
	return utilities.ResolveUnderRoot(root, relPath)
}

// IsDeniedSourcePath reports whether a cleaned relative source path hits a denied prefix.
func IsDeniedSourcePath(relPath string) bool {
	p := filepath.ToSlash(filepath.Clean(relPath))
	if p == "." || p == "" {
		return false
	}

	base := filepath.Base(p)
	if strings.HasPrefix(base, ".env") {
		return true
	}
	// Also deny .env* at any path segment (e.g. src/custom/.env.local).
	for _, seg := range strings.Split(p, "/") {
		if strings.HasPrefix(seg, ".env") {
			return true
		}
	}

	exactOrPrefix := []string{
		"node_modules",
		"dist",
		"releases",
		"astro.config.mjs",
		"package.json",
		"pnpm-lock.yaml",
		"tailwind.config.cjs",
		"src/layouts",
		"src/lib",
		"src/components",
		"src/utils",
		"src/stores",
		"src/pages/context",
		"src/pages/api",
		"src/pages/media",
		"src/pages/custom",
		"public",
	}
	for _, d := range exactOrPrefix {
		if p == d || strings.HasPrefix(p, d+"/") {
			return true
		}
	}

	// src/pages/[...slug]* and src/pages/storykeep*
	if strings.HasPrefix(p, "src/pages/[...slug]") || strings.HasPrefix(p, "src/pages/storykeep") {
		return true
	}

	return false
}

// GuardSourcePath resolves relPath under sourceRoot and rejects denied prefixes.
func GuardSourcePath(sourceRoot, relPath string) (string, error) {
	if IsDeniedSourcePath(relPath) {
		return "", fmt.Errorf("path denied: %s", relPath)
	}
	return ResolveUnderRoot(sourceRoot, relPath)
}

// PlatformDirectories is the §7 set: reservedSlugs after Phase 0 plus media/codehooks/custom
// (already in that list) and any directory whose name begins with "[".
var PlatformDirectories = map[string]struct{}{
	"api": {}, "privacy": {}, "terms": {}, "collections": {},
	"create": {}, "edit": {}, "concierge": {}, "context": {},
	"products": {}, "storykeep": {}, "cart": {}, "404": {},
	"transcribe": {}, "sitemap": {}, "sandbox": {}, "robots": {},
	"llm": {}, "custom": {}, "media": {}, "codehooks": {},
}

// IsPlatformDirectory reports whether name is a platform page directory (§7).
func IsPlatformDirectory(name string) bool {
	if strings.HasPrefix(name, "[") {
		return true
	}
	_, ok := PlatformDirectories[name]
	return ok
}

// CoreBladeIDs are the codehook blades the package ships and overwrites on every build,
// so Extend never lists, writes, deletes, seals or restores them (invariant 3). They are
// the unprotected src/pages/codehooks/ entries of astro-tractstack's inject-files.ts.
var CoreBladeIDs = map[string]struct{}{
	"contact-form":         {},
	"featured-article":     {},
	"list-content":         {},
	"mailing-list":         {},
	"people-list":          {},
	"news-list":            {},
	"events-list":          {},
	"questions-list":       {},
	"search-widget":        {},
	"epinet":               {},
	"service-list":         {},
	"shopify-product-grid": {},
	"youtube-latest":       {},
	"youtube-live":         {},
	"youtube-playlist":     {},
	"youtube-single":       {},
	"youtube-video-grid":   {},
	"[...hookId]":          {},
}

// IsCoreBladeID reports whether id is a core (inject-overwritten) codehook blade.
func IsCoreBladeID(id string) bool {
	_, ok := CoreBladeIDs[id]
	return ok
}

// IsCoreCodehookBladePath reports whether rel is a core blade under src/pages/codehooks/.
func IsCoreCodehookBladePath(relPath string) bool {
	p := filepath.ToSlash(filepath.Clean(relPath))
	const prefix = "src/pages/codehooks/"
	if !strings.HasPrefix(p, prefix) || !strings.HasSuffix(p, ".astro") {
		return false
	}
	base := strings.TrimSuffix(strings.TrimPrefix(p, prefix), ".astro")
	return IsCoreBladeID(base) || base == "[...hookId]"
}

// IsAllowlistedSourcePath reports whether rel is admitted by invariant 2 / §5 Source tree
// for GET/PUT file (positive allowlist, not merely "not denied").
// routeNames are extend.json routes[].name values (may be nil/empty).
func IsAllowlistedSourcePath(relPath string, routeNames map[string]struct{}) bool {
	p := filepath.ToSlash(filepath.Clean(relPath))
	if p == "." || p == "" || IsDeniedSourcePath(p) {
		return false
	}
	// Excluded even though allowlist names it: concierge-only stamp.
	if p == "src/generated/buildStamp.ts" || strings.HasPrefix(p, "src/generated/") {
		return false
	}
	if p == "src/custom/extend.json" {
		return false
	}
	if p == "src/custom" || strings.HasPrefix(p, "src/custom/") {
		return true
	}
	if strings.HasPrefix(p, "src/pages/codehooks/") && strings.HasSuffix(p, ".astro") {
		base := strings.TrimSuffix(filepath.Base(p), ".astro")
		if IsCoreBladeID(base) || base == "[...hookId]" {
			return false
		}
		// Only direct children of codehooks/ (no nested dirs in allowlist for blades).
		rel := strings.TrimPrefix(p, "src/pages/codehooks/")
		return !strings.Contains(rel, "/")
	}
	// src/pages/<name>/[param1].astro for registry routes
	if strings.HasPrefix(p, "src/pages/") && strings.HasSuffix(p, "/[param1].astro") {
		rest := strings.TrimPrefix(p, "src/pages/")
		parts := strings.Split(rest, "/")
		if len(parts) == 2 && parts[1] == "[param1].astro" {
			name := parts[0]
			if IsPlatformDirectory(name) {
				return false
			}
			if routeNames == nil {
				return false
			}
			_, ok := routeNames[name]
			return ok
		}
	}
	return false
}

// GuardAllowlistedSourcePath resolves an allowlisted source path under sourceRoot.
func GuardAllowlistedSourcePath(sourceRoot, relPath string, routeNames map[string]struct{}) (string, error) {
	if !IsAllowlistedSourcePath(relPath, routeNames) {
		return "", fmt.Errorf("path denied: %s", relPath)
	}
	return ResolveUnderRoot(sourceRoot, relPath)
}
