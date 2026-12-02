package services

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// YouTubeWorker periodically refreshes the youtube-video resources of every active
// tenant from YouTube, and deletes them once access to the channel has been gone for
// the allowed time.
type YouTubeWorker struct {
	youtubeService *YouTubeService
	tenantManager  *tenant.Manager
	logger         *logging.ChanneledLogger

	// In-memory state tracking (resets on server restart)
	lastSync  map[string]time.Time
	syncMutex sync.RWMutex
}

// NewYouTubeWorker creates a new background worker instance.
func NewYouTubeWorker(
	youtubeService *YouTubeService,
	tenantManager *tenant.Manager,
	logger *logging.ChanneledLogger,
) *YouTubeWorker {
	return &YouTubeWorker{
		youtubeService: youtubeService,
		tenantManager:  tenantManager,
		logger:         logger,
		lastSync:       make(map[string]time.Time),
	}
}

// Start begins the background loop with a startup delay.
func (w *YouTubeWorker) Start(ctx context.Context) {
	startupDelay := config.YouTubeReconcileStartupDelay
	w.logger.System().Info("YouTube worker scheduled", "delayMinutes", startupDelay.Minutes())

	select {
	case <-ctx.Done():
		return
	case <-time.After(startupDelay):
	}

	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()

	w.logger.System().Info("YouTube worker active", "intervalHours", config.YouTubeReconcileInterval.Hours())

	w.runPass(ctx)

	for {
		select {
		case <-ctx.Done():
			w.logger.System().Info("YouTube worker stopping...")
			return
		case <-ticker.C:
			w.runPass(ctx)
		}
	}
}

// runPass iterates through all active tenants.
func (w *YouTubeWorker) runPass(ctx context.Context) {
	activeTenants, err := w.getActiveTenantIDs()
	if err != nil {
		w.logger.System().Error("YouTube worker failed to get active tenants", "error", err)
		return
	}

	for _, tenantID := range activeTenants {
		select {
		case <-ctx.Done():
			return
		default:
			w.processTenant(ctx, tenantID)
		}
	}
}

// isDue checks if the configured interval has elapsed for a specific tenant.
func (w *YouTubeWorker) isDue(tenantID string) bool {
	w.syncMutex.RLock()
	defer w.syncMutex.RUnlock()

	last, exists := w.lastSync[tenantID]
	if !exists {
		return true // Never synced this session
	}
	return time.Since(last) >= config.YouTubeReconcileInterval
}

// processTenant runs one pass for a tenant. The tenant's config is read first (a file
// read), and a tenant with nothing to do is skipped before any context is built. The
// deletion check runs on YOUTUBE_DISCONNECTED_AT alone, since a tenant waiting for it
// is by definition not connected.
func (w *YouTubeWorker) processTenant(ctx context.Context, tenantID string) {
	tenantConfig, err := tenant.LoadTenantConfig(tenantID, w.logger)
	if err != nil {
		w.logger.System().Error("Failed to load tenant config for YouTube worker", "tenantId", tenantID, "error", err)
		return
	}

	deletionPending := tenantConfig.YouTubeDisconnectedAt != ""
	connected := tenantConfig.YouTubeRefreshToken != "" && tenantConfig.YouTubeChannelID != ""
	reconcileDue := connected && w.isDue(tenantID)
	if !deletionPending && !reconcileDue {
		return
	}

	tenantCtx, err := w.tenantManager.NewContextFromID(tenantID)
	if err != nil {
		w.logger.System().Error("Failed to get tenant context for YouTube worker", "tenantId", tenantID, "error", err)
		return
	}

	if deletionPending {
		deleted, err := w.youtubeService.PurgeIfDue(tenantCtx, time.Now().UTC())
		if err != nil {
			w.logger.System().Error("YouTube deletion after disconnect failed", "tenantId", tenantID, "error", err)
		} else if deleted > 0 {
			fmt.Printf("✓ YouTube access was removed for %s: %d imported videos deleted\n", tenantID, deleted)
			w.logger.System().Info("YouTube imported videos deleted after disconnect", "tenantId", tenantID, "deletedCount", deleted)
		}
	}

	if !reconcileDue {
		return
	}

	start := time.Now()
	verified, updated, removed, err := w.youtubeService.ReconcileAll(ctx, tenantCtx)

	w.syncMutex.Lock()
	w.lastSync[tenantID] = time.Now()
	w.syncMutex.Unlock()

	if err != nil {
		fmt.Printf("✗ YouTube background sync failed for %s: %v\n", tenantID, err)
		w.logger.System().Error("YouTube background sync failed", "tenantId", tenantID, "error", err)
		return
	}

	w.logger.System().Info("YouTube background sync successful",
		"tenantId", tenantID,
		"trackedVerified", verified,
		"updatedCount", updated,
		"removedCount", removed,
		"duration", time.Since(start))
}

func (w *YouTubeWorker) getActiveTenantIDs() ([]string, error) {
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
