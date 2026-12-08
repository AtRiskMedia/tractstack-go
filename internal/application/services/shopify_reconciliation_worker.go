package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// ShopifyReconciliationWorker handles periodic background synchronization
// of products for all active tenants. When each tenant last succeeded is kept in its
// shopify_sync_state table, so a failed or held pass is retried on the next hourly tick
// and a restart does not reset the schedule.
type ShopifyReconciliationWorker struct {
	shopifyService *ShopifyService
	tenantManager  *tenant.Manager
	logger         *logging.ChanneledLogger
}

// NewShopifyReconciliationWorker creates a new background worker instance.
func NewShopifyReconciliationWorker(
	shopifyService *ShopifyService,
	tenantManager *tenant.Manager,
	logger *logging.ChanneledLogger,
) *ShopifyReconciliationWorker {
	return &ShopifyReconciliationWorker{
		shopifyService: shopifyService,
		tenantManager:  tenantManager,
		logger:         logger,
	}
}

// Start begins the background loop with a staggered startup delay.
func (w *ShopifyReconciliationWorker) Start(ctx context.Context) {
	// 1. Initial Staggered Delay
	startupDelay := config.ShopifyReconcileStartupDelay
	w.logger.System().Info("Shopify reconciliation worker scheduled", "delayMinutes", startupDelay.Minutes())

	select {
	case <-ctx.Done():
		return
	case <-time.After(startupDelay):
		// Proceed to first pass
	}

	// 2. Periodic Ticker
	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()

	w.logger.System().Info("Shopify reconciliation worker active", "intervalHours", config.ShopifyReconcileInterval.Hours())

	// Run immediate first pass after the startup delay
	w.runPass(ctx)

	for {
		select {
		case <-ctx.Done():
			w.logger.System().Info("Shopify reconciliation worker stopping...")
			return
		case <-ticker.C:
			w.runPass(ctx)
		}
	}
}

// runPass iterates through all active tenants and reconciles those that are due.
func (w *ShopifyReconciliationWorker) runPass(ctx context.Context) {
	activeTenants, err := w.getActiveTenantIDs()
	if err != nil {
		w.logger.System().Error("Reconciliation worker failed to get active tenants", "error", err)
		return
	}

	for _, tenantID := range activeTenants {
		select {
		case <-ctx.Done():
			return
		default:
			// One tenant's panic is logged and the pass goes on to the next.
			func() {
				defer utilities.Recover("shopify reconciliation "+tenantID, w.logger.System(), nil)
				w.performReconciliation(ctx, tenantID)
			}()
		}
	}
}

// shopifyReconcileDue reports whether a tenant whose last successful pass was at last
// (found is false before the first) is due at now.
func shopifyReconcileDue(last time.Time, found bool, now time.Time, interval time.Duration) bool {
	return !found || now.Sub(last) >= interval
}

// readShopifyLastSuccess returns when the tenant's last reconcile pass succeeded.
func readShopifyLastSuccess(db *sql.DB) (time.Time, bool, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	var raw sql.NullString
	err := db.QueryRowContext(ctx, `SELECT last_success_at FROM shopify_sync_state WHERE id = 1`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, fmt.Errorf("failed to read the Shopify sync state: %w", err)
	}
	if !raw.Valid || raw.String == "" {
		return time.Time{}, false, nil
	}
	last, err := time.Parse(time.RFC3339Nano, raw.String)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("unreadable Shopify sync time %q: %w", raw.String, err)
	}
	return last, true, nil
}

// recordShopifySuccess stores the time of a successful reconcile pass.
func recordShopifySuccess(db *sql.DB, at time.Time) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	_, err := db.ExecContext(ctx, `INSERT INTO shopify_sync_state (id, last_success_at) VALUES (1, ?)
		ON CONFLICT(id) DO UPDATE SET last_success_at = excluded.last_success_at`, at.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("failed to record the Shopify sync: %w", err)
	}
	return nil
}

// performReconciliation reconciles one tenant when it is due. A tenant without Store is
// skipped before any database query or Shopify call.
func (w *ShopifyReconciliationWorker) performReconciliation(ctx context.Context, tenantID string) {
	if !tenantFeatureEnabled(w.tenantManager, tenantID, tenant.FeatureStore, w.logger) {
		return
	}

	tenantCtx, err := w.tenantManager.NewContextFromID(tenantID)
	if err != nil {
		fmt.Printf("✗ Failed to get tenant context for %s: %v\n", tenantID, err)
		w.logger.System().Error("Failed to get tenant context for Shopify sync", "tenantId", tenantID, "error", err)
		return
	}
	w.reconcileContext(ctx, tenantCtx)
}

// reconcileContext runs a pass for a tenant that is due and records it only when it
// succeeded. A failed or held pass is logged at Error and records nothing.
func (w *ShopifyReconciliationWorker) reconcileContext(ctx context.Context, tenantCtx *tenant.Context) {
	tenantID := tenantCtx.TenantID
	db := tenantCtx.Database.Conn

	last, found, err := readShopifyLastSuccess(db)
	if err != nil {
		w.logger.System().Error("Shopify background sync skipped", "tenantId", tenantID, "error", err)
		return
	}
	if !shopifyReconcileDue(last, found, time.Now(), config.ShopifyReconcileInterval) {
		return
	}

	start := time.Now()
	fmt.Printf("▶ Starting targeted Shopify background sync for tenant: %s\n", tenantID)
	w.logger.System().Info("Starting targeted background Shopify sync", "tenantId", tenantID)

	tracked, reconciled, marked, err := w.shopifyService.ReconcileAll(ctx, tenantCtx)
	if err != nil {
		fmt.Printf("✗ Shopify background sync failed for %s: %v\n", tenantID, err)
		w.logger.System().Error("Shopify background sync failed", "tenantId", tenantID, "error", err,
			"trackedVerified", tracked, "reconciledCount", reconciled, "markedUnavailableCount", marked)
		return
	}
	if err := recordShopifySuccess(db, time.Now()); err != nil {
		w.logger.System().Error("Shopify background sync succeeded but was not recorded", "tenantId", tenantID, "error", err)
	}

	duration := time.Since(start)
	fmt.Printf("✓ Shopify background sync complete for %s: %d updated/created, %d marked unavailable, %d tracked resources verified (%v)\n",
		tenantID, reconciled, marked, tracked, duration.Round(time.Second))

	w.logger.System().Info("Shopify background sync successful",
		"tenantId", tenantID,
		"trackedVerified", tracked,
		"reconciledCount", reconciled,
		"markedUnavailableCount", marked,
		"duration", duration)
}

func (w *ShopifyReconciliationWorker) getActiveTenantIDs() ([]string, error) {
	registry, err := tenant.LoadTenantRegistry()
	if err != nil {
		return nil, err
	}

	active := make([]string, 0)
	for id, info := range registry.Tenants {
		if info.Status == "active" {
			active = append(active, id)
		}
	}
	return active, nil
}
