package services

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/booking"
	schema "github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry/tursotest"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// lossyDB moves a fixture's database behind the Turso stand-in, which can lose answers.
type lossyDB struct {
	t     *testing.T
	srv   *tursotest.Server
	local *sql.DB
}

func behindTurso(t *testing.T, tenantCtx *tenant.Context) *lossyDB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tractstack.db")
	if _, err := tenantCtx.Database.Conn.Exec(`VACUUM INTO ?`, path); err != nil {
		t.Fatal(err)
	}
	local, err := sql.Open("sqlite3", schema.SQLiteDSN(path))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = local.Close() })
	srv := tursotest.NewOver(t, local)
	connector, err := tursoretry.NewConnector(srv.URL, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	turso := sql.OpenDB(connector)
	t.Cleanup(func() { _ = turso.Close() })
	tenantCtx.Database.Conn = turso
	return &lossyDB{t: t, srv: srv, local: local}
}

// lose runs call while the request that contains match lands and is not answered, or,
// with landed false, does not land.
func (l *lossyDB) lose(match string, landed bool, call func() error) {
	l.t.Helper()
	old := database.QueryTimeout
	database.QueryTimeout = 500 * time.Millisecond
	if landed {
		l.srv.StallAfter(match)
	} else {
		l.srv.Stall(match)
	}
	err := call()
	l.srv.StallAfter("")
	l.srv.Stall("")
	database.QueryTimeout = old
	if !errors.Is(err, context.DeadlineExceeded) {
		l.t.Fatalf("with its answer lost the call returned %v, want the deadline", err)
	}
}

func (l *lossyDB) count(query string, args ...any) int {
	l.t.Helper()
	var n int
	if err := l.local.QueryRow(query, args...).Scan(&n); err != nil {
		l.t.Fatal(err)
	}
	return n
}

func (l *lossyDB) templates() []string {
	l.t.Helper()
	rows, err := l.local.Query(`SELECT template_name FROM email_outbox ORDER BY template_name`)
	if err != nil {
		l.t.Fatal(err)
	}
	defer rows.Close()
	names := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			l.t.Fatal(err)
		}
		names = append(names, name)
	}
	return names
}

func (l *lossyDB) wantMail(when string, want ...string) {
	l.t.Helper()
	if got := l.templates(); !slices.Equal(got, want) {
		l.t.Errorf("%s: emails = %v, want %v", when, got, want)
	}
}

func googleCount(google *bookingTestGoogle, method string) int {
	n := 0
	for _, call := range google.calls() {
		if strings.HasPrefix(call, method+" ") && strings.Contains(call, "/events") {
			n++
		}
	}
	return n
}

// A confirmation whose answer is lost has its email in the same transaction, and the
// booking worker makes the calendar event. Trying again adds neither.
func TestConfirmationWithALostAnswerIsComplete(t *testing.T) {
	for name, confirm := range map[string]func(*BookingService, *tenant.Context) error{
		"free": func(s *BookingService, c *tenant.Context) error {
			return s.ConfirmFreeBooking(c, "b", bookingTestSecret)
		},
		"paid": func(s *BookingService, c *tenant.Context) error { return s.ConfirmPaidBooking(c, "b", "1001") },
	} {
		for _, landed := range []bool{true, false} {
			t.Run(name+map[bool]string{true: ", landed", false: ", not landed"}[landed], func(t *testing.T) {
				service, tenantCtx, google, _ := setupBookingServiceTest(t)
				storeTestBooking(t, tenantCtx, "b", booking.StatusPending, booking.AppointmentModeInPerson, bookingTestSlot())
				db := behindTurso(t, tenantCtx)
				db.lose("COMMIT", landed, func() error { return confirm(service, tenantCtx) })
				if landed {
					db.wantMail("after the lost answer", "booking-confirmed")
				} else {
					db.wantMail("after a commit that did not land")
					if n := db.count(`SELECT COUNT(*) FROM bookings WHERE status = 'PENDING' AND confirmation_email_sent = 0`); n != 1 {
						t.Errorf("%d pending bookings, want it untouched", n)
					}
				}

				_ = confirm(service, tenantCtx)
				if !landed {
					waitForGoogleSync(t, tenantCtx, "b", booking.GoogleSyncSynced)
				}
				if _, err := service.FinishGoogleSyncs(tenantCtx, time.Now().UTC()); err != nil {
					t.Fatal(err)
				}
				waitForGoogleSync(t, tenantCtx, "b", booking.GoogleSyncSynced)
				db.wantMail("in the end", "booking-confirmed")
				if n := googleCount(google, http.MethodPost); n != 1 {
					t.Errorf("%d events created, want 1", n)
				}
				if n := db.count(`SELECT COUNT(*) FROM bookings WHERE status = 'CONFIRMED' AND confirmation_email_sent = 1`); n != 1 {
					t.Errorf("%d confirmed bookings with their email flagged, want 1", n)
				}
			})
		}
	}
}

