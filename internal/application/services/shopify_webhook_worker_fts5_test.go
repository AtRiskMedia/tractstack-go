//go:build fts5

package services

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/shopifywebhook"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
)

// webhookTestSite is a tenant with the full schema, Store on, and a Shopify webhook
// worker on a clock the test moves.
type webhookTestSite struct {
	outbox *outboxTestSite
	worker *ShopifyWebhookWorker
	mail   *testOutbox
}

func newWebhookTestSite(t *testing.T) *webhookTestSite {
	t.Helper()
	o := newOutboxTestSite(t)
	logger := testsupport.QuietLogger(t)
	emailWorker := NewEmailWorker(nil, nil, nil, logger)
	resourceService := NewResourceService(logger, nil)
	bookingService := NewBookingService(logger, resourceService, emailWorker, NewGoogleCalendarService(logger, nil, nil))
	sales := NewSaleService(resourceService, bookingService, emailWorker, logger)
	w := NewShopifyWebhookWorker(o.site.manager, sales, nil, resourceService, emailWorker, logger)
	w.now = func() time.Time { return o.now }
	return &webhookTestSite{outbox: o, worker: w, mail: &testOutbox{tenantCtx: o.tenantCtx, seen: map[string]bool{}}}
}

func (s *webhookTestSite) record(t *testing.T, id, topic, body string) {
	t.Helper()
	now := s.outbox.now
	inserted, err := s.worker.Record(s.outbox.tenantCtx, &shopifywebhook.Delivery{
		WebhookID: id, Topic: topic, Body: body, Status: shopifywebhook.StatusPending,
		NextRunAt: now, ReceivedAt: now, UpdatedAt: now,
	})
	if err != nil || !inserted {
		t.Fatalf("record %s: inserted=%v err=%v", id, inserted, err)
	}
	// Received times must differ for the order test.
	s.outbox.now = s.outbox.now.Add(time.Second)
}

func (s *webhookTestSite) pass() {
	s.worker.processContext(context.Background(), s.outbox.tenantCtx, false)
}

type webhookRow struct {
	status, body, lastError string
	attempts                int
	nextRunAt               time.Time
}

func (s *webhookTestSite) row(t *testing.T, id string) webhookRow {
	t.Helper()
	var r webhookRow
	var lastError *string
	if err := s.outbox.tenantCtx.Database.Conn.QueryRow(
		`SELECT status, body, attempts, next_run_at, last_error FROM shopify_webhooks WHERE webhook_id = ?`, id,
	).Scan(&r.status, &r.body, &r.attempts, &r.nextRunAt, &lastError); err != nil {
		t.Fatalf("row %s: %v", id, err)
	}
	if lastError != nil {
		r.lastError = *lastError
	}
	return r
}

// Workers that all read the same due row: only the one whose claim wins does the
// work.
func TestShopifyWebhookWorkerClaimIsExclusive(t *testing.T) {
	s := newWebhookTestSite(t)
	s.record(t, "w1", "orders/paid", "{}")
	var calls atomic.Int32
	s.worker.handle = func(context.Context, *tenant.Context, *shopifywebhook.Delivery) error {
		calls.Add(1)
		return nil
	}
	repo := s.outbox.tenantCtx.ShopifyWebhookRepo()
	due, err := repo.FindDue(s.outbox.tenantCtx.TenantID, s.outbox.now, 10)
	if err != nil || len(due) != 1 {
		t.Fatalf("due = %+v, %v", due, err)
	}
	// Both workers hold the row as it was read; each tries to claim it.
	var wg sync.WaitGroup
	for range 4 {
		delivery := *due[0]
		wg.Go(func() { s.worker.processDelivery(context.Background(), s.outbox.tenantCtx, repo, &delivery) })
	}
	wg.Wait()
	if n := calls.Load(); n != 1 {
		t.Errorf("processed %d times, want 1", n)
	}
	if r := s.row(t, "w1"); r.status != shopifywebhook.StatusDone || r.attempts != 1 {
		t.Errorf("row = %+v, want done after one attempt", r)
	}
}

