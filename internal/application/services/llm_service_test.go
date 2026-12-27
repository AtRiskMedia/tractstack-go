package services

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
)

func llmTestContext(aaiKey, claudeKey string) *tenant.Context {
	return &tenant.Context{
		TenantID: "test-tenant",
		Config:   &tenant.Config{TenantID: "test-tenant", AAIAPIKey: aaiKey, ClaudeAPIKey: claudeKey},
	}
}

func wantLLMKind(t *testing.T, err error, kind LLMErrorKind, vendor tenant.Module) {
	t.Helper()
	llmErr, ok := AsLLMError(err)
	if !ok {
		t.Fatalf("expected an *LLMError of kind %q, got %v", kind, err)
	}
	if llmErr.Kind != kind || llmErr.Vendor != vendor {
		t.Fatalf("expected kind %q from %q, got kind %q from %q (%s)", kind, vendor, llmErr.Kind, llmErr.Vendor, llmErr.Detail)
	}
}

func TestStripFence(t *testing.T) {
	cases := map[string]string{
		"```html\n<h2>Hi</h2>\n```":    "<h2>Hi</h2>",
		"  ```html\n<p>a</p>\n```\n ":  "<p>a</p>",
		"```json\n{\"a\":1}\n```":      `{"a":1}`,
		"```\n<p>bare</p>\n```":        "<p>bare</p>",
		"<h2>Hi</h2>":                  "<h2>Hi</h2>",
		"```html\n<p>open only</p>":    "<p>open only</p>",
		"\n<p>plain</p>\n":             "<p>plain</p>",
		"```<p>not a fence line</p>":   "```<p>not a fence line</p>",
		"<p>a</p>\n```\ncode\n```":     "<p>a</p>\n```\ncode\n```",
		"```html\n<pre>```</pre>\n```": "<pre>```</pre>",
	}
	for input, want := range cases {
		if got := StripFence(input); got != want {
			t.Errorf("StripFence(%q) = %q, want %q", input, got, want)
		}
	}
}

// --- AssemblyAI gateway ---

func TestGatewaySendsSystemAndUserApartAndNoTemperature(t *testing.T) {
	gateway := newRecipeTestGateway(t)
	_, llmService, tenantCtx := setupRecipeTest(t, gateway.server.URL)

	result, err := llmService.Complete(tenantCtx, LLMCall{System: "sys", User: "usr", Model: "claude-sonnet-4-6", MaxTokens: 123})
	if err != nil {
		t.Fatal(err)
	}
	if result.RequestID != "req-1" || result.Content != "<h2>Hello</h2>" {
		t.Fatalf("the reply should come back with its fence removed: %+v", result)
	}
	if result.Vendor != tenant.ModuleAAI || result.Model != "claude-sonnet-4-6" || result.InputTokens != 11 || result.OutputTokens != 7 {
		t.Fatalf("vendor, model and usage should be reported: %+v", result)
	}

	if _, err := llmService.Complete(tenantCtx, LLMCall{User: "usr"}); err != nil {
		t.Fatal(err)
	}

	first, second := gateway.bodies[0], gateway.bodies[1]
	messages := first["messages"].([]any)
	if len(messages) != 2 || messages[0].(map[string]any)["role"] != "system" || messages[0].(map[string]any)["content"] != "sys" ||
		messages[1].(map[string]any)["role"] != "user" || messages[1].(map[string]any)["content"] != "usr" {
		t.Fatalf("unexpected messages: %v", messages)
	}
	if _, sent := first["temperature"]; sent {
		t.Fatalf("temperature must never be sent: %v", first)
	}
	if first["max_tokens"] != float64(123) || first["model_region"] != "global" {
		t.Fatalf("max_tokens and global routing expected: %v", first)
	}
	if _, sent := first["response_format"]; sent {
		t.Fatalf("no schema was asked for: %v", first)
	}
	if _, sent := first["reasoning_effort"]; sent {
		t.Fatalf("a model the caller named is sent no reasoning effort: %v", first)
	}
	if gateway.authHeaders[0] != "test-key" {
		t.Fatalf("the key is sent raw in Authorization, got %q", gateway.authHeaders[0])
	}
	if len(second["messages"].([]any)) != 1 || second["max_tokens"] != float64(llmDefaultMaxTokens) || second["model"] != gatewayDefaultModel {
		t.Fatalf("no system message, the default max_tokens and the default model expected: %v", second)
	}
	if second["reasoning_effort"] != gatewayDefaultEffort {
		t.Fatalf("the default model is sent the default reasoning effort: %v", second)
	}
}

