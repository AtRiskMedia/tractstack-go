package services

import (
	"path/filepath"
	"sync"

	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// The design files a site restore rewrites are guarded by reader/writer locks. Every
// ordinary writer (a save, an upload, a hook or route change, a single-file restore)
// holds the read side of the lock for what it writes, so writers do not wait for each
// other; a site restore holds the write side of all three for its whole run, so no
// writer runs inside a restore and no restore starts inside a write.
//
// Lock order: the tenant's site lock (ExtendHistoryService.siteLock), then
// sourceTreeMu, the asset tree, custom.css, and last the history meta mutex. No lock
// here is ever held while a tenant's config is updated (the brand-colour save takes
// custom.css's lock from inside that update).

// sourceTreeMu guards the shared source tree: src/custom, code-hook blades and route
// shells under SourceRoot.
var sourceTreeMu sync.RWMutex

var pathLocks sync.Map // cleaned path -> *sync.RWMutex

func pathLock(path string) *sync.RWMutex {
	v, _ := pathLocks.LoadOrStore(filepath.Clean(path), &sync.RWMutex{})
	return v.(*sync.RWMutex)
}

// assetTreeLock guards a tenant's asset root.
func assetTreeLock(tenantID string) *sync.RWMutex {
	return pathLock(AssetRoot(config.BackendPath, tenantID))
}

// customCSSLock guards a tenant's custom.css.
func customCSSLock(tenantID string) *sync.RWMutex {
	return pathLock(CustomCSSPath(config.BackendPath, tenantID))
}
