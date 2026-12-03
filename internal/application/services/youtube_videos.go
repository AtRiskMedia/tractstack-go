package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

const (
	// YouTubeVideoCategory is the knownResources category holding one resource per
	// imported YouTube video.
	YouTubeVideoCategory = "youtube-video"

	// youtubeBatchSize is the most video ids one videos.list call takes, and the page
	// size of playlistItems.list and of the lookup list.
	youtubeBatchSize = 50

	youtubeVideoParts = "snippet,contentDetails,status,liveStreamingDetails,statistics"

	youtubeOneLinerMaxLength = 255

	// Why an import leaves a video out.
	youtubeSkipPrivate      = "Private videos cannot be imported: they do not play for site visitors"
	youtubeSkipOtherChannel = "This video belongs to another channel"
)

// YouTubeVideoFixedFields are set once at creation and never change afterwards.
var YouTubeVideoFixedFields = []string{"videoId"}

// YouTubeVideoSystemFields are the optionsPayload fields of a youtube-video resource
// that Go owns. Sync overwrites them; editor writes can never change them.
var YouTubeVideoSystemFields = []string{
	"youtubeData",
	"publishedAt",
	"durationSeconds",
	"thumbnailUrl",
	"embeddable",
	"privacyStatus",
	"liveStatus",
	"removedOnYouTube",
}

var (
	// ErrYouTubeInvalidVideoRef means a pasted URL or id holds no video id.
	ErrYouTubeInvalidVideoRef = errors.New("that is not a YouTube video URL or ID")
	// ErrYouTubeVideoNotFound means YouTube returned no video for the id.
	ErrYouTubeVideoNotFound = errors.New("YouTube has no video with that ID, or it is not visible to the connected channel")
	// ErrYouTubeOtherChannel means the video is not one of the connected channel's.
	ErrYouTubeOtherChannel = errors.New("that video belongs to another channel")
	// ErrYouTubeVideoNotImported means no youtube-video resource holds the id.
	ErrYouTubeVideoNotImported = errors.New("that video has not been imported")

	youtubeVideoIDPattern  = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
	youtubeDurationPattern = regexp.MustCompile(`^P(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?)?$`)
	youtubeSpacePattern    = regexp.MustCompile(`\s+`)

	// youtubeLongShortsFrom is the date from which YouTube treats uploads of up to three
	// minutes as Shorts; before it the limit was one minute.
	youtubeLongShortsFrom = time.Date(2024, time.October, 15, 0, 0, 0, 0, time.UTC)
)

// YouTubeVideo is one item of a videos.list response, with the fields Go uses decoded
// and the whole item kept as Raw.
type YouTubeVideo struct {
	ID              string
	Title           string
	Description     string
	ChannelID       string
	PublishedAt     time.Time
	DurationSeconds int
	ThumbnailURL    string
	Embeddable      bool
	PrivacyStatus   string
	LiveStatus      string
	Raw             json.RawMessage
}

// YouTubeImportedRef names the youtube-video resource of an upload that was imported.
type YouTubeImportedRef struct {
	ResourceID string `json:"resourceId"`
	Slug       string `json:"slug"`
}

// YouTubeLookupVideo is one of the connected channel's uploads as the lookup list shows it.
type YouTubeLookupVideo struct {
	VideoID         string              `json:"videoId"`
	Title           string              `json:"title"`
	PublishedAt     int64               `json:"publishedAt"`
	DurationSeconds int                 `json:"durationSeconds"`
	ThumbnailURL    string              `json:"thumbnailUrl"`
	PrivacyStatus   string              `json:"privacyStatus"`
	Embeddable      bool                `json:"embeddable"`
	LiveStatus      string              `json:"liveStatus"`
	IsShort         bool                `json:"isShort"`
	Imported        *YouTubeImportedRef `json:"imported"`
	// IsNew marks an upload that is not imported and was published within
	// YouTubeNewUploadWindow. It is worked out when the list is served, never stored.
	IsNew bool `json:"isNew"`
	// OtherChannel marks a playlist's video that is not the connected channel's, which
	// cannot be imported. It is always false in the uploads list.
	OtherChannel bool `json:"otherChannel"`
}

// markNewUpload sets IsNew on a lookup video once its Imported ref is known.
func markNewUpload(video *YouTubeLookupVideo, now time.Time) {
	video.IsNew = video.Imported == nil && video.PublishedAt > 0 &&
		now.Sub(time.Unix(video.PublishedAt, 0)) < config.YouTubeNewUploadWindow
}

// YouTubeSkippedVideo is a video an import left out, and why.
type YouTubeSkippedVideo struct {
	VideoID string `json:"videoId"`
	Reason  string `json:"reason"`
}

