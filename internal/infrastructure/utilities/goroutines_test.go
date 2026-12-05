package utilities

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

// lockedBuffer is a log sink that goroutines may write to while the test reads it.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func newTestLogger() (*slog.Logger, *lockedBuffer) {
	sink := &lockedBuffer{}
	return slog.New(slog.NewTextHandler(sink, nil)), sink
}

func TestGoRecoversPanic(t *testing.T) {
	logger, sink := newTestLogger()
	done := make(chan struct{})

	Go("test goroutine", logger, func() {
		defer close(done)
		panic("boom")
	})

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("goroutine did not run")
	}

	// The log line is written after fn's own defers; wait for it.
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(sink.String(), "panic recovered") {
		if time.Now().After(deadline) {
			t.Fatalf("no recovery logged; log: %q", sink.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	out := sink.String()
	for _, want := range []string{"level=ERROR", "goroutine=\"test goroutine\"", "panic=boom", "goroutines_test.go"} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q: %q", want, out)
		}
	}
}

func TestRecoverCallsOnPanic(t *testing.T) {
	logger, sink := newTestLogger()
	var got any

	func() {
		defer Recover("direct", logger, func(v any) { got = v })
		panic("value")
	}()

	if got != "value" {
		t.Fatalf("onPanic got %v, want %q", got, "value")
	}
	if !strings.Contains(sink.String(), "panic recovered") {
		t.Fatalf("no recovery logged: %q", sink.String())
	}

	// Without a panic, nothing is logged and onPanic is not called.
	called := false
	func() {
		defer Recover("quiet", logger, func(any) { called = true })
	}()
	if called {
		t.Fatal("onPanic called without a panic")
	}
	if strings.Count(sink.String(), "panic recovered") != 1 {
		t.Fatalf("unexpected extra log: %q", sink.String())
	}
}

func TestRecoverPerIterationKeepsLoop(t *testing.T) {
	logger, sink := newTestLogger()
	var ran []int

	for i := 1; i <= 3; i++ {
		func() {
			defer Recover("iteration", logger, nil)
			ran = append(ran, i)
			if i == 2 {
				panic("second iteration")
			}
		}()
	}

	if len(ran) != 3 {
		t.Fatalf("iterations run = %v, want all three", ran)
	}
	if strings.Count(sink.String(), "panic recovered") != 1 {
		t.Fatalf("want one recovery logged: %q", sink.String())
	}
}
