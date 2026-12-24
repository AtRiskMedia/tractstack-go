//go:build live

package services

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
)

// These tests call the real vendors and cost money. They run only with
// `go test -tags live` and a key in LLM_LIVE_CLAUDE_KEY or LLM_LIVE_AAI_KEY;
// `make test` never runs them.

func liveContext(t *testing.T, vendor tenant.Module) *tenant.Context {
	t.Helper()
	cfg := &tenant.Config{TenantID: "live"}
	switch vendor {
	case tenant.ModuleClaude:
		cfg.ClaudeAPIKey = os.Getenv("LLM_LIVE_CLAUDE_KEY")
		if cfg.ClaudeAPIKey == "" {
			t.Skip("LLM_LIVE_CLAUDE_KEY is not set")
		}
	case tenant.ModuleAAI:
		cfg.AAIAPIKey = os.Getenv("LLM_LIVE_AAI_KEY")
		if cfg.AAIAPIKey == "" {
			t.Skip("LLM_LIVE_AAI_KEY is not set")
		}
	}
	return &tenant.Context{TenantID: "live", Config: cfg}
}

func liveVendor(t *testing.T, vendor tenant.Module, model string) {
	llmService := NewLLMService(testsupport.QuietLogger(t))
	tenantCtx := liveContext(t, vendor)

	// A finished reply.
	result, err := llmService.Complete(tenantCtx, LLMCall{
		System: "You answer in one short sentence.", User: "Name one primary colour.", Model: model, MaxTokens: 200,
	})
	if err != nil {
		t.Fatalf("finished reply: %v", err)
	}
	t.Logf("finished: vendor=%s model=%s in=%d out=%d elapsed=%s content=%q", result.Vendor, result.Model, result.InputTokens, result.OutputTokens, result.Elapsed, result.Content)

	// A reply cut off at the limit is an error, never a result.
	_, err = llmService.Complete(tenantCtx, LLMCall{User: "Write 500 words about bread.", Model: model, MaxTokens: 20})
	wantLLMKind(t, err, LLMTruncated, vendor)

	// A schema reply parses.
	schema := json.RawMessage(`{"type":"object","properties":{"colours":{"type":"array","items":{"type":"string"}}},"required":["colours"],"additionalProperties":false}`)
	result, err = llmService.Complete(tenantCtx, LLMCall{User: "List the three primary colours of light.", Model: model, MaxTokens: 200, Schema: schema, SchemaName: "colours"})
	if err != nil {
		t.Fatalf("schema reply: %v", err)
	}
	var parsed struct {
		Colours []string `json:"colours"`
	}
	if err := json.Unmarshal([]byte(result.Content), &parsed); err != nil || len(parsed.Colours) == 0 {
		t.Fatalf("the schema reply should parse: %v %q", err, result.Content)
	}
	t.Logf("schema: in=%d out=%d content=%s", result.InputTokens, result.OutputTokens, result.Content)
}

func TestLiveClaude(t *testing.T) { liveVendor(t, tenant.ModuleClaude, "") }

func TestLiveGateway(t *testing.T) {
	liveVendor(t, tenant.ModuleAAI, os.Getenv("LLM_LIVE_AAI_MODEL"))
}

func TestLiveClaudeKeyCheck(t *testing.T) {
	llmService := NewLLMService(testsupport.QuietLogger(t))
	tenantCtx := liveContext(t, tenant.ModuleClaude)
	if err := llmService.CheckClaudeKey(tenantCtx.Config.ClaudeAPIKey); err != nil {
		t.Fatalf("the real key should be accepted: %v", err)
	}
	wantLLMKind(t, llmService.CheckClaudeKey("sk-ant-not-a-key"), LLMKey, tenant.ModuleClaude)
}

// The titles call on the real model: one title and slug per pane, in order,
// within the lengths the code enforces.
func TestLiveTitles(t *testing.T) {
	logger := testsupport.QuietLogger(t)
	service := &PaneService{logger: logger, llmService: NewLLMService(logger)}
	tenantCtx := liveContext(t, tenant.ModuleClaude)

	panes := []paneNeedingAI{
		{index: 0, markdown: "## Fresh bread, every morning\n\nWe bake from a twelve-year-old starter and sell out by noon."},
		{index: 1, markdown: "## Find us in the Junction\n\nTwo doors down from the hardware shop, with the blue awning."},
		{index: 2, markdown: "## Cuisine de marché\n\nMenu du midi à prix fixe. Réservations par téléphone seulement."},
	}
	results, err := service.batchGetAITitles(tenantCtx, panes)
	if err != nil {
		t.Fatalf("titles: %v", err)
	}
	if len(results) != len(panes) {
		t.Fatalf("expected %d results, got %d", len(panes), len(results))
	}
	for i, result := range results {
		t.Logf("pane %d: title=%q slug=%q", i, result.Title, result.Slug)
		if result.Title == "" || len([]rune(result.Title)) > aiTitleMaxLength {
			t.Errorf("pane %d: title %q is empty or over %d characters", i, result.Title, aiTitleMaxLength)
		}
		if !slugRegex.MatchString(result.Slug) || len(result.Slug) > aiSlugMaxLength {
			t.Errorf("pane %d: slug %q is not a slug of at most %d characters", i, result.Slug, aiSlugMaxLength)
		}
	}
}