// YouTubeImportResult is the outcome of an import. Playlist is the youtube-playlist
// resource when a playlist was imported.
type YouTubeImportResult struct {
	Imported []*content.ResourceNode `json:"imported"`
	Skipped  []YouTubeSkippedVideo   `json:"skipped"`
	Playlist *content.ResourceNode   `json:"playlist,omitempty"`
}

// parseYouTubeDuration converts an ISO 8601 duration such as PT15M33S to seconds.
func parseYouTubeDuration(raw string) int {
	match := youtubeDurationPattern.FindStringSubmatch(raw)
	if match == nil {
		return 0
	}
	total := 0
	for i, unit := range []int{86400, 3600, 60, 1} {
		if match[i+1] == "" {
			continue
		}
		n, err := strconv.Atoi(match[i+1])
		if err != nil {
			return 0
		}
		total += n * unit
	}
	return total
}

// youtubeLooksLikeShort guesses whether a video is a Short. YouTube exposes no Shorts
// flag and no aspect ratio, so only the length and the publish date are used.
func youtubeLooksLikeShort(video *YouTubeVideo) bool {
	if video.LiveStatus != "" && video.LiveStatus != "none" {
		return false
	}
	if video.DurationSeconds <= 0 {
		return false
	}
	if video.DurationSeconds <= 60 {
		return true
	}
	return video.DurationSeconds <= 180 && video.PublishedAt.After(youtubeLongShortsFrom)
}

// ParseYouTubeVideoID extracts the video id from a pasted id or URL: youtu.be/ID,
// watch?v=ID, shorts/ID, live/ID and embed/ID.
func ParseYouTubeVideoID(input string) (string, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", ErrYouTubeInvalidVideoRef
	}
	if youtubeVideoIDPattern.MatchString(input) {
		return input, nil
	}

	raw := input
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", ErrYouTubeInvalidVideoRef
	}

	host := strings.ToLower(parsed.Hostname())
	for _, prefix := range []string{"www.", "m.", "music."} {
		host = strings.TrimPrefix(host, prefix)
	}
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")

	candidate := ""
	switch host {
	case "youtu.be":
		candidate = segments[0]
	case "youtube.com", "youtube-nocookie.com":
		switch {
		case segments[0] == "watch":
			candidate = parsed.Query().Get("v")
		case len(segments) >= 2 && (segments[0] == "shorts" || segments[0] == "live" || segments[0] == "embed"):
			candidate = segments[1]
		}
	}
	if !youtubeVideoIDPattern.MatchString(candidate) {
		return "", ErrYouTubeInvalidVideoRef
	}
	return candidate, nil
}

// FetchVideos returns the videos YouTube has for the given ids, from videos.list calls
// of at most 50 ids (1 quota unit each). An id YouTube does not return is simply absent.
func (s *YouTubeService) FetchVideos(ctx context.Context, tenantCtx *tenant.Context, ids []string) ([]*YouTubeVideo, error) {
	videos := make([]*YouTubeVideo, 0, len(ids))
	for i := 0; i < len(ids); i += youtubeBatchSize {
		end := i + youtubeBatchSize
		if end > len(ids) {
			end = len(ids)
		}

		query := url.Values{}
		query.Set("part", youtubeVideoParts)
		query.Set("id", strings.Join(ids[i:end], ","))

		var resp struct {
			Items []json.RawMessage `json:"items"`
		}
		if err := s.Get(ctx, tenantCtx, "videos", query, &resp); err != nil {
			return nil, err
		}
		for _, raw := range resp.Items {
			video, err := decodeYouTubeVideo(raw)
			if err != nil {
				return nil, err
			}
			videos = append(videos, video)
		}
	}
	return videos, nil
}