// A failing row is retried after 1, 5, 30 and 120 minutes, then failed on the fifth
// attempt with its body kept, logged and mailed to the admin once.
func TestShopifyWebhookWorkerBackoffThenFailed(t *testing.T) {
	s := newWebhookTestSite(t)
	s.record(t, "w1", "orders/paid", `{"id":1}`)
	s.worker.handle = func(context.Context, *tenant.Context, *shopifywebhook.Delivery) error {
		return errors.New("database is locked")
	}

	for i, wait := range shopifyWebhookBackoff {
		s.pass()
		r := s.row(t, "w1")
		if r.status != shopifywebhook.StatusRetry || r.attempts != i+1 || !r.nextRunAt.Equal(s.outbox.now.Add(wait)) {
			t.Fatalf("attempt %d: %+v, want retry at +%s", i+1, r, wait)
		}
		s.pass() // not due yet
		if got := s.row(t, "w1").attempts; got != i+1 {
			t.Fatalf("processed before it was due: attempts %d", got)
		}
		s.outbox.now = s.outbox.now.Add(wait)
	}
	s.pass()
	r := s.row(t, "w1")
	if r.status != shopifywebhook.StatusFailed || r.attempts != shopifyWebhookMaxAttempts || r.body == "" || r.lastError != "database is locked" {
		t.Errorf("final row = %+v, want failed with its body", r)
	}
	mail := queuedMail(t, s.mail, 1)
	if len(mail) != 1 || mail[0].TemplateName != "webhook-failed" || mail[0].Data["Topic"] != "orders/paid" || mail[0].To[0] != "a@example.com" {
		t.Errorf("mail = %+v, want one webhook-failed to the admin", mail)
	}
	s.outbox.now = s.outbox.now.Add(24 * time.Hour)
	s.pass()
	if more := queuedMail(t, s.mail, 0); len(more) != 0 {
		t.Errorf("further mail = %+v", more)
	}
}

// A signed body that cannot be read fails at once: a retry cannot change it.
func TestShopifyWebhookWorkerUnreadableBodyFails(t *testing.T) {
	s := newWebhookTestSite(t)
	s.record(t, "w1", "orders/paid", "not json")
	s.pass()
	if r := s.row(t, "w1"); r.status != shopifywebhook.StatusFailed || r.attempts != 1 {
		t.Errorf("row = %+v, want failed after one attempt", r)
	}
}

// A done row keeps no body; an unknown topic is done with no work.
func TestShopifyWebhookWorkerClearsBodyOnDone(t *testing.T) {
	s := newWebhookTestSite(t)
	s.record(t, "w1", "app/uninstalled", `{"email":"buyer@example.com"}`)
	s.pass()
	if r := s.row(t, "w1"); r.status != shopifywebhook.StatusDone || r.body != "" || r.attempts != 1 {
		t.Errorf("row = %+v, want done with an empty body", r)
	}
}

// A row left in processing for over 10 minutes is retried; a younger one is left alone.
func TestShopifyWebhookWorkerResetsStuckRows(t *testing.T) {
	s := newWebhookTestSite(t)
	s.record(t, "stuck", "app/uninstalled", "{}")
	s.record(t, "busy", "app/uninstalled", "{}")
	repo := s.outbox.tenantCtx.ShopifyWebhookRepo()
	if ok, err := repo.Claim(s.outbox.tenantCtx.TenantID, "stuck", s.outbox.now.Add(-11*time.Minute)); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, err := repo.Claim(s.outbox.tenantCtx.TenantID, "busy", s.outbox.now.Add(-time.Minute)); !ok || err != nil {
		t.Fatal(ok, err)
	}
	s.pass()
	if r := s.row(t, "stuck"); r.status != shopifywebhook.StatusDone || r.attempts != 2 {
		t.Errorf("stuck row = %+v, want done on its second attempt", r)
	}
	if r := s.row(t, "busy"); r.status != shopifywebhook.StatusProcessing {
		t.Errorf("busy row = %+v, want still processing", r)
	}
}

