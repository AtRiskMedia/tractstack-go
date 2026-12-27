// Package services provides content map orchestration
package services

import (
	"fmt"
	"strconv"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/interfaces"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"golang.org/x/sync/singleflight"
)

// ContentMapService orchestrates content map building and caching
type ContentMapService struct {
	logger *logging.ChanneledLogger
	builds singleflight.Group
}

// NewContentMapService creates a new content map service singleton
func NewContentMapService(logger *logging.ChanneledLogger) *ContentMapService {
	return &ContentMapService{
		logger: logger,
	}
}

// ContentMapResponse represents the API response structure
type ContentMapResponse struct {
	Data        []*content.MapItem `json:"data"`
	LastUpdated int64              `json:"lastUpdated"`
}

// GetContentMap returns content map with timestamp-based caching: whole for a signed-in
// admin or editor (staff), and as a visitor may see it for anyone else.
func (cms *ContentMapService) GetContentMap(tenantCtx *tenant.Context, clientLastUpdated string, cache interfaces.ContentCache, staff bool) (*ContentMapResponse, bool, error) {
	start := time.Now()

	cachedItems, err := cms.current(tenantCtx, cache)
	if err != nil {
		return nil, false, err
	}
	if !staff {
		cachedItems = publicItems(cachedItems)
	}
	convertedItems := make([]*content.MapItem, len(cachedItems))

	// Convert cached items with type-specific fields
	for i, item := range cachedItems {
		switch item.Type {
		case "Resource":
			convertedItems[i] = &content.MapItem{
				ID:           item.ID,
				Title:        item.Title,
				Slug:         item.Slug,
				Type:         item.Type,
				CategorySlug: item.CategorySlug,
			}
		case "Menu":
			convertedItems[i] = &content.MapItem{
				ID:    item.ID,
				Title: item.Title,
				Slug:  item.Slug,
				Type:  item.Type,
				Theme: item.Theme,
			}
		case "Pane":
			// A context page carries a description, a social image and a date of
			// its own (pane_details), as a page does.
			convertedItems[i] = &content.MapItem{
				ID:              item.ID,
				Title:           item.Title,
				Slug:            item.Slug,
				Type:            item.Type,
				IsContext:       item.IsContext,
				CodeHook:        item.CodeHook,
				Description:     item.Description,
				Changed:         item.Changed,
				SocialImagePath: item.SocialImagePath,
				ThumbSrc:        item.ThumbSrc,
				ThumbSrcSet:     item.ThumbSrcSet,
			}
		case "StoryFragment":
			convertedItems[i] = &content.MapItem{
				ID:              item.ID,
				Title:           item.Title,
				Slug:            item.Slug,
				Type:            item.Type,
				ParentID:        item.ParentID,
				ParentTitle:     item.ParentTitle,
				ParentSlug:      item.ParentSlug,
				Panes:           item.Panes,
				Description:     item.Description,
				Topics:          item.Topics,
				Changed:         item.Changed,
				Created:         item.Created,
				SocialImagePath: item.SocialImagePath,
				ThumbSrc:        item.ThumbSrc,
				ThumbSrcSet:     item.ThumbSrcSet,
			}
			if staff {
				convertedItems[i].IsPublished = item.IsPublished
			}
		case "TractStack":
			convertedItems[i] = &content.MapItem{
				ID:              item.ID,
				Title:           item.Title,
				Slug:            item.Slug,
				Type:            item.Type,
				SocialImagePath: item.SocialImagePath,
			}
		case "Belief":
			convertedItems[i] = &content.MapItem{
				ID:    item.ID,
				Title: item.Title,
				Slug:  item.Slug,
				Type:  item.Type,
				Scale: item.Scale,
			}
		case "Epinet":
			convertedItems[i] = &content.MapItem{
				ID:       item.ID,
				Title:    item.Title,
				Slug:     item.Slug,
				Type:     item.Type,
				Promoted: item.Promoted,
			}
		case "Topic":
			// Special case for Topic items (all-topics)
			convertedItems[i] = &content.MapItem{
				ID:     item.ID,
				Title:  item.Title,
				Slug:   item.Slug,
				Type:   item.Type,
				Topics: item.Topics,
			}
		default:
			// Fallback for unknown types
			convertedItems[i] = &content.MapItem{
				ID:    item.ID,
				Title: item.Title,
				Slug:  item.Slug,
				Type:  item.Type,
			}
		}
	}

	// Use current time as timestamp since we don't have cache metadata timestamp yet
	timestamp := time.Now().Unix()

	// Compare timestamps if client provided one
	if clientLastUpdated != "" {
		if clientTimestamp, err := strconv.ParseInt(clientLastUpdated, 10, 64); err == nil {
			if clientTimestamp == timestamp {
				// Client has current version - return not modified
				cms.logger.Perf().Info("Performance for GetContentMap", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)
				return nil, true, nil
			}
		}
	}
	// Return cached data
	cms.logger.Perf().Info("Performance for GetContentMap", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)
	return &ContentMapResponse{
		Data:        convertedItems,
		LastUpdated: timestamp,
	}, false, nil
}

