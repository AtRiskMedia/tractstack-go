// Package handlers provides HTTP handlers for the presentation layer.
package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/performance"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// TranscriptResponse is a transcript's metadata, sentences and paragraphs. Sentences and
// paragraphs are [[firstWord,lastWord,startMs,endMs], ...].
type TranscriptResponse struct {
	ID              string          `json:"id"`
	ResourceID      string          `json:"resourceId"`
	BunnyGUID       string          `json:"bunnyGuid"`
	LanguageCode    string          `json:"languageCode"`
	SpeechModel     string          `json:"speechModel"`
	AudioDurationMs int64           `json:"audioDurationMs"`
	WordCount       int             `json:"wordCount"`
	ChunkSize       int             `json:"chunkSize"`
	ChunkCount      int             `json:"chunkCount"`
	Sentences       json.RawMessage `json:"sentences"`
	Paragraphs      json.RawMessage `json:"paragraphs"`
}

// TranscriptWordChunkResponse is one chunk of words, in the compact array form
// [[text,startMs,endMs,confidence], ...]. A word's global index is firstWord + its offset.
type TranscriptWordChunkResponse struct {
	ChunkIndex int             `json:"chunkIndex"`
	FirstWord  int             `json:"firstWord"`
	Words      json.RawMessage `json:"words"`
}

// TranscriptHandlers provides endpoints for stored video transcripts.
type TranscriptHandlers struct {
	transcriptService *services.TranscriptService
	logger            *logging.ChanneledLogger
	perfTracker       *performance.Tracker
}

// NewTranscriptHandlers creates a new instance of TranscriptHandlers.
func NewTranscriptHandlers(
	transcriptService *services.TranscriptService,
	logger *logging.ChanneledLogger,
	perfTracker *performance.Tracker,
) *TranscriptHandlers {
	return &TranscriptHandlers{
		transcriptService: transcriptService,
		logger:            logger,
		perfTracker:       perfTracker,
	}
}

// HandleGetTranscript handles GET /api/v1/transcripts/:id.
func (h *TranscriptHandlers) HandleGetTranscript(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	marker := h.perfTracker.StartOperation("get_transcript", tenantCtx.TenantID)
	defer marker.Complete()

	stored, err := h.transcriptService.GetTranscript(tenantCtx, c.Param("id"))
	if err != nil {
		h.logger.System().Error("Failed to load transcript", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if stored == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "transcript not found"})
		return
	}

	marker.SetSuccess(true)
	c.JSON(http.StatusOK, TranscriptResponse{
		ID:              stored.ID,
		ResourceID:      stored.ResourceID,
		BunnyGUID:       stored.BunnyGUID,
		LanguageCode:    stored.LanguageCode,
		SpeechModel:     stored.SpeechModel,
		AudioDurationMs: stored.AudioDurationMs,
		WordCount:       stored.WordCount,
		ChunkSize:       stored.ChunkSize,
		ChunkCount:      stored.ChunkCount(),
		Sentences:       stored.SentencesJSON,
		Paragraphs:      stored.ParagraphsJSON,
	})
}

// HandleGetTranscriptWords handles GET /api/v1/transcripts/:id/words?fromChunk=a&toChunk=b:
// chunks a to b inclusive, at most services.TranscriptMaxChunksPerRead per call. An
// index past the last chunk returns no entry.
func (h *TranscriptHandlers) HandleGetTranscriptWords(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	marker := h.perfTracker.StartOperation("get_transcript_words", tenantCtx.TenantID)
	defer marker.Complete()

	fromChunk, fromErr := strconv.Atoi(c.Query("fromChunk"))
	toChunk, toErr := strconv.Atoi(c.Query("toChunk"))
	if fromErr != nil || toErr != nil || fromChunk < 0 || toChunk < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "fromChunk and toChunk are required and must be zero or more"})
		return
	}
	if fromChunk > toChunk {
		c.JSON(http.StatusBadRequest, gin.H{"error": "fromChunk must not be greater than toChunk"})
		return
	}
	if toChunk-fromChunk+1 > services.TranscriptMaxChunksPerRead {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("at most %d chunks can be read per call", services.TranscriptMaxChunksPerRead)})
		return
	}

	transcriptID := c.Param("id")
	stored, err := h.transcriptService.GetTranscript(tenantCtx, transcriptID)
	if err != nil {
		h.logger.System().Error("Failed to load transcript", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if stored == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "transcript not found"})
		return
	}

	chunks, err := h.transcriptService.GetWordChunks(tenantCtx, transcriptID, fromChunk, toChunk)
	if err != nil {
		h.logger.System().Error("Failed to load transcript words", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	response := make([]TranscriptWordChunkResponse, 0, len(chunks))
	for _, chunk := range chunks {
		response = append(response, TranscriptWordChunkResponse{
			ChunkIndex: chunk.ChunkIndex,
			FirstWord:  chunk.FirstWord,
			Words:      chunk.WordsJSON,
		})
	}

	marker.SetSuccess(true)
	c.JSON(http.StatusOK, gin.H{"chunks": response})
}
