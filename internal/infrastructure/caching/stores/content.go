// Package stores provides concrete cache store implementations
package stores

import (
	"slices"
	"sync"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
)

// ContentStore implements content caching operations with tenant isolation
type ContentStore struct {
	tenantCaches map[string]*types.TenantContentCache
	mu           sync.RWMutex
	logger       *logging.ChanneledLogger
}

// NewContentStore creates a new content cache store
func NewContentStore(logger *logging.ChanneledLogger) *ContentStore {
	if logger != nil {
		logger.Cache().Info("Initializing content cache store")
	}
	return &ContentStore{
		tenantCaches: make(map[string]*types.TenantContentCache),
		logger:       logger,
	}
}

// InitializeTenant creates cache structures for a tenant
func (cs *ContentStore) InitializeTenant(tenantID string) {
	start := time.Now()
	cs.mu.Lock()
	defer cs.mu.Unlock()

	if cs.logger != nil {
		cs.logger.Cache().Debug("Initializing tenant content cache", "tenantId", tenantID)
	}

	if cs.tenantCaches[tenantID] == nil {
		cs.tenantCaches[tenantID] = &types.TenantContentCache{
			TractStacks:                   make(map[string]*content.TractStackNode),
			StoryFragments:                make(map[string]*content.StoryFragmentNode),
			Panes:                         make(map[string]*content.PaneNode),
			Menus:                         make(map[string]*content.MenuNode),
			Resources:                     make(map[string]*content.ResourceNode),
			Epinets:                       make(map[string]*content.EpinetNode),
			Beliefs:                       make(map[string]*content.BeliefNode),
			Files:                         make(map[string]*content.ImageFileNode),
			StoryfragmentBeliefRegistries: make(map[string]*types.StoryfragmentBeliefRegistry),
			SlugToID:                      make(map[string]string),
			CategoryToIDs:                 make(map[string][]string),
			AllPaneIDs:                    make([]string, 0),
			FullContentMap:                make([]types.FullContentMapItem, 0),
			ContentMapLastUpdated:         time.Now().UTC(),
			ResourcesVersion:              time.Now().UTC(),
			LastUpdated:                   time.Now().UTC(),
			OrphanAnalysis:                nil,
		}

		if cs.logger != nil {
			cs.logger.Cache().Info("Tenant content cache initialized", "tenantId", tenantID, "duration", time.Since(start))
		}
	}
}

// GetTenantCache safely retrieves a tenant's content cache
func (cs *ContentStore) GetTenantCache(tenantID string) (*types.TenantContentCache, bool) {
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	cache, exists := cs.tenantCaches[tenantID]
	return cache, exists
}

// GetAllTenantIDs returns all tenant IDs present in the store
func (cs *ContentStore) GetAllTenantIDs() []string {
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	ids := make([]string, 0, len(cs.tenantCaches))
	for id := range cs.tenantCaches {
		ids = append(ids, id)
	}
	return ids
}

// =============================================================================
// Content Map Operations
// =============================================================================

// GetFullContentMap retrieves the full content map for a tenant
func (cs *ContentStore) GetFullContentMap(tenantID string) ([]types.FullContentMapItem, bool) {
	start := time.Now()
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		if cs.logger != nil {
			cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "contentmap", "tenantId", tenantID, "hit", false, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return nil, false
	}

	cache.Mu.RLock()
	defer cache.Mu.RUnlock()

	if len(cache.FullContentMap) == 0 {
		if cs.logger != nil {
			cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "contentmap", "tenantId", tenantID, "hit", false, "reason", "empty", "duration", time.Since(start))
		}
		return nil, false
	}

	if cs.logger != nil {
		cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "contentmap", "tenantId", tenantID, "hit", true, "items", len(cache.FullContentMap), "duration", time.Since(start))
	}

	return cache.FullContentMap, true
}

// SetFullContentMap stores the full content map for a tenant
func (cs *ContentStore) SetFullContentMap(tenantID string, contentMap []types.FullContentMapItem) {
	start := time.Now()
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		cs.InitializeTenant(tenantID)
		cache, _ = cs.GetTenantCache(tenantID)
	}

	cache.Mu.Lock()
	defer cache.Mu.Unlock()

	cache.FullContentMap = contentMap
	cache.ContentMapLastUpdated = time.Now().UTC()
	cache.LastUpdated = time.Now().UTC()

	if cs.logger != nil {
		cs.logger.Cache().Debug("Cache operation", "operation", "set", "type", "contentmap", "tenantId", tenantID, "items", len(contentMap), "duration", time.Since(start))
	}
}

