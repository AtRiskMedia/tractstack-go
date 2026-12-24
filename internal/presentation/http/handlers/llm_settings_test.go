package handlers

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
)

func advancedStatus(t *testing.T, site *featuresTestSite) map[string]any {
	t.Helper()
	recorder := site.do(http.MethodGet, "/config/advanced", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /config/advanced = %d: %s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	return response.Data
}

func brandFlag(t *testing.T, site *featuresTestSite, key string) any {
	t.Helper()
	recorder := site.do(http.MethodGet, "/config/brand", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /config/brand = %d: %s", recorder.Code, recorder.Body.String())
	}
	var brand map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &brand); err != nil {
		t.Fatal(err)
	}
	return brand[key]
}

// The Claude key: checked with Claude before it is stored, reported without its
// value, and removable. With it set Claude writes designs and copy; without it
// AssemblyAI does; with neither, nothing does.
func TestClaudeKeySetting(t *testing.T) {
	site := newFeaturesTestSite(t, devLikeEnv(), devLikeBrand())

	status := advancedStatus(t, site)
	if status["claudeAPIKeySet"] != false || status["textVendor"] != "aai" {
		t.Fatalf("with only the AssemblyAI key: %v %v", status["claudeAPIKeySet"], status["textVendor"])
	}

	// A key Claude rejects is not stored.
	recorder := site.do(http.MethodPut, "/config/advanced", `{"CLAUDE_API_KEY":"sk-wrong"}`)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "Claude did not accept this key.") {
		t.Fatalf("a rejected key = %d: %s", recorder.Code, recorder.Body.String())
	}
	if _, stored := site.readJSON("env.json")["CLAUDE_API_KEY"]; stored {
		t.Fatal("a rejected key was stored")
	}

	// A key Claude accepts is stored trimmed; Claude now writes the text.
	recorder = site.do(http.MethodPut, "/config/advanced", `{"CLAUDE_API_KEY":"  sk-good \n"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("an accepted key = %d: %s", recorder.Code, recorder.Body.String())
	}
	if got := site.readJSON("env.json")["CLAUDE_API_KEY"]; got != "sk-good" {
		t.Fatalf("stored key = %v", got)
	}
	status = advancedStatus(t, site)
	if status["claudeAPIKeySet"] != true || status["textVendor"] != "claude" {
		t.Fatalf("with both keys: %v %v", status["claudeAPIKeySet"], status["textVendor"])
	}
	if strings.Contains(site.do(http.MethodGet, "/config/advanced", "").Body.String(), "sk-good") {
		t.Fatal("the status response carries the key")
	}

	// An empty field keeps the stored key; the AssemblyAI key is untouched throughout.
	if recorder = site.do(http.MethodPut, "/config/advanced", `{"CLAUDE_API_KEY":""}`); recorder.Code != http.StatusOK {
		t.Fatalf("an empty update = %d: %s", recorder.Code, recorder.Body.String())
	}
	env := site.readJSON("env.json")
	if env["CLAUDE_API_KEY"] != "sk-good" || env["AAI_API_KEY"] != "aai" {
		t.Fatalf("keys after an empty update: %v %v", env["CLAUDE_API_KEY"], env["AAI_API_KEY"])
	}

	// A key and its removal in one request is refused.
	if recorder = site.do(http.MethodPut, "/config/advanced", `{"CLAUDE_API_KEY":"sk-good","REMOVE_CLAUDE_API_KEY":true}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("a key with its removal = %d", recorder.Code)
	}

	// Removal clears it; AssemblyAI writes the text again.
	if recorder = site.do(http.MethodPut, "/config/advanced", `{"REMOVE_CLAUDE_API_KEY":true}`); recorder.Code != http.StatusOK {
		t.Fatalf("removal = %d: %s", recorder.Code, recorder.Body.String())
	}
	if got := site.readJSON("env.json")["CLAUDE_API_KEY"]; got != "" && got != nil {
		t.Fatalf("key after removal = %v", got)
	}
	if status = advancedStatus(t, site); status["claudeAPIKeySet"] != false || status["textVendor"] != "aai" {
		t.Fatalf("after removal: %v %v", status["claudeAPIKeySet"], status["textVendor"])
	}
}

func TestClaudeKeyIsTheMainAdmins(t *testing.T) {
	site := newFeaturesTestSite(t, devLikeEnv(), devLikeBrand())
	site.principal = &services.AdminPrincipal{Role: "admin", IsMain: false, Username: "second"}

	for _, body := range []string{`{"CLAUDE_API_KEY":"sk-good"}`, `{"REMOVE_CLAUDE_API_KEY":true}`} {
		if recorder := site.do(http.MethodPut, "/config/advanced", body); recorder.Code != http.StatusForbidden {
			t.Errorf("%s by another admin = %d, want 403", body, recorder.Code)
		}
	}
}

func TestClaudeKeyCheckWhenClaudeIsUnreachable(t *testing.T) {
	site := newFeaturesTestSite(t, devLikeEnv(), devLikeBrand())
	site.claude.Close()

	recorder := site.do(http.MethodPut, "/config/advanced", `{"CLAUDE_API_KEY":"sk-good"}`)
	if recorder.Code != http.StatusBadGateway || !strings.Contains(recorder.Body.String(), "Could not reach Claude") {
		t.Fatalf("an uncheckable key = %d: %s", recorder.Code, recorder.Body.String())
	}
	if _, stored := site.readJSON("env.json")["CLAUDE_API_KEY"]; stored {
		t.Fatal("an unchecked key was stored")
	}
}

// HAS_LLM says designs and copy can be written; HAS_AAI keeps meaning the
// AssemblyAI key, which transcription needs.
func TestHasLLMFlag(t *testing.T) {
	cases := []struct {
		aai, claude    string
		hasAAI, hasLLM bool
	}{
		{"", "", false, false},
		{"aai", "", true, true},
		{"", "sk-good", false, true},
		{"aai", "sk-good", true, true},
	}
	for _, tc := range cases {
		env := devLikeEnv()
		env["AAI_API_KEY"] = tc.aai
		env["CLAUDE_API_KEY"] = tc.claude
		site := newFeaturesTestSite(t, env, devLikeBrand())
		if got := brandFlag(t, site, "HAS_AAI"); got != tc.hasAAI {
			t.Errorf("aai=%q claude=%q: HAS_AAI = %v, want %v", tc.aai, tc.claude, got, tc.hasAAI)
		}
		if got := brandFlag(t, site, "HAS_LLM"); got != tc.hasLLM {
			t.Errorf("aai=%q claude=%q: HAS_LLM = %v, want %v", tc.aai, tc.claude, got, tc.hasLLM)
		}
	}
}
