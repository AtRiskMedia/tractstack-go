// Package main is the entry point for the tractstack-go application server.
package main

import (
	"flag"
	"log"
	"strings"

	"github.com/AtRiskMedia/tractstack-go/internal/application/startup"
)

func main() {
	rebuildFTS := flag.Bool("rebuild-fts", false, "rebuild the search tables of every active tenant from the saved content, then exit")
	setDomain := flag.String("set-domain", "", "<old>=<new>: move the site's registered domains and SITE_URL from one domain to another, then exit; only while the server is stopped (t8k-domains.sh runs it)")
	setTenantDomain := flag.String("set-tenant-domain", "", "<tenant>=<domain>: register one tenant of a multi-tenant install under a domain, then exit; only while the server is stopped (t8k-domains.sh runs it)")
	removeTenant := flag.String("remove-tenant", "", "<tenant>: take one tenant of a multi-tenant install out of the registry, then exit; only while the server is stopped (t8k-uninstall.sh runs it)")
	dryRun := flag.Bool("dry-run", false, "with --set-domain, --set-tenant-domain or --remove-tenant: print what would change, and change nothing")
	flag.Parse()

	if *removeTenant != "" {
		if err := startup.RemoveTenant(*removeTenant, *dryRun); err != nil {
			log.Fatalf("The tenant was not removed:\n%v", err)
		}
		return
	}
	if *setTenantDomain != "" {
		tenantID, domain, ok := strings.Cut(*setTenantDomain, "=")
		if !ok {
			log.Fatalf("--set-tenant-domain takes <tenant>=<domain>, not %q", *setTenantDomain)
		}
		if err := startup.SetTenantDomain(tenantID, domain, *dryRun); err != nil {
			log.Fatalf("The tenant's domain was not set:\n%v", err)
		}
		return
	}
	if *setDomain != "" {
		oldDomain, newDomain, ok := strings.Cut(*setDomain, "=")
		if !ok {
			log.Fatalf("--set-domain takes <old>=<new>, not %q", *setDomain)
		}
		if err := startup.SetDomain(oldDomain, newDomain, *dryRun); err != nil {
			log.Fatalf("The domain was not moved:\n%v", err)
		}
		return
	}

	if *rebuildFTS {
		if err := startup.RebuildFTS(); err != nil {
			log.Fatalf("Search rebuild failed:\n%v", err)
		}
		return
	}

	if err := startup.Initialize(); err != nil {
		log.Fatalf("Application startup failed: %v", err)
	}
	log.Println("Application has shut down gracefully.")
}