// A lead that cannot be read does not become a confirmation or cancellation without an
// email: nothing changes, and the next try does all of it.
func TestUnreadableLeadChangesNothing(t *testing.T) {
	service, tenantCtx, _, _ := setupBookingServiceTest(t)
	storeTestBooking(t, tenantCtx, "b", booking.StatusPending, booking.AppointmentModeInPerson, bookingTestSlot())
	db := behindTurso(t, tenantCtx)
	confirm := func() error { return service.ConfirmFreeBooking(tenantCtx, "b", bookingTestSecret) }
	cancel := func() error { return service.CancelBooking(tenantCtx, "b") }

	db.lose("FROM leads", false, confirm)
	db.wantMail("after the failed confirmation")
	if err := confirm(); err != nil {
		t.Fatal(err)
	}
	waitForGoogleSync(t, tenantCtx, "b", booking.GoogleSyncSynced)
	db.lose("FROM leads", false, cancel)
	if n := db.count(`SELECT COUNT(*) FROM bookings WHERE status = 'CONFIRMED'`); n != 1 {
		t.Error("the failed cancellation changed the booking")
	}
	if err := cancel(); err != nil {
		t.Fatal(err)
	}
	waitForGoogleSync(t, tenantCtx, "b", booking.GoogleSyncDeleteSynced)
	db.wantMail("in the end", "booking-cancelled", "booking-confirmed")
}

// A cancellation whose answer is lost has its email, and the worker removes the event.
// The refund's retry, and an admin who cancels again, add nothing.
func TestCancellationWithALostAnswerIsComplete(t *testing.T) {
	for name, cancel := range map[string]func(*BookingService, *tenant.Context) error{
		"by its order": func(s *BookingService, c *tenant.Context) error {
			_, err := s.CancelOrderBooking(c, "b", "77")
			return err
		},
		"by the admin": func(s *BookingService, c *tenant.Context) error { return s.CancelBooking(c, "b") },
	} {
		t.Run(name, func(t *testing.T) {
			service, tenantCtx, google, _ := setupBookingServiceTest(t)
			storeTestBooking(t, tenantCtx, "b", booking.StatusConfirmed, booking.AppointmentModeInPerson, bookingTestSlot())
			if _, err := tenantCtx.Database.Conn.Exec(`UPDATE bookings SET shopify_order_id = '77', google_event_id = 'event', google_sync_status = 'SYNCED'`); err != nil {
				t.Fatal(err)
			}
			db := behindTurso(t, tenantCtx)
			db.lose("COMMIT", true, func() error { return cancel(service, tenantCtx) })
			db.wantMail("after the lost answer", "booking-cancelled")
			if err := cancel(service, tenantCtx); err != nil {
				t.Errorf("a second try: %v", err)
			}
			for range 2 {
				if _, err := service.FinishGoogleSyncs(tenantCtx, time.Now().UTC()); err != nil {
					t.Fatal(err)
				}
			}
			waitForGoogleSync(t, tenantCtx, "b", booking.GoogleSyncDeleteSynced)
			db.wantMail("in the end", "booking-cancelled")
			if n := googleCount(google, http.MethodDelete); n != 1 {
				t.Errorf("%d events removed, want 1", n)
			}
		})
	}
}