func decodeYouTubeVideo(raw json.RawMessage) (*YouTubeVideo, error) {
	var item struct {
		ID      string `json:"id"`
		Snippet struct {
			PublishedAt          string `json:"publishedAt"`
			ChannelID            string `json:"channelId"`
			Title                string `json:"title"`
			Description          string `json:"description"`
			LiveBroadcastContent string `json:"liveBroadcastContent"`
			Thumbnails           map[string]struct {
				URL string `json:"url"`
			} `json:"thumbnails"`
		} `json:"snippet"`
		ContentDetails struct {
			Duration string `json:"duration"`
		} `json:"contentDetails"`
		Status struct {
			PrivacyStatus string `json:"privacyStatus"`
			Embeddable    bool   `json:"embeddable"`
		} `json:"status"`
	}
	if err := json.Unmarshal(raw, &item); err != nil {
		return nil, fmt.Errorf("failed to decode youtube video: %w", err)
	}
	if item.ID == "" {
		return nil, fmt.Errorf("youtube returned a video without an id")
	}

	video := &YouTubeVideo{
		ID:              item.ID,
		Title:           item.Snippet.Title,
		Description:     item.Snippet.Description,
		ChannelID:       item.Snippet.ChannelID,
		DurationSeconds: parseYouTubeDuration(item.ContentDetails.Duration),
		Embeddable:      item.Status.Embeddable,
		PrivacyStatus:   item.Status.PrivacyStatus,
		LiveStatus:      item.Snippet.LiveBroadcastContent,
		Raw:             raw,
	}
	if video.LiveStatus == "" {
		video.LiveStatus = "none"
	}
	if published, err := time.Parse(time.RFC3339, item.Snippet.PublishedAt); err == nil {
		video.PublishedAt = published.UTC()
	}
	// medium is 320x180; high and default are 4:3 and letterboxed.
	for _, size := range []string{"medium", "high", "default"} {
		if thumb, ok := item.Snippet.Thumbnails[size]; ok && thumb.URL != "" {
			video.ThumbnailURL = thumb.URL
			break
		}
	}
	return video, nil
}

func youtubeUploadsCacheKey(tenantCtx *tenant.Context) string {
	return fmt.Sprintf("youtube_uploads_%s_p:%s", tenantCtx.TenantID, tenantCtx.Config.YouTubeUploadsPlaylist)
}

// UploadsIndex returns every upload of the connected channel, newest first. It pages
// the whole uploads playlist and fetches the videos (2 quota units per 50 uploads), then
// caches the result for YouTubeUploadsIndexTTL with singleflight, as FetchProducts does.
// refresh rebuilds the index even when a cached copy is still fresh.
func (s *YouTubeService) UploadsIndex(tenantCtx *tenant.Context, refresh bool) ([]YouTubeLookupVideo, error) {
	playlistID := tenantCtx.Config.YouTubeUploadsPlaylist
	if playlistID == "" {
		return nil, fmt.Errorf("youtube channel not connected for tenant %s", tenantCtx.TenantID)
	}
	cacheKey := youtubeUploadsCacheKey(tenantCtx)

	if !refresh {
		if cached, found := tenantCtx.CacheManager.GetGeneric(tenantCtx.TenantID, cacheKey); found {
			if result, ok := cached.([]YouTubeLookupVideo); ok {
				return result, nil
			}
		}
	}

	v, err, _ := s.requestGroup.Do(cacheKey, func() (any, error) {
		// The fetch is shared by every waiting request, so it is not tied to one of them.
		ctx := context.Background()

		ids := make([]string, 0)
		seen := make(map[string]struct{})
		pageToken := ""
		for {
			query := url.Values{}
			query.Set("part", "contentDetails")
			query.Set("playlistId", playlistID)
			query.Set("maxResults", strconv.Itoa(youtubeBatchSize))
			if pageToken != "" {
				query.Set("pageToken", pageToken)
			}

			var resp struct {
				NextPageToken string `json:"nextPageToken"`
				Items         []struct {
					ContentDetails struct {
						VideoID string `json:"videoId"`
					} `json:"contentDetails"`
				} `json:"items"`
			}
			if err := s.Get(ctx, tenantCtx, "playlistItems", query, &resp); err != nil {
				// A channel with no uploads has no uploads playlist to list.
				var apiErr *youtubeAPIError
				if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
					break
				}
				return nil, err
			}
			for _, item := range resp.Items {
				id := item.ContentDetails.VideoID
				if id == "" {
					continue
				}
				if _, dup := seen[id]; dup {
					continue
				}
				seen[id] = struct{}{}
				ids = append(ids, id)
			}
			if resp.NextPageToken == "" {
				break
			}
			pageToken = resp.NextPageToken
		}

		videos, err := s.FetchVideos(ctx, tenantCtx, ids)
		if err != nil {
			return nil, err
		}

		// Google states no order for playlistItems.list.
		sort.SliceStable(videos, func(a, b int) bool {
			return videos[a].PublishedAt.After(videos[b].PublishedAt)
		})

		index := make([]YouTubeLookupVideo, 0, len(videos))
		for _, video := range videos {
			index = append(index, youtubeLookupVideo(video))
		}

		tenantCtx.CacheManager.SetGenericWithTTL(tenantCtx.TenantID, cacheKey, index, config.YouTubeUploadsIndexTTL)
		return index, nil
	})
	if err != nil {
		return nil, err
	}
	return v.([]YouTubeLookupVideo), nil
}

// dropUploadsIndex discards the cached uploads index, so the next lookup reads the
// channel from YouTube again.
func (s *YouTubeService) dropUploadsIndex(tenantCtx *tenant.Context) {
	tenantCtx.CacheManager.DeleteGeneric(tenantCtx.TenantID, youtubeUploadsCacheKey(tenantCtx))
}