func TestGatewaySendsSchemaAndLeavesTheReplyAlone(t *testing.T) {
	gateway := newRecipeTestGateway(t)
	gateway.content = "```json\n{\"a\":1}\n```"
	_, llmService, tenantCtx := setupRecipeTest(t, gateway.server.URL)

	schema := json.RawMessage(`{"type":"object","properties":{"a":{"type":"number"}},"required":["a"],"additionalProperties":false}`)
	result, err := llmService.Complete(tenantCtx, LLMCall{User: "usr", Schema: schema})
	if err != nil {
		t.Fatal(err)
	}
	if result.Content != gateway.content {
		t.Fatalf("a schema reply is not stripped: %q", result.Content)
	}
	format, _ := gateway.bodies[0]["response_format"].(map[string]any)
	jsonSchema, _ := format["json_schema"].(map[string]any)
	if format["type"] != "json_schema" || jsonSchema["name"] != llmDefaultSchemaName || jsonSchema["strict"] != true || jsonSchema["schema"] == nil {
		t.Fatalf("unexpected response_format: %v", format)
	}
}

func TestGatewayStopReasons(t *testing.T) {
	cases := []struct {
		reason string
		kind   LLMErrorKind
	}{
		{"end_turn", ""},
		{"stop", ""},
		{"max_tokens", LLMTruncated},
		{"length", LLMTruncated},
		{"refusal", LLMRefused},
		{"content_filter", LLMRefused},
		{"tool_use", LLMFailed},
		{"", LLMFailed},
	}
	for _, tc := range cases {
		gateway := newRecipeTestGateway(t)
		gateway.finishReason = tc.reason
		_, llmService, tenantCtx := setupRecipeTest(t, gateway.server.URL)

		result, err := llmService.Complete(tenantCtx, LLMCall{User: "usr"})
		if tc.kind == "" {
			if err != nil || result == nil {
				t.Errorf("finish_reason %q is a finished reply, got %v", tc.reason, err)
			}
			continue
		}
		if result != nil {
			t.Errorf("finish_reason %q must not return a reply", tc.reason)
		}
		wantLLMKind(t, err, tc.kind, tenant.ModuleAAI)
	}
}

func TestGatewayStatusKinds(t *testing.T) {
	cases := map[int]LLMErrorKind{
		http.StatusUnauthorized:        LLMKey,
		http.StatusForbidden:           LLMKey,
		http.StatusPaymentRequired:     LLMCredit,
		http.StatusInternalServerError: LLMFailed,
	}
	for status, kind := range cases {
		gateway := newRecipeTestGateway(t)
		gateway.status = status
		_, llmService, tenantCtx := setupRecipeTest(t, gateway.server.URL)
		_, err := llmService.Complete(tenantCtx, LLMCall{User: "usr"})
		wantLLMKind(t, err, kind, tenant.ModuleAAI)
	}
}

func TestGatewayEmptyReplyIsAFailure(t *testing.T) {
	gateway := newRecipeTestGateway(t)
	gateway.content = "  "
	_, llmService, tenantCtx := setupRecipeTest(t, gateway.server.URL)
	_, err := llmService.Complete(tenantCtx, LLMCall{User: "usr"})
	wantLLMKind(t, err, LLMFailed, tenant.ModuleAAI)
}

func TestGatewayRetriesOnceOnRateLimit(t *testing.T) {
	gateway := newRecipeTestGateway(t)
	gateway.rateLimitOne = true
	_, llmService, tenantCtx := setupRecipeTest(t, gateway.server.URL)

	result, err := llmService.Complete(tenantCtx, LLMCall{User: "usr"})
	if err != nil {
		t.Fatal(err)
	}
	if gateway.calls.Load() != 2 || result.RequestID != "req-1" {
		t.Fatalf("expected one retry, got %d calls", gateway.calls.Load())
	}
}

