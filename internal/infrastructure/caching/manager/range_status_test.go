package manager

import (
	"slices"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
)

const rangeStatusTenant = "range-status-tenant"

// rangeStatusNow is the time every range-status test runs at: half past an hour, so
// that no result depends on the minute the test is run in.
var rangeStatusNow = time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC)

func newRangeStatusManager(t *testing.T) *Manager {
	t.Helper()
	m := NewManager(nil)
	m.now = func() time.Time { return rangeStatusNow }
	m.InitializeTenant(rangeStatusTenant)
	return m
}

func storeFreshBins(m *Manager, epinetID string, hourKeys []string) {
	for _, hourKey := range hourKeys {
		m.SetHourlyEpinetBin(rangeStatusTenant, epinetID, hourKey, &types.HourlyEpinetBin{
			Data:       &types.HourlyEpinetData{Steps: map[string]*types.HourlyEpinetStepData{}},
			ComputedAt: rangeStatusNow,
		})
	}
}

// Every epinet's bins are checked: a second epinet missing an hour makes the range
// missing, even when the first epinet is complete. Each missing hour is listed once.
func TestRangeCacheStatusChecksEveryEpinet(t *testing.T) {
	m := newRangeStatusManager(t)
	hourKeys := utilities.GetHourKeysForCustomRangeAt(rangeStatusNow, 168, 0)
	storeFreshBins(m, "first", hourKeys)
	storeFreshBins(m, "second", hourKeys[:len(hourKeys)-30])
	storeFreshBins(m, "third", hourKeys[:len(hourKeys)-30])

	if got := m.GetRangeCacheStatus(rangeStatusTenant, []string{"first"}, 168, 0); got.Action != "proceed" {
		t.Fatalf("first epinet alone: %q; want proceed", got.Action)
	}
	status := m.GetRangeCacheStatus(rangeStatusTenant, []string{"first", "second", "third"}, 168, 0)
	if status.Action == "proceed" {
		t.Fatal("a missing hour of the second epinet was not seen")
	}
	if !status.FoundAny {
		t.Error("FoundAny false although bins exist")
	}
	if got := m.GetRangeCacheStatus(rangeStatusTenant, []string{"no-bins"}, 168, 0); got.FoundAny || got.Action != "load_range" {
		t.Errorf("an epinet with no bins: %+v; want load_range and FoundAny false", got)
	}
	if len(status.MissingHours) != 30 {
		t.Errorf("%d missing hours; want 30, each listed once", len(status.MissingHours))
	}

	storeFreshBins(m, "second", hourKeys)
	storeFreshBins(m, "third", hourKeys)
	if got := m.GetRangeCacheStatus(rangeStatusTenant, []string{"first", "second", "third"}, 168, 0); got.Action != "proceed" {
		t.Errorf("all epinets complete: %q; want proceed", got.Action)
	}
}

// A gap within the newest 24 hours takes the recent-hours refresh; a gap reaching
// further back takes the full warm. An expired current hour is missing.
func TestRangeCacheStatusRecentGapAction(t *testing.T) {
	m := newRangeStatusManager(t)
	hourKeys := utilities.GetHourKeysForCustomRangeAt(rangeStatusNow, 168, 0) // oldest first
	newest := len(hourKeys) - 1

	storeFreshBins(m, "e", hourKeys[:newest-23]) // offsets 24..168 present, 0..23 missing
	status := m.GetRangeCacheStatus(rangeStatusTenant, []string{"e"}, 168, 0)
	if status.Action != "refresh_current" || len(status.MissingHours) != 24 {
		t.Errorf("newest 24 hours missing: %q with %d hours; want refresh_current with 24", status.Action, len(status.MissingHours))
	}

	m2 := newRangeStatusManager(t)
	storeFreshBins(m2, "e", hourKeys[:newest-24]) // offsets 0..24 missing
	if got := m2.GetRangeCacheStatus(rangeStatusTenant, []string{"e"}, 168, 0); got.Action != "load_range" {
		t.Errorf("25 newest hours missing: %q; want load_range", got.Action)
	}

	m3 := newRangeStatusManager(t)
	storeFreshBins(m3, "e", hourKeys)
	m3.SetHourlyEpinetBin(rangeStatusTenant, "e", hourKeys[newest], &types.HourlyEpinetBin{
		Data:       &types.HourlyEpinetData{Steps: map[string]*types.HourlyEpinetStepData{}},
		ComputedAt: rangeStatusNow.Add(-time.Hour),
	})
	status = m3.GetRangeCacheStatus(rangeStatusTenant, []string{"e"}, 168, 0)
	if status.Action != "refresh_current" || !slices.Equal(status.MissingHours, []string{hourKeys[newest]}) || !status.CurrentHourExpired {
		t.Errorf("expired current hour: %+v; want refresh_current for %s", status, hourKeys[newest])
	}
}

