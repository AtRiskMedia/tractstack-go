// Package handlers provides HTTP handlers for the presentation layer.
package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/transcript"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/performance"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// TranscriptEditsResponse is a transcript's corrections and their version. A
// transcript nobody has corrected is at version 0.
type TranscriptEditsResponse struct {
	Data    transcript.EditsData `json:"data"`
	Version int                  `json:"version"`
}

// TranscriptEditsRequest is the body of PUT /api/v1/transcripts/:id/edits.
type TranscriptEditsRequest struct {
	Data    transcript.EditsData `json:"data"`
	Version int                  `json:"version"`
}

// TranscriptMomentRequest is the body that creates or updates a moment.
type TranscriptMomentRequest struct {
	Label     string            `json:"label"`
	StartWord *int              `json:"startWord"`
	EndWord   *int              `json:"endWord"`
	Spans     []transcript.Span `json:"spans"`
}

// TranscriptMomentOrderRequest is the body of PUT /api/v1/transcripts/:id/moments/order.
type TranscriptMomentOrderRequest struct {
	IDs []string `json:"ids"`
}

// TranscriptResponse is a transcript's metadata, sentences, paragraphs and edits.
// Sentences and paragraphs are [[firstWord,lastWord,startMs,endMs], ...].
type TranscriptResponse struct {
	ID              string                  `json:"id"`
	ResourceID      string                  `json:"resourceId"`
	BunnyGUID       string                  `json:"bunnyGuid"`
	LanguageCode    string                  `json:"languageCode"`
	SpeechModel     string                  `json:"speechModel"`
	AudioDurationMs int64                   `json:"audioDurationMs"`
	WordCount       int                     `json:"wordCount"`
	ChunkSize       int                     `json:"chunkSize"`
	ChunkCount      int                     `json:"chunkCount"`
	Sentences       json.RawMessage         `json:"sentences"`
	Paragraphs      json.RawMessage         `json:"paragraphs"`
	Edits           TranscriptEditsResponse `json:"edits"`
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

	edits, err := h.transcriptService.GetEdits(tenantCtx, stored.ID)
	if err != nil {
		h.logger.System().Error("Failed to load transcript edits", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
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
		Edits:           TranscriptEditsResponse{Data: edits.Data, Version: edits.Version},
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

// respondTranscriptError answers a refused request with its own status and
// message, and anything else with a 500.
func (h *TranscriptHandlers) respondTranscriptError(c *gin.Context, action string, err error, tenantID string) {
	var requestErr *services.TranscriptRequestError
	if errors.As(err, &requestErr) {
		c.JSON(requestErr.Status, gin.H{"error": requestErr.Message})
		return
	}
	h.logger.System().Error(action, "error", err, "tenantId", tenantID)
	c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
}

// spanTypesQuery reads an optional comma-separated list of span types.
func spanTypesQuery(c *gin.Context, name string) []string {
	var spanTypes []string
	for _, spanType := range strings.Split(c.Query(name), ",") {
		if spanType = strings.TrimSpace(spanType); spanType != "" {
			spanTypes = append(spanTypes, spanType)
		}
	}
	return spanTypes
}

// HandlePutTranscriptEdits handles PUT /api/v1/transcripts/:id/edits. A stale
// version is answered 409 with the current edits, and nothing is written.
func (h *TranscriptHandlers) HandlePutTranscriptEdits(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	marker := h.perfTracker.StartOperation("put_transcript_edits", tenantCtx.TenantID)
	defer marker.Complete()

	var req TranscriptEditsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	if req.Version < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "version must be zero or more"})
		return
	}

	version, conflict, err := h.transcriptService.SaveEdits(tenantCtx, c.Param("id"), req.Data, req.Version)
	if err != nil {
		h.respondTranscriptError(c, "Failed to save transcript edits", err, tenantCtx.TenantID)
		return
	}
	if conflict != nil {
		c.JSON(http.StatusConflict, gin.H{
			"error": "version_conflict",
			"data":  TranscriptEditsResponse{Data: conflict.Data, Version: conflict.Version},
		})
		return
	}

	marker.SetSuccess(true)
	c.JSON(http.StatusOK, gin.H{"version": version})
}

