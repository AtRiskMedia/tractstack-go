package server

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

// withSSL sets the SSL settings for one test.
func withSSL(t *testing.T, enabled bool, certPath, keyPath string) {
	t.Helper()
	prevEnabled, prevCert, prevKey := config.SSLEnabled, config.SSLCertPath, config.SSLKeyPath
	config.SSLEnabled, config.SSLCertPath, config.SSLKeyPath = enabled, certPath, keyPath
	t.Cleanup(func() {
		config.SSLEnabled, config.SSLCertPath, config.SSLKeyPath = prevEnabled, prevCert, prevKey
	})
}

// freeAddr returns a loopback address with a port nothing is listening on.
func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

func TestNewHTTPServerTimeoutsFromConfig(t *testing.T) {
	prevRead, prevWrite, prevIdle := config.ServerReadTimeout, config.ServerWriteTimeout, config.ServerIdleTimeout
	t.Cleanup(func() {
		config.ServerReadTimeout, config.ServerWriteTimeout, config.ServerIdleTimeout = prevRead, prevWrite, prevIdle
	})
	config.ServerReadTimeout, config.ServerWriteTimeout, config.ServerIdleTimeout = 11*time.Second, 22*time.Second, 33*time.Second

	srv := newHTTPServer("127.0.0.1:0", http.NotFoundHandler())
	if srv.ReadTimeout != 11*time.Second || srv.WriteTimeout != 22*time.Second || srv.IdleTimeout != 33*time.Second {
		t.Fatalf("timeouts read %s, write %s, idle %s; want 11s, 22s, 33s", srv.ReadTimeout, srv.WriteTimeout, srv.IdleTimeout)
	}
	if srv.ReadHeaderTimeout != 0 {
		t.Fatalf("ReadHeaderTimeout %s; want unset, so the read timeout covers the headers", srv.ReadHeaderTimeout)
	}
}

func TestListenFailsWhenPortTaken(t *testing.T) {
	withSSL(t, false, "", "")
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()

	ln, err := Listen(taken.Addr().String())
	if err == nil {
		ln.Close()
		t.Fatal("Listen on a port already in use returned no error")
	}
	if !errors.Is(err, syscall.EADDRINUSE) {
		t.Fatalf("error %v; want address already in use", err)
	}
}

func TestListenFailsOnBadCertificate(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "fullchain.pem")
	keyPath := filepath.Join(dir, "privkey.pem")
	for _, path := range []string{certPath, keyPath} {
		if err := os.WriteFile(path, []byte("not a certificate"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	withSSL(t, true, certPath, keyPath)

	addr := freeAddr(t)
	ln, err := Listen(addr)
	if err == nil {
		ln.Close()
		t.Fatal("Listen with an unreadable certificate returned no error")
	}
	// The certificate is loaded first, so the port was never bound.
	free, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("port left bound after the certificate failed: %v", err)
	}
	free.Close()
}

func TestListenFailsWhenSSLPathMissing(t *testing.T) {
	for _, paths := range [][2]string{{"", "/key.pem"}, {"/cert.pem", ""}, {"", ""}} {
		withSSL(t, true, paths[0], paths[1])
		ln, err := Listen(freeAddr(t))
		if err == nil {
			ln.Close()
			t.Fatalf("SSL on with cert %q and key %q: Listen returned no error", paths[0], paths[1])
		}
		if !strings.Contains(err.Error(), "SSL_CERT_PATH or SSL_KEY_PATH is empty") {
			t.Fatalf("error %v", err)
		}
	}
}

func TestShutdownEndsStreams(t *testing.T) {
	gin.SetMode(gin.TestMode)
	withSSL(t, false, "", "")
	cfg := logging.DefaultLoggerConfig()
	cfg.OutputToFile = false
	cfg.OutputToConsole = false
	logger, err := logging.NewChanneledLogger(cfg)
	if err != nil {
		t.Fatal(err)
	}

	ln, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	opened := make(chan struct{})
	srv := newServer(ln, func(streamCtx context.Context) http.Handler {
		router := gin.New()
		router.GET("/stream", middleware.StreamMiddleware(streamCtx, logger), func(c *gin.Context) {
			c.Header("Content-Type", "text/event-stream")
			c.Writer.WriteString("data: open\n\n")
			c.Writer.Flush()
			close(opened)
			<-c.Request.Context().Done()
		})
		return router
	})
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve() }()

	resp, err := http.Get("http://" + ln.Addr().String() + "/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if line, err := bufio.NewReader(resp.Body).ReadString('\n'); err != nil || line != "data: open\n" {
		t.Fatalf("stream did not open: %q, %v", line, err)
	}
	<-opened

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	if err := srv.Stop(ctx); err != nil {
		t.Fatalf("Shutdown with a stream open: %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Shutdown took %s with a stream open; want under 1s", elapsed)
	}
	if err := <-serveErr; err != nil {
		t.Fatalf("Serve after Shutdown returned %v; want nil", err)
	}
}
