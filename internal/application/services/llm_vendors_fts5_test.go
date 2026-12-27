//go:build fts5

package services

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
)

func TestTextVendorTheOwnerChose(t *testing.T) {
	cfg := &tenant.Config{ClaudeAPIKey: "c", AAIAPIKey: "a", GeminiAPIKey: "g", TextService: "gemini"}
	if vendor, _ := tenant.TextVendor(cfg); vendor != tenant.ModuleGemini {
		t.Errorf("chosen gemini, got %q", vendor)
	}
	cfg.GeminiAPIKey = ""
	if vendor, _ := tenant.TextVendor(cfg); vendor != tenant.ModuleClaude {
		t.Errorf("the chosen one has no key: got %q", vendor)
	}
	cfg.TextService = "bunny"
	if vendor, _ := tenant.TextVendor(cfg); vendor != tenant.ModuleClaude {
		t.Errorf("not a text service: got %q", vendor)
	}
}

func TestOpenAIAndGemini(t *testing.T) {
	var sent map[string]any
	var key string
	status, reply := http.StatusOK, ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key = r.Header.Get("Authorization")
		if strings.HasSuffix(r.URL.Path, "/chat/completions") {
			sent = nil
			_ = json.NewDecoder(r.Body).Decode(&sent)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, reply)
	}))
	defer server.Close()
	llm := NewLLMService(testsupport.QuietLogger(t))
	llm.openai.baseURL, llm.gemini.baseURL = server.URL, server.URL
	openAI := &tenant.Context{TenantID: "t", Config: &tenant.Config{OpenAIAPIKey: "k"}}
	google := &tenant.Context{TenantID: "t", Config: &tenant.Config{GeminiAPIKey: "k"}}

	reply = `{"model":"gpt-6.2-sol-2026","choices":[{"finish_reason":"stop","message":{"content":"hi"}}],"usage":{"prompt_tokens":1000,"completion_tokens":100}}`
	result, err := llm.Complete(openAI, LLMCall{User: "u", MaxTokens: 100, Plan: true})
	if err != nil || result.Vendor != tenant.ModuleOpenAI || result.Cost != 3000 {
		t.Fatalf("%+v %v", result, err)
	}
	if key != "Bearer k" || sent["model"] != "gpt-6.2-sol" || sent["max_completion_tokens"] != float64(6100) || sent["max_tokens"] != nil || sent["model_region"] != nil {
		t.Errorf("sent %v with %q", sent, key)
	}

	reply = "data: {\"model\":\"gemini-4-hydrogen\",\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\ndata: {\"choices\":[{\"finish_reason\":\"stop\",\"delta\":{\"content\":\"b\"}}]}\n\ndata: {\"choices\":[],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":2}}\n\ndata: [DONE]\n"
	var told []string
	result, err = llm.Complete(google, LLMCall{User: "u", OnText: func(s string) { told = append(told, s) }, Pictures: []LLMPicture{{Label: "[p1]", Type: "image/webp", Data: "x"}}})
	if err != nil || result.Content != "ab" || result.InputTokens != 10 || strings.Join(told, " ") != "a ab" {
		t.Fatalf("%+v %v %v", result, err, told)
	}
	if raw, _ := json.Marshal(sent); !strings.Contains(string(raw), "data:image/webp;base64,x") || sent["max_tokens"] == nil {
		t.Errorf("sent %s", raw)
	}

	// Cut off in the middle, it is no reply.
	reply = "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n"
	_, err = llm.Complete(google, LLMCall{User: "u", OnText: func(string) {}})
	wantLLMKind(t, err, LLMFailed, tenant.ModuleGemini)

	status, reply = http.StatusTooManyRequests, `{"error":{"code":"credit_balance_exhausted","type":"insufficient_quota"}}`
	_, err = llm.Complete(openAI, LLMCall{User: "u"})
	wantLLMKind(t, err, LLMCredit, tenant.ModuleOpenAI)

	status, reply = http.StatusBadRequest, `[{"error":{"message":"Please pass a valid API key"}}]`
	_, err = llm.Complete(google, LLMCall{User: "u"})
	wantLLMKind(t, err, LLMKey, tenant.ModuleGemini)
	if err := llm.CheckKey(tenant.ModuleGemini, "k"); !errors.Is(err, ErrKeyRejected) {
		t.Errorf("a wrong key: %v", err)
	}
	status, reply = http.StatusInternalServerError, "down"
	if err := llm.CheckKey(tenant.ModuleOpenAI, "k"); err == nil || errors.Is(err, ErrKeyRejected) {
		t.Errorf("a vendor that is down says nothing of the key: %v", err)
	}
}

func TestSpendIsKept(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`CREATE TABLE llm_spend (day TEXT NOT NULL, vendor TEXT NOT NULL, model TEXT NOT NULL, calls INTEGER NOT NULL DEFAULT 0, input_tokens INTEGER NOT NULL DEFAULT 0, output_tokens INTEGER NOT NULL DEFAULT 0, cost INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (day, vendor, model))`); err != nil {
		t.Fatal(err)
	}
	llm := NewLLMService(testsupport.QuietLogger(t))
	site := &tenant.Context{TenantID: "t", Database: &tenant.Database{Conn: db}}
	for range 2 {
		llm.keepSpend(site, &LLMResult{Vendor: tenant.ModuleClaude, Model: "claude-opus-5-5", InputTokens: 100, OutputTokens: 10, Cost: priceOf("claude-opus-5-5", 100, 10)})
	}
	spent, err := SpentThisMonth(site)
	if err != nil || len(spent) != 1 || spent[0] != (LLMSpend{Vendor: "claude", Calls: 2, Cost: 1200}) {
		t.Errorf("%+v %v", spent, err)
	}
}

func TestAVendorThatStalls(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		switch calls.Add(1) {
		case 1:
			<-r.Context().Done()
		case 2:
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"finish_reason\":\"stop\",\"delta\":{\"content\":\"hi\"}}],\"usage\":{\"prompt_tokens\":40,\"completion_tokens\":2,\"total_tokens\":180}}\n\n")
		}
	}))
	defer server.Close()
	llm := NewLLMService(testsupport.QuietLogger(t))
	llm.gemini.baseURL, llm.gemini.patience = server.URL, 50*time.Millisecond
	google := &tenant.Context{TenantID: "t", Config: &tenant.Config{GeminiAPIKey: "k"}}
	result, err := llm.Complete(google, LLMCall{User: "u"})
	if err != nil || result.Content != "hi" || result.OutputTokens != 140 || calls.Load() != 3 {
		t.Errorf("%+v %v after %d calls", result, err, calls.Load())
	}
	// Overloaded every time: it says so.
	calls.Store(1)
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer down.Close()
	llm.gemini.baseURL = down.URL
	_, err = llm.Complete(google, LLMCall{User: "u"})
	wantLLMKind(t, err, LLMBusy, tenant.ModuleGemini)
}
