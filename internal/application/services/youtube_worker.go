package services

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// YouTubeWorker periodically refreshes the youtube-video and youtube-playlist resources
// of every active tenant from YouTube, renews its push subscription, and deletes the resources once
// access to the channel has been gone for the allowed time. On its own, faster ticker it
// tracks the live broadcasts of the tenants that have that switched on.
//
// The refresh and the deletion follow the YouTube module, not the feature: what is
// stored about a channel is kept current or deleted whether or not the feature is on.
// Push renewal and broadcast tracking follow the feature.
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

// Start begins the background loops: broadcast tracking at once, reconciliation after a
// startup delay. It returns only after both loops have returned, so a caller that
// awaits Start awaits the broadcast loop too.
func (w *YouTubeWorker) Start(ctx context.Context) {
	var loops sync.WaitGroup
	defer loops.Wait()
	// No recover around the whole loop: it would end the loop. Each tenant's pass
	// recovers its own panic (runBroadcastPass).
	loops.Go(func() { w.runBroadcastLoop(ctx) })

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
			// One tenant's panic is logged and the pass goes on to the next.
			func() {
				defer utilities.Recover("youtube reconciliation "+tenantID, w.logger.System(), nil)
				w.processTenant(ctx, tenantID)
			}()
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

// youtubePassWork says what one pass does for a tenant. The deletion check runs on
// YOUTUBE_DISCONNECTED_AT alone, since a tenant waiting for it is by definition not
// connected. Reconciliation runs while the module is connected and the interval has
// elapsed. The push subscription is renewed in the same pass only while the feature is on.
func (w *YouTubeWorker) youtubePassWork(tenantID string, tenantConfig *tenant.Config) (deletionPending, reconcileDue, renewPush bool) {
	deletionPending = tenantConfig.YouTubeDisconnectedAt != ""
	reconcileDue = tenant.ModuleConnected(tenantConfig, tenant.ModuleYouTube) && w.isDue(tenantID)
	renewPush = reconcileDue && tenant.FeatureEnabled(tenantConfig, tenant.FeatureYouTube)
	return deletionPending, reconcileDue, renewPush
}

// processTenant runs one pass for a tenant. The tenant's published config is read from
// its cached context, and a tenant with nothing to do is skipped before any database
// query or YouTube call.
func (w *YouTubeWorker) processTenant(ctx context.Context, tenantID string) {
	tenantCtx, err := w.tenantManager.NewContextFromID(tenantID)
	if err != nil {
		w.logger.System().Error("Failed to get tenant context for YouTube worker", "tenantId", tenantID, "error", err)
		return
	}

	deletionPending, reconcileDue, renewPush := w.youtubePassWork(tenantID, tenantCtx.Config)
	if !deletionPending && !reconcileDue {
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

	if renewPush {
		if err := w.youtubeService.RenewSubscriptionIfDue(ctx, tenantCtx, time.Now()); err != nil {
			w.logger.System().Warn("YouTube push subscription renewal failed", "tenantId", tenantID, "error", err)
		}
	}

	start := time.Now()
	verified, updated, removed, playlists, err := w.youtubeService.ReconcileAll(ctx, tenantCtx)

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
		"playlistCount", playlists,
		"duration", time.Since(start))
}

// runBroadcastLoop tracks live broadcasts at once and then every
// YouTubeBroadcastPollInterval. The first pass is not delayed: until one completes after
// a start, no site reports a broadcast (see YouTubeBroadcastsFresh).
func (w *YouTubeWorker) runBroadcastLoop(ctx context.Context) {
	ticker := time.NewTicker(config.YouTubeBroadcastPollInterval)
	defer ticker.Stop()

	w.logger.System().Info("YouTube broadcast tracking active", "intervalSeconds", config.YouTubeBroadcastPollInterval.Seconds())

	w.runBroadcastPass(ctx)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.runBroadcastPass(ctx)
		}
	}
}

// runBroadcastPass tracks the broadcasts of every active tenant that has it switched on.
func (w *YouTubeWorker) runBroadcastPass(ctx context.Context) {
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
			// One tenant's panic is logged and the pass goes on to the next.
			func() {
				defer utilities.Recover("youtube broadcast tracking "+tenantID, w.logger.System(), nil)
				w.trackTenantBroadcasts(ctx, tenantID)
			}()
		}
	}
}

// trackTenantBroadcasts runs one tracking pass for a tenant. A tenant without the YouTube
// feature, or with tracking off, makes no database query and no YouTube call.
func (w *YouTubeWorker) trackTenantBroadcasts(ctx context.Context, tenantID string) {
	if !tenantFeatureEnabled(w.tenantManager, tenantID, tenant.FeatureYouTube, w.logger) {
		return
	}
	tenantCtx, err := w.tenantManager.NewContextFromID(tenantID)
	if err != nil {
		w.logger.System().Error("Failed to get tenant context for YouTube broadcast tracking", "tenantId", tenantID, "error", err)
		return
	}
	if !tenantCtx.Config.YouTubeTrackBroadcasts {
		return
	}

	imported, refreshed, err := w.youtubeService.TrackBroadcasts(ctx, tenantCtx)
	if err != nil {
		w.logger.System().Error("YouTube broadcast tracking failed", "tenantId", tenantID, "error", err)
		return
	}
	if imported > 0 || refreshed > 0 {
		w.logger.System().Info("YouTube broadcasts tracked", "tenantId", tenantID, "importedCount", imported, "refreshedCount", refreshed)
	}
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
