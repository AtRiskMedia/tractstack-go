//go:build fts5

package services

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	_ "github.com/mattn/go-sqlite3"
)

// On the full schema the known-visitors query searches idx_fingerprints_lead_id
// instead of scanning fingerprints, and returns only the visitors linked to a lead.
func TestKnownVisitorsQueryUsesIndex(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if err := database.NewTableCreator().CreateSchema(t.Context(), db); err != nil {
		t.Fatalf("schema creation failed: %v", err)
	}

	plan := queryPlan(t, db, knownVisitorsQuery)
	if !strings.Contains(plan, "SEARCH fingerprints") || !strings.Contains(plan, "idx_fingerprints_lead_id") {
		t.Errorf("plan %q does not search idx_fingerprints_lead_id", plan)
	}

	for _, stmt := range []string{
		`INSERT INTO leads (id, first_name, email, password_hash, contact_persona) VALUES ('lead', 'Ada', 'ada@example.com', 'x', 'major')`,
		`INSERT INTO fingerprints (id, lead_id) VALUES ('anonymous', NULL), ('known', 'lead')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	var ids string
	if err := db.QueryRow(`SELECT group_concat(id) FROM (` + knownVisitorsQuery + `)`).Scan(&ids); err != nil {
		t.Fatal(err)
	}
	if ids != "known" {
		t.Errorf("known visitors = %q, want known", ids)
	}
}
