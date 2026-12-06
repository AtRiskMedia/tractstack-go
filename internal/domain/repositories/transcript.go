// Package repositories defines repository interfaces for domain entities.
package repositories

import (
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/transcript"
)

// TranscriptRepository defines persistence operations for stored transcripts.
type TranscriptRepository interface {
	// Store upserts the transcript of a resource and replaces its word chunks in one
	// transaction. A resource has one transcript: when one already exists its id is
	// kept, so storing the same transcript twice leaves identical rows. It returns the id.
	Store(tenantID string, t *transcript.Transcript, chunks []transcript.WordChunk) (string, error)
	FindByID(tenantID, id string) (*transcript.Transcript, error)
	FindByResourceID(tenantID, resourceID string) (*transcript.Transcript, error)
	// FindChunks returns the chunks fromChunk..toChunk (inclusive) in order. Callers
	// page: never ask for all of a long transcript's chunks at once.
	FindChunks(tenantID, transcriptID string, fromChunk, toChunk int) ([]transcript.WordChunk, error)
	DeleteByResourceID(tenantID, resourceID string) error
}

// TranscriptEditsRepository defines persistence operations for the corrections
// of a transcript. A transcript has at most one edits row.
type TranscriptEditsRepository interface {
	// Find returns the edits row of a transcript, or nil when it has none.
	Find(tenantID, transcriptID string) (*transcript.Edits, error)
	// Insert creates the row at version 1. It returns false when the transcript
	// already has a row.
	Insert(tenantID, transcriptID string, data transcript.EditsData) (bool, error)
	// Update replaces the data and raises the version by one, only while the
	// row is still at the given version. It returns false when it is not.
	Update(tenantID, transcriptID string, data transcript.EditsData, version int) (bool, error)
	DeleteByResourceID(tenantID, resourceID string) error
}

// TranscriptMomentRepository defines persistence operations for the moments of
// a transcript.
type TranscriptMomentRepository interface {
	// Create stores a new moment at the end of its transcript's order and sets
	// its ID and Position. An empty label becomes "Moment <position>".
	Create(tenantID string, moment *transcript.Moment) error
	// Update rewrites a moment's label, bounds, times and spans and raises its
	// version by one, only while the row is still at expectedVersion. It
	// returns false when it is not, and then nothing is written.
	Update(tenantID string, moment *transcript.Moment, expectedVersion int) (bool, error)
	FindByID(tenantID, id string) (*transcript.Moment, error)
	// ListByTranscriptID returns a transcript's moments in position order.
	ListByTranscriptID(tenantID, transcriptID string) ([]transcript.Moment, error)
	// Reorder gives the listed moments the positions 1..n, in one transaction.
	Reorder(tenantID, transcriptID string, ids []string) error
	Delete(tenantID, id string) error
	DeleteByResourceID(tenantID, resourceID string) error
}
