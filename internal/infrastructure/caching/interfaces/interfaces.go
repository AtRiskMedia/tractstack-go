// Package interfaces defines cache operation contracts for multi-tenant content management.
package interfaces //nolint:revive

import (
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
)

// ContentCache defines operations for content caching
type ContentCache interface {
	ContentVersion(tenantID string) types.ContentVersion
	GetTractStack(tenantID, id string) (*content.TractStackNode, bool)
	SetTractStack(tenantID string, tractStack *content.TractStackNode, since types.ContentVersion)
	GetAllTractStackIDs(tenantID string) ([]string, bool)
	SetAllTractStackIDs(tenantID string, ids []string, since types.ContentVersion)
	GetStoryFragment(tenantID, id string) (*content.StoryFragmentNode, bool)
	SetStoryFragment(tenantID string, storyFragment *content.StoryFragmentNode, since types.ContentVersion)
	GetAllStoryFragmentIDs(tenantID string) ([]string, bool)
	SetAllStoryFragmentIDs(tenantID string, ids []string, since types.ContentVersion)
	GetPane(tenantID, id string) (*content.PaneNode, bool)
	SetPane(tenantID string, pane *content.PaneNode, since types.ContentVersion)
	GetAllPaneIDs(tenantID string) ([]string, bool)
	SetAllPaneIDs(tenantID string, ids []string, since types.ContentVersion)
	GetMenu(tenantID, id string) (*content.MenuNode, bool)
	SetMenu(tenantID string, menu *content.MenuNode, since types.ContentVersion)
	GetAllMenuIDs(tenantID string) ([]string, bool)
	SetAllMenuIDs(tenantID string, ids []string, since types.ContentVersion)
	GetResource(tenantID, id string) (*content.ResourceNode, bool)
	SetResource(tenantID string, resource *content.ResourceNode, since types.ContentVersion)
	GetAllResourceIDs(tenantID string) ([]string, bool)
	SetAllResourceIDs(tenantID string, ids []string, since types.ContentVersion)
	GetBelief(tenantID, id string) (*content.BeliefNode, bool)
	SetBelief(tenantID string, belief *content.BeliefNode, since types.ContentVersion)
	GetAllBeliefIDs(tenantID string) ([]string, bool)
	SetAllBeliefIDs(tenantID string, ids []string, since types.ContentVersion)
	GetEpinet(tenantID, id string) (*content.EpinetNode, bool)
	SetEpinet(tenantID string, epinet *content.EpinetNode, since types.ContentVersion)
	GetAllEpinetIDs(tenantID string) ([]string, bool)
	SetAllEpinetIDs(tenantID string, ids []string, since types.ContentVersion)
	GetFile(tenantID, id string) (*content.ImageFileNode, bool)
	SetFile(tenantID string, file *content.ImageFileNode, since types.ContentVersion)
	GetAllFileIDs(tenantID string) ([]string, bool)
	SetAllFileIDs(tenantID string, ids []string, since types.ContentVersion)
	GetContentBySlug(tenantID, slug string) (string, bool)
	GetResourcesByCategory(tenantID, category string) ([]string, bool)
	SetCategoryIDs(tenantID, category string, ids []string, since types.ContentVersion)
	GetResourcesVersion(tenantID string) (time.Time, bool)
	GetFullContentMap(tenantID string) ([]types.FullContentMapItem, bool)
	SetFullContentMap(tenantID string, contentMap []types.FullContentMapItem, since types.ContentVersion)
	GetOrphanAnalysis(tenantID string) (*types.OrphanAnalysisPayload, string, bool)
	SetOrphanAnalysis(tenantID string, payload *types.OrphanAnalysisPayload, etag string, since types.ContentVersion)
	InvalidateResource(tenantID, id string)
	InvalidateResourceFields(tenantID, id string)
	SetPageSlug(tenantID, slug, id string, since types.ContentVersion)
	InvalidateTractStack(tenantID, id string)
	InvalidateStoryFragment(tenantID, id string)
	InvalidatePane(tenantID, id string)
	InvalidateDeletedPanes(tenantID string, ids []string)
	InvalidateMenu(tenantID, id string)
	InvalidateBelief(tenantID, id string)
	InvalidateEpinet(tenantID, id string)
	InvalidateFile(tenantID, id string)
}