// HandleGetTranscriptText handles
// GET /api/v1/transcripts/:id/text?format=plain|prompt&startWord=a&endWord=b:
// the corrected text of the whole transcript, or of a range of words.
func (h *TranscriptHandlers) HandleGetTranscriptText(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	marker := h.perfTracker.StartOperation("get_transcript_text", tenantCtx.TenantID)
	defer marker.Complete()

	startWord, endWord := -1, -1
	startQuery, endQuery := c.Query("startWord"), c.Query("endWord")
	if startQuery != "" || endQuery != "" {
		var startErr, endErr error
		startWord, startErr = strconv.Atoi(startQuery)
		endWord, endErr = strconv.Atoi(endQuery)
		if startErr != nil || endErr != nil || startWord < 0 || endWord < 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "startWord and endWord must be given together and be zero or more"})
			return
		}
	}

	text, err := h.transcriptService.CorrectedText(tenantCtx, c.Param("id"), c.DefaultQuery("format", services.TranscriptTextPlain), startWord, endWord)
	if err != nil {
		h.respondTranscriptError(c, "Failed to build transcript text", err, tenantCtx.TenantID)
		return
	}

	marker.SetSuccess(true)
	c.JSON(http.StatusOK, gin.H{"text": text})
}

// HandleListTranscriptMoments handles
// GET /api/v1/transcripts/:id/moments?allowedSpanTypes=a,b&requiredSpanTypes=c:
// every moment in position order, resolved.
func (h *TranscriptHandlers) HandleListTranscriptMoments(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	marker := h.perfTracker.StartOperation("list_transcript_moments", tenantCtx.TenantID)
	defer marker.Complete()

	moments, err := h.transcriptService.ListResolved(
		tenantCtx,
		c.Param("id"),
		spanTypesQuery(c, "allowedSpanTypes"),
		spanTypesQuery(c, "requiredSpanTypes"),
	)
	if err != nil {
		h.respondTranscriptError(c, "Failed to list moments", err, tenantCtx.TenantID)
		return
	}

	marker.SetSuccess(true)
	c.JSON(http.StatusOK, gin.H{"moments": moments})
}

// bindMomentInput reads a moment body. It answers 400 itself and returns false
// when the body can't be used.
func bindMomentInput(c *gin.Context) (services.MomentInput, bool) {
	var req TranscriptMomentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return services.MomentInput{}, false
	}
	if req.StartWord == nil || req.EndWord == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "startWord and endWord are required"})
		return services.MomentInput{}, false
	}
	return services.MomentInput{
		Label:     req.Label,
		StartWord: *req.StartWord,
		EndWord:   *req.EndWord,
		Spans:     req.Spans,
	}, true
}

// HandleCreateTranscriptMoment handles POST /api/v1/transcripts/:id/moments.
func (h *TranscriptHandlers) HandleCreateTranscriptMoment(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	marker := h.perfTracker.StartOperation("create_transcript_moment", tenantCtx.TenantID)
	defer marker.Complete()

	input, ok := bindMomentInput(c)
	if !ok {
		return
	}

	moment, err := h.transcriptService.CreateMoment(tenantCtx, c.Param("id"), input)
	if err != nil {
		h.respondTranscriptError(c, "Failed to create moment", err, tenantCtx.TenantID)
		return
	}

	marker.SetSuccess(true)
	c.JSON(http.StatusOK, moment)
}

// HandleReorderTranscriptMoments handles PUT /api/v1/transcripts/:id/moments/order.
func (h *TranscriptHandlers) HandleReorderTranscriptMoments(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	marker := h.perfTracker.StartOperation("reorder_transcript_moments", tenantCtx.TenantID)
	defer marker.Complete()

	var req TranscriptMomentOrderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}

	if err := h.transcriptService.ReorderMoments(tenantCtx, c.Param("id"), req.IDs); err != nil {
		h.respondTranscriptError(c, "Failed to reorder moments", err, tenantCtx.TenantID)
		return
	}

	marker.SetSuccess(true)
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// HandleUpdateTranscriptMoment handles PUT /api/v1/transcript-moments/:mid.
func (h *TranscriptHandlers) HandleUpdateTranscriptMoment(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	marker := h.perfTracker.StartOperation("update_transcript_moment", tenantCtx.TenantID)
	defer marker.Complete()

	input, ok := bindMomentInput(c)
	if !ok {
		return
	}

	moment, err := h.transcriptService.UpdateMoment(tenantCtx, c.Param("mid"), input)
	if err != nil {
		h.respondTranscriptError(c, "Failed to update moment", err, tenantCtx.TenantID)
		return
	}

	marker.SetSuccess(true)
	c.JSON(http.StatusOK, moment)
}

// HandleDeleteTranscriptMoment handles DELETE /api/v1/transcript-moments/:mid.
func (h *TranscriptHandlers) HandleDeleteTranscriptMoment(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	marker := h.perfTracker.StartOperation("delete_transcript_moment", tenantCtx.TenantID)
	defer marker.Complete()

	if err := h.transcriptService.DeleteMoment(tenantCtx, c.Param("mid")); err != nil {
		h.respondTranscriptError(c, "Failed to delete moment", err, tenantCtx.TenantID)
		return
	}

	marker.SetSuccess(true)
	c.JSON(http.StatusOK, gin.H{"success": true})
}
