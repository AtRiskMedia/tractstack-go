package services

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
)

// WarmStart says what StartWarm did with a request to warm a tenant's analytics.
type WarmStart int

const (
	// WarmStarted means a new background warm was started.
	WarmStarted WarmStart = iota
	// WarmRunning means a warm for the tenant is already running; nothing was started.
	WarmRunning
	// WarmBackingOff means the tenant's last warm failed less than warmFailureBackoff
	// ago; nothing was started.
	WarmBackingOff
)

// warmFailureBackoff is how long a tenant gets no new warm after a failed one.
const warmFailureBackoff = 60 * time.Second

// analyticsWarmLockKey is the one warming-lock key per tenant, shared by the full
// warm and the recent-hours refresh, whatever range was requested.
func analyticsWarmLockKey(tenantID string) string {
	return "warm:analytics:" + tenantID
}

// StartWarm runs one analytics warm for the tenant in the background, unless one is
// already running or the tenant's last warm failed less than a minute ago. The
// back-off check and the lock are taken under one mutex, and a finished warm records
// its result under the same mutex before it releases the lock, so a request never
// starts a warm in the gap after a failure. A panic in run counts as a failure.
func (ws *WarmingService) StartWarm(tenantID string, status types.RangeCacheStatus, run func() error) WarmStart {
	ws.warmMu.Lock()
	defer ws.warmMu.Unlock()

	if failedAt, failed := ws.warmFailures[tenantID]; failed && ws.currentTime().Sub(failedAt) < warmFailureBackoff {
		return WarmBackingOff
	}

	locker := caching.GetGlobalWarmingLock()
	key := analyticsWarmLockKey(tenantID)
	if !locker.TryLock(key) {
		return WarmRunning
	}

	logger := ws.analyticsLogger()
	logger.Info("Starting analytics warm", "tenantId", tenantID, "action", status.Action, "missingHours", len(status.MissingHours))
	name := "analytics warm " + tenantID
	utilities.Go(name, logger, func() {
		defer locker.Unlock(key)
		defer utilities.Recover(name, logger, func(v any) {
			ws.recordWarmResult(tenantID, fmt.Errorf("panic: %v", v))
		})
		ws.recordWarmResult(tenantID, run())
	})
	return WarmStarted
}

// recordWarmResult clears the tenant's failure on success and records its time on
// failure.
func (ws *WarmingService) recordWarmResult(tenantID string, err error) {
	ws.warmMu.Lock()
	defer ws.warmMu.Unlock()

	if err == nil {
		delete(ws.warmFailures, tenantID)
		return
	}
	if ws.warmFailures == nil {
		ws.warmFailures = make(map[string]time.Time)
	}
	ws.warmFailures[tenantID] = ws.currentTime()
	ws.analyticsLogger().Error("Analytics warm failed; no new warm for this tenant until the back-off ends", "tenantId", tenantID, "backoff", warmFailureBackoff, "error", err)
}

func (ws *WarmingService) currentTime() time.Time {
	if ws.clock != nil {
		return ws.clock()
	}
	return time.Now()
}

func (ws *WarmingService) analyticsLogger() *slog.Logger {
	if ws.logger == nil {
		return slog.Default()
	}
	return ws.logger.Analytics()
}
