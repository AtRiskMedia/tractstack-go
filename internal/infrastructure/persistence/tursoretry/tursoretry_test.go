package tursoretry

import (
	"context"
	"crypto/x509"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	_ "github.com/mattn/go-sqlite3"
	"github.com/tursodatabase/libsql-client-go/libsql"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry/tursotest"
)

var (
	_ httpConn = (*conn)(nil)
	_ httpStmt = (*stmt)(nil)
)

// openDB opens a pool the way production opens Turso: sql.OpenDB over NewConnector.
func openDB(t *testing.T, addr string) *sql.DB {
	t.Helper()
	c, err := NewConnector(addr, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	db := sql.OpenDB(c)
	t.Cleanup(func() { db.Close() })
	return db
}

func selectOne(db interface {
	QueryRow(string, ...any) *sql.Row
}) error {
	var n int
	if err := db.QueryRow("SELECT 1").Scan(&n); err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("got %d, want 1", n)
	}
	return nil
}

func wantSeen(t *testing.T, srv *tursotest.Server, want ...string) {
	t.Helper()
	if got := srv.Seen(); len(got)+len(want) > 0 && !reflect.DeepEqual(got, want) {
		t.Fatalf("the server saw %q, want %q", got, want)
	}
}

// wantGivenUp checks the error database/sql returns once every attempt has failed:
// the original failure, readable as driver.ErrBadConn.
func wantGivenUp(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("got no error, want the transport failure")
	}
	if !errors.Is(err, driver.ErrBadConn) || !errors.Is(err, io.EOF) {
		t.Fatalf("got %v, want an error that is both driver.ErrBadConn and io.EOF", err)
	}
	if !strings.HasSuffix(err.Error(), `/v2/pipeline": EOF`) {
		t.Fatalf("the message lost the original failure: %q", err.Error())
	}
}

// wantUnchanged checks an error that must reach the caller as the libsql driver made it.
func wantUnchanged(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("got no error, want the driver's own")
	}
	if errors.Is(err, driver.ErrBadConn) {
		t.Fatalf("got driver.ErrBadConn (%v), want the original error unchanged", err)
	}
	var wrapped *badConnError
	if errors.As(err, &wrapped) {
		t.Fatalf("the error was wrapped: %v", err)
	}
}

func TestQueryOutsideTransactionIsRetried(t *testing.T) {
	srv := tursotest.New(t)
	db := openDB(t, srv.URL)

	srv.Drop(1)
	if err := selectOne(db); err != nil {
		t.Fatalf("one dropped request: %v", err)
	}
	wantSeen(t, srv, "SELECT 1", "SELECT 1")

	srv.Drop(2)
	if err := selectOne(db); err != nil {
		t.Fatalf("two dropped requests: %v", err)
	}
	wantSeen(t, srv, "SELECT 1", "SELECT 1", "SELECT 1")

	srv.Drop(3)
	wantGivenUp(t, selectOne(db))
	wantSeen(t, srv, "SELECT 1", "SELECT 1", "SELECT 1")
}

