package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/booking"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

func holdRowCount(t *testing.T, tenantCtx *tenant.Context, id string) int {
	t.Helper()
	var n int
	if err := tenantCtx.Database.Conn.QueryRow(`SELECT COUNT(*) FROM booking_holds WHERE booking_id = ?`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A hold returns its secret once and stores only its hash.
func TestHoldReturnsSecretAndStoresHash(t *testing.T) {
	service, tenantCtx, _, _ := setupHoldTest(t)
	traceID := security.GenerateULID()
	held, err := service.HoldSlot(context.Background(), tenantCtx, traceID, []string{"svc-30"}, bookingTestLead, holdTestDay().Add(10*time.Hour), "IN_PERSON")
	if err != nil {
		t.Fatal(err)
	}
	if len(held.HoldSecret) != 43 {
		t.Errorf("secret %q, want 32 bytes in base64url", held.HoldSecret)
	}
	stored, found, err := tenantCtx.BookingRepo().FindHoldSecretHash(tenantCtx.TenantID, traceID)
	if err != nil || !found || stored != hashHoldSecret(held.HoldSecret) || stored == held.HoldSecret {
		t.Errorf("stored %q (%v, %v), want the secret's hash", stored, found, err)
	}
}

// Release needs the secret: missing and wrong are refused; the right one deletes the
// booking and its secret row; a release of a gone hold is not an error. A hold with no
// stored secret (made before secrets) is refused.
func TestReleaseRequiresSecret(t *testing.T) {
	service, tenantCtx, _, _ := setupBookingServiceTest(t)
	storeTestBooking(t, tenantCtx, "hold", booking.StatusPending, booking.AppointmentModeInPerson, bookingTestSlot())

	for name, secret := range map[string]string{"missing": "", "wrong": "not-the-secret"} {
		if err := service.ReleaseHold(tenantCtx, "hold", secret); !errors.Is(err, ErrHoldSecretMismatch) {
			t.Errorf("%s secret: %v, want a mismatch", name, err)
		}
	}
	if b, _ := tenantCtx.BookingRepo().FindByID(tenantCtx.TenantID, "hold"); b == nil {
		t.Fatal("a refused release deleted the hold")
	}
	if err := service.ReleaseHold(tenantCtx, "hold", bookingTestSecret); err != nil {
		t.Fatal(err)
	}
	if b, _ := tenantCtx.BookingRepo().FindByID(tenantCtx.TenantID, "hold"); b != nil {
		t.Errorf("released hold still stored: %+v", b)
	}
	if n := holdRowCount(t, tenantCtx, "hold"); n != 0 {
		t.Errorf("%d secret rows left", n)
	}
	if err := service.ReleaseHold(tenantCtx, "hold", ""); err != nil {
		t.Errorf("release of a gone hold: %v", err)
	}

	storeTestBooking(t, tenantCtx, "old-hold", booking.StatusPending, booking.AppointmentModeInPerson, bookingTestSlot().Add(time.Hour))
	if _, err := tenantCtx.Database.Conn.Exec(`DELETE FROM booking_holds WHERE booking_id = 'old-hold'`); err != nil {
		t.Fatal(err)
	}
	if err := service.ReleaseHold(tenantCtx, "old-hold", bookingTestSecret); !errors.Is(err, ErrHoldSecretMismatch) {
		t.Errorf("hold without a secret row: %v, want a mismatch", err)
	}
}

// Free confirm needs the secret; with it the booking is confirmed and the secret row removed.
func TestConfirmFreeRequiresSecret(t *testing.T) {
	service, tenantCtx, _, _ := setupBookingServiceTest(t)
	storeTestBooking(t, tenantCtx, "free", booking.StatusPending, booking.AppointmentModeInPerson, bookingTestSlot())

	for name, secret := range map[string]string{"missing": "", "wrong": "not-the-secret"} {
		if err := service.ConfirmFreeBooking(tenantCtx, "free", secret); !errors.Is(err, ErrHoldSecretMismatch) {
			t.Errorf("%s secret: %v, want a mismatch", name, err)
		}
	}
	if err := service.ConfirmFreeBooking(tenantCtx, "free", bookingTestSecret); err != nil {
		t.Fatal(err)
	}
	waitForGoogleSync(t, tenantCtx, "free", booking.GoogleSyncSynced)
	if n := holdRowCount(t, tenantCtx, "free"); n != 0 {
		t.Errorf("%d secret rows left after confirm", n)
	}
}

// The paid confirm needs no secret and removes the secret row.
func TestConfirmPaidRemovesHoldRow(t *testing.T) {
	service, tenantCtx, _, _ := setupBookingServiceTest(t)
	storeTestBooking(t, tenantCtx, "paid", booking.StatusPending, booking.AppointmentModeInPerson, bookingTestSlot())
	if err := service.ConfirmPaidBooking(tenantCtx, "paid", "3001"); err != nil {
		t.Fatal(err)
	}
	waitForGoogleSync(t, tenantCtx, "paid", booking.GoogleSyncSynced)
	if n := holdRowCount(t, tenantCtx, "paid"); n != 0 {
		t.Errorf("%d secret rows left after the paid confirm", n)
	}
}

// The expiry sweep deletes expired holds and their secret rows, and keeps the rows of
// holds still pending.
func TestDeleteExpiredPendingRemovesHoldRows(t *testing.T) {
	_, tenantCtx, _, _ := setupBookingServiceTest(t)
	storeTestBooking(t, tenantCtx, "expired", booking.StatusPending, booking.AppointmentModeInPerson, bookingTestSlot())
	if _, err := tenantCtx.Database.Conn.Exec(`UPDATE bookings SET created_at = ? WHERE id = 'expired'`, time.Now().UTC().Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	storeTestBooking(t, tenantCtx, "fresh", booking.StatusPending, booking.AppointmentModeInPerson, bookingTestSlot().Add(time.Hour))

	deleted, err := tenantCtx.BookingRepo().DeleteExpiredPending(tenantCtx.TenantID, time.Now().UTC().Add(-time.Hour), time.Now().UTC().Add(-booking.CheckoutHoldTimeout))
	if err != nil || deleted != 1 {
		t.Fatalf("deleted %d (%v), want 1", deleted, err)
	}
	if n := holdRowCount(t, tenantCtx, "expired"); n != 0 {
		t.Errorf("expired hold's secret row kept")
	}
	if n := holdRowCount(t, tenantCtx, "fresh"); n != 1 {
		t.Errorf("pending hold's secret row removed")
	}
}
