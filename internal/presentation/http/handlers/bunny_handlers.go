// Package handlers provides HTTP handlers for the presentation layer.
package handlers

import (
	"crypto/hmac"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// BunnyImportRequest names the Bunny video to import as a bunny-video resource.
type BunnyImportRequest struct {
	GUID string `json:"guid"`
}

// BunnyApplyRecommendedRequest carries StoryKeep's PUBLIC_GO_BACKEND.
type BunnyApplyRecommendedRequest struct {
	GoBackend string `json:"goBackend"`
}

// BunnyUploadRequest starts an upload: the title of the new video, whether to transcribe
// it once Bunny finishes encoding, and StoryKeep's PUBLIC_GO_BACKEND for the webhook.
type BunnyUploadRequest struct {
	Title          string `json:"title"`
	AutoTranscribe bool   `json:"autoTranscribe"`
	WebhookBase    string `json:"webhookBase"`
}

// BunnyTranscribeRequest carries StoryKeep's PUBLIC_GO_BACKEND for the webhook.
type BunnyTranscribeRequest struct {
	WebhookBase string `json:"webhookBase"`
}

// aaiWebhookPayload is the body of an AssemblyAI webhook.
type aaiWebhookPayload struct {
	TranscriptID string `json:"transcript_id"`
	Status       string `json:"status"`
}

// BunnyHandlers provides endpoints for the Bunny Stream integration.
type BunnyHandlers struct {
	bunnyService    *services.BunnyService
	pipelineService *services.VideoPipelineService
	logger          *logging.ChanneledLogger
}

// NewBunnyHandlers creates a new instance of BunnyHandlers.
func NewBunnyHandlers(
	bunnyService *services.BunnyService,
	pipelineService *services.VideoPipelineService,
	logger *logging.ChanneledLogger,
) *BunnyHandlers {
	return &BunnyHandlers{
		bunnyService:    bunnyService,
		pipelineService: pipelineService,
		logger:          logger,
	}
}

// respondPipelineError answers a failed pipeline request: a refused request with its own
// status and message, anything else as a failed call to a vendor or the database.
func (h *BunnyHandlers) respondPipelineError(c *gin.Context, err error, fallbackStatus int) {
	var requestErr *services.PipelineRequestError
	if errors.As(err, &requestErr) {
		c.JSON(requestErr.Status, gin.H{"error": requestErr.Message})
		return
	}
	c.JSON(fallbackStatus, gin.H{"error": err.Error()})
}

// HandleGetLibraries handles GET /api/v1/bunny/libraries (admin).
// It returns only the id and name of each library, never the keys Bunny sends.
func (h *BunnyHandlers) HandleGetLibraries(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	if tenantCtx.Config.BunnyAPIKey == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bunny account API key is not configured"})
		return
	}

	libraries, err := h.bunnyService.ListLibraries(tenantCtx)
	if err != nil {
		h.logger.System().Error("Failed to list Bunny libraries", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"libraries": libraries})
}

// HandleGetLibraryStatus handles GET /api/v1/bunny/library/status (admin).
func (h *BunnyHandlers) HandleGetLibraryStatus(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	if tenantCtx.Config.BunnyAPIKey == "" || tenantCtx.Config.BunnyLibraryID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No Bunny library is selected"})
		return
	}

	status, err := h.bunnyService.LibraryStatus(tenantCtx)
	if err != nil {
		h.logger.System().Error("Failed to read Bunny library status", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, status)
}

// HandleApplyRecommended handles POST /api/v1/bunny/library/apply-recommended (admin).
func (h *BunnyHandlers) HandleApplyRecommended(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	var req BunnyApplyRecommendedRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}

	if tenantCtx.Config.BunnyAPIKey == "" || tenantCtx.Config.BunnyLibraryID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No Bunny library is selected"})
		return
	}

	result, err := h.bunnyService.ApplyRecommendedSettings(tenantCtx, req.GoBackend)
	if err != nil {
		h.logger.System().Error("Failed to apply recommended Bunny settings", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, result)
}

