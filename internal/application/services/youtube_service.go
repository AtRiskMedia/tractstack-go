// Package services provides business logic and orchestration for the application.
package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"golang.org/x/sync/singleflight"
)

// youtubeAPIBase is where the YouTube Data API is called. It is a variable so a test can
// stand a local server in for YouTube.
var youtubeAPIBase = "https://www.googleapis.com/youtube/v3"

// ErrYouTubeNoChannel means the Google account that signed in has no YouTube channel.
var ErrYouTubeNoChannel = errors.New("google account has no youtube channel")

// YouTubeChannel is the connected channel as resolved from channels.list.
type YouTubeChannel struct {
	ID                string
	UploadsPlaylistID string
	Title             string
	Avatar            string
}

// YouTubeService performs authenticated, read-only YouTube Data API calls for the
// tenant's connected channel.
type YouTubeService struct {
	logger          *logging.ChanneledLogger
	oauthService    *GoogleOAuthService
	configService   *ConfigService
	resourceService *ResourceService
	requestGroup    singleflight.Group

	// Push topics Disconnect has asked the hub to unsubscribe, by tenant id, with how long
	// the hub has to verify it. In memory: the channel keys are already cleared.
	pendingUnsubscribes map[string]youtubePendingUnsubscribe
	unsubscribeMutex    sync.Mutex
}

// NewYouTubeService constructs the YouTube service.
func NewYouTubeService(
	logger *logging.ChanneledLogger,
	oauthService *GoogleOAuthService,
	configService *ConfigService,
	resourceService *ResourceService,
) *YouTubeService {
	return &YouTubeService{
		logger:          logger,
		oauthService:    oauthService,
		configService:   configService,
		resourceService: resourceService,

		pendingUnsubscribes: make(map[string]youtubePendingUnsubscribe),
	}
}

// IsConfigured indicates the tenant's YouTube module is connected.
func (s *YouTubeService) IsConfigured(tenantCtx *tenant.Context) bool {
	return tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleYouTube)
}

// ensureAccessToken returns a valid access token from the YouTube slot, refreshing it
// when needed, or always when force is set. It mirrors
// GoogleCalendarService.ensureAccessToken. A revoked grant clears the YouTube slot only
// and records when; the channel keys and the calendar slot are left as they are. It
// reads the tenant's currently published config, not the caller's snapshot, so a long
// pass on one context sees a token another call has just stored or cleared.
func (s *YouTubeService) ensureAccessToken(ctx context.Context, tenantCtx *tenant.Context, force bool) (string, error) {
	cur := tenantCtx.CurrentConfig()
	if !tenant.ModuleConnected(cur, tenant.ModuleYouTube) {
		return "", fmt.Errorf("youtube not connected")
	}

	needsRefresh := force || cur.YouTubeAccessToken == ""
	if !needsRefresh && cur.YouTubeTokenExpiry != "" {
		expiry, err := time.Parse(time.RFC3339, cur.YouTubeTokenExpiry)
		if err != nil || time.Now().Add(config.GoogleOAuthRefreshLead).After(expiry) {
			needsRefresh = true
		}
	}

	if !needsRefresh {
		return cur.YouTubeAccessToken, nil
	}

	var payload *GoogleTokenPayload
	var err error
	for attempt := 1; attempt <= config.GoogleOAuthRefreshRetries; attempt++ {
		payload, err = s.oauthService.RefreshAccessToken(ctx, tenantCtx, cur.YouTubeRefreshToken)
		if err == nil {
			break
		}

		if strings.Contains(err.Error(), "invalid_grant") {
			_, _ = s.configService.UpdateAdvanced(tenantCtx, func(cfg *tenant.Config) error {
				cfg.YouTubeAccessToken = ""
				cfg.YouTubeRefreshToken = ""
				cfg.YouTubeTokenExpiry = ""
				if cfg.YouTubeDisconnectedAt == "" {
					cfg.YouTubeDisconnectedAt = time.Now().UTC().Format(time.RFC3339)
				}
				return nil
			})
			return "", fmt.Errorf("%w: %v", ErrYouTubeDisconnected, err)
		}

		if attempt < config.GoogleOAuthRefreshRetries {
			backoff := float64(config.GoogleOAuthRefreshBackoffBase) * math.Pow(2, float64(attempt-1))
			if time.Duration(backoff) > config.GoogleOAuthRefreshBackoffMax {
				backoff = float64(config.GoogleOAuthRefreshBackoffMax)
			}
			time.Sleep(time.Duration(backoff))
		}
	}
	if err != nil {
		return "", err
	}

	expiry := time.Now().Add(time.Duration(payload.ExpiresIn) * time.Second).UTC()
	if _, saveErr := s.configService.UpdateAdvanced(tenantCtx, func(cfg *tenant.Config) error {
		cfg.YouTubeAccessToken = payload.AccessToken
		cfg.YouTubeRefreshToken = payload.RefreshToken
		cfg.YouTubeTokenExpiry = expiry.Format(time.RFC3339)
		return nil
	}); saveErr != nil {
		s.logger.System().Warn("Failed to persist refreshed youtube token", "error", saveErr, "tenantId", tenantCtx.TenantID)
	}

	return payload.AccessToken, nil
}