func TestGatewayGivesUpWhenRetryAfterExceedsTimeout(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	_, llmService, tenantCtx := setupRecipeTest(t, server.URL)

	_, err := llmService.Complete(tenantCtx, LLMCall{User: "usr", Timeout: 2 * time.Second})
	wantLLMKind(t, err, LLMBusy, tenant.ModuleAAI)
	if calls != 1 {
		t.Fatalf("expected no retry, got %d calls", calls)
	}
}

func TestGatewayTimeout(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	defer close(release)
	_, llmService, tenantCtx := setupRecipeTest(t, server.URL)

	_, err := llmService.Complete(tenantCtx, LLMCall{User: "usr", Timeout: 200 * time.Millisecond})
	wantLLMKind(t, err, LLMTimeout, tenant.ModuleAAI)
}

// --- which vendor answers ---

func TestTextVendor(t *testing.T) {
	cases := []struct {
		aai, claude string
		vendor      tenant.Module
		ok          bool
	}{
		{"", "", "", false},
		{"a", "", tenant.ModuleAAI, true},
		{"", "c", tenant.ModuleClaude, true},
		{"a", "c", tenant.ModuleClaude, true},
		{"a", "   ", tenant.ModuleAAI, true},
	}
	for _, tc := range cases {
		vendor, ok := tenant.TextVendor(llmTestContext(tc.aai, tc.claude).Config)
		if vendor != tc.vendor || ok != tc.ok {
			t.Errorf("keys aai=%q claude=%q: got %q %v, want %q %v", tc.aai, tc.claude, vendor, ok, tc.vendor, tc.ok)
		}
	}
	if _, ok := tenant.TextVendor(nil); ok {
		t.Error("no config has no vendor")
	}
}

func TestCompleteWithoutAnyKeyIsOff(t *testing.T) {
	llmService := NewLLMService(testsupport.QuietLogger(t))
	_, err := llmService.Complete(llmTestContext("", ""), LLMCall{User: "usr"})
	wantLLMKind(t, err, LLMOff, "")
}

// --- Claude ---

type claudeTestServer struct {
	server     *httptest.Server
	bodies     []map[string]any
	keys       []string
	stopReason string
	text       string
	// status and errorType, when set, are answered in place of a reply.
	status    int
	errorType string
}

func newClaudeTestServer(t *testing.T) *claudeTestServer {
	t.Helper()
	claude := &claudeTestServer{stopReason: "end_turn", text: "```html\n<h2>Hello</h2>\n```"}
	claude.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claude.keys = append(claude.keys, r.Header.Get("Authorization"))
		if claude.status != 0 {
			// The SDK retries some statuses; the test wants one answer.
			w.Header().Set("x-should-retry", "false")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(claude.status)
			_, _ = fmt.Fprintf(w, `{"type":"error","error":{"type":%q,"message":"test"}}`, claude.errorType)
			return
		}
		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":[{"type":"model","id":"claude-sonnet-5-5","display_name":"Sonnet 5.5","created_at":"2026-09-01T00:00:00Z","retires_at":null},{"type":"model","id":"claude-old","display_name":"Old","created_at":"2025-01-01T00:00:00Z","retires_at":"2027-01-23T00:00:00Z"}],"has_more":false,"first_id":"claude-sonnet-5-5","last_id":"claude-old"}`)
		case "/v1/messages":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			claude.bodies = append(claude.bodies, body)
			w.Header().Set("Content-Type", "text/event-stream")
			event := func(name string, data any) {
				encoded, _ := json.Marshal(data)
				_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, encoded)
			}
			event("message_start", map[string]any{"type": "message_start", "message": map[string]any{
				"id": "msg_1", "type": "message", "role": "assistant", "model": body["model"], "content": []any{},
				"stop_reason": nil, "stop_sequence": nil, "usage": map[string]any{"input_tokens": 21, "output_tokens": 1},
			}})
			event("content_block_start", map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text", "text": ""}})
			half := len(claude.text) / 2
			for _, part := range []string{claude.text[:half], claude.text[half:]} {
				event("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": part}})
			}
			event("content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
			event("message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": claude.stopReason, "stop_sequence": nil}, "usage": map[string]any{"output_tokens": 9}})
			event("message_stop", map[string]any{"type": "message_stop"})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(claude.server.Close)
	return claude
}

