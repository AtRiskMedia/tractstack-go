//go:build fts5

package services

import (
	"errors"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/transcript"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// The tenant context of the running test.
var recipeRunTestCtx *tenant.Context

// recipeTestUserMessage returns the user message of the gateway's last call.
func recipeTestUserMessage(t *testing.T, gateway *recipeTestGateway) string {
	t.Helper()
	if len(gateway.bodies) == 0 {
		t.Fatal("the gateway was not called")
	}
	messages, _ := gateway.bodies[len(gateway.bodies)-1]["messages"].([]any)
	for _, raw := range messages {
		message, _ := raw.(map[string]any)
		if message["role"] == "user" {
			content, _ := message["content"].(string)
			return content
		}
	}
	t.Fatal("no user message in the gateway call")
	return ""
}

// setupRecipeRunTest gives the recipe test tenant a database holding two
// videos with a transcript each, and the seed recipe as a tenant recipe.
func setupRecipeRunTest(t *testing.T) (*PageRecipeService, *TranscriptService, *recipeTestGateway, func() (string, string)) {
	t.Helper()
	gateway := newRecipeTestGateway(t)
	service, _, tenantCtx := setupRecipeTest(t, gateway.server.URL)

	_, dbCtx := setupBunnyResourceTest(t)
	if err := database.NewTableCreator().CreateSchema(t.Context(), dbCtx.Database.Conn); err != nil {
		t.Fatalf("schema creation failed: %v", err)
	}
	tenantCtx.Database = dbCtx.Database
	tenantCtx.Database.TenantID = tenantCtx.TenantID
	tenantCtx.CacheManager = dbCtx.CacheManager
	tenantCtx.CacheManager.InitializeTenant(tenantCtx.TenantID)

	insertBunnyTestResource(t, tenantCtx, "video-1", "video-one", BunnyVideoCategory, map[string]any{"guid": "g1"})
	insertBunnyTestResource(t, tenantCtx, "video-2", "video-two", BunnyVideoCategory, map[string]any{"guid": "g2"})

	if err := service.SaveRecipe(tenantCtx.TenantID, "bunny-video", "video-moments", loadSeedRecipe(t)); err != nil {
		t.Fatal(err)
	}
	recipeRunTestCtx = tenantCtx
	transcripts := NewTranscriptService(tenantCtx.Logger)
	return service, transcripts, gateway, func() (string, string) {
		return storeTestTranscript(t, tenantCtx, "video-1"), storeTestTranscript(t, tenantCtx, "video-2")
	}
}

func TestRunSectionFillsPromptAndChecksQuotes(t *testing.T) {
	service, transcripts, gateway, store := setupRecipeRunTest(t)
	tenantCtx := recipeRunTestCtx
	first, second := store()

	moment, err := transcripts.CreateMoment(tenantCtx, first, MomentInput{
		StartWord: 2,
		EndWord:   8,
		Spans: []transcript.Span{
			{Type: "anecdote", StartWord: 2, EndWord: 4},
			{Type: "quote", StartWord: 7, EndWord: 8},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	noAnecdote, err := transcripts.CreateMoment(tenantCtx, first, MomentInput{StartWord: 0, EndWord: 1})
	if err != nil {
		t.Fatal(err)
	}
	other, err := transcripts.CreateMoment(tenantCtx, second, MomentInput{
		StartWord: 0, EndWord: 4,
		Spans: []transcript.Span{{Type: "anecdote", StartWord: 0, EndWord: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}

	// The intro gets the whole corrected transcript.
	gateway.content = "<h2>Intro</h2>"
	result, err := service.RunSection(tenantCtx, &RecipeRunRequest{
		ResourceID: "video-1", Recipe: "bunny-video/video-moments", SectionID: "intro", ShellJSON: `{"shell":1}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.HTML != "<h2>Intro</h2>" || len(result.Warnings) != 0 || result.RequestID != "req-1" {
		t.Fatalf("intro result: %+v", result)
	}
	user := recipeTestUserMessage(t, gateway)
	if !strings.Contains(user, "Hello there, my frend Bob.\n\nShe said you are healed.") || !strings.Contains(user, `{"shell":1}`) {
		t.Fatalf("intro prompt: %q", user)
	}

	// A moment gets its range text and its selections; the quote is missing
	// from the copy, so it is flagged.
	gateway.content = "<h3>Healed</h3><p>She spoke.</p>"
	result, err = service.RunSection(tenantCtx, &RecipeRunRequest{
		ResourceID: "video-1", Recipe: "bunny-video/video-moments", SectionID: "moments",
		MomentID: moment.ID, MomentIndex: 1, MomentCount: 2, ShellJSON: "{}",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Warnings) != 1 || result.Warnings[0].Field != "quote" {
		t.Fatalf("expected one quote warning, got %+v", result.Warnings)
	}
	user = recipeTestUserMessage(t, gateway)
	for _, want := range []string{"moment 1 of 2", "my frend Bob.\n\nShe said you are", "you are"} {
		if !strings.Contains(user, want) {
			t.Fatalf("moment prompt lacks %q: %q", want, user)
		}
	}

	// With the quote in the copy there is no warning, and an override replaces
	// the user template for this run only.
	gateway.content = "<h3>Healed</h3><p><em>“you are”</em></p>"
	result, err = service.RunSection(tenantCtx, &RecipeRunRequest{
		ResourceID: "video-1", Recipe: "bunny-video/video-moments", SectionID: "moments",
		MomentID: moment.ID, MomentIndex: 1, MomentCount: 2, ShellJSON: "{}",
		UserTemplateOverride: "Only this: {{ANECDOTES}}",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Warnings) != 0 {
		t.Fatalf("expected no warning, got %+v", result.Warnings)
	}
	if user = recipeTestUserMessage(t, gateway); user != "Only this: my frend Bob." {
		t.Fatalf("override prompt: %q", user)
	}

	refusals := []struct {
		name    string
		request RecipeRunRequest
		status  int
	}{
		{"missing required selection", RecipeRunRequest{ResourceID: "video-1", SectionID: "moments", MomentID: noAnecdote.ID}, 400},
		{"moment of another video", RecipeRunRequest{ResourceID: "video-1", SectionID: "moments", MomentID: other.ID}, 400},
		{"no moment id", RecipeRunRequest{ResourceID: "video-1", SectionID: "moments"}, 400},
		{"unknown moment", RecipeRunRequest{ResourceID: "video-1", SectionID: "moments", MomentID: "nope"}, 404},
		{"player section", RecipeRunRequest{ResourceID: "video-1", SectionID: "player"}, 400},
		{"unknown section", RecipeRunRequest{ResourceID: "video-1", SectionID: "nope"}, 404},
		{"unknown video", RecipeRunRequest{ResourceID: "nope", SectionID: "intro"}, 404},
	}
	calls := gateway.calls.Load()
	for _, tc := range refusals {
		tc.request.Recipe = "bunny-video/video-moments"
		_, err := service.RunSection(tenantCtx, &tc.request)
		var requestErr *RecipeRequestError
		if !errors.As(err, &requestErr) || requestErr.Status != tc.status {
			t.Errorf("%s: expected a %d RecipeRequestError, got %v", tc.name, tc.status, err)
		}
	}
	if gateway.calls.Load() != calls {
		t.Fatalf("a refused run reached the gateway")
	}
}
