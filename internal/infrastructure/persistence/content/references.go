package content

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/repositories"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
)

// usageRefs runs a query that selects the id and title of every user of an item.
func usageRefs(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]repositories.UsageRef, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var refs []repositories.UsageRef
	for rows.Next() {
		var ref repositories.UsageRef
		if err := rows.Scan(&ref.ID, &ref.Title); err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, rows.Err()
}

// requireRows returns a MissingReferenceError naming the ids that have no row in
// table. The table name is a constant at every call site.
func requireRows(ctx context.Context, tx *sql.Tx, table, kind string, ids []string) error {
	wanted := make(map[string]bool, len(ids))
	var distinct []string
	for _, id := range ids {
		if !wanted[id] {
			wanted[id] = true
			distinct = append(distinct, id)
		}
	}
	if len(distinct) == 0 {
		return nil
	}

	placeholders := make([]string, len(distinct))
	args := make([]any, len(distinct))
	for i, id := range distinct {
		placeholders[i] = "?"
		args[i] = id
	}
	rows, err := tx.QueryContext(ctx, fmt.Sprintf("SELECT id FROM %s WHERE id IN (%s)", table, strings.Join(placeholders, ",")), args...)
	if err != nil {
		return fmt.Errorf("failed to check %s ids: %w", kind, err)
	}
	defer rows.Close()

	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return fmt.Errorf("failed to check %s ids: %w", kind, err)
		}
		delete(wanted, id)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("failed to check %s ids: %w", kind, err)
	}

	var missing []string
	for _, id := range distinct {
		if wanted[id] {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		return &repositories.MissingReferenceError{Kind: kind, IDs: missing}
	}
	return nil
}

// deleteUnlessUsed deletes one row of table inside a transaction, unless usedByQuery
// finds users of it: then nothing is deleted and an InUseError lists them. before runs
// in the same transaction after the check and ahead of the delete.
func deleteUnlessUsed(db *sql.DB, table, kind, id string, usedByQueries []string, before func(ctx context.Context, tx *sql.Tx) error) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var users []repositories.UsageRef
	for _, query := range usedByQueries {
		found, err := usageRefs(ctx, tx, query, id)
		if err != nil {
			return fmt.Errorf("failed to check what uses %s %s: %w", kind, id, err)
		}
		users = append(users, found...)
	}
	if len(users) > 0 {
		return &repositories.InUseError{Kind: kind, ID: id, UsedBy: users}
	}

	if before != nil {
		if err := before(ctx, tx); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("DELETE FROM %s WHERE id = ?", table), id); err != nil {
		return err
	}
	return tx.Commit()
}
