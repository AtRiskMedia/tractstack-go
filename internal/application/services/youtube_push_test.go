package services

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/hex"
	"sort"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// The notification format shown in Google's push notification guide.
const youtubeTestNotification = `<feed xmlns:yt="http://www.youtube.com/xml/schemas/2015"
         xmlns="http://www.w3.org/2005/Atom">
  <link rel="hub" href="https://pubsubhubbub.appspot.com"/>
  <link rel="self" href="https://www.youtube.com/xml/feeds/videos.xml?channel_id=UCTYvWFfE_Z_J4LtRjwX6xuw"/>
  <title>YouTube video feed</title>
  <updated>2015-04-01T19:05:24.552394234+00:00</updated>
  <entry>
    <id>yt:video:dQw4w9WgXcQ</id>
    <yt:videoId>dQw4w9WgXcQ</yt:videoId>
    <yt:channelId>UCTYvWFfE_Z_J4LtRjwX6xuw</yt:channelId>
    <title>Video title</title>
    <link rel="alternate" href="http://www.youtube.com/watch?v=dQw4w9WgXcQ"/>
    <author>
     <name>Channel title</name>
     <uri>http://www.youtube.com/channel/UCTYvWFfE_Z_J4LtRjwX6xuw</uri>
    </author>
    <published>2015-03-06T21:40:57+00:00</published>
    <updated>2015-03-09T19:05:24.552394234+00:00</updated>
  </entry>
</feed>`

// A tombstone as YouTube's hub is seen to send it; Google's guide does not document it.
const youtubeTestDeletedNotification = `<?xml version='1.0' encoding='UTF-8'?>
<feed xmlns:at="http://purl.org/atompub/tombstones/1.0" xmlns="http://www.w3.org/2005/Atom">
  <at:deleted-entry ref="yt:video:dQw4w9WgXcQ" when="2026-12-02T10:00:00+00:00">
    <link href="https://www.youtube.com/watch?v=dQw4w9WgXcQ"/>
    <at:by>
      <name>Channel title</name>
      <uri>https://www.youtube.com/channel/UCTYvWFfE_Z_J4LtRjwX6xuw</uri>
    </at:by>
  </at:deleted-entry>
</feed>`

func TestVerifyWebSubSignature(t *testing.T) {
	body := []byte(youtubeTestNotification)
	mac := hmac.New(sha1.New, []byte("secret"))
	mac.Write(body)
	valid := "sha1=" + hex.EncodeToString(mac.Sum(nil))

	if !VerifyWebSubSignature("secret", body, valid) {
		t.Error("a correct signature did not verify")
	}
	for name, tc := range map[string]struct{ secret, header string }{
		"wrong secret":     {"other", valid},
		"no secret stored": {"", valid},
		"no header":        {"secret", ""},
		"no sha1 prefix":   {"secret", valid[5:]},
		"not hex":          {"secret", "sha1=zz"},
		"sha256 header":    {"secret", "sha256=" + valid[5:]},
	} {
		if VerifyWebSubSignature(tc.secret, body, tc.header) {
			t.Errorf("%s: signature verified", name)
		}
	}
	if VerifyWebSubSignature("secret", append(body, ' '), valid) {
		t.Error("a signature verified for a changed body")
	}
}

func TestParseYouTubeNotification(t *testing.T) {
	got, err := ParseYouTubeNotification([]byte(youtubeTestNotification))
	if err != nil || len(got) != 1 {
		t.Fatalf("ParseYouTubeNotification = %v, %v; want one entry", got, err)
	}
	want := YouTubeNotification{VideoID: "dQw4w9WgXcQ", ChannelID: "UCTYvWFfE_Z_J4LtRjwX6xuw"}
	if got[0] != want {
		t.Errorf("entry = %+v; want %+v", got[0], want)
	}

	got, err = ParseYouTubeNotification([]byte(youtubeTestDeletedNotification))
	if err != nil || len(got) != 1 {
		t.Fatalf("ParseYouTubeNotification(deleted) = %v, %v; want one entry", got, err)
	}
	want.Deleted = true
	if got[0] != want {
		t.Errorf("deleted entry = %+v; want %+v", got[0], want)
	}

	if _, err := ParseYouTubeNotification([]byte("not xml <")); err == nil {
		t.Error("a body that is not a feed parsed")
	}
}