// =============================================================================
// Orphan Analysis Operations
// =============================================================================

// GetOrphanAnalysis retrieves orphan analysis data with ETag
func (cs *ContentStore) GetOrphanAnalysis(tenantID string) (*types.OrphanAnalysisPayload, string, bool) {
	start := time.Now()
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		if cs.logger != nil {
			cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "orphan_analysis", "tenantId", tenantID, "hit", false, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return nil, "", false
	}

	cache.Mu.RLock()
	defer cache.Mu.RUnlock()

	if cache.OrphanAnalysis == nil {
		if cs.logger != nil {
			cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "orphan_analysis", "tenantId", tenantID, "hit", false, "reason", "nil", "duration", time.Since(start))
		}
		return nil, "", false
	}

	// Check if data is expired (24 hours TTL)
	if time.Since(cache.OrphanAnalysis.LastUpdated) > 24*time.Hour {
		if cs.logger != nil {
			cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "orphan_analysis", "tenantId", tenantID, "hit", false, "reason", "expired", "duration", time.Since(start))
		}
		return nil, "", false
	}

	if cs.logger != nil {
		cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "orphan_analysis", "tenantId", tenantID, "hit", true, "duration", time.Since(start))
	}

	return cache.OrphanAnalysis.Data, cache.OrphanAnalysis.ETag, true
}

// SetOrphanAnalysis stores orphan analysis data with ETag
func (cs *ContentStore) SetOrphanAnalysis(tenantID string, payload *types.OrphanAnalysisPayload, etag string) {
	start := time.Now()
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		cs.InitializeTenant(tenantID)
		cache, _ = cs.GetTenantCache(tenantID)
	}

	cache.Mu.Lock()
	defer cache.Mu.Unlock()

	cache.OrphanAnalysis = &types.OrphanAnalysisCache{
		Data:        payload,
		ETag:        etag,
		LastUpdated: time.Now().UTC(),
	}

	if cs.logger != nil {
		cs.logger.Cache().Debug("Cache operation", "operation", "set", "type", "orphan_analysis", "tenantId", tenantID, "etag", etag, "duration", time.Since(start))
	}
}

// =============================================================================
// Individual Content Operations
// =============================================================================

// GetTractStack retrieves a tractstack by ID
func (cs *ContentStore) GetTractStack(tenantID, id string) (*content.TractStackNode, bool) {
	start := time.Now()
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		if cs.logger != nil {
			cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "tractstack", "tenantId", tenantID, "key", id, "hit", false, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return nil, false
	}

	cache.Mu.RLock()
	defer cache.Mu.RUnlock()

	// Check cache expiration (24 hours TTL)
	if time.Since(cache.LastUpdated) > 24*time.Hour {
		if cs.logger != nil {
			cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "tractstack", "tenantId", tenantID, "key", id, "hit", false, "reason", "expired", "duration", time.Since(start))
		}
		return nil, false
	}

	node, found := cache.TractStacks[id]
	if cs.logger != nil {
		cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "tractstack", "tenantId", tenantID, "key", id, "hit", found, "duration", time.Since(start))
	}
	return node, found
}

// SetTractStack stores a tractstack
func (cs *ContentStore) SetTractStack(tenantID string, node *content.TractStackNode) {
	start := time.Now()
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		cs.InitializeTenant(tenantID)
		cache, _ = cs.GetTenantCache(tenantID)
	}

	cache.Mu.Lock()
	defer cache.Mu.Unlock()

	cache.TractStacks[node.ID] = node
	cache.SlugToID[node.Slug] = node.ID
	cache.LastUpdated = time.Now().UTC()

	if cs.logger != nil {
		cs.logger.Cache().Debug("Cache operation", "operation", "set", "type", "tractstack", "tenantId", tenantID, "key", node.ID, "duration", time.Since(start))
	}
}

