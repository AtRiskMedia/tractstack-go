package tenant

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry/tursotest"
)

func quietLogger(t *testing.T) *logging.ChanneledLogger {
	t.Helper()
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
	return logger
}

func dropFromPool(t *testing.T, cfg *Config) {
	t.Helper()
	poolMutex.Lock()
	defer poolMutex.Unlock()
	if conn, ok := connectionPools[getPoolKey(cfg)]; ok {
		conn.Close()
		delete(connectionPools, getPoolKey(cfg))
	}
}

// A Turso tenant's connection goes through the retrying driver: a query whose first
// request gets no response succeeds on the second.
func TestNewDatabaseRetriesTursoQuery(t *testing.T) {
	srv := tursotest.New(t)
	cfg := &Config{TenantID: "turso-retry-test", TursoEnabled: true, TursoDatabase: srv.URL, TursoToken: "token"}
	t.Cleanup(func() { dropFromPool(t, cfg) })

	db, err := NewDatabase(cfg, quietLogger(t))
	if err != nil {
		t.Fatal(err)
	}
	if !db.UseTurso {
		t.Fatal("UseTurso is false for a Turso tenant")
	}

	srv.Drop(1)
	var n int
	if err := db.Conn.QueryRow("SELECT 1").Scan(&n); err != nil {
		t.Fatalf("query after one dropped request: %v", err)
	}
	if got, want := srv.Seen(), []string{"SELECT 1", "SELECT 1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("the server saw %q, want %q", got, want)
	}
}

func TestNewDatabaseReportsTursoPingFailure(t *testing.T) {
	cfg := &Config{TenantID: "turso-ping-test", TursoEnabled: true, TursoDatabase: "libsql://db.example?unknown=1", TursoToken: "token"}
	t.Cleanup(func() { dropFromPool(t, cfg) })

	_, err := NewDatabase(cfg, quietLogger(t))
	if err == nil || !strings.Contains(err.Error(), "turso ping failed for tenant turso-ping-test") {
		t.Fatalf("got %v, want the ping failure", err)
	}
	poolMutex.RLock()
	_, pooled := connectionPools[getPoolKey(cfg)]
	poolMutex.RUnlock()
	if pooled {
		t.Fatal("a connection that failed its ping was pooled")
	}
}

// failingOpens is a connector whose first failures connections fail.
type failingOpens struct {
	failures int
	opens    int
}

var errOpenFailed = errors.New("open failed")

func (d *failingOpens) Connect(context.Context) (driver.Conn, error) {
	d.opens++
	if d.opens <= d.failures {
		return nil, errOpenFailed
	}
	return idleConn{}, nil
}

func (d *failingOpens) Driver() driver.Driver { return nil }

type idleConn struct{}

func (idleConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not used") }
func (idleConn) Close() error                        { return nil }
func (idleConn) Begin() (driver.Tx, error)           { return nil, errors.New("not used") }

func TestPingNewTursoConnection(t *testing.T) {
	logger := quietLogger(t)
	cases := []struct {
		name      string
		failures  int
		wantErr   bool
		wantOpens int
	}{
		{"first ping succeeds", 0, false, 1},
		{"second ping succeeds", 1, false, 2},
		{"both pings fail", 2, true, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			drv := &failingOpens{failures: tc.failures}
			conn := sql.OpenDB(drv)
			defer conn.Close()

			err := pingNewTursoConnection(context.Background(), conn, "default", logger)
			if tc.wantErr != (err != nil) {
				t.Fatalf("got error %v, want an error: %v", err, tc.wantErr)
			}
			if tc.wantErr && !errors.Is(err, errOpenFailed) {
				t.Fatalf("got %v, want the ping's own error", err)
			}
			if drv.opens != tc.wantOpens {
				t.Fatalf("the driver was opened %d times, want %d", drv.opens, tc.wantOpens)
			}
		})
	}
}
