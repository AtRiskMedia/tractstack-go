//go:build fts5

package database

import (
	"database/sql"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry/tursotest"
)

// The whole schema is one request on Turso, can run again, and after a failure half way
// the next run makes the rest.
func TestCreateSchemaIsOneRequest(t *testing.T) {
	local, err := sql.Open("sqlite3", SQLiteDSN(filepath.Join(t.TempDir(), "tractstack.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = local.Close() })
	srv := tursotest.NewOver(t, local)
	connector, err := tursoretry.NewConnector(srv.URL, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	turso := sql.OpenDB(connector)
	t.Cleanup(func() { _ = turso.Close() })

	// A view in the place of a table makes the statements on it fail.
	if _, err := local.Exec(`CREATE VIEW actions AS SELECT 1 AS id`); err != nil {
		t.Fatal(err)
	}
	if err := NewTableCreator().CreateSchema(t.Context(), turso); err == nil || !strings.Contains(err.Error(), "schema batch") {
		t.Fatalf("schema over a view = %v, want an error", err)
	}
	if _, err := local.Exec(`DROP VIEW actions`); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		srv.Forget()
		if err := NewTableCreator().CreateSchema(t.Context(), turso); err != nil {
			t.Fatal(err)
		}
		if n := len(srv.Seen()); n != 1 {
			t.Errorf("the schema took %d requests, want 1", n)
		}
	}

	named := regexp.MustCompile(`(?i)IF NOT EXISTS (\w+)`)
	for _, statement := range slices.Concat(tables, indexes) {
		name := named.FindStringSubmatch(statement)[1]
		var n int
		if err := local.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name = ?`, name).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s: found %d, %v", name, n, err)
		}
	}
}
