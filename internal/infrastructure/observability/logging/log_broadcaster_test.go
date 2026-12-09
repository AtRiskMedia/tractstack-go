package logging

import (
	"encoding/json"
	"log/slog"
	"testing"
)

// newFilterTestBroadcaster is a broadcaster with one client and no run loop, so
// distribute can be called directly.
func newFilterTestBroadcaster(filters AppliedFilters) (*LogBroadcaster, *Client) {
	b := &LogBroadcaster{clients: make(map[*Client]bool), logger: slog.Default()}
	client := b.NewClient(filters)
	b.clients[client] = true
	return b, client
}

func distributeEntry(t *testing.T, b *LogBroadcaster, entry LogEntry) {
	t.Helper()
	message, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	b.distribute(message)
}

// delivered reports whether the client received a line, and takes it.
func delivered(client *Client) bool {
	select {
	case <-client.Channel:
		return true
	default:
		return false
	}
}

func TestDistributeLevelFilterNumeric(t *testing.T) {
	cases := []struct {
		filter slog.Level
		level  string
		want   bool
	}{
		{slog.LevelInfo, "DEBUG", false},
		{slog.LevelInfo, "INFO", true},
		{slog.LevelInfo, "WARN", true},
		{slog.LevelInfo, "ERROR", true},
		{slog.LevelInfo, "ERROR+2", true},
		{slog.LevelInfo, "not-a-level", true},
		{slog.LevelWarn, "INFO", false},
		{slog.LevelWarn, "ERROR", true},
		{slog.LevelError, "INFO", false},
		{slog.LevelError, "WARN", false},
		{slog.LevelError, "ERROR", true},
		{slog.LevelDebug, "DEBUG", true},
	}
	for _, tc := range cases {
		b, client := newFilterTestBroadcaster(AppliedFilters{Channel: "all", Level: tc.filter})
		distributeEntry(t, b, LogEntry{Level: tc.level, Channel: "system", Message: "m"})
		if got := delivered(client); got != tc.want {
			t.Errorf("filter %s, line %s: delivered %t; want %t", tc.filter, tc.level, got, tc.want)
		}
	}
}

func TestDistributeTenantFilter(t *testing.T) {
	lines := []LogEntry{
		{Level: "INFO", Channel: "system", Message: "t1", TenantID: "t1"},
		{Level: "INFO", Channel: "system", Message: "t2", TenantID: "t2"},
		{Level: "INFO", Channel: "system", Message: "none"},
	}

	b, client := newFilterTestBroadcaster(AppliedFilters{Channel: "all", Level: slog.LevelInfo, TenantID: "t1"})
	for _, line := range lines {
		distributeEntry(t, b, line)
		if got, want := delivered(client), line.TenantID == "t1"; got != want {
			t.Errorf("filter t1, line of %q: delivered %t; want %t", line.TenantID, got, want)
		}
	}

	b, client = newFilterTestBroadcaster(AppliedFilters{Channel: "all", Level: slog.LevelInfo})
	for _, line := range lines {
		distributeEntry(t, b, line)
		if !delivered(client) {
			t.Errorf("no tenant filter, line of %q: not delivered", line.TenantID)
		}
	}
}
