// Package redirect provides the SQLite implementation of the redirects for moved pages.
package redirect

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/repositories"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
)

// SQLRedirectRepository implements the redirect repository using SQLite.
type SQLRedirectRepository struct {
	db     *sql.DB
	logger *logging.ChanneledLogger
}

// NewRedirectRepository creates a new SQLite-backed redirect repository.
func NewRedirectRepository(db *sql.DB, logger *logging.ChanneledLogger) *SQLRedirectRepository {
	return &SQLRedirectRepository{db: db, logger: logger}
}

// FindAll returns every redirect, oldest slug first by name.
func (r *SQLRedirectRepository) FindAll(tenantID string) ([]*repositories.Redirect, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	rows, err := r.db.QueryContext(ctx, `SELECT from_slug, to_slug, created_at FROM redirects ORDER BY from_slug`)
	if err != nil {
		return nil, fmt.Errorf("failed to list redirects: %w", err)
	}
	defer rows.Close()

	list := []*repositories.Redirect{}
	for rows.Next() {
		var rd repositories.Redirect
		if err := rows.Scan(&rd.FromSlug, &rd.ToSlug, &rd.CreatedAt); err != nil {
			return nil, fmt.Errorf("failed to read redirect: %w", err)
		}
		list = append(list, &rd)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to list redirects: %w", err)
	}
	return list, nil
}

// FindByFrom returns the redirect for an old slug, or nil when there is none.
func (r *SQLRedirectRepository) FindByFrom(tenantID, fromSlug string) (*repositories.Redirect, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	var rd repositories.Redirect
	err := r.db.QueryRowContext(ctx, `SELECT from_slug, to_slug, created_at FROM redirects WHERE from_slug = ?`, fromSlug).
		Scan(&rd.FromSlug, &rd.ToSlug, &rd.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to find redirect: %w", err)
	}
	return &rd, nil
}

// Save points fromSlug at toSlug in one transaction: it drops any redirect from
// toSlug, points every redirect aimed at fromSlug at toSlug, and adds fromSlug's
// redirect or points it at the new target.
func (r *SQLRedirectRepository) Save(tenantID, fromSlug, toSlug string) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to save redirect: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM redirects WHERE from_slug = ?`, toSlug); err != nil {
		return fmt.Errorf("failed to drop redirect from target: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE redirects SET to_slug = ? WHERE to_slug = ?`, toSlug, fromSlug); err != nil {
		return fmt.Errorf("failed to retarget redirects: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO redirects (from_slug, to_slug) VALUES (?, ?)
		ON CONFLICT(from_slug) DO UPDATE SET to_slug = excluded.to_slug`,
		fromSlug, toSlug); err != nil {
		return fmt.Errorf("failed to save redirect: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to save redirect: %w", err)
	}
	return nil
}

// Delete removes the redirect for an old slug and reports whether there was one.
func (r *SQLRedirectRepository) Delete(tenantID, fromSlug string) (bool, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	res, err := r.db.ExecContext(ctx, `DELETE FROM redirects WHERE from_slug = ?`, fromSlug)
	if err != nil {
		return false, fmt.Errorf("failed to delete redirect: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to get rows affected: %w", err)
	}
	return n > 0, nil
}
