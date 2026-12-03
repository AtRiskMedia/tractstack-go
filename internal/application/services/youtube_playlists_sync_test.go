package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// fakeYouTube stands in for the YouTube Data API: the playlists, playlist items and
// videos a test puts in it are what the three list methods return.
type fakeYouTube struct {
	playlists map[string]map[string]any   // by playlist id
	items     map[string][]map[string]any // by playlist id
	videos    map[string]map[string]any   // by video id
	calls     []string
}

func fakePlaylist(id, channelID, title, privacy string, count int) map[string]any {
	return map[string]any{
		"id":             id,
		"snippet":        map[string]any{"channelId": channelID, "title": title, "description": "About " + title, "thumbnails": map[string]any{"medium": map[string]any{"url": id + ".jpg"}}},
		"status":         map[string]any{"privacyStatus": privacy},
		"contentDetails": map[string]any{"itemCount": count},
	}
}

func fakeItem(videoID, ownerChannelID, privacy string, position int) map[string]any {
	return map[string]any{
		"snippet":        map[string]any{"position": position, "videoOwnerChannelId": ownerChannelID, "resourceId": map[string]any{"videoId": videoID}},
		"contentDetails": map[string]any{"videoId": videoID},
		"status":         map[string]any{"privacyStatus": privacy},
	}
}

func fakeVideo(id, channelID, privacy string) map[string]any {
	return map[string]any{
		"id":             id,
		"snippet":        map[string]any{"channelId": channelID, "title": "Video " + id, "description": "d", "publishedAt": "2026-01-01T00:00:00Z", "liveBroadcastContent": "none", "thumbnails": map[string]any{"medium": map[string]any{"url": id + ".jpg"}}},
		"contentDetails": map[string]any{"duration": "PT10M"},
		"status":         map[string]any{"privacyStatus": privacy, "embeddable": true},
	}
}

