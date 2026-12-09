package middleware

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/gin-gonic/gin"
)

// StreamMiddleware keeps a long-lived stream (SSE) open past the server's write timeout,
// and ends it when the server shuts down. It clears the write deadline, which would cut the
// stream (HTTP/1.1 writes fail, HTTP/2 resets the stream). The read deadline needs nothing:
// net/http clears it itself before the handler of a request without a body runs. The
// request context is also cancelled when streamCtx is, which the server does on shutdown,
// so the handler returns and Shutdown does not wait on it.
func StreamMiddleware(streamCtx context.Context, logger *logging.ChanneledLogger) gin.HandlerFunc {
	return func(c *gin.Context) {
		rc := http.NewResponseController(c.Writer)
		logDeadlineError(logger, c, "write", rc.SetWriteDeadline(time.Time{}))

		ctx, cancel := context.WithCancel(c.Request.Context())
		defer cancel()
		stop := context.AfterFunc(streamCtx, cancel)
		defer stop()
		c.Request = c.Request.WithContext(ctx)

		c.Next()
	}
}

// NoWriteDeadline clears the server's write deadline for a route whose handler waits on
// long work bounded by its own timeout (the LLM calls) or accepted as unbounded (the
// synchronous YouTube import and reconcile), so its answer is not lost.
func NoWriteDeadline(logger *logging.ChanneledLogger) gin.HandlerFunc {
	return func(c *gin.Context) {
		rc := http.NewResponseController(c.Writer)
		logDeadlineError(logger, c, "write", rc.SetWriteDeadline(time.Time{}))
		c.Next()
	}
}

// logDeadlineError logs a deadline change the writer does not support (such as a plain
// httptest.ResponseRecorder) and lets the request carry on.
func logDeadlineError(logger *logging.ChanneledLogger, c *gin.Context, which string, err error) {
	if err == nil {
		return
	}
	if errors.Is(err, http.ErrNotSupported) {
		logger.System().Debug("Response writer cannot change its deadline", "deadline", which, "path", c.Request.URL.Path)
		return
	}
	logger.System().Warn("Failed to change response deadline", "deadline", which, "path", c.Request.URL.Path, "error", err.Error())
}