// GetStoryFragment retrieves a storyfragment by ID
func (cs *ContentStore) GetStoryFragment(tenantID, id string) (*content.StoryFragmentNode, bool) {
	start := time.Now()
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		if cs.logger != nil {
			cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "storyfragment", "tenantId", tenantID, "key", id, "hit", false, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return nil, false
	}

	cache.Mu.RLock()
	defer cache.Mu.RUnlock()

	if time.Since(cache.LastUpdated) > 24*time.Hour {
		if cs.logger != nil {
			cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "storyfragment", "tenantId", tenantID, "key", id, "hit", false, "reason", "expired", "duration", time.Since(start))
		}
		return nil, false
	}

	node, found := cache.StoryFragments[id]
	if cs.logger != nil {
		cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "storyfragment", "tenantId", tenantID, "key", id, "hit", found, "duration", time.Since(start))
	}
	return node, found
}

// SetStoryFragment stores a storyfragment
func (cs *ContentStore) SetStoryFragment(tenantID string, node *content.StoryFragmentNode) {
	start := time.Now()
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		cs.InitializeTenant(tenantID)
		cache, _ = cs.GetTenantCache(tenantID)
	}

	cache.Mu.Lock()
	defer cache.Mu.Unlock()

	cache.StoryFragments[node.ID] = node
	cache.SlugToID[node.Slug] = node.ID
	cache.LastUpdated = time.Now().UTC()

	if cs.logger != nil {
		cs.logger.Cache().Debug("Cache operation", "operation", "set", "type", "storyfragment", "tenantId", tenantID, "key", node.ID, "duration", time.Since(start))
	}
}

// GetPane retrieves a pane by ID
func (cs *ContentStore) GetPane(tenantID, id string) (*content.PaneNode, bool) {
	start := time.Now()
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		if cs.logger != nil {
			cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "pane", "tenantId", tenantID, "key", id, "hit", false, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return nil, false
	}

	cache.Mu.RLock()
	defer cache.Mu.RUnlock()

	if time.Since(cache.LastUpdated) > 24*time.Hour {
		if cs.logger != nil {
			cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "pane", "tenantId", tenantID, "key", id, "hit", false, "reason", "expired", "duration", time.Since(start))
		}
		return nil, false
	}

	node, found := cache.Panes[id]
	if cs.logger != nil {
		cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "pane", "tenantId", tenantID, "key", id, "hit", found, "duration", time.Since(start))
	}
	return node, found
}

// SetPane stores a pane
func (cs *ContentStore) SetPane(tenantID string, node *content.PaneNode) {
	start := time.Now()
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		cs.InitializeTenant(tenantID)
		cache, _ = cs.GetTenantCache(tenantID)
	}

	cache.Mu.Lock()
	defer cache.Mu.Unlock()

	cache.Panes[node.ID] = node
	cache.SlugToID[node.Slug] = node.ID
	cache.LastUpdated = time.Now().UTC()

	if cs.logger != nil {
		cs.logger.Cache().Debug("Cache operation", "operation", "set", "type", "pane", "tenantId", tenantID, "key", node.ID, "duration", time.Since(start))
	}
}

// GetMenu retrieves a menu by ID
func (cs *ContentStore) GetMenu(tenantID, id string) (*content.MenuNode, bool) {
	start := time.Now()
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		if cs.logger != nil {
			cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "menu", "tenantId", tenantID, "key", id, "hit", false, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return nil, false
	}

	cache.Mu.RLock()
	defer cache.Mu.RUnlock()

	if time.Since(cache.LastUpdated) > 24*time.Hour {
		if cs.logger != nil {
			cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "menu", "tenantId", tenantID, "key", id, "hit", false, "reason", "expired", "duration", time.Since(start))
		}
		return nil, false
	}

	node, found := cache.Menus[id]
	if cs.logger != nil {
		cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "menu", "tenantId", tenantID, "key", id, "hit", found, "duration", time.Since(start))
	}
	return node, found
}

// SetMenu stores a menu
func (cs *ContentStore) SetMenu(tenantID string, node *content.MenuNode) {
	start := time.Now()
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		cs.InitializeTenant(tenantID)
		cache, _ = cs.GetTenantCache(tenantID)
	}

	cache.Mu.Lock()
	defer cache.Mu.Unlock()

	cache.Menus[node.ID] = node
	cache.LastUpdated = time.Now().UTC()

	if cs.logger != nil {
		cs.logger.Cache().Debug("Cache operation", "operation", "set", "type", "menu", "tenantId", tenantID, "key", node.ID, "duration", time.Since(start))
	}
}