func youtubeLookupVideo(video *YouTubeVideo) YouTubeLookupVideo {
	title := strings.TrimSpace(video.Title)
	if title == "" {
		title = video.ID
	}
	return YouTubeLookupVideo{
		VideoID:         video.ID,
		Title:           title,
		PublishedAt:     video.PublishedAt.Unix(),
		DurationSeconds: video.DurationSeconds,
		ThumbnailURL:    video.ThumbnailURL,
		PrivacyStatus:   video.PrivacyStatus,
		Embeddable:      video.Embeddable,
		LiveStatus:      video.LiveStatus,
		IsShort:         youtubeLooksLikeShort(video),
	}
}

func youtubeLookupMatchesFilter(video YouTubeLookupVideo, filter string) bool {
	switch filter {
	case "long":
		return !video.IsShort && video.LiveStatus == "none"
	case "short":
		return video.IsShort
	case "live":
		return video.LiveStatus == "live"
	case "upcoming":
		return video.LiveStatus == "upcoming"
	case "unlisted":
		return video.PrivacyStatus == "unlisted"
	default:
		return true
	}
}

// importedRefs maps each imported videoId to its youtube-video resource.
func (s *YouTubeService) importedRefs(tenantCtx *tenant.Context) (map[string]*YouTubeImportedRef, error) {
	nodes, err := s.resourceService.GetByCategory(tenantCtx, YouTubeVideoCategory)
	if err != nil {
		return nil, fmt.Errorf("failed to load youtube videos: %w", err)
	}
	refs := make(map[string]*YouTubeImportedRef, len(nodes))
	for _, node := range nodes {
		if videoID, ok := node.OptionsPayload["videoId"].(string); ok && videoID != "" {
			refs[videoID] = &YouTubeImportedRef{ResourceID: node.ID, Slug: node.Slug}
		}
	}
	return refs, nil
}

// ListVideos returns one page of the connected channel's uploads from the uploads
// index, filtered by a title substring and by kind. cursor is the offset of the page.
func (s *YouTubeService) ListVideos(tenantCtx *tenant.Context, queryStr, filter string, cursor int, refresh bool) (map[string]any, error) {
	index, err := s.UploadsIndex(tenantCtx, refresh)
	if err != nil {
		return nil, err
	}
	refs, err := s.importedRefs(tenantCtx)
	if err != nil {
		return nil, err
	}

	needle := strings.ToLower(strings.TrimSpace(queryStr))
	matches := make([]YouTubeLookupVideo, 0, len(index))
	for _, video := range index {
		if needle != "" && !strings.Contains(strings.ToLower(video.Title), needle) {
			continue
		}
		if !youtubeLookupMatchesFilter(video, filter) {
			continue
		}
		matches = append(matches, video)
	}

	if cursor < 0 || cursor > len(matches) {
		cursor = len(matches)
	}
	end := cursor + youtubeBatchSize
	if end > len(matches) {
		end = len(matches)
	}
	// The index is shared: the page is a copy before the imported refs are set on it.
	page := make([]YouTubeLookupVideo, end-cursor)
	copy(page, matches[cursor:end])
	now := time.Now()
	for i := range page {
		page[i].Imported = refs[page[i].VideoID]
		markNewUpload(&page[i], now)
	}

	nextCursor := ""
	if end < len(matches) {
		nextCursor = strconv.Itoa(end)
	}
	return map[string]any{
		"videos":     page,
		"total":      len(matches),
		"uploads":    len(index),
		"nextCursor": nextCursor,
	}, nil
}

// ResolveVideo looks up one video from a pasted URL or id (1 quota unit). It refuses a
// video that is not the connected channel's.
func (s *YouTubeService) ResolveVideo(ctx context.Context, tenantCtx *tenant.Context, input string) (*YouTubeLookupVideo, error) {
	videoID, err := ParseYouTubeVideoID(input)
	if err != nil {
		return nil, err
	}
	videos, err := s.FetchVideos(ctx, tenantCtx, []string{videoID})
	if err != nil {
		return nil, err
	}
	if len(videos) == 0 {
		return nil, ErrYouTubeVideoNotFound
	}
	if videos[0].ChannelID != tenantCtx.Config.YouTubeChannelID {
		return nil, ErrYouTubeOtherChannel
	}

	result := youtubeLookupVideo(videos[0])
	existing, err := s.resourceService.GetByYouTubeVideoID(tenantCtx, videoID)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		result.Imported = &YouTubeImportedRef{ResourceID: existing.ID, Slug: existing.Slug}
	}
	markNewUpload(&result, time.Now())
	return &result, nil
}

