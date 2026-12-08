// Package booking provides the SQLite implementation for booking persistence.
package booking

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/booking"
	outbox "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/emailoutbox"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/emailoutbox"
)

// SQLBookingRepository implements the booking repository interface using SQLite.
type SQLBookingRepository struct {
	db     *sql.DB
	logger *logging.ChanneledLogger
}

// NewBookingRepository creates a new SQLite-backed booking repository.
func NewBookingRepository(db *sql.DB, logger *logging.ChanneledLogger) *SQLBookingRepository {
	return &SQLBookingRepository{
		db:     db,
		logger: logger,
	}
}

// FindByID retrieves a booking by its exact trace ID.
func (r *SQLBookingRepository) FindByID(tenantID, id string) (*booking.Booking, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `
		SELECT id, resource_ids, lead_id, start_time, end_time, status, shopify_order_id, appointment_mode, google_event_id, google_meet_url, google_sync_status, google_last_error, confirmation_email_sent, link_added_email_sent, created_at
		FROM bookings
		WHERE id = ?`

	var b booking.Booking
	var statusStr string
	var shopifyOrderID sql.NullString
	var appointmentMode string
	var googleEventID sql.NullString
	var googleMeetURL sql.NullString
	var googleSyncStatus string
	var googleLastError sql.NullString
	var confirmationEmailSent int
	var linkAddedEmailSent int
	var resourceIDsJSON string

	err := r.db.QueryRowContext(ctx, query, id).Scan(
		&b.ID,
		&resourceIDsJSON,
		&b.LeadID,
		&b.StartTime,
		&b.EndTime,
		&statusStr,
		&shopifyOrderID,
		&appointmentMode,
		&googleEventID,
		&googleMeetURL,
		&googleSyncStatus,
		&googleLastError,
		&confirmationEmailSent,
		&linkAddedEmailSent,
		&b.CreatedAt,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to find booking by id: %w", err)
	}

	if err := json.Unmarshal([]byte(resourceIDsJSON), &b.ResourceIDs); err != nil {
		return nil, fmt.Errorf("failed to unmarshal resource ids: %w", err)
	}

	b.Status = booking.BookingStatus(statusStr)
	if shopifyOrderID.Valid {
		b.ShopifyOrderID = &shopifyOrderID.String
	}
	b.AppointmentMode = booking.AppointmentMode(appointmentMode)
	if googleEventID.Valid {
		b.GoogleEventID = &googleEventID.String
	}
	if googleMeetURL.Valid {
		b.GoogleMeetURL = &googleMeetURL.String
	}
	b.GoogleSyncStatus = booking.GoogleSyncStatus(googleSyncStatus)
	if googleLastError.Valid {
		b.GoogleLastError = &googleLastError.String
	}
	b.ConfirmationEmailSent = confirmationEmailSent == 1
	b.LinkAddedEmailSent = linkAddedEmailSent == 1

	return &b, nil
}