// OwnChannel is the connected channel's id, with a token that may read it.
func (s *YouTubeService) OwnChannel(ctx context.Context, tenantCtx *tenant.Context) (channelID, token string, err error) {
	token, err = s.ensureAccessToken(ctx, tenantCtx, false)
	return tenantCtx.CurrentConfig().YouTubeChannelID, token, err
}

// Get calls a YouTube Data API method for the tenant's connected channel. resource is
// the path under /youtube/v3 (for example "channels").
func (s *YouTubeService) Get(ctx context.Context, tenantCtx *tenant.Context, resource string, query url.Values, responseBody any) error {
	accessToken, err := s.ensureAccessToken(ctx, tenantCtx, false)
	if err != nil {
		return err
	}
	err = s.getWithToken(ctx, accessToken, resource, query, responseBody)

	// A token revoked at Google is refused before its stored expiry. One forced refresh
	// either yields a working token or reaches invalid_grant, which clears the slot.
	var apiErr *youtubeAPIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized {
		accessToken, refreshErr := s.ensureAccessToken(ctx, tenantCtx, true)
		if refreshErr != nil {
			return refreshErr
		}
		return s.getWithToken(ctx, accessToken, resource, query, responseBody)
	}
	return err
}

// youtubeAPIError is a non-2xx answer from the YouTube Data API.
type youtubeAPIError struct {
	Status int
	Body   string
}

func (e *youtubeAPIError) Error() string {
	return fmt.Sprintf("youtube api error: %s", e.Body)
}

// ErrYouTubeDisconnected means the YouTube grant was revoked at Google.
var ErrYouTubeDisconnected = errors.New("youtube oauth disconnected")

func (s *YouTubeService) getWithToken(ctx context.Context, accessToken, resource string, query url.Values, responseBody any) error {
	endpoint := youtubeAPIBase + "/" + resource
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")

	client := &http.Client{Timeout: config.YouTubeRequestTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return &youtubeAPIError{Status: resp.StatusCode, Body: string(raw)}
	}
	if responseBody != nil {
		if err := json.Unmarshal(raw, responseBody); err != nil {
			return err
		}
	}
	return nil
}

// ResolveChannel returns the channel the given access token signed in as, from one
// channels.list?mine=true call (1 quota unit). It takes the token as an argument so the
// connect flow can resolve the channel before anything is stored. An account with no
// channel returns ErrYouTubeNoChannel.
func (s *YouTubeService) ResolveChannel(ctx context.Context, accessToken string) (*YouTubeChannel, error) {
	query := url.Values{}
	query.Set("part", "snippet,contentDetails")
	query.Set("mine", "true")

	var resp struct {
		Items []struct {
			ID      string `json:"id"`
			Snippet struct {
				Title      string `json:"title"`
				Thumbnails struct {
					Default struct {
						URL string `json:"url"`
					} `json:"default"`
				} `json:"thumbnails"`
			} `json:"snippet"`
			ContentDetails struct {
				RelatedPlaylists struct {
					Uploads string `json:"uploads"`
				} `json:"relatedPlaylists"`
			} `json:"contentDetails"`
		} `json:"items"`
	}
	if err := s.getWithToken(ctx, accessToken, "channels", query, &resp); err != nil {
		// Google documents this 401 for a Google account without a YouTube channel.
		if strings.Contains(err.Error(), "youtubeSignupRequired") {
			return nil, ErrYouTubeNoChannel
		}
		return nil, err
	}
	if len(resp.Items) == 0 || resp.Items[0].ID == "" {
		return nil, ErrYouTubeNoChannel
	}

	item := resp.Items[0]
	if item.ContentDetails.RelatedPlaylists.Uploads == "" {
		return nil, fmt.Errorf("youtube channel %s has no uploads playlist", item.ID)
	}
	return &YouTubeChannel{
		ID:                item.ID,
		UploadsPlaylistID: item.ContentDetails.RelatedPlaylists.Uploads,
		Title:             item.Snippet.Title,
		Avatar:            item.Snippet.Thumbnails.Default.URL,
	}, nil
}
