//go:build fts5

package transcript

import (
	"database/sql"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	entity "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/transcript"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	_ "github.com/mattn/go-sqlite3"
)

const testTenant = "test-tenant"

// setupTranscriptRepo builds the whole tenant schema on a temporary SQLite database,
// which also proves the new DDL statements run on SQLite.
func setupTranscriptRepo(t *testing.T) (*SQLTranscriptRepository, *sql.DB) {
	t.Helper()

	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	// One connection, so every query sees the same in-memory database.
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	if err := database.NewTableCreator().CreateSchema(t.Context(), db); err != nil {
		t.Fatalf("schema creation failed: %v", err)
	}
	// Running it again must be harmless: every statement is IF NOT EXISTS.
	if err := database.NewTableCreator().CreateSchema(t.Context(), db); err != nil {
		t.Fatalf("second schema creation failed: %v", err)
	}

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
	return NewTranscriptRepository(db, logger), db
}

func testTranscript(resourceID string) (*entity.Transcript, []entity.WordChunk) {
	return &entity.Transcript{
		ResourceID:      resourceID,
		BunnyGUID:       "11111111-2222-3333-4444-555555555555",
		AAITranscriptID: "aai-1",
		LanguageCode:    "en_us",
		SpeechModel:     "universal-2",
		AudioDurationMs: 7200000,
		WordCount:       3,
		ChunkSize:       2,
		SentencesJSON:   json.RawMessage(`[[0,2,100,900]]`),
		ParagraphsJSON:  json.RawMessage(`[[0,2,100,900]]`),
	}, []entity.WordChunk{
		{ChunkIndex: 0, FirstWord: 0, WordsJSON: json.RawMessage(`[["Hello",100,300,0.99],["there",300,600,0.98]]`)},
		{ChunkIndex: 1, FirstWord: 2, WordsJSON: json.RawMessage(`[["world",600,900,0.97]]`)},
	}
}

func chunkRows(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.Query(`SELECT transcript_id || '|' || chunk_index || '|' || first_word || '|' || words_json FROM transcript_word_chunks ORDER BY transcript_id, chunk_index`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var row string
		if err := rows.Scan(&row); err != nil {
			t.Fatal(err)
		}
		out = append(out, row)
	}
	return out
}

// Replaying "fetching" stores the same transcript twice: one row, the same id, and
// identical chunks.
func TestStoreReplayKeepsIDAndChunks(t *testing.T) {
	repo, db := setupTranscriptRepo(t)

	first, chunks := testTranscript("resource-1")
	firstID, err := repo.Store(testTenant, first, chunks)
	if err != nil {
		t.Fatal(err)
	}
	firstChunks := chunkRows(t, db)

	second, chunksAgain := testTranscript("resource-1")
	secondID, err := repo.Store(testTenant, second, chunksAgain)
	if err != nil {
		t.Fatal(err)
	}

	if firstID == "" || firstID != secondID {
		t.Fatalf("transcript id changed on replay: %q then %q", firstID, secondID)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM transcripts`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("expected one transcripts row, got %d", count)
	}

	secondChunks := chunkRows(t, db)
	if len(secondChunks) != 2 || len(firstChunks) != len(secondChunks) {
		t.Fatalf("expected 2 chunks before and after, got %d and %d", len(firstChunks), len(secondChunks))
	}
	for i := range firstChunks {
		if firstChunks[i] != secondChunks[i] {
			t.Fatalf("chunk %d changed on replay:\n%s\n%s", i, firstChunks[i], secondChunks[i])
		}
	}
}

// A replay with fewer chunks leaves no stale chunk behind.
func TestStoreReplacesChunks(t *testing.T) {
	repo, db := setupTranscriptRepo(t)

	first, chunks := testTranscript("resource-1")
	id, err := repo.Store(testTenant, first, chunks)
	if err != nil {
		t.Fatal(err)
	}

	shorter, _ := testTranscript("resource-1")
	shorter.WordCount = 1
	if _, err := repo.Store(testTenant, shorter, chunks[:1]); err != nil {
		t.Fatal(err)
	}

	if rows := chunkRows(t, db); len(rows) != 1 {
		t.Fatalf("expected 1 chunk after the shorter replay, got %d", len(rows))
	}
	stored, err := repo.FindByID(testTenant, id)
	if err != nil || stored == nil {
		t.Fatalf("FindByID failed: %v", err)
	}
	if stored.WordCount != 1 {
		t.Fatalf("expected the row to be updated, word count is %d", stored.WordCount)
	}
}

func TestFindAndPageChunks(t *testing.T) {
	repo, _ := setupTranscriptRepo(t)

	source, chunks := testTranscript("resource-1")
	id, err := repo.Store(testTenant, source, chunks)
	if err != nil {
		t.Fatal(err)
	}

	stored, err := repo.FindByResourceID(testTenant, "resource-1")
	if err != nil || stored == nil {
		t.Fatalf("FindByResourceID failed: %v", err)
	}
	if stored.ID != id || stored.LanguageCode != "en_us" || stored.AudioDurationMs != 7200000 || stored.ChunkCount() != 2 {
		t.Fatalf("unexpected transcript row: %+v", stored)
	}
	if string(stored.SentencesJSON) != `[[0,2,100,900]]` {
		t.Fatalf("unexpected sentences: %s", stored.SentencesJSON)
	}

	page, err := repo.FindChunks(testTenant, id, 1, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 1 || page[0].ChunkIndex != 1 || page[0].FirstWord != 2 {
		t.Fatalf("unexpected chunk page: %+v", page)
	}

	if missing, err := repo.FindByID(testTenant, "no-such-id"); err != nil || missing != nil {
		t.Fatalf("expected nil for an unknown id, got %+v (%v)", missing, err)
	}
}

// Deleting a video's transcript frees its unique key, so the video can be transcribed again.
func TestDeleteByResourceID(t *testing.T) {
	repo, db := setupTranscriptRepo(t)

	source, chunks := testTranscript("resource-1")
	firstID, err := repo.Store(testTenant, source, chunks)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteByResourceID(testTenant, "resource-1"); err != nil {
		t.Fatal(err)
	}
	if rows := chunkRows(t, db); len(rows) != 0 {
		t.Fatalf("expected no chunks after delete, got %d", len(rows))
	}

	again, chunksAgain := testTranscript("resource-1")
	secondID, err := repo.Store(testTenant, again, chunksAgain)
	if err != nil {
		t.Fatalf("storing again after delete failed: %v", err)
	}
	if secondID == firstID {
		t.Fatal("expected a new transcript id after delete")
	}
}
