package services

import (
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

func TestParseYouTubeVideoID(t *testing.T) {
	valid := map[string]string{
		"dQw4w9WgXcQ":    "dQw4w9WgXcQ",
		"  dQw4w9WgXcQ ": "dQw4w9WgXcQ",
		"https://youtu.be/dQw4w9WgXcQ?si=abc&t=42":           "dQw4w9WgXcQ",
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ&t=1":    "dQw4w9WgXcQ",
		"https://m.youtube.com/watch?v=dQw4w9WgXcQ":          "dQw4w9WgXcQ",
		"youtube.com/shorts/a_b-c_d-e_f":                     "a_b-c_d-e_f",
		"https://www.youtube.com/live/dQw4w9WgXcQ?si=x":      "dQw4w9WgXcQ",
		"https://www.youtube.com/embed/dQw4w9WgXcQ":          "dQw4w9WgXcQ",
		"https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ": "dQw4w9WgXcQ",
	}
	for input, want := range valid {
		got, err := ParseYouTubeVideoID(input)
		if err != nil || got != want {
			t.Errorf("ParseYouTubeVideoID(%q) = %q, %v; want %q", input, got, err, want)
		}
	}

	invalid := []string{
		"",
		"not a url",
		"https://www.youtube.com/@AtRiskMedia",
		"https://www.youtube.com/watch?v=short",
		"https://www.youtube.com/playlist?list=PL123",
		"https://example.com/watch?v=dQw4w9WgXcQ",
		"https://youtu.be/",
	}
	for _, input := range invalid {
		if got, err := ParseYouTubeVideoID(input); err == nil {
			t.Errorf("ParseYouTubeVideoID(%q) = %q; want an error", input, got)
		}
	}
}

func TestParseYouTubeDuration(t *testing.T) {
	cases := map[string]int{
		"PT15M33S":  933,
		"PT1H2M3S":  3723,
		"PT45S":     45,
		"PT3M":      180,
		"P1DT1H":    90000,
		"P0D":       0,
		"":          0,
		"nonsense":  0,
		"PT1H30M0S": 5400,
	}
	for input, want := range cases {
		if got := parseYouTubeDuration(input); got != want {
			t.Errorf("parseYouTubeDuration(%q) = %d; want %d", input, got, want)
		}
	}
}

func TestYouTubeLooksLikeShort(t *testing.T) {
	before := time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)
	after := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name  string
		video YouTubeVideo
		want  bool
	}{
		{"one minute, old", YouTubeVideo{DurationSeconds: 60, PublishedAt: before, LiveStatus: "none"}, true},
		{"two minutes, old", YouTubeVideo{DurationSeconds: 120, PublishedAt: before, LiveStatus: "none"}, false},
		{"two minutes, new", YouTubeVideo{DurationSeconds: 120, PublishedAt: after, LiveStatus: "none"}, true},
		{"three minutes one second, new", YouTubeVideo{DurationSeconds: 181, PublishedAt: after, LiveStatus: "none"}, false},
		{"upcoming broadcast", YouTubeVideo{DurationSeconds: 0, PublishedAt: after, LiveStatus: "upcoming"}, false},
		{"live broadcast", YouTubeVideo{DurationSeconds: 30, PublishedAt: after, LiveStatus: "live"}, false},
	}
	for _, tc := range cases {
		if got := youtubeLooksLikeShort(&tc.video); got != tc.want {
			t.Errorf("%s: youtubeLooksLikeShort = %v; want %v", tc.name, got, tc.want)
		}
	}
}

func TestYouTubeVideoSlug(t *testing.T) {
	cases := []struct{ title, id, want string }{
		{"Hello, World!", "dQw4w9WgXcQ", "youtube-video-hello-world-dqw4w9wgxcq"},
		{"Same Title", "a_b-c_d-e_f", "youtube-video-same-title-a-b-c-d-e-f"},
		{"", "dQw4w9WgXcQ", "youtube-video-dqw4w9wgxcq"},
	}
	for _, tc := range cases {
		if got := YouTubeVideoSlug(tc.title, tc.id); got != tc.want {
			t.Errorf("YouTubeVideoSlug(%q, %q) = %q; want %q", tc.title, tc.id, got, tc.want)
		}
	}
}

func TestYouTubeOneLiner(t *testing.T) {
	if got := youtubeOneLiner("\n\n  First   line here \nSecond line"); got != "First line here" {
		t.Errorf("youtubeOneLiner = %q", got)
	}
	long := ""
	for i := 0; i < 300; i++ {
		long += "é"
	}
	if got := youtubeOneLiner(long); len([]rune(got)) != youtubeOneLinerMaxLength {
		t.Errorf("youtubeOneLiner kept %d characters; want %d", len([]rune(got)), youtubeOneLinerMaxLength)
	}
}

