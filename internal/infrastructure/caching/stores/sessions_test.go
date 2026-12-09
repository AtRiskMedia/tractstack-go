package stores

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
)

const sessionsTestTenant = "test-tenant"

func newFingerprintStore(t *testing.T, held map[string][]string) *SessionsStore {
	t.Helper()
	ss := NewSessionsStore(nil)
	ss.InitializeTenant(sessionsTestTenant)
	ss.SetFingerprintState(sessionsTestTenant, &types.FingerprintState{
		FingerprintID: "fp1",
		HeldBeliefs:   held,
		HeldBadges:    map[string]string{},
		LastActivity:  time.Now().UTC(),
	})
	return ss
}

func TestUpdateFingerprintStateCopyOnWrite(t *testing.T) {
	ss := newFingerprintStore(t, map[string][]string{"likes": {"BELIEVES_YES"}})
	old, _ := ss.GetFingerprintState(sessionsTestTenant, "fp1")

	ok := ss.UpdateFingerprintState(sessionsTestTenant, "fp1", func(next *types.FingerprintState) bool {
		next.HeldBeliefs["likes"] = []string{"BELIEVES_NO"}
		next.HeldBeliefs["other"] = []string{"AGREES"}
		return true
	})
	if !ok {
		t.Fatal("UpdateFingerprintState returned false for an existing state")
	}

	if got := old.HeldBeliefs["likes"]; len(got) != 1 || got[0] != "BELIEVES_YES" {
		t.Errorf("old snapshot changed: likes = %v", got)
	}
	if _, found := old.HeldBeliefs["other"]; found || len(old.HeldBeliefs) != 1 {
		t.Errorf("old snapshot gained keys: %v", old.HeldBeliefs)
	}

	cur, _ := ss.GetFingerprintState(sessionsTestTenant, "fp1")
	if cur == old {
		t.Fatal("cached state was not replaced")
	}
	if got := cur.HeldBeliefs["likes"]; len(got) != 1 || got[0] != "BELIEVES_NO" {
		t.Errorf("new state likes = %v, want [BELIEVES_NO]", got)
	}

	// fn returning false stores nothing.
	ss.UpdateFingerprintState(sessionsTestTenant, "fp1", func(next *types.FingerprintState) bool {
		next.HeldBeliefs["ignored"] = []string{"x"}
		return false
	})
	after, _ := ss.GetFingerprintState(sessionsTestTenant, "fp1")
	if after != cur {
		t.Error("state replaced although fn returned false")
	}
	if _, found := after.HeldBeliefs["ignored"]; found {
		t.Error("change kept although fn returned false")
	}
}

func TestUpdateFingerprintStateConcurrentNoLostUpdate(t *testing.T) {
	ss := newFingerprintStore(t, nil)
	const n = 64

	var wg sync.WaitGroup
	wg.Add(2 * n)
	for i := range n {
		go func() {
			defer wg.Done()
			key := fmt.Sprintf("belief%d", i)
			ss.UpdateFingerprintState(sessionsTestTenant, "fp1", func(next *types.FingerprintState) bool {
				next.HeldBeliefs[key] = []string{"BELIEVES_YES"}
				return true
			})
		}()
		go func() {
			defer wg.Done()
			if s, ok := ss.GetFingerprintState(sessionsTestTenant, "fp1"); ok {
				for range s.HeldBeliefs {
				}
			}
		}()
	}
	wg.Wait()

	cur, _ := ss.GetFingerprintState(sessionsTestTenant, "fp1")
	if len(cur.HeldBeliefs) != n {
		t.Fatalf("final map has %d keys, want %d (lost updates)", len(cur.HeldBeliefs), n)
	}
}

func TestUpdateFingerprintStateMissing(t *testing.T) {
	ss := newFingerprintStore(t, nil)
	called := false
	fn := func(next *types.FingerprintState) bool {
		called = true
		return true
	}

	if ss.UpdateFingerprintState(sessionsTestTenant, "absent", fn) {
		t.Error("returned true for a missing fingerprint")
	}
	if ss.UpdateFingerprintState("no-such-tenant", "fp1", fn) {
		t.Error("returned true for a missing tenant")
	}

	// An expired tenant cache reads as empty, as GetFingerprintState treats it.
	cache, _ := ss.GetTenantCache(sessionsTestTenant)
	cache.MetadataMu.Lock()
	cache.LastLoaded = time.Now().UTC().Add(-25 * time.Hour)
	cache.MetadataMu.Unlock()
	if ss.UpdateFingerprintState(sessionsTestTenant, "fp1", fn) {
		t.Error("returned true for an expired tenant cache")
	}
	if called {
		t.Error("fn was called for a missing or expired state")
	}
}
