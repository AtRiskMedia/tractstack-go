// Package shopifywebhook provides the SQLite implementation of the recorded Shopify
// webhook deliveries.
package shopifywebhook

import (
	"database/sql"
	"fmt"
	"time"

	entity "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/shopifywebhook"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
)

const deliveryColumns = `webhook_id, topic, event_id, shop_domain, triggered_at, body, status, attempts, next_run_at, claimed_at, processed_at, last_error, received_at, updated_at`

// Statuses the worker picks up.
const dueStatuses = `'pending','retry'`

// SQLShopifyWebhookRepository implements the Shopify webhook repository using SQLite.
//
// Every time is bound as UTC: next_run_at comparisons are string comparisons on both drivers.
type SQLShopifyWebhookRepository struct {
	db     *sql.DB
	logger *logging.ChanneledLogger
}

// NewShopifyWebhookRepository creates a new SQLite-backed Shopify webhook repository.
func NewShopifyWebhookRepository(db *sql.DB, logger *logging.ChanneledLogger) *SQLShopifyWebhookRepository {
	return &SQLShopifyWebhookRepository{db: db, logger: logger}
}

// nullable stores an empty string as NULL.
func nullable(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func rowsAffected(res sql.Result) (int, error) {
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("failed to get rows affected: %w", err)
	}
	return int(n), nil
}

// Insert records a delivery once, keyed by its webhook id, like InsertWebhookEvent.
func (r *SQLShopifyWebhookRepository) Insert(tenantID string, d *entity.Delivery) (bool, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `
		INSERT INTO shopify_webhooks (` + deliveryColumns + `)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(webhook_id) DO NOTHING`

	res, err := r.db.ExecContext(ctx,
		query,
		d.WebhookID,
		d.Topic,
		nullable(d.EventID),
		nullable(d.ShopDomain),
		nullable(d.TriggeredAt),
		d.Body,
		d.Status,
		d.Attempts,
		d.NextRunAt.UTC(),
		nil,
		nil,
		nullable(d.LastError),
		d.ReceivedAt.UTC(),
		d.UpdatedAt.UTC(),
	)
	if err != nil {
		return false, fmt.Errorf("failed to record shopify webhook: %w", err)
	}
	n, err := rowsAffected(res)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// FindDue lists the rows the worker must process now: order and refund topics first, so
// a slow product sync never delays a payment, then oldest received first.
func (r *SQLShopifyWebhookRepository) FindDue(tenantID string, now time.Time, limit int) ([]*entity.Delivery, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `
		SELECT ` + deliveryColumns + `
		FROM shopify_webhooks
		WHERE status IN (` + dueStatuses + `) AND next_run_at <= ?
		ORDER BY CASE WHEN topic LIKE 'orders/%' OR topic LIKE 'refunds/%' THEN 0 ELSE 1 END, received_at ASC
		LIMIT ?`

	rows, err := r.db.QueryContext(ctx, query, now.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("failed to query due shopify webhooks: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			r.logger.System().Warn("Failed to close rows", "error", closeErr)
		}
	}()

	var deliveries []*entity.Delivery
	for rows.Next() {
		var d entity.Delivery
		var eventID, shopDomain, triggeredAt, lastError sql.NullString
		var claimedAt, processedAt sql.NullTime
		if err := rows.Scan(
			&d.WebhookID,
			&d.Topic,
			&eventID,
			&shopDomain,
			&triggeredAt,
			&d.Body,
			&d.Status,
			&d.Attempts,
			&d.NextRunAt,
			&claimedAt,
			&processedAt,
			&lastError,
			&d.ReceivedAt,
			&d.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("failed to scan shopify webhook row: %w", err)
		}
		d.EventID = eventID.String
		d.ShopDomain = shopDomain.String
		d.TriggeredAt = triggeredAt.String
		d.LastError = lastError.String
		if claimedAt.Valid {
			t := claimedAt.Time
			d.ClaimedAt = &t
		}
		if processedAt.Valid {
			t := processedAt.Time
			d.ProcessedAt = &t
		}
		deliveries = append(deliveries, &d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("row iteration error in due shopify webhooks: %w", err)
	}
	return deliveries, nil
}

// Claim moves a due row to processing, counting the attempt. Only one caller can move a
// given row, so two workers on one database never both process it.
func (r *SQLShopifyWebhookRepository) Claim(tenantID, webhookID string, now time.Time) (bool, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `
		UPDATE shopify_webhooks
		SET status = 'processing', attempts = attempts + 1, claimed_at = ?, updated_at = ?
		WHERE webhook_id = ? AND status IN (` + dueStatuses + `)`

	res, err := r.db.ExecContext(ctx, query, now.UTC(), now.UTC(), webhookID)
	if err != nil {
		return false, fmt.Errorf("failed to claim shopify webhook: %w", err)
	}
	n, err := rowsAffected(res)
	if err != nil {
		return false, err
	}
	return n == 1, nil
}

// MarkDone records the work and empties the body (sub-decision 1a (i)).
func (r *SQLShopifyWebhookRepository) MarkDone(tenantID, webhookID string, now time.Time) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `
		UPDATE shopify_webhooks
		SET status = 'done', body = '', processed_at = ?, last_error = NULL, updated_at = ?
		WHERE webhook_id = ? AND status = 'processing'`

	if _, err := r.db.ExecContext(ctx, query, now.UTC(), now.UTC(), webhookID); err != nil {
		return fmt.Errorf("failed to mark shopify webhook done: %w", err)
	}
	return nil
}

// MarkRetry schedules another attempt.
func (r *SQLShopifyWebhookRepository) MarkRetry(tenantID, webhookID string, nextRunAt time.Time, lastError string, now time.Time) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `
		UPDATE shopify_webhooks
		SET status = 'retry', next_run_at = ?, last_error = ?, updated_at = ?
		WHERE webhook_id = ? AND status = 'processing'`

	if _, err := r.db.ExecContext(ctx, query, nextRunAt.UTC(), nullable(lastError), now.UTC(), webhookID); err != nil {
		return fmt.Errorf("failed to mark shopify webhook for retry: %w", err)
	}
	return nil
}

