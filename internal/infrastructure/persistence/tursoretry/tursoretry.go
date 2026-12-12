// Package tursoretry wraps the libsql driver's connections, so that a Turso statement
// which got no response is retried by database/sql where a retry cannot repeat a write,
// and so that a transaction's end has a time limit, as its statements do.
// Every Turso pool is opened with sql.OpenDB over NewConnector.
package tursoretry

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"reflect"
	"time"

	"github.com/tursodatabase/libsql-client-go/libsql"
)

// Driver opens connections with the libsql driver and wraps the ones that reach
// Turso over HTTP. It is the driver NewConnector's connector reports.
type Driver struct{}

// httpConn is every database/sql/driver interface the libsql HTTP connection
// implements. The file connection implements them all too since go-sqlite3 1.14.54,
// so a connection is told apart by its type (httpConnType), not by this set.
type httpConn interface {
	driver.Conn
	driver.ConnPrepareContext
	driver.ConnBeginTx
	driver.ExecerContext
	driver.QueryerContext
	driver.SessionResetter
}

// httpStmt is every database/sql/driver interface the libsql HTTP statement implements.
type httpStmt interface {
	driver.Stmt
	driver.StmtExecContext
	driver.StmtQueryContext
}

// Open opens the connection with the libsql driver. A websocket or file connection is
// returned as the libsql driver made it.
func (Driver) Open(dsn string) (driver.Conn, error) {
	inner, err := libsql.Driver{}.Open(dsn)
	if err != nil {
		return nil, err
	}
	return wrap(inner), nil
}

// NewConnector builds a libsql connector for url with the token passed as an option,
// never in the URL, and wraps each connection it makes as Open does. Open the pool with
// sql.OpenDB. An empty token is refused by libsql.
func NewConnector(url, token string) (driver.Connector, error) {
	inner, err := libsql.NewConnector(url, libsql.WithAuthToken(token))
	if err != nil {
		return nil, err
	}
	return connector{inner: inner}, nil
}

type connector struct {
	inner driver.Connector
}

func (c connector) Connect(ctx context.Context) (driver.Conn, error) {
	inner, err := c.inner.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return wrap(inner), nil
}

func (connector) Driver() driver.Driver { return Driver{} }

// httpConnType is the type of the libsql driver's HTTP connection, which its package
// keeps internal. The driver builds an HTTP connection without contacting the server,
// and closing one that has sent nothing sends nothing, so the type is read from a
// connection made here.
var httpConnType = func() reflect.Type {
	c, err := libsql.Driver{}.Open("https://localhost")
	if err != nil {
		panic("tursoretry: the libsql driver refused an https URL: " + err.Error())
	}
	defer c.Close()
	if _, ok := c.(httpConn); !ok {
		panic(fmt.Sprintf("tursoretry: the libsql HTTP connection %T lacks an interface tursoretry wraps", c))
	}
	return reflect.TypeOf(c)
}()

// wrap wraps a libsql HTTP connection; a websocket or file connection is returned as
// the libsql driver made it.
func wrap(inner driver.Conn) driver.Conn {
	if reflect.TypeOf(inner) == httpConnType {
		return &conn{httpConn: inner.(httpConn)}
	}
	return inner
}

// conn is a libsql HTTP connection. It reports a transport failure as
// driver.ErrBadConn from BeginTx and from a query outside a transaction; every other
// call returns what the libsql connection returned. database/sql uses a connection
// from one goroutine at a time, so inTx needs no lock.
type conn struct {
	httpConn
	inTx bool
}

func (c *conn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

// BeginTx takes the write lock at once, as SQLiteDSN does. The libsql driver's plain BEGIN
// takes it at the first write, which fails when another transaction committed since the
// first read.
func (c *conn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if opts.ReadOnly || opts.Isolation != driver.IsolationLevel(sql.LevelDefault) {
		return nil, errors.New("a Turso transaction takes no options")
	}
	if _, err := c.httpConn.ExecContext(ctx, "BEGIN IMMEDIATE", nil); err != nil {
		return nil, retryable(err)
	}
	c.inTx = true
	return &tx{conn: c, ctx: ctx}, nil
}

func (c *conn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.httpConn.QueryContext(ctx, query, args)
	if err != nil && !c.inTx {
		return nil, retryable(err)
	}
	return rows, err
}

func (c *conn) Prepare(query string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), query)
}

func (c *conn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	inner, err := c.httpConn.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	return &stmt{httpStmt: inner.(httpStmt), conn: c}, nil
}

type stmt struct {
	httpStmt
	conn *conn
}

func (s *stmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := s.httpStmt.QueryContext(ctx, args)
	if err != nil && !s.conn.inTx {
		return nil, retryable(err)
	}
	return rows, err
}

// rollbackTimeout bounds a rollback. The transaction's own context cannot: a rollback
// often runs because that context has ended. database/sql then closes the connection,
// which ends the transaction on the server as well. A variable only for tests.
var rollbackTimeout = 5 * time.Second

// tx ends a transaction itself, because the libsql transaction sends COMMIT and ROLLBACK
// without a context.
type tx struct {
	conn *conn
	ctx  context.Context
}

// Commit is bounded by the context the transaction began with. When that ends first, the
// transaction may or may not have been committed.
func (t *tx) Commit() error {
	t.conn.inTx = false
	_, err := t.conn.httpConn.ExecContext(t.ctx, "COMMIT", nil)
	return err
}

func (t *tx) Rollback() error {
	t.conn.inTx = false
	ctx, cancel := context.WithTimeout(context.Background(), rollbackTimeout)
	defer cancel()
	_, err := t.conn.httpConn.ExecContext(ctx, "ROLLBACK", nil)
	return err
}

// badConnError reports a transport failure to database/sql as driver.ErrBadConn and
// keeps the failure itself as the message and the cause.
type badConnError struct {
	cause error
}

func (e *badConnError) Error() string        { return e.cause.Error() }
func (e *badConnError) Unwrap() error        { return e.cause }
func (e *badConnError) Is(target error) bool { return target == driver.ErrBadConn }

func retryable(err error) error {
	if isTransportFailure(err) {
		return &badConnError{cause: err}
	}
	return err
}

// isTransportFailure reports whether the HTTP round trip ended without a response:
// the connection was closed, reset or could not be made. A timeout, a cancelled
// context and a response with an error status are not transport failures.
func isTransportFailure(err error) bool {
	// http.Client wraps what went wrong in a *url.Error, which is itself a net.Error
	// whatever it holds, so the test is made on what it holds.
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	// A reset connection, a broken pipe, a refused dial and a failed name lookup are
	// all net.Error values, as is the bare errno.
	var netErr net.Error
	return errors.As(err, &netErr) && !netErr.Timeout()
}
