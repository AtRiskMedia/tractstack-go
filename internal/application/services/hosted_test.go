package services

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"
)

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
		{"a plan", "s", tenant.Config{HostedPlan: "free"}, tenant.ModuleIncluded},
		{"a plan and a key for transcripts", "s", tenant.Config{HostedPlan: "free", AAIAPIKey: "k"}, tenant.ModuleIncluded},
		{"a plan and an own key that was chosen", "s", tenant.Config{HostedPlan: "pro", ClaudeAPIKey: "k", TextService: "claude"}, tenant.ModuleClaude},
		{"a chosen key that was removed", "s", tenant.Config{HostedPlan: "pro", TextService: "claude"}, tenant.ModuleIncluded},
		{"chosen back", "s", tenant.Config{HostedPlan: "pro", ClaudeAPIKey: "k", TextService: "included"}, tenant.ModuleIncluded},
		{"a copy without the secret", "", tenant.Config{HostedPlan: "free"}, ""},
		{"no plan", "s", tenant.Config{AAIAPIKey: "k"}, tenant.ModuleAAI},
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
	service.PointAtHost(server.URL)
	site := &tenant.Context{TenantID: "bikes", Config: &tenant.Config{HostedPlan: "free"}}

	for _, tc := range []struct {
		status int
		kind   string
		want   LLMErrorKind
	}{{402, "billing_error", LLMCredit}, {401, "authentication_error", LLMKey}, {529, "overloaded_error", LLMBusy}, {400, "invalid_request_error", LLMFailed}} {
		status, refusal = tc.status, tc.kind
		_, err := service.Complete(site, LLMCall{User: "x"})
		wantLLMKind(t, err, tc.want, tenant.ModuleIncluded)
	}
	if asked.URL.Path != "/ai/v1/messages" || asked.Header.Get("X-Provisioning-Secret") != "the-secret" || asked.Header.Get("X-Tenant-ID") != "bikes" || asked.Header.Get("X-Draft") != "" {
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

func TestAHostedPlanIsKeptAndOnlyFromTheHost(t *testing.T) {
	useRepoRoot(t)
	svc := newInitTestService(t, true, testProvisioningSecret, sharedNodeRegistry)
	request := newTenantRequest("bikes")
	request.HostedPlan = "gold"
	wantRefusal(t, svc.InitializeTenant(request, testProvisioningSecret), SetupInvalid)
	assertNothingWritten(t, "bikes")

	alone := newInitTestService(t, false, "", `{"tenants":{}}`)
	wantRefusal(t, alone.InitializeTenant(ProvisionRequest{TenantID: "default", AdminEmail: "a@example.com", AdminPassword: "password-123", HostedPlan: "pro"}, ""), SetupInvalid)

	// A later save of any other setting keeps it.
	dir := filepath.Join(pkgconfig.BackendPath, "config", "bikes")
	if err := NewConfigService(testsupport.QuietLogger(t)).saveAdvancedConfig(&tenant.Config{TenantID: "bikes", HostedPlan: "free"}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "env.json"))
	if err != nil || !strings.Contains(string(raw), `"HOSTED_PLAN": "free"`) {
		t.Errorf("%v: %s", err, raw)
	}
}