// FindOverlapping retrieves any non-cancelled bookings that overlap with the provided time window globally.
func (r *SQLBookingRepository) FindOverlapping(tenantID string, start, end time.Time) ([]*booking.Booking, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	args := []any{string(booking.StatusCancelled), end, start}

	query := `
		SELECT b.id, b.resource_ids, b.lead_id, b.start_time, b.end_time, b.status, b.shopify_order_id, b.appointment_mode, b.google_event_id, b.google_meet_url, b.google_sync_status, b.google_last_error, b.confirmation_email_sent, b.link_added_email_sent, b.created_at
		FROM bookings b
		WHERE b.status != ?
		AND b.start_time < ?
		AND b.end_time > ?`

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query overlapping bookings: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			r.logger.System().Warn("Failed to close rows", "error", closeErr)
		}
	}()

	var bookings []*booking.Booking
	for rows.Next() {
		var b booking.Booking
		var statusStr string
		var shopifyOrderID sql.NullString
		var appointmentMode string
		var googleEventID sql.NullString
		var googleMeetURL sql.NullString
		var googleSyncStatus string
		var googleLastError sql.NullString
		var confirmationEmailSent int
		var linkAddedEmailSent int
		var resourceIDsJSON string

		err := rows.Scan(
			&b.ID,
			&resourceIDsJSON,
			&b.LeadID,
			&b.StartTime,
			&b.EndTime,
			&statusStr,
			&shopifyOrderID,
			&appointmentMode,
			&googleEventID,
			&googleMeetURL,
			&googleSyncStatus,
			&googleLastError,
			&confirmationEmailSent,
			&linkAddedEmailSent,
			&b.CreatedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan overlapping booking: %w", err)
		}

		if err := json.Unmarshal([]byte(resourceIDsJSON), &b.ResourceIDs); err != nil {
			return nil, fmt.Errorf("failed to unmarshal overlapping resource ids: %w", err)
		}

		b.Status = booking.BookingStatus(statusStr)
		if shopifyOrderID.Valid {
			b.ShopifyOrderID = &shopifyOrderID.String
		}
		b.AppointmentMode = booking.AppointmentMode(appointmentMode)
		if googleEventID.Valid {
			b.GoogleEventID = &googleEventID.String
		}
		if googleMeetURL.Valid {
			b.GoogleMeetURL = &googleMeetURL.String
		}
		b.GoogleSyncStatus = booking.GoogleSyncStatus(googleSyncStatus)
		if googleLastError.Valid {
			b.GoogleLastError = &googleLastError.String
		}
		b.ConfirmationEmailSent = confirmationEmailSent == 1
		b.LinkAddedEmailSent = linkAddedEmailSent == 1

		bookings = append(bookings, &b)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("row iteration error in overlapping bookings: %w", err)
	}

	return bookings, nil
}

// StoreHold inserts a new hold, with the hash of its secret in booking_holds, only if no
// booking that is not cancelled overlaps its start up to blockUntil (its end plus the
// buffer gap). It returns false when one does. The check and the booking insert are one
// statement, so two processes writing the same database cannot both take the slot; the
// two inserts are one transaction.
func (r *SQLBookingRepository) StoreHold(tenantID string, b *booking.Booking, blockUntil time.Time, secretHash string) (bool, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `
		INSERT INTO bookings (id, resource_ids, lead_id, start_time, end_time, status, shopify_order_id, appointment_mode, google_event_id, google_meet_url, google_sync_status, google_last_error, confirmation_email_sent, link_added_email_sent, created_at)
		SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
		WHERE NOT EXISTS (
			SELECT 1 FROM bookings WHERE status != ? AND start_time < ? AND end_time > ?
		)`

	var shopifyOrderID sql.NullString
	if b.ShopifyOrderID != nil {
		shopifyOrderID = sql.NullString{String: *b.ShopifyOrderID, Valid: true}
	}

	resourceIDsBytes, err := json.Marshal(b.ResourceIDs)
	if err != nil {
		return false, fmt.Errorf("failed to serialize resource ids: %w", err)
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("failed to begin transaction for hold: %w", err)
	}
	defer r.rollback(tx)

	res, err := tx.ExecContext(ctx, query,
		b.ID,
		string(resourceIDsBytes),
		b.LeadID,
		b.StartTime,
		b.EndTime,
		string(b.Status),
		shopifyOrderID,
		string(b.AppointmentMode),
		b.GoogleEventID,
		b.GoogleMeetURL,
		string(booking.GoogleSyncNotSynced),
		b.GoogleLastError,
		boolToSQLiteInt(b.ConfirmationEmailSent),
		boolToSQLiteInt(b.LinkAddedEmailSent),
		b.CreatedAt,
		string(booking.StatusCancelled),
		blockUntil,
		b.StartTime,
	)
	if err != nil {
		return false, fmt.Errorf("failed to insert booking: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to read inserted booking count: %w", err)
	}
	if affected != 1 {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO booking_holds (booking_id, secret_hash, created_at) VALUES (?, ?, ?)`,
		b.ID, secretHash, b.CreatedAt,
	); err != nil {
		return false, fmt.Errorf("failed to store hold secret: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("failed to commit hold: %w", err)
	}
	return true, nil
}

// FindHoldSecretHash returns the stored secret hash of a hold, and false when the hold
// has none (it is gone, confirmed, or was made before holds had secrets).
func (r *SQLBookingRepository) FindHoldSecretHash(tenantID, bookingID string) (string, bool, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	var hash string
	err := r.db.QueryRowContext(ctx, `SELECT secret_hash FROM booking_holds WHERE booking_id = ?`, bookingID).Scan(&hash)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("failed to read hold secret: %w", err)
	}
	return hash, true, nil
}

// ConfirmPending moves a booking from PENDING (or, for a paid order, IN_CHECKOUT) to
// CONFIRMED, saving the Shopify order id when one is given, and removes its hold secret.
// The confirmation email, when one is given, is queued and flagged as sent in the same
// transaction. It returns false, and queues nothing, when the booking was in neither state.
func (r *SQLBookingRepository) ConfirmPending(tenantID, id string, shopifyOrderID *string, confirmation ...*outbox.Message) (bool, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	var shopifyOrderIDNull sql.NullString
	if shopifyOrderID != nil {
		shopifyOrderIDNull = sql.NullString{String: *shopifyOrderID, Valid: true}
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("failed to begin transaction for confirm: %w", err)
	}
	defer r.rollback(tx)

	res, err := tx.ExecContext(ctx,
		`UPDATE bookings SET status = ?, shopify_order_id = COALESCE(?, shopify_order_id) WHERE id = ? AND (status = ? OR (? AND status = ?))`,
		string(booking.StatusConfirmed), shopifyOrderIDNull, id, string(booking.StatusPending),
		shopifyOrderID != nil, string(booking.StatusInCheckout),
	)
	if err != nil {
		return false, fmt.Errorf("failed to confirm booking: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to read confirmed booking count: %w", err)
	}
	if affected != 1 {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM booking_holds WHERE booking_id = ?`, id); err != nil {
		return false, fmt.Errorf("failed to remove hold secret: %w", err)
	}
	for _, message := range confirmation {
		if _, err := tx.ExecContext(ctx, `UPDATE bookings SET confirmation_email_sent = 1 WHERE id = ?`, id); err != nil {
			return false, fmt.Errorf("failed to flag the confirmation email: %w", err)
		}
		if err := emailoutbox.Insert(ctx, tx, message); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("failed to commit confirm: %w", err)
	}
	return true, nil
}

