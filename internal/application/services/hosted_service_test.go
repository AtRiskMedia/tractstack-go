package services

import (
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

// What is said of a site is kept, and only an answer changes it.
func TestTheHostedPlanIsKept(t *testing.T) {
	withSecret(t, "s")
	previous := pkgconfig.BackendPath
	pkgconfig.BackendPath = t.TempDir()
	t.Cleanup(func() { pkgconfig.BackendPath = previous })
	said, status := "", 200
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(said))
	}))
	defer server.Close()
	logger := testsupport.QuietLogger(t)
	llm := NewLLMService(logger)
	llm.PointAtHost(server.URL)
	hosted := NewHostedService(llm, NewConfigService(logger), nil, logger)
	site := &tenant.Context{TenantID: "bikes", Config: &tenant.Config{TenantID: "bikes", HostedPlan: "free", ClaudeAPIKey: "own"}}
	path := filepath.Join(pkgconfig.BackendPath, "config", "bikes", "env.json")
	kept := func() string { raw, _ := os.ReadFile(path); return string(raw) }

	const offline = `{"status":"live","plan":"free","left":0,"pointsAWeek":0,"endsOn":"2026-12-01T05:00:00Z","offline":true,"paid":false}`
	said = offline
	if _, err := hosted.Ask(site); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"HOSTED_OFFLINE": true`, `"HOSTED_ENDS_ON": "2026-12-01T05:00:00Z"`, `"HOSTED_PLAN": "free"`, `"CLAUDE_API_KEY": "own"`} {
		if !strings.Contains(kept(), want) {
			t.Errorf("env.json lacks %s", want)
		}
	}
	// Nothing is written when nothing changed.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := hosted.Ask(site); err != nil || kept() != "" {
		t.Errorf("the same answer was written again, %v", err)
	}
	// Refused, cut off, or no answer at all: as it was.
	for _, answer := range []struct {
		status int
		said   string
	}{{529, offline}, {401, `{}`}, {200, `{}`}, {200, `<html>`}, {200, ``}} {
		status, said = answer.status, answer.said
		if _, err := hosted.Ask(site); err == nil || kept() != "" || !site.CurrentConfig().HostedOffline {
			t.Errorf("%d %q changed something, %v", answer.status, answer.said, err)
		}
	}
	// Paid for: back at once.
	status, said = 200, `{"status":"live","plan":"starter","left":1250,"pointsAWeek":1250,"offline":false,"paid":true}`
	if _, err := hosted.Ask(site); err != nil {
		t.Fatal(err)
	}
	if now := site.CurrentConfig(); now.HostedOffline || now.HostedEndsOn != "" || now.HostedPlan != "starter" || !strings.Contains(kept(), `"HOSTED_OFFLINE": false`) {
		t.Errorf("%+v", now)
	}
}
