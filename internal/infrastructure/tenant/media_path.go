package tenant

import (
	"path/filepath"

	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// MediaPath is the tenant's media directory, the root that /media/ URLs are served
// from: <BackendPath>/config/<tenantID>/media.
func MediaPath(tenantID string) string {
	return filepath.Join(pkgconfig.BackendPath, "config", tenantID, "media")
}
