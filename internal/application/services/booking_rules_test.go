package services

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/booking"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

var weekdays = []string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"}

// setupHoldTest is setupBookingServiceTest with a schedule (UTC, 09:00 to 17:00 every
// day, no buffer, no maximum) and a free 30-minute service, svc-30.
func setupHoldTest(t *testing.T) (*BookingService, *tenant.Context, *bookingTestGoogle, *testOutbox) {
	t.Helper()
	service, tenantCtx, google, outbox := setupBookingServiceTest(t)
	hours := map[string]types.TimeBlock{}
	for _, day := range weekdays {
		hours[day] = types.TimeBlock{Start: "09:00", End: "17:00"}
	}
	tenantCtx.Config.BrandConfig.Scheduling = types.Scheduling{Timezone: "UTC", BusinessHours: hours}
	insertBunnyTestResource(t, tenantCtx, "svc-30", "svc-30", "service", map[string]any{"gid": "", "bookingLengthMinutes": 30})
	return service, tenantCtx, google, outbox
}

// holdTestDay is midnight UTC three days from now: inside the busy-time cache window.
func holdTestDay() time.Time {
	now := time.Now().UTC()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, 3)
}

func holdAt(service *BookingService, tenantCtx *tenant.Context, at time.Time, resourceIDs ...string) error {
	_, err := service.HoldSlot(context.Background(), tenantCtx, security.GenerateULID(), resourceIDs, bookingTestLead, at, "IN_PERSON")
	return err
}

func isInputError(err error) bool {
	var inputErr *BookingInputError
	return errors.As(err, &inputErr)
}

// A hold needs a trace id of the checkout's shape and at least one existing service;
// an empty list, an unknown id or no service at all is refused as invalid input.
func TestHoldRejectsEmptyUnknownOrNoService(t *testing.T) {
	service, tenantCtx, _, _ := setupHoldTest(t)
	insertBunnyTestResource(t, tenantCtx, "prod-1", "prod-1", "product", map[string]any{"gid": "gid://shopify/Product/1"})
	at := holdTestDay().Add(10 * time.Hour)

	if _, err := service.HoldSlot(context.Background(), tenantCtx, "not-a-ulid", []string{"svc-30"}, bookingTestLead, at, "IN_PERSON"); !isInputError(err) {
		t.Errorf("bad trace id: %v", err)
	}
	for name, ids := range map[string][]string{
		"empty":           {},
		"unknown":         {"missing"},
		"one unknown":     {"svc-30", "missing"},
		"product, no svc": {"prod-1"},
	} {
		if err := holdAt(service, tenantCtx, at, ids...); !isInputError(err) {
			t.Errorf("%s: %v, want invalid input", name, err)
		}
	}
	if err := holdAt(service, tenantCtx, at, "svc-30"); err != nil {
		t.Errorf("a service: %v", err)
	}
}

