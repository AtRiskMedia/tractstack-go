//go:build fts5

package services

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/booking"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
)

// The booking worker's pass finishes calendar work, and does it before it sends a lost
// remote confirmation, which then carries the Meet link.
func TestBookingWorkerFinishesCalendarWorkFirst(t *testing.T) {
	o := newOutboxTestSite(t)
	google := &bookingTestGoogle{}
	server := httptest.NewServer(google)
	previous := googleCalendarAPIBase
	googleCalendarAPIBase = server.URL
	t.Cleanup(func() { googleCalendarAPIBase = previous; server.Close() })
	o.tenantCtx.Config.GoogleAccessToken = "calendar-access"
	o.tenantCtx.Config.GoogleTokenExpiry = time.Now().Add(time.Hour).UTC().Format(time.RFC3339)

	start := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Hour)
	for _, statement := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO leads (id, first_name, email, password_hash, contact_persona, changed) VALUES (?, 'Ada', 'ada@example.com', 'x', 'major', CURRENT_TIMESTAMP)`, []any{bookingTestLead}},
		{`INSERT INTO bookings (id, resource_ids, lead_id, start_time, end_time, status, appointment_mode, created_at) VALUES ('b', '[]', ?, ?, ?, 'CONFIRMED', 'REMOTE', ?)`,
			[]any{bookingTestLead, start, start.Add(30 * time.Minute), time.Now().UTC().Add(-48 * time.Hour)}},
	} {
		if _, err := o.tenantCtx.Database.Conn.Exec(statement.query, statement.args...); err != nil {
			t.Fatal(err)
		}
	}

	logger := testsupport.QuietLogger(t)
	resources := NewResourceService(logger, nil)
	service := NewBookingService(logger, resources, o.worker(t, &fakeSender{}), NewGoogleCalendarService(logger, nil, nil))
	NewBookingReconciliationWorker(o.site.manager, service, logger).performCleanup(workerTestTenant)

	b, err := o.tenantCtx.BookingRepo().FindByID(o.tenantCtx.TenantID, "b")
	if err != nil || b == nil || b.GoogleSyncStatus != booking.GoogleSyncSynced || !b.ConfirmationEmailSent {
		t.Fatalf("booking = %+v, %v; want it synced and its email queued", b, err)
	}
	if n := googleCount(google, http.MethodPost); n != 1 {
		t.Errorf("%d events created, want 1", n)
	}
	mail := (&testOutbox{tenantCtx: o.tenantCtx, seen: map[string]bool{}}).unseen(t)
	if len(mail) != 1 || mail[0].Data["GoogleMeetURL"] != bookingTestMeetURL {
		t.Errorf("mail = %+v, want one with the Meet link", mail)
	}
}
