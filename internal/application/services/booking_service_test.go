package services

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/booking"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

const (
	bookingTestLead    = "lead-1"
	bookingTestMeetURL = "https://meet.google.com/abc-defg-hij"
	// bookingTestSecret is the hold secret of every pending fixture booking.
	bookingTestSecret = "test-hold-secret"
)

// bookingTestGoogle stands in for the Google Calendar API. It records every request and
// answers each call with fail's status when that is set.
type bookingTestGoogle struct {
	mu       sync.Mutex
	requests []string
	bodies   []string
	fail     int
	busy     []map[string]string
	// conflict answers every event insert with 409, as Google does for an id it has.
	conflict bool
}

func (g *bookingTestGoogle) calls() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.requests...)
}

func (g *bookingTestGoogle) called(prefix string) (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for index, request := range g.requests {
		if strings.HasPrefix(request, prefix) {
			return g.bodies[index], true
		}
	}
	return "", false
}

func (g *bookingTestGoogle) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)

	g.mu.Lock()
	g.requests = append(g.requests, r.Method+" "+r.URL.Path)
	g.bodies = append(g.bodies, string(raw))
	fail := g.fail
	busy := g.busy
	conflict := g.conflict
	g.mu.Unlock()

	if fail != 0 {
		http.Error(w, `{"error":"backend error"}`, fail)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/freeBusy":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"calendars": map[string]any{"owner@example.com": map[string]any{"busy": busy}},
		})
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/events"):
		if conflict {
			http.Error(w, `{"error":{"code":409,"message":"The requested identifier already exists."}}`, http.StatusConflict)
			return
		}
		var payload map[string]any
		_ = json.Unmarshal(raw, &payload)
		event := map[string]any{"id": payload["id"]}
		if r.URL.Query().Get("conferenceDataVersion") == "1" {
			event["hangoutLink"] = bookingTestMeetURL
		}
		_ = json.NewEncoder(w).Encode(event)
	case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/events/"):
		id := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "hangoutLink": bookingTestMeetURL})
	case r.Method == http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