func setupClaudeTest(t *testing.T, claude *claudeTestServer) (*LLMService, *tenant.Context) {
	t.Helper()
	llmService := NewLLMService(testsupport.QuietLogger(t))
	llmService.claude.baseURL = claude.server.URL
	return llmService, llmTestContext("", "claude-key")
}

func TestClaudeRequestAndReply(t *testing.T) {
	claude := newClaudeTestServer(t)
	llmService, tenantCtx := setupClaudeTest(t, claude)

	result, err := llmService.Complete(tenantCtx, LLMCall{System: "sys", User: "usr", MaxTokens: 321})
	if err != nil {
		t.Fatal(err)
	}
	if result.Content != "<h2>Hello</h2>" || result.Vendor != tenant.ModuleClaude || result.Model != claudeDefaultModel || result.RequestID != "msg_1" {
		t.Fatalf("unexpected result: %+v", result)
	}
	if result.InputTokens != 21 || result.OutputTokens != 9 {
		t.Fatalf("usage should come from the stream: %+v", result)
	}

	body := claude.bodies[0]
	if claude.keys[0] != "Bearer claude-key" {
		t.Fatalf("the tenant's key is the credential, got %q", claude.keys[0])
	}
	if body["model"] != claudeDefaultModel || body["max_tokens"] != float64(321) || body["stream"] != true {
		t.Fatalf("model, max_tokens and stream expected: %v", body)
	}
	system, _ := body["system"].([]any)
	if len(system) != 1 || system[0].(map[string]any)["text"] != "sys" {
		t.Fatalf("the system text is a top-level field: %v", body["system"])
	}
	messages, _ := body["messages"].([]any)
	if len(messages) != 1 || messages[0].(map[string]any)["role"] != "user" {
		t.Fatalf("one user message expected: %v", messages)
	}
	thinking, _ := body["thinking"].(map[string]any)
	if len(thinking) != 1 || thinking["type"] != "between_tools" {
		t.Fatalf("thinking is turned off with between_tools and nothing else: %v", body["thinking"])
	}
	for _, field := range []string{"temperature", "top_p", "top_k", "output_config"} {
		if _, sent := body[field]; sent {
			t.Fatalf("%s must not be sent: %v", field, body)
		}
	}
}

func TestClaudeSendsSchema(t *testing.T) {
	claude := newClaudeTestServer(t)
	claude.text = `{"a":1}`
	llmService, tenantCtx := setupClaudeTest(t, claude)

	schema := json.RawMessage(`{"type":"object","properties":{"a":{"type":"number"}},"required":["a"],"additionalProperties":false}`)
	result, err := llmService.Complete(tenantCtx, LLMCall{User: "usr", Schema: schema})
	if err != nil {
		t.Fatal(err)
	}
	if result.Content != `{"a":1}` {
		t.Fatalf("unexpected content %q", result.Content)
	}
	outputConfig, _ := claude.bodies[0]["output_config"].(map[string]any)
	format, _ := outputConfig["format"].(map[string]any)
	if format["type"] != "json_schema" || format["schema"] == nil {
		t.Fatalf("unexpected output_config: %v", outputConfig)
	}
}

func TestClaudeStopReasons(t *testing.T) {
	cases := map[string]LLMErrorKind{
		"max_tokens":                    LLMTruncated,
		"model_context_window_exceeded": LLMTruncated,
		"refusal":                       LLMRefused,
		"tool_use":                      LLMFailed,
		"pause_turn":                    LLMFailed,
	}
	for reason, kind := range cases {
		claude := newClaudeTestServer(t)
		claude.stopReason = reason
		llmService, tenantCtx := setupClaudeTest(t, claude)
		result, err := llmService.Complete(tenantCtx, LLMCall{User: "usr"})
		if result != nil {
			t.Errorf("stop_reason %q must not return a reply", reason)
		}
		wantLLMKind(t, err, kind, tenant.ModuleClaude)
	}
}

