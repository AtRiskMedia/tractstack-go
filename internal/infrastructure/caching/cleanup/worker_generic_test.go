package cleanup

import (
	"testing"
	"time"
)

// The cleanup pass removes expired entries of the generic cache.
func TestCleanupRemovesExpiredGenericEntries(t *testing.T) {
	w, cm := newCleanupTestWorker(t)
	cm.SetGenericWithTTL(cleanupTestTenant, "search_throttle:1", true, -time.Second)
	cm.SetGenericWithTTL(cleanupTestTenant, "search_throttle:2", true, time.Hour)
	if n := w.cleanupTenant(cleanupTestTenant); n != 1 {
		t.Errorf("%d items cleaned, want the expired entry", n)
	}
	if n := cm.PurgeExpiredGeneric(cleanupTestTenant); n != 0 {
		t.Errorf("the pass left %d expired entries", n)
	}
	if _, ok := cm.GetGeneric(cleanupTestTenant, "search_throttle:2"); !ok {
		t.Error("the pass removed a live entry")
	}
}