// setupBookingServiceTest returns a booking service whose Calendar calls go to a
// stand-in for Google, a tenant with Calendar connected, and its email outbox. The
// worker never runs, so every queued confirmation stays in the outbox.
func setupBookingServiceTest(t *testing.T) (*BookingService, *tenant.Context, *bookingTestGoogle, *testOutbox) {
	t.Helper()

	resourceService, tenantCtx := setupBunnyResourceTest(t)
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS leads (id TEXT PRIMARY KEY, first_name TEXT NOT NULL, email TEXT NOT NULL UNIQUE, password_hash TEXT NOT NULL, contact_persona TEXT NOT NULL, short_bio TEXT, encrypted_email TEXT, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, changed TIMESTAMP)`,
		`CREATE TABLE IF NOT EXISTS bookings (id TEXT PRIMARY KEY, resource_ids TEXT NOT NULL, lead_id TEXT REFERENCES leads(id), start_time TIMESTAMP NOT NULL, end_time TIMESTAMP NOT NULL, status TEXT NOT NULL, shopify_order_id TEXT, appointment_mode TEXT NOT NULL DEFAULT 'IN_PERSON', google_event_id TEXT, google_meet_url TEXT, google_sync_status TEXT NOT NULL DEFAULT 'NOT_SYNCED', google_last_error TEXT, confirmation_email_sent INTEGER NOT NULL DEFAULT 0, link_added_email_sent INTEGER NOT NULL DEFAULT 0, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE TABLE IF NOT EXISTS booking_holds (booking_id TEXT PRIMARY KEY, secret_hash TEXT NOT NULL, created_at TIMESTAMP NOT NULL)`,
		testEmailOutboxDDL,
		// A stored lead always has its changed time set.
		`INSERT INTO leads (id, first_name, email, password_hash, contact_persona, changed) VALUES ('` + bookingTestLead + `', 'Ada', 'ada@example.com', 'x', 'major', CURRENT_TIMESTAMP)`,
	} {
		if _, err := tenantCtx.Database.Conn.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}

	tenantCtx.Config.GoogleOAuthClientID = "client"
	tenantCtx.Config.GoogleOAuthClientSecret = "secret"
	tenantCtx.Config.GoogleCalendarID = "owner@example.com"
	tenantCtx.Config.GoogleRefreshToken = "calendar-refresh"
	tenantCtx.Config.GoogleAccessToken = "calendar-access"
	tenantCtx.Config.GoogleTokenExpiry = time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	tenantCtx.Config.BrandConfig = &types.BrandConfig{}

	google := &bookingTestGoogle{}
	server := httptest.NewServer(google)
	previous := googleCalendarAPIBase
	googleCalendarAPIBase = server.URL
	t.Cleanup(func() {
		googleCalendarAPIBase = previous
		server.Close()
	})

	emailWorker := NewEmailWorker(nil, nil, nil, tenantCtx.Logger)
	calendarService := NewGoogleCalendarService(tenantCtx.Logger, nil, nil)
	return NewBookingService(tenantCtx.Logger, resourceService, emailWorker, calendarService), tenantCtx, google, &testOutbox{tenantCtx: tenantCtx, seen: map[string]bool{}}
}

func storeTestBooking(t *testing.T, tenantCtx *tenant.Context, id string, status booking.BookingStatus, mode booking.AppointmentMode, start time.Time) {
	t.Helper()
	insertTestBooking(t, tenantCtx, id, "[]", status, mode, start, start.Add(30*time.Minute))
}

// insertTestBooking writes a booking row directly, bypassing the hold rules and the
// guarded insert, as a fixture or as a booking another process wrote. A pending one
// gets bookingTestSecret as its hold secret.
func insertTestBooking(t *testing.T, tenantCtx *tenant.Context, id, resourceIDsJSON string, status booking.BookingStatus, mode booking.AppointmentMode, start, end time.Time) {
	t.Helper()
	_, err := tenantCtx.Database.Conn.Exec(
		`INSERT INTO bookings (id, resource_ids, lead_id, start_time, end_time, status, appointment_mode, google_sync_status, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, resourceIDsJSON, bookingTestLead, start, end, string(status), string(mode), string(booking.GoogleSyncNotSynced), time.Now().UTC(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if status == booking.StatusPending {
		if _, err := tenantCtx.Database.Conn.Exec(
			`INSERT INTO booking_holds (booking_id, secret_hash, created_at) VALUES (?, ?, ?)`,
			id, hashHoldSecret(bookingTestSecret), time.Now().UTC(),
		); err != nil {
			t.Fatal(err)
		}
	}
}

// waitForGoogleSync waits for the booking's Google sync, which runs after the call
// returns, to reach one of the given states.
func waitForGoogleSync(t *testing.T, tenantCtx *tenant.Context, id string, want ...booking.GoogleSyncStatus) *booking.Booking {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		b, err := tenantCtx.BookingRepo().FindByID(tenantCtx.TenantID, id)
		if err != nil || b == nil {
			t.Fatalf("load booking %s: %v", id, err)
		}
		for _, status := range want {
			if b.GoogleSyncStatus == status {
				return b
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("booking %s: google sync status = %s, want one of %v", id, b.GoogleSyncStatus, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// queuedMail returns the outbox rows queued since the last call, waiting until there
// are at least want. Anything beyond what was expected is returned too, so the caller
// sees it.
func queuedMail(t *testing.T, outbox *testOutbox, want int) []queuedEmail {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		emails := outbox.unseen(t)
		if len(emails) >= want {
			for _, e := range emails {
				outbox.seen[e.ID] = true
			}
			return emails
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d emails queued, want %d", len(emails), want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func bookingTestSlot() time.Time {
	return time.Now().UTC().Add(48 * time.Hour).Truncate(time.Hour)
}

// The owner's busy times in Google are listed beside the site's own bookings.
func TestGetAvailabilityAddsGoogleBusyTimes(t *testing.T) {
	service, tenantCtx, google, _ := setupBookingServiceTest(t)
	slot := bookingTestSlot()
	storeTestBooking(t, tenantCtx, "own-1", booking.StatusConfirmed, booking.AppointmentModeInPerson, slot)
	busyStart := slot.Add(2 * time.Hour)
	google.busy = []map[string]string{{
		"start": busyStart.Format(time.RFC3339),
		"end":   busyStart.Add(time.Hour).Format(time.RFC3339),
	}}

	got, err := service.GetAvailability(context.Background(), tenantCtx, slot.Add(-time.Hour), slot.Add(6*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("%d entries, want the site's booking and the Google busy time", len(got))
	}
	if !got[0].Start.Equal(slot) || !got[1].Start.Equal(busyStart) || !got[1].End.Equal(busyStart.Add(time.Hour)) {
		t.Errorf("entries = %v to %v, %v to %v", got[0].Start, got[0].End, got[1].Start, got[1].End)
	}
	if calls := google.calls(); len(calls) != 1 || calls[0] != "POST /freeBusy" {
		t.Errorf("google calls = %v", calls)
	}
}

// A failed busy-time read is an error: no list is returned without the owner's busy times.
func TestGetAvailabilityFailsWhenGoogleFails(t *testing.T) {
	service, tenantCtx, google, _ := setupBookingServiceTest(t)
	slot := bookingTestSlot()
	storeTestBooking(t, tenantCtx, "own-1", booking.StatusConfirmed, booking.AppointmentModeInPerson, slot)
	google.fail = http.StatusInternalServerError

	got, err := service.GetAvailability(context.Background(), tenantCtx, slot.Add(-time.Hour), slot.Add(6*time.Hour))
	if err == nil || got != nil {
		t.Fatalf("bookings = %v, err = %v; want an error and no list", got, err)
	}
	if !strings.Contains(err.Error(), "failed to load Google busy ranges") {
		t.Errorf("err = %v", err)
	}
}

// Without Calendar there is no availability either: no silent list of the site's own
// bookings. Google is not called.
func TestGetAvailabilityFailsWithoutCalendar(t *testing.T) {
	service, tenantCtx, google, _ := setupBookingServiceTest(t)
	tenantCtx.Config.GoogleRefreshToken = ""
	slot := bookingTestSlot()

	got, err := service.GetAvailability(context.Background(), tenantCtx, slot.Add(-time.Hour), slot.Add(6*time.Hour))
	if err == nil || got != nil {
		t.Fatalf("bookings = %v, err = %v; want an error and no list", got, err)
	}
	if calls := google.calls(); len(calls) != 0 {
		t.Errorf("google calls = %v, want none", calls)
	}
}

// An in-person booking is confirmed, mailed at once and added to the owner's calendar.
func TestConfirmInPersonBooking(t *testing.T) {
	service, tenantCtx, google, mail := setupBookingServiceTest(t)
	storeTestBooking(t, tenantCtx, "trace-1", booking.StatusPending, booking.AppointmentModeInPerson, bookingTestSlot())

	if err := service.ConfirmFreeBooking(tenantCtx, "trace-1", bookingTestSecret); err != nil {
		t.Fatal(err)
	}
	jobs := queuedMail(t, mail, 1)
	if len(jobs) != 1 || jobs[0].TemplateName != "booking-confirmed" || jobs[0].To[0] != "ada@example.com" {
		t.Errorf("mail = %+v", jobs)
	}

	b := waitForGoogleSync(t, tenantCtx, "trace-1", booking.GoogleSyncSynced)
	if b.Status != booking.StatusConfirmed || !b.ConfirmationEmailSent || b.GoogleEventID == nil || *b.GoogleEventID != bookingEventID(tenantCtx.TenantID, "trace-1") || b.GoogleMeetURL != nil {
		t.Errorf("booking = %+v", b)
	}
	body, created := google.called("POST /calendars/owner@example.com/events")
	if !created || strings.Contains(body, "conferenceData") {
		t.Errorf("event created = %v, body = %s", created, body)
	}
	if more := queuedMail(t, mail, 0); len(more) != 0 {
		t.Errorf("further mail = %+v", more)
	}
}

// storeTestServiceBooking stores a pending booking of one service resource with the given
// options payload.
func storeTestServiceBooking(t *testing.T, tenantCtx *tenant.Context, id string, payload map[string]any) {
	t.Helper()
	insertBunnyTestResource(t, tenantCtx, "service-"+id, "service-"+id, "service", payload)
	start := bookingTestSlot()
	insertTestBooking(t, tenantCtx, id, `["service-`+id+`"]`, booking.StatusPending, booking.AppointmentModeInPerson, start, start.Add(30*time.Minute))
}

// A service made in StoryKeep is stored with an empty gid and is free: it is confirmed
// without an order. A service linked to a Shopify product is not.
func TestConfirmRefusesGidService(t *testing.T) {
	service, tenantCtx, _, _ := setupBookingServiceTest(t)

	storeTestServiceBooking(t, tenantCtx, "free-empty", map[string]any{"gid": "", "bookingLengthMinutes": 30})
	if err := service.ConfirmFreeBooking(tenantCtx, "free-empty", bookingTestSecret); err != nil {
		t.Errorf("a service with an empty gid: %v", err)
	}
	waitForGoogleSync(t, tenantCtx, "free-empty", booking.GoogleSyncSynced)
	storeTestServiceBooking(t, tenantCtx, "free-none", map[string]any{"bookingLengthMinutes": 30})
	if err := service.ConfirmFreeBooking(tenantCtx, "free-none", bookingTestSecret); err != nil {
		t.Errorf("a service with no gid: %v", err)
	}
	waitForGoogleSync(t, tenantCtx, "free-none", booking.GoogleSyncSynced)

	storeTestServiceBooking(t, tenantCtx, "paid", map[string]any{"gid": "gid://shopify/Product/1", "bookingLengthMinutes": 30})
	err := service.ConfirmFreeBooking(tenantCtx, "paid", bookingTestSecret)
	if !errors.Is(err, ErrPaymentRequired) {
		t.Errorf("a service with a Shopify gid: err = %v, want a refusal", err)
	}
	stored, findErr := tenantCtx.BookingRepo().FindByID(tenantCtx.TenantID, "paid")
	if findErr != nil || stored == nil || stored.Status != booking.StatusPending {
		t.Errorf("the refused booking = %+v (%v), want it still pending", stored, findErr)
	}
}

// A remote booking's one confirmation waits for the calendar event and carries its Meet link.
func TestConfirmRemoteBookingWaitsForTheMeetLink(t *testing.T) {
	service, tenantCtx, google, mail := setupBookingServiceTest(t)
	storeTestBooking(t, tenantCtx, "trace-2", booking.StatusPending, booking.AppointmentModeRemote, bookingTestSlot())

	if err := service.ConfirmFreeBooking(tenantCtx, "trace-2", bookingTestSecret); err != nil {
		t.Fatal(err)
	}
	b := waitForGoogleSync(t, tenantCtx, "trace-2", booking.GoogleSyncSynced)
	if b.GoogleMeetURL == nil || *b.GoogleMeetURL != bookingTestMeetURL {
		t.Fatalf("meet link = %v", b.GoogleMeetURL)
	}
	body, created := google.called("POST /calendars/owner@example.com/events")
	if !created || !strings.Contains(body, "hangoutsMeet") {
		t.Errorf("event created = %v, body = %s", created, body)
	}

	jobs := queuedMail(t, mail, 1)
	if len(jobs) != 1 || jobs[0].TemplateName != "booking-remote-confirmed" || jobs[0].Data["GoogleMeetURL"] != bookingTestMeetURL {
		t.Errorf("mail = %+v", jobs)
	}
	if b, _ := tenantCtx.BookingRepo().FindByID(tenantCtx.TenantID, "trace-2"); b == nil || !b.ConfirmationEmailSent {
		t.Errorf("confirmation not marked sent: %+v", b)
	}
}

// The failure path that stays: when Google cannot create the event the sync is recorded
// as failed and the remote confirmation is still sent, without a link.
func TestConfirmRemoteBookingWhenGoogleFails(t *testing.T) {
	service, tenantCtx, google, mail := setupBookingServiceTest(t)
	storeTestBooking(t, tenantCtx, "trace-3", booking.StatusPending, booking.AppointmentModeRemote, bookingTestSlot())
	google.fail = http.StatusInternalServerError

	if err := service.ConfirmFreeBooking(tenantCtx, "trace-3", bookingTestSecret); err != nil {
		t.Fatal(err)
	}
	b := waitForGoogleSync(t, tenantCtx, "trace-3", booking.GoogleSyncFailed)
	if b.Status != booking.StatusConfirmed || b.GoogleMeetURL != nil {
		t.Errorf("booking = %+v", b)
	}

	jobs := queuedMail(t, mail, 1)
	if len(jobs) != 1 || jobs[0].TemplateName != "booking-remote-confirmed" {
		t.Fatalf("mail = %+v", jobs)
	}
	if _, hasLink := jobs[0].Data["GoogleMeetURL"]; hasLink {
		t.Errorf("mail carries a Meet link: %+v", jobs[0].Data)
	}
}

// A cancelled booking is mailed and its event is deleted from the owner's calendar.
func TestCancelBookingDeletesTheCalendarEvent(t *testing.T) {
	service, tenantCtx, google, mail := setupBookingServiceTest(t)
	storeTestBooking(t, tenantCtx, "trace-4", booking.StatusPending, booking.AppointmentModeInPerson, bookingTestSlot())
	if err := service.ConfirmFreeBooking(tenantCtx, "trace-4", bookingTestSecret); err != nil {
		t.Fatal(err)
	}
	waitForGoogleSync(t, tenantCtx, "trace-4", booking.GoogleSyncSynced)
	queuedMail(t, mail, 1)

	if err := service.CancelBooking(tenantCtx, "trace-4"); err != nil {
		t.Fatal(err)
	}
	b := waitForGoogleSync(t, tenantCtx, "trace-4", booking.GoogleSyncDeleteSynced)
	if b.Status != booking.StatusCancelled || b.GoogleEventID != nil {
		t.Errorf("booking = %+v", b)
	}
	if _, deleted := google.called("DELETE /calendars/owner@example.com/events/" + bookingEventID(tenantCtx.TenantID, "trace-4")); !deleted {
		t.Errorf("google calls = %v, want the event deleted", google.calls())
	}
	if jobs := queuedMail(t, mail, 1); len(jobs) != 1 || jobs[0].TemplateName != "booking-cancelled" {
		t.Errorf("mail = %+v", jobs)
	}
}

// Max Duration 0 means no limit: a 90-minute hold is stored at its full length. A set
// maximum caps it.
func TestHoldMaxLengthZeroIsUnlimited(t *testing.T) {
	service, tenantCtx, _, _ := setupHoldTest(t)
	insertBunnyTestResource(t, tenantCtx, "service-long", "service-long", "service", map[string]any{"gid": "", "bookingLengthMinutes": 90})
	start := holdTestDay().Add(10 * time.Hour)

	unlimited := security.GenerateULID()
	held, err := service.HoldSlot(context.Background(), tenantCtx, unlimited, []string{"service-long"}, bookingTestLead, start, "IN_PERSON")
	if err != nil {
		t.Fatalf("max 0: hold refused: %v", err)
	}
	if got := held.EndTime.Sub(held.StartTime); got != 90*time.Minute {
		t.Errorf("max 0: hold length %v, want 90m", got)
	}

	tenantCtx.Config.BrandConfig.Scheduling.MaxLengthMinutes = 60
	later := start.Add(3 * time.Hour)
	capped := security.GenerateULID()
	if _, err := service.HoldSlot(context.Background(), tenantCtx, capped, []string{"service-long"}, bookingTestLead, later, "IN_PERSON"); err != nil {
		t.Fatalf("max 60: hold refused: %v", err)
	}
	stored, err := tenantCtx.BookingRepo().FindByID(tenantCtx.TenantID, capped)
	if err != nil || stored == nil {
		t.Fatalf("capped hold not stored: %v", err)
	}
	if got := stored.EndTime.Sub(stored.StartTime); got != 60*time.Minute {
		t.Errorf("max 60: hold length %v, want 60m", got)
	}
}
