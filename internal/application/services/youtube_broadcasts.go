package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// youtubeBroadcastsTrackedKey is the cache key under which the time of a tenant's last
// complete broadcast tracking pass is kept for YouTubeBroadcastFreshFor.
const youtubeBroadcastsTrackedKey = "youtube:broadcasts-tracked"

// YouTubeBroadcastsFresh reports whether a broadcast tracking pass completed for the
// tenant within YouTubeBroadcastFreshFor, which is when the stored liveStatus of its
// videos can be trusted. It is false while YouTube cannot be read, and for the few
// seconds after a start until the worker's first pass completes.
func YouTubeBroadcastsFresh(tenantCtx *tenant.Context) bool {
	if tenantCtx == nil || tenantCtx.CacheManager == nil {
		return false
	}
	_, fresh := tenantCtx.CacheManager.GetGeneric(tenantCtx.TenantID, youtubeBroadcastsTrackedKey)
	return fresh
}

// ErrYouTubeBroadcastsRefused means YouTube refused to list the channel's live
// broadcasts, for example because the channel is not enabled for live streaming.
var ErrYouTubeBroadcastsRefused = errors.New("YouTube refused to list this channel's live broadcasts")

var youtubeHTMLTagPattern = regexp.MustCompile(`<[^>]*>`)

// YouTubeSettings are the owner's choices in the YouTube dashboard's Settings tab.
type YouTubeSettings struct {
	AutoImport      bool   `json:"autoImport"`
	AutoImportGroup string `json:"autoImportGroup"`
	TrackBroadcasts bool   `json:"trackBroadcasts"`
}

// youtubeBroadcast is one item of a liveBroadcasts.list response. Its id is the id of
// the broadcast's video.
type youtubeBroadcast struct {
	ID            string
	PrivacyStatus string
}

// GetSettings returns the tenant's stored YouTube settings, including a change made
// since the caller's context was taken.
func (s *YouTubeService) GetSettings(tenantCtx *tenant.Context) YouTubeSettings {
	cfg := tenantCtx.CurrentConfig()
	return YouTubeSettings{
		AutoImport:      cfg.YouTubeAutoImport,
		AutoImportGroup: cfg.YouTubeAutoImportGroup,
		TrackBroadcasts: cfg.YouTubeTrackBroadcasts,
	}
}

// UpdateSettings stores the tenant's YouTube settings. Turning broadcast tracking on
// first runs one tracking pass (2 to 3 quota units), so the stored statuses are current
// from the moment the switch is on: when YouTube refuses to list the channel's
// broadcasts, nothing is stored and the error carries YouTube's reason. Turning it off
// stops the stored statuses being trusted at once.
func (s *YouTubeService) UpdateSettings(ctx context.Context, tenantCtx *tenant.Context, settings YouTubeSettings) error {
	if settings.TrackBroadcasts && !tenantCtx.Config.YouTubeTrackBroadcasts {
		if _, _, err := s.TrackBroadcasts(ctx, tenantCtx); err != nil {
			var apiErr *youtubeAPIError
			if errors.As(err, &apiErr) && (apiErr.Status == http.StatusForbidden || apiErr.Status == http.StatusBadRequest) {
				return fmt.Errorf("%w: %s", ErrYouTubeBroadcastsRefused, youtubeAPIErrorMessage(apiErr))
			}
			return err
		}
	}
	if !settings.TrackBroadcasts {
		tenantCtx.CacheManager.DeleteGeneric(tenantCtx.TenantID, youtubeBroadcastsTrackedKey)
	}

	if _, err := s.configService.UpdateAdvanced(tenantCtx, func(cfg *tenant.Config) error {
		cfg.YouTubeAutoImport = settings.AutoImport
		cfg.YouTubeAutoImportGroup = strings.TrimSpace(settings.AutoImportGroup)
		cfg.YouTubeTrackBroadcasts = settings.TrackBroadcasts
		return nil
	}); err != nil {
		return fmt.Errorf("failed to store the youtube settings: %w", err)
	}
	return nil
}

// youtubeAPIErrorMessage returns YouTube's own message from an API error, as plain text.
func youtubeAPIErrorMessage(apiErr *youtubeAPIError) string {
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(apiErr.Body), &body); err != nil || strings.TrimSpace(body.Error.Message) == "" {
		return fmt.Sprintf("YouTube answered %d", apiErr.Status)
	}
	return strings.TrimSpace(youtubeHTMLTagPattern.ReplaceAllString(body.Error.Message, ""))
}

