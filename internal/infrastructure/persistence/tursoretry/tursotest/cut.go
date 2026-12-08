package tursotest

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"testing"
)

// ErrCut is how OpenCut ends a read.
var ErrCut = errors.New("the read was cut short")

// OpenCut opens a database that answers every query with one row of the text "1" per
// selected column, and accepts every write. A query that contains match fails with ErrCut after its row, as one
// does whose deadline ends while its rows are read.
func OpenCut(t *testing.T, match string) *sql.DB {
	t.Helper()
	db := sql.OpenDB(cutDriver(match))
	t.Cleanup(func() { _ = db.Close() })
	return db
}

type cutDriver string

func (d cutDriver) Connect(context.Context) (driver.Conn, error) { return cutConn{d}, nil }
func (d cutDriver) Driver() driver.Driver                        { return d }
func (d cutDriver) Open(string) (driver.Conn, error)             { return cutConn{d}, nil }

type cutConn struct{ match cutDriver }

func (cutConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not supported") }
func (cutConn) Close() error                        { return nil }
func (cutConn) Begin() (driver.Tx, error)           { return cutTx{}, nil }

func (cutConn) ExecContext(context.Context, string, []driver.NamedValue) (driver.Result, error) {
	return driver.RowsAffected(1), nil
}

type cutTx struct{}

func (cutTx) Commit() error   { return nil }
func (cutTx) Rollback() error { return nil }

func (c cutConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	selected, _, _ := strings.Cut(query, " FROM ")
	return &cutRows{columns: strings.Count(selected, ",") + 1, cut: strings.Contains(query, string(c.match))}, nil
}

type cutRows struct {
	columns int
	cut     bool
	read    bool
}

func (r *cutRows) Columns() []string { return make([]string, r.columns) }
func (r *cutRows) Close() error      { return nil }

func (r *cutRows) Next(row []driver.Value) error {
	if r.read {
		if r.cut {
			return ErrCut
		}
		return io.EOF
	}
	r.read = true
	for i := range row {
		row[i] = "1"
	}
	return nil
}
