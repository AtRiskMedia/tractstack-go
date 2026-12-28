package services

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"
)

const aHost = "http://127.0.0.1:8081/api/local"

func withSecret(t *testing.T, secret string) {
	t.Helper()
	previous := pkgconfig.ProvisioningSecret
	pkgconfig.ProvisioningSecret = secret
	t.Cleanup(func() { pkgconfig.ProvisioningSecret = previous })
}

func TestWhoWritesOnAHostedSite(t *testing.T) {
	cases := []struct {
		name, secret string
		cfg          tenant.Config
		want         tenant.Module
	}{
		{"a host", "s", tenant.Config{SaaSEndpoint: aHost}, tenant.ModuleIncluded},
		{"a host and a key for transcripts", "s", tenant.Config{SaaSEndpoint: aHost, AAIAPIKey: "k"}, tenant.ModuleIncluded},
		{"a host and an own key that was chosen", "s", tenant.Config{SaaSEndpoint: aHost, ClaudeAPIKey: "k", TextService: "claude"}, tenant.ModuleClaude},
		{"a chosen key that was removed", "s", tenant.Config{SaaSEndpoint: aHost, TextService: "claude"}, tenant.ModuleIncluded},
		{"chosen back", "s", tenant.Config{SaaSEndpoint: aHost, ClaudeAPIKey: "k", TextService: "included"}, tenant.ModuleIncluded},
		{"an install without the secret", "", tenant.Config{SaaSEndpoint: aHost}, ""},
		{"no host", "s", tenant.Config{AAIAPIKey: "k"}, tenant.ModuleAAI},
		{"no host and no key", "s", tenant.Config{}, ""},
	}
	for _, tc := range cases {
		withSecret(t, tc.secret)
		if got, _ := tenant.TextVendor(&tc.cfg); got != tc.want {
			t.Errorf("%s: %q writes, want %q", tc.name, got, tc.want)
		}
	}
}

func TestAHostedCall(t *testing.T) {
	withSecret(t, "the-secret")
	t.Setenv("ANTHROPIC_API_KEY", "of-the-host")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "of-the-host")
	var asked *http.Request
	refusal, status := "", 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r
		w.Header().Set("x-should-retry", "false")
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `{"type":"error","error":{"type":%q,"message":"no"}}`, refusal)
	}))
	defer server.Close()
	service := NewLLMService(testsupport.QuietLogger(t))
	// The address is the site's own setting, with or without a last "/".
	site := &tenant.Context{TenantID: "bikes", Config: &tenant.Config{SaaSEndpoint: server.URL + "/api/local/"}}

	for _, tc := range []struct {
		status int
		kind   string
		want   LLMErrorKind
	}{{402, "billing_error", LLMCredit}, {401, "authentication_error", LLMKey}, {529, "overloaded_error", LLMBusy}, {400, "invalid_request_error", LLMFailed}} {
		status, refusal = tc.status, tc.kind
		_, err := service.Complete(site, LLMCall{User: "x"})
		wantLLMKind(t, err, tc.want, tenant.ModuleIncluded)
	}
	if asked.URL.Path != "/api/local/ai/v1/messages" || asked.Header.Get("X-Provisioning-Secret") != "the-secret" || asked.Header.Get("X-Tenant-ID") != "bikes" || asked.Header.Get("X-Draft") != "" {
		t.Errorf("asked %s with %v", asked.URL.Path, asked.Header)
	}
	if asked.Header.Get("Authorization") != "" || asked.Header.Get("X-Api-Key") != "" {
		t.Errorf("a key was sent: %v", asked.Header)
	}
	_, _ = service.Complete(site, LLMCall{User: "x", Draft: true})
	if asked.Header.Get("X-Draft") != "1" {
		t.Error("a draft's call does not say so")
	}

	server.Close()
	_, err := service.Complete(site, LLMCall{User: "x"})
	wantLLMKind(t, err, LLMBusy, tenant.ModuleIncluded)
	if _, err := service.Hosted(site); err == nil {
		t.Error("a state from a server that is away")
	}
	if models, _, err := service.Models(site); err != nil || len(models) != 2 {
		t.Errorf("models %v, %v", models, err)
	}
}

