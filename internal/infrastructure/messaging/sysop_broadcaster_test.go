package messaging

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
)

const broadcasterTestTenant = "test-tenant"

func seedSessions(cm *manager.Manager, n int) {
	for i := range n {
		fp := fmt.Sprintf("fp%d", i)
		cm.SetFingerprintState(broadcasterTestTenant, &types.FingerprintState{
			FingerprintID: fp,
			HeldBeliefs:   map[string][]string{"likes": {"BELIEVES_YES"}},
			LastActivity:  time.Now().UTC(),
		})
		cm.SetSession(broadcasterTestTenant, &types.SessionData{
			SessionID:     fmt.Sprintf("s%d", i),
			FingerprintID: fp,
			LastActivity:  time.Now().UTC(),
		})
	}
}

// The snapshot used to take SessionsMu then FingerprintsMu, the reverse of
// InvalidateUserStateCache, so the two could deadlock.
func TestSessionSnapshotDuringInvalidateCompletes(t *testing.T) {
	cm := manager.NewManager(nil)
	cm.InitializeTenant(broadcasterTestTenant)
	b := NewSysOpBroadcaster(cm, nil)

	done := make(chan struct{})
	go func() {
		defer close(done)
		deadline := time.Now().Add(time.Second)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			for time.Now().Before(deadline) {
				b.getSessionStatesForTenant(broadcasterTestTenant)
			}
		}()
		go func() {
			defer wg.Done()
			for time.Now().Before(deadline) {
				seedSessions(cm, 20)
				cm.InvalidateUserStateCache(broadcasterTestTenant)
			}
		}()
		wg.Wait()
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("snapshot and invalidation deadlocked")
	}

	seedSessions(cm, 3)
	states := b.getSessionStatesForTenant(broadcasterTestTenant)
	if len(states) != 3 {
		t.Fatalf("snapshot has %d sessions, want 3", len(states))
	}
	for _, s := range states {
		if !s.HasBeliefs {
			t.Error("session with beliefs reported HasBeliefs=false")
		}
	}
}
