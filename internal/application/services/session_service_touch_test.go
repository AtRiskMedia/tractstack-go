package services

import (
	"sync"
	"testing"
)

// updateCacheStates used to write LastActivity into the cached fingerprint
// state in place, racing every reader (A03-5).
func TestUpdateCacheStatesConcurrentWithReaders(t *testing.T) {
	bt := setupBeliefTest(t)
	svc := NewSessionService(bt.broadcast, bt.logger)
	const rounds = 500 // each writer and each reader

	var wg sync.WaitGroup
	wg.Add(8)
	for range 4 {
		go func() {
			defer wg.Done()
			for range rounds {
				svc.updateCacheStates(bt.tenantCtx, beliefTestSession, beliefTestFP, "visit1", nil)
			}
		}()
		go func() {
			defer wg.Done()
			for range rounds {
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
