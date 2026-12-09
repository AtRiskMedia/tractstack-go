package services

import (
	"sync"
	"testing"
	"time"
)

// updateCacheStates used to write LastActivity into the cached fingerprint
// state in place, racing every reader (A03-5).
func TestUpdateCacheStatesConcurrentWithReaders(t *testing.T) {
	bt := setupBeliefTest(t)
	svc := NewSessionService(bt.broadcast, bt.logger)
	deadline := time.Now().Add(time.Second)

	var wg sync.WaitGroup
	wg.Add(8)
	for range 4 {
		go func() {
			defer wg.Done()
			for time.Now().Before(deadline) {
				svc.updateCacheStates(bt.tenantCtx, beliefTestSession, beliefTestFP, "visit1", nil)
			}
		}()
		go func() {
			defer wg.Done()
			for time.Now().Before(deadline) {
				if fp, ok := bt.cm.GetFingerprintState(beliefTestTenant, beliefTestFP); ok {
					_ = fp.LastActivity.IsZero()
					for range fp.HeldBeliefs {
					}
				}
			}
		}()
	}
	wg.Wait()

	if _, ok := bt.cm.GetFingerprintState(beliefTestTenant, beliefTestFP); !ok {
		t.Fatal("fingerprint state lost")
	}
}
