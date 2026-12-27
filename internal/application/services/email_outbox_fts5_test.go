//go:build fts5

package services

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/emailoutbox"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
)

// fakeSender stands in for Resend. It records every send and answers with fail's error
// when set; panicOnce makes the first send panic.
type fakeSender struct {
	mu        sync.Mutex
	sends     []fakeSend
	fail      error
	panicOnce bool
}

type fakeSend struct {
	tenantID, replyTo, subject, html, key string
	to                                    []string
}

func (f *fakeSender) SendDynamicHTML(tenantID string, to []string, replyTo, subject, html, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.panicOnce {
		f.panicOnce = false
		panic("send exploded")
	}
	f.sends = append(f.sends, fakeSend{tenantID: tenantID, replyTo: replyTo, subject: subject, html: html, key: key, to: to})
	return f.fail
}

func (f *fakeSender) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sends)
}

func (f *fakeSender) setFail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail = err
}

// outboxTestSite is a tenant on disk with the full schema, the shipped templates
// reachable (the working directory is the repo root), and a clock the test moves.
type outboxTestSite struct {
	site      *workerTestSite
	tenantCtx *tenant.Context
	now       time.Time
}

func newOutboxTestSite(t *testing.T) *outboxTestSite {
	t.Helper()
	site := newWorkerTestSite(t, nil)
	tenantCtx, err := site.manager.NewContextFromID(workerTestTenant)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.NewTableCreator().CreateSchema(t.Context(), tenantCtx.Database.Conn); err != nil {
		t.Fatal(err)
	}
	// The template loader falls back to pkg/emails relative to the working directory.
	t.Chdir(recipeTestRepoRoot)
	return &outboxTestSite{site: site, tenantCtx: tenantCtx, now: time.Now().UTC().Truncate(time.Second)}
}

// worker builds an outbox worker over the site's database, on the site's clock.
func (o *outboxTestSite) worker(t *testing.T, sender *fakeSender) *EmailWorker {
	t.Helper()
	logger := testsupport.QuietLogger(t)
	w := NewEmailWorker(sender, NewEmailTemplateService(tenant.NewLocalEmailConfigLoader(), logger), o.site.manager, logger)
	w.now = func() time.Time { return o.now }
	return w
}

func resetEmailJob() EmailJob {
	return EmailJob{
		To:           []string{"admin@example.com"},
		Category:     "system",
		TemplateName: "admin-password-reset",
		Data: map[string]any{
			"DisplayName":    "Ada",
			"ResetURL":       "https://example.com/storykeep/reset?token=secret",
			"ExpiresMinutes": 60,
		},
	}
}

type outboxRow struct {
	status, data, lastError string
	attempts                int
	nextRunAt               time.Time
	sent                    bool
}

func (o *outboxTestSite) row(t *testing.T, id string) outboxRow {
	t.Helper()
	var r outboxRow
	var lastError *string
	var sentAt *time.Time
	err := o.tenantCtx.Database.Conn.QueryRow(`SELECT status, data, last_error, attempts, next_run_at, sent_at FROM email_outbox WHERE id = ?`, id).
		Scan(&r.status, &r.data, &lastError, &r.attempts, &r.nextRunAt, &sentAt)
	if err != nil {
		t.Fatal(err)
	}
	if lastError != nil {
		r.lastError = *lastError
	}
	r.sent = sentAt != nil
	return r
}