// MoveToCheckout hands a PENDING hold to Shopify checkout. Its hold secret stays: a
// repeated checkout for the same hold still proves ownership with it.
func (r *SQLBookingRepository) MoveToCheckout(tenantID, id string) (bool, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	res, err := r.db.ExecContext(ctx, `UPDATE bookings SET status = ? WHERE id = ? AND status = ?`,
		string(booking.StatusInCheckout), id, string(booking.StatusPending))
	if err != nil {
		return false, fmt.Errorf("failed to move booking to checkout: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to read moved booking count: %w", err)
	}
	return n == 1, nil
}

func (r *SQLBookingRepository) rollback(tx *sql.Tx) {
	if err := tx.Rollback(); err != nil && err != sql.ErrTxDone {
		r.logger.System().Warn("Failed to rollback transaction", "error", err)
	}
}

// Cancel moves a booking to CANCELLED and queues its emails in the same transaction. It
// returns false, and queues nothing, when the booking was cancelled already.
func (r *SQLBookingRepository) Cancel(tenantID, id string, emails ...*outbox.Message) (bool, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	return r.changeAndQueue(ctx, emails,
		`UPDATE bookings SET status = ? WHERE id = ? AND status != ?`,
		string(booking.StatusCancelled), id, string(booking.StatusCancelled))
}

// QueueConfirmation queues a confirmed booking's confirmation email and flags it as sent,
// in one transaction. It returns false when the booking has one or is not confirmed.
func (r *SQLBookingRepository) QueueConfirmation(tenantID, id string, message *outbox.Message) (bool, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	return r.changeAndQueue(ctx, []*outbox.Message{message},
		`UPDATE bookings SET confirmation_email_sent = 1 WHERE id = ? AND status = ? AND confirmation_email_sent = 0`,
		id, string(booking.StatusConfirmed))
}

