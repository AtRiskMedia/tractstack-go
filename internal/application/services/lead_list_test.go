package services

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	_ "github.com/mattn/go-sqlite3"
)

// The on-screen list and the CSV download are the same rows in the same order.
func TestListLeadsMatchesTheCSV(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	for _, statement := range []string{
		`CREATE TABLE leads (id TEXT PRIMARY KEY, first_name TEXT, email TEXT, created_at TEXT)`,
		`CREATE TABLE fingerprints (id TEXT PRIMARY KEY, lead_id TEXT)`,
		`CREATE TABLE visits (id TEXT PRIMARY KEY, fingerprint_id TEXT, campaign_id TEXT)`,
		`INSERT INTO leads VALUES ('L1', 'Ada', 'ada@example.com', '2026-12-01 10:00:00'), ('L2', 'Bo', 'bo@example.com', '2026-12-02 10:00:00')`,
		`INSERT INTO fingerprints VALUES ('F1', 'L1')`,
		`INSERT INTO visits VALUES ('V1', 'F1', 'spring')`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	ctx := &tenant.Context{TenantID: "default", Database: &tenant.Database{Conn: db}}
	svc := NewLeadAnalyticsService(nil)

	leads, err := svc.ListLeads(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []LeadRow{
		{ID: "L2", FirstName: "Bo", Email: "bo@example.com", CreatedAt: "2026-12-02 10:00:00", Source: "direct"},
		{ID: "L1", FirstName: "Ada", Email: "ada@example.com", CreatedAt: "2026-12-01 10:00:00", Source: "spring"},
	}
	if len(leads) != len(want) || leads[0] != want[0] || leads[1] != want[1] {
		t.Fatalf("leads = %+v; want %+v", leads, want)
	}

	csv, err := svc.GenerateLeadsCSV(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantCSV := "ID,First Name,Email,Created At,Source\nL2,Bo,bo@example.com,2026-12-02 10:00:00,direct\nL1,Ada,ada@example.com,2026-12-01 10:00:00,spring\n"
	if string(csv) != wantCSV {
		t.Fatalf("csv = %q; want %q", strings.TrimSpace(string(csv)), wantCSV)
	}

	if _, err := db.Exec(`DELETE FROM leads`); err != nil {
		t.Fatal(err)
	}
	if empty, err := svc.ListLeads(ctx); err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("no leads = %v, %v; want an empty list, not null", empty, err)
	}
}