// MarkFailed gives the row up; its body is kept until the purge, so the admin can see
// what failed.
func (r *SQLShopifyWebhookRepository) MarkFailed(tenantID, webhookID string, lastError string, now time.Time) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `
		UPDATE shopify_webhooks
		SET status = 'failed', processed_at = ?, last_error = ?, updated_at = ?
		WHERE webhook_id = ? AND status = 'processing'`

	if _, err := r.db.ExecContext(ctx, query, now.UTC(), nullable(lastError), now.UTC(), webhookID); err != nil {
		return fmt.Errorf("failed to mark shopify webhook failed: %w", err)
	}
	return nil
}

// ResetStuck returns rows left in processing by a crash mid-work: to retry, due now, or
// to failed once they have used every attempt (attempts count at claim).
func (r *SQLShopifyWebhookRepository) ResetStuck(tenantID string, claimedBefore time.Time, maxAttempts int, now time.Time) (int, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	// Almost always there is none. A look first means a sweep sends no write then, and the
	// look is repeated by itself when Turso has closed the connection meanwhile.
	var found bool
	if err := r.db.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM shopify_webhooks WHERE status = 'processing' AND claimed_at < ?)`, claimedBefore.UTC(),
	).Scan(&found); err != nil {
		return 0, fmt.Errorf("failed to look for stuck shopify webhooks: %w", err)
	}
	if !found {
		return 0, nil
	}

	query := `
		UPDATE shopify_webhooks
		SET status = CASE WHEN attempts >= ? THEN 'failed' ELSE 'retry' END,
		    next_run_at = ?, last_error = 'processing interrupted (left in processing)', updated_at = ?
		WHERE status = 'processing' AND claimed_at < ?`

	res, err := r.db.ExecContext(ctx, query, maxAttempts, now.UTC(), now.UTC(), claimedBefore.UTC())
	if err != nil {
		return 0, fmt.Errorf("failed to reset stuck shopify webhooks: %w", err)
	}
	return rowsAffected(res)
}

// PurgeBefore deletes done and failed rows last changed before the boundary.
func (r *SQLShopifyWebhookRepository) PurgeBefore(tenantID string, boundary time.Time) (int, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	res, err := r.db.ExecContext(ctx, `DELETE FROM shopify_webhooks WHERE status IN ('done','failed') AND updated_at < ?`, boundary.UTC())
	if err != nil {
		return 0, fmt.Errorf("failed to purge shopify webhooks: %w", err)
	}
	return rowsAffected(res)
}
