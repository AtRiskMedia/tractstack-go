package services

import (
	"database/sql"
	"encoding/csv"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	_ "github.com/mattn/go-sqlite3"
)

func newLeadListContext(t *testing.T, statements ...string) (*sql.DB, *tenant.Context) {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	for _, statement := range append([]string{
		`CREATE TABLE leads (id TEXT PRIMARY KEY, first_name TEXT, email TEXT, created_at TEXT, contact_persona TEXT NOT NULL DEFAULT 'major')`,
		`CREATE TABLE lead_consents (id TEXT PRIMARY KEY, lead_id TEXT, preference TEXT, source TEXT, note TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE fingerprints (id TEXT PRIMARY KEY, lead_id TEXT)`,
		`CREATE TABLE visits (id TEXT PRIMARY KEY, fingerprint_id TEXT, campaign_id TEXT)`,
	}, statements...) {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	return db, &tenant.Context{TenantID: "default", Database: &tenant.Database{Conn: db}}
}

// The on-screen list and the CSV download are the same rows in the same order: one
// per lead, newest first, however many fingerprints and visits a lead has.
func TestListLeadsMatchesTheCSV(t *testing.T) {
	db, ctx := newLeadListContext(t,
		`INSERT INTO leads (id, first_name, email, created_at) VALUES ('L1', 'Ada', 'ada@example.com', '2026-12-01 10:00:00'), ('L2', 'Bo', 'bo@example.com', '2026-12-02 10:00:00'), ('L3', 'Cy', 'cy@example.com', '2026-12-02 10:00:00')`,
		`INSERT INTO fingerprints VALUES ('F1', 'L1'), ('F2', 'L1')`,
		`INSERT INTO visits VALUES ('V1', 'F1', NULL), ('V2', 'F1', NULL), ('V3', 'F2', NULL)`,
		`INSERT INTO lead_consents (id, lead_id, preference, source) VALUES ('1', 'L1', 'major', 'list'), ('2', 'L1', 'major', 'profile')`,
	)
	svc := NewLeadAnalyticsService(nil)

	leads, err := svc.ListLeads(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []LeadRow{
		{ID: "L2", FirstName: "Bo", Email: "bo@example.com", CreatedAt: "2026-12-02 10:00:00", Preference: "major"},
		{ID: "L3", FirstName: "Cy", Email: "cy@example.com", CreatedAt: "2026-12-02 10:00:00", Preference: "major"},
		{ID: "L1", FirstName: "Ada", Email: "ada@example.com", CreatedAt: "2026-12-01 10:00:00", Preference: "major", JoinedFrom: "list"},
	}
	if !reflect.DeepEqual(leads, want) {
		t.Fatalf("leads = %+v; want %+v", leads, want)
	}

	data, err := svc.GenerateLeadsCSV(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantCSV := "ID,First Name,Email,Created At,Preference,Joined From\nL2,Bo,bo@example.com,2026-12-02 10:00:00,major,\nL3,Cy,cy@example.com,2026-12-02 10:00:00,major,\nL1,Ada,ada@example.com,2026-12-01 10:00:00,major,list\n"
	if string(data) != wantCSV {
		t.Fatalf("csv = %q; want %q", string(data), wantCSV)
	}

	if _, err := db.Exec(`DELETE FROM leads`); err != nil {
		t.Fatal(err)
	}
	if empty, err := svc.ListLeads(ctx); err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("no leads = %v, %v; want an empty list, not null", empty, err)
	}
}

// The CSV survives a spreadsheet: fields with commas, quotes and line breaks stay one
// field each, and a field a spreadsheet would run as a formula is written as text.
func TestGenerateLeadsCSV(t *testing.T) {
	_, ctx := newLeadListContext(t)
	names := []string{
		`=HYPERLINK("x"), "y"`,
		"+1+1",
		"-2",
		"@SUM(A1)",
		"\tcmd",
		"\rcmd",
		"Ann, Lee\nsecond line",
		"Plain",
	}
	for i, name := range names {
		if _, err := ctx.Database.Conn.Exec(`INSERT INTO leads (id, first_name, email, created_at) VALUES (?, ?, ?, ?)`, string(rune('a'+i)), name, "lead@example.com", "2026-12-01 10:00:0"+string(rune('9'-i))); err != nil {
			t.Fatal(err)
		}
	}

	data, err := NewLeadAnalyticsService(nil).GenerateLeadsCSV(ctx)
	if err != nil {
		t.Fatal(err)
	}
	records, err := csv.NewReader(strings.NewReader(string(data))).ReadAll()
	if err != nil {
		t.Fatalf("the CSV does not parse: %v\n%s", err, data)
	}
	if len(records) != len(names)+1 {
		t.Fatalf("%d records; want a header and %d leads", len(records), len(names))
	}
	if !reflect.DeepEqual(records[0], []string{"ID", "First Name", "Email", "Created At", "Preference", "Joined From"}) {
		t.Errorf("header %q", records[0])
	}
	want := []string{
		`'=HYPERLINK("x"), "y"`,
		"'+1+1",
		"'-2",
		"'@SUM(A1)",
		"'\tcmd",
		"'\rcmd",
		"Ann, Lee\nsecond line",
		"Plain",
	}
	for i, record := range records[1:] {
		if len(record) != 6 {
			t.Errorf("record %d has %d fields: %q", i, len(record), record)
			continue
		}
		if record[1] != want[i] {
			t.Errorf("first name %d = %q; want %q", i, record[1], want[i])
		}
		if record[2] != "lead@example.com" {
			t.Errorf("email of record %d = %q; the fields shifted", i, record[2])
		}
	}
}

// A lead count or list that cannot be read is an error, not zero leads.
func TestLeadMetricsReturnsErrors(t *testing.T) {
	db, ctx := newLeadListContext(t, `INSERT INTO leads (id, first_name, email, created_at) VALUES ('L1', 'Ada', 'ada@example.com', '2026-12-01 10:00:00')`)
	svc := NewLeadAnalyticsService(testsupport.QuietLogger(t))
	if metrics, err := svc.ComputeLeadMetrics(ctx); err != nil || metrics.TotalLeads != 1 {
		t.Fatalf("metrics %+v, %v; want 1 lead", metrics, err)
	}

	if _, err := db.Exec(`DROP TABLE leads`); err != nil {
		t.Fatal(err)
	}
	if metrics, err := svc.ComputeLeadMetrics(ctx); err == nil {
		t.Errorf("metrics without the leads table: %+v and no error", metrics)
	}
	if leads, err := svc.ListLeads(ctx); err == nil {
		t.Errorf("list without the leads table: %v and no error", leads)
	}
	if _, err := svc.GenerateLeadsCSV(ctx); err == nil {
		t.Error("CSV without the leads table: no error")
	}
}

// A failed event insert is classed by its cause for the dropped-event log line.
func TestEventStoreFailureCause(t *testing.T) {
	for text, want := range map[string]string{
		"failed to store action event: database is locked":                   "busy",
		"failed to store action event: database is locked (5) (SQLITE_BUSY)": "busy",
		"failed to store belief event: database table is locked":             "busy",
		"failed to store action event: FOREIGN KEY constraint failed":        "other",
		"failed to store action event: sql: database is closed":              "other",
	} {
		if got := eventStoreFailureCause(errors.New(text)); got != want {
			t.Errorf("%q: %s; want %s", text, got, want)
		}
	}
}
