// Package services provides business logic and orchestration for the application.
package services

import (
	"context"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/booking"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// BookingReconciliationWorker handles periodic background cleanup of expired
// pending bookings for all active tenants, and sends remote confirmations whose
// deferred send was lost.
type BookingReconciliationWorker struct {
	tenantManager  *tenant.Manager
	bookingService *BookingService
	logger         *logging.ChanneledLogger
}

// NewBookingReconciliationWorker creates a new background worker instance.
func NewBookingReconciliationWorker(
	tenantManager *tenant.Manager,
	bookingService *BookingService,
	logger *logging.ChanneledLogger,
) *BookingReconciliationWorker {
	return &BookingReconciliationWorker{
		tenantManager:  tenantManager,
		bookingService: bookingService,
		logger:         logger,
	}
}

// Start begins the background loop for cleaning up expired bookings.
func (w *BookingReconciliationWorker) Start(ctx context.Context) {
	// 1. Initial Startup Delay (Short delay to allow container and database initialization)
	startupDelay := 30 * time.Second
	w.logger.System().Info("Booking reconciliation worker scheduled", "delaySeconds", startupDelay.Seconds())

	select {
	case <-ctx.Done():
		return
	case <-time.After(startupDelay):
		// Proceed
	}

	// 2. Periodic Ticker (Runs every 5 minutes as specified in the backend roadmap)
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()

	w.logger.System().Info("Booking reconciliation worker active", "intervalMinutes", 5)

	// Run immediate first pass
	w.runPass(ctx)

	for {
		select {
		case <-ctx.Done():
			w.logger.System().Info("Booking reconciliation worker stopping...")
			return
		case <-ticker.C:
			w.runPass(ctx)
		}
	}
}

// runPass iterates through all active tenants and performs cleanup.
func (w *BookingReconciliationWorker) runPass(ctx context.Context) {
	activeTenants, err := w.getActiveTenantIDs()
	if err != nil {
		w.logger.System().Error("Booking reconciliation worker failed to get active tenants", "error", err)
		return
	}

	for _, tenantID := range activeTenants {
		select {
		case <-ctx.Done():
			return
		default:
			// One tenant's panic is logged and the pass goes on to the next.
			func() {
				defer utilities.Recover("booking reconciliation "+tenantID, w.logger.System(), nil)
				w.performCleanup(tenantID)
			}()
		}
	}
}

// performCleanup deletes a tenant's expired pending bookings, finishes its calendar work and
// sends its lost remote confirmations. A tenant without Bookings is skipped before any
// database query. Each step recovers its own panic, and a failed one does not skip the next.
func (w *BookingReconciliationWorker) performCleanup(tenantID string) {
	if !tenantFeatureEnabled(w.tenantManager, tenantID, tenant.FeatureBookings, w.logger) {
		return
	}

	tenantCtx, err := w.tenantManager.NewContextFromID(tenantID)
	if err != nil {
		w.logger.System().Error("Failed to get tenant context for booking cleanup", "tenantId", tenantID, "error", err)
		return
	}

	w.deleteExpiredHolds(tenantCtx)
	w.finishGoogleSyncs(tenantCtx) // first, so that a lost remote confirmation has its link
	w.sendLostRemoteConfirmations(tenantCtx)
}

// finishGoogleSyncs does the calendar work a restart or a lost answer left undone.
func (w *BookingReconciliationWorker) finishGoogleSyncs(tenantCtx *tenant.Context) {
	defer utilities.Recover("google calendar sweep "+tenantCtx.TenantID, w.logger.System(), nil)
	found, err := w.bookingService.FinishGoogleSyncs(tenantCtx, time.Now().UTC())
	if err != nil {
		w.logger.System().Error("Google calendar sweep failed", "tenantId", tenantCtx.TenantID, "error", err)
		return
	}
	if found > 0 {
		w.logger.System().Info("Google calendar sweep took up unfinished bookings", "tenantId", tenantCtx.TenantID, "count", found)
	}
}

// deleteExpiredHolds deletes pending bookings older than the hold timeout and bookings in
// checkout older than CheckoutHoldTimeout.
func (w *BookingReconciliationWorker) deleteExpiredHolds(tenantCtx *tenant.Context) {
	defer utilities.Recover("booking hold cleanup "+tenantCtx.TenantID, w.logger.System(), nil)
	tenantID := tenantCtx.TenantID

	// A pending hold expires after the configured hold timeout; a hold handed to
	// Shopify checkout after CheckoutHoldTimeout.
	now := time.Now().UTC()
	expirationTime := now.Add(-config.BookingHoldTimeout)
	repo := tenantCtx.BookingRepo()

	deleted, err := repo.DeleteExpiredPending(tenantID, expirationTime, now.Add(-booking.CheckoutHoldTimeout))
	if err != nil {
		w.logger.System().Error("Failed to delete expired pending bookings", "tenantId", tenantID, "error", err)
		return
	}

	if deleted > 0 {
		w.logger.System().Info("Cleaned up expired pending bookings",
			"tenantId", tenantID,
			"deletedCount", deleted,
			"expirationBoundary", expirationTime)
	}
}

// sendLostRemoteConfirmations queues the remote confirmations a restart or a lost
// Google sync left unsent.
func (w *BookingReconciliationWorker) sendLostRemoteConfirmations(tenantCtx *tenant.Context) {
	defer utilities.Recover("remote confirmation sweep "+tenantCtx.TenantID, w.logger.System(), nil)
	found, err := w.bookingService.SendUnsentRemoteConfirmations(tenantCtx, time.Now().UTC())
	if err != nil {
		w.logger.System().Error("Remote confirmation sweep failed", "tenantId", tenantCtx.TenantID, "error", err)
		return
	}
	if found > 0 {
		w.logger.System().Info("Remote confirmation sweep found unsent confirmations", "tenantId", tenantCtx.TenantID, "count", found)
	}
}

// getActiveTenantIDs retrieves the list of tenants with 'active' status.
func (w *BookingReconciliationWorker) getActiveTenantIDs() ([]string, error) {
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
