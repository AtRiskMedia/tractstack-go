package repositories

import (
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/emailoutbox"
)

// EmailOutboxRepository defines persistence operations for the email outbox.
type EmailOutboxRepository interface {
	Create(tenantID string, message *emailoutbox.Message) error
	// FindDue returns pending and retry rows whose next_run_at is at or before now,
	// oldest due first.
	FindDue(tenantID string, now time.Time, limit int) ([]*emailoutbox.Message, error)
	// Claim moves a pending or retry row to sending and counts the attempt. It reports
	// false when another worker claimed the row first, so a row is sent by one worker.
	Claim(tenantID, id string, now time.Time) (bool, error)
	// MarkSent records the send and empties the row's data.
	MarkSent(tenantID, id string, now time.Time) error
	// MarkRetry schedules another attempt at nextRunAt.
	MarkRetry(tenantID, id string, nextRunAt time.Time, lastError string, now time.Time) error
	// MarkFailed gives the row up.
	MarkFailed(tenantID, id string, lastError string, now time.Time) error
	// ResetStaleSending returns rows left in sending since before claimedBefore (a crash
	// mid-send) to retry, due now, or to failed once they have used every attempt. It
	// returns how many rows it moved.
	ResetStaleSending(tenantID string, claimedBefore time.Time, maxAttempts int, now time.Time) (int, error)
	// PurgeBefore deletes sent and failed rows last changed before the boundary.
	PurgeBefore(tenantID string, boundary time.Time) (int, error)
}
