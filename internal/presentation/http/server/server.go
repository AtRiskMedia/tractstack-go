// Package server provides HTTP server initialization and management.
package server

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"

	"github.com/AtRiskMedia/tractstack-go/internal/application/container"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/routes"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// Server wraps the HTTP server with configuration and dependency injection
type Server struct {
	httpServer *http.Server
	listener   net.Listener
	container  *container.Container
}

// Listener is a bound socket, with the TLS certificate already loaded when SSL is on.
type Listener struct {
	net.Listener
	tlsConfig *tls.Config
}

// Listen binds the server address and, when SSL is on, loads the certificate pair, so a
// port already in use, a bad address or a bad certificate fails here, before any tenant
// work starts. SSL on with either path empty is an error, not plain HTTP.
func Listen(addr string) (*Listener, error) {
	var tlsConfig *tls.Config
	if config.SSLEnabled {
		if config.SSLCertPath == "" || config.SSLKeyPath == "" {
			return nil, errors.New("SSL_ENABLED is true but SSL_CERT_PATH or SSL_KEY_PATH is empty")
		}
		cert, err := tls.LoadX509KeyPair(config.SSLCertPath, config.SSLKeyPath)
		if err != nil {
			return nil, fmt.Errorf("failed to load SSL certificate %s: %w", config.SSLCertPath, err)
		}
		tlsConfig = &tls.Config{Certificates: []tls.Certificate{cert}}
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("failed to listen on %s: %w", addr, err)
	}
	return &Listener{Listener: ln, tlsConfig: tlsConfig}, nil
}

// newHTTPServer builds the http.Server with the configured timeouts. ReadHeaderTimeout
// stays unset, so the read timeout covers the headers too.
func newHTTPServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:         addr,
		Handler:      h,
		ReadTimeout:  config.ServerReadTimeout,
		WriteTimeout: config.ServerWriteTimeout,
		IdleTimeout:  config.ServerIdleTimeout,
	}
}

// New creates the HTTP server on a bound listener. Shutdown cancels the stream context
// the routes hand to their streams, so open streams end and Shutdown does not wait on them.
func New(ln *Listener, container *container.Container) *Server {
	s := newServer(ln, func(streamCtx context.Context) http.Handler {
		return routes.SetupRoutes(container, streamCtx)
	})
	s.container = container
	return s
}

// newServer builds the server around the handler routesFor returns for the stream context.
func newServer(ln *Listener, routesFor func(streamCtx context.Context) http.Handler) *Server {
	streamCtx, cancelStreams := context.WithCancel(context.Background())

	httpServer := newHTTPServer(ln.Addr().String(), routesFor(streamCtx))
	httpServer.TLSConfig = ln.tlsConfig
	httpServer.RegisterOnShutdown(cancelStreams)

	return &Server{
		httpServer: httpServer,
		listener:   ln.Listener,
	}
}

// Serve answers requests on the listener until the server is shut down. It returns nil
// after Stop, and the error otherwise.
func (s *Server) Serve() error {
	log.Printf("Starting HTTP server on %s", s.httpServer.Addr)

	var err error
	if s.httpServer.TLSConfig != nil {
		log.Printf("SSL enabled - using certificates: %s", config.SSLCertPath)
		err = s.httpServer.ServeTLS(s.listener, "", "")
	} else {
		log.Printf("Starting HTTP server (no SSL)")
		err = s.httpServer.Serve(s.listener)
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Stop gracefully shuts down the HTTP server
func (s *Server) Stop(ctx context.Context) error {
	log.Println("Shutting down HTTP server...")
	return s.httpServer.Shutdown(ctx)
}
