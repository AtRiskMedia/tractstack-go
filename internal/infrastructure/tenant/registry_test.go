package tenant

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"

	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
)

// useTestBackend points the backend at a fresh temp dir for one test.
func useTestBackend(t *testing.T) string {
	t.Helper()
	previous := pkgconfig.BackendPath
	pkgconfig.BackendPath = t.TempDir()
	t.Cleanup(func() { pkgconfig.BackendPath = previous })
	return pkgconfig.BackendPath
}

// useMultiTenant sets config.EnableMultiTenant, which the detector reads, for one test.
func useMultiTenant(t *testing.T, enabled bool) {
	t.Helper()
	previous := pkgconfig.EnableMultiTenant
	pkgconfig.EnableMultiTenant = enabled
	t.Cleanup(func() { pkgconfig.EnableMultiTenant = previous })
}

func writeRawRegistry(t *testing.T, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(registryPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(registryPath(), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeTestRegistry(t *testing.T, tenants map[string]string) {
	t.Helper()
	registry := &Registry{Tenants: make(map[string]Info)}
	for id, status := range tenants {
		registry.Tenants[id] = Info{TenantID: id, Domains: []string{"*"}, Status: status}
	}
	data, err := json.MarshalIndent(registry, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	writeRawRegistry(t, string(data))
}

func writeTenantFile(t *testing.T, tenantID, name, content string) {
	t.Helper()
	dir := filepath.Join(pkgconfig.BackendPath, "config", tenantID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readRegistryFile(t *testing.T) *Registry {
	t.Helper()
	registry, err := LoadTenantRegistry()
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func TestLoadTenantRegistryMissingDoesNotCreate(t *testing.T) {
	useTestBackend(t)
	if _, err := LoadTenantRegistry(); !errors.Is(err, ErrRegistryMissing) {
		t.Fatalf("want ErrRegistryMissing, got %v", err)
	}
	if _, err := os.Stat(registryPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the read path created the registry: %v", err)
	}
}

func TestLoadTenantRegistryTruncatedReturnsError(t *testing.T) {
	useTestBackend(t)
	for _, content := range []string{"", `{"tenants": {"default": {"tenantId": "def`} {
		writeRawRegistry(t, content)
		if _, err := LoadTenantRegistry(); err == nil || errors.Is(err, ErrRegistryMissing) {
			t.Fatalf("content %q: want a parse error, got %v", content, err)
		}
	}
}

func TestLoadTenantRegistryNilMapInitialised(t *testing.T) {
	useTestBackend(t)
	for _, content := range []string{`{}`, `{"tenants":null}`} {
		writeRawRegistry(t, content)
		registry, err := LoadTenantRegistry()
		if err != nil {
			t.Fatalf("content %q: %v", content, err)
		}
		if registry.Tenants == nil {
			t.Fatalf("content %q: nil tenants map", content)
		}
		registry.Tenants["x"] = Info{} // must not panic
	}
}

func TestNewManagerReturnsErrorOnBadRegistry(t *testing.T) {
	useTestBackend(t)
	if _, err := NewManager(testsupport.QuietLogger(t)); err == nil {
		t.Fatal("missing registry: want an error")
	}
	writeRawRegistry(t, `{"tenants": {`)
	if _, err := NewManager(testsupport.QuietLogger(t)); err == nil {
		t.Fatal("truncated registry: want an error")
	}
}

func TestEnsureTenantRegistryFreshInstallSeedsDefault(t *testing.T) {
	useTestBackend(t)
	// The installer creates config/default/ and its whitelist before the first boot.
	writeTenantFile(t, "default", "tailwindWhitelist.json", `{"safelist":[]}`)

	registry, err := EnsureTenantRegistry()
	if err != nil {
		t.Fatal(err)
	}
	onDisk := readRegistryFile(t)
	for _, r := range []*Registry{registry, onDisk} {
		info, ok := r.Tenants["default"]
		if len(r.Tenants) != 1 || !ok || info.Status != "inactive" {
			t.Fatalf("want default-only inactive registry, got %+v", r.Tenants)
		}
	}

	// An existing registry with tenants is returned as is.
	writeTestRegistry(t, map[string]string{"default": "active"})
	registry, err = EnsureTenantRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if registry.Tenants["default"].Status != "active" {
		t.Fatalf("existing registry was replaced: %+v", registry.Tenants)
	}
}

// The fresh-install seed registers no domain: "*" means nothing to the origin rule, so
// it is not written.
func TestEnsureTenantRegistrySeedsNoWildcard(t *testing.T) {
	useTestBackend(t)
	registry, err := EnsureTenantRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []*Registry{registry, readRegistryFile(t)} {
		if domains := r.Tenants["default"].Domains; len(domains) != 0 {
			t.Fatalf("seeded default domains %q; want none", domains)
		}
	}
}

func TestEnsureTenantRegistryRefusesWhenTenantConfigExists(t *testing.T) {
	cases := map[string]func(t *testing.T){
		"missing file": func(t *testing.T) {},
		"empty map":    func(t *testing.T) { writeRawRegistry(t, `{"tenants":{}}`) },
		"null map":     func(t *testing.T) { writeRawRegistry(t, `{"tenants":null}`) },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			useTestBackend(t)
			writeTenantFile(t, "default", "env.json", `{}`)
			writeTenantFile(t, "t8k", "env.json", `{}`) // never counted as a tenant
			setup(t)
			before, _ := os.ReadFile(registryPath())

			_, err := EnsureTenantRegistry()
			if err == nil {
				t.Fatal("want an error")
			}
			if !strings.Contains(err.Error(), "default") || strings.Contains(err.Error(), "t8k,") {
				t.Fatalf("error should name default only: %v", err)
			}
			after, _ := os.ReadFile(registryPath())
			if string(before) != string(after) {
				t.Fatalf("registry was written: %q -> %q", before, after)
			}
		})
	}
}

func TestUpdateRegistryConcurrentKeepsAllRows(t *testing.T) {
	useTestBackend(t)
	writeTestRegistry(t, map[string]string{"default": "active"})
	detector, err := NewDetector(testsupport.QuietLogger(t))
	if err != nil {
		t.Fatal(err)
	}

	const writers = 20
	stop := make(chan struct{})
	var readers sync.WaitGroup
	for range 4 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				_ = detector.GetTenantStatus("default")
				for range detector.GetRegistry().Tenants {
				}
			}
		}()
	}

	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for i := range writers {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			registry, err := UpdateRegistry(func(r *Registry) error {
				r.Tenants[id] = Info{TenantID: id, Domains: []string{id + ".example"}, Status: "reserved"}
				return nil
			})
			if err == nil {
				detector.SetRegistry(registry)
			}
			errs <- err
		}(fmt.Sprintf("t%02d", i))
	}
	wg.Wait()
	close(stop)
	readers.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}

	registry := readRegistryFile(t)
	if len(registry.Tenants) != writers+1 {
		t.Fatalf("want %d rows, got %d: %v", writers+1, len(registry.Tenants), registry.Tenants)
	}
	data, err := os.ReadFile(registryPath())
	if err != nil {
		t.Fatal(err)
	}
	// The SaaS backup script greps this exact format.
	if !strings.Contains(string(data), `"tenantId": "t00"`) {
		t.Fatalf("registry is not indented JSON: %s", data)
	}
	entries, _ := os.ReadDir(filepath.Dir(registryPath()))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("temp file left: %s", e.Name())
		}
	}
}

func TestUpdateRegistryMissingFileIsError(t *testing.T) {
	useTestBackend(t)
	if _, err := UpdateRegistry(func(*Registry) error { return nil }); !errors.Is(err, ErrRegistryMissing) {
		t.Fatalf("want ErrRegistryMissing, got %v", err)
	}
}
