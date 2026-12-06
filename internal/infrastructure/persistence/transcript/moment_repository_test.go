//go:build fts5

package transcript

import (
	"testing"

	entity "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/transcript"
)

// Update writes only while the row is still at the expected version: the
// second of two writers that read the same version changes nothing.
func TestMomentRepositoryUpdateIfVersion(t *testing.T) {
	transcripts, db := setupTranscriptRepo(t)
	repo := NewTranscriptMomentRepository(db, transcripts.logger)

	moment := &entity.Moment{TranscriptID: "t1", ResourceID: "r1", StartWord: 0, EndWord: 4}
	if err := repo.Create(testTenant, moment); err != nil {
		t.Fatal(err)
	}
	if moment.Version != 1 {
		t.Fatalf("a new moment is at version %d", moment.Version)
	}

	first := *moment
	first.Label = "First writer"
	saved, err := repo.Update(testTenant, &first, 1)
	if err != nil || !saved || first.Version != 2 {
		t.Fatalf("first update: saved %v, version %d, %v", saved, first.Version, err)
	}

	second := *moment
	second.Label = "Second writer"
	second.EndWord = 9
	saved, err = repo.Update(testTenant, &second, 1)
	if err != nil || saved {
		t.Fatalf("stale update: saved %v, %v", saved, err)
	}
	stored, err := repo.FindByID(testTenant, moment.ID)
	if err != nil || stored == nil {
		t.Fatalf("find: %+v, %v", stored, err)
	}
	if stored.Version != 2 || stored.Label != "First writer" || stored.EndWord != 4 {
		t.Fatalf("stored moment after the stale update: %+v", stored)
	}

	saved, err = repo.Update(testTenant, &second, 2)
	if err != nil || !saved {
		t.Fatalf("update with the current version: saved %v, %v", saved, err)
	}
	stored, err = repo.FindByID(testTenant, moment.ID)
	if err != nil || stored.Version != 3 || stored.Label != "Second writer" || stored.EndWord != 9 {
		t.Fatalf("stored moment: %+v, %v", stored, err)
	}
}
