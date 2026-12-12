package services

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"
)

const recipeTestTenant = "test-tenant"

// The repository root, seen from this package's directory.
var recipeTestRepoRoot = filepath.Join("..", "..", "..")

const recipeTestModels = `{"data":[
 {"id":"claude-sonnet-4-6","supported_parameters":["max_tokens","temperature"],"context_length":200000,"retirement_date":0},
 {"id":"claude-sonnet-5-5","supported_parameters":["max_tokens"],"context_length":1000000,"retirement_date":0},
 {"id":"old-model","supported_parameters":["max_tokens","temperature"],"context_length":1000,"retirement_date":1800576000}
]}`

type recipeTestGateway struct {
	server       *httptest.Server
	bodies       []map[string]any
	authHeaders  []string
	rateLimitOne bool
	calls        atomic.Int32
	content      string
}

func newRecipeTestGateway(t *testing.T) *recipeTestGateway {
	t.Helper()
	gateway := &recipeTestGateway{content: "```html\n<h2>Hello</h2>\n```"}
	gateway.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, recipeTestModels)
		case "/v1/chat/completions":
			call := gateway.calls.Add(1)
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			gateway.bodies = append(gateway.bodies, body)
			gateway.authHeaders = append(gateway.authHeaders, r.Header.Get("Authorization"))
			if gateway.rateLimitOne && call == 1 {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"request_id": "req-1",
				"choices":    []map[string]any{{"message": map[string]any{"content": gateway.content}}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(gateway.server.Close)
	return gateway
}

func setupRecipeTest(t *testing.T, gatewayURL string) (*PageRecipeService, *AAIService, *tenant.Context) {
	t.Helper()

	previous := pkgconfig.BackendPath
	pkgconfig.BackendPath = t.TempDir()
	t.Cleanup(func() { pkgconfig.BackendPath = previous })

	logger, err := logging.NewChanneledLogger(&logging.LoggerConfig{
		OutputToFile:    false,
		OutputToConsole: false,
		DefaultLevel:    slog.LevelError,
		ChannelLevels:   make(map[logging.Channel]slog.Level),
		TimestampFormat: time.RFC3339,
	})
	if err != nil {
		t.Fatal(err)
	}

	aaiService := NewAAIService(logger)
	aaiService.gatewayBaseURL = gatewayURL

	// The seed design library, as a new tenant receives it.
	data, err := os.ReadFile(filepath.Join(recipeTestRepoRoot, "pkg", "designs", "designLibrary.json"))
	if err != nil {
		t.Fatal(err)
	}
	var library types.DesignLibraryConfig
	if err := json.Unmarshal(data, &library); err != nil {
		t.Fatal(err)
	}

	tenantCtx := &tenant.Context{
		TenantID: recipeTestTenant,
		Config: &tenant.Config{
			TenantID:    recipeTestTenant,
			AAIAPIKey:   "test-key",
			BrandConfig: &types.BrandConfig{DesignLibrary: &library},
		},
		Logger: logger,
	}

	service := NewPageRecipeService(tenant.NewLocalRecipeConfigLoader(), aaiService, NewTranscriptService(logger), logger)
	return service, aaiService, tenantCtx
}

func loadSeedRecipe(t *testing.T) *PageRecipe {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(recipeTestRepoRoot, "pkg", "recipes", "bunny-video", "video-moments.json"))
	if err != nil {
		t.Fatal(err)
	}
	var recipe PageRecipe
	if err := json.Unmarshal(data, &recipe); err != nil {
		t.Fatal(err)
	}
	return &recipe
}

// editSection rewrites one section of a recipe through a generic map.
func editSection(t *testing.T, recipe *PageRecipe, index int, edit func(section map[string]any)) {
	t.Helper()
	var section map[string]any
	if err := json.Unmarshal(recipe.Sections[index], &section); err != nil {
		t.Fatal(err)
	}
	edit(section)
	raw, err := json.Marshal(section)
	if err != nil {
		t.Fatal(err)
	}
	recipe.Sections[index] = raw
}