// An order the admin must look at has its email with its sale, however often the webhook
// is tried, and also when its booking goes away between two tries.
func TestPaidOrderNoticeSurvivesALostAnswer(t *testing.T) {
	t.Run("no booking", func(t *testing.T) {
		s := setupSaleTest(t)
		db := behindTurso(t, s.tenantCtx)
		order := paidOrder(5001, "01JGONE0000000000000000000", 1)
		for _, landed := range []bool{false, true} {
			db.lose("COMMIT", landed, func() error { return s.sales.ProcessOrdersPaid(s.tenantCtx, order) })
			if sales, mails := db.count(`SELECT COUNT(*) FROM sales`), len(db.templates()); sales != mails {
				t.Errorf("landed %v: %d sales and %d emails, want both or neither", landed, sales, mails)
			}
		}
		s.process(t, order)
		db.wantMail("in the end", "orphaned-payment")
	})

	t.Run("the hold expires between two tries", func(t *testing.T) {
		s := setupSaleTest(t)
		s.product(t, "product-session", "gid://shopify/Product/10", nil, "gid://shopify/ProductVariant/100")
		s.service(t, "service-session", "gid://shopify/Product/10")
		s.booking(t, "B1", booking.StatusPending, "service-session")
		db := behindTurso(t, s.tenantCtx)
		order := paidOrder(5002, "B1", 100)
		db.lose("UPDATE bookings SET status", false, func() error { return s.sales.ProcessOrdersPaid(s.tenantCtx, order) })
		if n := db.count(`SELECT COUNT(*) FROM sales`); n != 1 {
			t.Fatalf("%d sales, want the first try to have stored it", n)
		}
		if _, err := db.local.Exec(`DELETE FROM bookings`); err != nil {
			t.Fatal(err)
		}
		s.process(t, order)
		s.process(t, order)
		db.wantMail("in the end", "orphaned-payment")
	})
}

// The booking goes away after the order's sale is stored and before it is confirmed. The
// notice is then queued on its own, and a failure to queue it makes the webhook try again.
func TestNoticeOfABookingThatJustWentAwayIsRetried(t *testing.T) {
	s := setupSaleTest(t)
	s.product(t, "product-session", "gid://shopify/Product/10", nil, "gid://shopify/ProductVariant/100")
	s.service(t, "service-session", "gid://shopify/Product/10")
	s.booking(t, "B1", booking.StatusPending, "service-session")
	if _, err := s.tenantCtx.Database.Conn.Exec(`CREATE TRIGGER expire AFTER INSERT ON sales BEGIN DELETE FROM bookings; END`); err != nil {
		t.Fatal(err)
	}
	db := behindTurso(t, s.tenantCtx)
	order := paidOrder(5003, "B1", 100)
	db.lose("INSERT INTO email_outbox", false, func() error { return s.sales.ProcessOrdersPaid(s.tenantCtx, order) })
	db.wantMail("after the failed notice")
	s.process(t, order)
	db.wantMail("in the end", "orphaned-payment")
}

// A confirmation is queued once, however often it is asked for.
func TestQueueConfirmationOnce(t *testing.T) {
	service, tenantCtx, _, outbox := setupBookingServiceTest(t)
	storeTestBooking(t, tenantCtx, "b", booking.StatusConfirmed, booking.AppointmentModeRemote, bookingTestSlot())
	storeTestBooking(t, tenantCtx, "cancelled", booking.StatusCancelled, booking.AppointmentModeRemote, bookingTestSlot())
	for i, c := range []struct {
		id   string
		want bool
	}{{"b", true}, {"b", false}, {"cancelled", false}} {
		queued, err := tenantCtx.BookingRepo().QueueConfirmation(tenantCtx.TenantID, c.id, service.emailWorker.Message(EmailJob{To: []string{"ada@example.com"}, TemplateName: "booking-remote-confirmed"}))
		if err != nil || queued != c.want {
			t.Errorf("call %d (%s): queued = %v, %v; want %v", i, c.id, queued, err, c.want)
		}
	}
	if mail := queuedMail(t, outbox, 1); len(mail) != 1 {
		t.Errorf("%d emails, want 1", len(mail))
	}
}

