// Package services provides business logic and orchestration for the application.
package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/shopifywebhook"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/repositories"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
)

const (
	// shopifyWebhookSweepInterval is how often every Store tenant's recorded deliveries
	// are checked, for retries and rows left by a restart. A new row is processed at once
	// through the wake.
	shopifyWebhookSweepInterval = 60 * time.Second
	// shopifyWebhookBatch is the most rows one tenant processes per pass.
	shopifyWebhookBatch       = 10
	shopifyWebhookMaxAttempts = 5
	// shopifyWebhookStuckAfter is how long a row may stay in processing before it is
	// taken as interrupted and retried.
	shopifyWebhookStuckAfter = 10 * time.Minute
	// shopifyWebhookRetention is how long done and failed rows are kept, well past
	// Shopify's 4-hour retry window.
	shopifyWebhookRetention = 7 * 24 * time.Hour
	// shopifyWebhookWakeBuffer bounds the pending wakes; when it is full the sweep picks
	// the row up.
	shopifyWebhookWakeBuffer = 256
)

// shopifyWebhookBackoff is the wait before attempts 2 to 5.
var shopifyWebhookBackoff = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour}

// ErrWebhookPayload marks a signed delivery whose body cannot be processed: a retry
// cannot change it, so the row is failed at once.
var ErrWebhookPayload = errors.New("unreadable shopify webhook payload")

// ShopifyWebhookWorker processes the Shopify deliveries HandleWebhook records in each
// tenant's shopify_webhooks table: payments, refunds, cancellations, product updates and
// deletions. Rows survive a restart, failures are retried with backoff, and each row is
// claimed by one worker.
type ShopifyWebhookWorker struct {
	tenantManager   *tenant.Manager
	saleService     *SaleService
	shopifyService  *ShopifyService
	resourceService *ResourceService
	emailWorker     *EmailWorker
	logger          *logging.ChanneledLogger
	wake            chan string
	now             func() time.Time
	lastPurgeDay    string
	// handle processes one delivery; tests replace it.
	handle func(ctx context.Context, tenantCtx *tenant.Context, delivery *shopifywebhook.Delivery) error
}

// NewShopifyWebhookWorker builds the worker; Start runs it.
func NewShopifyWebhookWorker(
	tenantManager *tenant.Manager,
	saleService *SaleService,
	shopifyService *ShopifyService,
	resourceService *ResourceService,
	emailWorker *EmailWorker,
	logger *logging.ChanneledLogger,
) *ShopifyWebhookWorker {
	w := &ShopifyWebhookWorker{
		tenantManager:   tenantManager,
		saleService:     saleService,
		shopifyService:  shopifyService,
		resourceService: resourceService,
		emailWorker:     emailWorker,
		logger:          logger,
		wake:            make(chan string, shopifyWebhookWakeBuffer),
		now:             func() time.Time { return time.Now().UTC() },
	}
	w.handle = w.dispatch
	return w
}

// Record stores a verified delivery once and wakes the worker for its tenant. It
// reports false for a delivery already recorded (a redelivery).
func (w *ShopifyWebhookWorker) Record(tenantCtx *tenant.Context, delivery *shopifywebhook.Delivery) (bool, error) {
	inserted, err := tenantCtx.ShopifyWebhookRepo().Insert(tenantCtx.TenantID, delivery)
	if err != nil {
		return false, err
	}
	if inserted {
		select {
		case w.wake <- tenantCtx.TenantID:
		default:
			// Wakes are pending already; the sweep processes this row.
		}
	}
	return inserted, nil
}

// Start processes due rows until ctx is done: every active tenant at once and then every
// shopifyWebhookSweepInterval, and a woken tenant as soon as it has a new row.
func (w *ShopifyWebhookWorker) Start(ctx context.Context) {
	ticker := time.NewTicker(shopifyWebhookSweepInterval)
	defer ticker.Stop()

	w.logger.System().Info("Shopify webhook worker active", "sweepSeconds", shopifyWebhookSweepInterval.Seconds())

	w.runPass(ctx)

	for {
		select {
		case <-ctx.Done():
			w.logger.System().Info("Shopify webhook worker stopping...")
			return
		case <-ticker.C:
			w.runPass(ctx)
		case tenantID := <-w.wake:
			w.processTenant(ctx, tenantID, false)
		}
	}
}