// GetResource retrieves a resource by ID
func (cs *ContentStore) GetResource(tenantID, id string) (*content.ResourceNode, bool) {
	start := time.Now()
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		if cs.logger != nil {
			cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "resource", "tenantId", tenantID, "key", id, "hit", false, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return nil, false
	}

	cache.Mu.RLock()
	defer cache.Mu.RUnlock()

	if time.Since(cache.LastUpdated) > 24*time.Hour {
		if cs.logger != nil {
			cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "resource", "tenantId", tenantID, "key", id, "hit", false, "reason", "expired", "duration", time.Since(start))
		}
		return nil, false
	}

	node, found := cache.Resources[id]
	if cs.logger != nil {
		cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "resource", "tenantId", tenantID, "key", id, "hit", found, "duration", time.Since(start))
	}
	return node, found
}

// SetResource stores a resource
func (cs *ContentStore) SetResource(tenantID string, node *content.ResourceNode) {
	start := time.Now()
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		cs.InitializeTenant(tenantID)
		cache, _ = cs.GetTenantCache(tenantID)
	}

	cache.Mu.Lock()
	defer cache.Mu.Unlock()

	cache.Resources[node.ID] = node
	cache.SlugToID[node.Slug] = node.ID
	cache.LastUpdated = time.Now().UTC()

	if cs.logger != nil {
		cs.logger.Cache().Debug("Cache operation", "operation", "set", "type", "resource", "tenantId", tenantID, "key", node.ID, "duration", time.Since(start))
	}
}

// GetEpinet retrieves an epinet by ID
func (cs *ContentStore) GetEpinet(tenantID, id string) (*content.EpinetNode, bool) {
	start := time.Now()
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		if cs.logger != nil {
			cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "epinet", "tenantId", tenantID, "key", id, "hit", false, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return nil, false
	}

	cache.Mu.RLock()
	defer cache.Mu.RUnlock()

	if time.Since(cache.LastUpdated) > 24*time.Hour {
		if cs.logger != nil {
			cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "epinet", "tenantId", tenantID, "key", id, "hit", false, "reason", "expired", "duration", time.Since(start))
		}
		return nil, false
	}

	node, found := cache.Epinets[id]
	if cs.logger != nil {
		cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "epinet", "tenantId", tenantID, "key", id, "hit", found, "duration", time.Since(start))
	}
	return node, found
}

// SetEpinet stores an epinet
func (cs *ContentStore) SetEpinet(tenantID string, node *content.EpinetNode) {
	start := time.Now()
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		cs.InitializeTenant(tenantID)
		cache, _ = cs.GetTenantCache(tenantID)
	}

	cache.Mu.Lock()
	defer cache.Mu.Unlock()

	cache.Epinets[node.ID] = node
	cache.LastUpdated = time.Now().UTC()

	if cs.logger != nil {
		cs.logger.Cache().Debug("Cache operation", "operation", "set", "type", "epinet", "tenantId", tenantID, "key", node.ID, "duration", time.Since(start))
	}
}

// GetBelief retrieves a belief by ID
func (cs *ContentStore) GetBelief(tenantID, id string) (*content.BeliefNode, bool) {
	start := time.Now()
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		if cs.logger != nil {
			cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "belief", "tenantId", tenantID, "key", id, "hit", false, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return nil, false
	}

	cache.Mu.RLock()
	defer cache.Mu.RUnlock()

	if time.Since(cache.LastUpdated) > 24*time.Hour {
		if cs.logger != nil {
			cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "belief", "tenantId", tenantID, "key", id, "hit", false, "reason", "expired", "duration", time.Since(start))
		}
		return nil, false
	}

	node, found := cache.Beliefs[id]
	if cs.logger != nil {
		cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "belief", "tenantId", tenantID, "key", id, "hit", found, "duration", time.Since(start))
	}
	return node, found
}