// YouTubeVideoSlug builds the slug set once at creation: "youtube-video-" + slugified
// title + the video id, lower-cased with "_" as "-". The id keeps two videos with the
// same title apart.
func YouTubeVideoSlug(title, videoID string) string {
	return youtubeResourceSlug(YouTubeVideoCategory, title, videoID)
}

// youtubeOneLiner is the first line of a video's description, on one line and at most
// 255 characters.
func youtubeOneLiner(description string) string {
	for _, line := range strings.Split(description, "\n") {
		line = strings.TrimSpace(youtubeSpacePattern.ReplaceAllString(line, " "))
		if line == "" {
			continue
		}
		if utf8.RuneCountInString(line) > youtubeOneLinerMaxLength {
			line = strings.TrimSpace(string([]rune(line)[:youtubeOneLinerMaxLength]))
		}
		return line
	}
	return ""
}

// TransformVideo converts a videos.list item into a youtube-video resource node holding
// only the fixed and system fields. The local fields are never part of it.
func (s *YouTubeService) TransformVideo(video *YouTubeVideo) *content.ResourceNode {
	category := YouTubeVideoCategory

	title := strings.TrimSpace(video.Title)
	if title == "" {
		title = video.ID
	}

	optionsPayload := map[string]any{
		"videoId":          video.ID,
		"youtubeData":      string(video.Raw),
		"publishedAt":      float64(video.PublishedAt.Unix()),
		"durationSeconds":  float64(video.DurationSeconds),
		"thumbnailUrl":     video.ThumbnailURL,
		"embeddable":       video.Embeddable,
		"privacyStatus":    video.PrivacyStatus,
		"liveStatus":       video.LiveStatus,
		"removedOnYouTube": false,
	}

	return &content.ResourceNode{
		Title:          title,
		Slug:           YouTubeVideoSlug(title, video.ID),
		CategorySlug:   &category,
		NodeType:       "Resource",
		OneLiner:       youtubeOneLiner(video.Description),
		OptionsPayload: optionsPayload,
	}
}

// UpsertVideoResource creates the youtube-video resource for a video, or updates the
// existing one found by videoId. The merge is non-destructive, as for Bunny and Shopify:
// an existing key absent from the incoming payload is kept, and incoming keys win. The
// slug, the oneliner and the action of an existing resource are kept; the title is
// YouTube's. seed holds the local fields set only when the resource is created. It
// reports "created", "updated" or "none" when nothing changed.
func (s *YouTubeService) UpsertVideoResource(tenantCtx *tenant.Context, resource *content.ResourceNode, seed map[string]any) (*content.ResourceNode, string, error) {
	videoID, ok := resource.OptionsPayload["videoId"].(string)
	if !ok || videoID == "" {
		return nil, "", fmt.Errorf("incoming youtube video resource missing required 'videoId' in optionsPayload")
	}

	existing, err := s.resourceService.GetByYouTubeVideoID(tenantCtx, videoID)
	if err != nil {
		return nil, "", err
	}

	category := YouTubeVideoCategory
	resource.CategorySlug = &category

	if existing != nil {
		// Cached resources are shared pointers: build a new node, never mutate existing.
		merged := make(map[string]any, len(existing.OptionsPayload)+len(resource.OptionsPayload))
		for k, v := range existing.OptionsPayload {
			merged[k] = v
		}
		for k, v := range resource.OptionsPayload {
			merged[k] = v
		}
		for _, field := range YouTubeVideoFixedFields {
			if v, found := existing.OptionsPayload[field]; found {
				merged[field] = v
			}
		}

		resource.ID = existing.ID
		resource.Slug = existing.Slug
		resource.OneLiner = existing.OneLiner
		resource.ActionLisp = existing.ActionLisp
		resource.OptionsPayload = merged

		if resource.Title == existing.Title && reflect.DeepEqual(merged, existing.OptionsPayload) {
			return existing, "none", nil
		}

		if err := s.resourceService.Update(tenantCtx, resource, nil); err != nil {
			return nil, "", fmt.Errorf("failed to update youtube video resource: %w", err)
		}
		s.logger.Content().Info("YouTube video resource updated", "tenantId", tenantCtx.TenantID, "videoId", videoID, "resourceId", resource.ID)
		return resource, "updated", nil
	}

	for k, v := range seed {
		resource.OptionsPayload[k] = v
	}
	if err := s.resourceService.Create(tenantCtx, resource, nil); err != nil {
		return nil, "", fmt.Errorf("failed to create youtube video resource: %w", err)
	}
	s.logger.Content().Info("YouTube video resource created", "tenantId", tenantCtx.TenantID, "videoId", videoID, "resourceId", resource.ID)
	return resource, "created", nil
}

