package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// hostedBase is where the tractstack-saas on this server answers its sites. It takes a
// caller that holds the provisioning secret, which the installer gave to both.
const hostedBase = "http://127.0.0.1:8081/api/local"

const (
	// PointsToBegin is what must be left before a draft begins.
	PointsToBegin = 500

	hostedTimeout        = 5 * time.Second
	hostedMaxTokens      = 20_000
	hostedMaxDraftTokens = 32_000
)

// HostedState is how a hosted site stands, as tractstack-saas knows it.
type HostedState struct {
	// Status is live, stopped (by the host) or ended (its plan).
	Status string `json:"status"`
	Plan   string `json:"plan"`
	Left   int    `json:"left"`
	// PointsAWeek is what the plan gives this week.
	PointsAWeek int `json:"pointsAWeek"`
	// NewOn is when the next points come; nil when none will.
	NewOn *time.Time `json:"newOn,omitempty"`
	// EndsOn is the end of the free days, on the free plan.
	EndsOn  *time.Time `json:"endsOn,omitempty"`
	Offline bool       `json:"offline"`
	// Paid says the site has a customer page.
	Paid bool `json:"paid"`
}

// hostedSiteID is a site's id at tractstack-saas: a tenant's own on a multi install, and
// on any other the install's.
func hostedSiteID(tenantID string) string {
	if !config.EnableMultiTenant {
		if target, ok := PublishTargetFromBackend(config.BackendPath); ok {
			return target.Site
		}
	}
	return tenantID
}

// PointAtHost sends the hosted calls to another address, for tests.
func (s *LLMService) PointAtHost(base string) {
	s.hosted = base
	s.included.baseURL = base + "/ai"
}

// Included says that a site writes with the points of its plan.
func (s *LLMService) Included(cfg *tenant.Config) bool {
	vendor, ok := tenant.TextVendor(cfg)
	return ok && vendor == tenant.ModuleIncluded
}

// Hosted asks tractstack-saas how a hosted site stands.
func (s *LLMService) Hosted(t *tenant.Context) (*HostedState, error) {
	var state HostedState
	if err := s.askHost(t, http.MethodGet, "/ai/state", nil, &state); err != nil {
		return nil, err
	}
	if state.Status == "" || state.Plan == "" {
		return nil, errors.New("tractstack-saas gave no state")
	}
	return &state, nil
}

// Buy asks tractstack-saas for the address where a hosted site pays: for Starter
// ("starter"), for points ("points"), or for its customer page ("card").
func (s *LLMService) Buy(t *tenant.Context, what string) (string, error) {
	body, err := json.Marshal(map[string]string{"what": what})
	if err != nil {
		return "", err
	}
	var answer struct {
		URL string `json:"url"`
	}
	if err := s.askHost(t, http.MethodPost, "/buy", bytes.NewReader(body), &answer); err != nil {
		return "", err
	}
	if answer.URL == "" {
		return "", errors.New("tractstack-saas gave no address to pay at")
	}
	return answer.URL, nil
}

func (s *LLMService) askHost(t *tenant.Context, method, path string, body io.Reader, into any) error {
	ctx, cancel := context.WithTimeout(context.Background(), hostedTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, method, s.hosted+path, body)
	if err != nil {
		return err
	}
	request.Header.Set("X-Provisioning-Secret", config.ProvisioningSecret)
	request.Header.Set("X-Tenant-ID", hostedSiteID(t.TenantID))
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("tractstack-saas answered %d", response.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(into)
}