// SetBelief stores a belief
func (cs *ContentStore) SetBelief(tenantID string, node *content.BeliefNode) {
	start := time.Now()
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		cs.InitializeTenant(tenantID)
		cache, _ = cs.GetTenantCache(tenantID)
	}

	cache.Mu.Lock()
	defer cache.Mu.Unlock()

	// Belief slugs are keyed "belief:"+slug, as GetContentBySlug's callers and
	// InvalidateBelief use them. A renamed belief's old slug stops resolving.
	if old, ok := cache.Beliefs[node.ID]; ok && old.Slug != node.Slug {
		delete(cache.SlugToID, "belief:"+old.Slug)
	}
	cache.Beliefs[node.ID] = node
	cache.SlugToID["belief:"+node.Slug] = node.ID
	cache.LastUpdated = time.Now().UTC()

	if cs.logger != nil {
		cs.logger.Cache().Debug("Cache operation", "operation", "set", "type", "belief", "tenantId", tenantID, "key", node.ID, "duration", time.Since(start))
	}
}

// GetImageFile retrieves an imagefile by ID
func (cs *ContentStore) GetImageFile(tenantID, id string) (*content.ImageFileNode, bool) {
	start := time.Now()
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		if cs.logger != nil {
			cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "imagefile", "tenantId", tenantID, "key", id, "hit", false, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return nil, false
	}

	cache.Mu.RLock()
	defer cache.Mu.RUnlock()

	if time.Since(cache.LastUpdated) > 24*time.Hour {
		if cs.logger != nil {
			cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "imagefile", "tenantId", tenantID, "key", id, "hit", false, "reason", "expired", "duration", time.Since(start))
		}
		return nil, false
	}

	node, found := cache.Files[id]
	if cs.logger != nil {
		cs.logger.Cache().Debug("Cache operation", "operation", "get", "type", "imagefile", "tenantId", tenantID, "key", id, "hit", found, "duration", time.Since(start))
	}
	return node, found
}

// SetImageFile stores an imagefile
func (cs *ContentStore) SetImageFile(tenantID string, node *content.ImageFileNode) {
	start := time.Now()
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		cs.InitializeTenant(tenantID)
		cache, _ = cs.GetTenantCache(tenantID)
	}

	cache.Mu.Lock()
	defer cache.Mu.Unlock()

	cache.Files[node.ID] = node
	cache.LastUpdated = time.Now().UTC()

	if cs.logger != nil {
		cs.logger.Cache().Debug("Cache operation", "operation", "set", "type", "imagefile", "tenantId", tenantID, "key", node.ID, "duration", time.Since(start))
	}
}

// =============================================================================
// Cache Management Operations
// =============================================================================

// InvalidateContentCache clears all content cache for a tenant
func (cs *ContentStore) InvalidateContentCache(tenantID string) {
	start := time.Now()
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}

	if cs.logger != nil {
		cs.logger.Cache().Debug("Invalidating content cache", "tenantId", tenantID)
	}

	cache.Mu.Lock()
	defer cache.Mu.Unlock()

	// Clear all content caches
	cache.TractStacks = make(map[string]*content.TractStackNode)
	cache.StoryFragments = make(map[string]*content.StoryFragmentNode)
	cache.Panes = make(map[string]*content.PaneNode)
	cache.Menus = make(map[string]*content.MenuNode)
	cache.Resources = make(map[string]*content.ResourceNode)
	cache.Epinets = make(map[string]*content.EpinetNode)
	cache.Beliefs = make(map[string]*content.BeliefNode)
	cache.Files = make(map[string]*content.ImageFileNode)
	cache.SlugToID = make(map[string]string)
	cache.CategoryToIDs = make(map[string][]string)
	cache.AllPaneIDs = make([]string, 0)
	cache.FullContentMap = make([]types.FullContentMapItem, 0)
	cache.OrphanAnalysis = nil
	cache.LastUpdated = time.Now().UTC()

	if cs.logger != nil {
		cs.logger.Cache().Info("Content cache invalidated", "tenantId", tenantID, "duration", time.Since(start))
	}
}

// InvalidateResource removes a specific resource from the cache.
func (cs *ContentStore) InvalidateResource(tenantID, id string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	if resource, ok := cache.Resources[id]; ok {
		delete(cache.SlugToID, resource.Slug)
	}
	delete(cache.Resources, id)
	// Category index may be stale after a delete; clear it.
	cache.CategoryToIDs = make(map[string][]string)
}

