// Package handlers provides HTTP handlers for the presentation layer.
package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/performance"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// YouTubeImportRequest names the videos to import as youtube-video resources. Group is
// set only on resources the import creates.
type YouTubeImportRequest struct {
	VideoIDs []string `json:"videoIds"`
	Group    string   `json:"group"`
}

// YouTubeHandlers provides endpoints for the YouTube integration.
type YouTubeHandlers struct {
	youtubeService *services.YouTubeService
	logger         *logging.ChanneledLogger
	perfTracker    *performance.Tracker
}

// NewYouTubeHandlers creates a new instance of YouTubeHandlers.
func NewYouTubeHandlers(
	youtubeService *services.YouTubeService,
	logger *logging.ChanneledLogger,
	perfTracker *performance.Tracker,
) *YouTubeHandlers {
	return &YouTubeHandlers{
		youtubeService: youtubeService,
		logger:         logger,
		perfTracker:    perfTracker,
	}
}

var youtubeLookupFilters = map[string]bool{
	"all": true, "long": true, "short": true, "live": true, "upcoming": true, "unlisted": true,
}

// tenantWithYouTube returns the tenant context of a request once YouTube is active for
// the tenant; otherwise it has already answered.
func (h *YouTubeHandlers) tenantWithYouTube(c *gin.Context) (*tenant.Context, bool) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return nil, false
	}
	if !computeHasYouTube(tenantCtx.Config) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "YouTube is not connected. Connect it in Advanced, under API Integrations."})
		return nil, false
	}
	return tenantCtx, true
}

// respondYouTubeError answers a failed YouTube request: a refused request with 400 or
// 404, a revoked grant with 409, anything else as a failed call to YouTube.
func (h *YouTubeHandlers) respondYouTubeError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, services.ErrYouTubeInvalidVideoRef), errors.Is(err, services.ErrYouTubeOtherChannel):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, services.ErrYouTubeVideoNotFound), errors.Is(err, services.ErrYouTubeVideoNotImported):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, services.ErrYouTubeDisconnected):
		c.JSON(http.StatusConflict, gin.H{"error": "This site's access to the YouTube channel was removed. Reconnect YouTube in Advanced, under API Integrations."})
	default:
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
	}
}

// HandleGetChannel handles GET /api/v1/youtube/channel: the connected channel as stored,
// and how many of its videos are imported. It makes no YouTube call.
func (h *YouTubeHandlers) HandleGetChannel(c *gin.Context) {
	tenantCtx, ok := h.tenantWithYouTube(c)
	if !ok {
		return
	}

	marker := h.perfTracker.StartOperation("youtube_get_channel", tenantCtx.TenantID)
	defer marker.Complete()

	imported, err := h.youtubeService.CountVideoResources(tenantCtx)
	if err != nil {
		h.logger.System().Error("Failed to count YouTube video resources", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	marker.SetSuccess(true)
	c.JSON(http.StatusOK, gin.H{
		"id":        tenantCtx.Config.YouTubeChannelID,
		"title":     tenantCtx.Config.YouTubeChannelTitle,
		"avatar":    tenantCtx.Config.YouTubeChannelAvatar,
		"connected": true,
		"imported":  imported,
	})
}

// HandleGetVideos handles GET /api/v1/youtube/videos?q=&cursor=&filter=&refresh=: one
// page of the connected channel's uploads, newest first.
func (h *YouTubeHandlers) HandleGetVideos(c *gin.Context) {
	tenantCtx, ok := h.tenantWithYouTube(c)
	if !ok {
		return
	}

	start := time.Now()
	marker := h.perfTracker.StartOperation("youtube_get_videos", tenantCtx.TenantID)
	defer marker.Complete()

	filter := c.DefaultQuery("filter", "all")
	if !youtubeLookupFilters[filter] {
		c.JSON(http.StatusBadRequest, gin.H{"error": "filter must be all, long, short, live, upcoming or unlisted"})
		return
	}
	cursor := 0
	if raw := c.Query("cursor"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "cursor is not valid"})
			return
		}
		cursor = parsed
	}

	result, err := h.youtubeService.ListVideos(tenantCtx, c.Query("q"), filter, cursor, c.Query("refresh") == "true")
	if err != nil {
		h.logger.System().Error("Failed to list YouTube videos", "error", err, "tenantId", tenantCtx.TenantID)
		h.respondYouTubeError(c, err)
		return
	}

	h.logger.System().Info("YouTube videos listed", "tenantId", tenantCtx.TenantID, "duration", time.Since(start))
	marker.SetSuccess(true)
	c.JSON(http.StatusOK, result)
}