// changeAndQueue runs an update of one booking and, when it changed the row, queues the
// emails that tell about it: both land or neither does.
func (r *SQLBookingRepository) changeAndQueue(ctx context.Context, emails []*outbox.Message, update string, args ...any) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("failed to begin transaction for booking update: %w", err)
	}
	defer r.rollback(tx)

	res, err := tx.ExecContext(ctx, update, args...)
	if err != nil {
		return false, fmt.Errorf("failed to update booking: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to read updated booking count: %w", err)
	}
	if affected != 1 {
		return false, nil
	}
	for _, message := range emails {
		if err := emailoutbox.Insert(ctx, tx, message); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("failed to commit booking update: %w", err)
	}
	return true, nil
}

// ClaimGoogleCreate marks a confirmed booking with no calendar event as having its
// event creation in flight (google sync PENDING). It returns false when the booking is
// not confirmed, already has an event, or another create already claimed it, so one
// booking gets at most one create.
func (r *SQLBookingRepository) ClaimGoogleCreate(tenantID, id string) (bool, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	res, err := r.db.ExecContext(ctx,
		`UPDATE bookings SET google_sync_status = ?, google_last_error = NULL
		 WHERE id = ? AND status = ? AND google_event_id IS NULL AND google_sync_status IN (?, ?)`,
		string(booking.GoogleSyncPending), id, string(booking.StatusConfirmed),
		string(booking.GoogleSyncNotSynced), string(booking.GoogleSyncFailed),
	)
	if err != nil {
		return false, fmt.Errorf("failed to claim google create: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to read claimed booking count: %w", err)
	}
	return affected == 1, nil
}

// UpdateGoogleSyncSuccess stores successful google event linkage.
func (r *SQLBookingRepository) UpdateGoogleSyncSuccess(tenantID, id string, googleEventID, meetURL *string) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	_, err := r.db.ExecContext(ctx,
		`UPDATE bookings SET google_event_id = COALESCE(?, google_event_id), google_meet_url = COALESCE(?, google_meet_url), google_sync_status = ?, google_last_error = NULL WHERE id = ? AND status != ?`,
		googleEventID,
		meetURL,
		string(booking.GoogleSyncSynced),
		id,
		string(booking.StatusCancelled),
	)
	if err != nil {
		return fmt.Errorf("failed to update google sync success: %w", err)
	}
	return nil
}

// UpdateGoogleDeletePending marks cancellation-side delete as pending, unless it is done.
func (r *SQLBookingRepository) UpdateGoogleDeletePending(tenantID, id string) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	_, err := r.db.ExecContext(ctx,
		`UPDATE bookings SET google_sync_status = ? WHERE id = ? AND google_sync_status != ?`,
		string(booking.GoogleSyncDeletePend), id, string(booking.GoogleSyncDeleteSynced),
	)
	if err != nil {
		return fmt.Errorf("failed to update google delete pending: %w", err)
	}
	return nil
}

// UpdateGoogleDeleteSuccess marks cancellation delete synced and clears linkage.
func (r *SQLBookingRepository) UpdateGoogleDeleteSuccess(tenantID, id string) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	_, err := r.db.ExecContext(ctx,
		`UPDATE bookings SET google_sync_status = ?, google_last_error = NULL, google_event_id = NULL, google_meet_url = NULL WHERE id = ?`,
		string(booking.GoogleSyncDeleteSynced), id,
	)
	if err != nil {
		return fmt.Errorf("failed to update google delete success: %w", err)
	}
	return nil
}

// UpdateGoogleSyncFailure stores sync/delete failures.
func (r *SQLBookingRepository) UpdateGoogleSyncFailure(tenantID, id string, syncStatus booking.GoogleSyncStatus, errorSummary string) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	_, err := r.db.ExecContext(ctx,
		`UPDATE bookings SET google_sync_status = ?, google_last_error = ? WHERE id = ?`,
		string(syncStatus), errorSummary, id,
	)
	if err != nil {
		return fmt.Errorf("failed to update google sync failure: %w", err)
	}
	return nil
}

