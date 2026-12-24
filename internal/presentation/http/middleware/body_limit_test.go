package middleware

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
)

// countingReader counts the bytes read from it.
type countingReader struct {
	r    io.Reader
	read int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.read += n
	return n, err
}

// bodyRouter answers 200 with the size of the body it read, or 400 with the read error.
func bodyRouter(t *testing.T, defaultCap int64, caps map[string]BodyCap) (*gin.Engine, *error) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	var readErr error
	router := gin.New()
	router.Use(BodyLimit(testsupport.QuietLogger(t), defaultCap, caps))
	answer := func(c *gin.Context) {
		body, err := io.ReadAll(c.Request.Body)
		readErr = err
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "failed to read request body"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"read": len(body)})
	}
	router.POST("/small", answer)
	router.POST("/big", answer)
	return router, &readErr
}

func TestBodyLimitDeclaredOversizeReturns413(t *testing.T) {
	router, readErr := bodyRouter(t, 10, nil)
	reached := false
	router.POST("/reached", func(c *gin.Context) { reached = true })

	for _, path := range []string{"/small", "/reached", "/no-such-route"} {
		source := &countingReader{r: strings.NewReader(strings.Repeat("x", 20))}
		req := httptest.NewRequest(http.MethodPost, path, source)
		req.ContentLength = 20
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("%s: status %d, want 413", path, w.Code)
		}
		if !strings.Contains(w.Body.String(), "request body too large") {
			t.Fatalf("%s: body %q", path, w.Body.String())
		}
		if source.read != 0 {
			t.Fatalf("%s: %d bytes were read before the 413", path, source.read)
		}
	}
	if reached || *readErr != nil {
		t.Fatal("a handler ran for a declared oversize body")
	}
}

func TestBodyLimitChunkedOversizeStopsAtCap(t *testing.T) {
	const limit = 1024
	router, readErr := bodyRouter(t, limit, nil)

	source := &countingReader{r: bytes.NewReader(bytes.Repeat([]byte("x"), 10*limit))}
	req := httptest.NewRequest(http.MethodPost, "/small", source)
	req.ContentLength = -1 // unknown length, as with chunked encoding
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	var maxErr *http.MaxBytesError
	if !errors.As(*readErr, &maxErr) {
		t.Fatalf("handler read error %v, want *http.MaxBytesError", *readErr)
	}
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status %d, want the handler's 400", w.Code)
	}
	// MaxBytesReader reads at most one byte past the cap, to tell the cap from the end.
	if source.read > limit+1 {
		t.Fatalf("%d bytes were read from a body capped at %d", source.read, limit)
	}
}

func TestBodyLimitUnderCapPasses(t *testing.T) {
	router, readErr := bodyRouter(t, 1024, nil)

	for _, size := range []int{0, 1000, 1024} {
		req := httptest.NewRequest(http.MethodPost, "/small", bytes.NewReader(bytes.Repeat([]byte("x"), size)))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusOK || *readErr != nil {
			t.Fatalf("%d-byte body: status %d, read error %v", size, w.Code, *readErr)
		}
	}
}

func TestBodyLimitRaisedCapForNamedRoute(t *testing.T) {
	router, _ := bodyRouter(t, 10, map[string]BodyCap{"POST /big": {Max: 100}})

	send := func(path string, size int) int {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(strings.Repeat("x", size)))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Code
	}
	if code := send("/big", 100); code != http.StatusOK {
		t.Fatalf("100 bytes to the raised route: status %d, want 200", code)
	}
	if code := send("/big", 101); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("101 bytes to the raised route: status %d, want 413", code)
	}
	if code := send("/small", 50); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("50 bytes to a default route: status %d, want 413", code)
	}
}

// slowBody sends chunks of 1 KiB, one every gap.
type slowBody struct {
	chunks int
	gap    time.Duration
}

func (s *slowBody) Read(p []byte) (int, error) {
	if s.chunks == 0 {
		return 0, io.EOF
	}
	time.Sleep(s.gap)
	s.chunks--
	return copy(p, bytes.Repeat([]byte("x"), 1024)), nil
}

func TestBodyLimitRaisedWindowOutlivesServerTimeouts(t *testing.T) {
	for _, proto := range protocols {
		t.Run(proto.name, func(t *testing.T) {
			router, _ := bodyRouter(t, 1<<20, map[string]BodyCap{
				"POST /big": {Max: 1 << 20, ReadDeadline: 5 * time.Second},
			})
			srv, client := startServer(t, router, proto.http2, time.Second, time.Second)

			// Five chunks 500 ms apart: the body takes 2.5 s to arrive.
			post := func(path string) (int, string, error) {
				req, err := http.NewRequest(http.MethodPost, srv.URL+path, &slowBody{chunks: 5, gap: 500 * time.Millisecond})
				if err != nil {
					t.Fatal(err)
				}
				resp, err := client.Do(req)
				if err != nil {
					return 0, "", err
				}
				defer resp.Body.Close()
				body, err := io.ReadAll(resp.Body)
				return resp.StatusCode, string(body), err
			}

			status, body, err := post("/big")
			if err != nil || status != http.StatusOK || body != `{"read":5120}` {
				t.Fatalf("raised route: status %d, body %q, err %v", status, body, err)
			}
			if status, body, err := post("/small"); err == nil && status == http.StatusOK && body == `{"read":5120}` {
				t.Fatalf("control route without a window took the whole slow body past the server timeouts")
			}
		})
	}
}
