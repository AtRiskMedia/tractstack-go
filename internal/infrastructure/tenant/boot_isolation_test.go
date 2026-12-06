//go:build fts5

package tenant

import (
	"database/sql"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

const goodBrand = `{"ADMIN_EMAIL":"admin@example.com"}`

// newBootManager builds a Manager over a temp backend holding the given registry rows.
// Pooled SQLite connections opened under the backend are closed when the test ends.
func newBootManager(t *testing.T, multiTenant bool, tenants map[string]string) (*Manager, *time.Time) {
	t.Helper()
	backend := useTestBackend(t)
	t.Cleanup(func() { closePoolsUnder(backend) })
	useMultiTenant(t, multiTenant)
	writeTestRegistry(t, tenants)

	m, err := NewManager(quietLogger(t))
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return clock }
	return m, &clock
}

func writeGoodTenant(t *testing.T, tenantID string) {
	t.Helper()
	writeTenantFile(t, tenantID, "env.json", `{}`)
	writeTenantFile(t, tenantID, "brand.json", goodBrand)
}

func requestFor(tenantID string) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/api/v1/health", nil)
	c.Request.Header.Set("X-Tenant-ID", tenantID)
	return c
}

func isCached(m *Manager, tenantID string) bool {
	m.globalMutex.RLock()
	defer m.globalMutex.RUnlock()
	_, ok := m.contexts[tenantID]
	return ok
}

