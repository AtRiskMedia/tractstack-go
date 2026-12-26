package services

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/mattn/go-sqlite3"
)

func TestWriteContentExportHoldsContentAndNoSecrets(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	stmts := []string{
		`CREATE TABLE tractstacks (id TEXT PRIMARY KEY, title TEXT, slug TEXT, social_image_path TEXT)`,
		`CREATE TABLE storyfragments (id TEXT PRIMARY KEY, title TEXT, slug TEXT, social_image_path TEXT, tailwind_background_colour TEXT, created TIMESTAMP, changed TIMESTAMP, menu_id TEXT, tractstack_id TEXT, is_published BOOLEAN NOT NULL DEFAULT 1)`,
		`CREATE TABLE storyfragment_panes (id TEXT PRIMARY KEY, storyfragment_id TEXT, pane_id TEXT, weight INTEGER)`,
		`CREATE TABLE panes (id TEXT PRIMARY KEY, title TEXT, slug TEXT, created TIMESTAMP, changed TIMESTAMP, markdown_id TEXT, options_payload TEXT, is_context_pane BOOLEAN, pane_type TEXT)`,
		`CREATE TABLE markdowns (id TEXT PRIMARY KEY, body TEXT)`,
		`CREATE TABLE menus (id TEXT PRIMARY KEY, title TEXT, theme TEXT, options_payload TEXT)`,
		// A secret-bearing column added to a content table must not be exported.
		`CREATE TABLE resources (id TEXT PRIMARY KEY, title TEXT, slug TEXT, category_slug TEXT, oneliner TEXT, options_payload TEXT, action_lisp TEXT, api_secret TEXT)`,
		`CREATE TABLE beliefs (id TEXT PRIMARY KEY, title TEXT, slug TEXT, scale TEXT, custom_values TEXT)`,
		`CREATE TABLE epinets (id TEXT PRIMARY KEY, title TEXT, options_payload TEXT)`,
		`CREATE TABLE files (id TEXT PRIMARY KEY, filename TEXT, alt_description TEXT, url TEXT, src_set TEXT)`,
		`CREATE TABLE file_panes (id TEXT PRIMARY KEY, file_id TEXT, pane_id TEXT)`,
		`CREATE TABLE files_resource (id TEXT PRIMARY KEY, resource_id TEXT, file_id TEXT)`,
		`CREATE TABLE file_resources (id TEXT PRIMARY KEY, file_id TEXT, resource_id TEXT)`,
		`CREATE TABLE redirects (from_slug TEXT PRIMARY KEY, to_slug TEXT, created_at TIMESTAMP)`,
		`CREATE TABLE admins (id TEXT PRIMARY KEY, email TEXT, password_hash TEXT)`,
		`CREATE TABLE leads (id TEXT PRIMARY KEY, email TEXT, passcode_hash TEXT)`,
		`CREATE TABLE visits (id TEXT PRIMARY KEY, fingerprint_id TEXT)`,
		`CREATE TABLE actions (id TEXT PRIMARY KEY, verb TEXT)`,
		`INSERT INTO panes VALUES ('p1', 'Hello "pane"', 'hello', '2026-01-01', NULL, 'm1', '{}', 0, 'pane')`,
		`INSERT INTO markdowns VALUES ('m1', 'Body text')`,
		`INSERT INTO resources VALUES ('r1', 'Res', 'res', NULL, 'one', '{}', NULL, 'SECRET-RESOURCE-COLUMN')`,
		`INSERT INTO redirects VALUES ('old', 'new', '2026-01-01')`,
		`INSERT INTO admins VALUES ('a1', 'admin@example.com', 'SECRET-PASSWORD-HASH')`,
		`INSERT INTO leads VALUES ('l1', 'lead@example.com', 'SECRET-LEAD-HASH')`,
		`INSERT INTO visits VALUES ('v1', 'SECRET-VISIT')`,
		`INSERT INTO actions VALUES ('x1', 'SECRET-ANALYTICS')`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}

	configDir := t.TempDir()
	files := map[string]string{
		"brand.json":          `{"SITE_URL":"https://example.com"}`,
		"knownResources.json": `{}`,
		"env.json":            `{"TURSO_TOKEN":"SECRET-ENV-TOKEN","JWT_SECRET":"SECRET-JWT"}`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(configDir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var buf bytes.Buffer
	if err := WriteContentExport(&buf, db, configDir); err != nil {
		t.Fatalf("WriteContentExport: %v", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("not a zip: %v", err)
	}
	var all strings.Builder
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(f.Name, "content/") {
			var rows []map[string]any
			if err := json.Unmarshal(data, &rows); err != nil {
				t.Errorf("%s is not a JSON array: %v", f.Name, err)
			}
		}
		all.Write(data)
	}

	for _, want := range []string{"content/panes.json", "content/markdowns.json", "content/redirects.json", "settings/brand.json", "settings/knownResources.json"} {
		if !names[want] {
			t.Errorf("missing %s", want)
		}
	}
	for name := range names {
		for _, banned := range []string{"env.json", "admins", "leads", "visits", "actions"} {
			if strings.Contains(name, banned) {
				t.Errorf("export holds %s", name)
			}
		}
	}
	out := all.String()
	for _, secret := range []string{"SECRET-", "password_hash", "api_secret", "admin@example.com", "lead@example.com"} {
		if strings.Contains(out, secret) {
			t.Errorf("export contains %q", secret)
		}
	}
	for _, want := range []string{`Hello \"pane\"`, "Body text", `"to_slug":"new"`, "https://example.com"} {
		if !strings.Contains(out, want) {
			t.Errorf("export is missing %q", want)
		}
	}
}