// A redelivered order whose booking was confirmed by it and cancelled since is old news.
func TestRedeliveryAfterCancellationTellsNobody(t *testing.T) {
	s := confirmedSale(t)
	if err := s.bookings.CancelBooking(s.tenantCtx, "B1"); err != nil {
		t.Fatal(err)
	}
	waitForGoogleSync(t, s.tenantCtx, "B1", booking.GoogleSyncDeleteSynced)
	queuedMail(t, s.mail, 1)
	s.process(t, paidOrder(9001, "B1", 100))
	if more := queuedMail(t, s.mail, 0); len(more) != 0 {
		t.Errorf("the redelivery queued %v", mailTemplates(more))
	}
	if got := s.bookingStatus(t, "B1"); got != booking.StatusCancelled {
		t.Errorf("booking = %s, want CANCELLED", got)
	}
}

// A hold whose answer is lost is removed, so the visitor can take the time again; one that
// cannot be removed at once is removed when the database answers.
func TestLostHoldIsRemoved(t *testing.T) {
	old := lostHoldRetries
	lostHoldRetries = []time.Duration{0, 100 * time.Millisecond, time.Second}
	t.Cleanup(func() { lostHoldRetries = old })

	service, tenantCtx, _, _ := setupHoldTest(t)
	db := behindTurso(t, tenantCtx)
	at := holdTestDay().Add(10 * time.Hour)
	// Not lose: the removal runs on in the background and reads the limit too.
	timeout := database.QueryTimeout
	database.QueryTimeout = 500 * time.Millisecond
	t.Cleanup(func() { database.QueryTimeout = timeout })
	db.srv.StallAfter("COMMIT")
	db.srv.Stall("DELETE FROM bookings")
	if err := holdAt(service, tenantCtx, at, "svc-30"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("with its answer lost the hold returned %v, want the deadline", err)
	}
	// The first removal gets no answer either; a later one does.
	db.srv.StallAfter("")
	time.Sleep(700 * time.Millisecond)
	db.srv.Stall("")

	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		err := holdAt(service, tenantCtx, at, "svc-30")
		if err == nil {
			break
		}
		if !errors.Is(err, ErrSlotUnavailable) || time.Now().After(end) {
			t.Fatalf("the time cannot be taken again: %v", err)
		}
	}
	if holds, secrets := db.count(`SELECT COUNT(*) FROM bookings`), db.count(`SELECT COUNT(*) FROM booking_holds`); holds != 1 || secrets != 1 {
		t.Errorf("%d holds and %d secrets, want the second hold only", holds, secrets)
	}
}

// DeleteHold takes a hold's own secret, and only a hold.
func TestDeleteHoldNeedsItsSecret(t *testing.T) {
	_, tenantCtx, _, _ := setupBookingServiceTest(t)
	slot := bookingTestSlot()
	storeTestBooking(t, tenantCtx, "held", booking.StatusPending, booking.AppointmentModeInPerson, slot)
	storeTestBooking(t, tenantCtx, "other", booking.StatusPending, booking.AppointmentModeInPerson, slot.Add(time.Hour))
	storeTestBooking(t, tenantCtx, "confirmed", booking.StatusPending, booking.AppointmentModeInPerson, slot.Add(2*time.Hour))
	conn := tenantCtx.Database.Conn
	if _, err := conn.Exec(`UPDATE bookings SET status = 'CONFIRMED' WHERE id = 'confirmed'`); err != nil {
		t.Fatal(err)
	}
	repo := tenantCtx.BookingRepo()
	for _, c := range []struct {
		id, hash string
		left     int
	}{
		{"held", hashHoldSecret("another secret"), 3}, {"confirmed", hashHoldSecret(bookingTestSecret), 3},
		{"missing", hashHoldSecret(bookingTestSecret), 3}, {"held", hashHoldSecret(bookingTestSecret), 2},
	} {
		if err := repo.DeleteHold(tenantCtx.TenantID, c.id, c.hash); err != nil {
			t.Fatal(err)
		}
		var bookings, secrets int
		if err := conn.QueryRow(`SELECT (SELECT COUNT(*) FROM bookings), (SELECT COUNT(*) FROM booking_holds)`).Scan(&bookings, &secrets); err != nil {
			t.Fatal(err)
		}
		if bookings != c.left || secrets != c.left {
			t.Errorf("%s: %d bookings and %d secrets left, want %d", c.id, bookings, secrets, c.left)
		}
	}
}

