//go:build fts5

package tenant

import (
	"testing"
)

// A tenant left reserved (an initialize that stopped after provisioning) becomes active
// at the next boot: on disk, with its seed content, and with no stale "reserved" context
// cached (A18-7).
func TestPreActivatePersistsActiveAndSeeds(t *testing.T) {
	m, _ := newBootManager(t, true, map[string]string{"r1": "reserved"})
	writeGoodTenant(t, "r1")

	// Boot order (startup.Initialize): migrations, then pre-activation.
	m.RunStartupMigrations()
	if !isCached(m, "r1") {
		t.Fatal("setup: the migration step did not cache the tenant")
	}
	if err := m.PreActivateAllTenants(); err != nil {
		t.Fatal(err)
	}

	onDisk, err := LoadTenantRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if row := onDisk.Tenants["r1"]; row.Status != "active" || row.DatabaseType != "sqlite3" {
		t.Fatalf("tenants.json row %+v, want active on sqlite3", row)
	}
	if got := m.GetDetector().GetTenantStatus("r1"); got != "active" {
		t.Fatalf("published status %q", got)
	}
	if isCached(m, "r1") {
		t.Fatal("the reserved context is still cached")
	}
	ctx, err := m.NewContextFromID("r1")
	if err != nil {
		t.Fatal(err)
	}
	if ctx.Status != "active" {
		t.Fatalf("context status %q", ctx.Status)
	}
	var hello int
	if err := ctx.Database.Conn.QueryRow(`SELECT COUNT(*) FROM storyfragments WHERE slug = 'hello'`).Scan(&hello); err != nil || hello != 1 {
		t.Fatalf("seed content: %d hello pages (%v)", hello, err)
	}

	// The next boot finds it active and leaves it alone.
	if err := m.PreActivateAllTenants(); err != nil {
		t.Fatal(err)
	}
	if got := m.UnavailableTenants(); len(got) != 0 {
		t.Fatalf("unavailable after a second boot: %v", got)
	}
}