// A closed hour's bin that was computed while the hour was still running (or within
// the grace minute after it) misses the hour's last events: it is listed for the
// recent-hours refresh, once. A bin computed after that is final.
func TestRangeCacheStatusRefreshesClosedHour(t *testing.T) {
	m := newRangeStatusManager(t)
	hourKeys := utilities.GetHourKeysForCustomRangeAt(rangeStatusNow, 48, 0)
	storeFreshBins(m, "epinet", hourKeys)
	if got := m.GetRangeCacheStatus(rangeStatusTenant, []string{"epinet"}, 48, 0); got.Action != "proceed" {
		t.Fatalf("fresh bins: %+v; want proceed", got)
	}

	currentHour := rangeStatusNow.Truncate(time.Hour)
	store := func(hour time.Time, computedAt time.Time) {
		m.SetHourlyEpinetBin(rangeStatusTenant, "epinet", utilities.FormatHourKey(hour), &types.HourlyEpinetBin{
			Data:       &types.HourlyEpinetData{Steps: map[string]*types.HourlyEpinetStepData{}},
			ComputedAt: computedAt,
		})
	}
	lastHour := currentHour.Add(-time.Hour)

	// Computed at minute 50 of its own hour.
	store(lastHour, lastHour.Add(50*time.Minute))
	status := m.GetRangeCacheStatus(rangeStatusTenant, []string{"epinet"}, 48, 0)
	if status.Action != "refresh_current" || !slices.Equal(status.MissingHours, []string{utilities.FormatHourKey(lastHour)}) || !status.FoundAny {
		t.Errorf("closed hour computed during the hour: %+v; want refresh_current for that hour only", status)
	}

	// Computed 30 seconds after the hour ended: still inside the grace minute.
	store(lastHour, currentHour.Add(30*time.Second))
	if got := m.GetRangeCacheStatus(rangeStatusTenant, []string{"epinet"}, 48, 0); got.Action != "refresh_current" {
		t.Errorf("closed hour computed 30 s after its end: %q; want refresh_current", got.Action)
	}

	// Computed two minutes after the hour ended: final.
	store(lastHour, currentHour.Add(2*time.Minute))
	if got := m.GetRangeCacheStatus(rangeStatusTenant, []string{"epinet"}, 48, 0); got.Action != "proceed" {
		t.Errorf("closed hour computed 2 min after its end: %+v; want proceed", got)
	}

	// An hour older than the newest 24, computed during itself, needs the full warm.
	oldHour := currentHour.Add(-30 * time.Hour)
	store(oldHour, oldHour.Add(10*time.Minute))
	if got := m.GetRangeCacheStatus(rangeStatusTenant, []string{"epinet"}, 48, 0); got.Action != "load_range" {
		t.Errorf("old closed hour computed during the hour: %q; want load_range", got.Action)
	}
}

// DeleteEpinetBins removes one epinet's bins and no other's, also when one id is the
// start of another.
func TestDeleteEpinetBins(t *testing.T) {
	m := newRangeStatusManager(t)
	hourKeys := utilities.GetHourKeysForCustomRangeAt(rangeStatusNow, 3, 0)
	storeFreshBins(m, "ep", hourKeys)
	storeFreshBins(m, "ep2", hourKeys)

	m.DeleteEpinetBins(rangeStatusTenant, "ep")
	if found, _ := m.GetHourlyEpinetRange(rangeStatusTenant, "ep", hourKeys); len(found) != 0 {
		t.Errorf("%d bins of the deleted epinet remain", len(found))
	}
	if found, _ := m.GetHourlyEpinetRange(rangeStatusTenant, "ep2", hourKeys); len(found) != len(hourKeys) {
		t.Errorf("%d of %d bins of the other epinet remain", len(found), len(hourKeys))
	}
}
