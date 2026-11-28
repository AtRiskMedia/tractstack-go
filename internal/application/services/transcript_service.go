// Package services provides application-level services that orchestrate
// business logic and coordinate between repositories and domain entities.
package services

import (
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/transcript"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// TranscriptMaxChunksPerRead is the most word chunks one read returns, so no database
// response comes near the libSQL response-size caps.
const TranscriptMaxChunksPerRead = 10

// TranscriptService reads stored video transcripts.
type TranscriptService struct {
	logger *logging.ChanneledLogger
}

// NewTranscriptService creates a new transcript service instance.
func NewTranscriptService(logger *logging.ChanneledLogger) *TranscriptService {
	return &TranscriptService{
		logger: logger,
	}
}

// GetTranscript returns a transcript's row (no words), or nil when the id is unknown.
func (s *TranscriptService) GetTranscript(tenantCtx *tenant.Context, id string) (*transcript.Transcript, error) {
	return tenantCtx.TranscriptRepo().FindByID(tenantCtx.TenantID, id)
}

// GetWordChunks returns the word chunks fromChunk..toChunk (inclusive) of a transcript.
// The caller validates the span against TranscriptMaxChunksPerRead.
func (s *TranscriptService) GetWordChunks(tenantCtx *tenant.Context, transcriptID string, fromChunk, toChunk int) ([]transcript.WordChunk, error) {
	return tenantCtx.TranscriptRepo().FindChunks(tenantCtx.TenantID, transcriptID, fromChunk, toChunk)
}
