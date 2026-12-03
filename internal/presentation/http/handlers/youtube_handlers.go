// Package handlers provides HTTP handlers for the presentation layer.
package handlers

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/performance"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// YouTubeImportRequest names the videos to import as youtube-video resources. Group is
// set only on resources the import creates. With PlaylistID it names a playlist instead:
// the playlist is imported, or synced again, together with its videos.
type YouTubeImportRequest struct {
	VideoIDs   []string `json:"videoIds"`
	Group      string   `json:"group"`
	PlaylistID string   `json:"playlistId"`
}

// YouTubeSubscribeRequest carries StoryKeep's PUBLIC_GO_BACKEND, the address YouTube's
// hub is to call.
type YouTubeSubscribeRequest struct {
	WebhookBase string `json:"webhookBase"`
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

// respondYouTubeError answers a failed YouTube request: a refused request with 400 or
// 404, a revoked grant with 409, anything else as a failed call to YouTube.
func (h *YouTubeHandlers) respondYouTubeError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, services.ErrYouTubeInvalidVideoRef), errors.Is(err, services.ErrYouTubeOtherChannel),
		errors.Is(err, services.ErrYouTubeInvalidWebhookBase), errors.Is(err, services.ErrYouTubeBroadcastsRefused),
		errors.Is(err, services.ErrYouTubeInvalidPlaylistRef), errors.Is(err, services.ErrYouTubePlaylistOtherChannel),
		errors.Is(err, services.ErrYouTubePlaylistPrivate):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, services.ErrYouTubeVideoNotFound), errors.Is(err, services.ErrYouTubeVideoNotImported),
		errors.Is(err, services.ErrYouTubePlaylistNotFound):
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
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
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

		"youtubeWebSubStatus":             services.YouTubeWebSubStatus(tenantCtx.Config, time.Now()),
		"youtubeWebSubExpiresAt":          tenantCtx.Config.YouTubeWebSubExpiresAt,
		"youtubeWebSubLastNotificationAt": tenantCtx.Config.YouTubeWebSubLastNotice,
	})
}

// HandleGetVideos handles GET /api/v1/youtube/videos?q=&cursor=&filter=&refresh=: one
// page of the connected channel's uploads, newest first. With playlistId= it is one page
// of that playlist's videos in playlist order instead, read from YouTube; q, filter and
// refresh do not apply to it.
func (h *YouTubeHandlers) HandleGetVideos(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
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

	var result map[string]any
	var err error
	if playlistID := strings.TrimSpace(c.Query("playlistId")); playlistID != "" {
		result, err = h.youtubeService.ListPlaylistVideos(c.Request.Context(), tenantCtx, playlistID, cursor)
	} else {
		result, err = h.youtubeService.ListVideos(tenantCtx, c.Query("q"), filter, cursor, c.Query("refresh") == "true")
	}
	if err != nil {
		h.logger.System().Error("Failed to list YouTube videos", "error", err, "tenantId", tenantCtx.TenantID)
		h.respondYouTubeError(c, err)
		return
	}

	h.logger.System().Info("YouTube videos listed", "tenantId", tenantCtx.TenantID, "duration", time.Since(start))
	marker.SetSuccess(true)
	c.JSON(http.StatusOK, result)
}

// HandleGetPlaylists handles GET /api/v1/youtube/playlists?cursor=: one page of the
// connected channel's playlists. cursor is the nextCursor of the page before.
func (h *YouTubeHandlers) HandleGetPlaylists(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	marker := h.perfTracker.StartOperation("youtube_get_playlists", tenantCtx.TenantID)
	defer marker.Complete()

	result, err := h.youtubeService.ListPlaylists(c.Request.Context(), tenantCtx, strings.TrimSpace(c.Query("cursor")))
	if err != nil {
		h.logger.System().Error("Failed to list YouTube playlists", "error", err, "tenantId", tenantCtx.TenantID)
		h.respondYouTubeError(c, err)
		return
	}

	marker.SetSuccess(true)
	c.JSON(http.StatusOK, result)
}

// HandleResolveVideo handles GET /api/v1/youtube/videos/resolve?url=: one video of the
// connected channel from a pasted URL or id.
func (h *YouTubeHandlers) HandleResolveVideo(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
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
// videos from YouTube and creates or updates their youtube-video resources. With
// {playlistId} it creates or updates that playlist's youtube-playlist resource and
// imports the playlist's videos.
func (h *YouTubeHandlers) HandleImport(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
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
	playlistID := strings.TrimSpace(req.PlaylistID)
	if playlistID == "" && len(req.VideoIDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "videoIds or playlistId is required"})
		return
	}

	var result *services.YouTubeImportResult
	var err error
	if playlistID != "" {
		result, err = h.youtubeService.ImportPlaylist(c.Request.Context(), tenantCtx, playlistID)
	} else {
		result, err = h.youtubeService.ImportVideos(c.Request.Context(), tenantCtx, req.VideoIDs, req.Group)
	}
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
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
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
// video and every imported playlist now.
func (h *YouTubeHandlers) HandleReconcile(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()
	marker := h.perfTracker.StartOperation("youtube_reconcile", tenantCtx.TenantID)
	defer marker.Complete()

	verified, updated, removed, playlists, err := h.youtubeService.ReconcileAll(c.Request.Context(), tenantCtx)
	if err != nil {
		h.logger.System().Error("Failed to reconcile YouTube videos", "error", err, "tenantId", tenantCtx.TenantID)
		h.respondYouTubeError(c, err)
		return
	}

	h.logger.System().Info("YouTube videos reconciled", "tenantId", tenantCtx.TenantID, "verified", verified, "updated", updated, "removed", removed, "playlists", playlists, "duration", time.Since(start))
	marker.SetSuccess(true)
	c.JSON(http.StatusOK, gin.H{"verified": verified, "updated": updated, "removed": removed, "playlists": playlists})
}