func hasItem(items []RecipeValidationItem, field, messagePart string) bool {
	for _, item := range items {
		if item.Field == field && strings.Contains(item.Message, messagePart) {
			return true
		}
	}
	return false
}

func TestSeedRecipeValidatesAgainstSeedDesigns(t *testing.T) {
	gateway := newRecipeTestGateway(t)
	service, _, tenantCtx := setupRecipeTest(t, gateway.server.URL)

	// The manifest lists the seed under its file's own id, title and category.
	manifest, err := os.ReadFile(filepath.Join(recipeTestRepoRoot, "pkg", "recipes", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Templates []struct{ Category, Name, AdminTitle string }
	}
	if err := json.Unmarshal(manifest, &doc); err != nil {
		t.Fatal(err)
	}
	recipe := loadSeedRecipe(t)
	if len(doc.Templates) != 1 || doc.Templates[0].Category != "bunny-video" || doc.Templates[0].Name != recipe.ID || doc.Templates[0].AdminTitle != recipe.Title {
		t.Fatalf("the manifest doesn't match the seed recipe: %+v", doc.Templates)
	}

	result := service.Validate(tenantCtx, "bunny-video", "video-moments", recipe)
	if len(result.Errors) != 0 || len(result.Warnings) != 0 {
		t.Fatalf("the seed recipe must validate cleanly: %+v", result)
	}

	// Both lists are always arrays in the JSON.
	encoded, _ := json.Marshal(result)
	if string(encoded) != `{"errors":[],"warnings":[]}` {
		t.Fatalf("unexpected validation JSON: %s", encoded)
	}
}

func TestRecipeValidationErrors(t *testing.T) {
	gateway := newRecipeTestGateway(t)
	service, _, tenantCtx := setupRecipeTest(t, gateway.server.URL)

	setDesign := func(index int, slot, title string) func(*PageRecipe) {
		return func(recipe *PageRecipe) {
			editSection(t, recipe, index, func(section map[string]any) {
				section[slot].(map[string]any)["title"] = title
			})
		}
	}
	breaksOn := func(variants ...any) func(section map[string]any) {
		return func(section map[string]any) {
			section["breaks"] = map[string]any{"enabled": true, "variants": variants, "collection": "kCz"}
		}
	}

	cases := []struct {
		name     string
		category string
		recipe   string
		edit     func(recipe *PageRecipe)
		field    string
		message  string
	}{
		{name: "id differs from name", recipe: "other", field: "id", message: "must equal"},
		{name: "unsafe id", edit: func(r *PageRecipe) { r.ID = "../x" }, recipe: "../x", field: "id", message: "lowercase"},
		{name: "category differs", category: "other", field: "source.resourceCategory", message: "must equal"},
		{name: "title missing", edit: func(r *PageRecipe) { r.Title = " " }, field: "title", message: "required"},
		{name: "missing design", edit: setDesign(2, "design", "No such design"), field: "sections[2].design", message: `Design "default / No such design" is not in the design library`},
		{name: "grid design", edit: setDesign(0, "design", "Two column hero"), field: "sections[0].design", message: "two-column"},
		{name: "player without bunny", edit: setDesign(1, "design", "One column hero"), field: "sections[1].design", message: "no Bunny video player"},
		{name: "no design", edit: func(r *PageRecipe) {
			editSection(t, r, 0, func(section map[string]any) { delete(section, "design") })
		}, field: "sections[0].design", message: "required"},
		{name: "breaks on a text section", edit: func(r *PageRecipe) { editSection(t, r, 0, breaksOn("cutwide1")) }, field: "sections[0].breaks", message: "Only a"},
		{name: "breaks without shapes", edit: func(r *PageRecipe) { editSection(t, r, 2, breaksOn()) }, field: "sections[2].breaks.variants", message: "at least one"},
		{name: "unknown break shape", edit: func(r *PageRecipe) { editSection(t, r, 2, breaksOn("cutwide1", "zigzag")) }, field: "sections[2].breaks.variants[1]", message: `"zigzag"`},
		{name: "breaks with one stripe colour", edit: func(r *PageRecipe) {
			editSection(t, r, 2, breaksOn("cutwide1"))
			r.Striping = json.RawMessage(`{"colours":["#FFFFFF","#ffffff"]}`)
		}, field: "striping", message: "must differ"},
		{name: "breaks without striping", edit: func(r *PageRecipe) {
			editSection(t, r, 2, breaksOn("cutwide1"))
			r.Striping = nil
		}, field: "striping", message: "needs its two stripe colours"},
		{name: "striping with one colour", edit: func(r *PageRecipe) { r.Striping = json.RawMessage(`{"colours":["#ffffff"]}`) }, field: "striping", message: "exactly two"},
		{name: "striping with an empty colour", edit: func(r *PageRecipe) { r.Striping = json.RawMessage(`{"colours":["#ffffff",""]}`) }, field: "striping", message: "exactly two"},
		{name: "striping that is not an object", edit: func(r *PageRecipe) { r.Striping = json.RawMessage(`"stripes"`) }, field: "striping", message: "can't be read"},
		{name: "text without a video", edit: func(r *PageRecipe) {
			editSection(t, r, 0, func(section map[string]any) { delete(section, "video") })
		}, field: "sections[0].video", message: "must name the video"},
		{name: "moments naming a non-player", edit: func(r *PageRecipe) {
			editSection(t, r, 2, func(section map[string]any) { section["video"] = "intro" })
		}, field: "sections[2].video", message: "is not a"},
		{name: "player naming a video", edit: func(r *PageRecipe) {
			editSection(t, r, 1, func(section map[string]any) { section["video"] = "player" })
		}, field: "sections[1].video", message: "names no other"},
		{name: "unknown span type", edit: func(r *PageRecipe) {
			editSection(t, r, 2, func(section map[string]any) {
				input := section["input"].(map[string]any)
				input["allowedSpanTypes"] = append(input["allowedSpanTypes"].([]any), "sermon")
			})
		}, field: "sections[2].input.allowedSpanTypes[3]", message: `"sermon"`},
		{name: "unknown verbatim span type", edit: func(r *PageRecipe) {
			editSection(t, r, 2, func(section map[string]any) { section["verbatimSpanTypes"] = []any{"sermon"} })
		}, field: "sections[2].verbatimSpanTypes[0]", message: `"sermon"`},
		{name: "duplicate section id", edit: func(r *PageRecipe) {
			editSection(t, r, 0, func(section map[string]any) { section["id"] = "moments" })
		}, field: "sections[2].id", message: "more than once"},
		{name: "unknown kind", edit: func(r *PageRecipe) {
			editSection(t, r, 0, func(section map[string]any) { section["kind"] = "gallery" })
		}, field: "sections[0].kind", message: "not known"},
		{name: "unknown input source", edit: func(r *PageRecipe) {
			editSection(t, r, 0, func(section map[string]any) { section["input"] = map[string]any{"source": "chat"} })
		}, field: "sections[0].input.source", message: "not known"},
		{name: "text with moments input", edit: func(r *PageRecipe) {
			editSection(t, r, 0, func(section map[string]any) { section["input"] = map[string]any{"source": "moments"} })
		}, field: "sections[0].input.source", message: "can't use"},
		{name: "moments with transcript input", edit: func(r *PageRecipe) {
			editSection(t, r, 2, func(section map[string]any) { section["input"] = map[string]any{"source": "fullTranscript"} })
		}, field: "sections[2].input.source", message: "can't use"},
		{name: "player with input", edit: func(r *PageRecipe) {
			editSection(t, r, 1, func(section map[string]any) { section["input"] = map[string]any{"source": "fullTranscript"} })
		}, field: "sections[1].input", message: "takes no input"},
		{name: "player with prompt", edit: func(r *PageRecipe) {
			editSection(t, r, 1, func(section map[string]any) { section["prompt"] = map[string]any{"system": "", "user_template": "x"} })
		}, field: "sections[1].prompt", message: "takes no prompt"},
		{name: "two videos", edit: func(r *PageRecipe) {
			copyOf := append(json.RawMessage(nil), r.Sections[1]...)
			r.Sections = append(r.Sections, copyOf)
			editSection(t, r, 3, func(section map[string]any) { section["id"] = "player2" })
		}, field: "sections[3].kind", message: "only one video"},
		{name: "two moments blocks", edit: func(r *PageRecipe) {
			copyOf := append(json.RawMessage(nil), r.Sections[2]...)
			r.Sections = append(r.Sections, copyOf)
			editSection(t, r, 3, func(section map[string]any) { section["id"] = "moments2" })
		}, field: "sections[3].kind", message: "only one"},
		{name: "unknown model", edit: func(r *PageRecipe) { r.LLM = json.RawMessage(`{"model":"no-such-model"}`) }, field: "llm.model", message: "not offered"},
		{name: "unknown section model", edit: func(r *PageRecipe) {
			editSection(t, r, 0, func(section map[string]any) { section["llm"] = map[string]any{"model": "no-such-model"} })
		}, field: "sections[0].llm.model", message: "not offered"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recipe := loadSeedRecipe(t)
			if tc.edit != nil {
				tc.edit(recipe)
			}
			category, name := "bunny-video", "video-moments"
			if tc.category != "" {
				category = tc.category
			}
			if tc.recipe != "" {
				name = tc.recipe
			}
			result := service.Validate(tenantCtx, category, name, recipe)
			if !hasItem(result.Errors, tc.field, tc.message) {
				t.Fatalf("expected an error on %q containing %q, got %+v", tc.field, tc.message, result.Errors)
			}
		})
	}
}