// A remote confirmation is queued and flagged together: a lost answer loses no email and
// sends none twice.
func TestRemoteConfirmationWithALostAnswerIsSentOnce(t *testing.T) {
	for _, landed := range []bool{true, false} {
		service, tenantCtx, _, _ := setupBookingServiceTest(t)
		storeTestBooking(t, tenantCtx, "b", booking.StatusConfirmed, booking.AppointmentModeRemote, bookingTestSlot())
		if _, err := tenantCtx.Database.Conn.Exec(`UPDATE bookings SET google_sync_status = 'SYNCED', google_event_id = 'event'`); err != nil {
			t.Fatal(err)
		}
		db := behindTurso(t, tenantCtx)
		db.lose("COMMIT", landed, func() error {
			_, err := tenantCtx.BookingRepo().QueueConfirmation(tenantCtx.TenantID, "b", service.emailWorker.Message(EmailJob{To: []string{"ada@example.com"}, Category: "bookings", TemplateName: "booking-remote-confirmed"}))
			return err
		})
		for range 2 {
			if _, err := service.SendUnsentRemoteConfirmations(tenantCtx, time.Now().UTC()); err != nil {
				t.Fatal(err)
			}
		}
		db.wantMail("in the end", "booking-remote-confirmed")
	}
}

// The sweep takes up the calendar work nobody is doing: an unclaimed create, an old claim
// that never finished, and the events of cancelled bookings. It leaves the rest alone.
func TestFinishGoogleSyncs(t *testing.T) {
	service, tenantCtx, google, _ := setupBookingServiceTest(t)
	now := time.Now().UTC()
	recent, old := now.Add(-time.Minute), now.Add(-(config.BookingHoldTimeout + 2*remoteConfirmationEmailMaxWait + time.Minute))
	future, past := now.Add(48*time.Hour).Truncate(time.Hour), now.Add(-time.Hour)
	confirmed, cancelled := booking.StatusConfirmed, booking.StatusCancelled
	cases := []struct {
		id          string
		status      booking.BookingStatus
		sync        booking.GoogleSyncStatus
		event       any
		start, made time.Time
		want        booking.GoogleSyncStatus
	}{
		{"never-started", confirmed, booking.GoogleSyncNotSynced, nil, future, recent, booking.GoogleSyncSynced},
		{"lost-claim", confirmed, booking.GoogleSyncPending, nil, future, old, booking.GoogleSyncSynced},
		{"running", confirmed, booking.GoogleSyncPending, nil, future, recent, booking.GoogleSyncPending},
		{"refused", confirmed, booking.GoogleSyncFailed, nil, future, old, booking.GoogleSyncFailed},
		{"past", confirmed, booking.GoogleSyncNotSynced, nil, past, old, booking.GoogleSyncNotSynced},
		{"past-claim", confirmed, booking.GoogleSyncPending, nil, past, old, booking.GoogleSyncPending},
		{"hold", booking.StatusPending, booking.GoogleSyncNotSynced, nil, future, recent, booking.GoogleSyncNotSynced},
		{"cancelled", cancelled, booking.GoogleSyncSynced, "event-a", future, recent, booking.GoogleSyncDeleteSynced},
		{"cancelled-interrupted", cancelled, booking.GoogleSyncDeletePend, "event-b", future, recent, booking.GoogleSyncDeleteSynced},
		// Cancelled while its create was claimed: looked up in the calendar, which the
		// stand-in refuses.
		{"cancelled-claimed", cancelled, booking.GoogleSyncPending, nil, future, recent, booking.GoogleSyncFailed},
		{"cancelled-done", cancelled, booking.GoogleSyncDeleteSynced, nil, future, recent, booking.GoogleSyncDeleteSynced},
		{"cancelled-refused", cancelled, booking.GoogleSyncFailed, "event-c", future, recent, booking.GoogleSyncFailed},
		{"cancelled-hold", cancelled, booking.GoogleSyncNotSynced, nil, future, recent, booking.GoogleSyncNotSynced},
		{"cancelled-past", cancelled, booking.GoogleSyncSynced, "event-d", past, old, booking.GoogleSyncSynced},
	}
	for _, c := range cases {
		if _, err := tenantCtx.Database.Conn.Exec(
			`INSERT INTO bookings (id, resource_ids, lead_id, start_time, end_time, status, google_sync_status, google_event_id, created_at) VALUES (?, '[]', ?, ?, ?, ?, ?, ?, ?)`,
			c.id, bookingTestLead, c.start, c.start.Add(30*time.Minute), string(c.status), string(c.sync), c.event, c.made); err != nil {
			t.Fatal(err)
		}
	}
	if found, err := service.FinishGoogleSyncs(tenantCtx, now); err != nil || found != 5 {
		t.Errorf("took up %d, %v; want 5", found, err)
	}
	if found, err := service.FinishGoogleSyncs(tenantCtx, now); err != nil || found != 0 {
		t.Errorf("a second pass took up %d, %v; want 0", found, err)
	}
	for _, c := range cases {
		b, err := tenantCtx.BookingRepo().FindByID(tenantCtx.TenantID, c.id)
		if err != nil || b == nil || b.GoogleSyncStatus != c.want {
			t.Errorf("%s = %+v, %v; want %s", c.id, b, err, c.want)
		}
	}
	if creates, deletes := googleCount(google, http.MethodPost), googleCount(google, http.MethodDelete); creates != 2 || deletes != 2 {
		t.Errorf("%d creates and %d deletes, want 2 and 2", creates, deletes)
	}
}

