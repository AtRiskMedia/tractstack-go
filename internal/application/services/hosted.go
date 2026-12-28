package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// A site that a host set up has one setting of its own, TRACTSTACK_SAAS_ENDPOINT: the
// address its host answers it at. With it the site writes on the host's points and shows
// what the host says of it. The site has nothing else of a host: no plan, no price, no
// address to write to and no list of what can be bought. All of that is asked for, each
// time, and shown as it comes.
//
// The host is asked for:
//
//	POST <endpoint>/ai/v1/messages     the writing (llm_provider_claude.go)
//	GET  <endpoint>/ai/state           how the site stands (Hosted)
//	POST <endpoint>/buy                where to pay for an offer (Buy)
//	GET, DELETE <endpoint>/suitcase/<token>   the draft of an order (AskHostForSuitcase)
//
// Each call has the install's provisioning secret and the site's id. So the setting is
// taken only from the set-up call that proves itself with that secret, and no admin can
// change it: whoever sets the address is sent the secret.

const (
	hostedTimeout        = 5 * time.Second
	hostedMaxTokens      = 20_000
	hostedMaxDraftTokens = 32_000
)

// HostOffer is one thing a hosted site may buy now: what its button says, and the word
// that is sent back to the host for it.
type HostOffer struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// HostedState is how a hosted site stands, in its host's own words.
type HostedState struct {
	// Plan is the plan's name, as it is shown.
	Plan string `json:"plan"`
	Left int    `json:"left"`
	// PointsAWeek is what the plan gives this week.
	PointsAWeek int `json:"pointsAWeek"`
	// NewOn is when the next points come; nil when none will.
	NewOn *time.Time `json:"newOn,omitempty"`
	// ToBegin is the points that must be left before a draft begins.
	ToBegin int `json:"toBegin"`
	// Notice is one line for the site's admins, or empty.
	Notice string `json:"notice"`
	// Contact is where the host is written to.
	Contact string      `json:"contact"`
	Offers  []HostOffer `json:"offers"`
}

// ErrNoHost is a site that no host set up.
var ErrNoHost = errors.New("this site has no host")

// ValidSaaSEndpoint says whether a host's address can be kept: an absolute http or https
// address with a host in it, and nothing after the path.
func ValidSaaSEndpoint(endpoint string) bool {
	parsed, err := url.Parse(endpoint)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != "" &&
		parsed.User == nil && parsed.RawQuery == "" && parsed.Fragment == "" && endpoint == strings.TrimSpace(endpoint)
}

// hostOf is where a site's host answers it, or "".
func hostOf(cfg *tenant.Config) string {
	if cfg == nil {
		return ""
	}
	return strings.TrimRight(strings.TrimSpace(cfg.SaaSEndpoint), "/")
}

// hostedSiteID is a site's id at its host: a tenant's own on a multi install, and on any
// other the install's.
func hostedSiteID(tenantID string) string {
	if !config.EnableMultiTenant {
		if target, ok := PublishTargetFromBackend(config.BackendPath); ok {
			return target.Site
		}
	}
	return tenantID
}

// Included says that a site writes with the points of its plan.
func (s *LLMService) Included(cfg *tenant.Config) bool {
	vendor, ok := tenant.TextVendor(cfg)
	return ok && vendor == tenant.ModuleIncluded
}

// Hosted asks a site's host how the site stands.
func (s *LLMService) Hosted(t *tenant.Context) (*HostedState, error) {
	var state HostedState
	if err := askHost(t, http.MethodGet, "/ai/state", nil, &state); err != nil {
		return nil, err
	}
	if state.Plan == "" {
		return nil, errors.New("the host gave no state")
	}
	if state.Offers == nil {
		state.Offers = []HostOffer{}
	}
	return &state, nil
}

// Buy asks a site's host for the address where the site pays for one of its offers.
func (s *LLMService) Buy(t *tenant.Context, what string) (string, error) {
	body, err := json.Marshal(map[string]string{"what": what})
	if err != nil {
		return "", err
	}
	var answer struct {
		URL string `json:"url"`
	}
	if err := askHost(t, http.MethodPost, "/buy", bytes.NewReader(body), &answer); err != nil {
		return "", err
	}
	if answer.URL == "" {
		return "", errors.New("the host gave no address to pay at")
	}
	return answer.URL, nil
}

// hostRequest makes a request to a site's host, with what proves the site.
func hostRequest(ctx context.Context, t *tenant.Context, method, path string, body io.Reader) (*http.Request, error) {
	base := hostOf(t.CurrentConfig())
	if base == "" || !tenant.ModuleConnected(t.CurrentConfig(), tenant.ModuleIncluded) {
		return nil, ErrNoHost
	}
	request, err := http.NewRequestWithContext(ctx, method, base+path, body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("X-Provisioning-Secret", config.ProvisioningSecret)
	request.Header.Set("X-Tenant-ID", hostedSiteID(t.TenantID))
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	return request, nil
}

func askHost(t *tenant.Context, method, path string, body io.Reader, into any) error {
	ctx, cancel := context.WithTimeout(context.Background(), hostedTimeout)
	defer cancel()
	request, err := hostRequest(ctx, t, method, path, body)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("the host answered %d", response.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(into)
}

// AskHostForSuitcase asks a site's host for the draft the site was ordered with, or, with
// DELETE, to delete its copy. The caller closes the answer's body.
func AskHostForSuitcase(client *http.Client, t *tenant.Context, method, token string) (*http.Response, error) {
	request, err := hostRequest(context.Background(), t, method, "/suitcase/"+url.PathEscape(token), nil)
	if err != nil {
		return nil, err
	}
	return client.Do(request)
}
