package services

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
)

func TestYouTubePlaylistSlug(t *testing.T) {
	got := YouTubePlaylistSlug("My Best Videos!", "PLabc_DEF-123")
	if got != "youtube-playlist-my-best-videos-plabc-def-123" {
		t.Errorf("YouTubePlaylistSlug = %q", got)
	}
	if got := YouTubePlaylistSlug("", "PLx_y"); got != "youtube-playlist-plx-y" {
		t.Errorf("YouTubePlaylistSlug with no title = %q", got)
	}
	// The video slug is built the same way and must not have changed.
	if got := YouTubeVideoSlug("My Video", "a_b-c_d-e_f"); got != "youtube-video-my-video-a-b-c-d-e-f" {
		t.Errorf("YouTubeVideoSlug = %q", got)
	}
}

func TestDecodeAndTransformYouTubePlaylist(t *testing.T) {
	raw := json.RawMessage(`{
		"id": "PL123",
		"snippet": {
			"channelId": "UC123",
			"title": " Tutorials ",
			"description": "\n  First line  \nSecond line",
			"thumbnails": {"default": {"url": "d.jpg"}, "medium": {"url": "m.jpg"}}
		},
		"status": {"privacyStatus": "unlisted"},
		"contentDetails": {"itemCount": 3}
	}`)
	playlist, err := decodeYouTubePlaylist(raw)
	if err != nil {
		t.Fatalf("decodeYouTubePlaylist: %v", err)
	}
	if playlist.ID != "PL123" || playlist.ChannelID != "UC123" || playlist.ThumbnailURL != "m.jpg" || playlist.PrivacyStatus != "unlisted" || playlist.ItemCount != 3 {
		t.Errorf("decoded playlist is wrong: %+v", playlist)
	}

	node, err := (&YouTubeService{}).TransformPlaylist(playlist, []string{"bbbbbbbbbbb", "aaaaaaaaaaa"})
	if err != nil {
		t.Fatalf("TransformPlaylist: %v", err)
	}
	if node.Title != "Tutorials" || node.OneLiner != "First line" || *node.CategorySlug != YouTubePlaylistCategory || node.Slug != "youtube-playlist-tutorials-pl123" {
		t.Errorf("transformed node is wrong: %+v", node)
	}
	payload := node.OptionsPayload
	if payload["playlistId"] != "PL123" || payload["itemCount"] != float64(3) || payload["thumbnailUrl"] != "m.jpg" || payload["privacyStatus"] != "unlisted" || payload["removedOnYouTube"] != false {
		t.Errorf("transformed payload is wrong: %+v", payload)
	}

	var data struct {
		Playlist struct {
			ID string `json:"id"`
		} `json:"playlist"`
		VideoIDs []string `json:"videoIds"`
	}
	if err := json.Unmarshal([]byte(payload["youtubeData"].(string)), &data); err != nil {
		t.Fatalf("youtubeData is not JSON: %v", err)
	}
	if data.Playlist.ID != "PL123" || !reflect.DeepEqual(data.VideoIDs, []string{"bbbbbbbbbbb", "aaaaaaaaaaa"}) {
		t.Errorf("youtubeData is wrong: %+v", data)
	}

	// The same input gives the same payload, so an unchanged playlist is not rewritten.
	again, _ := (&YouTubeService{}).TransformPlaylist(playlist, []string{"bbbbbbbbbbb", "aaaaaaaaaaa"})
	if !reflect.DeepEqual(again.OptionsPayload, payload) {
		t.Error("TransformPlaylist is not stable for the same input")
	}

	empty, _ := (&YouTubeService{}).TransformPlaylist(playlist, nil)
	if err := json.Unmarshal([]byte(empty.OptionsPayload["youtubeData"].(string)), &data); err != nil || data.VideoIDs == nil || len(data.VideoIDs) != 0 {
		t.Errorf("a playlist with no members must store an empty list, got %v (%v)", data.VideoIDs, err)
	}

	if _, err := decodeYouTubePlaylist(json.RawMessage(`{"snippet": {}}`)); err == nil {
		t.Error("a playlist without an id was accepted")
	}
}

func TestOrderPlaylistMembers(t *testing.T) {
	members := []youtubePlaylistMember{
		{VideoID: "ccccccccccc", Position: 2},
		{VideoID: "aaaaaaaaaaa", Position: 0},
		{VideoID: "", Position: 1},
		{VideoID: "bbbbbbbbbbb", Position: 3},
		{VideoID: "aaaaaaaaaaa", Position: 4},
		{VideoID: "not-an-id", Position: 5},
	}
	ordered := orderPlaylistMembers(members)
	ids := make([]string, 0, len(ordered))
	for _, member := range ordered {
		ids = append(ids, member.VideoID)
	}
	if !reflect.DeepEqual(ids, []string{"aaaaaaaaaaa", "ccccccccccc", "bbbbbbbbbbb"}) {
		t.Errorf("orderPlaylistMembers = %v", ids)
	}
	if members[0].VideoID != "ccccccccccc" {
		t.Error("orderPlaylistMembers changed its input")
	}
}

