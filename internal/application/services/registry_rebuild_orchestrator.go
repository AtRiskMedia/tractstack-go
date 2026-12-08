// in: internal/application/services/registry_rebuild_orchestrator.go

package services

import (
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
)

// rebuildJob defines the data needed to perform a registry rebuild.
type rebuildJob struct {
	tenantID        string
	storyfragmentID string
}

// RegistryRebuildOrchestrator manages an asynchronous queue for rebuilding
// StoryfragmentBeliefRegistry entries to prevent stale cache data.
type RegistryRebuildOrchestrator struct {
	logger            *logging.ChanneledLogger
	jobQueue          chan rebuildJob
	tenantManager     *tenant.Manager
	beliefRegistrySvc *BeliefRegistryService
}

// NewRegistryRebuildOrchestrator creates and starts a new orchestrator.
func NewRegistryRebuildOrchestrator(
	logger *logging.ChanneledLogger,
	tenantManager *tenant.Manager,
	brs *BeliefRegistryService,
) *RegistryRebuildOrchestrator {
	orchestrator := &RegistryRebuildOrchestrator{
		logger:            logger,
		jobQueue:          make(chan rebuildJob, 100), // Buffered channel for 100 jobs
		tenantManager:     tenantManager,
		beliefRegistrySvc: brs,
	}

	go orchestrator.startWorker()

	logger.Startup().Info("RegistryRebuildOrchestrator started with a background worker.")
	return orchestrator
}

// EnqueueRebuild adds a page to the queue for a belief registry rebuild. It returns false when
// the queue is full.
func (o *RegistryRebuildOrchestrator) EnqueueRebuild(tenantID, storyfragmentID string) bool {
	select {
	case o.jobQueue <- rebuildJob{tenantID: tenantID, storyfragmentID: storyfragmentID}:
		o.logger.Cache().Debug("Enqueued belief registry rebuild job", "tenantId", tenantID, "storyfragmentId", storyfragmentID)
		return true
	default:
		o.logger.Cache().Warn("Belief registry rebuild queue is full. The next page view builds the registry.", "tenantId", tenantID, "storyfragmentId", storyfragmentID)
		return false
	}
}

// startWorker is the background goroutine that processes rebuild jobs sequentially.
func (o *RegistryRebuildOrchestrator) startWorker() {
	for job := range o.jobQueue {
		o.processJob(job)
	}
}

// processJob rebuilds one storyfragment's belief registry. A panic in it is logged and
// the worker goes on with the next job.
func (o *RegistryRebuildOrchestrator) processJob(job rebuildJob) {
	defer utilities.Recover("belief registry rebuild "+job.tenantID, o.logger.Cache(), nil)

	o.logger.Cache().Info("Worker picked up belief registry rebuild job", "tenantId", job.tenantID, "storyfragmentId", job.storyfragmentID)

	tenantCtx, err := o.tenantManager.NewContextFromID(job.tenantID)
	if err != nil {
		o.logger.Cache().Error("Worker failed to create tenant context", "error", err, "tenantId", job.tenantID)
		return
	}

	if _, err := o.beliefRegistrySvc.Refresh(tenantCtx, job.storyfragmentID); err != nil {
		o.logger.Cache().Error("Worker failed to build belief registry", "error", err, "storyfragmentId", job.storyfragmentID)
	} else {
		o.logger.Cache().Info("Worker successfully rebuilt belief registry", "storyfragmentId", job.storyfragmentID)
	}

	if err := tenantCtx.Close(); err != nil {
		o.logger.Cache().Error("Worker failed to close tenant context", "error", err, "tenantId", job.tenantID)
	}
}