func (f *fakeYouTube) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.calls = append(f.calls, r.URL.Path+"?"+r.URL.RawQuery)
	query := r.URL.Query()
	items := make([]map[string]any, 0)
	switch {
	case strings.HasSuffix(r.URL.Path, "/playlists"):
		for _, id := range strings.Split(query.Get("id"), ",") {
			if playlist, ok := f.playlists[id]; ok {
				items = append(items, playlist)
			}
		}
	case strings.HasSuffix(r.URL.Path, "/playlistItems"):
		members, ok := f.items[query.Get("playlistId")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"message":"playlistNotFound"}}`))
			return
		}
		// Pages of 50, as YouTube serves them; the page token is the offset.
		start, _ := strconv.Atoi(query.Get("pageToken"))
		end := start + 50
		if end > len(members) {
			end = len(members)
		}
		body := map[string]any{"items": members[start:end]}
		if end < len(members) {
			body["nextPageToken"] = strconv.Itoa(end)
		}
		_ = json.NewEncoder(w).Encode(body)
		return
	case strings.HasSuffix(r.URL.Path, "/videos"):
		for _, id := range strings.Split(query.Get("id"), ",") {
			if video, ok := f.videos[id]; ok {
				items = append(items, video)
			}
		}
	default:
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
}

func setupPlaylistSyncTest(t *testing.T) (*YouTubeService, *ResourceService, *tenant.Context, *fakeYouTube) {
	t.Helper()
	resourceService, tenantCtx := setupBunnyResourceTest(t)
	// A resource update clears the resource's entry in the body index.
	if _, err := tenantCtx.Database.Conn.Exec(`CREATE TABLE IF NOT EXISTS resource_body_fts (resource_id TEXT, content TEXT)`); err != nil {
		t.Fatal(err)
	}

	fake := &fakeYouTube{
		playlists: make(map[string]map[string]any),
		items:     make(map[string][]map[string]any),
		videos:    make(map[string]map[string]any),
	}
	server := httptest.NewServer(fake)
	previous := youtubeAPIBase
	youtubeAPIBase = server.URL
	t.Cleanup(func() {
		youtubeAPIBase = previous
		server.Close()
	})

	// A connected channel whose access token is still good, so nothing is refreshed.
	tenantCtx.Config.GoogleOAuthClientID = "client"
	tenantCtx.Config.GoogleOAuthClientSecret = "secret"
	tenantCtx.Config.YouTubePrivacyAccepted = true
	tenantCtx.Config.YouTubeRefreshToken = "refresh"
	tenantCtx.Config.YouTubeAccessToken = "access"
	tenantCtx.Config.YouTubeTokenExpiry = time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	tenantCtx.Config.YouTubeChannelID = "UCmine"

	service := NewYouTubeService(tenantCtx.Logger, nil, nil, resourceService)
	return service, resourceService, tenantCtx, fake
}

func playlistOf(t *testing.T, resourceService *ResourceService, tenantCtx *tenant.Context, videoID string) (string, bool) {
	t.Helper()
	node, err := resourceService.GetByYouTubeVideoID(tenantCtx, videoID)
	if err != nil {
		t.Fatal(err)
	}
	if node == nil {
		return "", false
	}
	slug, _ := node.OptionsPayload[YouTubeVideoPlaylistField].(string)
	return slug, true
}

func memberIDsOf(t *testing.T, node *content.ResourceNode) []string {
	t.Helper()
	var data youtubePlaylistData
	if err := json.Unmarshal([]byte(node.OptionsPayload["youtubeData"].(string)), &data); err != nil {
		t.Fatalf("youtubeData is not JSON: %v", err)
	}
	return data.VideoIDs
}

func TestPlaylistImportSyncAndRemoval(t *testing.T) {
	service, resourceService, tenantCtx, fake := setupPlaylistSyncTest(t)
	ctx := context.Background()

	const (
		own1    = "own1aaaaaaa"
		own2    = "own2aaaaaaa"
		own3    = "own3aaaaaaa"
		other   = "otheraaaaaa"
		private = "privaaaaaaa"
	)
	fake.videos[own1] = fakeVideo(own1, "UCmine", "public")
	fake.videos[own2] = fakeVideo(own2, "UCmine", "unlisted")
	fake.videos[own3] = fakeVideo(own3, "UCmine", "public")
	fake.videos[other] = fakeVideo(other, "UCother", "public")
	fake.videos[private] = fakeVideo(private, "UCmine", "private")
	fake.playlists["PLone"] = fakePlaylist("PLone", "UCmine", "One", "public", 4)
	// Returned out of order: the order is each item's position.
	fake.items["PLone"] = []map[string]any{
		fakeItem(own1, "UCmine", "public", 1),
		fakeItem(own2, "UCmine", "unlisted", 0),
		fakeItem(other, "UCother", "public", 2),
		fakeItem(private, "UCmine", "private", 3),
	}

	// --- Import: the playlist, its importable videos, their playlist field. ---
	result, err := service.ImportPlaylist(ctx, tenantCtx, "PLone")
	if err != nil {
		t.Fatalf("ImportPlaylist: %v", err)
	}
	slugOne := result.Playlist.Slug
	if slugOne != "youtube-playlist-one-plone" || len(result.Imported) != 2 || len(result.Skipped) != 2 {
		t.Fatalf("import result: slug %q, imported %d, skipped %+v", slugOne, len(result.Imported), result.Skipped)
	}
	stored, err := resourceService.GetByYouTubePlaylistID(tenantCtx, "PLone")
	if err != nil || stored == nil {
		t.Fatalf("the playlist resource was not stored: %v", err)
	}
	if got := memberIDsOf(t, stored); !reflect.DeepEqual(got, []string{own2, own1, other, private}) {
		t.Errorf("stored member order = %v", got)
	}
	for _, id := range []string{own1, own2} {
		if slug, imported := playlistOf(t, resourceService, tenantCtx, id); !imported || slug != slugOne {
			t.Errorf("%s: imported %v, playlist %q", id, imported, slug)
		}
	}
	for _, id := range []string{other, private} {
		if _, imported := playlistOf(t, resourceService, tenantCtx, id); imported {
			t.Errorf("%s must not be imported", id)
		}
	}
	// The members known to be unimportable from the playlist item cost no videos.list call.
	for _, call := range fake.calls {
		if strings.Contains(call, "/videos?") && (strings.Contains(call, other) || strings.Contains(call, private)) {
			t.Errorf("a video known to be unimportable was fetched: %s", call)
		}
	}

	// --- Nothing changed on YouTube: a reconciliation writes nothing. ---
	versionBefore, _ := tenantCtx.CacheManager.GetResourcesVersion(tenantCtx.TenantID)
	checked, updated, removed, playlists, err := service.ReconcileAll(ctx, tenantCtx)
	if err != nil || checked != 2 || updated != 0 || removed != 0 || playlists != 1 {
		t.Fatalf("quiet ReconcileAll = %d, %d, %d, %d, %v", checked, updated, removed, playlists, err)
	}
	if versionAfter, _ := tenantCtx.CacheManager.GetResourcesVersion(tenantCtx.TenantID); !versionAfter.Equal(versionBefore) {
		t.Error("a reconciliation with nothing changed wrote a resource")
	}

	// --- Reorder, add own3, remove own2. ---
	fake.playlists["PLone"] = fakePlaylist("PLone", "UCmine", "One renamed", "public", 2)
	fake.items["PLone"] = []map[string]any{
		fakeItem(own3, "UCmine", "public", 0),
		fakeItem(own1, "UCmine", "public", 1),
	}
	if _, _, _, playlists, err = service.ReconcileAll(ctx, tenantCtx); err != nil || playlists != 1 {
		t.Fatalf("ReconcileAll after changes: %d, %v", playlists, err)
	}
	stored, _ = resourceService.GetByYouTubePlaylistID(tenantCtx, "PLone")
	if got := memberIDsOf(t, stored); !reflect.DeepEqual(got, []string{own3, own1}) {
		t.Errorf("member order after the change = %v", got)
	}
	if stored.Title != "One renamed" || stored.Slug != slugOne || stored.OptionsPayload["itemCount"] != float64(2) {
		t.Errorf("playlist after the change: title %q, slug %q, itemCount %v", stored.Title, stored.Slug, stored.OptionsPayload["itemCount"])
	}
	if slug, imported := playlistOf(t, resourceService, tenantCtx, own3); !imported || slug != slugOne {
		t.Errorf("the added video: imported %v, playlist %q", imported, slug)
	}
	if slug, imported := playlistOf(t, resourceService, tenantCtx, own2); !imported || slug != "" {
		t.Errorf("the removed video must stay imported with no playlist: imported %v, playlist %q", imported, slug)
	}
	if slug, _ := playlistOf(t, resourceService, tenantCtx, own1); slug != slugOne {
		t.Errorf("a video that stayed lost its playlist: %q", slug)
	}

	// --- A second playlist that shares own1: the first playlist keeps it. ---
	fake.playlists["PLtwo"] = fakePlaylist("PLtwo", "UCmine", "Two", "unlisted", 2)
	fake.items["PLtwo"] = []map[string]any{
		fakeItem(own1, "UCmine", "public", 0),
		fakeItem(own2, "UCmine", "unlisted", 1),
	}
	second, err := service.ImportPlaylist(ctx, tenantCtx, "PLtwo")
	if err != nil {
		t.Fatalf("ImportPlaylist PLtwo: %v", err)
	}
	slugTwo := second.Playlist.Slug
	if slug, _ := playlistOf(t, resourceService, tenantCtx, own1); slug != slugOne {
		t.Errorf("a shared video moved to the second playlist: %q", slug)
	}
	if slug, _ := playlistOf(t, resourceService, tenantCtx, own2); slug != slugTwo {
		t.Errorf("own2 should belong to the second playlist: %q", slug)
	}
	if got := memberIDsOf(t, second.Playlist); !reflect.DeepEqual(got, []string{own1, own2}) {
		t.Errorf("the second playlist's members = %v", got)
	}

	// --- Refusals. ---
	fake.playlists["PLpriv"] = fakePlaylist("PLpriv", "UCmine", "Hidden", "private", 0)
	fake.items["PLpriv"] = []map[string]any{}
	if _, err := service.ImportPlaylist(ctx, tenantCtx, "PLpriv"); !errors.Is(err, ErrYouTubePlaylistPrivate) {
		t.Errorf("a private playlist: %v", err)
	}
	fake.playlists["PLtheirs"] = fakePlaylist("PLtheirs", "UCother", "Theirs", "public", 0)
	if _, err := service.ImportPlaylist(ctx, tenantCtx, "PLtheirs"); !errors.Is(err, ErrYouTubePlaylistOtherChannel) {
		t.Errorf("another channel's playlist: %v", err)
	}
	if _, err := service.ImportPlaylist(ctx, tenantCtx, "PLnone"); !errors.Is(err, ErrYouTubePlaylistNotFound) {
		t.Errorf("a playlist YouTube does not have: %v", err)
	}
	if _, err := service.ImportPlaylist(ctx, tenantCtx, "not a playlist id"); !errors.Is(err, ErrYouTubeInvalidPlaylistRef) {
		t.Errorf("a value that is not a playlist id: %v", err)
	}

	// --- An imported playlist that goes private stays in step and is marked private. ---
	fake.playlists["PLtwo"] = fakePlaylist("PLtwo", "UCmine", "Two", "private", 2)
	if _, _, _, _, err := service.ReconcileAll(ctx, tenantCtx); err != nil {
		t.Fatalf("ReconcileAll with a private playlist: %v", err)
	}
	two, _ := resourceService.GetByYouTubePlaylistID(tenantCtx, "PLtwo")
	if two.OptionsPayload["privacyStatus"] != "private" || two.OptionsPayload["removedOnYouTube"] != false {
		t.Errorf("a playlist turned private: %+v", two.OptionsPayload)
	}
	if _, err := service.ImportPlaylist(ctx, tenantCtx, "PLtwo"); err != nil {
		t.Errorf("re-syncing an imported playlist that is now private was refused: %v", err)
	}

	// --- The lookup of a playlist's videos: playlist order, other channels marked. ---
	fake.items["PLmix"] = []map[string]any{
		fakeItem(other, "UCother", "public", 1),
		fakeItem(own2, "UCmine", "unlisted", 0),
		fakeItem("gone0000000", "", "privacyStatusUnspecified", 2),
	}
	listing, err := service.ListPlaylistVideos(ctx, tenantCtx, "PLmix", 0)
	if err != nil {
		t.Fatalf("ListPlaylistVideos: %v", err)
	}
	page := listing["videos"].([]YouTubeLookupVideo)
	if len(page) != 2 || page[0].VideoID != own2 || page[0].OtherChannel || page[0].Imported == nil || page[1].VideoID != other || !page[1].OtherChannel || page[1].Imported != nil {
		t.Errorf("playlist lookup page = %+v", page)
	}
	if listing["total"] != 3 || listing["nextCursor"] != "" {
		t.Errorf("playlist lookup total %v, nextCursor %q", listing["total"], listing["nextCursor"])
	}
	if _, err := service.ListPlaylistVideos(ctx, tenantCtx, "PLnone", 0); !errors.Is(err, ErrYouTubePlaylistNotFound) {
		t.Errorf("looking up a playlist YouTube does not have: %v", err)
	}

	// --- PLtwo is deleted on YouTube: flagged, emptied, its video released. ---
	delete(fake.playlists, "PLtwo")
	delete(fake.items, "PLtwo")
	if _, _, _, playlists, err = service.ReconcileAll(ctx, tenantCtx); err != nil || playlists != 2 {
		t.Fatalf("ReconcileAll after a playlist was deleted: %d, %v", playlists, err)
	}
	two, _ = resourceService.GetByYouTubePlaylistID(tenantCtx, "PLtwo")
	if two == nil || two.OptionsPayload["removedOnYouTube"] != true || two.OptionsPayload["youtubeData"] != "" {
		t.Fatalf("a playlist deleted on YouTube: %+v", two)
	}
	if slug, imported := playlistOf(t, resourceService, tenantCtx, own2); !imported || slug != "" {
		t.Errorf("the video of a deleted playlist: imported %v, playlist %q", imported, slug)
	}
	if slug, _ := playlistOf(t, resourceService, tenantCtx, own1); slug != slugOne {
		t.Errorf("the other playlist's video was touched: %q", slug)
	}

	// --- The editor cannot change a video's playlist. ---
	own1Node, _ := resourceService.GetByYouTubeVideoID(tenantCtx, own1)
	edited := *own1Node
	edited.OptionsPayload = map[string]any{"videoId": own1, "playlist": "youtube-playlist-elsewhere", "group": "g"}
	GuardYouTubeVideoUpdate(own1Node, &edited)
	if edited.OptionsPayload["playlist"] != slugOne || edited.OptionsPayload["group"] != "g" {
		t.Errorf("an editor write changed the playlist: %+v", edited.OptionsPayload)
	}

	// --- Unlink PLone: the resource goes, its videos stay with no playlist. ---
	one, _ := resourceService.GetByYouTubePlaylistID(tenantCtx, "PLone")
	if err := resourceService.Delete(tenantCtx, one.ID); err != nil {
		t.Fatalf("unlinking the playlist: %v", err)
	}
	if gone, _ := resourceService.GetByYouTubePlaylistID(tenantCtx, "PLone"); gone != nil {
		t.Error("the unlinked playlist is still stored")
	}
	for _, id := range []string{own1, own3} {
		if slug, imported := playlistOf(t, resourceService, tenantCtx, id); !imported || slug != "" {
			t.Errorf("%s after the unlink: imported %v, playlist %q", id, imported, slug)
		}
	}

	// --- What the database holds matches: three videos, one flagged playlist. ---
	var videos, playlistRows int
	row := tenantCtx.Database.Conn.QueryRow(`SELECT SUM(category_slug = ?), SUM(category_slug = ?) FROM resources`, YouTubeVideoCategory, YouTubePlaylistCategory)
	if err := row.Scan(&videos, &playlistRows); err != nil {
		t.Fatal(err)
	}
	if videos != 3 || playlistRows != 1 {
		t.Errorf("stored resources: %d videos, %d playlists", videos, playlistRows)
	}
	var withPlaylist int
	if err := tenantCtx.Database.Conn.QueryRow(`SELECT COUNT(*) FROM resources WHERE category_slug = ? AND options_payload LIKE '%"playlist"%'`, YouTubeVideoCategory).Scan(&withPlaylist); err != nil {
		t.Fatal(err)
	}
	if withPlaylist != 0 {
		t.Errorf("%d videos still name a playlist in the database", withPlaylist)
	}
}

// A playlist longer than one page of YouTube's answers is read whole, in order, and its
// videos are imported in batches.
func TestLongPlaylistIsReadWhole(t *testing.T) {
	service, resourceService, tenantCtx, fake := setupPlaylistSyncTest(t)
	ctx := context.Background()

	const total = 120
	want := make([]string, total)
	items := make([]map[string]any, total)
	for i := 0; i < total; i++ {
		id := fmt.Sprintf("vid%08d", i)
		want[i] = id
		fake.videos[id] = fakeVideo(id, "UCmine", "public")
		// Served in reverse, so the order can only come from each item's position.
		items[total-1-i] = fakeItem(id, "UCmine", "public", i)
	}
	fake.playlists["PLlong"] = fakePlaylist("PLlong", "UCmine", "Long", "public", total)
	fake.items["PLlong"] = items

	result, err := service.ImportPlaylist(ctx, tenantCtx, "PLlong")
	if err != nil {
		t.Fatalf("ImportPlaylist: %v", err)
	}
	if len(result.Imported) != total || len(result.Skipped) != 0 {
		t.Fatalf("imported %d, skipped %d", len(result.Imported), len(result.Skipped))
	}
	if got := memberIDsOf(t, result.Playlist); !reflect.DeepEqual(got, want) {
		t.Errorf("member order is wrong: first %v, last %v", got[:3], got[len(got)-3:])
	}
	videos, _ := resourceService.GetByCategory(tenantCtx, YouTubeVideoCategory)
	withPlaylist := 0
	for _, video := range videos {
		if slug, _ := video.OptionsPayload[YouTubeVideoPlaylistField].(string); slug == result.Playlist.Slug {
			withPlaylist++
		}
	}
	if len(videos) != total || withPlaylist != total {
		t.Errorf("%d videos stored, %d carrying the playlist", len(videos), withPlaylist)
	}

	// The second page of the lookup starts at the 51st member.
	listing, err := service.ListPlaylistVideos(ctx, tenantCtx, "PLlong", 50)
	if err != nil {
		t.Fatalf("ListPlaylistVideos: %v", err)
	}
	page := listing["videos"].([]YouTubeLookupVideo)
	if len(page) != 50 || page[0].VideoID != want[50] || listing["nextCursor"] != "100" || listing["total"] != total {
		t.Errorf("second lookup page: %d videos from %s, nextCursor %v, total %v", len(page), page[0].VideoID, listing["nextCursor"], listing["total"])
	}
}

// Disconnect and the 30-day deletion remove the playlists with the videos.
func TestDeleteStoredYouTubeResources(t *testing.T) {
	service, resourceService, tenantCtx, fake := setupPlaylistSyncTest(t)
	ctx := context.Background()

	fake.videos["own1aaaaaaa"] = fakeVideo("own1aaaaaaa", "UCmine", "public")
	fake.videos["own2aaaaaaa"] = fakeVideo("own2aaaaaaa", "UCmine", "public")
	fake.playlists["PLone"] = fakePlaylist("PLone", "UCmine", "One", "public", 1)
	fake.items["PLone"] = []map[string]any{fakeItem("own1aaaaaaa", "UCmine", "public", 0)}
	if _, err := service.ImportPlaylist(ctx, tenantCtx, "PLone"); err != nil {
		t.Fatalf("ImportPlaylist: %v", err)
	}
	if _, err := service.ImportVideos(ctx, tenantCtx, []string{"own2aaaaaaa"}, ""); err != nil {
		t.Fatalf("ImportVideos: %v", err)
	}
	// A resource of another category is not YouTube's and must stay.
	insertBunnyTestResource(t, tenantCtx, "keep-1", "something-else", "article", map[string]any{})

	deleted, err := service.deleteStoredYouTubeResources(tenantCtx)
	if err != nil || deleted != 2 {
		t.Fatalf("deleteStoredYouTubeResources = %d, %v", deleted, err)
	}
	var youtubeRows, otherRows int
	row := tenantCtx.Database.Conn.QueryRow(`SELECT SUM(category_slug IN (?, ?)), SUM(category_slug NOT IN (?, ?)) FROM resources`,
		YouTubeVideoCategory, YouTubePlaylistCategory, YouTubeVideoCategory, YouTubePlaylistCategory)
	if err := row.Scan(&youtubeRows, &otherRows); err != nil {
		t.Fatal(err)
	}
	if youtubeRows != 0 || otherRows != 1 {
		t.Errorf("after the deletion: %d YouTube resources, %d others", youtubeRows, otherRows)
	}
	if left, _ := resourceService.GetByCategory(tenantCtx, YouTubePlaylistCategory); len(left) != 0 {
		t.Errorf("%d playlists are still served from the cache", len(left))
	}
}