func TestRecipeValidationWarnings(t *testing.T) {
	gateway := newRecipeTestGateway(t)
	service, _, tenantCtx := setupRecipeTest(t, gateway.server.URL)

	// A retiring model.
	recipe := loadSeedRecipe(t)
	recipe.LLM = json.RawMessage(`{"model":"old-model"}`)
	result := service.Validate(tenantCtx, "bunny-video", "video-moments", recipe)
	if len(result.Errors) != 0 || !hasItem(result.Warnings, "llm.model", "retired on 2027-01-22") {
		t.Fatalf("expected a retirement warning only, got %+v", result)
	}

	// Breaks on with the seed's stripe pair: clean. The first moment is the
	// page's third pane, so it takes the first colour, which is not the video
	// pane's: the first break shows.
	recipe = loadSeedRecipe(t)
	editSection(t, recipe, 2, func(section map[string]any) {
		section["breaks"].(map[string]any)["enabled"] = true
	})
	result = service.Validate(tenantCtx, "bunny-video", "video-moments", recipe)
	if len(result.Errors) != 0 || len(result.Warnings) != 0 {
		t.Fatalf("the seed with breaks on must validate cleanly, got %+v", result)
	}

	// Swap the pair: the first moment now matches the video pane above it.
	recipe.Striping = json.RawMessage(`{"colours":["#f8fafc","#ffffff"]}`)
	result = service.Validate(tenantCtx, "bunny-video", "video-moments", recipe)
	if len(result.Errors) != 0 || len(result.Warnings) != 1 || !hasItem(result.Warnings, "striping", "first break will not show") {
		t.Fatalf("expected a first-break warning only, got %+v", result)
	}

	// A recipe written before striping still has an alternate design: it is
	// no longer read, and the recipe keeps working. The design it names need
	// not exist.
	recipe = loadSeedRecipe(t)
	editSection(t, recipe, 2, func(section map[string]any) {
		section["alternateDesign"] = map[string]any{"category": "default", "title": "No such design"}
	})
	result = service.Validate(tenantCtx, "bunny-video", "video-moments", recipe)
	if len(result.Errors) != 0 || len(result.Warnings) != 1 || !hasItem(result.Warnings, "sections[2].alternateDesign", "no longer used") {
		t.Fatalf("expected an alternate-design warning only, got %+v", result)
	}

	// Without striping, and with breaks off, a recipe is still valid: its
	// page is simply not striped.
	recipe = loadSeedRecipe(t)
	recipe.Striping = nil
	result = service.Validate(tenantCtx, "bunny-video", "video-moments", recipe)
	if len(result.Errors) != 0 || len(result.Warnings) != 0 {
		t.Fatalf("a recipe without striping must validate cleanly, got %+v", result)
	}

	// An unreachable gateway is a warning, never an error.
	gateway.server.Close()
	offlineService, _, offlineCtx := setupRecipeTest(t, gateway.server.URL)
	result = offlineService.Validate(offlineCtx, "bunny-video", "video-moments", loadSeedRecipe(t))
	if len(result.Errors) != 0 || !hasItem(result.Warnings, "llm.model", "can't be reached") {
		t.Fatalf("expected an unreachable-gateway warning only, got %+v", result)
	}
}

