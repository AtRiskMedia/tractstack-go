package services

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

type shippedEmailTemplate struct {
	path     string
	template *EmailTemplate
}

// shippedEmailTemplates loads every template under pkg/emails.
func shippedEmailTemplates(t *testing.T) []shippedEmailTemplate {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "..", "..", "pkg", "emails", "*", "*.json"))
	if err != nil || len(paths) < 8 {
		t.Fatalf("found %d shipped templates (err %v)", len(paths), err)
	}
	var out []shippedEmailTemplate
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var tmpl EmailTemplate
		if err := json.Unmarshal(data, &tmpl); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		out = append(out, shippedEmailTemplate{path: path, template: &tmpl})
	}
	return out
}
