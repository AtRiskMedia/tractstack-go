package tenant

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"log/slog"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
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
	allowLocalTursoURL(t)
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

// A stored URL with a query string is refused before anything is opened: nothing is
// pooled and no SQLite file is created in its place.
func TestNewDatabaseRefusesStoredURLWithQuery(t *testing.T) {
	sqlitePath := filepath.Join(t.TempDir(), "db", "tractstack.db")
	cfg := &Config{TenantID: "turso-query-test", TursoEnabled: true, TursoDatabase: "libsql://db.turso.io?unknown=1", TursoToken: "token", SQLitePath: sqlitePath}
	t.Cleanup(func() { dropFromPool(t, cfg) })

	_, err := NewDatabase(cfg, quietLogger(t))
	if !errors.Is(err, ErrTursoURL) || !strings.Contains(err.Error(), "turso-query-test") {
		t.Fatalf("got %v, want the URL refusal naming the tenant", err)
	}
	if strings.Contains(err.Error(), "unknown=1") || strings.Contains(err.Error(), "token") {
		t.Fatalf("the refusal carries the URL or token: %v", err)
	}
	poolMutex.RLock()
	_, pooled := connectionPools[getPoolKey(cfg)]
	poolMutex.RUnlock()
	if pooled {
		t.Fatal("a refused URL was pooled")
	}
	assertNoFile(t, sqlitePath)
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

// pingFailsOnce is a driver whose connections fail their first ping.
type pingFailsOnce struct {
	mu     sync.Mutex
	failed bool
}

var errPingFailed = errors.New("ping failed")

func (d *pingFailsOnce) Open(string) (driver.Conn, error) { return &pingConn{d: d}, nil }

type pingConn struct {
	idleConn
	d *pingFailsOnce
}

func (c *pingConn) Ping(context.Context) error {
	c.d.mu.Lock()
	defer c.d.mu.Unlock()
	if !c.d.failed {
		c.d.failed = true
		return errPingFailed
	}
	return nil
}

var registerPingFailsOnce sync.Once

// A failed ping on a pooled connection keeps the pool: it is returned, stays in the
// pool map, and is not closed (A06-3).
func TestNewDatabaseReuseKeepsPoolOnPingFailure(t *testing.T) {
	registerPingFailsOnce.Do(func() { sql.Register("tenant-pingfailsonce", &pingFailsOnce{}) })
	pooled, err := sql.Open("tenant-pingfailsonce", "")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Config{TenantID: "ping-reuse-test", SQLitePath: filepath.Join(t.TempDir(), "tractstack.db")}
	poolMutex.Lock()
	connectionPools[getPoolKey(cfg)] = pooled
	poolMutex.Unlock()
	t.Cleanup(func() { dropFromPool(t, cfg) })

	db, err := NewDatabase(cfg, quietLogger(t))
	if err != nil {
		t.Fatalf("a failed ping on a pooled connection returned %v", err)
	}
	if db.Conn != pooled {
		t.Fatal("the pooled connection was replaced")
	}
	poolMutex.RLock()
	inMap := connectionPools[getPoolKey(cfg)]
	poolMutex.RUnlock()
	if inMap != pooled {
		t.Fatal("the pooled connection left the pool map")
	}
	if err := pooled.Ping(); err != nil {
		t.Fatalf("the pooled connection was closed: %v", err)
	}
}

// Concurrent first-time creators for one key end with one pool, which every caller gets.
func TestNewDatabaseConcurrentCreateSinglePool(t *testing.T) {
	cfg := &Config{TenantID: "concurrent-create-test", SQLitePath: filepath.Join(t.TempDir(), "tractstack.db")}
	t.Cleanup(func() { dropFromPool(t, cfg) })
	logger := quietLogger(t)

	conns := make([]*sql.DB, 16)
	var wg sync.WaitGroup
	for i := range conns {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			db, err := NewDatabase(cfg, logger)
			if err != nil {
				t.Error(err)
				return
			}
			conns[i] = db.Conn
		}(i)
	}
	wg.Wait()

	poolMutex.RLock()
	inMap := connectionPools[getPoolKey(cfg)]
	poolMutex.RUnlock()
	for i, conn := range conns {
		if conn != inMap {
			t.Fatalf("caller %d got a connection that is not the pooled one", i)
		}
	}
	if err := inMap.Ping(); err != nil {
		t.Fatalf("the pooled connection does not work: %v", err)
	}
}