// HandleSubscribe handles POST /api/v1/youtube/websub/subscribe {webhookBase}: it asks
// YouTube's hub to send the channel's notifications to this backend and returns the
// subscription state. An empty webhookBase subscribes to nothing.
func (h *YouTubeHandlers) HandleSubscribe(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	marker := h.perfTracker.StartOperation("youtube_websub_subscribe", tenantCtx.TenantID)
	defer marker.Complete()

	var req YouTubeSubscribeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}

	if err := h.youtubeService.Subscribe(c.Request.Context(), tenantCtx, req.WebhookBase); err != nil {
		h.logger.System().Error("Failed to subscribe to YouTube notifications", "error", err, "tenantId", tenantCtx.TenantID)
		h.respondYouTubeError(c, err)
		return
	}

	marker.SetSuccess(true)
	c.JSON(http.StatusOK, gin.H{
		"youtubeWebSubStatus":             services.YouTubeWebSubStatus(tenantCtx.Config, time.Now()),
		"youtubeWebSubExpiresAt":          tenantCtx.Config.YouTubeWebSubExpiresAt,
		"youtubeWebSubLastNotificationAt": tenantCtx.Config.YouTubeWebSubLastNotice,
	})
}

// HandleGetSettings handles GET /api/v1/youtube/settings: the owner's choices in the
// dashboard's Settings tab.
func (h *YouTubeHandlers) HandleGetSettings(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	c.JSON(http.StatusOK, h.youtubeService.GetSettings(tenantCtx))
}

// HandleUpdateSettings handles PUT /api/v1/youtube/settings and returns what is stored.
// Turning broadcast tracking on is refused with YouTube's reason when YouTube will not
// list the channel's broadcasts.
func (h *YouTubeHandlers) HandleUpdateSettings(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	marker := h.perfTracker.StartOperation("youtube_update_settings", tenantCtx.TenantID)
	defer marker.Complete()

	var req services.YouTubeSettings
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}

	if err := h.youtubeService.UpdateSettings(c.Request.Context(), tenantCtx, req); err != nil {
		h.logger.System().Error("Failed to update YouTube settings", "error", err, "tenantId", tenantCtx.TenantID)
		h.respondYouTubeError(c, err)
		return
	}

	marker.SetSuccess(true)
	c.JSON(http.StatusOK, h.youtubeService.GetSettings(tenantCtx))
}

// HandleWebSubVerify handles GET /api/v1/hooks/youtube?tenantId=…, the request YouTube's
// hub sends to check that this tenant asked for a subscribe or unsubscribe. The answer
// is the challenge echoed back, or 404 to refuse.
func (h *YouTubeHandlers) HandleWebSubVerify(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	challenge := c.Query("hub.challenge")
	if challenge == "" || !h.youtubeService.VerifyWebSubIntent(tenantCtx, c.Query("hub.mode"), c.Query("hub.topic"), c.Query("hub.lease_seconds")) {
		h.logger.System().Warn("YouTube hub verification refused", "tenantId", tenantCtx.TenantID, "mode", c.Query("hub.mode"))
		c.Status(http.StatusNotFound)
		return
	}

	h.logger.System().Info("YouTube hub verification answered", "tenantId", tenantCtx.TenantID, "mode", c.Query("hub.mode"))
	c.String(http.StatusOK, challenge)
}

// HandleWebSubNotification handles POST /api/v1/hooks/youtube?tenantId=…, a notification
// from YouTube's hub. A message whose signature does not verify, or that is not a feed,
// is acknowledged and ignored, as the WebSub spec requires; a failed sync or import
// answers 500 so the hub delivers the message again.
func (h *YouTubeHandlers) HandleWebSubNotification(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	marker := h.perfTracker.StartOperation("youtube_webhook", tenantCtx.TenantID)
	defer marker.Complete()

	// The signature covers the raw body: read it before anything parses it.
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		h.logger.System().Error("Failed to read webhook body", "error", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to read request body"})
		return
	}

	if !services.VerifyWebSubSignature(tenantCtx.Config.YouTubeHubSecret, body, c.GetHeader(services.YouTubeWebSubSignatureHeader)) {
		h.logger.System().Warn("Invalid YouTube notification signature, message ignored", "tenantId", tenantCtx.TenantID)
		c.Status(http.StatusNoContent)
		return
	}

	if err := h.youtubeService.HandleNotification(c.Request.Context(), tenantCtx, body); err != nil {
		if errors.Is(err, services.ErrYouTubeInvalidNotification) {
			h.logger.System().Warn("Unreadable YouTube notification, message ignored", "error", err, "tenantId", tenantCtx.TenantID)
			c.Status(http.StatusNoContent)
			return
		}
		h.logger.System().Error("Failed to handle YouTube notification", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to handle notification"})
		return
	}

	marker.SetSuccess(true)
	c.Status(http.StatusNoContent)
}
