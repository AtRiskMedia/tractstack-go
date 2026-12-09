package cleanup

import (
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

const cleanupTestTenant = "cleanup-tenant"

func newCleanupTestWorker(t *testing.T) (*Worker, *manager.Manager) {
	t.Helper()
	cm := manager.NewManager(nil)
	cm.InitializeTenant(cleanupTestTenant)
	cfg := &Config{
		ContentCacheTTL:   config.ContentCacheTTL,
		SessionCacheTTL:   config.UserStateTTL,
		AnalyticsCacheTTL: config.AnalyticsBinTTL,
		FragmentCacheTTL:  config.HTMLChunkTTL,
		CurrentHourTTL:    config.CurrentHourTTL,
	}
	return NewWorker(cm, nil, cfg, nil), cm
}

func storeBinAt(cm *manager.Manager, offset int) string {
	now := time.Now().UTC()
	currentHour := time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), 0, 0, 0, time.UTC)
	hourKey := utilities.FormatHourKey(currentHour.Add(-time.Duration(offset) * time.Hour))
	cm.SetHourlyEpinetBin(cleanupTestTenant, "ep1", hourKey, &types.HourlyEpinetBin{
		Data:       &types.HourlyEpinetData{Steps: map[string]*types.HourlyEpinetStepData{}},
		ComputedAt: now,
	})
	return hourKey
}

// Bins whose hour is older than the 674 served hours are removed, whatever their
// computation time; the oldest served hour (offset 673) stays.
func TestCleanupPurgesBinsOlderThan674Hours(t *testing.T) {
	w, cm := newCleanupTestWorker(t)
	cm.TouchAnalyticsRequest(cleanupTestTenant)
	kept := []string{storeBinAt(cm, 0), storeBinAt(cm, 100), storeBinAt(cm, 673)}
	purged := []string{storeBinAt(cm, 674), storeBinAt(cm, 1000)}

	w.cleanupTenant(cleanupTestTenant)

	for _, hourKey := range kept {
		if _, ok := cm.GetHourlyEpinetBin(cleanupTestTenant, "ep1", hourKey); !ok {
			t.Errorf("bin %s was removed; want kept", hourKey)
		}
	}
	for _, hourKey := range purged {
		if _, ok := cm.GetHourlyEpinetBin(cleanupTestTenant, "ep1", hourKey); ok {
			t.Errorf("bin %s was kept; want purged", hourKey)
		}
	}
}

// A tenant whose last analytics request is more than 24 h old loses all its bins; a
// recent request keeps them. Warms do not count as requests.
func TestCleanupEvictsIdleTenantAnalytics(t *testing.T) {
	w, cm := newCleanupTestWorker(t)
	hourKey := storeBinAt(cm, 1)

	cm.TouchAnalyticsRequest(cleanupTestTenant)
	w.cleanupTenant(cleanupTestTenant)
	if _, ok := cm.GetHourlyEpinetBin(cleanupTestTenant, "ep1", hourKey); !ok {
		t.Fatal("bins of a tenant asked for just now were evicted")
	}

	cache, err := cm.GetTenantAnalyticsCache(cleanupTestTenant)
	if err != nil {
		t.Fatal(err)
	}
	cache.Mu.Lock()
	cache.LastRequest = time.Now().UTC().Add(-25 * time.Hour)
	cache.Mu.Unlock()
	storeBinAt(cm, 2) // a warm writing does not count as a request

	w.cleanupTenant(cleanupTestTenant)
	cache.Mu.RLock()
	left := len(cache.EpinetBins)
	cache.Mu.RUnlock()
	if left != 0 {
		t.Errorf("%d bins left for a tenant idle 25 h; want 0", left)
	}
}
