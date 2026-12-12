//go:build fts5

package services

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/transcript"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// A ten-word transcript in two paragraphs (words 0-4 and 5-9), stored three
// words per chunk so every read crosses chunks.
func storeTestTranscript(t *testing.T, tenantCtx *tenant.Context, resourceID string) string {
	t.Helper()
	texts := []string{"Hello", "there,", "my", "frend", "Bob.", "She", "said", "you", "are", "healed."}
	var chunks []transcript.WordChunk
	for first := 0; first < len(texts); first += 3 {
		var words [][]any
		for i := first; i < first+3 && i < len(texts); i++ {
			words = append(words, []any{texts[i], i * 1000, i*1000 + 900, 0.9})
		}
		wordsJSON, err := json.Marshal(words)
		if err != nil {
			t.Fatal(err)
		}
		chunks = append(chunks, transcript.WordChunk{ChunkIndex: first / 3, FirstWord: first, WordsJSON: wordsJSON})
	}
	id, err := tenantCtx.TranscriptRepo().Store(tenantCtx.TenantID, &transcript.Transcript{
		ResourceID:      resourceID,
		BunnyGUID:       "guid-" + resourceID,
		AAITranscriptID: "aai-" + resourceID,
		WordCount:       len(texts),
		ChunkSize:       3,
		SentencesJSON:   json.RawMessage(`[[0,4,0,4900],[5,9,5000,9900]]`),
		ParagraphsJSON:  json.RawMessage(`[[0,4,0,4900],[5,9,5000,9900]]`),
	}, chunks)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// setupTranscriptSchema builds the whole tenant schema, which the tag fts5 needs.
func setupTranscriptSchema(t *testing.T) (*ResourceService, *tenant.Context) {
	t.Helper()
	resourceService, tenantCtx := setupBunnyResourceTest(t)
	if err := database.NewTableCreator().CreateSchema(t.Context(), tenantCtx.Database.Conn); err != nil {
		t.Fatalf("schema creation failed: %v", err)
	}
	return resourceService, tenantCtx
}

func setupTranscriptService(t *testing.T) (*TranscriptService, *tenant.Context, string) {
	t.Helper()
	_, tenantCtx := setupTranscriptSchema(t)
	return NewTranscriptService(tenantCtx.Logger), tenantCtx, storeTestTranscript(t, tenantCtx, "video-1")
}

func requestStatus(err error) int {
	var requestErr *TranscriptRequestError
	if errors.As(err, &requestErr) {
		return requestErr.Status
	}
	return 0
}

func TestCorrectedTextFormatsAndEdits(t *testing.T) {
	service, tenantCtx, id := setupTranscriptService(t)

	plain, err := service.CorrectedText(tenantCtx, id, TranscriptTextPlain, -1, -1)
	if err != nil {
		t.Fatal(err)
	}
	if plain != "Hello there, my frend Bob. She said you are healed." {
		t.Fatalf("plain text: %q", plain)
	}

	version, conflict, err := service.SaveEdits(tenantCtx, id, transcript.EditsData{
		WordOverrides: map[string]string{"3": "good friend"},
		Excluded:      []transcript.WordRange{{StartWord: 5, EndWord: 6}, {StartWord: 6, EndWord: 7}},
	}, 0)
	if err != nil || conflict != nil || version != 1 {
		t.Fatalf("first save: version %d, conflict %v, err %v", version, conflict, err)
	}

	edits, err := service.GetEdits(tenantCtx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(edits.Data.Excluded) != 1 || edits.Data.Excluded[0] != (transcript.WordRange{StartWord: 5, EndWord: 7}) {
		t.Fatalf("overlapping exclusions were not merged: %+v", edits.Data.Excluded)
	}

	prompt, err := service.CorrectedText(tenantCtx, id, TranscriptTextPrompt, -1, -1)
	if err != nil {
		t.Fatal(err)
	}
	if prompt != "Hello there, my good friend Bob.\n\nare healed." {
		t.Fatalf("prompt text: %q", prompt)
	}

	// A range inside the first paragraph through part of the second.
	part, err := service.CorrectedText(tenantCtx, id, TranscriptTextPrompt, 3, 8)
	if err != nil {
		t.Fatal(err)
	}
	if part != "good friend Bob.\n\nare" {
		t.Fatalf("partial prompt text: %q", part)
	}

	// A paragraph left with no words is omitted.
	if _, _, err := service.SaveEdits(tenantCtx, id, transcript.EditsData{Excluded: []transcript.WordRange{{StartWord: 5, EndWord: 9}}}, 1); err != nil {
		t.Fatal(err)
	}
	prompt, _ = service.CorrectedText(tenantCtx, id, TranscriptTextPrompt, -1, -1)
	if prompt != "Hello there, my frend Bob." {
		t.Fatalf("prompt text with an empty paragraph: %q", prompt)
	}
}

func TestSaveEditsVersionConflictAndValidation(t *testing.T) {
	service, tenantCtx, id := setupTranscriptService(t)

	first := transcript.EditsData{WordOverrides: map[string]string{"0": "Hi"}}
	if version, conflict, err := service.SaveEdits(tenantCtx, id, first, 0); err != nil || conflict != nil || version != 1 {
		t.Fatalf("first save: %d %v %v", version, conflict, err)
	}

	// A second tab still at version 0 is refused and handed the current edits.
	version, conflict, err := service.SaveEdits(tenantCtx, id, transcript.EditsData{WordOverrides: map[string]string{"1": "you"}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if conflict == nil || conflict.Version != 1 || conflict.Data.WordOverrides["0"] != "Hi" || version != 0 {
		t.Fatalf("expected a conflict carrying version 1, got version %d conflict %+v", version, conflict)
	}

	merged := transcript.EditsData{WordOverrides: map[string]string{"0": "Hi", "1": "you"}}
	if version, conflict, err := service.SaveEdits(tenantCtx, id, merged, 1); err != nil || conflict != nil || version != 2 {
		t.Fatalf("retry save: %d %v %v", version, conflict, err)
	}

	// A stale version above zero is a conflict too.
	if _, conflict, err := service.SaveEdits(tenantCtx, id, merged, 1); err != nil || conflict == nil || conflict.Version != 2 {
		t.Fatalf("stale update: conflict %+v err %v", conflict, err)
	}

	bad := []transcript.EditsData{
		{WordOverrides: map[string]string{"10": "x"}},
		{WordOverrides: map[string]string{"-1": "x"}},
		{WordOverrides: map[string]string{"2": "  "}},
		{Excluded: []transcript.WordRange{{StartWord: 4, EndWord: 3}}},
		{Excluded: []transcript.WordRange{{StartWord: 8, EndWord: 10}}},
	}
	for i, data := range bad {
		if _, _, err := service.SaveEdits(tenantCtx, id, data, 2); requestStatus(err) != 400 {
			t.Fatalf("bad edits %d: expected a 400, got %v", i, err)
		}
	}
}

func TestMomentsValidateNormalizeAndResolve(t *testing.T) {
	service, tenantCtx, id := setupTranscriptService(t)

	// The moment crosses both paragraphs. Its two overlapping anecdotes merge.
	created, err := service.CreateMoment(tenantCtx, id, MomentInput{
		StartWord: 2,
		EndWord:   8,
		Spans: []transcript.Span{
			{Type: "quote", StartWord: 7, EndWord: 8},
			{Type: "anecdote", StartWord: 3, EndWord: 5},
			{Type: "anecdote", StartWord: 2, EndWord: 3},
			{Type: "headline", StartWord: 2, EndWord: 2},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Label != "Moment 1" || created.Position != 1 || created.StartMs != 2000 || created.EndMs != 8900 {
		t.Fatalf("created moment: %+v", created)
	}
	if created.Text != "my frend Bob.\n\nShe said you are" {
		t.Fatalf("moment text: %q", created.Text)
	}
	if len(created.Spans) != 3 {
		t.Fatalf("expected 3 spans after the merge, got %+v", created.Spans)
	}
	anecdote := created.Spans[1]
	if created.Spans[0].Type != "headline" || anecdote.Type != "anecdote" || anecdote.StartWord != 2 || anecdote.EndWord != 5 ||
		anecdote.Text != "my frend Bob. She" || anecdote.StartMs != 2000 || anecdote.EndMs != 5900 {
		t.Fatalf("normalized spans: %+v", created.Spans)
	}

	// Corrections show in the resolved text; an excluded word is dropped.
	if _, _, err := service.SaveEdits(tenantCtx, id, transcript.EditsData{
		WordOverrides: map[string]string{"3": "friend"},
		Excluded:      []transcript.WordRange{{StartWord: 5, EndWord: 5}},
	}, 0); err != nil {
		t.Fatal(err)
	}
	filtered, err := service.ListResolved(tenantCtx, id, []string{"anecdote"}, []string{"quote"})
	if err != nil {
		t.Fatal(err)
	}
	if len(filtered) != 1 || len(filtered[0].Spans) != 1 || filtered[0].Spans[0].Text != "my friend Bob." {
		t.Fatalf("filtered list: %+v", filtered)
	}
	if len(filtered[0].MissingSpanTypes) != 1 || filtered[0].MissingSpanTypes[0] != "quote" {
		t.Fatalf("missing span types: %+v", filtered[0].MissingSpanTypes)
	}
	// A moment without a required selection is still resolved, and says what it lacks.
	lacking, err := service.ResolveMoment(tenantCtx, created.ID, []string{"anecdote"}, []string{"quote"})
	if err != nil || len(lacking.MissingSpanTypes) != 1 || lacking.MissingSpanTypes[0] != "quote" {
		t.Fatalf("a moment without its required quote: %+v, %v", lacking, err)
	}
	// The spans left out of that call are still stored.
	full, err := service.ResolveMoment(tenantCtx, created.ID, nil, []string{"quote"})
	if err != nil || len(full.Spans) != 3 || len(full.MissingSpanTypes) != 0 {
		t.Fatalf("full resolve: %+v, %v", full, err)
	}
	if _, err := service.ListResolved(tenantCtx, id, []string{"chat"}, nil); requestStatus(err) != 400 {
		t.Fatalf("expected a 400 for an unknown span type, got %v", err)
	}

	refused := []MomentInput{
		{StartWord: 8, EndWord: 9},  // overlaps the first moment
		{StartWord: 0, EndWord: 2},  // overlaps the first moment
		{StartWord: 9, EndWord: 10}, // outside the transcript
		{StartWord: 1, EndWord: 0},  // stops before it starts
		{StartWord: 0, EndWord: 1, Spans: []transcript.Span{{Type: "quote", StartWord: 1, EndWord: 2}}}, // span outside
		{StartWord: 0, EndWord: 1, Spans: []transcript.Span{{Type: "chat", StartWord: 0, EndWord: 1}}},  // unknown type
	}
	for i, input := range refused {
		if _, err := service.CreateMoment(tenantCtx, id, input); requestStatus(err) != 400 {
			t.Fatalf("refused moment %d: expected a 400, got %v", i, err)
		}
	}

	// Narrowing the bounds past a selection is refused; widening is fine.
	narrowed := MomentInput{StartWord: 3, EndWord: 8, Spans: []transcript.Span{{Type: "anecdote", StartWord: 2, EndWord: 5}}}
	if _, _, err := service.UpdateMoment(tenantCtx, created.ID, narrowed, created.Version); requestStatus(err) != 400 || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("expected the narrowed moment to be refused, got %v", err)
	}
	widened := MomentInput{Label: "Healed", StartWord: 1, EndWord: 8, Spans: []transcript.Span{{Type: "anecdote", StartWord: 2, EndWord: 5}}}
	updated, conflict, err := service.UpdateMoment(tenantCtx, created.ID, widened, created.Version)
	if err != nil || conflict != nil || updated.Label != "Healed" || updated.StartMs != 1000 || len(updated.Spans) != 1 {
		t.Fatalf("widened moment: %+v, %+v, %v", updated, conflict, err)
	}
}

func TestUpdateMomentVersionConflict(t *testing.T) {
	service, tenantCtx, id := setupTranscriptService(t)

	created, err := service.CreateMoment(tenantCtx, id, MomentInput{StartWord: 2, EndWord: 8})
	if err != nil || created.Version != 1 {
		t.Fatalf("created moment: %+v, %v", created, err)
	}
	first := MomentInput{StartWord: 2, EndWord: 8, Spans: []transcript.Span{{Type: "quote", StartWord: 7, EndWord: 8}}}
	updated, conflict, err := service.UpdateMoment(tenantCtx, created.ID, first, 1)
	if err != nil || conflict != nil || updated.Version != 2 || len(updated.Spans) != 1 {
		t.Fatalf("first update: %+v, %+v, %v", updated, conflict, err)
	}

	// A second writer that still holds version 1 is refused with the stored moment.
	stale := MomentInput{Label: "Stale", StartWord: 2, EndWord: 8, Spans: []transcript.Span{{Type: "headline", StartWord: 2, EndWord: 2}}}
	updated, conflict, err = service.UpdateMoment(tenantCtx, created.ID, stale, 1)
	if err != nil || updated != nil || conflict == nil {
		t.Fatalf("stale update: %+v, %+v, %v", updated, conflict, err)
	}
	if conflict.Version != 2 || conflict.Label != "Moment 1" || len(conflict.Spans) != 1 || conflict.Spans[0].Type != "quote" {
		t.Fatalf("conflict moment: %+v", conflict)
	}
	stored, err := service.ResolveMoment(tenantCtx, created.ID, nil, nil)
	if err != nil || stored.Version != 2 || stored.Label != "Moment 1" || len(stored.Spans) != 1 || stored.Spans[0].Type != "quote" {
		t.Fatalf("stored moment after the stale update: %+v, %v", stored, err)
	}
}

func TestUpdateMomentStaleVersionBeforeValidation(t *testing.T) {
	service, tenantCtx, id := setupTranscriptService(t)

	a, err := service.CreateMoment(tenantCtx, id, MomentInput{StartWord: 0, EndWord: 2})
	if err != nil {
		t.Fatal(err)
	}
	b, err := service.CreateMoment(tenantCtx, id, MomentInput{StartWord: 6, EndWord: 9})
	if err != nil {
		t.Fatal(err)
	}
	// A is updated once, and B's start moves down to word 4.
	if _, _, err := service.UpdateMoment(tenantCtx, a.ID, MomentInput{Label: "A", StartWord: 0, EndWord: 2}, 1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.UpdateMoment(tenantCtx, b.ID, MomentInput{StartWord: 4, EndWord: 9}, 1); err != nil {
		t.Fatal(err)
	}

	// A stale update of A whose stop now overlaps B is a conflict, not a 400.
	overlapping := MomentInput{StartWord: 0, EndWord: 5}
	updated, conflict, err := service.UpdateMoment(tenantCtx, a.ID, overlapping, 1)
	if err != nil || updated != nil || conflict == nil || conflict.Version != 2 || conflict.EndWord != 2 {
		t.Fatalf("stale overlapping update: %+v, %+v, %v", updated, conflict, err)
	}
	// With the current version the same input is refused for the overlap.
	if _, _, err := service.UpdateMoment(tenantCtx, a.ID, overlapping, 2); requestStatus(err) != 400 || !strings.Contains(err.Error(), "overlap") {
		t.Fatalf("expected the overlap to be refused, got %v", err)
	}
}

func TestUpdateMomentRejectsMissingVersion(t *testing.T) {
	service, tenantCtx, id := setupTranscriptService(t)

	created, err := service.CreateMoment(tenantCtx, id, MomentInput{StartWord: 0, EndWord: 2})
	if err != nil {
		t.Fatal(err)
	}
	for _, version := range []int{0, -1} {
		if _, _, err := service.UpdateMoment(tenantCtx, created.ID, MomentInput{Label: "X", StartWord: 0, EndWord: 2}, version); requestStatus(err) != 400 {
			t.Fatalf("version %d: expected a 400, got %v", version, err)
		}
	}
	stored, err := service.ResolveMoment(tenantCtx, created.ID, nil, nil)
	if err != nil || stored.Version != 1 || stored.Label != "Moment 1" {
		t.Fatalf("stored moment: %+v, %v", stored, err)
	}
	if _, _, err := service.UpdateMoment(tenantCtx, "nope", MomentInput{StartWord: 0, EndWord: 2}, 1); requestStatus(err) != 404 {
		t.Fatalf("expected a 404 for an unknown moment, got %v", err)
	}
}

func TestListResolvedCarriesVersion(t *testing.T) {
	service, tenantCtx, id := setupTranscriptService(t)

	created, err := service.CreateMoment(tenantCtx, id, MomentInput{StartWord: 0, EndWord: 2})
	if err != nil {
		t.Fatal(err)
	}
	versions := func() (int, int) {
		t.Helper()
		listed, err := service.ListResolved(tenantCtx, id, nil, nil)
		if err != nil || len(listed) != 1 {
			t.Fatalf("list: %+v, %v", listed, err)
		}
		one, err := service.ResolveMoment(tenantCtx, created.ID, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return listed[0].Version, one.Version
	}
	if listed, one := versions(); listed != 1 || one != 1 {
		t.Fatalf("new moment versions: %d, %d", listed, one)
	}
	if _, _, err := service.UpdateMoment(tenantCtx, created.ID, MomentInput{Label: "Renamed", StartWord: 0, EndWord: 2}, 1); err != nil {
		t.Fatal(err)
	}
	if listed, one := versions(); listed != 2 || one != 2 {
		t.Fatalf("versions after one update: %d, %d", listed, one)
	}
}

func TestReorderKeepsMomentVersions(t *testing.T) {
	service, tenantCtx, id := setupTranscriptService(t)

	first, err := service.CreateMoment(tenantCtx, id, MomentInput{StartWord: 0, EndWord: 1})
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.CreateMoment(tenantCtx, id, MomentInput{StartWord: 2, EndWord: 3})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.UpdateMoment(tenantCtx, second.ID, MomentInput{Label: "Second", StartWord: 2, EndWord: 3}, 1); err != nil {
		t.Fatal(err)
	}
	if err := service.ReorderMoments(tenantCtx, id, []string{second.ID, first.ID}); err != nil {
		t.Fatal(err)
	}
	listed, err := service.ListResolved(tenantCtx, id, nil, nil)
	if err != nil || len(listed) != 2 {
		t.Fatalf("list: %+v, %v", listed, err)
	}
	if listed[0].ID != second.ID || listed[0].Version != 2 || listed[1].ID != first.ID || listed[1].Version != 1 {
		t.Fatalf("versions after a reorder: %+v", listed)
	}
	// A moment reordered since it was read is still updated with its version.
	if _, conflict, err := service.UpdateMoment(tenantCtx, first.ID, MomentInput{Label: "First", StartWord: 0, EndWord: 1}, 1); err != nil || conflict != nil {
		t.Fatalf("update after a reorder: %+v, %v", conflict, err)
	}
}

func TestMomentsOrderAndDelete(t *testing.T) {
	service, tenantCtx, id := setupTranscriptService(t)

	var ids []string
	for _, bounds := range [][2]int{{0, 1}, {2, 3}, {4, 5}} {
		moment, err := service.CreateMoment(tenantCtx, id, MomentInput{StartWord: bounds[0], EndWord: bounds[1]})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, moment.ID)
	}

	for _, bad := range [][]string{{ids[0], ids[1]}, {ids[0], ids[1], ids[1]}, {ids[0], ids[1], "nope"}, {}} {
		if err := service.ReorderMoments(tenantCtx, id, bad); requestStatus(err) != 400 {
			t.Fatalf("order %v: expected a 400, got %v", bad, err)
		}
	}
	if err := service.ReorderMoments(tenantCtx, id, []string{ids[2], ids[0], ids[1]}); err != nil {
		t.Fatal(err)
	}
	listed, err := service.ListResolved(tenantCtx, id, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 3 || listed[0].ID != ids[2] || listed[1].ID != ids[0] || listed[2].ID != ids[1] || listed[2].Position != 3 {
		t.Fatalf("order after reorder: %+v", listed)
	}

	// A delete leaves a gap; the next moment goes after the highest position.
	if err := service.DeleteMoment(tenantCtx, ids[0]); err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteMoment(tenantCtx, ids[0]); requestStatus(err) != 404 {
		t.Fatalf("expected a 404 for a deleted moment, got %v", err)
	}
	next, err := service.CreateMoment(tenantCtx, id, MomentInput{StartWord: 0, EndWord: 1})
	if err != nil || next.Position != 4 || next.Label != "Moment 4" {
		t.Fatalf("moment after a delete: %+v, %v", next, err)
	}
}

func TestDeleteVideoResourceRemovesEditsAndMoments(t *testing.T) {
	resourceService, tenantCtx := setupTranscriptSchema(t)
	service := NewTranscriptService(tenantCtx.Logger)

	insertBunnyTestResource(t, tenantCtx, "video-1", "video-one", BunnyVideoCategory, map[string]any{"guid": "g1"})
	id := storeTestTranscript(t, tenantCtx, "video-1")
	if _, _, err := service.SaveEdits(tenantCtx, id, transcript.EditsData{WordOverrides: map[string]string{"0": "Hi"}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreateMoment(tenantCtx, id, MomentInput{StartWord: 0, EndWord: 4}); err != nil {
		t.Fatal(err)
	}

	if err := resourceService.Delete(tenantCtx, "video-1"); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"transcript_edits", "transcript_moments", "transcripts", "transcript_word_chunks"} {
		var count int
		if err := tenantCtx.Database.Conn.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatalf("%s still has %d rows after the video was deleted", table, count)
		}
	}
}
