package services

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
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

const (
	hubTestBase     = "https://backend.example.com"
	hubTestTenYears = "315360000"
	hubTestLease    = "432000"
)

// hubTestSite is the worker test site (channel UC1) with YouTube's hub stubbed: every
// request posted to the hub is kept, and answered with hubErr when it is set.
type hubTestSite struct {
	*workerTestSite
	youtube *YouTubeService
	mu      sync.Mutex
	posts   []url.Values
	hubErr  error
}

func newHubTestSite(t *testing.T, changes map[string]any) *hubTestSite {
	t.Helper()
	site := &hubTestSite{workerTestSite: newWorkerTestSite(t, changes)}
	site.youtube = site.newService()
	swapDefaultTransport(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != youtubeHubURL {
			t.Errorf("unexpected request to %s", r.URL)
			return nil, io.ErrUnexpectedEOF
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		form, err := url.ParseQuery(string(body))
		if err != nil {
			return nil, err
		}
		site.mu.Lock()
		defer site.mu.Unlock()
		site.posts = append(site.posts, form)
		if site.hubErr != nil {
			return nil, site.hubErr
		}
		return jsonResponse(http.StatusAccepted, ``), nil
	}))
	return site
}

// newService is the service as a Go start makes it: nothing remembered.
func (s *hubTestSite) newService() *YouTubeService {
	logger := testsupport.QuietLogger(s.t)
	return NewYouTubeService(logger, NewGoogleOAuthService(logger), NewConfigService(logger), nil)
}

func (s *hubTestSite) subscribe(base string) error {
	s.t.Helper()
	return s.youtube.Subscribe(context.Background(), siteContext(s.t, s.workerTestSite), base)
}

// hubAsks sends the verification the hub makes of a posted request: the callback's own
// query, the posted mode and topic, and the lease the hub grants.
func (s *hubTestSite) hubAsks(tenantCtx *tenant.Context, post url.Values, lease string) bool {
	s.t.Helper()
	callback, err := url.Parse(post.Get("hub.callback"))
	if err != nil {
		s.t.Fatal(err)
	}
	if got := callback.Query().Get("tenantId"); got != workerTestTenant {
		s.t.Fatalf("callback names tenant %q", got)
	}
	return s.youtube.VerifyWebSubIntent(tenantCtx, post.Get("hub.mode"), post.Get("hub.topic"), callback.Query().Get("code"), lease)
}

func (s *hubTestSite) envFile() string {
	s.t.Helper()
	data, err := os.ReadFile(filepath.Join(s.dir, "env.json"))
	if err != nil {
		s.t.Fatal(err)
	}
	return string(data)
}

// expiresIn fails the test unless the stored expiry is about want from now.
func (s *hubTestSite) expiresIn(want time.Duration) {
	s.t.Helper()
	stored := loadSiteConfig(s.t).YouTubeWebSubExpiresAt
	expiresAt, err := time.Parse(time.RFC3339, stored)
	if err != nil {
		s.t.Fatalf("stored expiry %q: %v", stored, err)
	}
	if off := time.Until(expiresAt) - want; off < -time.Minute || off > time.Minute {
		s.t.Fatalf("stored expiry %s is not about %s from now", stored, want)
	}
}