// TouchResourcesVersion bumps the per-tenant resources version (write-only signal).
func (cs *ContentStore) TouchResourcesVersion(tenantID string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		cs.InitializeTenant(tenantID)
		cache, _ = cs.GetTenantCache(tenantID)
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	cache.ResourcesVersion = time.Now().UTC()
}

// GetResourcesVersion returns the per-tenant resources version and whether it is set.
func (cs *ContentStore) GetResourcesVersion(tenantID string) (time.Time, bool) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return time.Time{}, false
	}
	cache.Mu.RLock()
	defer cache.Mu.RUnlock()
	if cache.ResourcesVersion.IsZero() {
		return time.Time{}, false
	}
	return cache.ResourcesVersion, true
}

// SetCategoryIDs stores the ordered resource ID list for a category.
func (cs *ContentStore) SetCategoryIDs(tenantID, category string, ids []string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		cs.InitializeTenant(tenantID)
		cache, _ = cs.GetTenantCache(tenantID)
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	copied := make([]string, len(ids))
	copy(copied, ids)
	cache.CategoryToIDs[category] = copied
}

// InvalidateCategoryIndex clears the category-to-IDs index for a tenant.
func (cs *ContentStore) InvalidateCategoryIndex(tenantID string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	cache.CategoryToIDs = make(map[string][]string)
}

// GetResourcesByCategory retrieves cached resource IDs for a category.
// Returns false when the category key is absent (including never-queried).
// An empty slice with true means the category was queried and has no resources.
func (cs *ContentStore) GetResourcesByCategory(tenantID, category string) ([]string, bool) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return nil, false
	}
	cache.Mu.RLock()
	defer cache.Mu.RUnlock()
	ids, exists := cache.CategoryToIDs[category]
	if !exists {
		return nil, false
	}
	copied := make([]string, len(ids))
	copy(copied, ids)
	return copied, true
}

// AddResourceID adds a resource ID to the tenant's cached list of resources.
func (cs *ContentStore) AddResourceID(tenantID, id string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	if !slices.Contains(cache.AllResourceIDs, id) {
		cache.AllResourceIDs = append(cache.AllResourceIDs, id)
	}
}

// RemoveResourceID removes a resource ID from the tenant's cached list of resources.
func (cs *ContentStore) RemoveResourceID(tenantID, id string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	cache.AllResourceIDs = slices.DeleteFunc(cache.AllResourceIDs, func(existingID string) bool {
		return existingID == id
	})
}

// InvalidateTractStack removes a specific TractStack from the cache.
func (cs *ContentStore) InvalidateTractStack(tenantID, id string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	if tractStack, ok := cache.TractStacks[id]; ok {
		delete(cache.SlugToID, "tractstack:"+tractStack.Slug)
	}
	delete(cache.TractStacks, id)
}

// AddTractStackID adds a TractStack ID to the tenant's cached list.
func (cs *ContentStore) AddTractStackID(tenantID, id string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	if !slices.Contains(cache.AllTractStackIDs, id) {
		cache.AllTractStackIDs = append(cache.AllTractStackIDs, id)
	}
}

// RemoveTractStackID removes a TractStack ID from the tenant's cached list.
func (cs *ContentStore) RemoveTractStackID(tenantID, id string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	cache.AllTractStackIDs = slices.DeleteFunc(cache.AllTractStackIDs, func(existingID string) bool {
		return existingID == id
	})
}

// InvalidateStoryFragment removes a specific StoryFragment from the cache.
func (cs *ContentStore) InvalidateStoryFragment(tenantID, id string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	if storyFragment, ok := cache.StoryFragments[id]; ok {
		delete(cache.SlugToID, "storyfragment:"+storyFragment.Slug)
	}
	delete(cache.StoryFragments, id)
}

// AddStoryFragmentID adds a StoryFragment ID to the tenant's cached list.
func (cs *ContentStore) AddStoryFragmentID(tenantID, id string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	if !slices.Contains(cache.AllStoryFragmentIDs, id) {
		cache.AllStoryFragmentIDs = append(cache.AllStoryFragmentIDs, id)
	}
}

// RemoveStoryFragmentID removes a StoryFragment ID from the tenant's cached list.
func (cs *ContentStore) RemoveStoryFragmentID(tenantID, id string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	cache.AllStoryFragmentIDs = slices.DeleteFunc(cache.AllStoryFragmentIDs, func(existingID string) bool {
		return existingID == id
	})
}

