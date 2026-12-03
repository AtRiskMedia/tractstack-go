package services

import (
	"reflect"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry/tursotest"
)

// The Advanced page's Turso connection test goes through the retrying driver: a test
// query whose first request gets no response succeeds on the second.
func TestConfigServiceTursoConnectionTestRetries(t *testing.T) {
	srv := tursotest.New(t)
	service := NewConfigService(nil, nil)

	srv.Drop(1)
	if err := service.TestTursoConnection(srv.URL, "token"); err != nil {
		t.Fatalf("after one dropped request: %v", err)
	}
	if got, want := srv.Seen(), []string{"SELECT 1", "SELECT 1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("the server saw %q, want %q", got, want)
	}
}
