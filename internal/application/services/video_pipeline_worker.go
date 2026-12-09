// Package services provides business logic and orchestration for the application.
package services

import (
	"context"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// VideoPipelineWorker drives the video pipeline for all active tenants: it finishes or
// retries every due job, and cleans up after uploads that were never finished. Webhooks
// only make a job due sooner; the worker alone does the work, so a missed webhook or a
// restart loses nothing.
type VideoPipelineWorker struct {
	pipelineService *VideoPipelineService
	tenantManager   *tenant.Manager
	logger          *logging.ChanneledLogger
}

// NewVideoPipelineWorker creates a new background worker instance.
func NewVideoPipelineWorker(
	pipelineService *VideoPipelineService,
	tenantManager *tenant.Manager,
	logger *logging.ChanneledLogger,
) *VideoPipelineWorker {
	return &VideoPipelineWorker{
		pipelineService: pipelineService,
		tenantManager:   tenantManager,
		logger:          logger,
	}
}

// Start begins the background loop for the video pipeline.
func (w *VideoPipelineWorker) Start(ctx context.Context) {
	// 1. Initial Startup Delay (Short delay to allow container and database initialization)
	startupDelay := config.VideoPipelineStartupDelay
	w.logger.System().Info("Video pipeline worker scheduled", "delaySeconds", startupDelay.Seconds())

	select {
	case <-ctx.Done():
		return
	case <-time.After(startupDelay):
		// Proceed
	}

	// 2. Periodic Ticker
	ticker := time.NewTicker(config.VideoPipelineTick)
	defer ticker.Stop()

	w.logger.System().Info("Video pipeline worker active", "intervalSeconds", config.VideoPipelineTick.Seconds())

	// Run immediate first pass. It also retries, straight away, every job that was
	// waiting out a backoff when the server stopped.
	w.runPass(ctx, true)

	for {
		select {
		case <-ctx.Done():
			w.logger.System().Info("Video pipeline worker stopping...")
			return
		case <-ticker.C:
			w.runPass(ctx, false)
		}
	}
}

// runPass iterates through all active tenants and processes their due jobs.
func (w *VideoPipelineWorker) runPass(ctx context.Context, afterStart bool) {
	activeTenants, err := w.getActiveTenantIDs()
	if err != nil {
		w.logger.System().Error("Video pipeline worker failed to get active tenants", "error", err)
		return
	}

	for _, tenantID := range activeTenants {
		select {
		case <-ctx.Done():
			return
		default:
			// One tenant's panic is logged and the pass goes on to the next.
			func() {
				defer utilities.Recover("video pipeline "+tenantID, w.logger.System(), nil)
				w.processTenant(tenantID, afterStart)
			}()
		}
	}
}

// processTenant runs one pass for a tenant. A tenant without Video is skipped before any
// database query or vendor call; its jobs wait until Video is on again.
func (w *VideoPipelineWorker) processTenant(tenantID string, afterStart bool) {
	if !tenantFeatureEnabled(w.tenantManager, tenantID, tenant.FeatureVideo, w.logger) {
		return
	}

	tenantCtx, err := w.tenantManager.NewContextFromID(tenantID)
	if err != nil {
		w.logger.System().Error("Failed to get tenant context for video pipeline", "tenantId", tenantID, "error", err)
		return
	}

	now := time.Now().UTC()
	if afterStart {
		w.pipelineService.WakeRetryingJobs(tenantCtx, now)
	}
	w.pipelineService.ProcessDueJobs(tenantCtx, now)
}

// getActiveTenantIDs retrieves the list of tenants with 'active' status.
func (w *VideoPipelineWorker) getActiveTenantIDs() ([]string, error) {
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
