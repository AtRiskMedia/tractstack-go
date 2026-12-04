package services

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// newFragmentTestService returns a fragment service whose content channel writes to
// content.log in logDir.
func newFragmentTestService(t *testing.T, logDir string) *FragmentService {
	t.Helper()
	logger, err := logging.NewChanneledLogger(&logging.LoggerConfig{
		OutputToFile:  true,
		LogDirectory:  logDir,
		JSONFormat:    true,
		DefaultLevel:  slog.LevelInfo,
		ChannelLevels: make(map[logging.Channel]slog.Level),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = logger.Close() })
	return NewFragmentService(nil, nil, nil, logger, nil, nil)
}

func fragmentTestTenant() *tenant.Context {
	return &tenant.Context{TenantID: "default", Config: &tenant.Config{BrandConfig: &types.BrandConfig{}}}
}

func payloadNodes(nodes ...map[string]any) map[string]any {
	list := make([]any, len(nodes))
	for i, n := range nodes {
		list[i] = n
	}
	return map[string]any{"nodes": list}
}

func TestGenerateHTMLFromPayloadPaneIDSelfParent(t *testing.T) {
	s := newFragmentTestService(t, t.TempDir())
	html, err := s.GenerateHTMLFromPayload(fragmentTestTenant(), "pane1", payloadNodes(
		map[string]any{"id": "pane1", "nodeType": "TagElement", "tagName": "p", "parentId": "pane1"},
		map[string]any{"id": "md", "nodeType": "Markdown", "parentId": "pane1"},
		map[string]any{"id": "t", "nodeType": "TagElement", "tagName": "text", "parentId": "md", "copy": "rendered"},
	))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, "rendered") || !strings.Contains(html, `id="pane-pane1"`) {
		t.Fatalf("pane did not render: %s", html)
	}
}

func TestGenerateHTMLFromPayloadLogsCut(t *testing.T) {
	logDir := t.TempDir()
	s := newFragmentTestService(t, logDir)
	_, err := s.GenerateHTMLFromPayload(fragmentTestTenant(), "pane1", payloadNodes(
		map[string]any{"id": "md", "nodeType": "Markdown", "parentId": "pane1"},
		map[string]any{"id": "loop", "nodeType": "TagElement", "tagName": "p", "parentId": "loop"},
	))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(logDir, "content.log"))
	if err != nil {
		t.Fatal(err)
	}
	log := string(data)
	for _, want := range []string{`"level":"WARN"`, `"paneId":"pane1"`, `"nodeId":"loop"`, "its own parent"} {
		if !strings.Contains(log, want) {
			t.Fatalf("content.log lacks %s:\n%s", want, log)
		}
	}
}

func TestGenerateHTMLFromPayloadRejectsOverNodeCap(t *testing.T) {
	s := newFragmentTestService(t, t.TempDir())
	nodes := make([]map[string]any, MaxPreviewPaneNodes+1)
	for i := range nodes {
		nodes[i] = map[string]any{"id": "n", "nodeType": "TagElement", "tagName": "p", "parentId": "pane1"}
	}
	if _, err := s.GenerateHTMLFromPayload(fragmentTestTenant(), "pane1", payloadNodes(nodes...)); err == nil {
		t.Fatal("over-cap pane rendered")
	}
	if _, err := s.GenerateHTMLFromPayload(fragmentTestTenant(), "pane1", payloadNodes(nodes[:MaxPreviewPaneNodes]...)); err != nil {
		t.Fatalf("pane at the cap refused: %v", err)
	}
}
