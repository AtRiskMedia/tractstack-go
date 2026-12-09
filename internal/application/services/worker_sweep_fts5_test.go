//go:build fts5

package services

import (
	"strings"
	"testing"
	"time"
)

// The sweeps of the email and Shopify webhook workers send no write while nothing is
// stuck, and a connection Turso closed since the last sweep is no error. What is stuck is
// returned to the queue all the same.
func TestSweepSurvivesClosedConnection(t *testing.T) {
	o := newOutboxTestSite(t)
	lossy := behindTurso(t, o.tenantCtx)
	hourAgo := o.now.Add(-time.Hour)
	for name, sweep := range map[string]struct {
		run    func() (int, error)
		insert string
		read   string
	}{
		"emails": {
			run: func() (int, error) {
				return o.tenantCtx.EmailOutboxRepo().ResetStaleSending(workerTestTenant, o.now.Add(-emailOutboxStaleSending), emailOutboxMaxAttempts, o.now)
			},
			insert: `INSERT INTO email_outbox (id, category, template_name, recipients, data, status, attempts, next_run_at, claimed_at, created_at, updated_at) VALUES (?, 'system', 'x', '[]', '{}', 'sending', 1, ?, ?, ?, ?)`,
			read:   `SELECT status FROM email_outbox WHERE id = ?`,
		},
		"webhooks": {
			run: func() (int, error) {
				return o.tenantCtx.ShopifyWebhookRepo().ResetStuck(workerTestTenant, o.now.Add(-shopifyWebhookStuckAfter), shopifyWebhookMaxAttempts, o.now)
			},
			insert: `INSERT INTO shopify_webhooks (webhook_id, topic, body, status, attempts, next_run_at, claimed_at, received_at, updated_at) VALUES (?, 'orders/paid', 'x', 'processing', 1, ?, ?, ?, ?)`,
			read:   `SELECT status FROM shopify_webhooks WHERE webhook_id = ?`,
		},
	} {
		insert := func(id string, claimed time.Time) {
			t.Helper()
			if _, err := lossy.local.Exec(sweep.insert, id, hourAgo, claimed, hourAgo, hourAgo); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
		insert("working", o.now) // claimed just now: somebody is at it
		lossy.srv.Drop(1)
		if n, err := sweep.run(); n != 0 || err != nil {
			t.Errorf("%s, nothing stuck: %d, %v", name, n, err)
		}
		for _, statement := range lossy.srv.Seen() {
			if strings.Contains(statement, "UPDATE") {
				t.Errorf("%s: a write was sent: %s", name, statement)
			}
		}
		insert("stuck", hourAgo)
		lossy.srv.Drop(1)
		if n, err := sweep.run(); n != 1 || err != nil {
			t.Errorf("%s, one stuck: %d, %v", name, n, err)
		}
		for id, want := range map[string]string{"stuck": "retry", "working": map[string]string{"emails": "sending", "webhooks": "processing"}[name]} {
			var status string
			if err := lossy.local.QueryRow(sweep.read, id).Scan(&status); err != nil || status != want {
				t.Errorf("%s %s: %s, %v; want %s", name, id, status, err, want)
			}
		}
	}
}