// upsertFromYouTube transforms a fetched video and upserts its resource. group is set
// only on a resource this creates.
func (s *YouTubeService) upsertFromYouTube(tenantCtx *tenant.Context, video *YouTubeVideo, group string) (*content.ResourceNode, string, error) {
	seed := map[string]any{"isShort": youtubeLooksLikeShort(video)}
	if group != "" {
		seed["group"] = group
	}
	return s.UpsertVideoResource(tenantCtx, s.TransformVideo(video), seed)
}

// markRemovedOnYouTube flags a resource whose video YouTube no longer returns and
// empties its stored YouTube payload. It reports whether the resource changed.
func (s *YouTubeService) markRemovedOnYouTube(tenantCtx *tenant.Context, existing *content.ResourceNode) (*content.ResourceNode, bool, error) {
	if removed, _ := existing.OptionsPayload["removedOnYouTube"].(bool); removed {
		return existing, false, nil
	}

	// Cached resources are shared pointers: build a new node, never mutate existing.
	next := *existing
	next.OptionsPayload = make(map[string]any, len(existing.OptionsPayload)+1)
	for k, v := range existing.OptionsPayload {
		next.OptionsPayload[k] = v
	}
	next.OptionsPayload["removedOnYouTube"] = true
	next.OptionsPayload["youtubeData"] = ""

	if err := s.resourceService.Update(tenantCtx, &next, nil); err != nil {
		return nil, false, fmt.Errorf("failed to flag youtube video resource as removed: %w", err)
	}
	videoID, _ := existing.OptionsPayload["videoId"].(string)
	s.logger.Content().Info("YouTube video resource flagged as removed on YouTube", "tenantId", tenantCtx.TenantID, "videoId", videoID, "resourceId", existing.ID)
	return &next, true, nil
}

// ImportVideos creates or updates the youtube-video resources of the given videos of the
// connected channel. A private video will not play for visitors and is skipped, as is a
// video YouTube does not return or one from another channel.
func (s *YouTubeService) ImportVideos(ctx context.Context, tenantCtx *tenant.Context, videoIDs []string, group string) (*YouTubeImportResult, error) {
	result := &YouTubeImportResult{
		Imported: make([]*content.ResourceNode, 0, len(videoIDs)),
		Skipped:  make([]YouTubeSkippedVideo, 0),
	}

	ids := make([]string, 0, len(videoIDs))
	seen := make(map[string]struct{}, len(videoIDs))
	for _, raw := range videoIDs {
		id := strings.TrimSpace(raw)
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		if !youtubeVideoIDPattern.MatchString(id) {
			result.Skipped = append(result.Skipped, YouTubeSkippedVideo{VideoID: id, Reason: "Not a YouTube video ID"})
			continue
		}
		ids = append(ids, id)
	}

	videos, err := s.FetchVideos(ctx, tenantCtx, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*YouTubeVideo, len(videos))
	for _, video := range videos {
		byID[video.ID] = video
	}

	group = strings.TrimSpace(group)
	for _, id := range ids {
		video, found := byID[id]
		switch {
		case !found:
			result.Skipped = append(result.Skipped, YouTubeSkippedVideo{VideoID: id, Reason: "YouTube did not return this video"})
			continue
		case video.ChannelID != tenantCtx.Config.YouTubeChannelID:
			result.Skipped = append(result.Skipped, YouTubeSkippedVideo{VideoID: id, Reason: youtubeSkipOtherChannel})
			continue
		case video.PrivacyStatus == "private":
			result.Skipped = append(result.Skipped, YouTubeSkippedVideo{VideoID: id, Reason: youtubeSkipPrivate})
			continue
		}

		node, _, err := s.upsertFromYouTube(tenantCtx, video, group)
		if err != nil {
			return nil, err
		}
		result.Imported = append(result.Imported, node)
	}
	return result, nil
}

// SyncVideo refreshes one imported video's resource from one videos.list call (1 quota
// unit). A video YouTube no longer returns is flagged as removed.
func (s *YouTubeService) SyncVideo(ctx context.Context, tenantCtx *tenant.Context, videoID string) (*content.ResourceNode, error) {
	if !youtubeVideoIDPattern.MatchString(videoID) {
		return nil, ErrYouTubeInvalidVideoRef
	}
	existing, err := s.resourceService.GetByYouTubeVideoID(tenantCtx, videoID)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, ErrYouTubeVideoNotImported
	}

	videos, err := s.FetchVideos(ctx, tenantCtx, []string{videoID})
	if err != nil {
		return nil, err
	}
	if len(videos) == 0 {
		node, _, err := s.markRemovedOnYouTube(tenantCtx, existing)
		return node, err
	}
	node, _, err := s.upsertFromYouTube(tenantCtx, videos[0], "")
	return node, err
}

