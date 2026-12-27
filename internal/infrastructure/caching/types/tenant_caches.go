// Package types defines cache data structures for multi-tenant content and analytics.
package types //nolint:revive

import (
	"sync"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
)

// ContentVersion counts the writes to a tenant's content. A read takes it before it asks
// the database, and what it loaded is cached only if nothing was written meanwhile.
type ContentVersion struct {
	Writes uint64 // every write
	Listed uint64 // the writes that can change the content map or what uses what
}

// TenantContentCache holds all content nodes for a single tenant
type TenantContentCache struct {
	TractStacks    map[string]*content.TractStackNode    // id -> node
	StoryFragments map[string]*content.StoryFragmentNode // id -> node
	Panes          map[string]*content.PaneNode          // id -> node
	Menus          map[string]*content.MenuNode          // id -> node
	Resources      map[string]*content.ResourceNode      // id -> node
	Epinets        map[string]*content.EpinetNode        // id -> node
	Beliefs        map[string]*content.BeliefNode        // id -> node
	Files          map[string]*content.ImageFileNode     // id -> node

	StoryfragmentBeliefRegistries map[string]*StoryfragmentBeliefRegistry // storyfragmentId -> belief registry

	SlugToID      map[string]string   // "belief:"+slug or "page:"+slug -> id
	CategoryToIDs map[string][]string // category -> []id

	AllTractStackIDs    []string
	AllStoryFragmentIDs []string
	AllPaneIDs          []string
	AllMenuIDs          []string
	AllResourceIDs      []string
	AllBeliefIDs        []string
	AllEpinetIDs        []string
	AllFileIDs          []string

	// ContentMap
	FullContentMap       []FullContentMapItem `json:"fullContentMap,omitempty"`
	FullContentMapListed uint64               // Version.Listed when its build began; older is stale

	// ResourcesVersion is bumped only on resource writes (create/update/delete/bulk).
	// It is not cleared by content-cache TTL flush or InvalidateContentCache.
	ResourcesVersion time.Time `json:"resourcesVersion"`

	// Shopify Data
	ShopifyCatalog            []byte
	ShopifyCatalogLastUpdated time.Time

	// Orphan analysis
	OrphanAnalysis *OrphanAnalysisCache `json:"orphanAnalysis"`

	// Cache metadata
	Version     ContentVersion
	LastUpdated time.Time
	Mu          sync.RWMutex // Exported for access
}

// TenantHTMLChunkCache holds HTML fragment cache for a single tenant
type TenantHTMLChunkCache struct {
	Chunks map[string]*HTMLChunk // "paneId:variant" -> chunk
	Deps   map[string][]string   // nodeId -> []cacheKeys
	// Version counts the invalidations: a render that began before one is not cached.
	Version uint64
	Mu      sync.RWMutex // Exported for access
}

// PaneVariant represents different rendering variants for personalization
type PaneVariant struct {
	BeliefMode      string   `json:"beliefMode"`      // "default", "personalized", etc.
	HeldBeliefs     []string `json:"heldBeliefs"`     // Beliefs user holds
	WithheldBeliefs []string `json:"withheldBeliefs"` // Beliefs user doesn't hold
}

// HTMLChunk represents cached HTML content with dependencies
type HTMLChunk struct {
	HTML        string      `json:"html"`
	PaneID      string      `json:"paneId"`
	Variant     PaneVariant `json:"variant"`
	DependsOn   []string    `json:"dependsOn"`
	LastUpdated time.Time   `json:"lastUpdated"`
}

// CampaignVisitors is who came by each campaign, as read from the database at ReadAt.
// Both maps are keyed by campaign id and never changed after they are stored.
type CampaignVisitors struct {
	ReadAt   time.Time
	Names    map[string]string
	Visitors map[string]map[string]struct{}
}

// HeldAnswers is what every visitor holds for each visitor question, by the question's
// slug, as read from the database at ReadAt. It is never changed after it is stored.
type HeldAnswers struct {
	ReadAt    time.Time
	Questions map[string]*HeldQuestion
}

// HeldQuestion is one question and each visitor's answer: the chosen value when the
// question has its own (Custom), else the verb.
type HeldQuestion struct {
	Title   string
	Custom  bool
	Answers map[string]string
}

// TenantAnalyticsCache holds analytics data for a single tenant
type TenantAnalyticsCache struct {
	// User journey analysis (epinets)
	EpinetBins map[string]*HourlyEpinetBin // "epinetId:hourKey" -> bin

	// KnownVisitors is the set of fingerprint ids linked to a lead, as read from the
	// database at KnownVisitorsAt; nil until first read. Analytics requests re-read it
	// once it is older than the current-hour TTL.
	KnownVisitors   map[string]struct{}
	KnownVisitorsAt time.Time

	// CampaignVisitors is who came by each campaign; nil until first read.
	CampaignVisitors *CampaignVisitors

	// HeldAnswers is who holds which answer to each visitor question; nil until first read.
	HeldAnswers *HeldAnswers

	// Computed metrics (shorter TTL)
	LeadMetrics   *LeadMetricsCache
	DashboardData *DashboardCache

	// Cache metadata
	LastUpdated time.Time
	// LastRequest is when an analytics request last read this tenant's bins (set by
	// the analytics handlers, never by warms); the cleanup worker drops the bins of a
	// tenant idle for a day.
	LastRequest time.Time
	Mu          sync.RWMutex // Exported for access
}

