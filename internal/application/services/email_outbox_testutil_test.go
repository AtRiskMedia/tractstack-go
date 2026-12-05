package services

import (
	"encoding/json"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// testEmailOutboxDDL is the email_outbox table for tests that build their schema by
// hand (the full schema needs FTS5); it matches table_creator.go.
const testEmailOutboxDDL = `CREATE TABLE IF NOT EXISTS email_outbox (id TEXT PRIMARY KEY, category TEXT NOT NULL, template_name TEXT NOT NULL, recipients TEXT NOT NULL, data TEXT NOT NULL, status TEXT NOT NULL, attempts INTEGER NOT NULL DEFAULT 0, next_run_at TIMESTAMP NOT NULL, claimed_at TIMESTAMP, sent_at TIMESTAMP, last_error TEXT, created_at TIMESTAMP NOT NULL, updated_at TIMESTAMP NOT NULL)`

// queuedEmail is one outbox row as a test reads it.
type queuedEmail struct {
	ID           string
	TemplateName string
	To           []string
	Data         map[string]any
	Status       string
}

// testOutbox reads a tenant's email_outbox and remembers which rows a test has seen.
type testOutbox struct {
	tenantCtx *tenant.Context
	seen      map[string]bool
}

func (o *testOutbox) unseen(t *testing.T) []queuedEmail {
	t.Helper()
	rows, err := o.tenantCtx.Database.Conn.Query(`SELECT id, template_name, recipients, data, status FROM email_outbox ORDER BY created_at, id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var emails []queuedEmail
	for rows.Next() {
		var e queuedEmail
		var recipients, data string
		if err := rows.Scan(&e.ID, &e.TemplateName, &recipients, &data, &e.Status); err != nil {
			t.Fatal(err)
		}
		if o.seen[e.ID] {
			continue
		}
		if err := json.Unmarshal([]byte(recipients), &e.To); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(data), &e.Data); err != nil {
			t.Fatal(err)
		}
		emails = append(emails, e)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return emails
}