// convertToFullContentMapItems converts domain entities to cache types
func (cms *ContentMapService) convertToFullContentMapItems(contentMap []*content.MapItem) []types.FullContentMapItem {
	cacheItems := make([]types.FullContentMapItem, len(contentMap))

	for i, item := range contentMap {
		cacheItem := types.FullContentMapItem{
			ID:              item.ID,
			Title:           item.Title,
			Slug:            item.Slug,
			Type:            item.Type,
			Theme:           item.Theme,
			CategorySlug:    item.CategorySlug,
			IsContext:       item.IsContext,
			ParentID:        item.ParentID,
			ParentTitle:     item.ParentTitle,
			ParentSlug:      item.ParentSlug,
			Panes:           item.Panes,
			Description:     item.Description,
			Topics:          item.Topics,
			Changed:         item.Changed,
			Created:         item.Created,
			SocialImagePath: item.SocialImagePath,
			ThumbSrc:        item.ThumbSrc,
			ThumbSrcSet:     item.ThumbSrcSet,
			Scale:           item.Scale,
			Promoted:        item.Promoted,
			CodeHook:        item.CodeHook,
			IsPublished:     item.IsPublished,
		}

		cacheItems[i] = cacheItem
	}

	return cacheItems
}

// current returns a content map that holds every write made before the call. Callers that
// find the cached one stale share one build; a write made meanwhile starts another.
func (cms *ContentMapService) current(tenantCtx *tenant.Context, cache interfaces.ContentCache) ([]types.FullContentMapItem, error) {
	tenantID := tenantCtx.TenantID
	since := cache.ContentVersion(tenantID)
	if items, fresh := cache.GetFullContentMap(tenantID); fresh {
		return items, nil
	}
	built, err, _ := cms.builds.Do(fmt.Sprintf("%s:%d", tenantID, since.Listed), func() (any, error) {
		start := time.Now()
		contentMap, err := tenantCtx.BulkRepo().BuildContentMap(tenantID)
		if err != nil {
			return nil, fmt.Errorf("failed to build content map: %w", err)
		}
		items := cms.convertToFullContentMapItems(contentMap)
		cache.SetFullContentMap(tenantID, items, since)
		cms.logger.Content().Info("Successfully refreshed content map", "tenantId", tenantID, "itemCount", len(items), "duration", time.Since(start))
		return items, nil
	})
	if err != nil {
		return nil, err
	}
	return built.([]types.FullContentMapItem), nil
}

// GetCachedContentMap gives internal services the content map, drafts included. What it
// gives must not reach a visitor: PublicContentMap is for that.
func (cms *ContentMapService) GetCachedContentMap(tenantCtx *tenant.Context) ([]types.FullContentMapItem, error) {
	return cms.current(tenantCtx, tenantCtx.GetCacheManager())
}