func TestBeginIsRetried(t *testing.T) {
	srv := tursotest.New(t)
	db := openDB(t, srv.URL)

	srv.Drop(1)
	tx, err := db.Begin()
	if err != nil {
		t.Fatalf("one dropped request: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	wantSeen(t, srv, "BEGIN IMMEDIATE", "BEGIN IMMEDIATE", "COMMIT")

	srv.Drop(3)
	_, err = db.Begin()
	wantGivenUp(t, err)
	wantSeen(t, srv, "BEGIN IMMEDIATE", "BEGIN IMMEDIATE", "BEGIN IMMEDIATE")
}

func TestExecOutsideTransactionIsNotRetried(t *testing.T) {
	srv := tursotest.New(t)
	db := openDB(t, srv.URL)

	srv.Drop(1)
	_, err := db.Exec("UPDATE t SET a = 1")
	wantUnchanged(t, err)
	if !errors.Is(err, io.EOF) {
		t.Fatalf("got %v, want the EOF", err)
	}
	wantSeen(t, srv, "UPDATE t SET a = 1")
}

func TestStatementsInsideTransactionAreNotRetried(t *testing.T) {
	srv := tursotest.New(t)
	db := openDB(t, srv.URL)

	steps := map[string]func(tx *sql.Tx) error{
		"SELECT 1": func(tx *sql.Tx) error { return selectOne(tx) },
		"UPDATE t SET a = 1": func(tx *sql.Tx) error {
			_, err := tx.Exec("UPDATE t SET a = 1")
			return err
		},
		"SELECT 2": func(tx *sql.Tx) error {
			stmt, err := tx.Prepare("SELECT 2")
			if err != nil {
				return err
			}
			defer stmt.Close()
			var n int
			return stmt.QueryRow().Scan(&n)
		},
		"INSERT INTO t VALUES (1)": func(tx *sql.Tx) error {
			stmt, err := tx.Prepare("INSERT INTO t VALUES (1)")
			if err != nil {
				return err
			}
			defer stmt.Close()
			_, err = stmt.Exec()
			return err
		},
	}
	for statement, run := range steps {
		t.Run(statement, func(t *testing.T) {
			srv.Drop(0)
			tx, err := db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			srv.DropMore(1)
			wantUnchanged(t, run(tx))
			if err := tx.Rollback(); err != nil {
				t.Fatal(err)
			}
			wantSeen(t, srv, "BEGIN IMMEDIATE", statement, "ROLLBACK")
		})
	}
}

func TestRetryResumesAfterTransactionEnds(t *testing.T) {
	srv := tursotest.New(t)
	db := openDB(t, srv.URL)
	// One connection, so the query after the transaction runs on the connection the
	// transaction used.
	db.SetMaxOpenConns(1)

	for name, end := range map[string]func(*sql.Tx) error{"COMMIT": (*sql.Tx).Commit, "ROLLBACK": (*sql.Tx).Rollback} {
		t.Run(name, func(t *testing.T) {
			srv.Drop(0)
			tx, err := db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			if err := end(tx); err != nil {
				t.Fatal(err)
			}
			srv.DropMore(1)
			if err := selectOne(db); err != nil {
				t.Fatalf("query after %s: %v", name, err)
			}
			wantSeen(t, srv, "BEGIN IMMEDIATE", name, "SELECT 1", "SELECT 1")
		})
	}
}

func TestPreparedQueryOutsideTransactionIsRetried(t *testing.T) {
	srv := tursotest.New(t)
	db := openDB(t, srv.URL)
	stmt, err := db.Prepare("SELECT 1")
	if err != nil {
		t.Fatal(err)
	}
	defer stmt.Close()

	srv.Drop(1)
	var n int
	if err := stmt.QueryRow().Scan(&n); err != nil {
		t.Fatal(err)
	}
	wantSeen(t, srv, "SELECT 1", "SELECT 1")

	srv.Drop(1)
	_, err = stmt.Exec()
	wantUnchanged(t, err)
	wantSeen(t, srv, "SELECT 1")
}

func TestErrorStatusIsNotRetried(t *testing.T) {
	srv := tursotest.New(t)
	db := openDB(t, srv.URL)

	srv.Fail(http.StatusInternalServerError)
	wantUnchanged(t, selectOne(db))
	wantSeen(t, srv, "SELECT 1")

	srv.Fail(http.StatusInternalServerError)
	_, err := db.Begin()
	wantUnchanged(t, err)
	wantSeen(t, srv, "BEGIN IMMEDIATE")
}

func TestCancelledContextIsNotRetried(t *testing.T) {
	srv := tursotest.New(t)
	c, err := Driver{}.Open(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err = c.(driver.QueryerContext).QueryContext(ctx, "SELECT 1", nil)
	wantUnchanged(t, err)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	_, err = c.(driver.ConnBeginTx).BeginTx(ctx, driver.TxOptions{})
	wantUnchanged(t, err)
}

// A Turso ping makes no call to Turso: the libsql connection is not a driver.Pinger,
// and neither is the wrapper.
func TestPingSendsNothing(t *testing.T) {
	srv := tursotest.New(t)
	db := openDB(t, srv.URL)
	srv.Drop(1)
	if err := db.Ping(); err != nil {
		t.Fatal(err)
	}
	wantSeen(t, srv)
}

func TestIsTransportFailure(t *testing.T) {
	post := func(cause error) error {
		return fmt.Errorf("failed to execute SQL:\n%w", &url.Error{Op: "Post", URL: "https://db.example/v2/pipeline", Err: cause})
	}
	dial := func(cause error) error {
		return &net.OpError{Op: "dial", Net: "tcp", Err: cause}
	}
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"connection closed before the response", post(io.EOF), true},
		{"response cut short", post(io.ErrUnexpectedEOF), true},
		{"connection reset", post(&net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)}), true},
		{"broken pipe", post(&net.OpError{Op: "write", Net: "tcp", Err: os.NewSyscallError("write", syscall.EPIPE)}), true},
		{"connection refused", post(dial(os.NewSyscallError("connect", syscall.ECONNREFUSED))), true},
		{"name not resolved", post(dial(&net.DNSError{Err: "no such host", Name: "db.example", IsNotFound: true})), true},
		{"response body cut short", io.ErrUnexpectedEOF, true},
		{"bare connection reset", syscall.ECONNRESET, true},
		{"bare broken pipe", syscall.EPIPE, true},
		{"bare timeout errno", syscall.ETIMEDOUT, false},
		{"dial timeout", post(dial(&net.DNSError{Err: "i/o timeout", Name: "db.example", IsTimeout: true})), false},
		{"deadline exceeded", post(context.DeadlineExceeded), false},
		{"cancelled", post(context.Canceled), false},
		{"certificate not trusted", post(x509.UnknownAuthorityError{}), false},
		{"malformed response", post(errors.New("malformed HTTP response")), false},
		{"error status", fmt.Errorf("failed to execute SQL:\n%w", errors.New("error code 500: internal")), false},
		{"SQL error", errors.New("SQLITE_CONSTRAINT: UNIQUE constraint failed"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isTransportFailure(tc.err); got != tc.want {
				t.Fatalf("isTransportFailure(%v) = %v, want %v", tc.err, got, tc.want)
			}
			_, wrapped := retryable(tc.err).(*badConnError)
			if wrapped != tc.want {
				t.Fatalf("retryable wrapped = %v, want %v", wrapped, tc.want)
			}
		})
	}
}