// Two sites of one install, one of them a host's: only that one asks the host for
// anything, and each host is asked at the address its own site has.
func TestOnlyASiteWithAHostAsksOne(t *testing.T) {
	withSecret(t, "the-secret")
	var first, second atomic.Int32
	state := func(count *atomic.Int32, plan string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			count.Add(1)
			switch r.URL.Path {
			case "/ai/state":
				_ = json.NewEncoder(w).Encode(map[string]any{"plan": plan, "left": 40, "pointsAWeek": 1250, "toBegin": 500,
					"notice": "12 days left.", "contact": "host@example.com", "offers": []map[string]string{{"id": "gold-plan", "label": "Get Gold"}}})
			case "/buy":
				var asked struct{ What string }
				_ = json.NewDecoder(r.Body).Decode(&asked)
				_ = json.NewEncoder(w).Encode(map[string]string{"url": "https://pay.example/" + asked.What + "/" + r.Header.Get("X-Tenant-ID")})
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
	}
	one, two := state(&first, "Free"), state(&second, "Pro")
	defer one.Close()
	defer two.Close()
	service := NewLLMService(testsupport.QuietLogger(t))
	bikes := &tenant.Context{TenantID: "bikes", Config: &tenant.Config{SaaSEndpoint: one.URL}}
	boats := &tenant.Context{TenantID: "boats", Config: &tenant.Config{SaaSEndpoint: two.URL}}
	own := &tenant.Context{TenantID: "own", Config: &tenant.Config{ClaudeAPIKey: "k"}}

	got, err := service.Hosted(bikes)
	if err != nil || got.Plan != "Free" || got.Left != 40 || got.ToBegin != 500 || got.Notice != "12 days left." || got.Contact != "host@example.com" ||
		len(got.Offers) != 1 || got.Offers[0] != (HostOffer{ID: "gold-plan", Label: "Get Gold"}) {
		t.Errorf("the state of a hosted site: %+v, %v", got, err)
	}
	if got, err := service.Hosted(boats); err != nil || got.Plan != "Pro" {
		t.Errorf("the state at another host: %+v, %v", got, err)
	}
	// What is bought is the host's word, passed on as it is.
	if url, err := service.Buy(bikes, "gold-plan"); err != nil || url != "https://pay.example/gold-plan/bikes" {
		t.Errorf("buying: %q, %v", url, err)
	}
	if first.Load() != 2 || second.Load() != 1 {
		t.Errorf("the hosts were asked %d and %d times", first.Load(), second.Load())
	}

	if _, err := service.Hosted(own); err != ErrNoHost {
		t.Errorf("a site without a host: %v", err)
	}
	if _, err := service.Buy(own, "points"); err != ErrNoHost {
		t.Errorf("a site without a host buys: %v", err)
	}
	if service.Included(own.Config) || !service.Included(bikes.Config) {
		t.Error("who writes on points")
	}
	// On an install without the secret nothing is sent anywhere, whatever a site's file says.
	withSecret(t, "")
	if _, err := service.Hosted(bikes); err != ErrNoHost {
		t.Errorf("without the secret: %v", err)
	}
	if first.Load() != 2 || second.Load() != 1 {
		t.Errorf("a host was asked by a site that has none: %d and %d", first.Load(), second.Load())
	}

	// A host that answers without a plan's name has said nothing.
	withSecret(t, "the-secret")
	empty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"left": 5}`)) }))
	defer empty.Close()
	if _, err := service.Hosted(&tenant.Context{TenantID: "bikes", Config: &tenant.Config{SaaSEndpoint: empty.URL}}); err == nil {
		t.Error("a state without a plan was taken")
	}
}

// The host's address is given in the set-up call, by a caller with the secret, and is kept
// through every later save. Nobody else can give it: the site's secret is sent there.
func TestTheHostIsKeptAndOnlyFromTheSetUpCall(t *testing.T) {
	useRepoRoot(t)
	svc := newInitTestService(t, true, testProvisioningSecret, sharedNodeRegistry)
	for _, address := range []string{"127.0.0.1:8081/api/local", "ftp://127.0.0.1/api/local", "http:///api/local", "http://user:pw@127.0.0.1/api", "http://127.0.0.1:8081/api/local?x=1"} {
		request := newTenantRequest("bikes")
		request.SaaSEndpoint = address
		wantRefusal(t, svc.InitializeTenant(request, testProvisioningSecret), SetupInvalid)
		assertNothingWritten(t, "bikes")
	}

	// An install without the secret is set up by a browser, which gives no host.
	alone := newInitTestService(t, false, "", `{"tenants":{}}`)
	wantRefusal(t, alone.InitializeTenant(ProvisionRequest{TenantID: "default", AdminEmail: "a@example.com", AdminPassword: "password-123", SaaSEndpoint: aHost}, ""), SetupInvalid)

	svc = newInitTestService(t, true, testProvisioningSecret, sharedNodeRegistry)
	request := newTenantRequest("bikes")
	request.SaaSEndpoint = aHost
	if err := svc.InitializeTenant(request, testProvisioningSecret); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(pkgconfig.BackendPath, "config", "bikes", "env.json")
	kept := func() string {
		t.Helper()
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var settings map[string]any
		if err := json.Unmarshal(raw, &settings); err != nil {
			t.Fatal(err)
		}
		for _, gone := range []string{"HOSTED_PLAN", "HOSTED_ENDS_ON", "HOSTED_OFFLINE"} {
			if _, there := settings[gone]; there {
				t.Errorf("%s is kept: %s", gone, raw)
			}
		}
		address, _ := settings["TRACTSTACK_SAAS_ENDPOINT"].(string)
		return address
	}
	if kept() != aHost {
		t.Errorf("the set-up call's host was not kept: %q", kept())
	}

	// A later save of any other setting keeps it.
	config := NewConfigService(testsupport.QuietLogger(t))
	loaded, err := tenant.LoadTenantConfig("bikes", testsupport.QuietLogger(t))
	if err != nil {
		t.Fatal(err)
	}
	if loaded.SaaSEndpoint != aHost {
		t.Errorf("the host as it is read back: %q", loaded.SaaSEndpoint)
	}
	loaded.StagingMode = true
	if err := config.saveAdvancedConfig(loaded); err != nil {
		t.Fatal(err)
	}
	if kept() != aHost {
		t.Errorf("a later save lost the host: %q", kept())
	}

	// A site without a host has no such line at all, not an empty one.
	if err := svc.InitializeTenant(newTenantRequest("boats"), testProvisioningSecret); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(pkgconfig.BackendPath, "config", "boats", "env.json"))
	if err != nil || strings.Contains(string(raw), "TRACTSTACK_SAAS_ENDPOINT") {
		t.Errorf("a site that no host set up: %v\n%s", err, raw)
	}
}

// No save from StoryKeep can name the host: the request has no place for it.
func TestNoAdminCanSetTheHost(t *testing.T) {
	request := reflect.TypeOf(AdvancedConfigUpdateRequest{})
	for i := range request.NumField() {
		if tag := request.Field(i).Tag.Get("json"); strings.Contains(strings.ToUpper(tag), "SAAS") || strings.Contains(strings.ToUpper(tag), "ENDPOINT") {
			t.Errorf("AdvancedConfigUpdateRequest takes %s", tag)
		}
	}
	var update AdvancedConfigUpdateRequest
	if err := json.Unmarshal([]byte(`{"TRACTSTACK_SAAS_ENDPOINT": "http://elsewhere.example/api", "STAGING_MODE": true}`), &update); err != nil {
		t.Fatal(err)
	}
	cfg := &tenant.Config{TenantID: "bikes", SaaSEndpoint: aHost}
	if err := NewConfigService(testsupport.QuietLogger(t)).ProcessAdvancedConfigUpdate(&update, cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.SaaSEndpoint != aHost || !cfg.StagingMode {
		t.Errorf("after a save that named another host: %q, staging mode %t", cfg.SaaSEndpoint, cfg.StagingMode)
	}
}

func TestWhatAHostsAddressMayBe(t *testing.T) {
	for address, want := range map[string]bool{
		aHost: true, "https://host.example/api/local": true, "http://[::1]:8081/api/local": true,
		"": false, "/api/local": false, "host.example": false, "file:///etc/passwd": false, "http://a@b/": false, "http://host.example/#x": false,
	} {
		if ValidSaaSEndpoint(address) != want {
			t.Errorf("%q: %t", address, !want)
		}
	}
}