// A hold fits the schedule as the calendar builds slots: on the 15-minute grid from the
// weekday's opening, within its hours, on an open day, in the shop time zone (one case on
// Toronto's November DST change day).
func TestHoldScheduleRules(t *testing.T) {
	service, tenantCtx, _, _ := setupHoldTest(t)
	day := holdTestDay()

	refused := map[string]time.Time{
		"off grid":            day.Add(10*time.Hour + 5*time.Minute),
		"before opening":      day.Add(8*time.Hour + 45*time.Minute),
		"ending after close":  day.Add(16*time.Hour + 45*time.Minute),
		"starting at closing": day.Add(17 * time.Hour),
	}
	for name, at := range refused {
		if err := holdAt(service, tenantCtx, at, "svc-30"); !isInputError(err) {
			t.Errorf("%s: %v, want invalid input", name, err)
		}
	}
	for name, at := range map[string]time.Time{
		"opening":            day.Add(9 * time.Hour),
		"last slot":          day.Add(16*time.Hour + 30*time.Minute),
		"on the quarter":     day.Add(11*time.Hour + 15*time.Minute),
		"another valid slot": day.Add(13 * time.Hour),
	} {
		if err := holdAt(service, tenantCtx, at, "svc-30"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	closed := strings.ToLower(day.Weekday().String())
	delete(tenantCtx.Config.BrandConfig.Scheduling.BusinessHours, closed)
	if err := holdAt(service, tenantCtx, day.Add(14*time.Hour), "svc-30"); !isInputError(err) {
		t.Errorf("closed weekday: %v, want invalid input", err)
	}

	// 2027-11-07 is a Sunday; Toronto is on EST (UTC-5) from 02:00. Opening 09:00 is 14:00 UTC.
	tenantCtx.Config.BrandConfig.Scheduling.Timezone = "America/Toronto"
	tenantCtx.Config.BrandConfig.Scheduling.BusinessHours["sunday"] = types.TimeBlock{Start: "09:00", End: "17:00"}
	dst := time.Date(2027, 11, 7, 0, 0, 0, 0, time.UTC)
	if err := holdAt(service, tenantCtx, dst.Add(13*time.Hour), "svc-30"); !isInputError(err) {
		t.Errorf("DST day, 08:00 EST: %v, want invalid input", err)
	}
	if err := holdAt(service, tenantCtx, dst.Add(14*time.Hour), "svc-30"); err != nil {
		t.Errorf("DST day, 09:00 EST: %v", err)
	}
}

// The slot plus the buffer gap after it must not reach a booking, an unavailable block
// or the owner's Google busy time.
func TestHoldRespectsBufferAndGoogleBusy(t *testing.T) {
	service, tenantCtx, google, _ := setupHoldTest(t)
	day := holdTestDay()
	tenantCtx.Config.BrandConfig.Scheduling.BufferGapsMinutes = 15
	tenantCtx.Config.BrandConfig.Scheduling.UnavailableHours = []types.TimeBlock{{
		Start: day.Add(15 * time.Hour).Format(time.RFC3339),
		End:   day.Add(15*time.Hour + 30*time.Minute).Format(time.RFC3339),
	}}
	google.busy = []map[string]string{{
		"start": day.Add(13 * time.Hour).Format(time.RFC3339),
		"end":   day.Add(14 * time.Hour).Format(time.RFC3339),
	}}

	if err := holdAt(service, tenantCtx, day.Add(10*time.Hour), "svc-30"); err != nil {
		t.Fatalf("10:00: %v", err)
	}
	for name, at := range map[string]time.Time{
		"buffer reaches a booking":      day.Add(9*time.Hour + 30*time.Minute),
		"buffer reaches Google busy":    day.Add(12*time.Hour + 30*time.Minute),
		"inside Google busy":            day.Add(13 * time.Hour),
		"buffer reaches an unavailable": day.Add(14*time.Hour + 30*time.Minute),
	} {
		if err := holdAt(service, tenantCtx, at, "svc-30"); !errors.Is(err, ErrSlotUnavailable) {
			t.Errorf("%s: %v, want the slot refused", name, err)
		}
	}
	for name, at := range map[string]time.Time{
		"buffer ends at a booking": day.Add(9*time.Hour + 15*time.Minute),
		"after Google busy":        day.Add(14 * time.Hour),
	} {
		if err := holdAt(service, tenantCtx, at, "svc-30"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The guarded insert refuses an overlap that another process wrote after this one's
// check (a row written directly, bypassing the lock); a cancelled row does not block.
func TestHoldInsertGuardRefusesOverlap(t *testing.T) {
	_, tenantCtx, _, _ := setupHoldTest(t)
	day := holdTestDay()
	insertTestBooking(t, tenantCtx, "other-process", "[]", booking.StatusPending, booking.AppointmentModeInPerson, day.Add(10*time.Hour), day.Add(10*time.Hour+30*time.Minute))
	insertTestBooking(t, tenantCtx, "cancelled", "[]", booking.StatusCancelled, booking.AppointmentModeInPerson, day.Add(12*time.Hour), day.Add(12*time.Hour+30*time.Minute))

	store := func(id string, start time.Time, blockUntil time.Time) bool {
		stored, err := tenantCtx.BookingRepo().StoreHold(tenantCtx.TenantID, &booking.Booking{
			ID: id, ResourceIDs: []string{"svc-30"}, LeadID: bookingTestLead,
			StartTime: start, EndTime: start.Add(30 * time.Minute),
			Status: booking.StatusPending, AppointmentMode: booking.AppointmentModeInPerson, CreatedAt: time.Now().UTC(),
		}, blockUntil, hashHoldSecret(id))
		if err != nil {
			t.Fatal(err)
		}
		return stored
	}
	if store("overlap", day.Add(10*time.Hour+15*time.Minute), day.Add(10*time.Hour+45*time.Minute)) {
		t.Error("an overlapping hold was stored")
	}
	if store("buffer", day.Add(9*time.Hour+30*time.Minute), day.Add(10*time.Hour+15*time.Minute)) {
		t.Error("a hold whose buffer reaches the row was stored")
	}
	if !store("after", day.Add(10*time.Hour+30*time.Minute), day.Add(11*time.Hour)) {
		t.Error("an adjacent hold was refused")
	}
	if !store("over-cancelled", day.Add(12*time.Hour), day.Add(12*time.Hour+30*time.Minute)) {
		t.Error("a cancelled row blocked a hold")
	}
	if b, _ := tenantCtx.BookingRepo().FindByID(tenantCtx.TenantID, "overlap"); b != nil {
		t.Errorf("refused hold stored: %+v", b)
	}
}

// A service that a product binds is sold through that product: booked alone it is not
// confirmed free.
func TestConfirmRefusesProductBoundService(t *testing.T) {
	service, tenantCtx, _, _ := setupBookingServiceTest(t)
	insertBunnyTestResource(t, tenantCtx, "prod-bound", "prod-bound", "product", map[string]any{"gid": "gid://shopify/Product/2", "serviceBound": "service-bound"})
	storeTestServiceBooking(t, tenantCtx, "bound", map[string]any{"bookingLengthMinutes": 30})

	if err := service.ConfirmFreeBooking(tenantCtx, "bound", bookingTestSecret); !errors.Is(err, ErrPaymentRequired) {
		t.Errorf("bound service: %v, want payment required", err)
	}
	if b, _ := tenantCtx.BookingRepo().FindByID(tenantCtx.TenantID, "bound"); b == nil || b.Status != booking.StatusPending {
		t.Errorf("booking = %+v, want it still pending", b)
	}
}

// A cancelled booking cannot be confirmed again.
func TestConfirmCancelledReturnsConflict(t *testing.T) {
	service, tenantCtx, google, _ := setupBookingServiceTest(t)
	storeTestBooking(t, tenantCtx, "cancelled", booking.StatusCancelled, booking.AppointmentModeInPerson, bookingTestSlot())

	if err := service.ConfirmFreeBooking(tenantCtx, "cancelled", bookingTestSecret); !errors.Is(err, ErrBookingNotPending) {
		t.Errorf("free: %v, want not pending", err)
	}
	if err := service.ConfirmBooking(tenantCtx, "cancelled", "1001"); !errors.Is(err, ErrBookingNotPending) {
		t.Errorf("paid: %v, want not pending", err)
	}
	if b, _ := tenantCtx.BookingRepo().FindByID(tenantCtx.TenantID, "cancelled"); b == nil || b.Status != booking.StatusCancelled {
		t.Errorf("booking = %+v, want it still cancelled", b)
	}
	if calls := google.calls(); len(calls) != 0 {
		t.Errorf("google calls = %v", calls)
	}
}

// A second confirm of the same booking is refused and adds nothing.
func TestConfirmTwiceReturnsConflict(t *testing.T) {
	service, tenantCtx, _, mail := setupBookingServiceTest(t)
	storeTestBooking(t, tenantCtx, "twice", booking.StatusPending, booking.AppointmentModeInPerson, bookingTestSlot())

	if err := service.ConfirmFreeBooking(tenantCtx, "twice", bookingTestSecret); err != nil {
		t.Fatal(err)
	}
	waitForGoogleSync(t, tenantCtx, "twice", booking.GoogleSyncSynced)
	if err := service.ConfirmFreeBooking(tenantCtx, "twice", bookingTestSecret); !errors.Is(err, ErrBookingNotPending) {
		t.Errorf("second confirm: %v, want not pending", err)
	}
	if err := service.ConfirmFreeBooking(tenantCtx, "missing", bookingTestSecret); !errors.Is(err, ErrBookingNotFound) {
		t.Errorf("unknown booking: %v, want not found", err)
	}
	queuedMail(t, mail, 1)
}

// A redelivered orders/paid for the same order changes nothing; another order for the
// confirmed booking is refused.
func TestConfirmPaidSameOrderIsNoop(t *testing.T) {
	service, tenantCtx, google, mail := setupBookingServiceTest(t)
	storeTestBooking(t, tenantCtx, "paid", booking.StatusPending, booking.AppointmentModeInPerson, bookingTestSlot())

	if err := service.ConfirmBooking(tenantCtx, "paid", "1001"); err != nil {
		t.Fatal(err)
	}
	waitForGoogleSync(t, tenantCtx, "paid", booking.GoogleSyncSynced)
	queuedMail(t, mail, 1)

	if err := service.ConfirmBooking(tenantCtx, "paid", "1001"); err != nil {
		t.Errorf("redelivery: %v, want nil", err)
	}
	if err := service.ConfirmBooking(tenantCtx, "paid", "1002"); !errors.Is(err, ErrBookingNotPending) {
		t.Errorf("another order: %v, want not pending", err)
	}
	time.Sleep(50 * time.Millisecond)
	if more := queuedMail(t, mail, 0); len(more) != 0 {
		t.Errorf("further mail = %+v", more)
	}
	creates := 0
	for _, call := range google.calls() {
		if strings.HasPrefix(call, "POST /calendars/") {
			creates++
		}
	}
	if creates != 1 {
		t.Errorf("%d events created, want 1", creates)
	}
}

// orders/paid for a cancelled booking records the sale, mails the admin and returns nil,
// so Shopify does not retry.
func TestProcessOrdersPaidCancelledBookingReturnsNil(t *testing.T) {
	service, tenantCtx, _, mail := setupBookingServiceTest(t)
	if _, err := tenantCtx.Database.Conn.Exec(`CREATE TABLE IF NOT EXISTS sales (id TEXT PRIMARY KEY, lead_id TEXT, booking_id TEXT, shopify_order_id TEXT NOT NULL UNIQUE, total_amount TEXT NOT NULL, status TEXT NOT NULL, products TEXT NOT NULL, appointment_intent INTEGER NOT NULL DEFAULT 0, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	tenantCtx.Config.BrandConfig.AdminEmail = "owner@example.com"
	storeTestBooking(t, tenantCtx, "gone", booking.StatusCancelled, booking.AppointmentModeInPerson, bookingTestSlot())

	sales := NewSaleService(service.resourceService, service, service.emailWorker, tenantCtx.Logger)
	err := sales.ProcessOrdersPaid(tenantCtx, ShopifyPaidOrder{
		ID:             2001,
		TotalPrice:     "10.00",
		NoteAttributes: []ShopifyNoteAttribute{{Name: "bookingId", Value: "gone"}},
	})
	if err != nil {
		t.Fatalf("ProcessOrdersPaid: %v, want nil", err)
	}
	jobs := queuedMail(t, mail, 1)
	if len(jobs) != 1 || jobs[0].TemplateName != "orphaned-payment" || jobs[0].To[0] != "owner@example.com" {
		t.Errorf("mail = %+v", jobs)
	}
	if b, _ := tenantCtx.BookingRepo().FindByID(tenantCtx.TenantID, "gone"); b == nil || b.Status != booking.StatusCancelled {
		t.Errorf("booking = %+v, want it still cancelled", b)
	}
}

// A second sync of a confirmed booking creates no second event, and the event id is the
// booking's own: 64 characters Google accepts.
func TestGoogleSyncCreatesOnce(t *testing.T) {
	service, tenantCtx, google, _ := setupBookingServiceTest(t)
	storeTestBooking(t, tenantCtx, "once", booking.StatusPending, booking.AppointmentModeInPerson, bookingTestSlot())
	if err := service.ConfirmFreeBooking(tenantCtx, "once", bookingTestSecret); err != nil {
		t.Fatal(err)
	}
	waitForGoogleSync(t, tenantCtx, "once", booking.GoogleSyncSynced)
	service.syncConfirmedBookingToGoogle(tenantCtx, "once")

	var bodies []string
	for i, call := range google.calls() {
		if strings.HasPrefix(call, "POST /calendars/") {
			google.mu.Lock()
			bodies = append(bodies, google.bodies[i])
			google.mu.Unlock()
		}
	}
	if len(bodies) != 1 {
		t.Fatalf("%d events created, want 1", len(bodies))
	}
	id := bookingEventID(tenantCtx.TenantID, "once")
	if !regexp.MustCompile(`^[0-9a-v]{64}$`).MatchString(id) || !strings.Contains(bodies[0], `"id":"`+id+`"`) {
		t.Errorf("event id %q, body %s", id, bodies[0])
	}
}

// When Google answers that the event exists (409), the existing event is read and its id
// and Meet link stored as a success.
func TestGoogleSyncConflictFetchesExisting(t *testing.T) {
	service, tenantCtx, google, _ := setupBookingServiceTest(t)
	google.conflict = true
	storeTestBooking(t, tenantCtx, "conflict", booking.StatusPending, booking.AppointmentModeRemote, bookingTestSlot())
	if err := service.ConfirmFreeBooking(tenantCtx, "conflict", bookingTestSecret); err != nil {
		t.Fatal(err)
	}
	b := waitForGoogleSync(t, tenantCtx, "conflict", booking.GoogleSyncSynced)
	id := bookingEventID(tenantCtx.TenantID, "conflict")
	if _, read := google.called("GET /calendars/owner@example.com/events/" + id); !read {
		t.Errorf("google calls = %v, want the event read", google.calls())
	}
	if b.GoogleEventID == nil || *b.GoogleEventID != id || b.GoogleMeetURL == nil || *b.GoogleMeetURL != bookingTestMeetURL {
		t.Errorf("booking = %+v", b)
	}
}

func freeBusyCalls(google *bookingTestGoogle) int {
	n := 0
	for _, call := range google.calls() {
		if call == "POST /freeBusy" {
			n++
		}
	}
	return n
}

// Availability calls with different ranges inside the window share one Google read;
// a range past the window is read directly.
func TestBusyCacheOneFetchPerWindow(t *testing.T) {
	service, tenantCtx, google, _ := setupBookingServiceTest(t)
	now := time.Now().UTC()
	for _, r := range [][2]time.Time{
		{now, now.AddDate(0, 0, 30)},
		{now.Add(time.Minute), now.AddDate(0, 0, 30).Add(time.Minute)},
		{now.Add(time.Hour), now.Add(2 * time.Hour)},
	} {
		if _, err := service.GetAvailability(context.Background(), tenantCtx, r[0], r[1]); err != nil {
			t.Fatal(err)
		}
	}
	if n := freeBusyCalls(google); n != 1 {
		t.Errorf("%d Google reads inside the window, want 1", n)
	}
	if _, err := service.GetAvailability(context.Background(), tenantCtx, now.AddDate(0, 0, 40), now.AddDate(0, 0, 41)); err != nil {
		t.Fatal(err)
	}
	if n := freeBusyCalls(google); n != 2 {
		t.Errorf("%d Google reads after a range past the window, want 2", n)
	}
}

// A failed read answers an error and is not cached: the next call reads again.
func TestBusyCacheDoesNotCacheErrors(t *testing.T) {
	service, tenantCtx, google, _ := setupBookingServiceTest(t)
	now := time.Now().UTC()
	google.fail = http.StatusInternalServerError
	if _, err := service.GetAvailability(context.Background(), tenantCtx, now, now.AddDate(0, 0, 30)); err == nil {
		t.Fatal("availability answered while Google failed")
	}
	google.mu.Lock()
	google.fail = 0
	google.mu.Unlock()
	if _, err := service.GetAvailability(context.Background(), tenantCtx, now, now.AddDate(0, 0, 30)); err != nil {
		t.Fatalf("after Google recovered: %v", err)
	}
	if _, err := service.GetAvailability(context.Background(), tenantCtx, now, now.AddDate(0, 0, 30)); err != nil {
		t.Fatal(err)
	}
	if n := freeBusyCalls(google); n != 2 {
		t.Errorf("%d Google reads, want 2 (the failure, then one cached success)", n)
	}
}

// A token refresh stops at the request's end instead of sleeping through its back-off.
func TestEnsureAccessTokenStopsOnContextCancel(t *testing.T) {
	_, tenantCtx, _, _ := setupBookingServiceTest(t)
	tenantCtx.Config.GoogleAccessToken = ""
	calendar := NewGoogleCalendarService(tenantCtx.Logger, NewGoogleOAuthService(tenantCtx.Logger), nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	started := time.Now()
	_, err := calendar.ensureAccessToken(ctx, tenantCtx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Errorf("returned after %v, want before the back-off", elapsed)
	}
}

// The confirm update itself moves only a PENDING row, so a confirm from another process
// cannot confirm a booking this one cancelled or confirmed.
func TestConfirmPendingOnlyFromPending(t *testing.T) {
	_, tenantCtx, _, _ := setupBookingServiceTest(t)
	repo := tenantCtx.BookingRepo()
	for id, status := range map[string]booking.BookingStatus{"p": booking.StatusPending, "c": booking.StatusConfirmed, "x": booking.StatusCancelled} {
		storeTestBooking(t, tenantCtx, id, status, booking.AppointmentModeInPerson, bookingTestSlot())
	}
	for id, want := range map[string]bool{"p": true, "c": false, "x": false, "missing": false} {
		got, err := repo.ConfirmPending(tenantCtx.TenantID, id, nil)
		if err != nil || got != want {
			t.Errorf("%s: %v (%v), want %v", id, got, err, want)
		}
	}
	if b, _ := repo.FindByID(tenantCtx.TenantID, "x"); b == nil || b.Status != booking.StatusCancelled {
		t.Errorf("cancelled row = %+v", b)
	}
}
