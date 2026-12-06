// Package repositories defines the repository interfaces for domain entities.
package repositories

import (
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/booking"
)

// BookingRepository defines the persistence interface for Booking entities.
type BookingRepository interface {
	FindByID(tenantID, id string) (*booking.Booking, error)
	FindOverlapping(tenantID string, start, end time.Time) ([]*booking.Booking, error)
	FindAllPaginated(tenantID string, limit, offset int, status string) ([]*booking.Booking, int, error)
	GetMetrics(tenantID string, now time.Time) (*booking.BookingMetrics, error)
	// StoreHold inserts the hold b with its secret's hash unless a booking that is not
	// cancelled overlaps b's start up to blockUntil; it returns false when one does.
	StoreHold(tenantID string, b *booking.Booking, blockUntil time.Time, secretHash string) (bool, error)
	// FindHoldSecretHash returns a hold's secret hash; false when it has none.
	FindHoldSecretHash(tenantID, bookingID string) (string, bool, error)
	// ConfirmPending moves a PENDING booking to CONFIRMED and removes its hold secret;
	// false when it was not PENDING. With a Shopify order id (the paid path) an
	// IN_CHECKOUT booking is confirmed too.
	ConfirmPending(tenantID, id string, shopifyOrderID *string) (bool, error)
	// MoveToCheckout moves a PENDING booking to IN_CHECKOUT; false when it was not PENDING.
	MoveToCheckout(tenantID, id string) (bool, error)
	UpdateStatus(tenantID, id string, status booking.BookingStatus, shopifyOrderID *string) error
	// ClaimGoogleCreate claims a confirmed booking's calendar event creation; false when
	// it has an event or a create is already claimed.
	ClaimGoogleCreate(tenantID, id string) (bool, error)
	UpdateGoogleSyncSuccess(tenantID, id string, googleEventID, meetURL *string) error
	UpdateGoogleDeletePending(tenantID, id string) error
	UpdateGoogleDeleteSuccess(tenantID, id string) error
	UpdateGoogleSyncFailure(tenantID, id string, syncStatus booking.GoogleSyncStatus, errorSummary string) error
	MarkConfirmationEmailSent(tenantID, id string) error
	MarkLinkAddedEmailSent(tenantID, id string) error
	// DeleteExpiredPending deletes PENDING bookings created at or before pendingBefore and
	// IN_CHECKOUT bookings created at or before checkoutBefore, with their hold secrets.
	DeleteExpiredPending(tenantID string, pendingBefore, checkoutBefore time.Time) (int, error)
	// FindUnsentRemoteConfirmations returns the trace ids of confirmed remote bookings
	// that start after now and whose confirmation was never queued, once no Google sync
	// can still be running for them: the sync has finished (or failed), or the booking
	// was created before syncLostBefore.
	FindUnsentRemoteConfirmations(tenantID string, now, syncLostBefore time.Time) ([]string, error)
	// DeletePendingByTraceID removes a PENDING booking and its hold secret.
	DeletePendingByTraceID(tenantID string, traceID string) error
}
