//go:build fts5

package services

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	_ "github.com/mattn/go-sqlite3"
)

func queryPlan(t *testing.T, db *sql.DB, query string, args ...any) string {
	t.Helper()
	rows, err := db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var details []string
	for rows.Next() {
		var id, parent, notUsed int
		var detail string
		if err := rows.Scan(&id, &parent, &notUsed, &detail); err != nil {
			t.Fatal(err)
		}
		details = append(details, detail)
	}
	return strings.Join(details, "; ")
}

// The warm's count, action and belief queries, as the warming service builds them,
// are served by the three plan 11 indexes on a schema from CreateSchema, instead of
// scanning actions and heldbeliefs (or every row of one verb).
func TestWarmingQueriesUseIndexes(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if err := database.NewTableCreator().CreateSchema(t.Context(), db); err != nil {
		t.Fatalf("schema creation failed: %v", err)
	}

	end := time.Now().UTC()
	start := end.Add(-674 * time.Hour)
	analysis := &EpinetAnalysis{
		BeliefValues:     map[string]map[string]bool{"rate": {"BELIEVES_YES": true}, "trust": {"BELIEVES_YES": true}},
		IdentifyAsValues: map[string]map[string]bool{"who": {"Customer": true}},
		ActionVerbs:      map[string]bool{"PAGEVIEWED": true, "ENTERED": true},
	}
	beliefQuery, beliefArgs := beliefEventsQuery(analysis)

	for _, tc := range []struct {
		name  string
		query string
		args  []any
		index string
	}{
		{"action count", countActionEventsQuery, []any{start, end}, "idx_actions_created_at"},
		{"belief count", countBeliefEventsQuery, []any{start, end}, "idx_heldbeliefs_updated_at"},
		{"action events, one verb", actionEventsQuery(1), []any{start, end, "PAGEVIEWED"}, "idx_actions_verb_created_at"},
		{"action events, two verbs", actionEventsQuery(2), []any{start, end, "PAGEVIEWED", "ENTERED"}, "idx_actions_verb_created_at"},
		{"belief events", beliefQuery, append([]any{start, end}, beliefArgs...), "idx_heldbeliefs_updated_at"},
	} {
		plan := queryPlan(t, db, tc.query, tc.args...)
		if !strings.Contains(plan, tc.index) {
			t.Errorf("%s: plan %q does not use %s", tc.name, plan, tc.index)
		}
		if strings.Contains(plan, "SCAN actions") || strings.Contains(plan, "SCAN heldbeliefs") || strings.Contains(plan, "SCAN hb") {
			t.Errorf("%s: plan %q scans a table", tc.name, plan)
		}
	}
}