// ReconcileAll refreshes every stored youtube-video resource from YouTube, in
// videos.list calls of at most 50 ids, and then brings every stored youtube-playlist
// resource and its membership in step (see ReconcilePlaylists). A video YouTube no
// longer returns is flagged as removed; one that went private or had embedding turned
// off keeps its resource and its fields flip. It returns how many video resources were
// checked, changed and flagged, and how many playlists were checked.
func (s *YouTubeService) ReconcileAll(ctx context.Context, tenantCtx *tenant.Context) (int, int, int, int, error) {
	nodes, err := s.resourceService.GetByCategory(tenantCtx, YouTubeVideoCategory)
	if err != nil {
		return 0, 0, 0, 0, fmt.Errorf("failed to load youtube videos: %w", err)
	}

	ids := make([]string, 0, len(nodes))
	nodeByID := make(map[string]*content.ResourceNode, len(nodes))
	for _, node := range nodes {
		if videoID, ok := node.OptionsPayload["videoId"].(string); ok && videoID != "" {
			ids = append(ids, videoID)
			nodeByID[videoID] = node
		}
	}
	updated := 0
	removed := 0
	if len(ids) == 0 {
		// Nothing to fetch, but the grant is still checked, so access removed at Google
		// is noticed while no video is imported.
		if _, err := s.ensureAccessToken(ctx, tenantCtx, false); err != nil {
			return 0, 0, 0, 0, err
		}
	} else {
		updated, removed, _, err = s.refreshNodes(ctx, tenantCtx, ids, nodeByID)
		if err != nil {
			return 0, 0, 0, 0, err
		}
	}

	playlists, _, _, err := s.ReconcilePlaylists(ctx, tenantCtx)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	return len(ids), updated, removed, playlists, nil
}

// refreshNodes refreshes the given stored youtube-video resources from YouTube, in
// videos.list calls of at most 50 ids. A video YouTube no longer returns is flagged as
// removed. nodeByID holds the resource of every id. It returns how many resources
// changed, how many were flagged and how many could not be stored.
func (s *YouTubeService) refreshNodes(ctx context.Context, tenantCtx *tenant.Context, ids []string, nodeByID map[string]*content.ResourceNode) (int, int, int, error) {
	videos, err := s.FetchVideos(ctx, tenantCtx, ids)
	if err != nil {
		return 0, 0, 0, err
	}
	byID := make(map[string]*YouTubeVideo, len(videos))
	for _, video := range videos {
		byID[video.ID] = video
	}

	updated := 0
	removed := 0
	failed := 0
	for _, id := range ids {
		video, found := byID[id]
		if !found {
			_, changed, err := s.markRemovedOnYouTube(tenantCtx, nodeByID[id])
			if err != nil {
				failed++
				s.logger.System().Error("Failed to flag removed youtube video", "error", err, "tenantId", tenantCtx.TenantID, "videoId", id)
			} else if changed {
				removed++
			}
			continue
		}

		_, op, err := s.upsertFromYouTube(tenantCtx, video, "")
		if err != nil {
			failed++
			s.logger.System().Error("Failed to refresh youtube video", "error", err, "tenantId", tenantCtx.TenantID, "videoId", id)
			continue
		}
		if op != "none" {
			updated++
		}
	}
	return updated, removed, failed, nil
}

// CountVideoResources returns how many youtube-video resources the tenant holds.
func (s *YouTubeService) CountVideoResources(tenantCtx *tenant.Context) (int, error) {
	nodes, err := s.resourceService.GetByCategory(tenantCtx, YouTubeVideoCategory)
	if err != nil {
		return 0, fmt.Errorf("failed to load youtube videos: %w", err)
	}
	return len(nodes), nil
}

// YouTubePurgeDeadline returns when the tenant's imported videos are deleted because
// access to the channel was removed at Google: YouTubeRevokedPurgeAfter after the
// revocation was noticed. ok is false while no deletion is pending.
func YouTubePurgeDeadline(cfg *tenant.Config) (time.Time, bool) {
	if cfg == nil || cfg.YouTubeDisconnectedAt == "" {
		return time.Time{}, false
	}
	disconnectedAt, err := time.Parse(time.RFC3339, cfg.YouTubeDisconnectedAt)
	if err != nil {
		return time.Time{}, false
	}
	return disconnectedAt.Add(config.YouTubeRevokedPurgeAfter), true
}

