package repositories

import (
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/shopifywebhook"
)

// ShopifyWebhookRepository defines persistence operations for recorded Shopify webhook
// deliveries.
type ShopifyWebhookRepository interface {
	// Insert records a delivery once. It reports false when a delivery with the same
	// webhook id is already recorded.
	Insert(tenantID string, delivery *shopifywebhook.Delivery) (bool, error)
	// FindDue returns pending and retry rows whose next_run_at is at or before now: order
	// and refund topics first, then the rest, each oldest received first.
	FindDue(tenantID string, now time.Time, limit int) ([]*shopifywebhook.Delivery, error)
	// Claim moves a pending or retry row to processing and counts the attempt. It reports
	// false when another worker claimed the row first, so a row is processed once.
	Claim(tenantID, webhookID string, now time.Time) (bool, error)
	// MarkDone records the work as finished and empties the body.
	MarkDone(tenantID, webhookID string, now time.Time) error
	// MarkRetry schedules another attempt at nextRunAt.
	MarkRetry(tenantID, webhookID string, nextRunAt time.Time, lastError string, now time.Time) error
	// MarkFailed gives the row up; its body is kept until the purge.
	MarkFailed(tenantID, webhookID string, lastError string, now time.Time) error
	// ResetStuck returns rows left in processing since before claimedBefore (a crash
	// mid-work) to retry, due now, or to failed once they have used every attempt. It
	// returns how many rows it moved.
	ResetStuck(tenantID string, claimedBefore time.Time, maxAttempts int, now time.Time) (int, error)
	// PurgeBefore deletes done and failed rows last changed before the boundary.
	PurgeBefore(tenantID string, boundary time.Time) (int, error)
}
