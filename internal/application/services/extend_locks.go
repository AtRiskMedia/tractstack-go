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
// sourceTreeMu, the asset tree, custom.css, custom.css's write mutex, and last the
// history meta mutex. No lock here is ever held while a tenant's config is updated (the
// brand-colour save takes custom.css's locks from inside that update).
//
// custom.css has two writers that read the file before they write it: the brand-colour
// save (read, replace the --brand-N values, write) and the Extend save (compare the
// client's base hash with the file, write). Holding the read side lets them overlap, so
// each also holds the file's write mutex for its read-then-write.

// sourceTreeMu guards the shared source tree: src/custom, code-hook blades and route
// shells under SourceRoot.
var sourceTreeMu sync.RWMutex

var pathLocks sync.Map // cleaned path -> *sync.RWMutex

var writeMutexes sync.Map // cleaned path -> *sync.Mutex

func pathLock(path string) *sync.RWMutex {
	v, _ := pathLocks.LoadOrStore(filepath.Clean(path), &sync.RWMutex{})
	return v.(*sync.RWMutex)
}

// writeMutex serialises the read-then-write of one file between its writers. It is
// taken inside the file's pathLock read side.
func writeMutex(path string) *sync.Mutex {
	v, _ := writeMutexes.LoadOrStore(filepath.Clean(path), &sync.Mutex{})
	return v.(*sync.Mutex)
}

// assetTreeLock guards a tenant's asset root.
func assetTreeLock(tenantID string) *sync.RWMutex {
	return pathLock(AssetRoot(config.BackendPath, tenantID))
}

// customCSSLock guards a tenant's custom.css.
func customCSSLock(tenantID string) *sync.RWMutex {
	return pathLock(CustomCSSPath(config.BackendPath, tenantID))
}

// customCSSWriteMu serialises the writers of a tenant's custom.css.
func customCSSWriteMu(tenantID string) *sync.Mutex {
	return writeMutex(CustomCSSPath(config.BackendPath, tenantID))
}
