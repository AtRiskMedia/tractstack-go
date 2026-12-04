package middleware

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/gin-gonic/gin"
)

// quietLogger is a logger that writes nowhere.
func quietLogger(t *testing.T) *logging.ChanneledLogger {
	t.Helper()
	cfg := logging.DefaultLoggerConfig()
	cfg.OutputToFile = false
	cfg.OutputToConsole = false
	logger, err := logging.NewChanneledLogger(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return logger
}

// protocols runs a test over HTTP/1.1 (plain) and over HTTP/2 (TLS), as the installer
// serves browsers.
var protocols = []struct {
	name  string
	http2 bool
}{
	{"http1", false},
	{"http2", true},
}

// startServer serves router with the given server timeouts over one protocol.
func startServer(t *testing.T, router http.Handler, http2 bool, readTimeout, writeTimeout time.Duration) (*httptest.Server, *http.Client) {
	t.Helper()
	srv := httptest.NewUnstartedServer(router)
	srv.Config.ReadTimeout = readTimeout
	srv.Config.WriteTimeout = writeTimeout
	if http2 {
		srv.EnableHTTP2 = true
		srv.StartTLS()
	} else {
		srv.Start()
	}
	t.Cleanup(srv.Close)
	client := srv.Client()
	client.Timeout = 10 * time.Second
	return srv, client
}

const streamEvents = 10

// streamHandler sends an event every 200 ms for 2 s, or until the request context ends.
func streamHandler(c *gin.Context) {
	c.Header("Content-Type", "text/event-stream")
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for i := 0; i < streamEvents; i++ {
		select {
		case <-c.Request.Context().Done():
			return
		case <-ticker.C:
		}
		if _, err := io.WriteString(c.Writer, "data: tick\n\n"); err != nil {
			return
		}
		c.Writer.Flush()
	}
}

// countEvents reads a stream until it ends or fails and counts its events.
func countEvents(t *testing.T, client *http.Client, url string) int {
	t.Helper()
	resp, err := client.Get(url)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	events := 0
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		if strings.HasPrefix(scanner.Text(), "data:") {
			events++
		}
	}
	return events
}

func TestStreamOutlivesServerTimeouts(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logger := quietLogger(t)
	for _, proto := range protocols {
		t.Run(proto.name, func(t *testing.T) {
			router := gin.New()
			router.GET("/stream", StreamMiddleware(context.Background(), logger), streamHandler)
			router.GET("/control", streamHandler)
			srv, client := startServer(t, router, proto.http2, 500*time.Millisecond, 500*time.Millisecond)

			if got := countEvents(t, client, srv.URL+"/stream"); got != streamEvents {
				t.Fatalf("stream behind StreamMiddleware got %d events, want %d", got, streamEvents)
			}
			if got := countEvents(t, client, srv.URL+"/control"); got >= streamEvents {
				t.Fatalf("control stream without the middleware got all %d events; the timeouts did not apply", got)
			}
		})
	}
}

func TestStreamMiddlewareEndsWithStreamContext(t *testing.T) {
	gin.SetMode(gin.TestMode)
	streamCtx, cancelStreams := context.WithCancel(context.Background())
	router := gin.New()
	router.GET("/stream", StreamMiddleware(streamCtx, quietLogger(t)), streamHandler)
	srv, client := startServer(t, router, false, 0, 0)

	time.AfterFunc(500*time.Millisecond, cancelStreams)
	start := time.Now()
	got := countEvents(t, client, srv.URL+"/stream")
	if got >= streamEvents {
		t.Fatalf("stream got all %d events after its stream context was cancelled", got)
	}
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("stream ended %s after start; want it to end soon after the cancel at 500ms", elapsed)
	}
}

// slowAnswer sleeps past the write timeout, then answers.
func slowAnswer(c *gin.Context) {
	time.Sleep(2 * time.Second)
	c.String(http.StatusOK, "done after the write timeout")
}

func TestNoWriteDeadlineOutlivesWriteTimeout(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logger := quietLogger(t)
	for _, proto := range protocols {
		t.Run(proto.name, func(t *testing.T) {
			router := gin.New()
			router.POST("/slow", NoWriteDeadline(logger), slowAnswer)
			router.POST("/control", slowAnswer)
			srv, client := startServer(t, router, proto.http2, 0, 500*time.Millisecond)

			resp, err := client.Post(srv.URL+"/slow", "application/json", strings.NewReader("{}"))
			if err != nil {
				t.Fatalf("route behind NoWriteDeadline: %v", err)
			}
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil || resp.StatusCode != http.StatusOK || string(body) != "done after the write timeout" {
				t.Fatalf("route behind NoWriteDeadline: status %d, body %q, err %v", resp.StatusCode, body, err)
			}

			resp, err = client.Post(srv.URL+"/control", "application/json", strings.NewReader("{}"))
			if err == nil {
				body, err = io.ReadAll(resp.Body)
				resp.Body.Close()
				if err == nil && string(body) == "done after the write timeout" {
					t.Fatalf("control route without the middleware delivered its answer after the write timeout")
				}
			}
		})
	}
}
