// Package tursoretry registers a database/sql driver that wraps the libsql driver, so
// that a Turso statement which got no response is retried by database/sql where a
// retry cannot repeat a write.
package tursoretry

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net"
	"net/url"

	"github.com/tursodatabase/libsql-client-go/libsql"
)

// DriverName is the name every Turso connection is opened with.
const DriverName = "turso"

func init() {
	sql.Register(DriverName, Driver{})
}

// Driver opens connections with the libsql driver and wraps the ones that reach
// Turso over HTTP.
type Driver struct{}

// httpConn is every database/sql/driver interface the libsql HTTP connection
// implements. Of the three connections the libsql driver returns (HTTP, websocket,
// file), only the HTTP one implements driver.SessionResetter.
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
	if h, ok := inner.(httpConn); ok {
		return &conn{httpConn: h}, nil
	}
	return inner, nil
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

func (c *conn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	inner, err := c.httpConn.BeginTx(ctx, opts)
	if err != nil {
		return nil, retryable(err)
	}
	c.inTx = true
	return &tx{Tx: inner, conn: c}, nil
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

type tx struct {
	driver.Tx
	conn *conn
}

func (t *tx) Commit() error {
	t.conn.inTx = false
	return t.Tx.Commit()
}

func (t *tx) Rollback() error {
	t.conn.inTx = false
	return t.Tx.Rollback()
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