func TestClaudeErrorKinds(t *testing.T) {
	cases := []struct {
		status    int
		errorType string
		kind      LLMErrorKind
	}{
		{401, "authentication_error", LLMKey},
		{403, "permission_error", LLMKey},
		{402, "billing_error", LLMCredit},
		{429, "rate_limit_error", LLMBusy},
		{529, "overloaded_error", LLMBusy},
		{400, "invalid_request_error", LLMFailed},
		{500, "api_error", LLMFailed},
	}
	for _, tc := range cases {
		claude := newClaudeTestServer(t)
		claude.status, claude.errorType = tc.status, tc.errorType
		llmService, tenantCtx := setupClaudeTest(t, claude)
		_, err := llmService.Complete(tenantCtx, LLMCall{User: "usr"})
		wantLLMKind(t, err, tc.kind, tenant.ModuleClaude)
	}
}

// With both keys set only Claude is called, and a failed Claude call does not
// fall back to the gateway.
func TestClaudeFailureNeverFallsBackToTheGateway(t *testing.T) {
	gateway := newRecipeTestGateway(t)
	claude := newClaudeTestServer(t)
	claude.status, claude.errorType = 402, "billing_error"

	llmService := NewLLMService(testsupport.QuietLogger(t))
	llmService.gateway.baseURL = gateway.server.URL + "/v1"
	llmService.claude.baseURL = claude.server.URL
	tenantCtx := llmTestContext("aai-key", "claude-key")

	_, err := llmService.Complete(tenantCtx, LLMCall{User: "usr"})
	wantLLMKind(t, err, LLMCredit, tenant.ModuleClaude)
	if gateway.calls.Load() != 0 {
		t.Fatalf("the gateway was called %d times", gateway.calls.Load())
	}

	claude.status = 0
	if _, err := llmService.Complete(tenantCtx, LLMCall{User: "usr"}); err != nil {
		t.Fatal(err)
	}
	if gateway.calls.Load() != 0 || len(claude.bodies) != 1 {
		t.Fatalf("only Claude should answer: gateway %d, claude %d", gateway.calls.Load(), len(claude.bodies))
	}
}

func TestModelsPerVendor(t *testing.T) {
	gateway := newRecipeTestGateway(t)
	claude := newClaudeTestServer(t)
	llmService := NewLLMService(testsupport.QuietLogger(t))
	llmService.gateway.baseURL = gateway.server.URL + "/v1"
	llmService.claude.baseURL = claude.server.URL

	models, vendor, err := llmService.Models(llmTestContext("aai-key", ""))
	if err != nil || vendor != tenant.ModuleAAI {
		t.Fatalf("gateway list expected: %v %v", vendor, err)
	}
	if retires, ok := models["old-model"]; !ok || retires.IsZero() {
		t.Fatalf("the gateway's retirement day should be read: %v", models)
	}
	if retires, ok := models["claude-sonnet-4-6"]; !ok || !retires.IsZero() {
		t.Fatalf("a model with no retirement has a zero day: %v", models)
	}

	models, vendor, err = llmService.Models(llmTestContext("aai-key", "claude-key"))
	if err != nil || vendor != tenant.ModuleClaude {
		t.Fatalf("Claude list expected: %v %v", vendor, err)
	}
	if _, ok := models["claude-sonnet-5-5"]; !ok {
		t.Fatalf("unexpected Claude models: %v", models)
	}
	if retires := models["claude-old"]; retires.IsZero() || retires.Format("2006-01-02") != "2027-01-23" {
		t.Fatalf("Claude's retirement day should be read: %v", models)
	}
}

