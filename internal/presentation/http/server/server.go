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
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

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

// certCheckInterval is how often, at most, a handshake looks at the certificate files.
var certCheckInterval = 10 * time.Second

// certReloader serves the certificate pair from two files and follows them: when a
// renewal replaces the files, the next handshake serves the new pair, with no restart.
type certReloader struct {
	certPath, keyPath string

	mu        sync.Mutex
	cert      *tls.Certificate
	certStamp fileStamp
	keyStamp  fileStamp
	checked   time.Time
}

// fileStamp tells one version of a file from the next.
type fileStamp struct {
	modTime time.Time
	size    int64
}

func stampOf(path string) (fileStamp, error) {
	info, err := os.Stat(path)
	if err != nil {
		return fileStamp{}, err
	}
	return fileStamp{modTime: info.ModTime(), size: info.Size()}, nil
}

// newCertReloader loads the pair once; a pair that cannot be loaded is an error.
func newCertReloader(certPath, keyPath string) (*certReloader, error) {
	r := &certReloader{certPath: certPath, keyPath: keyPath}
	if err := r.load(); err != nil {
		return nil, err
	}
	r.checked = time.Now()
	return r, nil
}

// load reads the pair and keeps it with the stamps of the files it came from. The
// stamps are taken first: a file replaced during the read is seen as changed next time.
func (r *certReloader) load() error {
	certStamp, err := stampOf(r.certPath)
	if err != nil {
		return err
	}
	keyStamp, err := stampOf(r.keyPath)
	if err != nil {
		return err
	}
	cert, err := tls.LoadX509KeyPair(r.certPath, r.keyPath)
	if err != nil {
		return err
	}
	r.cert, r.certStamp, r.keyStamp = &cert, certStamp, keyStamp
	return nil
}

// GetCertificate is tls.Config.GetCertificate. When either file has changed it loads
// the pair again. A pair that does not load (a renewal caught between its two files, a
// file missing) leaves the certificate in use, and the files are looked at again later.
func (r *certReloader) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if time.Since(r.checked) >= certCheckInterval {
		r.checked = time.Now()
		certStamp, certErr := stampOf(r.certPath)
		keyStamp, keyErr := stampOf(r.keyPath)
		if certErr != nil || keyErr != nil || certStamp != r.certStamp || keyStamp != r.keyStamp {
			if err := r.load(); err != nil {
				log.Printf("SSL certificate %s changed but could not be loaded, keeping the one in use: %v", r.certPath, err)
			} else {
				log.Printf("SSL certificate %s reloaded", r.certPath)
			}
		}
	}
	return r.cert, nil
}

// certPicker chooses the certificate pair by the name the client asked for. The
// install has one pair. A tenant of a multi-tenant install that has a domain of its own
// has a pair of its own, in tenants/<tenant>/ beside the install's (t8k-domains.sh and
// the certificate hook put it there).
type certPicker struct {
	install *certReloader
	// tenantsDir holds one folder per tenant with a pair of its own.
	tenantsDir string

	mu sync.Mutex
	// tenantFor names the tenant a host is registered to, or "". Nil until the server
	// is built: the port is bound before the tenant registry is read.
	tenantFor func(host string) string
	tenants   map[string]*certReloader
}

var tenantFolderName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// GetCertificate is tls.Config.GetCertificate. A tenant's pair is served only for a
// name that tenant is registered under and that the pair's certificate holds; every
// other name, and no name, gets the install's pair, as before there were tenant pairs.
func (p *certPicker) GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	name := ""
	if hello != nil {
		name = strings.ToLower(hello.ServerName)
	}
	if name != "" {
		if reloader := p.tenantReloader(name); reloader != nil {
			cert, err := reloader.GetCertificate(hello)
			if err == nil && cert != nil && cert.Leaf != nil && cert.Leaf.VerifyHostname(name) == nil {
				return cert, nil
			}
		}
	}
	return p.install.GetCertificate(hello)
}

// tenantReloader returns the reloader of the pair of the tenant that name is registered
// to, made on first use, or nil when there is no such tenant or it has no pair that loads.
func (p *certPicker) tenantReloader(name string) *certReloader {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.tenantFor == nil {
		return nil
	}
	tenantID := p.tenantFor(name)
	if !tenantFolderName.MatchString(tenantID) {
		return nil
	}
	if reloader, ok := p.tenants[tenantID]; ok {
		return reloader
	}
	dir := filepath.Join(p.tenantsDir, tenantID)
	reloader, err := newCertReloader(filepath.Join(dir, filepath.Base(p.install.certPath)), filepath.Join(dir, filepath.Base(p.install.keyPath)))
	if err != nil {
		// No pair yet, or one that does not load: asked again at the next handshake.
		return nil
	}
	if p.tenants == nil {
		p.tenants = map[string]*certReloader{}
	}
	p.tenants[tenantID] = reloader
	return reloader
}

// Listener is a bound socket, with the TLS certificate already loaded when SSL is on.
type Listener struct {
	net.Listener
	tlsConfig *tls.Config
	picker    *certPicker
}

// SetTenantResolver tells the listener how to find the tenant a host is registered to,
// once the tenant registry is read. Until then, and without SSL, every name gets the
// install's certificate.
func (l *Listener) SetTenantResolver(tenantFor func(host string) string) {
	if l.picker == nil {
		return
	}
	l.picker.mu.Lock()
	l.picker.tenantFor = tenantFor
	l.picker.mu.Unlock()
}

// Listen binds the server address and, when SSL is on, loads the certificate pair, so a
// port already in use, a bad address or a bad certificate fails here, before any tenant
// work starts. SSL on with either path empty is an error, not plain HTTP.
func Listen(addr string) (*Listener, error) {
	var tlsConfig *tls.Config
	var picker *certPicker
	if config.SSLEnabled {
		if config.SSLCertPath == "" || config.SSLKeyPath == "" {
			return nil, errors.New("SSL_ENABLED is true but SSL_CERT_PATH or SSL_KEY_PATH is empty")
		}
		reloader, err := newCertReloader(config.SSLCertPath, config.SSLKeyPath)
		if err != nil {
			return nil, fmt.Errorf("failed to load SSL certificate %s: %w", config.SSLCertPath, err)
		}
		picker = &certPicker{install: reloader, tenantsDir: filepath.Join(filepath.Dir(config.SSLCertPath), "tenants")}
		tlsConfig = &tls.Config{GetCertificate: picker.GetCertificate}
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("failed to listen on %s: %w", addr, err)
	}
	return &Listener{Listener: ln, tlsConfig: tlsConfig, picker: picker}, nil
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
	if container != nil && container.TenantManager != nil {
		detector := container.TenantManager.GetDetector()
		ln.SetTenantResolver(func(host string) string {
			tenantID, err := detector.ResolveTenantByDomain(host)
			if err != nil {
				return ""
			}
			return tenantID
		})
	}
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