// hranaWebsocketServer is a stand-in for Turso's websocket endpoint that answers
// every statement with one row holding the integer 1.
func hranaWebsocketServer(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"hrana1"}})
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := context.Background()
		for {
			var msg map[string]any
			if err := wsjson.Read(ctx, c, &msg); err != nil {
				return
			}
			if msg["type"] == "hello" {
				if err := wsjson.Write(ctx, c, map[string]any{"type": "hello_ok"}); err != nil {
					return
				}
				continue
			}
			request := msg["request"].(map[string]any)
			response := map[string]any{"type": request["type"]}
			if request["type"] == "execute" {
				response["result"] = map[string]any{
					"cols":               []any{map[string]any{"name": "1"}},
					"rows":               []any{[]any{map[string]any{"type": "integer", "value": "1"}}},
					"affected_row_count": 0,
					"last_insert_rowid":  nil,
				}
			}
			if err := wsjson.Write(ctx, c, map[string]any{"type": "response_ok", "request_id": msg["request_id"], "response": response}); err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}

// The libsql driver returns one of three connections, by URL. Only the HTTP one is
// wrapped; the other two come back as the libsql driver made them and work as before.
func TestConnectionKinds(t *testing.T) {
	srv := tursotest.New(t)

	t.Run("http is wrapped", func(t *testing.T) {
		for _, dsn := range []string{srv.URL, srv.URL + "?authToken=secret", "libsql://db.example?authToken=secret", "https://db.example"} {
			c, err := Driver{}.Open(dsn)
			if err != nil {
				t.Fatal(err)
			}
			wrapped, ok := c.(*conn)
			if !ok {
				t.Fatalf("%s: got %T, want the wrapper", dsn, c)
			}
			st, err := wrapped.Prepare("SELECT 1")
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := st.(*stmt); !ok {
				t.Fatalf("%s: statement is %T, want the wrapper", dsn, st)
			}
		}
	})

	// The wrapper implements what the libsql HTTP connection implements, no more.
	t.Run("http keeps its interface set", func(t *testing.T) {
		inner, err := libsql.Driver{}.Open(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		wrapped, err := Driver{}.Open(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		for name, has := range map[string]func(driver.Conn) bool{
			"ConnPrepareContext": func(c driver.Conn) bool { _, ok := c.(driver.ConnPrepareContext); return ok },
			"ConnBeginTx":        func(c driver.Conn) bool { _, ok := c.(driver.ConnBeginTx); return ok },
			"ExecerContext":      func(c driver.Conn) bool { _, ok := c.(driver.ExecerContext); return ok },
			"QueryerContext":     func(c driver.Conn) bool { _, ok := c.(driver.QueryerContext); return ok },
			"SessionResetter":    func(c driver.Conn) bool { _, ok := c.(driver.SessionResetter); return ok },
			"Pinger":             func(c driver.Conn) bool { _, ok := c.(driver.Pinger); return ok },
			"Validator":          func(c driver.Conn) bool { _, ok := c.(driver.Validator); return ok },
			"NamedValueChecker":  func(c driver.Conn) bool { _, ok := c.(driver.NamedValueChecker); return ok },
			"Execer":             func(c driver.Conn) bool { _, ok := c.(driver.Execer); return ok },
			"Queryer":            func(c driver.Conn) bool { _, ok := c.(driver.Queryer); return ok },
		} {
			if has(inner) != has(wrapped) {
				t.Errorf("driver.%s: libsql connection %v, wrapper %v", name, has(inner), has(wrapped))
			}
		}
	})

	others := map[string]string{
		"websocket": hranaWebsocketServer(t),
		"file":      "file:" + filepath.Join(t.TempDir(), "site.db"),
	}
	for kind, dsn := range others {
		t.Run(kind+" is left as the libsql driver made it", func(t *testing.T) {
			inner, err := libsql.Driver{}.Open(dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer inner.Close()
			got, err := Driver{}.Open(dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer got.Close()
			if reflect.TypeOf(got) != reflect.TypeOf(inner) {
				t.Fatalf("got %T, want the libsql driver's own %T", got, inner)
			}
			if err := selectOne(openDB(t, dsn)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// The connector hands database/sql the same connections Open does: the HTTP one wrapped
// with the same interface set, websocket and file ones as libsql made them. Its driver
// is this package's.
func TestConnectorConnectionKinds(t *testing.T) {
	srv := tursotest.New(t)
	ctx := context.Background()

	connect := func(t *testing.T, addr string) driver.Conn {
		t.Helper()
		c, err := NewConnector(addr, "secret")
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := c.Driver().(Driver); !ok {
			t.Fatalf("connector driver is %T, want tursoretry.Driver", c.Driver())
		}
		got, err := c.Connect(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { got.Close() })
		return got
	}

	t.Run("http is wrapped with the DSN path's interface set", func(t *testing.T) {
		for _, addr := range []string{srv.URL, "libsql://db.example", "https://db.example"} {
			got := connect(t, addr)
			wrapped, ok := got.(*conn)
			if !ok {
				t.Fatalf("%s: got %T, want the wrapper", addr, got)
			}
			st, err := wrapped.Prepare("SELECT 1")
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := st.(*stmt); !ok {
				t.Fatalf("%s: statement is %T, want the wrapper", addr, st)
			}
		}
		viaOpen, err := Driver{}.Open(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		viaConnector := connect(t, srv.URL)
		if reflect.TypeOf(viaOpen) != reflect.TypeOf(viaConnector) {
			t.Fatalf("connector gave %T, Open gave %T", viaConnector, viaOpen)
		}
	})

	others := map[string]string{
		"websocket": hranaWebsocketServer(t),
		"file":      "file:" + filepath.Join(t.TempDir(), "site.db"),
	}
	for kind, addr := range others {
		t.Run(kind+" is left as the libsql driver made it", func(t *testing.T) {
			inner, err := libsql.Driver{}.Open(addr)
			if err != nil {
				t.Fatal(err)
			}
			defer inner.Close()
			if got := connect(t, addr); reflect.TypeOf(got) != reflect.TypeOf(inner) {
				t.Fatalf("got %T, want the libsql driver's own %T", got, inner)
			}
		})
	}

	t.Run("an empty token is refused", func(t *testing.T) {
		if _, err := NewConnector(srv.URL, ""); err == nil {
			t.Fatal("NewConnector accepted an empty token")
		}
	})
}
