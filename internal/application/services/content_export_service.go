package services

import (
	"archive/zip"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// exportTable names one content table and the columns the export reads from it. The
// columns are listed, not selected with *, so a column added later is left out until
// someone decides it belongs in an export.
type exportTable struct {
	name    string
	columns []string
}

// contentExportTables is the whole of what the export reads from the database: content
// only. Admins, tokens, visitors, leads, sessions, analytics and sales are not listed and
// so cannot appear.
var contentExportTables = []exportTable{
	{"tractstacks", []string{"id", "title", "slug", "social_image_path"}},
	{"storyfragments", []string{"id", "title", "slug", "social_image_path", "tailwind_background_colour", "created", "changed", "menu_id", "tractstack_id", "is_published"}},
	{"storyfragment_panes", []string{"id", "storyfragment_id", "pane_id", "weight"}},
	{"panes", []string{"id", "title", "slug", "created", "changed", "markdown_id", "options_payload", "is_context_pane", "pane_type"}},
	{"markdowns", []string{"id", "body"}},
	{"menus", []string{"id", "title", "theme", "options_payload"}},
	{"resources", []string{"id", "title", "slug", "category_slug", "oneliner", "options_payload", "action_lisp"}},
	{"beliefs", []string{"id", "title", "slug", "scale", "custom_values"}},
	{"epinets", []string{"id", "title", "options_payload"}},
	{"files", []string{"id", "filename", "alt_description", "url", "src_set"}},
	{"file_panes", []string{"id", "file_id", "pane_id"}},
	{"files_resource", []string{"id", "resource_id", "file_id"}},
	{"file_resources", []string{"id", "file_id", "resource_id"}},
	{"redirects", []string{"from_slug", "to_slug", "created_at"}},
}

// contentExportConfigFiles are the site settings files copied into the export. env.json,
// which holds keys, is not one of them.
var contentExportConfigFiles = []string{"brand.json", "knownResources.json", "designLibrary.json"}

// WriteContentExport writes a zip of the site's content to w: one JSON array per content
// table, written row by row, and the settings files found in configDir. Media files are
// not included.
func WriteContentExport(w io.Writer, db *sql.DB, configDir string) error {
	zw := zip.NewWriter(w)
	for _, t := range contentExportTables {
		if err := writeExportTable(zw, db, t); err != nil {
			return err
		}
	}
	for _, name := range contentExportConfigFiles {
		if err := writeExportConfigFile(zw, configDir, name); err != nil {
			return err
		}
	}
	return zw.Close()
}

func writeExportTable(zw *zip.Writer, db *sql.DB, t exportTable) error {
	rows, err := db.Query(fmt.Sprintf("SELECT %s FROM %s", strings.Join(t.columns, ", "), t.name))
	if err != nil {
		return fmt.Errorf("export %s: %w", t.name, err)
	}
	defer rows.Close()

	f, err := zw.Create("content/" + t.name + ".json")
	if err != nil {
		return err
	}
	if _, err := io.WriteString(f, "["); err != nil {
		return err
	}
	values := make([]any, len(t.columns))
	pointers := make([]any, len(t.columns))
	for i := range values {
		pointers[i] = &values[i]
	}
	enc := json.NewEncoder(f)
	first := true
	for rows.Next() {
		if err := rows.Scan(pointers...); err != nil {
			return fmt.Errorf("export %s: %w", t.name, err)
		}
		row := make(map[string]any, len(t.columns))
		for i, col := range t.columns {
			if b, ok := values[i].([]byte); ok {
				row[col] = string(b)
			} else {
				row[col] = values[i]
			}
		}
		if !first {
			if _, err := io.WriteString(f, ","); err != nil {
				return err
			}
		}
		first = false
		if err := enc.Encode(row); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("export %s: %w", t.name, err)
	}
	_, err = io.WriteString(f, "]\n")
	return err
}

func writeExportConfigFile(zw *zip.Writer, configDir, name string) error {
	src, err := os.Open(filepath.Join(configDir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := zw.Create("settings/" + name)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	return err
}