func (o *outboxTestSite) onlyRowID(t *testing.T) string {
	t.Helper()
	var ids []string
	rows, err := o.tenantCtx.Database.Conn.Query(`SELECT id FROM email_outbox`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if len(ids) != 1 {
		t.Fatalf("outbox rows = %v, want one", ids)
	}
	return ids[0]
}

// An email queued by a server that stops before sending it is sent once by the next
// server on the same database, and not again.
func TestEmailOutboxSurvivesRestart(t *testing.T) {
	o := newOutboxTestSite(t)
	before := o.worker(t, &fakeSender{}) // never started: the server stops here
	if err := before.Enqueue(o.tenantCtx, resetEmailJob()); err != nil {
		t.Fatal(err)
	}

	sender := &fakeSender{}
	after := o.worker(t, sender)
	after.runPass(context.Background())
	after.runPass(context.Background())

	if sender.count() != 1 {
		t.Fatalf("sends = %d, want 1", sender.count())
	}
	if got := sender.sends[0]; got.tenantID != workerTestTenant || got.to[0] != "admin@example.com" || got.subject != "Reset your StoryKeep password" || !strings.Contains(got.html, "token=secret") {
		t.Errorf("send = %+v", got)
	}
	if r := o.row(t, o.onlyRowID(t)); r.status != emailoutbox.StatusSent || !r.sent || r.attempts != 1 {
		t.Errorf("row = %+v", r)
	}
}

// A transient failure is retried after 1, 5, 30 and 120 minutes, and the row fails
// after the fifth attempt. Before the backoff is over nothing is sent.
func TestEmailOutboxRetriesWithBackoff(t *testing.T) {
	o := newOutboxTestSite(t)
	sender := &fakeSender{fail: fmt.Errorf("network unreachable")}
	w := o.worker(t, sender)
	if err := w.Enqueue(o.tenantCtx, resetEmailJob()); err != nil {
		t.Fatal(err)
	}
	id := o.onlyRowID(t)

	for attempt, wait := range []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour} {
		w.runPass(context.Background())
		r := o.row(t, id)
		if r.status != emailoutbox.StatusRetry || r.attempts != attempt+1 || !r.nextRunAt.Equal(o.now.Add(wait)) || !strings.Contains(r.lastError, "network unreachable") {
			t.Fatalf("after attempt %d: row = %+v, want retry at +%s", attempt+1, r, wait)
		}
		o.now = o.now.Add(wait - time.Second)
		w.runPass(context.Background())
		if sender.count() != attempt+1 {
			t.Fatalf("sent %d times before the backoff of attempt %d was over", sender.count(), attempt+1)
		}
		o.now = o.now.Add(time.Second)
	}

	w.runPass(context.Background())
	if r := o.row(t, id); r.status != emailoutbox.StatusFailed || r.attempts != 5 {
		t.Fatalf("after attempt 5: row = %+v, want failed", r)
	}
	o.now = o.now.Add(24 * time.Hour)
	w.runPass(context.Background())
	if sender.count() != 5 {
		t.Errorf("sends = %d, want 5", sender.count())
	}
}

// A transient failure that clears is sent on its retry.
func TestEmailOutboxRetrySucceeds(t *testing.T) {
	o := newOutboxTestSite(t)
	sender := &fakeSender{fail: fmt.Errorf("network unreachable")}
	w := o.worker(t, sender)
	if err := w.Enqueue(o.tenantCtx, resetEmailJob()); err != nil {
		t.Fatal(err)
	}
	w.runPass(context.Background())
	sender.setFail(nil)
	o.now = o.now.Add(time.Minute)
	w.runPass(context.Background())
	if r := o.row(t, o.onlyRowID(t)); r.status != emailoutbox.StatusSent || r.attempts != 2 {
		t.Errorf("row = %+v, want sent on attempt 2", r)
	}
}

// The error email.ResendClient returns for a tenant without Resend is permanent: the
// row fails after one attempt.
func TestEmailOutboxPermanentErrorFails(t *testing.T) {
	o := newOutboxTestSite(t)
	sender := &fakeSender{fail: fmt.Errorf("resend is not connected for tenant %s: it needs an API key, a From email and a From name", workerTestTenant)}
	w := o.worker(t, sender)
	if err := w.Enqueue(o.tenantCtx, resetEmailJob()); err != nil {
		t.Fatal(err)
	}
	w.runPass(context.Background())
	if r := o.row(t, o.onlyRowID(t)); r.status != emailoutbox.StatusFailed || r.attempts != 1 || !strings.Contains(r.lastError, "resend is not connected") {
		t.Errorf("row = %+v, want failed after one attempt", r)
	}

	// A template that does not exist is permanent too, and nothing is sent.
	o2 := newOutboxTestSite(t)
	sender2 := &fakeSender{}
	w2 := o2.worker(t, sender2)
	job := resetEmailJob()
	job.TemplateName = "no-such-template"
	if err := w2.Enqueue(o2.tenantCtx, job); err != nil {
		t.Fatal(err)
	}
	w2.runPass(context.Background())
	if r := o2.row(t, o2.onlyRowID(t)); r.status != emailoutbox.StatusFailed || r.attempts != 1 || sender2.count() != 0 {
		t.Errorf("missing template: row = %+v, sends = %d", r, sender2.count())
	}
}