// MarkLinkAddedEmailSent sets follow-up link-added email sent flag.
func (r *SQLBookingRepository) MarkLinkAddedEmailSent(tenantID, id string) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	_, err := r.db.ExecContext(ctx, `UPDATE bookings SET link_added_email_sent = 1 WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("failed to mark link-added email sent: %w", err)
	}
	return nil
}

// FindUnsentRemoteConfirmations lists the confirmed remote bookings whose confirmation was
// never queued and for which no Google sync can still be running.
func (r *SQLBookingRepository) FindUnsentRemoteConfirmations(tenantID string, now, syncLostBefore time.Time) ([]string, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	// NOT_SYNCED is the state from the hold until the sync goroutine marks PENDING, so
	// both mean a sync may still be about to store the Meet link.
	query := `
		SELECT id FROM bookings
		WHERE status = ? AND appointment_mode = ? AND confirmation_email_sent = 0 AND start_time > ?
		  AND (google_sync_status NOT IN (?, ?) OR created_at < ?)
		ORDER BY start_time ASC`

	rows, err := r.db.QueryContext(ctx, query,
		string(booking.StatusConfirmed),
		string(booking.AppointmentModeRemote),
		now.UTC(),
		string(booking.GoogleSyncPending),
		string(booking.GoogleSyncNotSynced),
		syncLostBefore.UTC(),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to query unsent remote confirmations: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			r.logger.System().Warn("Failed to close rows", "error", closeErr)
		}
	}()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("failed to scan unsent remote confirmation: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("row iteration error in unsent remote confirmations: %w", err)
	}
	return ids, nil
}

// ResetLostGoogleCreates makes the calendar create of coming bookings claimable again when
// it was claimed but never finished: the booking was made before lostBefore.
func (r *SQLBookingRepository) ResetLostGoogleCreates(tenantID string, now, lostBefore time.Time) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	_, err := r.db.ExecContext(ctx,
		`UPDATE bookings SET google_sync_status = ?
		 WHERE status = ? AND google_sync_status = ? AND google_event_id IS NULL AND start_time > ? AND created_at < ?`,
		string(booking.GoogleSyncNotSynced),
		string(booking.StatusConfirmed), string(booking.GoogleSyncPending), now.UTC(), lostBefore.UTC())
	if err != nil {
		return fmt.Errorf("failed to reset lost google creates: %w", err)
	}
	return nil
}

// FindUnfinishedGoogleSyncs lists the coming bookings whose calendar work never started or
// never finished: confirmed ones without a claimed create, and cancelled ones whose event
// was not removed. A sync that Google refused (FAILED) is not among them.
func (r *SQLBookingRepository) FindUnfinishedGoogleSyncs(tenantID string, now time.Time) (creates, deletes []string, err error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	rows, err := r.db.QueryContext(ctx,
		`SELECT id, status FROM bookings
		 WHERE start_time > ? AND ((status = ? AND google_sync_status = ? AND google_event_id IS NULL)
		    OR (status = ? AND google_sync_status IN (?, ?, ?)))
		 ORDER BY start_time ASC`,
		now.UTC(),
		string(booking.StatusConfirmed), string(booking.GoogleSyncNotSynced),
		string(booking.StatusCancelled), string(booking.GoogleSyncPending), string(booking.GoogleSyncSynced), string(booking.GoogleSyncDeletePend))
	if err != nil {
		return nil, nil, fmt.Errorf("failed to query unfinished google syncs: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id, status string
		if err := rows.Scan(&id, &status); err != nil {
			return nil, nil, fmt.Errorf("failed to scan unfinished google sync: %w", err)
		}
		if status == string(booking.StatusConfirmed) {
			creates = append(creates, id)
		} else {
			deletes = append(deletes, id)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("row iteration error in unfinished google syncs: %w", err)
	}
	return creates, deletes, nil
}

// DeleteExpiredPending frees up abandoned slots by deleting PENDING rows older than the provided expiration boundary.
func (r *SQLBookingRepository) DeleteExpiredPending(tenantID string, pendingBefore, checkoutBefore time.Time) (int, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("failed to begin transaction for deletion: %w", err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && rollbackErr != sql.ErrTxDone {
			r.logger.System().Warn("Failed to rollback transaction", "error", rollbackErr)
		}
	}()

	query := `
		DELETE FROM bookings
		WHERE (status = ? AND created_at <= ?) OR (status = ? AND created_at <= ?)`

	res, err := tx.ExecContext(ctx, query, string(booking.StatusPending), pendingBefore, string(booking.StatusInCheckout), checkoutBefore)
	if err != nil {
		return 0, fmt.Errorf("failed to delete expired pending bookings: %w", err)
	}

	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("failed to get rows affected: %w", err)
	}

	// A hold secret lives only as long as its hold, pending or in checkout.
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM booking_holds WHERE booking_id NOT IN (SELECT id FROM bookings WHERE status IN (?, ?))`,
		string(booking.StatusPending), string(booking.StatusInCheckout),
	); err != nil {
		return 0, fmt.Errorf("failed to delete expired hold secrets: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("failed to commit expired pending deletion: %w", err)
	}

	return int(rowsAffected), nil
}

