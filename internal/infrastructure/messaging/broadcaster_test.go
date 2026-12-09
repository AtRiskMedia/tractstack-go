package messaging

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
)

// GetSSE's teardown removes a client before closing its channel, so a broadcast that
// follows reaches every other client of the session without hitting a closed channel
// (which the recover in BroadcastToSpecificSession used to hide, at Error).
func TestBroadcastAfterRemoveReachesOtherClients(t *testing.T) {
	logDir := t.TempDir()
	loggerConfig := logging.DefaultLoggerConfig()
	loggerConfig.OutputToConsole = false
	loggerConfig.OutputToFile = true
	loggerConfig.LogDirectory = logDir
	logger, err := logging.NewChanneledLogger(loggerConfig)
	if err != nil {
		t.Fatal(err)
	}
	b := NewSSEBroadcaster(logger)

	leaving := b.AddClientWithSession("t1", "s1")
	staying := b.AddClientWithSession("t1", "s1")

	// The order GetSSE uses: remove, then close.
	b.RemoveClientWithSession(leaving, "t1", "s1")
	close(leaving)

	b.BroadcastToSpecificSession("t1", "s1", "sf-1", []string{"pane-1"}, nil, nil)

	select {
	case msg := <-staying:
		if !strings.Contains(msg, "panes_updated") || !strings.Contains(msg, "pane-1") {
			t.Errorf("message = %q", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the remaining client got no update")
	}
	if got := b.GetSessionConnectionCount("t1", "s1"); got != 1 {
		t.Errorf("session clients = %d, want 1", got)
	}

	data, _ := os.ReadFile(filepath.Join(logDir, "sse.log"))
	if strings.Contains(string(data), "Panic recovered") || strings.Contains(string(data), "ERROR") {
		t.Errorf("sse.log has an error: %s", data)
	}
}
