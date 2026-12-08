package manager

import (
	"testing"
	"time"
)

// The purge removes a tenant's expired entries and nothing else.
func TestPurgeExpiredGeneric(t *testing.T) {
	m := NewManager(nil)
	if n := m.PurgeExpiredGeneric("a"); n != 0 {
		t.Errorf("an empty cache: %d removed", n)
	}
	m.SetGenericWithTTL("a", "old", 1, -time.Second)
	m.SetGenericWithTTL("a", "older", 1, -time.Hour)
	m.SetGenericWithTTL("a", "live", 1, time.Hour)
	m.SetGenericWithTTL("ab", "old", 1, -time.Second)
	if n := m.PurgeExpiredGeneric("a"); n != 2 || len(m.genericStore) != 2 {
		t.Errorf("%d removed, %d left; want 2 and 2", n, len(m.genericStore))
	}
	if _, ok := m.GetGeneric("a", "live"); !ok {
		t.Error("the live entry is gone")
	}
	m.DeleteGeneric("a", "live")
	if _, ok := m.genericStore["a:live"]; ok {
		t.Error("the deleted entry is still held")
	}
}