// DeletePendingByTraceID proactively removes a hold if it is still pending, with its
// hold secret, in one transaction.
func (r *SQLBookingRepository) DeletePendingByTraceID(tenantID string, traceID string) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction for hold release: %w", err)
	}
	defer r.rollback(tx)

	res, err := tx.ExecContext(ctx, `DELETE FROM bookings WHERE id = ? AND status = ?`, traceID, string(booking.StatusPending))
	if err != nil {
		r.logger.Database().Error("Failed to release hold", "error", err, "traceId", traceID)
		return err
	}
	rowsAffected, _ := res.RowsAffected()
	if rowsAffected == 0 {
		r.logger.Database().Debug("No pending hold found to release", "traceId", traceID)
		return nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM booking_holds WHERE booking_id = ?`, traceID); err != nil {
		return fmt.Errorf("failed to remove hold secret: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit hold release: %w", err)
	}
	r.logger.Database().Info("Proactive hold release successful", "traceId", traceID)
	return nil
}

// DeleteHold removes a hold and its secret, if it is still pending and holds this secret.
// It returns no error when there is no such hold.
func (r *SQLBookingRepository) DeleteHold(tenantID, id, secretHash string) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction for hold removal: %w", err)
	}
	defer r.rollback(tx)

	res, err := tx.ExecContext(ctx,
		`DELETE FROM bookings WHERE id = ? AND status = ? AND id IN (SELECT booking_id FROM booking_holds WHERE secret_hash = ?)`,
		id, string(booking.StatusPending), secretHash)
	if err != nil {
		return fmt.Errorf("failed to remove hold: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to read removed hold count: %w", err)
	}
	if affected == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM booking_holds WHERE booking_id = ?`, id); err != nil {
		return fmt.Errorf("failed to remove hold secret: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit hold removal: %w", err)
	}
	return nil
}

