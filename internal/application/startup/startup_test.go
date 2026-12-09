package startup

import (
	"sync"
	"testing"
	"time"
)

func TestWaitTimeoutReturnsTrueWhenDone(t *testing.T) {
	var wg sync.WaitGroup
	wg.Go(func() { time.Sleep(10 * time.Millisecond) })
	start := time.Now()
	if !waitTimeout(&wg, 5*time.Second) {
		t.Fatal("waitTimeout = false for a group that finished")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("waited %s for a group that finished in 10ms", elapsed)
	}
}

func TestWaitTimeoutReturnsFalseOnHang(t *testing.T) {
	var wg sync.WaitGroup
	release := make(chan struct{})
	wg.Go(func() { <-release })
	defer close(release)

	start := time.Now()
	if waitTimeout(&wg, 50*time.Millisecond) {
		t.Fatal("waitTimeout = true for a group that never finished")
	}
	if elapsed := time.Since(start); elapsed < 50*time.Millisecond || elapsed > 2*time.Second {
		t.Errorf("waited %s, want about the 50ms bound", elapsed)
	}
}
