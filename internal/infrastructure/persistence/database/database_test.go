package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"strings"
	"testing"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

// Every call gets its own limit, however long the caller has been at work.
func TestContextsStartPerCall(t *testing.T) {
	for name, c := range map[string]struct {
		make func() (context.Context, context.CancelFunc)
		want time.Duration
	}{"query": {QueryContext, QueryTimeout}, "startup": {StartupContext, StartupTimeout}} {
		first, cancel := c.make()
		cancel()
		if first.Err() == nil {
			t.Errorf("%s: cancel did not end the context", name)
		}
		second, cancel := c.make()
		defer cancel()
		deadline, ok := second.Deadline()
		if left := time.Until(deadline); !ok || second.Err() != nil || left > c.want || left < c.want-time.Second {
			t.Errorf("%s: a later call has %v left (%v), want %v", name, left, second.Err(), c.want)
		}
	}
}

// InsertRows keeps every row and its order, and cuts statements at 500 rows or 1 MiB.
func TestInsertRows(t *testing.T) {
	local, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	local.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = local.Close() })
	if _, err := local.Exec(`CREATE TABLE t (n INTEGER PRIMARY KEY, words TEXT)`); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct{ rows, size, statements int }{
		{0, 1, 0}, {1, 1, 1}, {499, 1, 1}, {500, 1, 1}, {501, 1, 2}, {1200, 1, 3},
		{15, 80 << 10, 2}, // a 3-hour transcript: 13 chunks reach 1 MiB
		{3, 2 << 20, 3},   // one row over the limit still goes out
	} {
		t.Run(fmt.Sprintf("%d rows of %d bytes", c.rows, c.size), func(t *testing.T) {
			var rows [][]any
			for n := range c.rows {
				rows = append(rows, []any{n, strings.Repeat("w", c.size)})
			}
			counter := &countingTx{}
			tx, err := sql.OpenDB(counter).Begin()
			if err != nil {
				t.Fatal(err)
			}
			if err := InsertRows(t.Context(), tx, "t", []string{"n", "words"}, rows); err != nil {
				t.Fatal(err)
			}
			if counter.statements != c.statements {
				t.Errorf("%d statements, want %d", counter.statements, c.statements)
			}

			tx, err = local.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if err := InsertRows(t.Context(), tx, "t", []string{"n", "words"}, rows); err != nil {
				t.Fatal(err)
			}
			var stored, bytes, sum int
			if err := tx.QueryRow(`SELECT COUNT(*), COALESCE(SUM(LENGTH(words)), 0), COALESCE(SUM(n), 0) FROM t`).Scan(&stored, &bytes, &sum); err != nil {
				t.Fatal(err)
			}
			if stored != c.rows || bytes != c.rows*c.size || sum != c.rows*(c.rows-1)/2 {
				t.Errorf("stored %d rows of %d bytes, sum %d", stored, bytes, sum)
			}
		})
	}
}

func TestInsertRowsReturnsTheError(t *testing.T) {
	local, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = local.Close() })
	tx, err := local.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := InsertRows(t.Context(), tx, "missing", []string{"n"}, [][]any{{1}}); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Errorf("err = %v, want the missing table", err)
	}
}

// countingTx is a database that accepts and counts writes.
type countingTx struct{ statements int }

func (c *countingTx) Connect(context.Context) (driver.Conn, error) { return c, nil }
func (c *countingTx) Driver() driver.Driver                        { return nil }
func (c *countingTx) Prepare(string) (driver.Stmt, error)          { return nil, driver.ErrSkip }
func (c *countingTx) Close() error                                 { return nil }
func (c *countingTx) Begin() (driver.Tx, error)                    { return c, nil }
func (c *countingTx) Commit() error                                { return nil }
func (c *countingTx) Rollback() error                              { return nil }

func (c *countingTx) ExecContext(context.Context, string, []driver.NamedValue) (driver.Result, error) {
	c.statements++
	return driver.RowsAffected(1), nil
}
