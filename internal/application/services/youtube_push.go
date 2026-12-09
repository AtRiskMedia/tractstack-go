package services

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// YouTube publishes a channel's activity through WebSub (PubSubHubbub): the site
// subscribes to the channel's feed at Google's hub, and the hub calls the site's webhook
// when a video is uploaded or its title or description changes.

const (
	youtubeHubURL = "https://pubsubhubbub.appspot.com/subscribe"

	// YouTubeWebSubSignatureHeader carries "sha1=<hex>", the HMAC-SHA1 of the raw body
	// keyed with the secret given when subscribing.
	YouTubeWebSubSignatureHeader = "X-Hub-Signature"

	youtubeAtomNamespace      = "http://www.youtube.com/xml/schemas/2015"
	youtubeTombstoneNamespace = "http://purl.org/atompub/tombstones/1.0"

	// youtubeUnsubscribeWindow is how long the hub has to verify an unsubscribe request.
	youtubeUnsubscribeWindow = 10 * time.Minute

	// The push subscription states, as StoryKeep reads them.
	YouTubeWebSubNotSubscribed = "not_subscribed"
	YouTubeWebSubPending       = "pending"
	YouTubeWebSubSubscribed    = "subscribed"
	YouTubeWebSubExpired       = "expired"

	// What a notification leads to.
	youtubeNoticeIgnore = "ignore"
	youtubeNoticeSync   = "sync"
	youtubeNoticeImport = "import"
	youtubeNoticeNew    = "new"
	youtubeNoticeGone   = "gone"
)

// ErrYouTubeInvalidWebhookBase means the backend address StoryKeep sent cannot be used.
var ErrYouTubeInvalidWebhookBase = errors.New("invalid backend address")

type youtubePendingUnsubscribe struct {
	topic string
	code  string
	until time.Time
}

// YouTubeNotification is one entry of a push notification.
type YouTubeNotification struct {
	VideoID   string
	ChannelID string
	// Deleted marks a deleted-entry: the video is gone from the feed.
	Deleted bool
}

// YouTubeWebhookURL is a tenant's webhook for YouTube's hub. The tenant id is part of it,
// because webhook requests carry no tenant header.
func YouTubeWebhookURL(webhookBase, tenantID string) string {
	return fmt.Sprintf("%s/api/v1/hooks/youtube?tenantId=%s", webhookBase, url.QueryEscape(tenantID))
}

// youtubeCallbackCode is what tells the hub's verification request, which is not signed,
// from anyone else's. It is computed from what is stored, so it is the same for every
// renewal (the hub knows a subscription by its topic and callback) and after a restart,
// and it differs for another backend address, tenant or secret.
func youtubeCallbackCode(webhookBase, tenantID, hubSecret string) string {
	mac := hmac.New(sha256.New, []byte(hubSecret))
	mac.Write([]byte(YouTubeWebhookURL(webhookBase, tenantID)))
	return hex.EncodeToString(mac.Sum(nil))
}

// youtubeCallbackURL is the address given to the hub, and only to the hub: the webhook
// with the tenant's code. The hub keeps the query string on every request it sends.
func youtubeCallbackURL(webhookBase, tenantID, hubSecret string) string {
	return YouTubeWebhookURL(webhookBase, tenantID) + "&code=" + youtubeCallbackCode(webhookBase, tenantID, hubSecret)
}

// youtubeTopicURL is the feed of a channel's activity.
func youtubeTopicURL(channelID string) string {
	return "https://www.youtube.com/xml/feeds/videos.xml?channel_id=" + url.QueryEscape(channelID)
}

// YouTubeWebSubStatus derives the state of the tenant's push subscription from what is
// stored: no backend address means none was asked for, an address without an expiry
// means the hub has not verified it, and otherwise the expiry decides.
func YouTubeWebSubStatus(cfg *tenant.Config, now time.Time) string {
	if cfg == nil || cfg.YouTubeWebhookBase == "" {
		return YouTubeWebSubNotSubscribed
	}
	if cfg.YouTubeWebSubExpiresAt == "" {
		return YouTubeWebSubPending
	}
	expiresAt, err := time.Parse(time.RFC3339, cfg.YouTubeWebSubExpiresAt)
	if err != nil {
		return YouTubeWebSubPending
	}
	if now.Before(expiresAt) {
		return YouTubeWebSubSubscribed
	}
	return YouTubeWebSubExpired
}