// Nobody but the hub can have a subscribe accepted, whether or not one is under way. A
// refused one writes nothing, so the renewal still comes due.
func TestVerifyWebSubIntentRefusesUnrequestedSubscribe(t *testing.T) {
	real := time.Now().Add(72 * time.Hour).UTC().Format(time.RFC3339)
	for name, pending := range map[string]bool{"nothing under way": false, "a subscribe under way": true} {
		t.Run(name, func(t *testing.T) {
			site := newHubTestSite(t, map[string]any{
				"YOUTUBE_WEBHOOK_BASE": hubTestBase, "YOUTUBE_HUB_SECRET": "hub-secret", "YOUTUBE_WEBSUB_EXPIRES_AT": real,
			})
			if pending {
				if err := site.subscribe(hubTestBase); err != nil {
					t.Fatal(err)
				}
			}
			before := site.envFile()
			topic := youtubeTopicURL("UC1")
			for kind, code := range map[string]string{
				"no code":                 "",
				"a guess":                 "0000",
				"the code without secret": youtubeCallbackCode(hubTestBase, workerTestTenant, ""),
				"another tenant's code":   youtubeCallbackCode(hubTestBase, "other", "hub-secret"),
				"another address's code":  youtubeCallbackCode("https://old.example.com", workerTestTenant, "hub-secret"),
			} {
				if site.youtube.VerifyWebSubIntent(siteContext(t, site.workerTestSite), "subscribe", topic, code, hubTestTenYears) {
					t.Errorf("%s: accepted", kind)
				}
			}
			code := youtubeCallbackCode(hubTestBase, workerTestTenant, "hub-secret")
			if site.youtube.VerifyWebSubIntent(siteContext(t, site.workerTestSite), "subscribe", youtubeTopicURL("UCother"), code, hubTestLease) {
				t.Error("another channel's topic: accepted")
			}
			if site.youtube.VerifyWebSubIntent(siteContext(t, site.workerTestSite), "denied", topic, code, hubTestLease) {
				t.Error("an unknown mode: accepted")
			}
			if site.envFile() != before {
				t.Error("a refused verification wrote env.json")
			}

			posted := len(site.posts)
			if err := site.youtube.RenewSubscriptionIfDue(context.Background(), siteContext(t, site.workerTestSite), time.Now().Add(48*time.Hour)); err != nil {
				t.Fatal(err)
			}
			if len(site.posts) != posted+1 {
				t.Error("the renewal did not come due")
			}
		})
	}
}

// A site that never subscribed has no address and no secret: no code is right for it,
// not even the one computed from nothing.
func TestVerifyWebSubIntentRefusesWithoutSubscription(t *testing.T) {
	site := newHubTestSite(t, nil)
	if site.youtube.VerifyWebSubIntent(siteContext(t, site.workerTestSite), "subscribe", youtubeTopicURL("UC1"), youtubeCallbackCode("", workerTestTenant, ""), hubTestLease) {
		t.Error("accepted")
	}
}

// The hub's own verification is accepted each time it asks, also after a Go restart and
// after a POST whose answer was lost, and stores the lease the hub granted.
func TestVerifyWebSubIntentAcceptsTheHub(t *testing.T) {
	site := newHubTestSite(t, nil)
	if err := site.subscribe(hubTestBase); err != nil {
		t.Fatal(err)
	}
	if !site.hubAsks(siteContext(t, site.workerTestSite), site.posts[0], hubTestLease) {
		t.Fatal("the hub was refused")
	}
	site.expiresIn(5 * 24 * time.Hour)
	if !site.hubAsks(siteContext(t, site.workerTestSite), site.posts[0], "86400") {
		t.Fatal("the hub was refused when it asked again")
	}
	site.expiresIn(24 * time.Hour)

	site.youtube = site.newService()
	site.manager.ReloadTenant(workerTestTenant)
	if !site.hubAsks(siteContext(t, site.workerTestSite), site.posts[0], hubTestLease) {
		t.Fatal("the hub was refused after a restart")
	}
	site.expiresIn(5 * 24 * time.Hour)

	site.hubErr = errors.New("connection reset")
	if err := site.subscribe(hubTestBase); err == nil {
		t.Fatal("the failed hub request was not reported")
	}
	if !site.hubAsks(siteContext(t, site.workerTestSite), site.posts[1], "86400") {
		t.Fatal("the hub was refused after a POST whose answer was lost")
	}
	site.expiresIn(24 * time.Hour)

	// The hub knows a subscription by its callback: a renewal must not make a second one.
	if first, second := site.posts[0].Get("hub.callback"), site.posts[1].Get("hub.callback"); first != second {
		t.Errorf("the callback changed between two subscribes: %s, %s", first, second)
	}
}

// A verification for an earlier backend address says nothing about the present one.
func TestVerifyWebSubIntentRefusesFormerAddress(t *testing.T) {
	site := newHubTestSite(t, nil)
	for _, base := range []string{"https://old.example.com", hubTestBase} {
		if err := site.subscribe(base); err != nil {
			t.Fatal(err)
		}
	}
	if site.hubAsks(siteContext(t, site.workerTestSite), site.posts[0], hubTestLease) {
		t.Error("the former address was accepted")
	}
	if got := loadSiteConfig(t).YouTubeWebSubExpiresAt; got != "" {
		t.Errorf("an expiry was stored: %s", got)
	}
	if !site.hubAsks(siteContext(t, site.workerTestSite), site.posts[1], hubTestLease) {
		t.Error("the present address was refused")
	}
}

