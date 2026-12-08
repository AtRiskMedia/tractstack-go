package database

import (
	"context"
	"database/sql"
	"strings"
)

// One INSERT of InsertRows holds at most maxInsertRows rows, and no further row once its
// text reaches maxInsertBytes. On Turso every statement is a round trip that holds the
// write lock; SQLite takes 32,766 variables a statement.
const (
	maxInsertRows  = 500
	maxInsertBytes = 1 << 20
)

// InsertRows inserts rows into table in as few statements as the limits allow, in order.
// The table and column names are constants at every call site.
func InsertRows(ctx context.Context, tx *sql.Tx, table string, columns []string, rows [][]any) error {
	placeholders := "(?" + strings.Repeat(", ?", len(columns)-1) + ")"
	for len(rows) > 0 {
		count, size := 0, 0
		var args []any
		for count < len(rows) && count < maxInsertRows && size < maxInsertBytes {
			for _, value := range rows[count] {
				if text, ok := value.(string); ok {
					size += len(text)
				}
				args = append(args, value)
			}
			count++
		}
		query := "INSERT INTO " + table + " (" + strings.Join(columns, ", ") + ") VALUES " +
			placeholders + strings.Repeat(", "+placeholders, count-1)
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return err
		}
		rows = rows[count:]
	}
	return nil
}
