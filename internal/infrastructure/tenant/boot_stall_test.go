//go:build fts5

package tenant

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	persistence "github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry/tursotest"
)

// newStallManager has a tenant "a-turso" on a Turso stand-in and a tenant "b-local" on
// SQLite. The start waits 200 ms per tenant and a request 100 ms.
func newStallManager(t *testing.T) (*Manager, *tursotest.Server) {
	t.Helper()
	boot, retry, startup, validate := bootStepsWait, retryStepsWait, persistence.StartupTimeout, validateTursoURL
	bootStepsWait, retryStepsWait = 200*time.Millisecond, 100*time.Millisecond
	validateTursoURL = func(string) error { return nil }

	local, err := sql.Open("sqlite3", database.SQLiteDSN(filepath.Join(t.TempDir(), "turso.db")))
	if err != nil {
		t.Fatal(err)
	}
	srv := tursotest.NewOver(t, local)
	m, _ := newBootManager(t, true, map[string]string{"a-turso": "active", "b-local": "active"})
	t.Cleanup(func() {
		srv.Stall("")
		for id := range m.unavailableIDs() { // no boot step may outlive the test's settings
			waitForBootSteps(t, m, id)
		}
		bootStepsWait, retryStepsWait, persistence.StartupTimeout, validateTursoURL = boot, retry, startup, validate
		_ = local.Close()
	})
	writeTenantFile(t, "a-turso", "env.json", `{"TURSO_DATABASE_URL":"`+srv.URL+`","TURSO_AUTH_TOKEN":"test-token","TURSO_ENABLED":true}`)
	writeTenantFile(t, "a-turso", "brand.json", goodBrand)
	// Migrating creates the SQLite file; its schema exists, as on a running site.
	writeGoodTenant(t, "b-local")
	if err := m.migrateTenant("b-local"); err != nil {
		t.Fatal(err)
	}
	return m, srv
}

func (m *Manager) unavailableIDs() map[string]bool {
	ids := map[string]bool{}
	for _, id := range m.UnavailableTenants() {
		ids[id] = true
	}
	return ids
}

func waitForBootSteps(t *testing.T, m *Manager, tenantID string) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); m.bootStepsRunning(tenantID); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the boot steps of %s still run", tenantID)
		}
	}
}

// A tenant whose database does not answer delays the start by the wait and no more, is
// answered as unavailable, and comes up by itself once a retry gets through.
func TestStalledTenantHoldsUpNobody(t *testing.T) {
	m, srv := newStallManager(t)
	persistence.StartupTimeout = 1500 * time.Millisecond
	srv.Stall("*")

	start := time.Now()
	m.RunStartupMigrations()
	if took := time.Since(start); took > time.Second {
		t.Errorf("the start took %v", took)
	}
	if _, err := m.NewContextFromID("b-local"); err != nil {
		t.Errorf("the other tenant: %v", err)
	}

	// While the steps run, requests join them, wait a little and are told to come back.
	start = time.Now()
	_, err := m.NewContextFromID("a-turso")
	var unavailable *UnavailableError
	if !errors.As(err, &unavailable) || !unavailable.RetryAt.Equal(m.now().Add(unavailableInitialBackoff)) {
		t.Errorf("a request during the steps = %v, want a retry in %v", err, unavailableInitialBackoff)
	}
	if took := time.Since(start); took > 700*time.Millisecond {
		t.Errorf("the request waited %v", took)
	}

	waitForBootSteps(t, m, "a-turso")
	if n := len(srv.Seen()); n != 1 {
		t.Errorf("%d requests reached the database, want the one schema request", n)
	}
	if _, err := m.NewContextFromID("a-turso"); !errors.Is(err, ErrTenantUnavailable) || len(srv.Seen()) != 1 {
		t.Errorf("inside the back-off = %v after %d requests", err, len(srv.Seen()))
	}

	srv.Stall("")
	persistence.StartupTimeout = time.Minute
	later := m.now().Add(unavailableInitialBackoff)
	m.now = func() time.Time { return later }
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err = m.NewContextFromID("a-turso"); err == nil {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("the tenant did not come back: %v", err)
		}
	}
}

// Boot steps that take longer than the start waits, as a first index build on a large
// table does, go on and finish without another request.
func TestSlowBootStepsFinishInTheBackground(t *testing.T) {
	m, srv := newStallManager(t)
	srv.Latency(60 * time.Millisecond) // 8 requests: longer than the wait of 200 ms
	query := persistence.QueryTimeout
	persistence.QueryTimeout = 100 * time.Millisecond // the limit of a request does not apply
	t.Cleanup(func() { persistence.QueryTimeout = query })

	m.RunStartupMigrations()
	if !m.bootStepsRunning("a-turso") {
		t.Fatal("the boot steps ended within the wait: the test proves nothing")
	}
	if isCached(m, "a-turso") {
		t.Error("a context is served before its boot steps passed")
	}
	waitForBootSteps(t, m, "a-turso")
	if got := m.UnavailableTenants(); len(got) != 0 {
		t.Errorf("unavailable = %v, want none", got)
	}
	if _, err := m.NewContextFromID("a-turso"); err != nil {
		t.Errorf("after its boot steps: %v", err)
	}
}

// A reload waits for running boot steps, so that they cannot put the old context back
// after it.
func TestReloadWaitsForBootSteps(t *testing.T) {
	m, srv := newStallManager(t)
	srv.Latency(60 * time.Millisecond)
	m.RunStartupMigrations()
	m.ReloadTenant("a-turso")
	if m.bootStepsRunning("a-turso") && isCached(m, "a-turso") {
		t.Error("the reload ran while the boot steps were running")
	}
	waitForBootSteps(t, m, "a-turso")
	if isCached(m, "a-turso") {
		t.Error("the context from before the reload is cached")
	}
}

// A panic in the boot steps counts as a failure and frees the tenant for a retry.
func TestPanicInBootStepsIsAFailure(t *testing.T) {
	m, _ := newStallManager(t)
	validateTursoURL = func(string) error { panic("boom") }
	m.RunStartupMigrations()
	waitForBootSteps(t, m, "a-turso")
	_, err := m.NewContextFromID("a-turso")
	wantUnavailable(t, err, m.now().Add(unavailableInitialBackoff))
}
