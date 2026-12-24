package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	"github.com/gin-gonic/gin"
)

// llmGenerate posts to the generate handler for a tenant with an AssemblyAI key
// (when aaiKey is set), against a gateway that answers with the given finish
// reason, and returns the status, the decoded body and what the gateway was sent.
func llmGenerate(t *testing.T, aaiKey, finishReason, requestBody string) (int, map[string]any, map[string]any) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	var sent map[string]any
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&sent)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"request_id": "req-1",
			"model":      sent["model"],
			"choices": []map[string]any{{
				"finish_reason": finishReason,
				"message":       map[string]any{"content": "```html\n<p>Hi</p>\n```"},
			}},
			"usage": map[string]any{"input_tokens": 5, "output_tokens": 3},
		})
	}))
	t.Cleanup(gateway.Close)

	logger := testsupport.QuietLogger(t)
	handlers := NewLLMHandlers(services.NewLLMServiceWithEndpoints(logger, gateway.URL, ""), logger)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("tenant", &tenant.Context{TenantID: "default", Config: &tenant.Config{TenantID: "default", AAIAPIKey: aaiKey}})
	})
	router.POST("/llm/generate", handlers.PostGenerate)

	request := httptest.NewRequest(http.MethodPost, "/llm/generate", strings.NewReader(requestBody))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("the reply is not JSON: %s", recorder.Body.String())
	}
	return recorder.Code, body, sent
}

func TestLLMGenerate(t *testing.T) {
	status, body, sent := llmGenerate(t, "key", "end_turn", `{"system":"rules","user":"request","max_tokens":77,"final_model":"some-other-model","temperature":0.9}`)
	if status != http.StatusOK || body["success"] != true {
		t.Fatalf("status %d: %v", status, body)
	}
	data, _ := body["data"].(map[string]any)
	usage, _ := data["usage"].(map[string]any)
	if data["response"] != "<p>Hi</p>" || data["vendor"] != "aai" || usage["input"] != float64(5) || usage["output"] != float64(3) {
		t.Fatalf("unexpected data: %v", data)
	}
	if _, ok := data["elapsed_ms"]; !ok {
		t.Fatalf("elapsed_ms is reported: %v", data)
	}

	// The browser cannot choose the model or send a temperature.
	if sent["model"] == "some-other-model" || sent["max_tokens"] != float64(77) {
		t.Fatalf("the model is chosen in Go: %v", sent)
	}
	if _, ok := sent["temperature"]; ok {
		t.Fatalf("temperature is never sent: %v", sent)
	}
	messages, _ := sent["messages"].([]any)
	if len(messages) != 2 || messages[0].(map[string]any)["role"] != "system" || messages[1].(map[string]any)["content"] != "request" {
		t.Fatalf("system and user go as two messages: %v", messages)
	}
}

func TestLLMGenerateSendsASchema(t *testing.T) {
	_, _, sent := llmGenerate(t, "key", "end_turn", `{"user":"request","schema":{"type":"object","properties":{},"additionalProperties":false},"schema_name":"shell"}`)
	format, _ := sent["response_format"].(map[string]any)
	jsonSchema, _ := format["json_schema"].(map[string]any)
	if format["type"] != "json_schema" || jsonSchema["name"] != "shell" {
		t.Fatalf("the schema goes to the vendor: %v", sent)
	}
}

func TestLLMGenerateFailures(t *testing.T) {
	cases := []struct {
		name, aaiKey, finishReason string
		status                     int
		code                       string
	}{
		{"cut off", "key", "max_tokens", http.StatusBadGateway, "llm:truncated:aai"},
		{"declined", "key", "refusal", http.StatusBadGateway, "llm:refused:aai"},
		{"no key", "", "end_turn", http.StatusConflict, "llm:off:"},
	}
	for _, tc := range cases {
		status, body, _ := llmGenerate(t, tc.aaiKey, tc.finishReason, `{"user":"request"}`)
		if status != tc.status || body["success"] != false || body["error"] != tc.code {
			t.Errorf("%s: status %d body %v, want %d %s", tc.name, status, body, tc.status, tc.code)
		}
		if _, ok := body["data"]; ok {
			t.Errorf("%s: a failed call carries no reply", tc.name)
		}
	}

	if status, _, _ := llmGenerate(t, "key", "end_turn", `{"system":"only rules"}`); status != http.StatusBadRequest {
		t.Errorf("a request without a user message = %d, want 400", status)
	}
}
