// Package shopifywebhook defines a recorded Shopify webhook delivery: the request
// stores it, and the Shopify webhook worker processes it.
package shopifywebhook

import "time"

// Delivery statuses. The worker picks up pending and retry rows whose next_run_at has
// come; done and failed are final.
const (
	StatusPending    = "pending"
	StatusProcessing = "processing"
	StatusRetry      = "retry"
	StatusDone       = "done"
	StatusFailed     = "failed"
)

// Delivery is one row of shopify_webhooks, keyed by X-Shopify-Webhook-Id. Body is the
// signed body exactly as received; it is emptied once the row is done, so a buyer's
// contact details are not kept after the work is finished.
type Delivery struct {
	WebhookID   string
	Topic       string
	EventID     string
	ShopDomain  string
	TriggeredAt string
	Body        string
	Status      string
	Attempts    int
	NextRunAt   time.Time
	ClaimedAt   *time.Time
	ProcessedAt *time.Time
	LastError   string
	ReceivedAt  time.Time
	UpdatedAt   time.Time
}