// Subscribes at once from StoryKeep and the worker on a site with no secret yet agree on
// one callback, and the hub's verification of each is accepted.
func TestConcurrentSubscribesShareOneCallback(t *testing.T) {
	site := newHubTestSite(t, nil)
	var wg sync.WaitGroup
	for range 8 {
		tenantCtx := siteContext(t, site.workerTestSite)
		wg.Go(func() {
			if err := site.youtube.Subscribe(context.Background(), tenantCtx, hubTestBase); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for _, post := range site.posts {
		if post.Get("hub.callback") != site.posts[0].Get("hub.callback") || post.Get("hub.secret") != site.posts[0].Get("hub.secret") {
			t.Fatal("two subscribes gave the hub different callbacks or secrets")
		}
		if !site.hubAsks(siteContext(t, site.workerTestSite), post, hubTestLease) {
			t.Fatal("the hub was refused")
		}
	}
}

// clearHubKeys is what Disconnect stores before it asks the hub to unsubscribe.
func (s *hubTestSite) clearHubKeys() {
	s.t.Helper()
	if _, err := s.youtube.configService.UpdateAdvanced(siteContext(s.t, s.workerTestSite), func(cfg *tenant.Config) error {
		cfg.YouTubeChannelID, cfg.YouTubeHubSecret, cfg.YouTubeWebhookBase, cfg.YouTubeWebSubExpiresAt = "", "", "", ""
		return nil
	}); err != nil {
		s.t.Fatal(err)
	}
}

// A verification that meets a Disconnect is judged by what is stored, not by the
// request's older copy of the config.
func TestVerifyWebSubIntentRefusesAfterDisconnect(t *testing.T) {
	site := newHubTestSite(t, nil)
	if err := site.subscribe(hubTestBase); err != nil {
		t.Fatal(err)
	}
	stale := siteContext(t, site.workerTestSite)
	site.clearHubKeys()
	if site.hubAsks(stale, site.posts[0], hubTestLease) {
		t.Error("a subscribe was accepted after Disconnect")
	}
	if got := loadSiteConfig(t).YouTubeWebSubExpiresAt; got != "" {
		t.Errorf("an expiry was stored after Disconnect: %s", got)
	}
}

// The unsubscribe is confirmed to the hub only, each time it asks within the window, and
// does not touch the subscription of a channel connected again meanwhile.
func TestVerifyWebSubIntentUnsubscribe(t *testing.T) {
	site := newHubTestSite(t, nil)
	if err := site.subscribe(hubTestBase); err != nil {
		t.Fatal(err)
	}
	secret := loadSiteConfig(t).YouTubeHubSecret
	site.clearHubKeys()
	if err := site.youtube.unsubscribe(context.Background(), workerTestTenant, hubTestBase, secret, "UC1"); err != nil {
		t.Fatal(err)
	}
	unsubscribe := site.posts[1]
	if unsubscribe.Get("hub.callback") != site.posts[0].Get("hub.callback") {
		t.Fatal("the unsubscribe names another callback than the subscribe")
	}

	tenantCtx := siteContext(t, site.workerTestSite)
	if site.youtube.VerifyWebSubIntent(tenantCtx, "unsubscribe", youtubeTopicURL("UC1"), "", "") {
		t.Error("a stranger's unsubscribe was accepted")
	}
	if site.youtube.VerifyWebSubIntent(tenantCtx, "unsubscribe", youtubeTopicURL("UCother"), youtubeCallbackCode(hubTestBase, workerTestTenant, secret), "") {
		t.Error("an unsubscribe of another channel was accepted")
	}
	for range 2 {
		if !site.hubAsks(tenantCtx, unsubscribe, "") {
			t.Error("the hub's unsubscribe was refused")
		}
	}

	if _, err := site.youtube.configService.UpdateAdvanced(tenantCtx, func(cfg *tenant.Config) error {
		cfg.YouTubeChannelID = "UC1"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := site.subscribe(hubTestBase); err != nil {
		t.Fatal(err)
	}
	if site.posts[2].Get("hub.callback") == unsubscribe.Get("hub.callback") {
		t.Error("the new connection uses the callback being unsubscribed")
	}

	site.youtube.unsubscribeMutex.Lock()
	pending := site.youtube.pendingUnsubscribes[workerTestTenant]
	pending.until = time.Now().Add(-time.Second)
	site.youtube.pendingUnsubscribes[workerTestTenant] = pending
	site.youtube.unsubscribeMutex.Unlock()
	if site.hubAsks(tenantCtx, unsubscribe, "") {
		t.Error("an unsubscribe past its window was accepted")
	}
}