func TestPlaylistMemberSkipReason(t *testing.T) {
	channel := "UC123"
	cases := []struct {
		member youtubePlaylistMember
		want   string
	}{
		{youtubePlaylistMember{OwnerChannelID: "UC123", PrivacyStatus: "public"}, ""},
		{youtubePlaylistMember{OwnerChannelID: "UC123", PrivacyStatus: "unlisted"}, ""},
		{youtubePlaylistMember{OwnerChannelID: "UC123", PrivacyStatus: "private"}, youtubeSkipPrivate},
		{youtubePlaylistMember{OwnerChannelID: "UC999", PrivacyStatus: "public"}, youtubeSkipOtherChannel},
		// A deleted video carries no owner: the import decides.
		{youtubePlaylistMember{OwnerChannelID: "", PrivacyStatus: "privacyStatusUnspecified"}, ""},
	}
	for _, tc := range cases {
		if got := playlistMemberSkipReason(tc.member, channel); got != tc.want {
			t.Errorf("playlistMemberSkipReason(%+v) = %q; want %q", tc.member, got, tc.want)
		}
	}
}

func TestPlanPlaylistMembership(t *testing.T) {
	slug := "youtube-playlist-a"
	memberIDs := []string{"member-new", "member-kept", "member-other", "member-not-imported"}
	stored := map[string]string{
		"member-new":   "",
		"member-kept":  slug,
		"member-other": "youtube-playlist-b",
		"left-1":       slug,
		"left-0":       slug,
		"unrelated":    "",
		"elsewhere":    "youtube-playlist-b",
	}
	assign, clear := planPlaylistMembership(slug, memberIDs, stored)
	if !reflect.DeepEqual(assign, []string{"member-new"}) {
		t.Errorf("assign = %v", assign)
	}
	if !reflect.DeepEqual(clear, []string{"left-0", "left-1"}) {
		t.Errorf("clear = %v", clear)
	}

	assign, clear = planPlaylistMembership(slug, nil, map[string]string{"x": slug})
	if len(assign) != 0 || !reflect.DeepEqual(clear, []string{"x"}) {
		t.Errorf("an emptied playlist: assign = %v, clear = %v", assign, clear)
	}
}

func TestGuardYouTubePlaylistUpdate(t *testing.T) {
	category := YouTubePlaylistCategory
	existing := &content.ResourceNode{
		ID: "p1", Title: "YouTube Title", Slug: "youtube-playlist-x", CategorySlug: &category,
		OptionsPayload: map[string]any{"playlistId": "PL123", "youtubeData": "{}", "itemCount": float64(3), "privacyStatus": "public"},
	}
	other := "something-else"
	incoming := &content.ResourceNode{
		ID: "p1", Title: "Edited", Slug: "edited", CategorySlug: &other, OneLiner: "new one-liner",
		OptionsPayload: map[string]any{"playlistId": "changed", "youtubeData": "tampered", "itemCount": float64(99), "privacyStatus": "private", "removedOnYouTube": true},
	}
	if !GuardYouTubePlaylistUpdate(existing, incoming) {
		t.Fatal("guard did not apply")
	}
	if incoming.Title != "YouTube Title" || incoming.Slug != "youtube-playlist-x" || *incoming.CategorySlug != YouTubePlaylistCategory {
		t.Errorf("title, slug or category changed: %+v", incoming)
	}
	if incoming.OptionsPayload["playlistId"] != "PL123" || incoming.OptionsPayload["youtubeData"] != "{}" || incoming.OptionsPayload["itemCount"] != float64(3) || incoming.OptionsPayload["privacyStatus"] != "public" {
		t.Errorf("fixed or system field changed: %+v", incoming.OptionsPayload)
	}
	if _, found := incoming.OptionsPayload["removedOnYouTube"]; found {
		t.Error("a system field absent from the stored node was accepted")
	}
	if incoming.OneLiner != "new one-liner" {
		t.Errorf("the one-liner was not kept: %+v", incoming)
	}

	video := YouTubeVideoCategory
	if GuardYouTubePlaylistUpdate(&content.ResourceNode{CategorySlug: &video}, incoming) {
		t.Error("guard applied to another category")
	}
}

func TestGuardYouTubeVideoUpdateLocksPlaylist(t *testing.T) {
	category := YouTubeVideoCategory
	existing := &content.ResourceNode{
		ID: "r1", Title: "T", Slug: "youtube-video-x", CategorySlug: &category,
		OptionsPayload: map[string]any{"videoId": "dQw4w9WgXcQ", "playlist": "youtube-playlist-a", "group": "old"},
	}
	incoming := &content.ResourceNode{
		ID: "r1", Title: "T", Slug: "youtube-video-x", CategorySlug: &category,
		OptionsPayload: map[string]any{"videoId": "dQw4w9WgXcQ", "playlist": "youtube-playlist-b", "group": "new"},
	}
	GuardYouTubeVideoUpdate(existing, incoming)
	if incoming.OptionsPayload["playlist"] != "youtube-playlist-a" || incoming.OptionsPayload["group"] != "new" {
		t.Errorf("playlist was not locked, or a local field was lost: %+v", incoming.OptionsPayload)
	}

	// A video in no playlist cannot be given one by the editor.
	delete(existing.OptionsPayload, "playlist")
	incoming.OptionsPayload["playlist"] = "youtube-playlist-b"
	GuardYouTubeVideoUpdate(existing, incoming)
	if _, found := incoming.OptionsPayload["playlist"]; found {
		t.Error("the editor set a playlist on a video that has none")
	}
}
