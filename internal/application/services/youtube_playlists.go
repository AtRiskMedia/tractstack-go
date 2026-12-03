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

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

const (
	// YouTubePlaylistCategory is the knownResources category holding one resource per
	// imported YouTube playlist.
	YouTubePlaylistCategory = "youtube-playlist"

	// YouTubeVideoPlaylistField is the optionsPayload field of a youtube-video resource
	// that names the imported playlist the video belongs to, by the playlist resource's
	// slug. Only the playlist sync writes it; editor writes can never change it.
	YouTubeVideoPlaylistField = "playlist"

	youtubePlaylistParts     = "snippet,contentDetails,status"
	youtubePlaylistItemParts = "snippet,contentDetails,status"
)

// YouTubePlaylistFixedFields are set once at creation and never change afterwards.
var YouTubePlaylistFixedFields = []string{"playlistId"}

// YouTubePlaylistSystemFields are the optionsPayload fields of a youtube-playlist
// resource that Go owns. Sync overwrites them; editor writes can never change them.
var YouTubePlaylistSystemFields = []string{
	"youtubeData",
	"itemCount",
	"thumbnailUrl",
	"privacyStatus",
	"removedOnYouTube",
}

var (
	// ErrYouTubeInvalidPlaylistRef means the given value is not a playlist id.
	ErrYouTubeInvalidPlaylistRef = errors.New("that is not a YouTube playlist ID")
	// ErrYouTubePlaylistNotFound means YouTube returned no playlist for the id.
	ErrYouTubePlaylistNotFound = errors.New("YouTube has no playlist with that ID, or it is not visible to the connected channel")
	// ErrYouTubePlaylistOtherChannel means the playlist is not one of the connected channel's.
	ErrYouTubePlaylistOtherChannel = errors.New("that playlist belongs to another channel")
	// ErrYouTubePlaylistPrivate means the playlist is private on YouTube.
	ErrYouTubePlaylistPrivate = errors.New("private playlists cannot be imported: make the playlist public or unlisted on YouTube first")

	youtubePlaylistIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{2,128}$`)
)

// YouTubePlaylist is one item of a playlists.list response, with the fields Go uses
// decoded and the whole item kept as Raw.
type YouTubePlaylist struct {
	ID            string
	Title         string
	Description   string
	ChannelID     string
	ThumbnailURL  string
	PrivacyStatus string
	ItemCount     int
	Raw           json.RawMessage
}

// YouTubeLookupPlaylist is one of the connected channel's playlists as the Playlists
// tab shows it.
type YouTubeLookupPlaylist struct {
	PlaylistID    string              `json:"playlistId"`
	Title         string              `json:"title"`
	ThumbnailURL  string              `json:"thumbnailUrl"`
	PrivacyStatus string              `json:"privacyStatus"`
	ItemCount     int                 `json:"itemCount"`
	Imported      *YouTubeImportedRef `json:"imported"`
}

// youtubePlaylistMember is one item of a playlistItems.list response.
type youtubePlaylistMember struct {
	VideoID        string
	OwnerChannelID string
	PrivacyStatus  string
	Position       int
}

// youtubePlaylistData is what a youtube-playlist resource keeps in youtubeData: the
// playlists.list item and every member's video id, in playlist order.
type youtubePlaylistData struct {
	Playlist json.RawMessage `json:"playlist"`
	VideoIDs []string        `json:"videoIds"`
}

func decodeYouTubePlaylist(raw json.RawMessage) (*YouTubePlaylist, error) {
	var item struct {
		ID      string `json:"id"`
		Snippet struct {
			ChannelID   string `json:"channelId"`
			Title       string `json:"title"`
			Description string `json:"description"`
			Thumbnails  map[string]struct {
				URL string `json:"url"`
			} `json:"thumbnails"`
		} `json:"snippet"`
		Status struct {
			PrivacyStatus string `json:"privacyStatus"`
		} `json:"status"`
		ContentDetails struct {
			ItemCount int `json:"itemCount"`
		} `json:"contentDetails"`
	}
	if err := json.Unmarshal(raw, &item); err != nil {
		return nil, fmt.Errorf("failed to decode youtube playlist: %w", err)
	}
	if item.ID == "" {
		return nil, fmt.Errorf("youtube returned a playlist without an id")
	}

	playlist := &YouTubePlaylist{
		ID:            item.ID,
		Title:         item.Snippet.Title,
		Description:   item.Snippet.Description,
		ChannelID:     item.Snippet.ChannelID,
		PrivacyStatus: item.Status.PrivacyStatus,
		ItemCount:     item.ContentDetails.ItemCount,
		Raw:           raw,
	}
	// medium is 320x180; high and default are 4:3 and letterboxed.
	for _, size := range []string{"medium", "high", "default"} {
		if thumb, ok := item.Snippet.Thumbnails[size]; ok && thumb.URL != "" {
			playlist.ThumbnailURL = thumb.URL
			break
		}
	}
	return playlist, nil
}

func youtubePlaylistTitle(playlist *YouTubePlaylist) string {
	if title := strings.TrimSpace(playlist.Title); title != "" {
		return title
	}
	return playlist.ID
}

// importedPlaylistRefs maps each imported playlistId to its youtube-playlist resource.
func (s *YouTubeService) importedPlaylistRefs(tenantCtx *tenant.Context) (map[string]*YouTubeImportedRef, error) {
	nodes, err := s.resourceService.GetByCategory(tenantCtx, YouTubePlaylistCategory)
	if err != nil {
		return nil, fmt.Errorf("failed to load youtube playlists: %w", err)
	}
	refs := make(map[string]*YouTubeImportedRef, len(nodes))
	for _, node := range nodes {
		if playlistID, ok := node.OptionsPayload["playlistId"].(string); ok && playlistID != "" {
			refs[playlistID] = &YouTubeImportedRef{ResourceID: node.ID, Slug: node.Slug}
		}
	}
	return refs, nil
}

// ListPlaylists returns one page of the connected channel's playlists from
// playlists.list?mine=true (1 quota unit). pageToken is YouTube's own page token, empty
// for the first page.
func (s *YouTubeService) ListPlaylists(ctx context.Context, tenantCtx *tenant.Context, pageToken string) (map[string]any, error) {
	query := url.Values{}
	query.Set("part", youtubePlaylistParts)
	query.Set("mine", "true")
	query.Set("maxResults", strconv.Itoa(youtubeBatchSize))
	if pageToken != "" {
		query.Set("pageToken", pageToken)
	}

	var resp struct {
		NextPageToken string `json:"nextPageToken"`
		PageInfo      struct {
			TotalResults int `json:"totalResults"`
		} `json:"pageInfo"`
		Items []json.RawMessage `json:"items"`
	}
	if err := s.Get(ctx, tenantCtx, "playlists", query, &resp); err != nil {
		return nil, err
	}

	refs, err := s.importedPlaylistRefs(tenantCtx)
	if err != nil {
		return nil, err
	}

	playlists := make([]YouTubeLookupPlaylist, 0, len(resp.Items))
	for _, raw := range resp.Items {
		playlist, err := decodeYouTubePlaylist(raw)
		if err != nil {
			return nil, err
		}
		playlists = append(playlists, YouTubeLookupPlaylist{
			PlaylistID:    playlist.ID,
			Title:         youtubePlaylistTitle(playlist),
			ThumbnailURL:  playlist.ThumbnailURL,
			PrivacyStatus: playlist.PrivacyStatus,
			ItemCount:     playlist.ItemCount,
			Imported:      refs[playlist.ID],
		})
	}

	return map[string]any{
		"playlists":  playlists,
		"total":      resp.PageInfo.TotalResults,
		"nextCursor": resp.NextPageToken,
	}, nil
}

// FetchPlaylists returns the playlists YouTube has for the given ids, from
// playlists.list calls of at most 50 ids (1 quota unit each). An id YouTube does not
// return is simply absent.
func (s *YouTubeService) FetchPlaylists(ctx context.Context, tenantCtx *tenant.Context, ids []string) ([]*YouTubePlaylist, error) {
	playlists := make([]*YouTubePlaylist, 0, len(ids))
	for i := 0; i < len(ids); i += youtubeBatchSize {
		end := i + youtubeBatchSize
		if end > len(ids) {
			end = len(ids)
		}

		query := url.Values{}
		query.Set("part", youtubePlaylistParts)
		query.Set("id", strings.Join(ids[i:end], ","))
		query.Set("maxResults", strconv.Itoa(youtubeBatchSize))

		var resp struct {
			Items []json.RawMessage `json:"items"`
		}
		if err := s.Get(ctx, tenantCtx, "playlists", query, &resp); err != nil {
			return nil, err
		}
		for _, raw := range resp.Items {
			playlist, err := decodeYouTubePlaylist(raw)
			if err != nil {
				return nil, err
			}
			playlists = append(playlists, playlist)
		}
	}
	return playlists, nil
}

// orderPlaylistMembers puts a playlist's items in playlist order and drops items with
// no usable video id and the later copies of a video that is in the playlist twice.
// Google states no order for a playlistItems.list response, so the order is each item's
// position.
func orderPlaylistMembers(members []youtubePlaylistMember) []youtubePlaylistMember {
	sorted := make([]youtubePlaylistMember, len(members))
	copy(sorted, members)
	sort.SliceStable(sorted, func(a, b int) bool {
		return sorted[a].Position < sorted[b].Position
	})

	ordered := make([]youtubePlaylistMember, 0, len(sorted))
	seen := make(map[string]struct{}, len(sorted))
	for _, member := range sorted {
		if !youtubeVideoIDPattern.MatchString(member.VideoID) {
			continue
		}
		if _, dup := seen[member.VideoID]; dup {
			continue
		}
		seen[member.VideoID] = struct{}{}
		ordered = append(ordered, member)
	}
	return ordered
}

// FetchPlaylistMembers returns every item of a playlist in playlist order, from
// playlistItems.list calls of 50 items (1 quota unit each). A playlist YouTube does not
// have returns ErrYouTubePlaylistNotFound.
func (s *YouTubeService) FetchPlaylistMembers(ctx context.Context, tenantCtx *tenant.Context, playlistID string) ([]youtubePlaylistMember, error) {
	members := make([]youtubePlaylistMember, 0)
	pageToken := ""
	for {
		query := url.Values{}
		query.Set("part", youtubePlaylistItemParts)
		query.Set("playlistId", playlistID)
		query.Set("maxResults", strconv.Itoa(youtubeBatchSize))
		if pageToken != "" {
			query.Set("pageToken", pageToken)
		}

		var resp struct {
			NextPageToken string `json:"nextPageToken"`
			Items         []struct {
				Snippet struct {
					Position            int    `json:"position"`
					VideoOwnerChannelID string `json:"videoOwnerChannelId"`
					ResourceID          struct {
						VideoID string `json:"videoId"`
					} `json:"resourceId"`
				} `json:"snippet"`
				ContentDetails struct {
					VideoID string `json:"videoId"`
				} `json:"contentDetails"`
				Status struct {
					PrivacyStatus string `json:"privacyStatus"`
				} `json:"status"`
			} `json:"items"`
		}
		if err := s.Get(ctx, tenantCtx, "playlistItems", query, &resp); err != nil {
			var apiErr *youtubeAPIError
			if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
				return nil, ErrYouTubePlaylistNotFound
			}
			return nil, err
		}
		for _, item := range resp.Items {
			videoID := item.ContentDetails.VideoID
			if videoID == "" {
				videoID = item.Snippet.ResourceID.VideoID
			}
			members = append(members, youtubePlaylistMember{
				VideoID:        videoID,
				OwnerChannelID: item.Snippet.VideoOwnerChannelID,
				PrivacyStatus:  item.Status.PrivacyStatus,
				Position:       item.Snippet.Position,
			})
		}
		if resp.NextPageToken == "" {
			break
		}
		pageToken = resp.NextPageToken
	}
	return orderPlaylistMembers(members), nil
}

// playlistMemberSkipReason says why a playlist item cannot be imported, from what the
// item itself tells: a private video, or a video of another channel. It is empty for an
// item that can be tried. A deleted video carries no owner and is left to the import,
// which reports that YouTube did not return it.
func playlistMemberSkipReason(member youtubePlaylistMember, channelID string) string {
	if member.PrivacyStatus == "private" {
		return youtubeSkipPrivate
	}
	if member.OwnerChannelID != "" && member.OwnerChannelID != channelID {
		return youtubeSkipOtherChannel
	}
	return ""
}

// ListPlaylistVideos returns one page of a playlist's videos in playlist order, in the
// shape of the uploads lookup. It reads the playlist's items (1 quota unit per 50) and
// the videos of the page (1 unit). cursor is the offset of the page. A member YouTube
// does not return is left out.
func (s *YouTubeService) ListPlaylistVideos(ctx context.Context, tenantCtx *tenant.Context, playlistID string, cursor int) (map[string]any, error) {
	if !youtubePlaylistIDPattern.MatchString(playlistID) {
		return nil, ErrYouTubeInvalidPlaylistRef
	}
	members, err := s.FetchPlaylistMembers(ctx, tenantCtx, playlistID)
	if err != nil {
		return nil, err
	}

	if cursor < 0 || cursor > len(members) {
		cursor = len(members)
	}
	end := cursor + youtubeBatchSize
	if end > len(members) {
		end = len(members)
	}
	ids := make([]string, 0, end-cursor)
	for _, member := range members[cursor:end] {
		ids = append(ids, member.VideoID)
	}

	videos, err := s.FetchVideos(ctx, tenantCtx, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*YouTubeVideo, len(videos))
	for _, video := range videos {
		byID[video.ID] = video
	}
	refs, err := s.importedRefs(tenantCtx)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	page := make([]YouTubeLookupVideo, 0, len(ids))
	for _, id := range ids {
		video, found := byID[id]
		if !found {
			continue
		}
		item := youtubeLookupVideo(video)
		item.OtherChannel = video.ChannelID != tenantCtx.Config.YouTubeChannelID
		item.Imported = refs[id]
		if !item.OtherChannel {
			markNewUpload(&item, now)
		}
		page = append(page, item)
	}

	nextCursor := ""
	if end < len(members) {
		nextCursor = strconv.Itoa(end)
	}
	return map[string]any{
		"videos":     page,
		"total":      len(members),
		"uploads":    len(members),
		"nextCursor": nextCursor,
	}, nil
}

// youtubeResourceSlug builds the slug a YouTube resource gets once, at creation: the
// category, the slugified title and the YouTube id, lower-cased with "_" as "-". The id
// keeps two resources with the same title apart.
func youtubeResourceSlug(category, title, id string) string {
	idPart := strings.ReplaceAll(strings.ToLower(id), "_", "-")
	parts := []string{category}
	if titleSlug := strings.Trim(slugifyBunnyTitle(title), "-"); titleSlug != "" {
		parts = append(parts, titleSlug)
	}
	parts = append(parts, idPart)
	return strings.Trim(bunnySlugHyphenPattern.ReplaceAllString(strings.Join(parts, "-"), "-"), "-")
}

// YouTubePlaylistSlug builds the slug set once at creation: "youtube-playlist-" +
// slugified title + the playlist id.
func YouTubePlaylistSlug(title, playlistID string) string {
	return youtubeResourceSlug(YouTubePlaylistCategory, title, playlistID)
}

// TransformPlaylist converts a playlists.list item and the playlist's member video ids,
// in playlist order, into a youtube-playlist resource node holding the fixed and system
// fields.
func (s *YouTubeService) TransformPlaylist(playlist *YouTubePlaylist, videoIDs []string) (*content.ResourceNode, error) {
	category := YouTubePlaylistCategory
	title := youtubePlaylistTitle(playlist)

	if videoIDs == nil {
		videoIDs = []string{}
	}
	data, err := json.Marshal(youtubePlaylistData{Playlist: playlist.Raw, VideoIDs: videoIDs})
	if err != nil {
		return nil, fmt.Errorf("failed to encode youtube playlist %s: %w", playlist.ID, err)
	}

	optionsPayload := map[string]any{
		"playlistId":       playlist.ID,
		"youtubeData":      string(data),
		"itemCount":        float64(playlist.ItemCount),
		"thumbnailUrl":     playlist.ThumbnailURL,
		"privacyStatus":    playlist.PrivacyStatus,
		"removedOnYouTube": false,
	}

	return &content.ResourceNode{
		Title:          title,
		Slug:           YouTubePlaylistSlug(title, playlist.ID),
		CategorySlug:   &category,
		NodeType:       "Resource",
		OneLiner:       youtubeOneLiner(playlist.Description),
		OptionsPayload: optionsPayload,
	}, nil
}

// UpsertPlaylistResource creates the youtube-playlist resource for a playlist, or
// updates the existing one found by playlistId, with the same non-destructive merge as
// UpsertVideoResource. The slug, the oneliner and the action of an existing resource are
// kept; the title is YouTube's. It reports "created", "updated" or "none" when nothing
// changed.
func (s *YouTubeService) UpsertPlaylistResource(tenantCtx *tenant.Context, resource *content.ResourceNode) (*content.ResourceNode, string, error) {
	playlistID, ok := resource.OptionsPayload["playlistId"].(string)
	if !ok || playlistID == "" {
		return nil, "", fmt.Errorf("incoming youtube playlist resource missing required 'playlistId' in optionsPayload")
	}

	existing, err := s.resourceService.GetByYouTubePlaylistID(tenantCtx, playlistID)
	if err != nil {
		return nil, "", err
	}

	category := YouTubePlaylistCategory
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
		for _, field := range YouTubePlaylistFixedFields {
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
			return nil, "", fmt.Errorf("failed to update youtube playlist resource: %w", err)
		}
		s.logger.Content().Info("YouTube playlist resource updated", "tenantId", tenantCtx.TenantID, "playlistId", playlistID, "resourceId", resource.ID)
		return resource, "updated", nil
	}

	if err := s.resourceService.Create(tenantCtx, resource, nil); err != nil {
		return nil, "", fmt.Errorf("failed to create youtube playlist resource: %w", err)
	}
	s.logger.Content().Info("YouTube playlist resource created", "tenantId", tenantCtx.TenantID, "playlistId", playlistID, "resourceId", resource.ID)
	return resource, "created", nil
}

// planPlaylistMembership decides which videos' playlist field one sync of a playlist
// writes. memberIDs are the playlist's member video ids; stored maps each imported
// videoId to the playlist slug its resource carries, empty for none. A member with no
// playlist is assigned this one; a member that already belongs to another imported
// playlist keeps it. A video carrying this playlist's slug that is no longer a member
// is cleared.
func planPlaylistMembership(slug string, memberIDs []string, stored map[string]string) (assign, clear []string) {
	assign = make([]string, 0)
	clear = make([]string, 0)

	members := make(map[string]struct{}, len(memberIDs))
	for _, videoID := range memberIDs {
		members[videoID] = struct{}{}
		if current, imported := stored[videoID]; imported && current == "" {
			assign = append(assign, videoID)
		}
	}
	for videoID, current := range stored {
		if current != slug {
			continue
		}
		if _, member := members[videoID]; !member {
			clear = append(clear, videoID)
		}
	}
	sort.Strings(clear)
	return assign, clear
}

// syncPlaylist brings one playlist's resource and its videos in step with YouTube: the
// playlist resource is created or updated with its member order, members that are not
// imported yet are imported, and the playlist field of the videos is corrected to match
// the membership. It returns the playlist resource, what the upsert did, and the videos
// it imported and left out.
func (s *YouTubeService) syncPlaylist(ctx context.Context, tenantCtx *tenant.Context, playlist *YouTubePlaylist) (*content.ResourceNode, string, *YouTubeImportResult, error) {
	members, err := s.FetchPlaylistMembers(ctx, tenantCtx, playlist.ID)
	if err != nil {
		return nil, "", nil, err
	}
	memberIDs := make([]string, 0, len(members))
	for _, member := range members {
		memberIDs = append(memberIDs, member.VideoID)
	}

	incoming, err := s.TransformPlaylist(playlist, memberIDs)
	if err != nil {
		return nil, "", nil, err
	}
	node, op, err := s.UpsertPlaylistResource(tenantCtx, incoming)
	if err != nil {
		return nil, "", nil, err
	}

	imported, err := s.importedRefs(tenantCtx)
	if err != nil {
		return nil, "", nil, err
	}
	result := &YouTubeImportResult{
		Imported: make([]*content.ResourceNode, 0),
		Skipped:  make([]YouTubeSkippedVideo, 0),
	}
	toImport := make([]string, 0)
	for _, member := range members {
		if _, found := imported[member.VideoID]; found {
			continue
		}
		if reason := playlistMemberSkipReason(member, tenantCtx.Config.YouTubeChannelID); reason != "" {
			result.Skipped = append(result.Skipped, YouTubeSkippedVideo{VideoID: member.VideoID, Reason: reason})
			continue
		}
		toImport = append(toImport, member.VideoID)
	}
	if len(toImport) > 0 {
		importResult, err := s.ImportVideos(ctx, tenantCtx, toImport, "")
		if err != nil {
			return nil, "", nil, err
		}
		result.Imported = importResult.Imported
		result.Skipped = append(result.Skipped, importResult.Skipped...)
	}

	videos, err := s.resourceService.GetByCategory(tenantCtx, YouTubeVideoCategory)
	if err != nil {
		return nil, "", nil, fmt.Errorf("failed to load youtube videos: %w", err)
	}
	stored := make(map[string]string, len(videos))
	nodeByID := make(map[string]*content.ResourceNode, len(videos))
	for _, video := range videos {
		if videoID, ok := video.OptionsPayload["videoId"].(string); ok && videoID != "" {
			current, _ := video.OptionsPayload[YouTubeVideoPlaylistField].(string)
			stored[videoID] = current
			nodeByID[videoID] = video
		}
	}

	assign, clear := planPlaylistMembership(node.Slug, memberIDs, stored)
	for _, videoID := range assign {
		if err := s.resourceService.SetYouTubeVideoPlaylist(tenantCtx, nodeByID[videoID], node.Slug); err != nil {
			return nil, "", nil, err
		}
	}
	for _, videoID := range clear {
		if err := s.resourceService.SetYouTubeVideoPlaylist(tenantCtx, nodeByID[videoID], ""); err != nil {
			return nil, "", nil, err
		}
	}

	return node, op, result, nil
}

// ImportPlaylist creates or updates the youtube-playlist resource of one of the
// connected channel's playlists, imports its member videos and sets their playlist
// field. Importing an imported playlist again re-syncs it. A private playlist is
// refused unless it is already imported.
func (s *YouTubeService) ImportPlaylist(ctx context.Context, tenantCtx *tenant.Context, playlistID string) (*YouTubeImportResult, error) {
	playlistID = strings.TrimSpace(playlistID)
	if !youtubePlaylistIDPattern.MatchString(playlistID) {
		return nil, ErrYouTubeInvalidPlaylistRef
	}

	playlists, err := s.FetchPlaylists(ctx, tenantCtx, []string{playlistID})
	if err != nil {
		return nil, err
	}
	if len(playlists) == 0 {
		return nil, ErrYouTubePlaylistNotFound
	}
	playlist := playlists[0]
	if playlist.ChannelID != tenantCtx.Config.YouTubeChannelID {
		return nil, ErrYouTubePlaylistOtherChannel
	}
	if playlist.PrivacyStatus == "private" {
		existing, err := s.resourceService.GetByYouTubePlaylistID(tenantCtx, playlistID)
		if err != nil {
			return nil, err
		}
		if existing == nil {
			return nil, ErrYouTubePlaylistPrivate
		}
	}

	node, _, result, err := s.syncPlaylist(ctx, tenantCtx, playlist)
	if err != nil {
		return nil, err
	}
	result.Playlist = node
	return result, nil
}

// markPlaylistRemovedOnYouTube flags a playlist resource whose playlist YouTube no
// longer returns, empties its stored YouTube payload and clears the playlist field of
// its videos. It reports whether the resource changed.
func (s *YouTubeService) markPlaylistRemovedOnYouTube(tenantCtx *tenant.Context, existing *content.ResourceNode) (bool, error) {
	if removed, _ := existing.OptionsPayload["removedOnYouTube"].(bool); removed {
		return false, nil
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
		return false, fmt.Errorf("failed to flag youtube playlist resource as removed: %w", err)
	}
	if _, err := s.resourceService.ClearYouTubeVideoPlaylist(tenantCtx, existing.Slug); err != nil {
		return false, err
	}
	playlistID, _ := existing.OptionsPayload["playlistId"].(string)
	s.logger.Content().Info("YouTube playlist resource flagged as removed on YouTube", "tenantId", tenantCtx.TenantID, "playlistId", playlistID, "resourceId", existing.ID)
	return true, nil
}

// ReconcilePlaylists brings every stored youtube-playlist resource in step with
// YouTube: one playlists.list call per 50 playlists, then each playlist's items. A
// playlist YouTube no longer returns is flagged as removed. A playlist that cannot be
// read is logged and left as it is; a revoked grant stops the pass. It returns how many
// playlists were checked, changed and flagged.
func (s *YouTubeService) ReconcilePlaylists(ctx context.Context, tenantCtx *tenant.Context) (int, int, int, error) {
	cached, err := s.resourceService.GetByCategory(tenantCtx, YouTubePlaylistCategory)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("failed to load youtube playlists: %w", err)
	}

	// GetByCategory returns cached pointers: keep an own list while resources are written.
	nodes := make([]*content.ResourceNode, 0, len(cached))
	ids := make([]string, 0, len(cached))
	for _, node := range cached {
		if playlistID, ok := node.OptionsPayload["playlistId"].(string); ok && playlistID != "" {
			nodes = append(nodes, node)
			ids = append(ids, playlistID)
		}
	}
	if len(ids) == 0 {
		return 0, 0, 0, nil
	}

	playlists, err := s.FetchPlaylists(ctx, tenantCtx, ids)
	if err != nil {
		return 0, 0, 0, err
	}
	byID := make(map[string]*YouTubePlaylist, len(playlists))
	for _, playlist := range playlists {
		byID[playlist.ID] = playlist
	}

	updated := 0
	removed := 0
	for i, node := range nodes {
		playlistID := ids[i]
		playlist, found := byID[playlistID]
		var syncErr error
		if found {
			var op string
			_, op, _, syncErr = s.syncPlaylist(ctx, tenantCtx, playlist)
			if syncErr == nil {
				if op != "none" {
					updated++
				}
				continue
			}
			if errors.Is(syncErr, ErrYouTubeDisconnected) {
				return 0, 0, 0, syncErr
			}
			if !errors.Is(syncErr, ErrYouTubePlaylistNotFound) {
				s.logger.System().Error("Failed to sync youtube playlist", "error", syncErr, "tenantId", tenantCtx.TenantID, "playlistId", playlistID)
				continue
			}
		}

		changed, err := s.markPlaylistRemovedOnYouTube(tenantCtx, node)
		if err != nil {
			s.logger.System().Error("Failed to flag removed youtube playlist", "error", err, "tenantId", tenantCtx.TenantID, "playlistId", playlistID)
		} else if changed {
			removed++
		}
	}
	return len(ids), updated, removed, nil
}
