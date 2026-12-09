// Package repositories defines the repository interfaces for domain entities.
package repositories

import (
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/booking"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/emailoutbox"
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
	// IN_CHECKOUT booking is confirmed too. The confirmation email, when one is given, is
	// queued and flagged as sent in the same transaction.
	ConfirmPending(tenantID, id string, shopifyOrderID *string, confirmation ...*emailoutbox.Message) (bool, error)
	// MoveToCheckout moves a PENDING booking to IN_CHECKOUT; false when it was not PENDING.
	MoveToCheckout(tenantID, id string) (bool, error)
	// Cancel moves a booking to CANCELLED and queues its emails in the same transaction;
	// false, and nothing queued, when it was cancelled already.
	Cancel(tenantID, id string, emails ...*emailoutbox.Message) (bool, error)
	// ClaimGoogleCreate claims a confirmed booking's calendar event creation; false when
	// it has an event or a create is already claimed.
	ClaimGoogleCreate(tenantID, id string) (bool, error)
	UpdateGoogleSyncSuccess(tenantID, id string, googleEventID, meetURL *string) error
	UpdateGoogleDeletePending(tenantID, id string) error
	UpdateGoogleDeleteSuccess(tenantID, id string) error
	UpdateGoogleSyncFailure(tenantID, id string, syncStatus booking.GoogleSyncStatus, errorSummary string) error
	// QueueConfirmation queues a confirmed booking's confirmation email and flags it as
	// sent in the same transaction; false when it has one or is not confirmed.
	QueueConfirmation(tenantID, id string, message *emailoutbox.Message) (bool, error)
	// ResetLostGoogleCreates makes the claimed but unfinished calendar creates of coming
	// bookings made before lostBefore claimable again.
	ResetLostGoogleCreates(tenantID string, now, lostBefore time.Time) error
	// FindUnfinishedGoogleSyncs returns the trace ids of the coming bookings whose calendar
	// event still has to be created, and of those whose event still has to be removed.
	FindUnfinishedGoogleSyncs(tenantID string, now time.Time) (creates, deletes []string, err error)
	MarkLinkAddedEmailSent(tenantID, id string) error
	// DeleteExpiredPending deletes PENDING bookings created at or before pendingBefore and
	// IN_CHECKOUT bookings created at or before checkoutBefore, with their hold secrets.
	DeleteExpiredPending(tenantID string, pendingBefore, checkoutBefore time.Time) (int, error)
	// FindUnsentRemoteConfirmations returns the trace ids of confirmed remote bookings
	// that start after now and whose confirmation was never queued, once no Google sync
	// can still be running for them: the sync has finished (or failed), or the booking
	// was created before syncLostBefore.
	FindUnsentRemoteConfirmations(tenantID string, now, syncLostBefore time.Time) ([]string, error)
	// DeleteHold removes a PENDING booking that holds the secret with this hash.
	DeleteHold(tenantID, id, secretHash string) error
	// DeletePendingByTraceID removes a PENDING booking and its hold secret.
	DeletePendingByTraceID(tenantID string, traceID string) error
}