// newSQLiteTenant opens a tenant's local database through NewDatabase.
func newSQLiteTenant(t *testing.T, tenantID string) *sql.DB {
	t.Helper()
	cfg := &Config{TenantID: tenantID, SQLitePath: filepath.Join(t.TempDir(), "db", "tractstack.db")}
	t.Cleanup(func() { dropFromPool(t, cfg) })
	db, err := NewDatabase(cfg, quietLogger(t))
	if err != nil {
		t.Fatal(err)
	}
	if db.UseTurso {
		t.Fatal("UseTurso is true for a local tenant")
	}
	return db.Conn
}

// Every pooled connection of a local database has foreign keys on, write-ahead logging
// and the 5 s busy timeout.
func TestSQLiteDSNSetsPragmasOnEveryConnection(t *testing.T) {
	db := newSQLiteTenant(t, "sqlite-pragmas-test")
	ctx := context.Background()

	first, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()

	for name, conn := range map[string]*sql.Conn{"first": first, "second": second} {
		var foreignKeys, busyTimeout int
		var journalMode string
		if err := conn.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&foreignKeys); err != nil {
			t.Fatal(err)
		}
		if err := conn.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&journalMode); err != nil {
			t.Fatal(err)
		}
		if err := conn.QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&busyTimeout); err != nil {
			t.Fatal(err)
		}
		if foreignKeys != 1 || journalMode != "wal" || busyTimeout != 5000 {
			t.Errorf("%s connection: foreign_keys=%d journal_mode=%s busy_timeout=%d; want 1, wal, 5000", name, foreignKeys, journalMode, busyTimeout)
		}
	}
}

// Transactions that read and then write do not fail when they run at once: each takes
// the write lock at BEGIN and the others wait for it.
func TestConcurrentReadThenWriteTransactions(t *testing.T) {
	db := newSQLiteTenant(t, "sqlite-concurrent-tx-test")
	if _, err := db.Exec(`CREATE TABLE counter (id INTEGER PRIMARY KEY, n INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO counter (id, n) VALUES (1, 0)`); err != nil {
		t.Fatal(err)
	}

	const workers, rounds = 8, 20
	errs := make(chan error, workers*rounds)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range rounds {
				errs <- func() error {
					tx, err := db.Begin()
					if err != nil {
						return err
					}
					defer tx.Rollback()
					var n int
					if err := tx.QueryRow(`SELECT n FROM counter WHERE id = 1`).Scan(&n); err != nil {
						return err
					}
					if _, err := tx.Exec(`UPDATE counter SET n = ? WHERE id = 1`, n+1); err != nil {
						return err
					}
					return tx.Commit()
				}()
			}
		}()
	}
	wg.Wait()
	close(errs)

	failed := 0
	for err := range errs {
		if err != nil {
			failed++
			t.Log(err)
		}
	}
	var n int
	if err := db.QueryRow(`SELECT n FROM counter WHERE id = 1`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if failed != 0 || n != workers*rounds {
		t.Fatalf("%d of %d transactions failed, counter = %d; want 0 and %d", failed, workers*rounds, n, workers*rounds)
	}
}

// A read that is still open does not hold up a write on another connection.
func TestWALOpenReadDoesNotBlockCommit(t *testing.T) {
	db := newSQLiteTenant(t, "sqlite-wal-reader-test")
	if _, err := db.Exec(`CREATE TABLE item (id INTEGER PRIMARY KEY, n INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	for i := range 100 {
		if _, err := db.Exec(`INSERT INTO item (n) VALUES (?)`, i); err != nil {
			t.Fatal(err)
		}
	}

	rows, err := db.Query(`SELECT n FROM item`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatal("no rows to hold open")
	}

	start := time.Now()
	if _, err := db.Exec(`INSERT INTO item (n) VALUES (-1)`); err != nil {
		t.Fatalf("insert while a read is open: %v", err)
	}
	if waited := time.Since(start); waited > time.Second {
		t.Fatalf("insert waited %s behind an open read", waited)
	}
}
