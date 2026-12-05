package logging

import (
	"log/slog"
	"runtime"
	"testing"
)

// A log line is handed to the broadcaster in the calling goroutine: no goroutine is
// started, and with a one-slot channel the first line is queued and the second dropped.
func TestSSEWriterSubmitsSynchronously(t *testing.T) {
	b := &LogBroadcaster{
		broadcast: make(chan []byte, 1),
		logger:    slog.Default(),
	}
	w := &SSEWriter{broadcaster: b}

	before := runtime.NumGoroutine()
	for range 2 {
		if _, err := w.Write([]byte(`{"time":"t","level":"INFO","channel":"system","msg":"hello"}`)); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(b.broadcast); got != 1 {
		t.Errorf("queued lines = %d, want 1 (queued at once; the second dropped)", got)
	}
	if after := runtime.NumGoroutine(); after != before {
		t.Errorf("goroutines %d -> %d, want no new goroutine", before, after)
	}
}