// runPass processes the due rows of every active tenant. The first pass of each UTC day
// also purges old rows.
func (w *ShopifyWebhookWorker) runPass(ctx context.Context) {
	registry, err := tenant.LoadTenantRegistry()
	if err != nil {
		w.logger.System().Error("Shopify webhook worker failed to get active tenants", "error", err)
		return
	}

	day := w.now().Format(time.DateOnly)
	purge := day != w.lastPurgeDay
	w.lastPurgeDay = day

	for id, info := range registry.Tenants {
		if info.Status != "active" {
			continue
		}
		select {
		case <-ctx.Done():
			return
		default:
			w.processTenant(ctx, id, purge)
		}
	}
}

// processTenant processes one tenant's due rows. A tenant without Store is skipped
// before any query; its rows wait until Store is on again.
func (w *ShopifyWebhookWorker) processTenant(ctx context.Context, tenantID string, purge bool) {
	defer utilities.Recover("shopify webhooks "+tenantID, w.logger.System(), nil)

	if !tenantFeatureEnabled(w.tenantManager, tenantID, tenant.FeatureStore, w.logger) {
		return
	}
	tenantCtx, err := w.tenantManager.NewContextFromID(tenantID)
	if err != nil {
		w.logger.System().Warn("Shopify webhook worker skipped a tenant: no context", "tenantId", tenantID, "error", err)
		return
	}
	w.processContext(ctx, tenantCtx, purge)
}

// processContext resets stuck rows, purges old ones when asked, then processes up to
// shopifyWebhookBatch due rows.
func (w *ShopifyWebhookWorker) processContext(ctx context.Context, tenantCtx *tenant.Context, purge bool) {
	tenantID := tenantCtx.TenantID
	repo := tenantCtx.ShopifyWebhookRepo()
	now := w.now()

	if reset, err := repo.ResetStuck(tenantID, now.Add(-shopifyWebhookStuckAfter), shopifyWebhookMaxAttempts, now); err != nil {
		w.logger.System().Error("Failed to reset interrupted Shopify webhooks", "tenantId", tenantID, "error", err)
	} else if reset > 0 {
		w.logger.System().Warn("Interrupted Shopify webhooks returned to the queue", "tenantId", tenantID, "count", reset)
	}

	if purge {
		if purged, err := repo.PurgeBefore(tenantID, now.Add(-shopifyWebhookRetention)); err != nil {
			w.logger.System().Error("Failed to purge old Shopify webhooks", "tenantId", tenantID, "error", err)
		} else if purged > 0 {
			w.logger.System().Info("Purged old Shopify webhooks", "tenantId", tenantID, "count", purged)
		}
	}

	due, err := repo.FindDue(tenantID, now, shopifyWebhookBatch)
	if err != nil {
		w.logger.System().Error("Failed to read due Shopify webhooks", "tenantId", tenantID, "error", err)
		return
	}
	for _, delivery := range due {
		select {
		case <-ctx.Done():
			return
		default:
			w.processDelivery(ctx, tenantCtx, repo, delivery)
		}
	}
}

// processDelivery claims and processes one row. A panic counts as a failed attempt, and
// the next row is still processed.
func (w *ShopifyWebhookWorker) processDelivery(ctx context.Context, tenantCtx *tenant.Context, repo repositories.ShopifyWebhookRepository, delivery *shopifywebhook.Delivery) {
	tenantID := tenantCtx.TenantID
	claimed, err := repo.Claim(tenantID, delivery.WebhookID, w.now())
	if err != nil {
		w.logger.System().Error("Failed to claim Shopify webhook", "tenantId", tenantID, "webhookId", delivery.WebhookID, "error", err)
		return
	}
	if !claimed {
		return // another worker has it
	}
	attempt := delivery.Attempts + 1

	defer utilities.Recover("shopify webhook "+tenantID, w.logger.System(), func(v any) {
		w.recordFailure(tenantCtx, repo, delivery, attempt, fmt.Errorf("panic while processing: %v", v))
	})

	start := time.Now()
	if err := w.handle(ctx, tenantCtx, delivery); err != nil {
		w.recordFailure(tenantCtx, repo, delivery, attempt, err)
		return
	}
	if err := repo.MarkDone(tenantID, delivery.WebhookID, w.now()); err != nil {
		w.logger.System().Error("Failed to mark Shopify webhook done", "tenantId", tenantID, "webhookId", delivery.WebhookID, "error", err)
	}
	w.logger.System().Info("Shopify webhook processed", "tenantId", tenantID, "topic", delivery.Topic, "webhookId", delivery.WebhookID, "attempt", attempt, "duration", time.Since(start))
}