func TestCheckClaudeKey(t *testing.T) {
	claude := newClaudeTestServer(t)
	llmService := NewLLMService(testsupport.QuietLogger(t))
	llmService.claude.baseURL = claude.server.URL

	if err := llmService.CheckClaudeKey("good"); err != nil {
		t.Fatalf("an accepted key is no error: %v", err)
	}
	claude.status, claude.errorType = 401, "authentication_error"
	wantLLMKind(t, llmService.CheckClaudeKey("bad"), LLMKey, tenant.ModuleClaude)

	claude.server.Close()
	err := llmService.CheckClaudeKey("any")
	llmErr, ok := AsLLMError(err)
	if !ok || llmErr.Kind == LLMKey {
		t.Fatalf("an unreachable Claude is not a rejected key: %v", err)
	}
	if !strings.Contains(llmErr.Error(), "claude") {
		t.Fatalf("the error should name the vendor: %v", llmErr)
	}
}

// --- pane titles ---

func titlesTest(t *testing.T, reply string) ([]AITitleSlug, error, *recipeTestGateway) {
	t.Helper()
	gateway := newRecipeTestGateway(t)
	gateway.content = reply
	_, llmService, tenantCtx := setupRecipeTest(t, gateway.server.URL)
	service := &PaneService{logger: testsupport.QuietLogger(t), llmService: llmService}
	results, err := service.batchGetAITitles(tenantCtx, []paneNeedingAI{
		{index: 0, markdown: "## One"},
		{index: 1, markdown: "## Two"},
	})
	return results, err, gateway
}

func TestTitlesCall(t *testing.T) {
	results, err, gateway := titlesTest(t, `{"items":[{"title":"  First pane  ","slug":"First Pane!"},{"title":"`+strings.Repeat("é", 70)+`","slug":"second--pane-"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if results[0].Title != "First pane" || results[0].Slug != "first-pane" {
		t.Errorf("the first title and slug are tidied: %+v", results[0])
	}
	// A title is cut by characters, not bytes, so it is never cut inside one.
	if got := []rune(results[1].Title); len(got) != aiTitleMaxLength || string(got) != strings.Repeat("é", aiTitleMaxLength) {
		t.Errorf("the second title is cut at %d characters, got %d", aiTitleMaxLength, len(got))
	}
	if results[1].Slug != "second-pane" {
		t.Errorf("the second slug is tidied: %q", results[1].Slug)
	}

	// The rules go as the system message, the panes as the user message, and the
	// reply is held to a schema.
	body := gateway.bodies[0]
	messages := body["messages"].([]any)
	system, _ := messages[0].(map[string]any)["content"].(string)
	user, _ := messages[1].(map[string]any)["content"].(string)
	if len(messages) != 2 || !strings.Contains(system, "at most 60 characters") || !strings.Contains(user, `"markdown":"## One"`) {
		t.Fatalf("unexpected messages: %v", messages)
	}
	format, _ := body["response_format"].(map[string]any)
	if jsonSchema, _ := format["json_schema"].(map[string]any); jsonSchema["name"] != "pane_titles" {
		t.Fatalf("the titles reply is held to a schema: %v", format)
	}
}

// The prompt and the code agree on the title length (the prompt once said 50
// where the code cut at 60).
func TestTitlesPromptStatesTheLengthsTheCodeEnforces(t *testing.T) {
	if !strings.Contains(titlesSystemPrompt, fmt.Sprintf("at most %d characters", aiTitleMaxLength)) {
		t.Errorf("the prompt should state the title length the code enforces (%d)", aiTitleMaxLength)
	}
	if !strings.Contains(titlesSystemPrompt, fmt.Sprintf("at most %d characters and", aiSlugMaxLength)) {
		t.Errorf("the prompt should state the slug length the code enforces (%d)", aiSlugMaxLength)
	}
}

func TestTitlesRefuseAReplyThatDoesNotMatchThePanes(t *testing.T) {
	for name, reply := range map[string]string{
		"too few":      `{"items":[{"title":"Only one","slug":"only-one"}]}`,
		"empty title":  `{"items":[{"title":" ","slug":"a"},{"title":"B","slug":"b"}]}`,
		"empty slug":   `{"items":[{"title":"A","slug":""},{"title":"B","slug":"b"}]}`,
		"no slug left": `{"items":[{"title":"A","slug":"!!!"},{"title":"B","slug":"b"}]}`,
		"not json":     `Here are your titles`,
	} {
		if results, err, _ := titlesTest(t, reply); err == nil {
			t.Errorf("%s: expected an error, got %+v", name, results)
		}
	}
}
