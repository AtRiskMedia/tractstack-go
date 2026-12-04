package middleware

import (
	"net/http"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

// BodyCap is a route's request body limit. A route with a ReadDeadline gets that long to
// send its body, instead of the server's read timeout, and its write deadline moves by the
// same window so the answer is not lost after a slow upload.
type BodyCap struct {
	Max          int64
	ReadDeadline time.Duration
}

// BodyLimit caps every request body. caps is keyed by method and route pattern
// ("PUT /api/v1/config/brand"); any other route, including an unmatched one, gets
// defaultCap. A body that declares a larger Content-Length is refused with 413 before it
// is read; a larger body without one stops being read at the cap, and the handler's read
// gets *http.MaxBytesError. There is one table so a cap is never nested: an inner, smaller
// MaxBytesReader would win over a raised one.
func BodyLimit(logger *logging.ChanneledLogger, defaultCap int64, caps map[string]BodyCap) gin.HandlerFunc {
	return func(c *gin.Context) {
		limit := BodyCap{Max: defaultCap}
		if routeCap, ok := caps[c.Request.Method+" "+c.FullPath()]; ok {
			limit = routeCap
		}

		if c.Request.ContentLength > limit.Max {
			logger.System().Warn("Request body too large",
				"method", c.Request.Method,
				"route", c.FullPath(),
				"path", c.Request.URL.Path,
				"contentLength", c.Request.ContentLength,
				"limit", limit.Max)
			c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, gin.H{"error": "request body too large"})
			return
		}

		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit.Max)

		if limit.ReadDeadline > 0 {
			now := time.Now()
			rc := http.NewResponseController(c.Writer)
			logDeadlineError(logger, c, "read", rc.SetReadDeadline(now.Add(limit.ReadDeadline)))
			logDeadlineError(logger, c, "write", rc.SetWriteDeadline(now.Add(limit.ReadDeadline+config.ServerWriteTimeout)))
		}

		c.Next()
	}
}
