// Package handlers provides HTTP handlers for the presentation layer.
package handlers

import (
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/container"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/messaging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

// SysOpHandlers serves the SysOp dashboard's data for the tenant of the request. The
// routes sit behind the tenant middleware and AdminOnlyMiddleware.
type SysOpHandlers struct {
	container        *container.Container
	sysOpBroadcaster *messaging.SysOpBroadcaster
}

// NewSysOpHandlers creates new SysOp handlers
func NewSysOpHandlers(container *container.Container) *SysOpHandlers {
	return &SysOpHandlers{
		container:        container,
		sysOpBroadcaster: container.SysOpBroadcaster,
	}
}

// requestTenantID returns the tenant the tenant middleware resolved, or answers 500
// when it did not run.
func requestTenantID(c *gin.Context) (string, bool) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return "", false
	}
	return tenantCtx.TenantID, true
}

// GetActivityMetrics fetches live activity counts from the cache manager.
func (h *SysOpHandlers) GetActivityMetrics(c *gin.Context) {
	tenantID, ok := requestTenantID(c)
	if !ok {
		return
	}
	cacheManager := h.container.CacheManager
	sessions := len(cacheManager.GetAllSessionIDs(tenantID))
	fingerprints := len(cacheManager.GetAllFingerprintIDs(tenantID))
	visits := len(cacheManager.GetAllVisitIDs(tenantID))
	beliefMaps := len(cacheManager.GetAllStoryfragmentBeliefRegistryIDs(tenantID))
	fragments := len(cacheManager.GetAllHTMLChunkIDs(tenantID))
	c.JSON(http.StatusOK, gin.H{
		"sessions":     sessions,
		"fingerprints": fingerprints,
		"visits":       visits,
		"beliefMaps":   beliefMaps,
		"fragments":    fragments,
	})
}

// StreamLogs handles the SSE connection for live log streaming.
func (h *SysOpHandlers) StreamLogs(c *gin.Context) {
	tenantID, ok := requestTenantID(c)
	if !ok {
		return
	}
	broadcaster := h.container.LogBroadcaster
	if broadcaster == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Log broadcaster not available"})
		return
	}

	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")

	channelFilter := c.DefaultQuery("channel", "all")
	logLevel := slog.LevelInfo
	if err := logLevel.UnmarshalText([]byte(c.DefaultQuery("level", "INFO"))); err != nil {
		logLevel = slog.LevelInfo
	}

	filters := logging.AppliedFilters{
		Channel: logging.Channel(channelFilter),
		Level:   logLevel,
	}
	// On a multi-tenant server a tenant's admins see only their own tenant's lines.
	if config.EnableMultiTenant {
		filters.TenantID = tenantID
	}

	client := broadcaster.NewClient(filters)
	broadcaster.RegisterClient(client)
	defer broadcaster.UnregisterClient(client)

	_, _ = fmt.Fprintf(c.Writer, ": connection established\n\n")
	c.Writer.Flush()

	c.Stream(func(w io.Writer) bool {
		select {
		case message, ok := <-client.Channel:
			if !ok {
				return false
			}
			_, _ = fmt.Fprintf(w, "data: %s\n\n", message)
			return true
		case <-c.Request.Context().Done():
			return false
		}
	})
}

// LogLevelsAccess guards the log-level routes, which change a channel's level for the
// whole server process. It runs after AdminOnlyMiddleware. On a single-tenant server any
// admin passes; on a multi-tenant server only the main admin of the default tenant.
func (h *SysOpHandlers) LogLevelsAccess() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !config.EnableMultiTenant {
			c.Next()
			return
		}
		tenantCtx, exists := middleware.GetTenantContext(c)
		p := getPrincipal(c)
		if !exists || tenantCtx.TenantID != "default" || p == nil || !p.IsMain {
			c.JSON(http.StatusForbidden, gin.H{"error": "Admin access required"})
			c.Abort()
			return
		}
		c.Next()
	}
}

// GetLogLevels handles GET /api/v1/sysop/logs/levels
func (h *SysOpHandlers) GetLogLevels(c *gin.Context) {
	logger := h.container.Logger
	if logger == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Logger not available"})
		return
	}
	levels := logger.GetChannelLevels()
	c.JSON(http.StatusOK, levels)
}

