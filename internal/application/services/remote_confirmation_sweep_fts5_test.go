//go:build fts5

package services

import (
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/booking"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// The booking worker's sweep queues the remote confirmations a restart lost: a remote,
// confirmed, unsent booking whose Google sync has finished, or that is too old for a
// sync to still be running. It skips a too-new booking whose sync may still be running
// (PENDING or NOT_SYNCED), an in-person booking, a past one and one already sent.
func TestRemoteConfirmationSweepSendsUnsent(t *testing.T) {
	o := newOutboxTestSite(t)
	conn := o.tenantCtx.Database.Conn
	if _, err := conn.Exec(`INSERT INTO leads (id, first_name, email, password_hash, contact_persona, changed) VALUES (?, 'Ada', 'ada@example.com', 'x', 'major', CURRENT_TIMESTAMP)`, bookingTestLead); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	lost := now.Add(-(config.BookingHoldTimeout + 2*remoteConfirmationEmailMaxWait + time.Minute))
	recent := now.Add(-time.Minute)
	future := now.Add(48 * time.Hour).Truncate(time.Hour)
	past := now.Add(-time.Hour)
	repo := o.tenantCtx.BookingRepo()

	store := func(id string, mode booking.AppointmentMode, start, created time.Time, sync booking.GoogleSyncStatus, sent bool) {
		t.Helper()
		sentFlag := 0
		if sent {
			sentFlag = 1
		}
		// Rows written directly: the fixtures overlap, which the hold insert refuses.
		if _, err := conn.Exec(
			`INSERT INTO bookings (id, resource_ids, lead_id, start_time, end_time, status, appointment_mode, google_sync_status, confirmation_email_sent, created_at) VALUES (?, '[]', ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, bookingTestLead, start, start.Add(30*time.Minute), string(booking.StatusConfirmed), string(mode), string(booking.GoogleSyncNotSynced), sentFlag, created,
		); err != nil {
			t.Fatal(err)
		}
		if sync != booking.GoogleSyncNotSynced {
			if err := repo.UpdateGoogleSyncFailure(o.tenantCtx.TenantID, id, sync, ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	remote, inPerson := booking.AppointmentModeRemote, booking.AppointmentModeInPerson
	store("lost-pending", remote, future, lost, booking.GoogleSyncPending, false)
	store("lost-not-synced", remote, future, lost, booking.GoogleSyncNotSynced, false)
	store("synced-unsent", remote, future, recent, booking.GoogleSyncSynced, false)
	store("failed-unsent", remote, future, recent, booking.GoogleSyncFailed, false)
	store("new-pending", remote, future, recent, booking.GoogleSyncPending, false)
	store("new-not-synced", remote, future, recent, booking.GoogleSyncNotSynced, false)
	store("in-person", inPerson, future, lost, booking.GoogleSyncSynced, false)
	store("past", remote, past, lost, booking.GoogleSyncSynced, false)
	store("already-sent", remote, future, lost, booking.GoogleSyncSynced, true)

	logger := testsupport.QuietLogger(t)
	service := NewBookingService(logger, nil, o.worker(t, &fakeSender{}), nil)
	worker := NewBookingReconciliationWorker(o.site.manager, service, logger)
	worker.performCleanup(workerTestTenant)

	queued := map[string]bool{}
	outbox := &testOutbox{tenantCtx: o.tenantCtx, seen: map[string]bool{}}
	for _, e := range outbox.unseen(t) {
		if e.TemplateName != "booking-remote-confirmed" || e.To[0] != "ada@example.com" {
			t.Errorf("queued %+v", e)
		}
		queued[e.Data["BookingID"].(string)] = true
	}

	want := map[string]bool{"lost-pending": true, "lost-not-synced": true, "synced-unsent": true, "failed-unsent": true}
	for _, id := range []string{"lost-pending", "lost-not-synced", "synced-unsent", "failed-unsent", "new-pending", "new-not-synced", "in-person", "past", "already-sent"} {
		if queued[id] != want[id] {
			t.Errorf("%s: queued = %v, want %v", id, queued[id], want[id])
		}
		b, err := repo.FindByID(o.tenantCtx.TenantID, id)
		if err != nil || b == nil {
			t.Fatalf("%s: %v", id, err)
		}
		if wantSent := want[id] || id == "already-sent"; b.ConfirmationEmailSent != wantSent {
			t.Errorf("%s: confirmation_email_sent = %v, want %v", id, b.ConfirmationEmailSent, wantSent)
		}
	}

	// A second pass queues nothing more: every queued booking is flagged.
	worker.performCleanup(workerTestTenant)
	if again := outbox.unseen(t); len(again) != len(want) {
		t.Errorf("after a second pass the outbox holds %d rows, want %d", len(again), len(want))
	}
}
