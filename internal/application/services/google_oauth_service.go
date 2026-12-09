// Package services provides business logic and orchestration for the application.
package services

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

const (
	googleCalendarEventsScope   = "https://www.googleapis.com/auth/calendar.events"
	googleCalendarReadonlyScope = "https://www.googleapis.com/auth/calendar.readonly"
	youtubeReadonlyScope        = "https://www.googleapis.com/auth/youtube.readonly"
)

// A purpose is the Google integration an OAuth round trip is for. Each purpose has its
// own scopes and its own token slot in the tenant config.
const (
	GoogleOAuthPurposeCalendar = "calendar"
	GoogleOAuthPurposeYouTube  = "youtube"
)

var googleRequiredScopes = []string{
	googleCalendarEventsScope,
	googleCalendarReadonlyScope,
}

var youtubeRequiredScopes = []string{
	youtubeReadonlyScope,
}

// NormalizeGoogleOAuthPurpose maps a `purpose` query value to a known purpose. An empty
// value is the calendar purpose.
func NormalizeGoogleOAuthPurpose(raw string) (string, error) {
	switch strings.TrimSpace(raw) {
	case "", GoogleOAuthPurposeCalendar:
		return GoogleOAuthPurposeCalendar, nil
	case GoogleOAuthPurposeYouTube:
		return GoogleOAuthPurposeYouTube, nil
	}
	return "", fmt.Errorf("unknown google oauth purpose")
}

func googleScopesForPurpose(purpose string) []string {
	if purpose == GoogleOAuthPurposeYouTube {
		return youtubeRequiredScopes
	}
	return googleRequiredScopes
}

type oauthStateRecord struct {
	TenantID  string
	Purpose   string
	ExpiresAt time.Time
}