// HandleResolveVideo handles GET /api/v1/youtube/videos/resolve?url=: one video of the
// connected channel from a pasted URL or id.
func (h *YouTubeHandlers) HandleResolveVideo(c *gin.Context) {
	tenantCtx, ok := h.tenantWithYouTube(c)
	if !ok {
		return
	}

	marker := h.perfTracker.StartOperation("youtube_resolve_video", tenantCtx.TenantID)
	defer marker.Complete()

	video, err := h.youtubeService.ResolveVideo(c.Request.Context(), tenantCtx, c.Query("url"))
	if err != nil {
		h.logger.System().Warn("Failed to resolve YouTube video", "error", err, "tenantId", tenantCtx.TenantID)
		h.respondYouTubeError(c, err)
		return
	}

	marker.SetSuccess(true)
	c.JSON(http.StatusOK, video)
}

// HandleImport handles POST /api/v1/youtube/import {videoIds, group}: it fetches the
// videos from YouTube and creates or updates their youtube-video resources.
func (h *YouTubeHandlers) HandleImport(c *gin.Context) {
	tenantCtx, ok := h.tenantWithYouTube(c)
	if !ok {
		return
	}

	start := time.Now()
	marker := h.perfTracker.StartOperation("youtube_import_videos", tenantCtx.TenantID)
	defer marker.Complete()

	var req YouTubeImportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}
	if len(req.VideoIDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "videoIds is required"})
		return
	}

	result, err := h.youtubeService.ImportVideos(c.Request.Context(), tenantCtx, req.VideoIDs, req.Group)
	if err != nil {
		h.logger.System().Error("Failed to import YouTube videos", "error", err, "tenantId", tenantCtx.TenantID)
		h.respondYouTubeError(c, err)
		return
	}

	h.logger.System().Info("YouTube videos imported", "tenantId", tenantCtx.TenantID, "imported", len(result.Imported), "skipped", len(result.Skipped), "duration", time.Since(start))
	marker.SetSuccess(true)
	c.JSON(http.StatusOK, result)
}

// HandleSync handles POST /api/v1/youtube/sync/:videoId: the targeted sync of one
// imported video. It returns the resource.
func (h *YouTubeHandlers) HandleSync(c *gin.Context) {
	tenantCtx, ok := h.tenantWithYouTube(c)
	if !ok {
		return
	}

	marker := h.perfTracker.StartOperation("youtube_sync_video", tenantCtx.TenantID)
	defer marker.Complete()

	videoID := strings.TrimSpace(c.Param("videoId"))
	resource, err := h.youtubeService.SyncVideo(c.Request.Context(), tenantCtx, videoID)
	if err != nil {
		h.logger.System().Error("Failed to sync YouTube video", "error", err, "tenantId", tenantCtx.TenantID, "videoId", videoID)
		h.respondYouTubeError(c, err)
		return
	}

	marker.SetSuccess(true)
	c.JSON(http.StatusOK, resource)
}

// HandleReconcile handles POST /api/v1/youtube/reconcile: it refreshes every imported
// video now.
func (h *YouTubeHandlers) HandleReconcile(c *gin.Context) {
	tenantCtx, ok := h.tenantWithYouTube(c)
	if !ok {
		return
	}

	start := time.Now()
	marker := h.perfTracker.StartOperation("youtube_reconcile", tenantCtx.TenantID)
	defer marker.Complete()

	verified, updated, removed, err := h.youtubeService.ReconcileAll(c.Request.Context(), tenantCtx)
	if err != nil {
		h.logger.System().Error("Failed to reconcile YouTube videos", "error", err, "tenantId", tenantCtx.TenantID)
		h.respondYouTubeError(c, err)
		return
	}

	h.logger.System().Info("YouTube videos reconciled", "tenantId", tenantCtx.TenantID, "verified", verified, "updated", updated, "removed", removed, "duration", time.Since(start))
	marker.SetSuccess(true)
	c.JSON(http.StatusOK, gin.H{"verified": verified, "updated": updated, "removed": removed})
}