// Two workers on one database that both see a due row send it once.
func TestEmailOutboxClaimIsExclusive(t *testing.T) {
	o := newOutboxTestSite(t)
	first, second := &fakeSender{}, &fakeSender{}
	a, b := o.worker(t, first), o.worker(t, second)
	if err := a.Enqueue(o.tenantCtx, resetEmailJob()); err != nil {
		t.Fatal(err)
	}
	repo := o.tenantCtx.EmailOutboxRepo()
	dueA, err := repo.FindDue(workerTestTenant, o.now, 10)
	if err != nil {
		t.Fatal(err)
	}
	dueB, err := repo.FindDue(workerTestTenant, o.now, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(dueA) != 1 || len(dueB) != 1 {
		t.Fatalf("due = %d and %d, want both workers to see the row", len(dueA), len(dueB))
	}

	var wg sync.WaitGroup
	wg.Go(func() { a.sendMessage(o.tenantCtx, repo, dueA[0]) })
	wg.Go(func() { b.sendMessage(o.tenantCtx, repo, dueB[0]) })
	wg.Wait()

	if total := first.count() + second.count(); total != 1 {
		t.Errorf("sends = %d, want 1", total)
	}
}

// A send that panics counts as a failed attempt, and the next row is still sent.
func TestEmailOutboxRecoversPanickingSend(t *testing.T) {
	o := newOutboxTestSite(t)
	sender := &fakeSender{panicOnce: true}
	w := o.worker(t, sender)
	for range 2 {
		if err := w.Enqueue(o.tenantCtx, resetEmailJob()); err != nil {
			t.Fatal(err)
		}
	}
	w.runPass(context.Background())

	var sent, retry int
	rows, err := o.tenantCtx.Database.Conn.Query(`SELECT status, COALESCE(last_error, '') FROM email_outbox`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var status, lastError string
		if err := rows.Scan(&status, &lastError); err != nil {
			t.Fatal(err)
		}
		switch {
		case status == emailoutbox.StatusSent:
			sent++
		case status == emailoutbox.StatusRetry && strings.Contains(lastError, "panic while sending: send exploded"):
			retry++
		default:
			t.Errorf("row status %s, error %q", status, lastError)
		}
	}
	if sent != 1 || retry != 1 {
		t.Errorf("sent = %d, retry after panic = %d; want 1 and 1", sent, retry)
	}
}

// Resend gets the outbox row id as its idempotency key.
func TestEmailOutboxPassesIdempotencyKey(t *testing.T) {
	o := newOutboxTestSite(t)
	sender := &fakeSender{}
	w := o.worker(t, sender)
	if err := w.Enqueue(o.tenantCtx, resetEmailJob()); err != nil {
		t.Fatal(err)
	}
	w.runPass(context.Background())
	id := o.onlyRowID(t)
	if sender.count() != 1 || sender.sends[0].key != id {
		t.Errorf("sends = %+v, want one with key %s", sender.sends, id)
	}
}

// A job's ReplyTo reaches the sender; a job without one sends none, and its template
// data is not changed by the key that carries it.
func TestEmailOutboxPassesReplyTo(t *testing.T) {
	o := newOutboxTestSite(t)
	sender := &fakeSender{}
	w := o.worker(t, sender)
	job := EmailJob{
		To:           []string{"admin@example.com"},
		Category:     "system",
		TemplateName: "contact-message",
		Data:         map[string]any{"ContactName": "Ada", "ContactEmail": "ada@example.com", "ContactMessage": "Hello"},
		ReplyTo:      "ada@example.com",
	}
	if err := w.Enqueue(o.tenantCtx, job); err != nil {
		t.Fatal(err)
	}
	if _, set := job.Data[emailoutbox.ReplyToKey]; set {
		t.Error("the job's own data was changed")
	}
	if err := w.Enqueue(o.tenantCtx, resetEmailJob()); err != nil {
		t.Fatal(err)
	}
	w.runPass(context.Background())
	if sender.count() != 2 {
		t.Fatalf("sends = %d, want 2", sender.count())
	}
	replies := map[string]string{}
	for _, s := range sender.sends {
		replies[s.subject] = s.replyTo
	}
	if replies["New message from your contact form"] != "ada@example.com" {
		t.Errorf("contact message reply-to = %q, want ada@example.com (%v)", replies["New message from your contact form"], replies)
	}
	for subject, replyTo := range replies {
		if subject != "New message from your contact form" && replyTo != "" {
			t.Errorf("%q has reply-to %q, want none", subject, replyTo)
		}
	}
}

// A sent row keeps no data (no reset link outlives the send); a failed row keeps its
// data until the purge, which removes both after 14 days.
func TestEmailOutboxClearsDataOnSent(t *testing.T) {
	o := newOutboxTestSite(t)
	sender := &fakeSender{}
	w := o.worker(t, sender)
	if err := w.Enqueue(o.tenantCtx, resetEmailJob()); err != nil {
		t.Fatal(err)
	}
	w.runPass(context.Background())
	sentID := o.onlyRowID(t)
	if r := o.row(t, sentID); r.status != emailoutbox.StatusSent || r.data != "{}" {
		t.Fatalf("sent row = %+v, want data {}", r)
	}

	sender.setFail(fmt.Errorf("resend is not connected for tenant %s", workerTestTenant))
	if err := w.Enqueue(o.tenantCtx, resetEmailJob()); err != nil {
		t.Fatal(err)
	}
	w.processTenant(context.Background(), workerTestTenant, false)
	var failedData string
	if err := o.tenantCtx.Database.Conn.QueryRow(`SELECT data FROM email_outbox WHERE status = 'failed'`).Scan(&failedData); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(failedData, "token=secret") {
		t.Errorf("failed row data = %s, want it kept", failedData)
	}

	// The first pass of a later day purges rows older than 14 days.
	o.now = o.now.Add(14*24*time.Hour + time.Minute)
	w.runPass(context.Background())
	var n int
	if err := o.tenantCtx.Database.Conn.QueryRow(`SELECT COUNT(*) FROM email_outbox`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d rows left after the purge, want 0", n)
	}
}

// A row left in sending by a crash mid-send goes back to retry after 10 minutes.
func TestEmailOutboxResetsInterruptedSend(t *testing.T) {
	o := newOutboxTestSite(t)
	sender := &fakeSender{}
	w := o.worker(t, sender)
	if err := w.Enqueue(o.tenantCtx, resetEmailJob()); err != nil {
		t.Fatal(err)
	}
	id := o.onlyRowID(t)
	if claimed, err := o.tenantCtx.EmailOutboxRepo().Claim(workerTestTenant, id, o.now); err != nil || !claimed {
		t.Fatalf("claim = %v, %v", claimed, err)
	}

	o.now = o.now.Add(9 * time.Minute)
	w.runPass(context.Background())
	if r := o.row(t, id); r.status != emailoutbox.StatusSending || sender.count() != 0 {
		t.Fatalf("before 10 minutes: row = %+v, sends = %d", r, sender.count())
	}
	o.now = o.now.Add(2 * time.Minute)
	w.runPass(context.Background())
	if r := o.row(t, id); r.status != emailoutbox.StatusSent || r.attempts != 2 || sender.count() != 1 {
		t.Errorf("after 10 minutes: row = %+v, sends = %d; want sent on attempt 2", r, sender.count())
	}
}

// testEmailData is what the callers put in their jobs, by template (booking data as
// buildBookingTemplateData and buildBookingEmailData build it).
func testEmailData() map[string]map[string]any {
	booking := map[string]any{
		"LeadName":                "Ada",
		"BookingID":               "01JBOOKING",
		"BookingTimezone":         "America/Toronto",
		"BookingStartDisplay":     "Jan 2, 2027 3:04 PM",
		"BookingEndDisplay":       "Jan 2, 2027 3:34 PM",
		"BookingForDisplayString": "Jan 2, 2027 3:04 PM to Jan 2, 2027 3:34 PM (America/Toronto)",
		"ShopifyOrderID":          "1001",
		"GoogleMeetURL":           "https://meet.google.com/abc-defg-hij",
		"ServicesDisplay":         "Services:\n- Consult\n- Follow-up",
		"PickupProductsDisplay":   "Local pickup:\n- Book & Mug",
	}
	return map[string]map[string]any{
		"system/admin-password-reset":       {"DisplayName": "Ada", "ResetURL": "https://example.com/storykeep/reset?token=abc", "ExpiresMinutes": 60},
		"system/contact-message":            {"ContactName": "Ada", "ContactEmail": "ada@example.com", "ContactMessage": "Hello </p><script>alert(1)</script>"},
		"system/lead-activation":            {"FirstName": "Ada", "ActivationURL": "https://example.com/storykeep/init?token=abc"},
		"system/lead-codeword-reset":        {"FirstName": "Ada", "ResetURL": "https://example.com/storykeep/profile?reset=abc", "ExpiresMinutes": 60},
		"system/list-welcome":               {"SiteName": "Ada's <b>Bikes</b>", "LeaveURL": "https://example.com/storykeep/profile?leave=abc"},
		"bookings/booking-confirmed":        booking,
		"bookings/booking-remote-confirmed": booking,
		"bookings/booking-cancelled":        booking,
		"shopify/orphaned-payment":          {"TraceID": "01JTRACE", "ShopifyOrderID": "1001"},
		"shopify/payment-review":            {"TraceID": "01JTRACE", "ShopifyOrderID": "1001", "Reason": "The booking was cancelled before this payment was processed, so it was not confirmed again."},
		"shopify/webhook-failed":            {"Topic": "orders/paid", "WebhookID": "wh-1", "LastError": "database is locked"},
	}
}

// Every shipped template compiles from data that went through the outbox's JSON
// column exactly as from the caller's original data (ints come back as float64).
func TestEmailOutboxDataRoundTripCompilesShippedTemplates(t *testing.T) {
	o := newOutboxTestSite(t)
	w := o.worker(t, &fakeSender{})
	templates := NewEmailTemplateService(tenant.NewLocalEmailConfigLoader(), testsupport.QuietLogger(t))
	brand := o.tenantCtx.Config.BrandConfig

	shipped, err := filepath.Glob(filepath.Join("pkg", "emails", "*", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	data := testEmailData()
	if len(shipped) != len(data) {
		t.Fatalf("shipped templates = %v, test data covers %d", shipped, len(data))
	}
	for _, path := range shipped {
		category := filepath.Base(filepath.Dir(path))
		name := strings.TrimSuffix(filepath.Base(path), ".json")
		original, ok := data[category+"/"+name]
		if !ok {
			t.Errorf("no test data for %s/%s", category, name)
			continue
		}
		if err := w.Enqueue(o.tenantCtx, EmailJob{To: []string{"a@example.com"}, Category: category, TemplateName: name, Data: original}); err != nil {
			t.Fatal(err)
		}
		due, err := o.tenantCtx.EmailOutboxRepo().FindDue(workerTestTenant, o.now, 10)
		if err != nil || len(due) != 1 {
			t.Fatalf("%s: due = %v, %v", name, due, err)
		}
		if _, err := o.tenantCtx.Database.Conn.Exec(`DELETE FROM email_outbox`); err != nil {
			t.Fatal(err)
		}

		tmpl, err := templates.GetTemplate(workerTestTenant, category, name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		wantSubject, wantHTML, err := templates.Compile(tmpl, original, brand, TenantSiteBase(o.tenantCtx))
		if err != nil {
			t.Fatalf("%s from the original data: %v", name, err)
		}
		gotSubject, gotHTML, err := templates.Compile(tmpl, due[0].Data, brand, TenantSiteBase(o.tenantCtx))
		if err != nil {
			t.Fatalf("%s from the round-tripped data: %v", name, err)
		}
		if gotSubject != wantSubject || gotHTML != wantHTML {
			t.Errorf("%s compiles differently after the round trip:\nsubject %q vs %q", name, gotSubject, wantSubject)
		}
		for key, value := range original {
			if fmt.Sprint(due[0].Data[key]) != fmt.Sprint(value) {
				t.Errorf("%s: %s = %v after the round trip, was %v", name, key, due[0].Data[key], value)
			}
		}
	}
}