// HandleGetVideos handles GET /api/v1/bunny/videos?q&page: a search of the tenant's
// Bunny library, mirroring the Shopify product search.
func (h *BunnyHandlers) HandleGetVideos(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()

	queryStr := c.Query("q")
	page := 1
	if pVal := c.Query("page"); pVal != "" {
		parsed, err := strconv.Atoi(pVal)
		if err != nil || parsed < 1 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "page must be a positive number"})
			return
		}
		page = parsed
	}

	h.logger.System().Debug("Handling Bunny get videos request", "tenantId", tenantCtx.TenantID, "query", queryStr, "page", page)

	result, err := h.bunnyService.SearchVideos(tenantCtx, queryStr, page)
	if err != nil {
		h.logger.System().Error("Failed to fetch Bunny videos", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, result)

	h.logger.System().Info("Bunny videos fetched successfully", "duration", time.Since(start))
}

// HandleImport handles POST /api/v1/bunny/import {guid}: it fetches the video from
// Bunny, upserts its bunny-video resource and returns the resource.
func (h *BunnyHandlers) HandleImport(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()

	var req BunnyImportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}
	guid := strings.TrimSpace(req.GUID)
	if guid == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "guid is required"})
		return
	}

	resource, err := h.bunnyService.ImportVideo(tenantCtx, guid)
	if err != nil {
		h.logger.System().Error("Failed to import Bunny video", "error", err, "tenantId", tenantCtx.TenantID, "guid", guid)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	h.logger.System().Info("Bunny video imported", "tenantId", tenantCtx.TenantID, "guid", guid, "resourceId", resource.ID, "duration", time.Since(start))
	c.JSON(http.StatusOK, resource)
}

// HandleCreateUpload handles POST /api/v1/bunny/uploads {title, autoTranscribe, webhookBase}:
// it creates the Bunny video, its bunny-video resource and its pipeline job, and returns
// what the browser needs to upload the file straight to Bunny over TUS.
func (h *BunnyHandlers) HandleCreateUpload(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()

	var req BunnyUploadRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}

	ticket, err := h.pipelineService.StartUpload(tenantCtx, req.Title, req.AutoTranscribe, req.WebhookBase)
	if err != nil {
		h.logger.System().Warn("Failed to start Bunny upload", "error", err, "tenantId", tenantCtx.TenantID)
		h.respondPipelineError(c, err, http.StatusBadGateway)
		return
	}

	h.logger.System().Info("Bunny upload created", "tenantId", tenantCtx.TenantID, "resourceId", ticket.ResourceID, "guid", ticket.GUID, "duration", time.Since(start))
	c.JSON(http.StatusOK, ticket)
}

// HandleCancelUpload handles DELETE /api/v1/bunny/uploads/:resourceId: it cleans up an
// upload that did not finish (the empty Bunny video, the resource and the job).
func (h *BunnyHandlers) HandleCancelUpload(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	resourceID := strings.TrimSpace(c.Param("resourceId"))
	if resourceID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "resourceId is required"})
		return
	}

	if err := h.pipelineService.CancelUpload(tenantCtx, resourceID); err != nil {
		h.logger.System().Warn("Failed to cancel Bunny upload", "error", err, "tenantId", tenantCtx.TenantID, "resourceId", resourceID)
		h.respondPipelineError(c, err, http.StatusBadGateway)
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "upload cancelled", "resourceId": resourceID})
}

// HandleTranscribe handles POST /api/v1/bunny/videos/:resourceId/transcribe {webhookBase}:
// the Transcribe action. It only changes the video's pipeline job; the worker does the work.
func (h *BunnyHandlers) HandleTranscribe(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	resourceID := strings.TrimSpace(c.Param("resourceId"))
	if resourceID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "resourceId is required"})
		return
	}

	var req BunnyTranscribeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}

	if err := h.pipelineService.RequestTranscribe(tenantCtx, resourceID, req.WebhookBase); err != nil {
		h.logger.System().Warn("Transcribe request refused", "error", err, "tenantId", tenantCtx.TenantID, "resourceId", resourceID)
		h.respondPipelineError(c, err, http.StatusBadGateway)
		return
	}

	h.logger.System().Info("Transcribe requested", "tenantId", tenantCtx.TenantID, "resourceId", resourceID)
	c.JSON(http.StatusOK, gin.H{"message": "transcription requested", "resourceId": resourceID})
}

// BunnyRecoverTranscriptRequest is the body of POST /api/v1/bunny/transcripts/recover.
type BunnyRecoverTranscriptRequest struct {
	AAITranscriptID string `json:"aaiTranscriptId"`
	GUID            string `json:"guid"`
}

