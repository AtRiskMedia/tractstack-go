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

	// A moment without the selection the recipe names is still written: its place in
	// the prompt is empty.
	if _, err := service.RunSection(tenantCtx, &RecipeRunRequest{
		Recipe: "bunny-video/video-moments", ResourceID: "video-1", SectionID: "moments", MomentID: noAnecdote.ID,
		UserTemplateOverride: "Only this: [{{ANECDOTES}}]",
	}); err != nil {
		t.Fatalf("a moment without its anecdote: %v", err)
	}
	if user = recipeTestUserMessage(t, gateway); user != "Only this: []" {
		t.Fatalf("prompt of a moment without its anecdote: %q", user)
	}

	refusals := []struct {
		name    string
		request RecipeRunRequest
		status  int
	}{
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

// The input hash says what the transcript gave an instance. It is the same for the same
// words and selections, whatever the shell, the title or the moment's place; it changes
// with a correction inside the moment and with a moved selection, and not with a rename.
// Asking for it calls no model.
func TestRecipeInputHash(t *testing.T) {
	service, transcripts, gateway, store := setupRecipeRunTest(t)
	tenantCtx := recipeRunTestCtx
	first, _ := store()

	moment, err := transcripts.CreateMoment(tenantCtx, first, MomentInput{
		StartWord: 2, EndWord: 8,
		Spans: []transcript.Span{{Type: "anecdote", StartWord: 2, EndWord: 4}},
	})
	if err != nil {
		t.Fatal(err)
	}
	outside, err := transcripts.CreateMoment(tenantCtx, first, MomentInput{
		StartWord: 0, EndWord: 1,
		Spans: []transcript.Span{{Type: "anecdote", StartWord: 0, EndWord: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}

	gateway.content = "<h3>x</h3>"
	run := func(index, count int, shell string) string {
		t.Helper()
		result, err := service.RunSection(tenantCtx, &RecipeRunRequest{
			ResourceID: "video-1", Recipe: "bunny-video/video-moments", SectionID: "moments",
			MomentID: moment.ID, MomentIndex: index, MomentCount: count, ShellJSON: shell,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(result.InputHash) != 64 {
			t.Fatalf("input hash %q is not a SHA-256 in hex", result.InputHash)
		}
		return result.InputHash
	}
	written := run(1, 2, `{"bgColour":"#ffffff"}`)
	if again := run(2, 5, `{"bgColour":"#000000"}`); again != written {
		t.Fatalf("the hash changed with the index, the count or the shell: %s, was %s", again, written)
	}

	calls := len(gateway.bodies)
	ask := func() map[string]RecipeInputHashItem {
		t.Helper()
		answers, err := service.InputHashes(tenantCtx, &RecipeInputHashesRequest{
			ResourceID: "video-1", Recipe: "bunny-video/video-moments",
			Items: []RecipeInputHashItem{
				{SectionID: "intro"},
				{SectionID: "moments", MomentID: moment.ID},
				{SectionID: "moments", MomentID: outside.ID},
				{SectionID: "moments", MomentID: "gone"},
				{SectionID: "player"},
				{SectionID: "nope"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(answers) != 6 {
			t.Fatalf("%d answers, want 6", len(answers))
		}
		byKey := map[string]RecipeInputHashItem{}
		for _, answer := range answers {
			byKey[answer.SectionID+"/"+answer.MomentID] = answer
		}
		return byKey
	}
	before := ask()
	if len(gateway.bodies) != calls {
		t.Fatalf("asking for hashes made %d gateway calls", len(gateway.bodies)-calls)
	}
	if got := before["moments/"+moment.ID].InputHash; got != written {
		t.Fatalf("input-hashes gives %s, run-section gave %s", got, written)
	}
	if before["intro/"].InputHash == "" || before["intro/"].InputHash == written {
		t.Fatalf("intro hash: %+v", before["intro/"])
	}
	for _, key := range []string{"moments/gone", "player/", "nope/"} {
		if answer := before[key]; answer.InputHash != "" || answer.Error == "" {
			t.Errorf("%s: %+v, want an error and no hash", key, answer)
		}
	}

	// A rename raises the moment's version and changes nothing the prompt reads.
	if _, conflict, err := transcripts.UpdateMoment(tenantCtx, moment.ID, MomentInput{
		Label: "Renamed", StartWord: 2, EndWord: 8,
		Spans: []transcript.Span{{Type: "anecdote", StartWord: 2, EndWord: 4}},
	}, 1); err != nil || conflict != nil {
		t.Fatalf("rename: %v, %+v", err, conflict)
	}
	if renamed := ask(); renamed["moments/"+moment.ID].InputHash != written {
		t.Fatal("a rename changed the hash")
	}

	// A correction inside the moment changes its hash and the intro's, not the other moment's.
	if _, _, err := transcripts.SaveEdits(tenantCtx, first, transcript.EditsData{WordOverrides: map[string]string{"3": "friend"}}, 0); err != nil {
		t.Fatal(err)
	}
	corrected := ask()
	if corrected["moments/"+moment.ID].InputHash == written {
		t.Fatal("a correction inside the moment left its hash")
	}
	if corrected["intro/"].InputHash == before["intro/"].InputHash {
		t.Fatal("a correction left the intro's hash")
	}
	if corrected["moments/"+outside.ID].InputHash != before["moments/"+outside.ID].InputHash {
		t.Fatal("a correction outside a moment changed its hash")
	}

	// A moved selection changes the hash.
	if _, conflict, err := transcripts.UpdateMoment(tenantCtx, moment.ID, MomentInput{
		Label: "Renamed", StartWord: 2, EndWord: 8,
		Spans: []transcript.Span{{Type: "anecdote", StartWord: 2, EndWord: 5}},
	}, 2); err != nil || conflict != nil {
		t.Fatalf("move: %v, %+v", err, conflict)
	}
	if moved := ask(); moved["moments/"+moment.ID].InputHash == corrected["moments/"+moment.ID].InputHash {
		t.Fatal("a moved selection left the hash")
	}

	for name, request := range map[string]*RecipeInputHashesRequest{
		"no resource":   {Recipe: "bunny-video/video-moments"},
		"bad recipe":    {ResourceID: "video-1", Recipe: "nope"},
		"no such video": {ResourceID: "gone", Recipe: "bunny-video/video-moments"},
	} {
		var refused *RecipeRequestError
		if _, err := service.InputHashes(tenantCtx, request); !errors.As(err, &refused) {
			t.Errorf("%s: %v, want a refused request", name, err)
		}
	}
}