func mainAdminCount(t *testing.T, ctx *Context) int {
	t.Helper()
	var n int
	if err := ctx.Database.Conn.QueryRow(`SELECT COUNT(*) FROM admins WHERE is_main = 1`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func wantUnavailable(t *testing.T, err error, retryAt time.Time) {
	t.Helper()
	if !errors.Is(err, ErrTenantUnavailable) {
		t.Fatalf("want ErrTenantUnavailable, got %v", err)
	}
	var ue *UnavailableError
	if !errors.As(err, &ue) || !ue.RetryAt.Equal(retryAt) {
		t.Fatalf("want retry at %v, got %+v", retryAt, ue)
	}
}

func TestRunStartupMigrationsIsolatesBrokenTenant(t *testing.T) {
	m, _ := newBootManager(t, true, map[string]string{"good": "active", "bad": "active"})
	writeGoodTenant(t, "good")
	writeTenantFile(t, "bad", "env.json", `{`)

	m.RunStartupMigrations()

	ctx, err := m.GetContext(requestFor("good"))
	if err != nil {
		t.Fatalf("good tenant: %v", err)
	}
	if mainAdminCount(t, ctx) != 1 {
		t.Fatal("good tenant has no main admin row")
	}
	if got := m.UnavailableTenants(); len(got) != 1 || got[0] != "bad" {
		t.Fatalf("unavailable = %v, want [bad]", got)
	}
	if isCached(m, "bad") {
		t.Fatal("bad tenant left in the context cache")
	}
	if got := m.AvailableActiveTenants(); len(got) != 1 || got[0] != "good" {
		t.Fatalf("available active = %v, want [good]", got)
	}
}

func TestRunStartupMigrationsEvictsFailedContext(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file modes")
	}
	m, clock := newBootManager(t, false, map[string]string{"default": "active"})
	writeGoodTenant(t, "default")
	dbPath := filepath.Join(pkgconfig.BackendPath, "db", "default", "tractstack.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dbPath, nil, 0o444); err != nil {
		t.Fatal(err)
	}

	m.RunStartupMigrations()

	if isCached(m, "default") {
		t.Fatal("context of a tenant whose schema step failed is still cached")
	}
	_, err := m.GetContext(requestFor("default"))
	wantUnavailable(t, err, clock.Add(unavailableInitialBackoff))
}

func TestRunStartupMigrationsSkipsNonActiveStatuses(t *testing.T) {
	m, _ := newBootManager(t, true, map[string]string{"idle": "inactive", "odd": "archived"})
	// Broken config: had either been processed, it would be in the unavailable set.
	writeTenantFile(t, "idle", "env.json", `{`)
	writeTenantFile(t, "odd", "env.json", `{`)

	m.RunStartupMigrations()

	if got := m.UnavailableTenants(); len(got) != 0 {
		t.Fatalf("skipped statuses were processed: %v", got)
	}
	if isCached(m, "idle") || isCached(m, "odd") {
		t.Fatal("a skipped tenant got a context")
	}
}

func TestPreActivateAllTenantsIsolatesFailure(t *testing.T) {
	m, _ := newBootManager(t, true, map[string]string{"ok": "reserved", "broken": "reserved", "down": "reserved"})
	writeGoodTenant(t, "ok")
	writeTenantFile(t, "broken", "env.json", `{`)
	writeGoodTenant(t, "down")
	// Boot's migration step runs before pre-activation and gives "ok" its schema.
	if err := m.migrateTenant("ok"); err != nil {
		t.Fatal(err)
	}
	// "down" already failed its boot steps: pre-activation must not build it again.
	m.markUnavailable("down", errors.New("schema failed"))

	if err := m.PreActivateAllTenants(); err != nil {
		t.Fatalf("pre-activation returned %v", err)
	}
	got := m.UnavailableTenants()
	if len(got) != 2 || got[0] != "broken" || got[1] != "down" {
		t.Fatalf("unavailable = %v, want [broken down]", got)
	}
	if isCached(m, "broken") || isCached(m, "down") {
		t.Fatal("a failed tenant left a cached context")
	}
	// "ok" passed (it is not in the unavailable set above); pre-activation drops the
	// migration's "reserved" context and caches none of its own (A06-4, A18-7).
	if isCached(m, "ok") {
		t.Fatal("a context was left cached after pre-activation")
	}
}

func TestGetContextUnavailableWithinBackoff(t *testing.T) {
	m, clock := newBootManager(t, false, map[string]string{"default": "active"})
	writeTenantFile(t, "default", "env.json", `{`)
	m.RunStartupMigrations()
	retryAt := clock.Add(unavailableInitialBackoff)

	// Fixing the file does not help inside the window: nothing is read or built.
	writeGoodTenant(t, "default")
	*clock = clock.Add(unavailableInitialBackoff - time.Second)
	_, err := m.GetContext(requestFor("default"))
	wantUnavailable(t, err, retryAt)
	if isCached(m, "default") {
		t.Fatal("a context was built inside the back-off window")
	}
}

func TestGetContextRecoversAfterBackoff(t *testing.T) {
	m, clock := newBootManager(t, false, map[string]string{"default": "active"})
	writeTenantFile(t, "default", "env.json", `{`)
	m.RunStartupMigrations()

	// First retry, still broken: the wait doubles.
	*clock = clock.Add(unavailableInitialBackoff)
	_, err := m.GetContext(requestFor("default"))
	wantUnavailable(t, err, clock.Add(2*unavailableInitialBackoff))

	// Fixed, and after the doubled wait: the boot steps run and the entry is cleared.
	writeGoodTenant(t, "default")
	*clock = clock.Add(2 * unavailableInitialBackoff)
	ctx, err := m.GetContext(requestFor("default"))
	if err != nil {
		t.Fatalf("recovery: %v", err)
	}
	if mainAdminCount(t, ctx) != 1 {
		t.Fatal("recovery did not run the main admin step")
	}
	if len(m.UnavailableTenants()) != 0 {
		t.Fatal("entry not cleared after recovery")
	}
	again, err := m.GetContext(requestFor("default"))
	if err != nil || again != ctx {
		t.Fatalf("next request should get the cached context: %v", err)
	}
}

func TestBackoffDoublesToCap(t *testing.T) {
	m, clock := newBootManager(t, false, map[string]string{"default": "active"})
	var last time.Duration
	for range 10 {
		next := m.markUnavailable("default", errors.New("down"))
		last = next.Sub(*clock)
	}
	if last != unavailableMaxBackoff {
		t.Fatalf("back-off after 10 failures = %v, want %v", last, unavailableMaxBackoff)
	}
}

func TestNewContextFromIDHonoursBackoff(t *testing.T) {
	m, clock := newBootManager(t, true, map[string]string{"bad": "active"})
	writeTenantFile(t, "bad", "env.json", `{`)
	m.RunStartupMigrations()

	_, err := m.NewContextFromID("bad")
	wantUnavailable(t, err, clock.Add(unavailableInitialBackoff))

	writeGoodTenant(t, "bad")
	*clock = clock.Add(unavailableInitialBackoff)
	ctx, err := m.NewContextFromID("bad")
	if err != nil {
		t.Fatalf("after the window: %v", err)
	}
	if mainAdminCount(t, ctx) != 1 {
		t.Fatal("NewContextFromID retry did not run the boot steps")
	}
	if len(m.UnavailableTenants()) != 0 {
		t.Fatal("entry not cleared")
	}
}

// A tenant's boot repairs content rows that point at a missing row before the tenant
// is served.
func TestMigrateTenantRepairsDanglingContent(t *testing.T) {
	m, _ := newBootManager(t, false, map[string]string{"default": "active"})
	writeGoodTenant(t, "default")

	path := filepath.Join(pkgconfig.BackendPath, "db", "default", "tractstack.db")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	loose, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.NewTableCreator().CreateSchema(loose); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO tractstacks (id, title, slug) VALUES ('ts', 'T', 'ts')`,
		`INSERT INTO storyfragments (id, title, slug, tractstack_id, menu_id) VALUES ('sf', 'Page', 'page', 'ts', 'gone-menu')`,
		// Search rows, so the boot does not start a re-index (the test manager has no
		// search service).
		`INSERT INTO pane_content_fts (pane_id, content) VALUES ('p', 'text')`,
		`INSERT INTO storyfragment_metadata_fts (storyfragment_id, content) VALUES ('sf', 'Page')`,
	} {
		if _, err := loose.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := loose.Close(); err != nil {
		t.Fatal(err)
	}

	m.RunStartupMigrations()

	ctx, err := m.GetContext(requestFor("default"))
	if err != nil {
		t.Fatal(err)
	}
	var cleared int
	if err := ctx.Database.Conn.QueryRow(`SELECT COUNT(*) FROM storyfragments WHERE id = 'sf' AND menu_id IS NULL`).Scan(&cleared); err != nil {
		t.Fatal(err)
	}
	if cleared != 1 {
		t.Fatal("the page still points at the deleted menu after boot")
	}
}