// FullContentMapItem represents a complete content item within the cached content map.
type FullContentMapItem struct {
	ID              string   `json:"id"`
	Title           string   `json:"title"`
	Slug            string   `json:"slug"`
	Type            string   `json:"type"`
	Theme           *string  `json:"theme,omitempty"`
	CategorySlug    *string  `json:"categorySlug,omitempty"`
	IsContext       *bool    `json:"isContext,omitempty"`
	ParentID        *string  `json:"parentId,omitempty"`
	ParentTitle     *string  `json:"parentTitle,omitempty"`
	ParentSlug      *string  `json:"parentSlug,omitempty"`
	Panes           []string `json:"panes,omitempty"`
	Description     *string  `json:"description,omitempty"`
	Topics          []string `json:"topics,omitempty"`
	Changed         *string  `json:"changed,omitempty"`
	Created         *string  `json:"created,omitempty"`
	SocialImagePath *string  `json:"socialImagePath,omitempty"`
	ThumbSrc        *string  `json:"thumbSrc,omitempty"`
	ThumbSrcSet     *string  `json:"thumbSrcSet,omitempty"`
	Scale           *string  `json:"scale,omitempty"`
	Promoted        *bool    `json:"promoted,omitempty"`
	// CodeHook is the ready-made block a pane shows, if it shows one.
	CodeHook *string `json:"codeHook,omitempty"`
	// IsPublished is false for a draft page. Only a signed-in admin or editor is sent it.
	IsPublished *bool `json:"isPublished,omitempty"`
}

// OrphanAnalysisCache holds the cached result of an orphan analysis operation.
type OrphanAnalysisCache struct {
	Data        *OrphanAnalysisPayload `json:"data"`
	ETag        string                 `json:"etag"`
	Listed      uint64                 // Version.Listed when the analysis began; older is stale
	LastUpdated time.Time              `json:"lastUpdated"`
}

// OrphanAnalysisPayload contains the detailed results of an orphan analysis.
type OrphanAnalysisPayload struct {
	StoryFragments map[string][]string `json:"storyFragments"`
	Panes          map[string][]string `json:"panes"`
	Menus          map[string][]string `json:"menus"`
	Files          map[string][]string `json:"files"`
	Beliefs        map[string][]string `json:"beliefs"`
	Status         string              `json:"status"`
}

// StoryfragmentBeliefRegistry stores extracted belief requirements per storyfragment
type StoryfragmentBeliefRegistry struct {
	StoryfragmentID    string                     `json:"storyfragmentId"`
	PaneBeliefPayloads map[string]PaneBeliefData  `json:"paneBeliefPayloads"` // paneId -> belief data
	RequiredBeliefs    map[string]bool            `json:"requiredBeliefs"`    // flat list for lookup
	RequiredBadges     []string                   `json:"requiredBadges"`     // badge requirements
	PaneWidgetBeliefs  map[string][]string        `json:"paneWidgetBeliefs"`  // paneId -> belief slugs used by widgets
	AllWidgetBeliefs   map[string]bool            `json:"allWidgetBeliefs"`   // flat lookup for all widget beliefs
	PaneBeliefControls map[string][]BeliefControl `json:"paneBeliefControls"` // paneId -> widgets and buttons that set a belief
	LastUpdated        time.Time                  `json:"lastUpdated"`
	Ticket             uint64                     `json:"-"` // order in which the builds began
}

// BeliefControl is a widget or button in a pane with which a visitor sets a belief.
// Value is the one answer a button gives; a widget offers several and leaves it empty.
type BeliefControl struct {
	Slug  string `json:"slug"`
	Value string `json:"value"`
}

// PaneBeliefData represents extracted belief data from a single pane
type PaneBeliefData struct {
	HeldBeliefs     map[string][]string `json:"heldBeliefs"`     // standard belief matching
	WithheldBeliefs map[string][]string `json:"withheldBeliefs"` // standard belief matching
	MatchAcross     []string            `json:"matchAcross"`     // OR logic - separate processing
	LinkedBeliefs   []string            `json:"linkedBeliefs"`   // cascade unset - separate processing
	HeldBadges      []string            `json:"heldBadges"`      // if implemented
}

// GenericCacheItem is a wrapper for a cache value that includes an expiration time.
type GenericCacheItem struct {
	Value     any
	ExpiresAt time.Time
}
