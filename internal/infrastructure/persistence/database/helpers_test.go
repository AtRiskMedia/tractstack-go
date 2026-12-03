package database

import (
	"log/slog"
	"reflect"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry/tursotest"
)

// Both connection tests go through the retrying driver: a test query whose first
// request gets no response succeeds on the second.
func TestTursoConnectionTestsRetry(t *testing.T) {
	logger, err := logging.NewChanneledLogger(&logging.LoggerConfig{
		OutputToFile:    false,
		OutputToConsole: false,
		DefaultLevel:    slog.LevelError,
		ChannelLevels:   make(map[logging.Channel]slog.Level),
		TimestampFormat: time.RFC3339,
	})
	if err != nil {
		t.Fatal(err)
	}
	tests := map[string]func(url, token string) error{
		"TestTursoConnection": TestTursoConnection,
		"TestTursoConnectionWithLogger": func(url, token string) error {
			return TestTursoConnectionWithLogger(url, token, logger)
		},
	}
	for name, run := range tests {
		t.Run(name, func(t *testing.T) {
			srv := tursotest.New(t)
			srv.Drop(1)
			if err := run(srv.URL, "token"); err != nil {
				t.Fatalf("after one dropped request: %v", err)
			}
			if got, want := srv.Seen(), []string{"SELECT 1", "SELECT 1"}; !reflect.DeepEqual(got, want) {
				t.Fatalf("the server saw %q, want %q", got, want)
			}
		})
	}
}