// UserStateCache defines operations for user state caching
type UserStateCache interface {
	GetVisitState(tenantID, visitID string) (*types.VisitState, bool)
	SetVisitState(tenantID string, state *types.VisitState)
	GetFingerprintState(tenantID, fingerprintID string) (*types.FingerprintState, bool)
	SetFingerprintState(tenantID string, state *types.FingerprintState)
	UpdateFingerprintState(tenantID, fingerprintID string, fn func(next *types.FingerprintState) bool) bool
	IsKnownFingerprint(tenantID, fingerprintID string) bool
	SetKnownFingerprint(tenantID, fingerprintID string, isKnown bool)
	LoadKnownFingerprints(tenantID string, fingerprints map[string]bool)
	GetSession(tenantID, sessionID string) (*types.SessionData, bool)
	SetSession(tenantID string, sessionData *types.SessionData)
	RemoveSession(tenantID, sessionID string)
	GetSessionsByFingerprint(tenantID, fingerprintID string) []string
	GetStoryfragmentBeliefRegistry(tenantID, storyfragmentID string) (*types.StoryfragmentBeliefRegistry, bool)
	SetStoryfragmentBeliefRegistry(tenantID string, registry *types.StoryfragmentBeliefRegistry)
	InvalidateStoryfragmentBeliefRegistry(tenantID, storyfragmentID string)
	GetSessionBeliefContext(tenantID, sessionID, storyfragmentID string) (*types.SessionBeliefContext, bool)
	SetSessionBeliefContext(tenantID string, context *types.SessionBeliefContext)
	InvalidateSessionBeliefContext(tenantID, sessionID, storyfragmentID string)
	BatchInvalidateSessionBeliefContexts(tenantID string, targets []types.SessionBeliefTarget)
	InvalidateUserStateCache(tenantID string)
	GetAllSessionIDs(tenantID string) []string
	GetAllFingerprintIDs(tenantID string) []string
	GetAllVisitIDs(tenantID string) []string
	GetAllStoryfragmentBeliefRegistryIDs(tenantID string) []string
}

// HTMLChunkCache defines operations for HTML fragment caching
type HTMLChunkCache interface {
	GetHTMLChunk(tenantID, paneID string, variant types.PaneVariant) (*types.HTMLChunk, bool)
	SetHTMLChunk(tenantID, paneID string, variant types.PaneVariant, html string, dependsOn []string, since uint64)
	HTMLChunkVersion(tenantID string) uint64
	GetChunkDependencies(tenantID, nodeID string) ([]string, bool)
	InvalidateByDependency(tenantID, nodeID string)
	InvalidateHTMLChunkCache(tenantID string)
	GetAllHTMLChunkIDs(tenantID string) []string
}

// AnalyticsCache defines operations for analytics caching
type AnalyticsCache interface {
	GetHourlyEpinetBin(tenantID, epinetID, hourKey string) (*types.HourlyEpinetBin, bool)
	SetHourlyEpinetBin(tenantID, epinetID, hourKey string, bin *types.HourlyEpinetBin)
	GetLeadMetricsWithETag(tenantID, cacheKey string) (*types.LeadMetricsData, string, bool)
	SetLeadMetricsWithETag(tenantID, cacheKey string, data *types.LeadMetricsData, etag string)
	GetDashboardDataWithETag(tenantID, cacheKey string) (*types.DashboardData, string, bool)
	SetDashboardDataWithETag(tenantID, cacheKey string, data *types.DashboardData, etag string)
	GetHourlyEpinetRange(tenantID, epinetID string, hourKeys []string) (map[string]*types.HourlyEpinetBin, []string)
	PurgeExpiredBins(tenantID string, olderThan string)
	DeleteEpinetBins(tenantID, epinetID string)
	InvalidateAnalyticsCache(tenantID string)
}

// Cache is the main interface that combines all cache operations
type Cache interface {
	ContentCache
	UserStateCache
	HTMLChunkCache
	AnalyticsCache
	InvalidateTenant(tenantID string)
	GetMemoryStats() map[string]any
	Health() map[string]any
}

// ReadOnlyAnalyticsCache prevents analytics service from writing to cache
type ReadOnlyAnalyticsCache interface {
	GetHourlyEpinetBin(tenantID, epinetID, hourKey string) (*types.HourlyEpinetBin, bool)
	GetHourlyEpinetRange(tenantID, epinetID string, hourKeys []string) (map[string]*types.HourlyEpinetBin, []string)
	GetLeadMetrics(tenantID string) (*types.LeadMetricsCache, bool)
	GetDashboardData(tenantID string) (*types.DashboardCache, bool)
}

// WriteOnlyAnalyticsCache prevents cache warmer from reading during computation
type WriteOnlyAnalyticsCache interface {
	SetHourlyEpinetBin(tenantID, epinetID, hourKey string, bin *types.HourlyEpinetBin)
	SetLeadMetrics(tenantID string, metrics *types.LeadMetricsCache)
	SetDashboardData(tenantID string, data *types.DashboardCache)
	PurgeExpiredBins(tenantID string, olderThan string)
	InvalidateAnalyticsCache(tenantID string)
}

// CacheTTL represents a time-to-live duration for cache entries.
type CacheTTL time.Duration

// TTLNever indicates that a cache item should never expire.
const (
	TTLNever    CacheTTL = CacheTTL(0)
	TTL1Minute  CacheTTL = CacheTTL(time.Minute)
	TTL5Minutes CacheTTL = CacheTTL(5 * time.Minute)
	TTL1Hour    CacheTTL = CacheTTL(time.Hour)
	TTL24Hours  CacheTTL = CacheTTL(24 * time.Hour)
	TTL7Days    CacheTTL = CacheTTL(7 * 24 * time.Hour)
	TTL28Days   CacheTTL = CacheTTL(28 * 24 * time.Hour)
)