// deleteStoredYouTubeResources deletes every youtube-video resource and then every
// youtube-playlist resource. It returns how many video resources it deleted.
func (s *YouTubeService) deleteStoredYouTubeResources(tenantCtx *tenant.Context) (int, error) {
	deleted := 0
	// The videos go first, so deleting a playlist finds no video left to correct.
	for _, category := range []string{YouTubeVideoCategory, YouTubePlaylistCategory} {
		nodes, err := s.resourceService.GetByCategory(tenantCtx, category)
		if err != nil {
			return deleted, fmt.Errorf("failed to load %s resources: %w", category, err)
		}
		// GetByCategory returns cached pointers: collect the ids before deleting.
		ids := make([]string, 0, len(nodes))
		for _, node := range nodes {
			ids = append(ids, node.ID)
		}
		for _, id := range ids {
			if err := s.resourceService.Delete(tenantCtx, id); err != nil {
				return deleted, fmt.Errorf("failed to delete %s resource %s: %w", category, id, err)
			}
			if category == YouTubeVideoCategory {
				deleted++
			}
		}
	}
	return deleted, nil
}

// deleteStoredYouTubeData deletes every youtube-video and youtube-playlist resource,
// then clears the YouTube slot, the channel keys, the privacy acceptance,
// YOUTUBE_DISCONNECTED_AT, the push subscription keys and the Settings in one save.
// Nothing is cleared when a delete fails. It returns how many video resources it deleted.
func (s *YouTubeService) deleteStoredYouTubeData(tenantCtx *tenant.Context) (int, error) {
	deleted, err := s.deleteStoredYouTubeResources(tenantCtx)
	if err != nil {
		return deleted, err
	}

	tenantCtx.Config.YouTubeAccessToken = ""
	tenantCtx.Config.YouTubeRefreshToken = ""
	tenantCtx.Config.YouTubeTokenExpiry = ""
	tenantCtx.Config.YouTubeChannelID = ""
	tenantCtx.Config.YouTubeUploadsPlaylist = ""
	tenantCtx.Config.YouTubeChannelTitle = ""
	tenantCtx.Config.YouTubeChannelAvatar = ""
	tenantCtx.Config.YouTubePrivacyAccepted = false
	tenantCtx.Config.YouTubeDisconnectedAt = ""
	tenantCtx.Config.YouTubeHubSecret = ""
	tenantCtx.Config.YouTubeWebhookBase = ""
	tenantCtx.Config.YouTubeWebSubExpiresAt = ""
	tenantCtx.Config.YouTubeWebSubLastNotice = ""
	tenantCtx.Config.YouTubeAutoImport = false
	tenantCtx.Config.YouTubeAutoImportGroup = ""
	tenantCtx.Config.YouTubeTrackBroadcasts = false
	if err := s.configService.SaveAdvancedConfig(tenantCtx); err != nil {
		return deleted, fmt.Errorf("failed to clear the stored youtube connection: %w", err)
	}
	return deleted, nil
}

// Disconnect is Disconnect YouTube: it deletes every imported video at once, ends the
// push subscription, revokes the token at Google and clears everything stored about the
// channel, including the privacy acceptance, so connecting again starts from the beginning.
func (s *YouTubeService) Disconnect(ctx context.Context, tenantCtx *tenant.Context) (int, error) {
	token := tenantCtx.Config.YouTubeRefreshToken
	calendarConnected := tenantCtx.Config.GoogleRefreshToken != ""
	webhookBase := tenantCtx.Config.YouTubeWebhookBase
	channelID := tenantCtx.Config.YouTubeChannelID

	deleted, err := s.deleteStoredYouTubeData(tenantCtx)
	if err != nil {
		return deleted, err
	}

	if webhookBase != "" && channelID != "" {
		if err := s.unsubscribe(ctx, tenantCtx.TenantID, webhookBase, channelID); err != nil {
			s.logger.System().Warn("Failed to end the YouTube push subscription", "tenantId", tenantCtx.TenantID, "error", err)
		}
	}

	// YouTube's Developer Policies have the token revoked when the owner disconnects.
	// Google revokes every scope the Google account granted to the project, which would
	// take a connected Calendar on the same account with it, so with the calendar slot
	// in use the token is only discarded.
	if token != "" && !calendarConnected {
		if err := s.oauthService.RevokeToken(ctx, token); err != nil {
			s.logger.System().Warn("Failed to revoke YouTube token at Google", "tenantId", tenantCtx.TenantID, "error", err)
		}
	}
	return deleted, nil
}

// PurgeIfDue deletes everything stored about the channel once access has been gone at
// Google for YouTubeRevokedPurgeAfter. It returns how many resources it deleted.
func (s *YouTubeService) PurgeIfDue(tenantCtx *tenant.Context, now time.Time) (int, error) {
	deadline, pending := YouTubePurgeDeadline(tenantCtx.Config)
	if !pending || now.Before(deadline) {
		return 0, nil
	}
	return s.deleteStoredYouTubeData(tenantCtx)
}