// An event that is gone already is removed as far as the booking goes; any other refusal
// is a failure.
func TestRemovingAGoneEventSucceeds(t *testing.T) {
	for status, want := range map[int]booking.GoogleSyncStatus{
		http.StatusNotFound: booking.GoogleSyncDeleteSynced, http.StatusGone: booking.GoogleSyncDeleteSynced, http.StatusForbidden: booking.GoogleSyncFailed,
	} {
		service, tenantCtx, google, _ := setupBookingServiceTest(t)
		storeTestBooking(t, tenantCtx, "b", booking.StatusCancelled, booking.AppointmentModeInPerson, bookingTestSlot())
		if _, err := tenantCtx.Database.Conn.Exec(`UPDATE bookings SET google_sync_status = 'SYNCED', google_event_id = 'event'`); err != nil {
			t.Fatal(err)
		}
		google.fail = status
		if _, err := service.FinishGoogleSyncs(tenantCtx, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		// A late second removal leaves a finished one finished.
		service.syncCancelledBookingToGoogle(tenantCtx, "b")
		if b, err := tenantCtx.BookingRepo().FindByID(tenantCtx.TenantID, "b"); err != nil || b.GoogleSyncStatus != want {
			t.Errorf("%d: %+v, %v; want %s", status, b, err, want)
		}
	}
}

// The outbox keeps the first message of an id.
func TestOutboxKeepsTheFirstMessageOfAnID(t *testing.T) {
	service, tenantCtx, _, outbox := setupBookingServiceTest(t)
	id := security.GenerateULID()
	for _, template := range []string{"first", "second"} {
		message := service.emailWorker.Message(EmailJob{To: []string{"a@example.com"}, TemplateName: template})
		message.ID = id
		if err := tenantCtx.EmailOutboxRepo().Create(tenantCtx.TenantID, message); err != nil {
			t.Fatal(err)
		}
	}
	if mail := queuedMail(t, outbox, 1); len(mail) != 1 || mail[0].TemplateName != "first" {
		t.Errorf("outbox = %v, want the first message only", mailTemplates(mail))
	}
}