func TestRecipePathParams(t *testing.T) {
	for _, value := range []string{"../x", "", "a/b", "A", "a.b", "a b", ".."} {
		if IsValidRecipePathParam(value) {
			t.Errorf("%q must be rejected", value)
		}
	}
	for _, value := range []string{"bunny-video", "video-moments", "a1"} {
		if !IsValidRecipePathParam(value) {
			t.Errorf("%q must be accepted", value)
		}
	}
}

func TestRecipeSaveRoundTripKeepsNestedFields(t *testing.T) {
	gateway := newRecipeTestGateway(t)
	service, _, _ := setupRecipeTest(t, gateway.server.URL)

	input := `{"id":"mine","title":"Mine","version":1,"source":{"resourceCategory":"bunny-video","future":true},` +
		`"llm":{"model":"claude-sonnet-4-6","future":1},"page":{"titleTemplate":"{{VIDEO_TITLE}}","future":"x"},` +
		`"striping":{"colours":["#ffffff","#f8fafc"],"future":2},` +
		`"sections":[{"id":"intro","kind":"text","future":{"a":[1,2]}}]}`
	var recipe PageRecipe
	if err := json.Unmarshal([]byte(input), &recipe); err != nil {
		t.Fatal(err)
	}
	if err := service.SaveRecipe(recipeTestTenant, "bunny-video", "mine", &recipe); err != nil {
		t.Fatal(err)
	}

	loaded, err := service.GetRecipe(recipeTestTenant, "bunny-video", "mine")
	if err != nil {
		t.Fatal(err)
	}
	output, _ := json.Marshal(loaded)

	var want, got any
	_ = json.Unmarshal([]byte(input), &want)
	_ = json.Unmarshal(output, &got)
	wantJSON, _ := json.Marshal(want)
	gotJSON, _ := json.Marshal(got)
	if string(wantJSON) != string(gotJSON) {
		t.Fatalf("the recipe changed on a save and reload:\nwant %s\ngot  %s", wantJSON, gotJSON)
	}

	list, err := service.ListRecipes(recipeTestTenant)
	if err != nil {
		t.Fatal(err)
	}
	if entries := list["bunny-video"]; len(entries) != 1 || entries[0].Name != "mine" || entries[0].AdminTitle != "Mine" {
		t.Fatalf("the saved recipe should be listed under its title: %v", list)
	}

	if err := service.DeleteRecipe(recipeTestTenant, "bunny-video", "mine"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.GetRecipe(recipeTestTenant, "bunny-video", "mine"); !IsRecipeNotFound(err) {
		t.Fatalf("expected not found after delete, got %v", err)
	}
}

func TestFillPrompt(t *testing.T) {
	section := &RecipeSection{Prompt: &RecipePrompt{
		System:       "About {{VIDEO_TITLE}}",
		UserTemplate: "Shell: {{SHELL_JSON}}\nQuotes: {{QUOTES}}\nHeadline: [{{HEADLINES}}] {{not_a_placeholder}}",
	}}
	system, user := NewRecipeRunner().FillPrompt(section, map[string]string{
		"VIDEO_TITLE": "My video",
		"SHELL_JSON":  `{"a":1}`,
		"QUOTES":      "he said {{HEADLINES}}",
	})
	if system != "About My video" {
		t.Fatalf("unexpected system: %q", system)
	}
	want := "Shell: {\"a\":1}\nQuotes: he said {{HEADLINES}}\nHeadline: [] {{not_a_placeholder}}"
	if user != want {
		t.Fatalf("unexpected user prompt:\nwant %q\ngot  %q", want, user)
	}
}

func TestStripHTMLFence(t *testing.T) {
	cases := map[string]string{
		"```html\n<h2>Hi</h2>\n```":   "<h2>Hi</h2>",
		"  ```html\n<p>a</p>\n```\n ": "<p>a</p>",
		"<h2>Hi</h2>":                 "<h2>Hi</h2>",
		"```html\n<p>open only</p>":   "<p>open only</p>",
		"\n<p>plain</p>\n":            "<p>plain</p>",
	}
	for input, want := range cases {
		if got := StripHTMLFence(input); got != want {
			t.Errorf("StripHTMLFence(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestMergeRecipeLLM(t *testing.T) {
	low, high := 0.4, 0.9
	merged := MergeRecipeLLM(
		RecipeLLM{Model: "a", MaxTokens: 2000, Temperature: &low, TimeoutSeconds: 90},
		&RecipeLLM{MaxTokens: 500, Temperature: &high, TimeoutSeconds: 180},
	)
	if merged.Model != "a" || merged.MaxTokens != 500 || *merged.Temperature != 0.9 || merged.TimeoutSeconds != 180 {
		t.Fatalf("unexpected merge: %+v", merged)
	}

	// timeoutSeconds only raises the timeout.
	if call := RecipeLLMCall(RecipeLLM{TimeoutSeconds: 30}, "", "x"); call.Timeout != 0 {
		t.Fatalf("a timeout below the default must leave the default in place, got %v", call.Timeout)
	}
	if call := RecipeLLMCall(merged, "", "x"); call.Timeout != 180*time.Second {
		t.Fatalf("expected 180s, got %v", call.Timeout)
	}
}

func TestCompleteSendsSystemMessageAndDropsTemperature(t *testing.T) {
	gateway := newRecipeTestGateway(t)
	_, aaiService, tenantCtx := setupRecipeTest(t, gateway.server.URL)
	temperature := 0.4

	completion, err := aaiService.Complete(tenantCtx, Call{System: "sys", User: "usr", Model: "claude-sonnet-4-6", MaxTokens: 123, Temperature: &temperature})
	if err != nil {
		t.Fatal(err)
	}
	if completion.RequestID != "req-1" || !strings.Contains(completion.Content, "<h2>Hello</h2>") {
		t.Fatalf("unexpected completion: %+v", completion)
	}

	if _, err := aaiService.Complete(tenantCtx, Call{User: "usr", Model: "claude-sonnet-5-5", Temperature: &temperature}); err != nil {
		t.Fatal(err)
	}
	// A model the gateway doesn't list never gets temperature either.
	if _, err := aaiService.Complete(tenantCtx, Call{User: "usr", Model: "unlisted", Temperature: &temperature}); err != nil {
		t.Fatal(err)
	}

	first, second, third := gateway.bodies[0], gateway.bodies[1], gateway.bodies[2]
	messages := first["messages"].([]any)
	if len(messages) != 2 || messages[0].(map[string]any)["role"] != "system" || messages[0].(map[string]any)["content"] != "sys" ||
		messages[1].(map[string]any)["role"] != "user" || messages[1].(map[string]any)["content"] != "usr" {
		t.Fatalf("unexpected messages: %v", messages)
	}
	if first["temperature"] != 0.4 || first["max_tokens"] != float64(123) {
		t.Fatalf("temperature and max_tokens should be sent to a model that supports them: %v", first)
	}
	if gateway.authHeaders[0] != "test-key" {
		t.Fatalf("the key is sent raw in Authorization, got %q", gateway.authHeaders[0])
	}

	if _, sent := second["temperature"]; sent {
		t.Fatalf("temperature must not be sent to claude-sonnet-5-5: %v", second)
	}
	if len(second["messages"].([]any)) != 1 || second["max_tokens"] != float64(aaiDefaultMaxTokens) {
		t.Fatalf("no system message and the default max_tokens expected: %v", second)
	}
	if _, sent := third["temperature"]; sent {
		t.Fatalf("temperature must not be sent to an unlisted model: %v", third)
	}
}

func TestCompleteRetriesOnceOnRateLimit(t *testing.T) {
	gateway := newRecipeTestGateway(t)
	gateway.rateLimitOne = true
	_, aaiService, tenantCtx := setupRecipeTest(t, gateway.server.URL)

	completion, err := aaiService.Complete(tenantCtx, Call{User: "usr"})
	if err != nil {
		t.Fatal(err)
	}
	if gateway.calls.Load() != 2 || completion.RequestID != "req-1" {
		t.Fatalf("expected one retry, got %d calls", gateway.calls.Load())
	}
}

func TestCompleteGivesUpWhenRetryAfterExceedsTimeout(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	_, aaiService, tenantCtx := setupRecipeTest(t, server.URL)

	_, err := aaiService.Complete(tenantCtx, Call{User: "usr", Timeout: 2 * time.Second})
	if err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("expected a 429 error, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected no retry, got %d calls", calls)
	}
}

func TestPreviewSection(t *testing.T) {
	gateway := newRecipeTestGateway(t)
	service, _, tenantCtx := setupRecipeTest(t, gateway.server.URL)
	recipe := loadSeedRecipe(t)

	result, err := service.PreviewSection(tenantCtx, &RecipePreviewRequest{
		Section:   recipe.Sections[0],
		LLM:       recipe.LLM,
		Values:    map[string]string{"VIDEO_TITLE": "My video", "TRANSCRIPT": "Some words."},
		ShellJSON: `{"bgColour":"#fff"}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.HTML != "<h2>Hello</h2>" || result.RequestID != "req-1" {
		t.Fatalf("unexpected preview: %+v", result)
	}

	body := gateway.bodies[0]
	user := body["messages"].([]any)[1].(map[string]any)["content"].(string)
	for _, want := range []string{`{"bgColour":"#fff"}`, "My video", "Some words."} {
		if !strings.Contains(user, want) {
			t.Fatalf("the user prompt should contain %q", want)
		}
	}
	if strings.Contains(user, "{{") {
		t.Fatalf("the user prompt still has a placeholder: %s", user)
	}
	// The section's llm overrides the recipe's field by field.
	if body["model"] != "claude-sonnet-4-6" || body["max_tokens"] != float64(2000) || body["temperature"] != 0.4 {
		t.Fatalf("unexpected llm settings sent: %v", body)
	}

	// A player section has no prompt.
	_, err = service.PreviewSection(tenantCtx, &RecipePreviewRequest{Section: recipe.Sections[1]})
	var requestErr *RecipeRequestError
	if !asRecipeRequestError(err, &requestErr) || requestErr.Status != 400 {
		t.Fatalf("expected a 400 for a player section, got %v", err)
	}

	// No AssemblyAI key.
	tenantCtx.Config.AAIAPIKey = ""
	_, err = service.PreviewSection(tenantCtx, &RecipePreviewRequest{Section: recipe.Sections[0]})
	if !asRecipeRequestError(err, &requestErr) || requestErr.Status != 400 || requestErr.Message != "AssemblyAI required" {
		t.Fatalf("expected a 400 without a key, got %v", err)
	}
}

func asRecipeRequestError(err error, target **RecipeRequestError) bool {
	requestErr, ok := err.(*RecipeRequestError)
	if ok {
		*target = requestErr
	}
	return ok
}

func TestCopyDefaultRecipesSeedsNewTenant(t *testing.T) {
	previous := pkgconfig.BackendPath
	pkgconfig.BackendPath = t.TempDir()
	t.Cleanup(func() { pkgconfig.BackendPath = previous })

	// pkg/ is resolved from the working directory, as in a running server.
	t.Chdir(recipeTestRepoRoot)

	service := &MultiTenantService{}
	tenantDir := filepath.Join(pkgconfig.BackendPath, "config", "new-tenant")
	if err := os.MkdirAll(tenantDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := service.copyDefaultRecipes("new-tenant"); err != nil {
		t.Fatal(err)
	}
	if err := service.copyDefaultDesigns("new-tenant"); err != nil {
		t.Fatal(err)
	}

	for _, file := range []string{"manifest.json", filepath.Join("bunny-video", "video-moments.json")} {
		if _, err := os.Stat(filepath.Join(tenantDir, "recipes", file)); err != nil {
			t.Fatalf("the new tenant should have recipes/%s: %v", file, err)
		}
	}

	data, err := os.ReadFile(filepath.Join(tenantDir, "designLibrary.json"))
	if err != nil {
		t.Fatal(err)
	}
	var library types.DesignLibraryConfig
	if err := json.Unmarshal(data, &library); err != nil {
		t.Fatal(err)
	}
	found := false
	for i := range library {
		if library[i].Title == "Bunny Video" && library[i].Locked && library[i].Retain && designHasBunnyNode(&library[i]) {
			found = true
		}
	}
	if !found {
		t.Fatal("the new tenant's design library should have a locked, retained Bunny Video entry")
	}
}

func TestVerbatimWarnings(t *testing.T) {
	spans := []ResolvedSpan{
		{Type: "quote", Text: "You're not alone."},
		{Type: "quote", Text: "It is   finished"},
		{Type: "quote", Text: "This one is missing"},
	}
	generated := `<h3>Title</h3><p><em>“You’re not <strong>alone</strong>.”</em></p><p>It is&nbsp;finished &amp; done</p>`

	warnings := VerbatimWarnings(generated, spans)
	if len(warnings) != 1 {
		t.Fatalf("expected 1 warning, got %d: %+v", len(warnings), warnings)
	}
	if warnings[0].Field != "quote" || !strings.Contains(warnings[0].Message, "This one is missing") {
		t.Fatalf("unexpected warning: %+v", warnings[0])
	}

	if got := VerbatimWarnings(generated, nil); got == nil || len(got) != 0 {
		t.Fatalf("expected an empty, non-nil list, got %#v", got)
	}
}

func TestRunSectionRefusals(t *testing.T) {
	service, _, tenantCtx := setupRecipeTest(t, "http://127.0.0.1:1")

	cases := []struct {
		name    string
		request RecipeRunRequest
		status  int
	}{
		{"bad recipe path", RecipeRunRequest{Recipe: "../x", ResourceID: "r", SectionID: "intro"}, 400},
		{"missing ids", RecipeRunRequest{Recipe: "bunny-video/video-moments"}, 400},
		{"unknown recipe", RecipeRunRequest{Recipe: "bunny-video/nope", ResourceID: "r", SectionID: "intro"}, 404},
	}
	for _, tc := range cases {
		_, err := service.RunSection(tenantCtx, &tc.request)
		var requestErr *RecipeRequestError
		if !errors.As(err, &requestErr) || requestErr.Status != tc.status {
			t.Errorf("%s: expected a %d RecipeRequestError, got %v", tc.name, tc.status, err)
		}
	}

	tenantCtx.Config.AAIAPIKey = ""
	_, err := service.RunSection(tenantCtx, &RecipeRunRequest{Recipe: "bunny-video/video-moments", ResourceID: "r", SectionID: "intro"})
	var requestErr *RecipeRequestError
	if !errors.As(err, &requestErr) || requestErr.Status != 400 || requestErr.Message != "AssemblyAI required" {
		t.Errorf("expected AssemblyAI required, got %v", err)
	}
}
