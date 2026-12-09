//go:build fts5

package startup

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// The command rebuilds every active tenant, carries on after one that fails and names it.
func TestRebuildFTSCoversActiveTenants(t *testing.T) {
	previous := config.BackendPath
	config.BackendPath = t.TempDir()
	t.Cleanup(func() { config.BackendPath = previous })
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(config.BackendPath, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("config/t8k/tenants.json", `{"tenants":{
		"bad":{"tenantId":"bad","status":"active"},
		"good":{"tenantId":"good","status":"active"},
		"off":{"tenantId":"off","status":"inactive"}}}`)
	dbs := map[string]*sql.DB{}
	for _, id := range []string{"bad", "good", "off"} {
		write("config/"+id+"/env.json", `{}`)
		write("config/"+id+"/brand.json", `{"ADMIN_EMAIL":"admin@example.com"}`)
		write("db/"+id+"/tractstack.db", "")
		db, err := sql.Open("sqlite3", database.SQLiteDSN(filepath.Join(config.BackendPath, "db", id, "tractstack.db")))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if id != "bad" {
			if err := database.NewTableCreator().CreateSchema(t.Context(), db); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`INSERT INTO resources (id, title, slug, oneliner, options_payload) VALUES ('r', 'R', 'r', '', '{"body":"walrus"}')`); err != nil {
				t.Fatal(err)
			}
		}
		dbs[id] = db
	}

	err := RebuildFTS()
	if err == nil || !strings.Contains(err.Error(), "tenant bad") || strings.Contains(err.Error(), "tenant good") {
		t.Errorf("err = %v, want one that names only the tenant bad", err)
	}
	for id, want := range map[string]int{"good": 1, "off": 0} {
		var rows int
		if err := dbs[id].QueryRow(`SELECT COUNT(*) FROM resource_body_fts WHERE content = 'walrus'`).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		if rows != want {
			t.Errorf("tenant %s has %d search rows, want %d", id, rows, want)
		}
	}
}