// The first pass of a day purges done and failed rows older than 7 days.
func TestShopifyWebhookWorkerPurgesOldRows(t *testing.T) {
	s := newWebhookTestSite(t)
	conn := s.outbox.tenantCtx.Database.Conn
	now := s.outbox.now
	for id, row := range map[string]struct {
		status string
		age    time.Duration
	}{
		"old-done":   {"done", 8 * 24 * time.Hour},
		"old-failed": {"failed", 8 * 24 * time.Hour},
		"new-done":   {"done", 6 * 24 * time.Hour},
		"old-retry":  {"retry", 8 * 24 * time.Hour},
	} {
		at := now.Add(-row.age)
		if _, err := conn.Exec(`INSERT INTO shopify_webhooks (webhook_id, topic, body, status, next_run_at, received_at, updated_at) VALUES (?, 'x/y', '', ?, ?, ?, ?)`,
			id, row.status, now.Add(time.Hour), at, at); err != nil {
			t.Fatal(err)
		}
	}
	s.worker.processContext(context.Background(), s.outbox.tenantCtx, true)
	var left []string
	rows, err := conn.Query(`SELECT webhook_id FROM shopify_webhooks ORDER BY webhook_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		left = append(left, id)
	}
	if len(left) != 2 || left[0] != "new-done" || left[1] != "old-retry" {
		t.Errorf("left = %v, want new-done and old-retry", left)
	}
}

// A panic in one row counts as a failed attempt, and the next row is still processed.
func TestShopifyWebhookWorkerRecoversPanickingRow(t *testing.T) {
	s := newWebhookTestSite(t)
	s.record(t, "bad", "orders/paid", "{}")
	s.record(t, "good", "orders/paid", "{}")
	s.worker.handle = func(_ context.Context, _ *tenant.Context, d *shopifywebhook.Delivery) error {
		if d.WebhookID == "bad" {
			panic("boom")
		}
		return nil
	}
	s.pass()
	if r := s.row(t, "bad"); r.status != shopifywebhook.StatusRetry || r.attempts != 1 {
		t.Errorf("bad row = %+v, want retry", r)
	}
	if r := s.row(t, "good"); r.status != shopifywebhook.StatusDone {
		t.Errorf("good row = %+v, want done", r)
	}
}

// Order and refund topics are processed before product topics received earlier.
func TestShopifyWebhookWorkerOrderTopicsFirst(t *testing.T) {
	s := newWebhookTestSite(t)
	s.record(t, "p1", "products/update", "{}")
	s.record(t, "o1", "orders/paid", "{}")
	s.record(t, "r1", "refunds/create", "{}")
	var order []string
	s.worker.handle = func(_ context.Context, _ *tenant.Context, d *shopifywebhook.Delivery) error {
		order = append(order, d.WebhookID)
		return nil
	}
	s.pass()
	if len(order) != 3 || order[0] != "o1" || order[1] != "r1" || order[2] != "p1" {
		t.Errorf("order = %v, want o1 r1 p1", order)
	}
}

// A tenant whose Store is off is skipped before any work; its rows wait.
func TestShopifyWebhookWorkerSkipsStoreOff(t *testing.T) {
	s := newWebhookTestSite(t)
	s.record(t, "w1", "app/uninstalled", "{}")
	s.outbox.site.rewrite(map[string]any{"ENABLE_STORE": false})
	s.worker.processTenant(context.Background(), workerTestTenant, false)
	if r := s.row(t, "w1"); r.status != shopifywebhook.StatusPending {
		t.Errorf("row = %+v, want pending while Store is off", r)
	}
	s.outbox.site.rewrite(nil)
	s.worker.processTenant(context.Background(), workerTestTenant, false)
	if r := s.row(t, "w1"); r.status != shopifywebhook.StatusDone {
		t.Errorf("row = %+v, want done once Store is on", r)
	}
}

// The full schema creates shopify_webhooks and the sales columns the repositories use,
// and the hand-made sales table of the non-FTS5 tests matches it.
func TestShopifyTablesCreated(t *testing.T) {
	s := newWebhookTestSite(t)
	conn := s.outbox.tenantCtx.Database.Conn
	columns := func(table string) []string {
		rows, err := conn.Query(`SELECT name FROM pragma_table_info(?) ORDER BY cid`, table)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var names []string
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				t.Fatal(err)
			}
			names = append(names, name)
		}
		return names
	}
	want := "webhook_id topic event_id shop_domain triggered_at body status attempts next_run_at claimed_at processed_at last_error received_at updated_at"
	if got := joinNames(columns("shopify_webhooks")); got != want {
		t.Errorf("shopify_webhooks columns = %s", got)
	}
	if got := joinNames(columns("shopify_sync_state")); got != "id last_success_at" {
		t.Errorf("shopify_sync_state columns = %s", got)
	}
	full := joinNames(columns("sales"))
	if _, err := conn.Exec(`DROP TABLE sales`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(testSalesDDL); err != nil {
		t.Fatal(err)
	}
	if hand := joinNames(columns("sales")); hand != full {
		t.Errorf("testSalesDDL columns %s, schema %s", hand, full)
	}
	fullRefunds := joinNames(columns("sale_refunds"))
	if _, err := conn.Exec(`DROP TABLE sale_refunds`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(testSaleRefundsDDL); err != nil {
		t.Fatal(err)
	}
	if hand := joinNames(columns("sale_refunds")); hand != fullRefunds || fullRefunds == "" {
		t.Errorf("testSaleRefundsDDL columns %s, schema %s", hand, fullRefunds)
	}
}

func joinNames(names []string) string {
	out := ""
	for i, n := range names {
		if i > 0 {
			out += " "
		}
		out += n
	}
	return out
}