func TestYouTubeNotificationAction(t *testing.T) {
	const channel = "UCTYvWFfE_Z_J4LtRjwX6xuw"
	upload := YouTubeNotification{VideoID: "dQw4w9WgXcQ", ChannelID: channel}
	deleted := YouTubeNotification{VideoID: "dQw4w9WgXcQ", ChannelID: channel, Deleted: true}

	cases := []struct {
		name         string
		notification YouTubeNotification
		channel      string
		imported     bool
		autoImport   bool
		want         string
	}{
		{"another channel", YouTubeNotification{VideoID: "dQw4w9WgXcQ", ChannelID: "UCother"}, channel, true, true, youtubeNoticeIgnore},
		{"no connected channel", upload, "", false, true, youtubeNoticeIgnore},
		{"not a video id", YouTubeNotification{VideoID: "short", ChannelID: channel}, channel, false, true, youtubeNoticeIgnore},
		{"imported video", upload, channel, true, false, youtubeNoticeSync},
		{"imported video with auto-import", upload, channel, true, true, youtubeNoticeSync},
		{"new upload", upload, channel, false, false, youtubeNoticeNew},
		{"new upload with auto-import", upload, channel, false, true, youtubeNoticeImport},
		{"deleted imported video", deleted, channel, true, true, youtubeNoticeSync},
		{"deleted video not imported", deleted, channel, false, true, youtubeNoticeGone},
		{"deleted video of another channel", YouTubeNotification{VideoID: "dQw4w9WgXcQ", ChannelID: "UCother", Deleted: true}, channel, true, false, youtubeNoticeIgnore},
		{"deleted imported video, no channel named", YouTubeNotification{VideoID: "dQw4w9WgXcQ", Deleted: true}, channel, true, false, youtubeNoticeSync},
		{"deleted unknown video, no channel named", YouTubeNotification{VideoID: "dQw4w9WgXcQ", Deleted: true}, channel, false, false, youtubeNoticeIgnore},
	}
	for _, tc := range cases {
		if got := youtubeNotificationAction(tc.notification, tc.channel, tc.imported, tc.autoImport); got != tc.want {
			t.Errorf("%s: action = %q; want %q", tc.name, got, tc.want)
		}
	}
}

func TestYouTubeWebSubStatus(t *testing.T) {
	now := time.Date(2026, time.December, 2, 12, 0, 0, 0, time.UTC)
	cases := map[string]struct {
		cfg  *tenant.Config
		want string
	}{
		"nil config":        {nil, YouTubeWebSubNotSubscribed},
		"nothing stored":    {&tenant.Config{}, YouTubeWebSubNotSubscribed},
		"expiry, no base":   {&tenant.Config{YouTubeWebSubExpiresAt: "2026-12-05T00:00:00Z"}, YouTubeWebSubNotSubscribed},
		"base, no expiry":   {&tenant.Config{YouTubeWebhookBase: "https://example.com"}, YouTubeWebSubPending},
		"expiry unreadable": {&tenant.Config{YouTubeWebhookBase: "https://example.com", YouTubeWebSubExpiresAt: "soon"}, YouTubeWebSubPending},
		"expiry ahead":      {&tenant.Config{YouTubeWebhookBase: "https://example.com", YouTubeWebSubExpiresAt: "2026-12-05T00:00:00Z"}, YouTubeWebSubSubscribed},
		"expiry passed":     {&tenant.Config{YouTubeWebhookBase: "https://example.com", YouTubeWebSubExpiresAt: "2026-12-01T00:00:00Z"}, YouTubeWebSubExpired},
	}
	for name, tc := range cases {
		if got := YouTubeWebSubStatus(tc.cfg, now); got != tc.want {
			t.Errorf("%s: status = %q; want %q", name, got, tc.want)
		}
	}
}