// GoogleTokenPayload captures oauth token response fields needed by the system.
type GoogleTokenPayload struct {
	AccessToken  string `json:"access_token"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	Scope        string `json:"scope"`
}

// GoogleOAuthService encapsulates OAuth start/callback token exchange logic.
type GoogleOAuthService struct {
	logger   *logging.ChanneledLogger
	mu       sync.Mutex
	stateMap map[string]oauthStateRecord
}

// NewGoogleOAuthService constructs oauth service.
func NewGoogleOAuthService(logger *logging.ChanneledLogger) *GoogleOAuthService {
	return &GoogleOAuthService{
		logger:   logger,
		stateMap: map[string]oauthStateRecord{},
	}
}

// GenerateState creates a single-use state bound to tenant and purpose with a TTL. It
// also drops every expired state, so abandoned sign-ins do not pile up.
func (s *GoogleOAuthService) GenerateState(tenantID, purpose string) (string, error) {
	randomBytes := make([]byte, 32)
	if _, err := rand.Read(randomBytes); err != nil {
		return "", fmt.Errorf("failed to generate oauth state: %w", err)
	}
	state := base64.RawURLEncoding.EncodeToString(randomBytes)

	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for key, record := range s.stateMap {
		if now.After(record.ExpiresAt) {
			delete(s.stateMap, key)
		}
	}
	s.stateMap[state] = oauthStateRecord{
		TenantID:  tenantID,
		Purpose:   purpose,
		ExpiresAt: now.Add(config.GoogleOAuthStateTTL),
	}
	return state, nil
}

// ValidateAndConsumeState enforces the TTL and the tenant, deletes the state so it
// cannot be used twice, and returns the purpose it was created for.
func (s *GoogleOAuthService) ValidateAndConsumeState(tenantID, state string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.stateMap[state]
	if !ok {
		return "", fmt.Errorf("invalid oauth state")
	}
	if time.Now().After(record.ExpiresAt) {
		delete(s.stateMap, state)
		return "", fmt.Errorf("oauth state expired")
	}
	if record.TenantID != tenantID {
		return "", fmt.Errorf("oauth state tenant mismatch")
	}

	delete(s.stateMap, state)
	return record.Purpose, nil
}

// BuildAuthorizeURL builds Google oauth consent URL for the purpose's scopes.
func (s *GoogleOAuthService) BuildAuthorizeURL(tenantCtx *tenant.Context, purpose, redirectURI, state string) (string, error) {
	clientID := tenantCtx.Config.GoogleOAuthClientID
	if clientID == "" {
		return "", fmt.Errorf("google oauth client id not configured")
	}

	query := url.Values{}
	query.Set("client_id", clientID)
	query.Set("redirect_uri", redirectURI)
	query.Set("response_type", "code")
	query.Set("scope", strings.Join(googleScopesForPurpose(purpose), " "))
	query.Set("access_type", "offline")
	// The YouTube token is asked for on its own, so it never carries the calendar scopes.
	if purpose != GoogleOAuthPurposeYouTube {
		query.Set("include_granted_scopes", "true")
	}
	query.Set("prompt", "consent")
	query.Set("state", state)

	return "https://accounts.google.com/o/oauth2/v2/auth?" + query.Encode(), nil
}

// ExchangeCode exchanges authorization code for token payload.
func (s *GoogleOAuthService) ExchangeCode(ctx context.Context, tenantCtx *tenant.Context, purpose, code, redirectURI string) (*GoogleTokenPayload, error) {
	client := &http.Client{Timeout: config.GoogleOAuthHTTPTimeout}
	form := url.Values{}
	form.Set("code", code)
	form.Set("client_id", tenantCtx.Config.GoogleOAuthClientID)
	form.Set("client_secret", tenantCtx.Config.GoogleOAuthClientSecret)
	form.Set("redirect_uri", redirectURI)
	form.Set("grant_type", "authorization_code")

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://oauth2.googleapis.com/token", bytes.NewBufferString(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("failed to create oauth token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("oauth token exchange failed: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read oauth response: %w", err)
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("oauth token exchange failed: %s", string(body))
	}

	var payload GoogleTokenPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("failed to decode oauth response: %w", err)
	}
	if payload.AccessToken == "" {
		return nil, fmt.Errorf("oauth response missing access token")
	}
	if payload.Scope != "" {
		missingScopes := getMissingScopes(payload.Scope, googleScopesForPurpose(purpose))
		if len(missingScopes) > 0 {
			s.logger.System().Warn("OAuth scope differs from expected", "scope", payload.Scope, "missingScopes", strings.Join(missingScopes, ","))
		}
	}
	return &payload, nil
}

func getMissingScopes(grantedScopes string, requiredScopes []string) []string {
	granted := make(map[string]struct{})
	for _, scope := range strings.Fields(grantedScopes) {
		granted[strings.TrimSpace(scope)] = struct{}{}
	}

	missing := make([]string, 0, len(requiredScopes))
	for _, required := range requiredScopes {
		if _, ok := granted[required]; !ok {
			missing = append(missing, required)
		}
	}
	return missing
}

// RevokeToken revokes a Google access or refresh token. Google revokes every scope the
// Google account granted to the project, not only the given token's.
func (s *GoogleOAuthService) RevokeToken(ctx context.Context, token string) error {
	client := &http.Client{Timeout: config.GoogleOAuthHTTPTimeout}
	form := url.Values{}
	form.Set("token", token)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://oauth2.googleapis.com/revoke", bytes.NewBufferString(form.Encode()))
	if err != nil {
		return fmt.Errorf("failed to create oauth revoke request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("oauth revoke failed: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("oauth revoke failed: %s", string(body))
	}
	return nil
}

// RefreshAccessToken refreshes a Google access token using the given refresh token,
// which is the calendar slot's or the YouTube slot's.
func (s *GoogleOAuthService) RefreshAccessToken(ctx context.Context, tenantCtx *tenant.Context, refreshToken string) (*GoogleTokenPayload, error) {
	client := &http.Client{Timeout: config.GoogleOAuthHTTPTimeout}
	form := url.Values{}
	form.Set("client_id", tenantCtx.Config.GoogleOAuthClientID)
	form.Set("client_secret", tenantCtx.Config.GoogleOAuthClientSecret)
	form.Set("refresh_token", refreshToken)
	form.Set("grant_type", "refresh_token")

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://oauth2.googleapis.com/token", bytes.NewBufferString(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("failed to create oauth refresh request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("oauth refresh failed: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read oauth refresh response: %w", err)
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("oauth refresh failed: %s", string(body))
	}

	var payload GoogleTokenPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("failed to decode oauth refresh payload: %w", err)
	}
	if payload.AccessToken == "" {
		return nil, fmt.Errorf("oauth refresh missing access token")
	}
	if payload.RefreshToken == "" {
		payload.RefreshToken = refreshToken
	}
	return &payload, nil
}
