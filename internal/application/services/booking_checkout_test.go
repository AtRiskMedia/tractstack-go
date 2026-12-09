package services

import (
	"errors"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/booking"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// A hold may go to checkout only while pending and within its hold timeout (or already in
// checkout), and only with its secret.
func TestCheckoutHoldRules(t *testing.T) {
	service, tenantCtx, _, _ := setupBookingServiceTest(t)
	storeTestBooking(t, tenantCtx, "held", booking.StatusPending, booking.AppointmentModeInPerson, bookingTestSlot())
	storeTestBooking(t, tenantCtx, "done", booking.StatusConfirmed, booking.AppointmentModeInPerson, bookingTestSlot().Add(time.Hour))
	now := time.Now().UTC()

	for _, c := range []struct {
		name, id, secret string
		at               time.Time
		want             error
	}{
		{"unknown", "missing", bookingTestSecret, now, ErrBookingNotFound},
		{"no secret", "held", "", now, ErrHoldSecretMismatch},
		{"wrong secret", "held", "wrong", now, ErrHoldSecretMismatch},
		{"expired", "held", bookingTestSecret, now.Add(config.BookingHoldTimeout + time.Minute), ErrHoldExpired},
		{"confirmed", "done", bookingTestSecret, now, ErrBookingNotPending},
		{"held", "held", bookingTestSecret, now, nil},
	} {
		if err := service.CheckCheckoutHold(tenantCtx, c.id, c.secret, c.at); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}

	if moved, err := service.MoveHoldToCheckout(tenantCtx, "held"); err != nil || !moved {
		t.Fatalf("move: %v %v", moved, err)
	}
	if moved, _ := service.MoveHoldToCheckout(tenantCtx, "held"); moved {
		t.Error("moved twice")
	}
	// A repeated checkout for the same hold, with its secret, is accepted.
	if err := service.CheckCheckoutHold(tenantCtx, "held", bookingTestSecret, now.Add(2*time.Hour)); err != nil {
		t.Errorf("in checkout: %v, want nil", err)
	}
	if err := service.CheckCheckoutHold(tenantCtx, "held", "wrong", now); !errors.Is(err, ErrHoldSecretMismatch) {
		t.Errorf("in checkout, wrong secret: %v", err)
	}
}

// A hold in checkout cannot be released by the buyer, with or without its secret.
func TestCheckoutHoldReleaseRefused(t *testing.T) {
	service, tenantCtx, _, _ := setupBookingServiceTest(t)
	storeTestBooking(t, tenantCtx, "held", booking.StatusPending, booking.AppointmentModeInPerson, bookingTestSlot())
	if _, err := service.MoveHoldToCheckout(tenantCtx, "held"); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{bookingTestSecret, "", "wrong"} {
		if err := service.ReleaseHold(tenantCtx, "held", secret); !errors.Is(err, ErrHoldInCheckout) {
			t.Errorf("release with %q: %v, want ErrHoldInCheckout", secret, err)
		}
	}
	if b, _ := tenantCtx.BookingRepo().FindByID(tenantCtx.TenantID, "held"); b == nil || b.Status != booking.StatusInCheckout {
		t.Errorf("booking = %+v, want it still in checkout", b)
	}
}

// The sweep removes pending holds after the hold timeout and holds in checkout after 24
// hours, each with its secret; a younger hold in checkout keeps its secret.
func TestCheckoutHoldExpiryBoundaries(t *testing.T) {
	_, tenantCtx, _, _ := setupBookingServiceTest(t)
	conn := tenantCtx.Database.Conn
	now := time.Now().UTC()
	start := bookingTestSlot()
	for i, row := range []struct {
		id     string
		status booking.BookingStatus
		age    time.Duration
	}{
		{"pending-old", booking.StatusPending, config.BookingHoldTimeout + time.Minute},
		{"pending-new", booking.StatusPending, config.BookingHoldTimeout - time.Minute},
		{"checkout-2h", booking.StatusInCheckout, 2 * time.Hour},
		{"checkout-25h", booking.StatusInCheckout, 25 * time.Hour},
	} {
		at := start.Add(time.Duration(i) * time.Hour)
		created := now.Add(-row.age)
		if _, err := conn.Exec(`INSERT INTO bookings (id, resource_ids, lead_id, start_time, end_time, status, created_at) VALUES (?, '[]', ?, ?, ?, ?, ?)`,
			row.id, bookingTestLead, at, at.Add(30*time.Minute), string(row.status), created); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(`INSERT INTO booking_holds (booking_id, secret_hash, created_at) VALUES (?, 'h', ?)`, row.id, created); err != nil {
			t.Fatal(err)
		}
	}

	deleted, err := tenantCtx.BookingRepo().DeleteExpiredPending(tenantCtx.TenantID, now.Add(-config.BookingHoldTimeout), now.Add(-booking.CheckoutHoldTimeout))
	if err != nil || deleted != 2 {
		t.Fatalf("deleted %d (%v), want 2", deleted, err)
	}
	for id, want := range map[string]bool{"pending-old": false, "pending-new": true, "checkout-2h": true, "checkout-25h": false} {
		b, _ := tenantCtx.BookingRepo().FindByID(tenantCtx.TenantID, id)
		if (b != nil) != want {
			t.Errorf("%s kept = %v, want %v", id, b != nil, want)
		}
		_, hasSecret, _ := tenantCtx.BookingRepo().FindHoldSecretHash(tenantCtx.TenantID, id)
		if hasSecret != want {
			t.Errorf("%s secret kept = %v, want %v", id, hasSecret, want)
		}
	}
}
