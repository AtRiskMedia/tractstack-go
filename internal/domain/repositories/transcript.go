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