// HandleGetRecoverableTranscripts handles GET /api/v1/bunny/transcripts/recoverable: the
// transcripts AssemblyAI holds for the site's key, each with the Bunny videos it matches.
// It sends nothing for transcription and changes nothing.
func (h *BunnyHandlers) HandleGetRecoverableTranscripts(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	transcripts, err := h.pipelineService.RecoverableTranscripts(tenantCtx)
	if err != nil {
		h.logger.System().Warn("Recoverable transcripts could not be listed", "error", err, "tenantId", tenantCtx.TenantID)
		h.respondPipelineError(c, err, http.StatusBadGateway)
		return
	}
	c.JSON(http.StatusOK, gin.H{"transcripts": transcripts})
}

// HandleRecoverTranscript handles POST /api/v1/bunny/transcripts/recover
// {aaiTranscriptId, guid}: it gives the video the transcript AssemblyAI already holds for
// it, importing the video when it is not yet. Nothing is submitted to AssemblyAI.
func (h *BunnyHandlers) HandleRecoverTranscript(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	var req BunnyRecoverTranscriptRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}

	resourceID, err := h.pipelineService.RecoverTranscript(tenantCtx, req.AAITranscriptID, req.GUID)
	if err != nil {
		h.logger.System().Warn("Transcript recovery refused", "error", err, "tenantId", tenantCtx.TenantID, "guid", req.GUID)
		h.respondPipelineError(c, err, http.StatusBadGateway)
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "transcript recovery started", "resourceId": resourceID})
}

// HandleBunnyWebhook handles POST /api/v1/hooks/bunny?tenantId=…, called by Bunny Stream.
// It verifies the request, records the event and wakes the video's job, then answers at
// once: Bunny is never called from here.
func (h *BunnyHandlers) HandleBunnyWebhook(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	// The signature covers the raw body: read it before anything parses it.
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		h.logger.System().Error("Failed to read webhook body", "error", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to read request body"})
		return
	}

	if !h.bunnyService.VerifyWebhook(
		tenantCtx,
		body,
		c.GetHeader("X-BunnyStream-Signature-Version"),
		c.GetHeader("X-BunnyStream-Signature-Algorithm"),
		c.GetHeader("X-BunnyStream-Signature"),
	) {
		h.logger.System().Warn("Invalid Bunny webhook signature", "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid signature"})
		return
	}

	var event services.BunnyWebhookEvent
	if err := json.Unmarshal(body, &event); err != nil {
		h.logger.System().Error("Failed to parse Bunny webhook", "error", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid webhook payload"})
		return
	}

	if strconv.FormatInt(event.VideoLibraryID, 10) != tenantCtx.Config.BunnyLibraryID {
		h.logger.System().Warn("Bunny webhook for a different library", "tenantId", tenantCtx.TenantID, "libraryId", event.VideoLibraryID)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "library mismatch"})
		return
	}

	isNew, err := h.pipelineService.RecordBunnyEvent(tenantCtx, &event)
	if err != nil {
		// A 5xx makes Bunny deliver the event again.
		h.logger.System().Error("Failed to record Bunny webhook", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to record event"})
		return
	}
	if !isNew {
		h.logger.System().Debug("Bunny webhook redelivery ignored", "tenantId", tenantCtx.TenantID, "eventId", event.EventID)
	}

	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// HandleAAIWebhook handles POST /api/v1/hooks/aai?tenantId=…, called by AssemblyAI when
// a transcript finishes. It checks the tenant's secret, wakes the job and answers at
// once (AssemblyAI allows 10 s): AssemblyAI is never called from here.
func (h *BunnyHandlers) HandleAAIWebhook(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		h.logger.System().Error("Failed to read webhook body", "error", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to read request body"})
		return
	}

	// Every request is refused while the tenant has no secret.
	secret := tenantCtx.Config.AAIWebhookSecret
	token := c.GetHeader(services.AAIWebhookTokenHeader)
	if secret == "" || token == "" || !hmac.Equal([]byte(token), []byte(secret)) {
		h.logger.System().Warn("Invalid AssemblyAI webhook token", "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid token"})
		return
	}

	var payload aaiWebhookPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		h.logger.System().Error("Failed to parse AssemblyAI webhook", "error", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid webhook payload"})
		return
	}

	// No matching job also answers 200: there is nothing for AssemblyAI to retry.
	if _, err := h.pipelineService.WakeByAAITranscriptID(tenantCtx, payload.TranscriptID); err != nil {
		h.logger.System().Error("Failed to wake job from AssemblyAI webhook", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to record event"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}