// InvalidatePane removes a specific Pane from the cache.
func (cs *ContentStore) InvalidatePane(tenantID, id string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	if pane, ok := cache.Panes[id]; ok {
		delete(cache.SlugToID, pane.Slug)
	}
	delete(cache.Panes, id)
}

// AddPaneID adds a Pane ID to the tenant's cached list.
func (cs *ContentStore) AddPaneID(tenantID, id string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	if !slices.Contains(cache.AllPaneIDs, id) {
		cache.AllPaneIDs = append(cache.AllPaneIDs, id)
	}
}

// RemovePaneID removes a Pane ID from the tenant's cached list.
func (cs *ContentStore) RemovePaneID(tenantID, id string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	cache.AllPaneIDs = slices.DeleteFunc(cache.AllPaneIDs, func(existingID string) bool {
		return existingID == id
	})
}

// InvalidateMenu removes a specific Menu from the cache.
func (cs *ContentStore) InvalidateMenu(tenantID, id string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	delete(cache.Menus, id)
}

// AddMenuID adds a Menu ID to the tenant's cached list.
func (cs *ContentStore) AddMenuID(tenantID, id string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	if !slices.Contains(cache.AllMenuIDs, id) {
		cache.AllMenuIDs = append(cache.AllMenuIDs, id)
	}
}

// RemoveMenuID removes a Menu ID from the tenant's cached list.
func (cs *ContentStore) RemoveMenuID(tenantID, id string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	cache.AllMenuIDs = slices.DeleteFunc(cache.AllMenuIDs, func(existingID string) bool {
		return existingID == id
	})
}

// InvalidateBelief removes a specific Belief from the cache.
func (cs *ContentStore) InvalidateBelief(tenantID, id string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	if belief, ok := cache.Beliefs[id]; ok {
		delete(cache.SlugToID, "belief:"+belief.Slug)
	}
	delete(cache.Beliefs, id)
}

// AddBeliefID adds a Belief ID to the tenant's cached list.
func (cs *ContentStore) AddBeliefID(tenantID, id string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	if !slices.Contains(cache.AllBeliefIDs, id) {
		cache.AllBeliefIDs = append(cache.AllBeliefIDs, id)
	}
}

// RemoveBeliefID removes a Belief ID from the tenant's cached list.
func (cs *ContentStore) RemoveBeliefID(tenantID, id string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	cache.AllBeliefIDs = slices.DeleteFunc(cache.AllBeliefIDs, func(existingID string) bool {
		return existingID == id
	})
}

// InvalidateEpinet removes a specific Epinet from the cache.
func (cs *ContentStore) InvalidateEpinet(tenantID, id string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	delete(cache.Epinets, id)
}

// AddEpinetID adds an Epinet ID to the tenant's cached list.
func (cs *ContentStore) AddEpinetID(tenantID, id string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	if !slices.Contains(cache.AllEpinetIDs, id) {
		cache.AllEpinetIDs = append(cache.AllEpinetIDs, id)
	}
}

// RemoveEpinetID removes an Epinet ID from the tenant's cached list.
func (cs *ContentStore) RemoveEpinetID(tenantID, id string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	cache.AllEpinetIDs = slices.DeleteFunc(cache.AllEpinetIDs, func(existingID string) bool {
		return existingID == id
	})
}

// InvalidateFile removes a specific File from the cache.
func (cs *ContentStore) InvalidateFile(tenantID, id string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	delete(cache.Files, id)
}

// AddFileID adds a File ID to the tenant's cached list.
func (cs *ContentStore) AddFileID(tenantID, id string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	if !slices.Contains(cache.AllFileIDs, id) {
		cache.AllFileIDs = append(cache.AllFileIDs, id)
	}
}

// RemoveFileID removes a File ID from the tenant's cached list.
func (cs *ContentStore) RemoveFileID(tenantID, id string) {
	cache, exists := cs.GetTenantCache(tenantID)
	if !exists {
		return
	}
	cache.Mu.Lock()
	defer cache.Mu.Unlock()
	cache.AllFileIDs = slices.DeleteFunc(cache.AllFileIDs, func(existingID string) bool {
		return existingID == id
	})
}
