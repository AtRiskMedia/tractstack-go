package services

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
)

// waitForWarmEnd calls StartWarm with a no-op until the tenant's running warm has
// ended, and returns what that call got (never WarmRunning).
func waitForWarmEnd(t *testing.T, ws *WarmingService, tenantID string) WarmStart {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if got := ws.StartWarm(tenantID, types.RangeCacheStatus{}, func() error { return nil }); got != WarmRunning {
			return got
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the warm did not end within 5 s")
	return WarmRunning
}

// Two requests for different ranges (startHour 168 and 169) start one warm: the lock
// is per tenant, not per range.
func TestStartWarmOncePerTenant(t *testing.T) {
	ws := &WarmingService{}
	tenantID := "warm-once-" + t.Name()
	release := make(chan struct{})
	var runs atomic.Int32
	run := func() error {
		runs.Add(1)
		<-release
		return nil
	}

	var wg sync.WaitGroup
	results := make([]WarmStart, 2)
	for i, startHour := range []int{168, 169} {
		wg.Go(func() {
			results[i] = ws.StartWarm(tenantID, types.RangeCacheStatus{Action: "load_range", MissingHours: make([]string, startHour)}, run)
		})
	}
	wg.Wait()

	started := 0
	for _, r := range results {
		switch r {
		case WarmStarted:
			started++
		case WarmRunning:
		default:
			t.Errorf("result %v; want started or running", r)
		}
	}
	if started != 1 {
		t.Fatalf("%d warms started; want 1 (results %v)", started, results)
	}

	close(release)
	if got := waitForWarmEnd(t, ws, tenantID); got != WarmStarted {
		t.Errorf("after the warm ended: %v; want a new warm to start", got)
	}
	waitForWarmEnd(t, ws, tenantID)
	if n := runs.Load(); n != 1 {
		t.Errorf("the blocking run ran %d times; want 1", n)
	}
}

// After a failed warm the tenant gets no new warm for 60 s, then one starts again.
func TestStartWarmBacksOffAfterFailure(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	ws := &WarmingService{clock: func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}}
	advance := func(d time.Duration) {
		clockMu.Lock()
		defer clockMu.Unlock()
		now = now.Add(d)
	}
	tenantID := "warm-backoff-" + t.Name()

	var runs atomic.Int32
	failing := func() error {
		runs.Add(1)
		return errors.New("database unavailable")
	}
	if got := ws.StartWarm(tenantID, types.RangeCacheStatus{}, failing); got != WarmStarted {
		t.Fatalf("first warm: %v; want started", got)
	}
	if got := waitForWarmEnd(t, ws, tenantID); got != WarmBackingOff {
		t.Fatalf("right after the failure: %v; want backing off", got)
	}

	advance(59 * time.Second)
	if got := ws.StartWarm(tenantID, types.RangeCacheStatus{}, failing); got != WarmBackingOff {
		t.Errorf("59 s after the failure: %v; want backing off", got)
	}
	if n := runs.Load(); n != 1 {
		t.Errorf("run called %d times within the back-off; want 1", n)
	}

	advance(2 * time.Second)
	if got := ws.StartWarm(tenantID, types.RangeCacheStatus{}, func() error { return nil }); got != WarmStarted {
		t.Errorf("61 s after the failure: %v; want started", got)
	}
	if got := waitForWarmEnd(t, ws, tenantID); got != WarmStarted {
		t.Errorf("after a successful warm: %v; want no back-off", got)
	}
}

// A panic in the warm releases the lock (no later request sees "running" for ever)
// and counts as a failure.
func TestStartWarmReleasesLockOnPanic(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	ws := &WarmingService{clock: func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}}
	tenantID := "warm-panic-" + t.Name()

	if got := ws.StartWarm(tenantID, types.RangeCacheStatus{}, func() error { panic("boom") }); got != WarmStarted {
		t.Fatalf("first warm: %v; want started", got)
	}
	if got := waitForWarmEnd(t, ws, tenantID); got != WarmBackingOff {
		t.Fatalf("after the panic: %v; want backing off (the panic is a failure)", got)
	}

	clockMu.Lock()
	now = now.Add(61 * time.Second)
	clockMu.Unlock()
	if got := ws.StartWarm(tenantID, types.RangeCacheStatus{}, func() error { return nil }); got != WarmStarted {
		t.Errorf("after the back-off: %v; want started (the lock was released)", got)
	}
	waitForWarmEnd(t, ws, tenantID)
}

// The recent-hours refresh starts at the oldest missing hour whatever the order of
// the keys (GetRangeCacheStatus appends expired hours in map order).
func TestOldestHourOfUnorderedKeys(t *testing.T) {
	oldest, err := oldestHourOf([]string{"2026-12-04-10", "2026-12-04-12", "2026-12-03-23", "2026-12-04-11"})
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 12, 3, 23, 0, 0, 0, time.UTC); !oldest.Equal(want) {
		t.Errorf("oldest %v; want %v", oldest, want)
	}
	if _, err := oldestHourOf([]string{"2026-12-04-10", "bad"}); err == nil {
		t.Error("a malformed key gave no error")
	}
}