func TestYouTubeWebhookAndTopicURLs(t *testing.T) {
	if got, want := YouTubeWebhookURL("https://example.com", "my tenant"), "https://example.com/api/v1/hooks/youtube?tenantId=my+tenant"; got != want {
		t.Errorf("YouTubeWebhookURL = %q; want %q", got, want)
	}
	if got, want := youtubeTopicURL("UCTYvWFfE_Z_J4LtRjwX6xuw"), "https://www.youtube.com/xml/feeds/videos.xml?channel_id=UCTYvWFfE_Z_J4LtRjwX6xuw"; got != want {
		t.Errorf("youtubeTopicURL = %q; want %q", got, want)
	}
}

func TestPlanBroadcastTracking(t *testing.T) {
	expected := map[string]string{
		"newLive0000": "live",     // not imported
		"wasUpcoming": "live",     // imported as upcoming, now live
		"stillUpcomi": "upcoming", // imported, unchanged
	}
	stored := map[string]string{
		"wasUpcoming": "upcoming",
		"stillUpcomi": "upcoming",
		"endedLive00": "live",     // in neither list any more
		"cancelledUp": "upcoming", // in neither list any more
		"plainVideo0": "none",
	}
	toImport, toRefresh := planBroadcastTracking(expected, stored)
	sort.Strings(toRefresh)

	if len(toImport) != 1 || toImport[0] != "newLive0000" {
		t.Errorf("toImport = %v; want [newLive0000]", toImport)
	}
	want := []string{"cancelledUp", "endedLive00", "wasUpcoming"}
	if len(toRefresh) != len(want) {
		t.Fatalf("toRefresh = %v; want %v", toRefresh, want)
	}
	for i := range want {
		if toRefresh[i] != want[i] {
			t.Errorf("toRefresh = %v; want %v", toRefresh, want)
			break
		}
	}

	toImport, toRefresh = planBroadcastTracking(map[string]string{}, map[string]string{"plainVideo0": "none"})
	if len(toImport) != 0 || len(toRefresh) != 0 {
		t.Errorf("nothing to track gave %v, %v", toImport, toRefresh)
	}
}

func TestMarkNewUpload(t *testing.T) {
	now := time.Date(2026, time.December, 2, 12, 0, 0, 0, time.UTC)
	recent := now.Add(-config.YouTubeNewUploadWindow + time.Hour).Unix()
	old := now.Add(-config.YouTubeNewUploadWindow - time.Hour).Unix()

	cases := map[string]struct {
		video YouTubeLookupVideo
		want  bool
	}{
		"recent, not imported": {YouTubeLookupVideo{PublishedAt: recent}, true},
		"recent, imported":     {YouTubeLookupVideo{PublishedAt: recent, Imported: &YouTubeImportedRef{ResourceID: "r"}}, false},
		"old, not imported":    {YouTubeLookupVideo{PublishedAt: old}, false},
		"no publish date":      {YouTubeLookupVideo{}, false},
	}
	for name, tc := range cases {
		video := tc.video
		markNewUpload(&video, now)
		if video.IsNew != tc.want {
			t.Errorf("%s: IsNew = %v; want %v", name, video.IsNew, tc.want)
		}
	}
}

func TestYouTubeAPIErrorMessage(t *testing.T) {
	refused := &youtubeAPIError{Status: 403, Body: `{"error":{"code":403,"message":"The user is not enabled for <a href=\"/x\">live streaming</a>.","errors":[{"reason":"liveStreamingNotEnabled"}]}}`}
	if got, want := youtubeAPIErrorMessage(refused), "The user is not enabled for live streaming."; got != want {
		t.Errorf("message = %q; want %q", got, want)
	}
	if got, want := youtubeAPIErrorMessage(&youtubeAPIError{Status: 403, Body: "nope"}), "YouTube answered 403"; got != want {
		t.Errorf("message = %q; want %q", got, want)
	}
}