func TestDecodeAndTransformYouTubeVideo(t *testing.T) {
	raw := []byte(`{"id":"dQw4w9WgXcQ","snippet":{"publishedAt":"2025-03-01T12:00:00Z","channelId":"UC123","title":"My Video","description":"Line one\nLine two","liveBroadcastContent":"none","thumbnails":{"default":{"url":"d.jpg"},"medium":{"url":"m.jpg"},"high":{"url":"h.jpg"}}},"contentDetails":{"duration":"PT2M"},"status":{"privacyStatus":"unlisted","embeddable":true}}`)
	video, err := decodeYouTubeVideo(raw)
	if err != nil {
		t.Fatalf("decodeYouTubeVideo: %v", err)
	}
	if video.ChannelID != "UC123" || video.DurationSeconds != 120 || video.ThumbnailURL != "m.jpg" || video.PrivacyStatus != "unlisted" || !video.Embeddable {
		t.Errorf("decoded video is wrong: %+v", video)
	}

	node := (&YouTubeService{}).TransformVideo(video)
	if node.Title != "My Video" || node.OneLiner != "Line one" || *node.CategorySlug != YouTubeVideoCategory {
		t.Errorf("transformed node is wrong: %+v", node)
	}
	if node.OptionsPayload["publishedAt"] != float64(1740830400) || node.OptionsPayload["youtubeData"] != string(raw) {
		t.Errorf("transformed payload is wrong: %+v", node.OptionsPayload)
	}
	for _, local := range []string{"isShort", "featured", "group", "sortOrder", "playlist", "startSeconds"} {
		if _, found := node.OptionsPayload[local]; found {
			t.Errorf("TransformVideo must not set the local field %q", local)
		}
	}
}

func TestGuardYouTubeVideoUpdate(t *testing.T) {
	category := YouTubeVideoCategory
	existing := &content.ResourceNode{
		ID: "r1", Title: "YouTube Title", Slug: "youtube-video-x", CategorySlug: &category,
		OptionsPayload: map[string]any{"videoId": "dQw4w9WgXcQ", "youtubeData": "{}", "embeddable": true, "group": "old"},
	}
	other := "something-else"
	incoming := &content.ResourceNode{
		ID: "r1", Title: "Edited", Slug: "edited", CategorySlug: &other, OneLiner: "new one-liner",
		OptionsPayload: map[string]any{"videoId": "changed", "youtubeData": "tampered", "removedOnYouTube": true, "group": "new", "featured": true},
	}
	if !GuardYouTubeVideoUpdate(existing, incoming) {
		t.Fatal("guard did not apply")
	}
	if incoming.Title != "YouTube Title" || incoming.Slug != "youtube-video-x" || *incoming.CategorySlug != YouTubeVideoCategory {
		t.Errorf("title, slug or category changed: %+v", incoming)
	}
	if incoming.OptionsPayload["videoId"] != "dQw4w9WgXcQ" || incoming.OptionsPayload["youtubeData"] != "{}" {
		t.Errorf("fixed or system field changed: %+v", incoming.OptionsPayload)
	}
	if _, found := incoming.OptionsPayload["removedOnYouTube"]; found {
		t.Error("a system field absent from the stored node was accepted")
	}
	if incoming.OptionsPayload["group"] != "new" || incoming.OptionsPayload["featured"] != true || incoming.OneLiner != "new one-liner" {
		t.Errorf("local fields were not kept: %+v", incoming)
	}

	bunny := BunnyVideoCategory
	if GuardYouTubeVideoUpdate(&content.ResourceNode{CategorySlug: &bunny}, incoming) {
		t.Error("guard applied to another category")
	}
}

func TestYouTubePurgeDeadline(t *testing.T) {
	previous := config.YouTubeRevokedPurgeAfter
	t.Cleanup(func() { config.YouTubeRevokedPurgeAfter = previous })
	config.YouTubeRevokedPurgeAfter = 30 * 24 * time.Hour
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	if _, pending := YouTubePurgeDeadline(&tenant.Config{}); pending {
		t.Error("a deletion is pending with no revocation date")
	}
	revoked, pending := YouTubePurgeDeadline(&tenant.Config{YouTubeDisconnectedAt: at.Format(time.RFC3339), YouTubeChannelID: "UC123"})
	if !pending || !revoked.Equal(at.Add(30*24*time.Hour)) {
		t.Errorf("revoked deadline = %v, %v", revoked, pending)
	}
}