// FindAllPaginated retrieves a paginated list of bookings, optionally filtered by status.
func (r *SQLBookingRepository) FindAllPaginated(tenantID string, limit, offset int, status string) ([]*booking.Booking, int, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	var count int
	countQuery := `SELECT COUNT(*) FROM bookings`
	var countArgs []any

	if status != "ALL" && status != "" {
		countQuery += ` WHERE status = ?`
		countArgs = append(countArgs, status)
	}

	if err := r.db.QueryRowContext(ctx, countQuery, countArgs...).Scan(&count); err != nil {
		return nil, 0, fmt.Errorf("failed to count bookings: %w", err)
	}

	query := `
		SELECT b.id, b.resource_ids, b.lead_id, l.email, l.first_name, b.start_time, b.end_time, b.status, b.shopify_order_id, b.appointment_mode, b.google_event_id, b.google_meet_url, b.google_sync_status, b.google_last_error, b.confirmation_email_sent, b.link_added_email_sent, b.created_at
		FROM bookings b
		LEFT JOIN leads l ON b.lead_id = l.id`
	var args []any

	if status != "ALL" && status != "" {
		query += ` WHERE b.status = ?`
		args = append(args, status)
	}

	query += ` ORDER BY b.start_time DESC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to query paginated bookings: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			r.logger.System().Warn("Failed to close rows", "error", closeErr)
		}
	}()

	var bookings []*booking.Booking
	for rows.Next() {
		var b booking.Booking
		var statusStr string
		var shopifyOrderID sql.NullString
		var appointmentMode string
		var googleEventID sql.NullString
		var googleMeetURL sql.NullString
		var googleSyncStatus string
		var googleLastError sql.NullString
		var confirmationEmailSent int
		var linkAddedEmailSent int
		var leadEmail sql.NullString
		var leadName sql.NullString
		var resourceIDsJSON string

		err := rows.Scan(
			&b.ID,
			&resourceIDsJSON,
			&b.LeadID,
			&leadEmail,
			&leadName,
			&b.StartTime,
			&b.EndTime,
			&statusStr,
			&shopifyOrderID,
			&appointmentMode,
			&googleEventID,
			&googleMeetURL,
			&googleSyncStatus,
			&googleLastError,
			&confirmationEmailSent,
			&linkAddedEmailSent,
			&b.CreatedAt,
		)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to scan paginated booking: %w", err)
		}

		if err := json.Unmarshal([]byte(resourceIDsJSON), &b.ResourceIDs); err != nil {
			return nil, 0, fmt.Errorf("failed to unmarshal resource ids: %w", err)
		}

		b.Status = booking.BookingStatus(statusStr)
		if shopifyOrderID.Valid {
			b.ShopifyOrderID = &shopifyOrderID.String
		}
		b.AppointmentMode = booking.AppointmentMode(appointmentMode)
		if googleEventID.Valid {
			b.GoogleEventID = &googleEventID.String
		}
		if googleMeetURL.Valid {
			b.GoogleMeetURL = &googleMeetURL.String
		}
		b.GoogleSyncStatus = booking.GoogleSyncStatus(googleSyncStatus)
		if googleLastError.Valid {
			b.GoogleLastError = &googleLastError.String
		}
		b.ConfirmationEmailSent = confirmationEmailSent == 1
		b.LinkAddedEmailSent = linkAddedEmailSent == 1
		if leadEmail.Valid {
			b.LeadEmail = leadEmail.String
		}
		if leadName.Valid {
			b.LeadName = leadName.String
		}

		bookings = append(bookings, &b)
	}

	if err = rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("row iteration error in paginated bookings: %w", err)
	}

	return bookings, count, nil
}

func boolToSQLiteInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// GetMetrics executes a conditional aggregation to calculate booking volume and conversion metrics.
func (r *SQLBookingRepository) GetMetrics(tenantID string, now time.Time) (*booking.BookingMetrics, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	yearStart := time.Date(now.Year(), 1, 1, 0, 0, 0, 0, now.Location())
	weekStart := now.AddDate(0, 0, -int(now.Weekday()))
	dayStart := now.Add(-24 * time.Hour)

	query := `
		SELECT 
			COALESCE(SUM(CASE WHEN status = 'CONFIRMED' AND start_time >= ? THEN 1 ELSE 0 END), 0) as monthly_confirmed,
			COALESCE(SUM(CASE WHEN status = 'CONFIRMED' AND start_time >= ? THEN 1 ELSE 0 END), 0) as annual_confirmed,
			COALESCE(SUM(CASE WHEN status = 'CONFIRMED' AND start_time >= ? THEN 1 ELSE 0 END), 0) as weekly_confirmed,
			COALESCE(COUNT(DISTINCT CASE WHEN status = 'CONFIRMED' THEN lead_id END), 0) as lead_conversion_anchor,
			COALESCE(SUM(CASE WHEN status IN ('PENDING', 'IN_CHECKOUT') AND created_at >= ? THEN 1 ELSE 0 END), 0) as pending_24h,
			COALESCE(SUM(CASE WHEN status = 'CONFIRMED' AND created_at >= ? THEN 1 ELSE 0 END), 0) as confirmed_24h
		FROM bookings`

	var m booking.BookingMetrics
	err := r.db.QueryRowContext(ctx, query, monthStart, yearStart, weekStart, dayStart, dayStart).Scan(
		&m.TotalMonthlyConfirmed,
		&m.TotalAnnualConfirmed,
		&m.TotalWeeklyConfirmed,
		&m.LeadConversionAnchor,
		&m.PendingLast24h,
		&m.ConfirmedLast24h,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch booking metrics: %w", err)
	}

	return &m, nil
}