// ListBroadcasts returns the connected channel's live broadcasts in one state, "active"
// or "upcoming", from liveBroadcasts.list (1 quota unit per page of 50).
func (s *YouTubeService) ListBroadcasts(ctx context.Context, tenantCtx *tenant.Context, broadcastStatus string) ([]youtubeBroadcast, error) {
	broadcasts := make([]youtubeBroadcast, 0)
	pageToken := ""
	for {
		query := url.Values{}
		query.Set("part", "id,status")
		query.Set("broadcastStatus", broadcastStatus)
		query.Set("broadcastType", "all")
		query.Set("maxResults", strconv.Itoa(youtubeBatchSize))
		if pageToken != "" {
			query.Set("pageToken", pageToken)
		}

		var resp struct {
			NextPageToken string `json:"nextPageToken"`
			Items         []struct {
				ID     string `json:"id"`
				Status struct {
					PrivacyStatus string `json:"privacyStatus"`
				} `json:"status"`
			} `json:"items"`
		}
		if err := s.Get(ctx, tenantCtx, "liveBroadcasts", query, &resp); err != nil {
			return nil, err
		}
		for _, item := range resp.Items {
			if item.ID == "" {
				continue
			}
			broadcasts = append(broadcasts, youtubeBroadcast{ID: item.ID, PrivacyStatus: item.Status.PrivacyStatus})
		}
		if resp.NextPageToken == "" {
			return broadcasts, nil
		}
		pageToken = resp.NextPageToken
	}
}

// planBroadcastTracking decides which videos one tracking pass fetches. expected maps
// each listed broadcast that is not private to the liveStatus its list implies; stored
// maps each imported videoId to its stored liveStatus. A broadcast with no resource is
// imported. A resource is refreshed when its liveStatus differs from what its list
// implies, or when it is live or upcoming and in neither list, which is how an ended
// broadcast drops to "none".
func planBroadcastTracking(expected, stored map[string]string) (toImport, toRefresh []string) {
	toImport = make([]string, 0)
	toRefresh = make([]string, 0)
	for videoID, liveStatus := range expected {
		storedStatus, imported := stored[videoID]
		if !imported {
			toImport = append(toImport, videoID)
		} else if storedStatus != liveStatus {
			toRefresh = append(toRefresh, videoID)
		}
	}
	for videoID, storedStatus := range stored {
		if storedStatus != "live" && storedStatus != "upcoming" {
			continue
		}
		if _, listed := expected[videoID]; !listed {
			toRefresh = append(toRefresh, videoID)
		}
	}
	return toImport, toRefresh
}

// TrackBroadcasts is one pass of broadcast tracking: it reads the channel's active and
// upcoming broadcasts (2 quota units), imports those with no youtube-video resource and
// refreshes the resources whose liveStatus no longer matches. liveStatus itself is still
// written only by the video transform, from videos.list. A pass in which every read and
// every write succeeded marks the tenant's statuses fresh (see YouTubeBroadcastsFresh).
// It returns how many videos were imported and how many resources changed.
func (s *YouTubeService) TrackBroadcasts(ctx context.Context, tenantCtx *tenant.Context) (int, int, error) {
	active, err := s.ListBroadcasts(ctx, tenantCtx, "active")
	if err != nil {
		return 0, 0, err
	}
	upcoming, err := s.ListBroadcasts(ctx, tenantCtx, "upcoming")
	if err != nil {
		return 0, 0, err
	}

	nodes, err := s.resourceService.GetByCategory(tenantCtx, YouTubeVideoCategory)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to load youtube videos: %w", err)
	}
	stored := make(map[string]string, len(nodes))
	nodeByID := make(map[string]*content.ResourceNode, len(nodes))
	for _, node := range nodes {
		if videoID, ok := node.OptionsPayload["videoId"].(string); ok && videoID != "" {
			liveStatus, _ := node.OptionsPayload["liveStatus"].(string)
			stored[videoID] = liveStatus
			nodeByID[videoID] = node
		}
	}

	// A private broadcast is never imported (it does not play for visitors), but one
	// that is already a resource is still kept in step. A broadcast in both lists is live.
	expected := make(map[string]string, len(active)+len(upcoming))
	for _, broadcast := range upcoming {
		if _, imported := stored[broadcast.ID]; imported || broadcast.PrivacyStatus != "private" {
			expected[broadcast.ID] = "upcoming"
		}
	}
	for _, broadcast := range active {
		if _, imported := stored[broadcast.ID]; imported || broadcast.PrivacyStatus != "private" {
			expected[broadcast.ID] = "live"
		}
	}

	toImport, toRefresh := planBroadcastTracking(expected, stored)

	imported := 0
	if len(toImport) > 0 {
		result, err := s.ImportVideos(ctx, tenantCtx, toImport, "")
		if err != nil {
			return 0, 0, err
		}
		imported = len(result.Imported)
	}

	refreshed := 0
	if len(toRefresh) > 0 {
		updated, removed, failed, err := s.refreshNodes(ctx, tenantCtx, toRefresh, nodeByID)
		if err != nil {
			return imported, 0, err
		}
		refreshed = updated + removed
		if failed > 0 {
			return imported, refreshed, fmt.Errorf("%d youtube video resources could not be refreshed", failed)
		}
	}

	tenantCtx.CacheManager.SetGenericWithTTL(tenantCtx.TenantID, youtubeBroadcastsTrackedKey, time.Now().UTC(), config.YouTubeBroadcastFreshFor)
	return imported, refreshed, nil
}
