//go:build fts5

package transcript

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	entity "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/transcript"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry/tursotest"
)

func tursoDB(t *testing.T) (*sql.DB, *tursotest.Server) {
	t.Helper()
	local, err := sql.Open("sqlite3", database.SQLiteDSN(filepath.Join(t.TempDir(), "tractstack.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = local.Close() })
	if err := database.NewTableCreator().CreateSchema(t.Context(), local); err != nil {
		t.Fatal(err)
	}
	srv := tursotest.NewOver(t, local)
	connector, err := tursoretry.NewConnector(srv.URL, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	db := sql.OpenDB(connector)
	t.Cleanup(func() { _ = db.Close() })
	return db, srv
}

// A 3-hour video is about 15 chunks of 80 KB: two inserts, not 15, and every chunk is
// stored as it was given.
func TestStoreTakesAFewRequests(t *testing.T) {
	logger, _ := setupTranscriptRepo(t)
	db, srv := tursoDB(t)
	repo := NewTranscriptRepository(db, logger.logger)
	var chunks []entity.WordChunk
	for i := range 15 {
		chunks = append(chunks, entity.WordChunk{ChunkIndex: i, FirstWord: i * 2000, WordsJSON: []byte(fmt.Sprintf(`["%d%s"]`, i, strings.Repeat("w", 80<<10)))})
	}
	id, err := repo.Store(testTenant, &entity.Transcript{ResourceID: "r", BunnyGUID: "g", SentencesJSON: []byte("[]"), ParagraphsJSON: []byte("[]")}, chunks)
	if err != nil {
		t.Fatal(err)
	}
	// BEGIN, find, upsert, DELETE, two INSERTs, COMMIT
	if n := len(srv.Seen()); n != 7 {
		t.Errorf("%d requests, want 7", n)
	}
	stored, err := repo.FindChunks(testTenant, id, 0, 14)
	if err != nil || len(stored) != 15 {
		t.Fatalf("%d chunks, %v", len(stored), err)
	}
	for i, chunk := range stored {
		if chunk.FirstWord != chunks[i].FirstWord || string(chunk.WordsJSON) != string(chunks[i].WordsJSON) {
			t.Errorf("chunk %d differs", i)
		}
	}
}

// A reorder is one request and touches only the moments listed.
func TestReorderIsOneRequest(t *testing.T) {
	logger, _ := setupTranscriptRepo(t)
	db, srv := tursoDB(t)
	repo := NewTranscriptMomentRepository(db, logger.logger)
	ids := map[string][]string{}
	for _, transcriptID := range []string{"t1", "t1", "t1", "t2", "t2"} {
		moment := &entity.Moment{TranscriptID: transcriptID, ResourceID: "r", EndWord: 4}
		if err := repo.Create(testTenant, moment); err != nil {
			t.Fatal(err)
		}
		ids[transcriptID] = append(ids[transcriptID], moment.ID)
	}
	order := func(transcriptID string) []string {
		rows, err := db.Query(`SELECT id, position FROM transcript_moments WHERE transcript_id = ? ORDER BY position`, transcriptID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var found []string
		for rows.Next() {
			var id string
			var position int
			if err := rows.Scan(&id, &position); err != nil {
				t.Fatal(err)
			}
			if found = append(found, id); position != len(found) {
				t.Errorf("%s: moment %d of %s has position %d", transcriptID, len(found), id, position)
			}
		}
		return found
	}

	want := []string{ids["t1"][2], ids["t1"][0], ids["t1"][1]}
	srv.Forget()
	// A moment of another transcript in the list is left alone.
	if err := repo.Reorder(testTenant, "t1", append(slices.Clone(want), ids["t2"][0])); err != nil {
		t.Fatal(err)
	}
	if n := len(srv.Seen()); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
	if got := order("t1"); !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
	if got := order("t2"); !slices.Equal(got, ids["t2"]) {
		t.Errorf("the other transcript's order = %v, want %v", got, ids["t2"])
	}
	if err := repo.Reorder(testTenant, "t1", nil); err != nil {
		t.Errorf("an empty list: %v", err)
	}
}
