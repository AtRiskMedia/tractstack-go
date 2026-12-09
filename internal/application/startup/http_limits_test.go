package startup

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// Both ways the program opens databases set the HTTP limits first: the server and
// --rebuild-fts. Each is run on a backend whose registry is missing, so it stops there.
func TestBothEntryPointsLimitHTTP(t *testing.T) {
	backend, port, address := config.BackendPath, config.Port, config.BindAddress
	transport := http.DefaultTransport.(*http.Transport)
	timeout, http2 := http.DefaultClient.Timeout, transport.HTTP2
	t.Cleanup(func() {
		config.BackendPath, config.Port, config.BindAddress = backend, port, address
		http.DefaultClient.Timeout, transport.HTTP2 = timeout, http2
	})
	config.BackendPath, config.Port, config.BindAddress = t.TempDir(), "0", "127.0.0.1"
	// A tenant without a registry: the server refuses to make a new one.
	tenant := filepath.Join(config.BackendPath, "config", "default")
	if err := os.MkdirAll(tenant, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tenant, "env.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}

	for name, run := range map[string]func() error{"the server": Initialize, "--rebuild-fts": RebuildFTS} {
		http.DefaultClient.Timeout, transport.HTTP2 = 0, nil
		if err := run(); err == nil {
			t.Fatalf("%s started without a registry", name)
		}
		if http.DefaultClient.Timeout != database.StartupTimeout {
			t.Errorf("%s: client timeout = %v, want the longest database deadline, %v", name, http.DefaultClient.Timeout, database.StartupTimeout)
		}
		if c := transport.HTTP2; c == nil || c.SendPingTimeout <= 0 || c.PingTimeout <= 0 || c.SendPingTimeout+c.PingTimeout > database.QueryTimeout {
			t.Errorf("%s: HTTP/2 limits = %+v, want a dead connection dropped within %v", name, c, database.QueryTimeout)
		}
	}
}