// postToHub sends one subscribe or unsubscribe request to YouTube's hub. The hub
// answers at once and verifies the request afterwards with a GET to the callback.
func (s *YouTubeService) postToHub(ctx context.Context, form url.Values) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, youtubeHubURL, bytes.NewBufferString(form.Encode()))
	if err != nil {
		return fmt.Errorf("failed to create the youtube hub request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	client := &http.Client{Timeout: config.YouTubeRequestTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("the youtube hub request failed: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("the youtube hub refused the request (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// Subscribe asks YouTube's hub to send the connected channel's notifications to this
// backend. webhookBase is StoryKeep's PUBLIC_GO_BACKEND; an empty one means no
// subscription and changes nothing. The address and a secret are stored before the hub
// is asked, because the hub verifies the request against them.
func (s *YouTubeService) Subscribe(ctx context.Context, tenantCtx *tenant.Context, webhookBase string) error {
	base, err := ParseWebhookBase(webhookBase)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrYouTubeInvalidWebhookBase, err)
	}
	if base == "" {
		return nil
	}

	// The hub is asked with what is stored: the published config, or the one this call
	// stores when the address or the secret has to change.
	cfg := tenantCtx.CurrentConfig()
	if cfg.YouTubeChannelID == "" {
		return fmt.Errorf("youtube channel not connected for tenant %s", tenantCtx.TenantID)
	}

	if cfg.YouTubeWebhookBase != base || cfg.YouTubeHubSecret == "" {
		updated, err := s.configService.UpdateAdvanced(tenantCtx, func(next *tenant.Config) error {
			if next.YouTubeChannelID == "" {
				return fmt.Errorf("youtube channel not connected for tenant %s", tenantCtx.TenantID)
			}
			if next.YouTubeWebhookBase != base {
				// A subscription verified for another address says nothing about this one.
				next.YouTubeWebhookBase = base
				next.YouTubeWebSubExpiresAt = ""
			}
			if next.YouTubeHubSecret == "" {
				secret, err := security.GenerateSecureToken(32)
				if err != nil {
					return fmt.Errorf("failed to generate the youtube hub secret: %w", err)
				}
				next.YouTubeHubSecret = secret
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("failed to store the youtube push subscription: %w", err)
		}
		cfg = updated
	}

	form := url.Values{}
	form.Set("hub.callback", youtubeCallbackURL(base, tenantCtx.TenantID, cfg.YouTubeHubSecret))
	form.Set("hub.mode", "subscribe")
	form.Set("hub.topic", youtubeTopicURL(cfg.YouTubeChannelID))
	form.Set("hub.verify", "async")
	form.Set("hub.secret", cfg.YouTubeHubSecret)
	form.Set("hub.lease_seconds", strconv.Itoa(config.YouTubeWebSubLeaseSeconds))
	return s.postToHub(ctx, form)
}

// unsubscribe asks the hub to stop sending a channel's notifications. The topic and the
// callback's code are remembered for youtubeUnsubscribeWindow, since the caller has
// already cleared the channel and the secret from the tenant's config.
func (s *YouTubeService) unsubscribe(ctx context.Context, tenantID, webhookBase, hubSecret, channelID string) error {
	topic := youtubeTopicURL(channelID)

	s.unsubscribeMutex.Lock()
	s.pendingUnsubscribes[tenantID] = youtubePendingUnsubscribe{
		topic: topic,
		code:  youtubeCallbackCode(webhookBase, tenantID, hubSecret),
		until: time.Now().Add(youtubeUnsubscribeWindow),
	}
	s.unsubscribeMutex.Unlock()

	form := url.Values{}
	form.Set("hub.callback", youtubeCallbackURL(webhookBase, tenantID, hubSecret))
	form.Set("hub.mode", "unsubscribe")
	form.Set("hub.topic", topic)
	form.Set("hub.verify", "async")
	return s.postToHub(ctx, form)
}

// errYouTubeNotRequested means a verification request names a subscription this tenant
// did not ask the hub for, or does not come from the hub.
var errYouTubeNotRequested = errors.New("youtube subscription not requested")

// VerifyWebSubIntent answers the hub's verification request: whether this tenant asked
// for the subscribe or unsubscribe it names. code is the one in the callback URL, which
// only the hub was given. The hub may ask more than once, and gets the same answer. A
// verified subscription stores its expiry from the lease the hub granted.
func (s *YouTubeService) VerifyWebSubIntent(tenantCtx *tenant.Context, mode, topic, code, leaseSeconds string) bool {
	switch mode {
	case "subscribe":
		lease, err := strconv.Atoi(leaseSeconds)
		if err != nil || lease <= 0 {
			lease = config.YouTubeWebSubLeaseSeconds
		}
		expiresAt := time.Now().Add(time.Duration(lease) * time.Second).UTC().Format(time.RFC3339)
		// Asked of the config being changed: a Disconnect may have come in between.
		_, err = s.configService.UpdateAdvanced(tenantCtx, func(next *tenant.Config) error {
			// No secret means no subscription was asked for, or Disconnect has cleared it.
			if next.YouTubeHubSecret == "" || topic != youtubeTopicURL(next.YouTubeChannelID) ||
				!hmac.Equal([]byte(code), []byte(youtubeCallbackCode(next.YouTubeWebhookBase, tenantCtx.TenantID, next.YouTubeHubSecret))) {
				return errYouTubeNotRequested
			}
			next.YouTubeWebSubExpiresAt = expiresAt
			return nil
		})
		if errors.Is(err, errYouTubeNotRequested) {
			return false
		}
		if err != nil {
			s.logger.System().Warn("Failed to persist the youtube push subscription expiry", "error", err, "tenantId", tenantCtx.TenantID)
		}
		return true

	case "unsubscribe":
		s.unsubscribeMutex.Lock()
		defer s.unsubscribeMutex.Unlock()
		pending, found := s.pendingUnsubscribes[tenantCtx.TenantID]
		return found && pending.topic == topic && hmac.Equal([]byte(code), []byte(pending.code)) && !time.Now().After(pending.until)
	}
	return false
}

// RenewSubscriptionIfDue subscribes again when the tenant's push subscription is not
// verified for longer than YouTubeWebSubRenewLead. A tenant that never subscribed (no
// stored backend address) is left alone.
func (s *YouTubeService) RenewSubscriptionIfDue(ctx context.Context, tenantCtx *tenant.Context, now time.Time) error {
	cfg := tenantCtx.Config
	if cfg.YouTubeWebhookBase == "" {
		return nil
	}
	if cfg.YouTubeWebSubExpiresAt != "" {
		expiresAt, err := time.Parse(time.RFC3339, cfg.YouTubeWebSubExpiresAt)
		if err == nil && expiresAt.Sub(now) > config.YouTubeWebSubRenewLead {
			return nil
		}
	}
	return s.Subscribe(ctx, tenantCtx, cfg.YouTubeWebhookBase)
}

// VerifyWebSubSignature checks a notification's X-Hub-Signature header against the
// HMAC-SHA1 of the raw body. Nothing verifies while the tenant has no secret.
func VerifyWebSubSignature(secret string, body []byte, header string) bool {
	if secret == "" {
		return false
	}
	signature, found := strings.CutPrefix(strings.TrimSpace(header), "sha1=")
	if !found {
		return false
	}
	given, err := hex.DecodeString(signature)
	if err != nil {
		return false
	}
	mac := hmac.New(sha1.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(given, mac.Sum(nil))
}

// ParseYouTubeNotification reads the entries of a push notification: an Atom feed whose
// entries carry yt:videoId and yt:channelId. A deleted video arrives as a tombstone
// (at:deleted-entry) whose ref is "yt:video:<id>" and whose at:by names the channel.
func ParseYouTubeNotification(body []byte) ([]YouTubeNotification, error) {
	var feed struct {
		Entries []struct {
			VideoID   string `xml:"http://www.youtube.com/xml/schemas/2015 videoId"`
			ChannelID string `xml:"http://www.youtube.com/xml/schemas/2015 channelId"`
		} `xml:"entry"`
		Deleted []struct {
			Ref string `xml:"ref,attr"`
			By  struct {
				URI string `xml:"uri"`
			} `xml:"by"`
		} `xml:"http://purl.org/atompub/tombstones/1.0 deleted-entry"`
	}
	if err := xml.Unmarshal(body, &feed); err != nil {
		return nil, fmt.Errorf("failed to parse youtube notification: %w", err)
	}

	notifications := make([]YouTubeNotification, 0, len(feed.Entries)+len(feed.Deleted))
	for _, entry := range feed.Entries {
		notifications = append(notifications, YouTubeNotification{
			VideoID:   strings.TrimSpace(entry.VideoID),
			ChannelID: strings.TrimSpace(entry.ChannelID),
		})
	}
	for _, deleted := range feed.Deleted {
		channelID := ""
		if _, after, found := strings.Cut(strings.TrimSpace(deleted.By.URI), "/channel/"); found {
			channelID = strings.Trim(after, "/")
		}
		notifications = append(notifications, YouTubeNotification{
			VideoID:   strings.TrimPrefix(strings.TrimSpace(deleted.Ref), "yt:video:"),
			ChannelID: channelID,
			Deleted:   true,
		})
	}
	return notifications, nil
}

// youtubeNotificationAction decides what one notification leads to. Only the connected
// channel's videos are acted on; a tombstone that names no channel is acted on only for
// a video that is already imported.
func youtubeNotificationAction(notification YouTubeNotification, channelID string, imported, autoImport bool) string {
	if channelID == "" || !youtubeVideoIDPattern.MatchString(notification.VideoID) {
		return youtubeNoticeIgnore
	}
	if notification.Deleted {
		if notification.ChannelID != "" && notification.ChannelID != channelID {
			return youtubeNoticeIgnore
		}
		if imported {
			return youtubeNoticeSync
		}
		if notification.ChannelID == "" {
			return youtubeNoticeIgnore
		}
		return youtubeNoticeGone
	}
	if notification.ChannelID != channelID {
		return youtubeNoticeIgnore
	}
	if imported {
		return youtubeNoticeSync
	}
	if autoImport {
		return youtubeNoticeImport
	}
	return youtubeNoticeNew
}

// HandleNotification acts on a push notification whose signature has been verified. An
// imported video is re-synced. A video that is not imported drops the cached uploads
// index, so the next lookup shows it, and is imported at once when the owner has
// auto-import on. It records when the notification arrived.
func (s *YouTubeService) HandleNotification(ctx context.Context, tenantCtx *tenant.Context, body []byte) error {
	notifications, err := ParseYouTubeNotification(body)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrYouTubeInvalidNotification, err)
	}

	cfg := tenantCtx.Config
	noticeAt := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.configService.UpdateAdvanced(tenantCtx, func(next *tenant.Config) error {
		next.YouTubeWebSubLastNotice = noticeAt
		return nil
	}); err != nil {
		s.logger.System().Warn("Failed to persist the youtube notification time", "error", err, "tenantId", tenantCtx.TenantID)
	}

	// Without a grant nothing can be read from YouTube; reconciliation resumes on reconnect.
	if !s.IsConfigured(tenantCtx) {
		return nil
	}

	for _, notification := range notifications {
		imported := false
		if youtubeVideoIDPattern.MatchString(notification.VideoID) {
			existing, err := s.resourceService.GetByYouTubeVideoID(tenantCtx, notification.VideoID)
			if err != nil {
				return err
			}
			imported = existing != nil
		}

		action := youtubeNotificationAction(notification, cfg.YouTubeChannelID, imported, cfg.YouTubeAutoImport)
		switch action {
		case youtubeNoticeSync:
			if _, err := s.SyncVideo(ctx, tenantCtx, notification.VideoID); err != nil {
				return err
			}
		case youtubeNoticeImport:
			s.dropUploadsIndex(tenantCtx)
			if _, err := s.ImportVideos(ctx, tenantCtx, []string{notification.VideoID}, cfg.YouTubeAutoImportGroup); err != nil {
				return err
			}
		case youtubeNoticeNew, youtubeNoticeGone:
			s.dropUploadsIndex(tenantCtx)
		}
		s.logger.System().Info("YouTube notification handled", "tenantId", tenantCtx.TenantID, "videoId", notification.VideoID, "deleted", notification.Deleted, "action", action)
	}
	return nil
}

// ErrYouTubeInvalidNotification means a push notification's body is not a feed.
var ErrYouTubeInvalidNotification = errors.New("invalid youtube notification")