// recordFailure fails the row when its body cannot be processed or its attempts are used
// up, logging at Error and mailing the admin; otherwise it schedules the next attempt.
func (w *ShopifyWebhookWorker) recordFailure(tenantCtx *tenant.Context, repo repositories.ShopifyWebhookRepository, delivery *shopifywebhook.Delivery, attempt int, procErr error) {
	tenantID := tenantCtx.TenantID
	now := w.now()
	if errors.Is(procErr, ErrWebhookPayload) || attempt >= shopifyWebhookMaxAttempts {
		if err := repo.MarkFailed(tenantID, delivery.WebhookID, procErr.Error(), now); err != nil {
			w.logger.System().Error("Failed to mark Shopify webhook failed", "tenantId", tenantID, "webhookId", delivery.WebhookID, "error", err)
		}
		w.logger.System().Error("Shopify webhook permanently failed", "tenantId", tenantID, "topic", delivery.Topic, "webhookId", delivery.WebhookID, "attempt", attempt, "error", procErr)
		w.saleService.enqueueAdminEmail(tenantCtx, "webhook-failed", map[string]any{
			"Topic":     delivery.Topic,
			"WebhookID": delivery.WebhookID,
			"LastError": procErr.Error(),
		})
		return
	}

	next := now.Add(shopifyWebhookBackoff[attempt-1])
	if err := repo.MarkRetry(tenantID, delivery.WebhookID, next, procErr.Error(), now); err != nil {
		w.logger.System().Error("Failed to schedule Shopify webhook retry", "tenantId", tenantID, "webhookId", delivery.WebhookID, "error", err)
	}
	w.logger.System().Warn("Shopify webhook failed; will retry", "tenantId", tenantID, "topic", delivery.Topic, "webhookId", delivery.WebhookID, "attempt", attempt, "nextAttempt", next, "error", procErr)
}

// dispatch does the work of one delivery by topic. An unknown topic is done with no work.
func (w *ShopifyWebhookWorker) dispatch(ctx context.Context, tenantCtx *tenant.Context, delivery *shopifywebhook.Delivery) error {
	body := []byte(delivery.Body)
	switch delivery.Topic {
	case "orders/paid":
		var order ShopifyPaidOrder
		if err := json.Unmarshal(body, &order); err != nil {
			return fmt.Errorf("%w: %v", ErrWebhookPayload, err)
		}
		return w.saleService.ProcessOrdersPaid(tenantCtx, order)

	case "refunds/create":
		var refund ShopifyRefund
		if err := json.Unmarshal(body, &refund); err != nil {
			return fmt.Errorf("%w: %v", ErrWebhookPayload, err)
		}
		return w.saleService.ProcessRefund(tenantCtx, refund)

	case "orders/cancelled":
		var order ShopifyCancelledOrder
		if err := json.Unmarshal(body, &order); err != nil {
			return fmt.Errorf("%w: %v", ErrWebhookPayload, err)
		}
		return w.saleService.ProcessOrderCancelled(tenantCtx, order)

	case "products/update", "products/delete":
		gid, err := w.shopifyService.ParseWebhook(body)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrWebhookPayload, err)
		}
		// Only resources this site imported are synced.
		exists, err := w.resourceService.ExistsByShopifyGID(tenantCtx, gid)
		if err != nil {
			return fmt.Errorf("failed to check local Shopify resource: %w", err)
		}
		if !exists {
			w.logger.System().Debug("Ignoring webhook for untracked Shopify resource", "gid", gid, "topic", delivery.Topic)
			return nil
		}
		// A deleted product is marked, never removed: services keep their gid and stay paid.
		var op string
		if delivery.Topic == "products/delete" {
			op, err = w.shopifyService.MarkProductDeleted(tenantCtx, gid)
		} else {
			op, err = w.shopifyService.SyncProductByGID(ctx, tenantCtx, gid)
		}
		if err != nil {
			return fmt.Errorf("failed to sync Shopify resource %s: %w", gid, err)
		}
		w.logger.System().Info("Shopify product webhook synced", "tenantId", tenantCtx.TenantID, "topic", delivery.Topic, "gid", gid, "operation", op)
		return nil

	default:
		w.logger.System().Debug("Unsupported Shopify webhook topic recorded", "topic", delivery.Topic, "tenantId", tenantCtx.TenantID)
		return nil
	}
}