// SetLogLevel handles POST /api/v1/sysop/logs/levels
func (h *SysOpHandlers) SetLogLevel(c *gin.Context) {
	logger := h.container.Logger
	if logger == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Logger not available"})
		return
	}

	var req struct {
		Channel string `json:"channel" binding:"required"`
		Level   string `json:"level" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body", "details": err.Error()})
		return
	}

	var level slog.Level
	switch req.Level {
	case "DEBUG":
		level = slog.LevelDebug
	case "INFO":
		level = slog.LevelInfo
	case "WARN":
		level = slog.LevelWarn
	case "ERROR":
		level = slog.LevelError
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid log level specified"})
		return
	}

	if err := logger.SetChannelLevel(logging.Channel(req.Channel), level); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to set log level", "details": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok", "message": fmt.Sprintf("Log level for channel '%s' set to '%s'", req.Channel, req.Level)})
}

// HandleSessionMapStream handles the WebSocket connection for the session map.
func (h *SysOpHandlers) HandleSessionMapStream(c *gin.Context) {
	tenantID, ok := requestTenantID(c)
	if !ok {
		return
	}

	// No CheckOrigin: gorilla's default accepts only an Origin whose host equals the
	// request's Host. The login is an ambient cookie, so a permissive check would let a
	// cross-site page open the stream with an admin's cookie.
	upgrader := websocket.Upgrader{
		ReadBufferSize:  1024,
		WriteBufferSize: 1024,
	}
	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		log.Printf("Failed to upgrade to websocket: %v", err)
		return
	}

	client := &messaging.SysOpClient{
		Conn:     conn,
		TenantID: tenantID,
		Send:     make(chan []byte, 256),
	}

	h.container.SysOpBroadcaster.Register(client)

	// A hijacked connection is outside net/http's per-connection recover, so each pump
	// recovers its own panic; their defers unregister and close the connection.
	utilities.Go("sysop websocket write pump", h.container.Logger.System(), func() { h.clientWritePump(client) })
	utilities.Go("sysop websocket read pump", h.container.Logger.System(), func() { h.clientReadPump(client) })
}

// clientReadPump handles incoming messages from the client (primarily for disconnection detection).
func (h *SysOpHandlers) clientReadPump(client *messaging.SysOpClient) {
	defer func() {
		h.container.SysOpBroadcaster.Unregister(client)
		_ = client.Conn.Close()
	}()
	client.Conn.SetReadLimit(512)
	_ = client.Conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	client.Conn.SetPongHandler(func(string) error { _ = client.Conn.SetReadDeadline(time.Now().Add(60 * time.Second)); return nil })

	for {
		_, _, err := client.Conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseAbnormalClosure) {
				log.Printf("WebSocket read error: %v", err)
			}
			break
		}
	}
}

// clientWritePump handles pushing messages from the broadcaster to the client.
func (h *SysOpHandlers) clientWritePump(client *messaging.SysOpClient) {
	ticker := time.NewTicker(54 * time.Second)
	defer func() {
		ticker.Stop()
		_ = client.Conn.Close()
	}()
	for {
		select {
		case message, ok := <-client.Send:
			_ = client.Conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if !ok {
				_ = client.Conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}

			w, err := client.Conn.NextWriter(websocket.TextMessage)
			if err != nil {
				return
			}
			_, _ = w.Write(message)

			if err := w.Close(); err != nil {
				return
			}
		case <-ticker.C:
			_ = client.Conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := client.Conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

// GetActivityGraph returns time-series data for system activity visualization.
func (h *SysOpHandlers) GetActivityGraph(c *gin.Context) {
	tenantID, ok := requestTenantID(c)
	if !ok {
		return
	}

	h.container.Logger.System().Debug("Received activity graph request",
		"tenantId", tenantID,
		"method", c.Request.Method,
		"path", c.Request.URL.Path)

	// Delegate to SysOpService for business logic
	result, err := h.container.SysOpService.GetActivityGraph(tenantID)
	if err != nil {
		h.container.Logger.System().Error("Activity graph generation failed",
			"tenantId", tenantID,
			"error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// Return the enhanced graph data
	c.JSON(http.StatusOK, result)
}
