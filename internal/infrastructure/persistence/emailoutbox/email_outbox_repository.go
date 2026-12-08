// Package emailoutbox provides the SQLite implementation of the email outbox.
package emailoutbox

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	entity "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/emailoutbox"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
)

const messageColumns = `id, category, template_name, recipients, data, status, attempts, next_run_at, claimed_at, sent_at, last_error, created_at, updated_at`

// Statuses the worker picks up.
const dueStatuses = `'pending','retry'`

// SQLEmailOutboxRepository implements the email outbox repository using SQLite.
//
// Every time is bound as UTC: next_run_at comparisons are string comparisons on both drivers.
type SQLEmailOutboxRepository struct {
	db     *sql.DB
	logger *logging.ChanneledLogger
}

// NewEmailOutboxRepository creates a new SQLite-backed email outbox repository.
func NewEmailOutboxRepository(db *sql.DB, logger *logging.ChanneledLogger) *SQLEmailOutboxRepository {
	return &SQLEmailOutboxRepository{
		db:     db,
		logger: logger,
	}
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanMessage(row rowScanner) (*entity.Message, error) {
	var m entity.Message
	var recipients, data string
	var claimedAt, sentAt sql.NullTime
	var lastError sql.NullString

	if err := row.Scan(
		&m.ID,
		&m.Category,
		&m.TemplateName,
		&recipients,
		&data,
		&m.Status,
		&m.Attempts,
		&m.NextRunAt,
		&claimedAt,
		&sentAt,
		&lastError,
		&m.CreatedAt,
		&m.UpdatedAt,
	); err != nil {
		return nil, err
	}

	if err := json.Unmarshal([]byte(recipients), &m.Recipients); err != nil {
		return nil, fmt.Errorf("failed to decode recipients of email %s: %w", m.ID, err)
	}
	if err := json.Unmarshal([]byte(data), &m.Data); err != nil {
		return nil, fmt.Errorf("failed to decode data of email %s: %w", m.ID, err)
	}
	if claimedAt.Valid {
		t := claimedAt.Time
		m.ClaimedAt = &t
	}
	if sentAt.Valid {
		t := sentAt.Time
		m.SentAt = &t
	}
	m.LastError = lastError.String
	return &m, nil
}

// nullable stores an empty string as NULL.
func nullable(value string) any {
	if value == "" {
		return nil
	}
	return value
}

// execer is a database or an open transaction.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// Create inserts a new message.
func (r *SQLEmailOutboxRepository) Create(tenantID string, message *entity.Message) error {
	ctx, cancel := database.QueryContext()
	defer cancel()
	return Insert(ctx, r.db, message)
}

// Insert stores a message, on its own or in the transaction of the write it reports, so
// that both land or neither does. A message whose id is stored already is left as it is.
func Insert(ctx context.Context, db execer, message *entity.Message) error {
	recipients, err := json.Marshal(message.Recipients)
	if err != nil {
		return fmt.Errorf("failed to encode email recipients: %w", err)
	}
	data := message.Data
	if data == nil {
		data = map[string]any{}
	}
	dataJSON, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("failed to encode email data: %w", err)
	}

	query := `
		INSERT INTO email_outbox (` + messageColumns + `)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO NOTHING`

	if _, err := db.ExecContext(ctx,
		query,
		message.ID,
		message.Category,
		message.TemplateName,
		string(recipients),
		string(dataJSON),
		message.Status,
		message.Attempts,
		message.NextRunAt.UTC(),
		nil,
		nil,
		nullable(message.LastError),
		message.CreatedAt.UTC(),
		message.UpdatedAt.UTC(),
	); err != nil {
		return fmt.Errorf("failed to create email outbox row: %w", err)
	}
	return nil
}

// FindDue lists the rows the worker must send now, oldest due first.
func (r *SQLEmailOutboxRepository) FindDue(tenantID string, now time.Time, limit int) ([]*entity.Message, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `
		SELECT ` + messageColumns + `
		FROM email_outbox
		WHERE status IN (` + dueStatuses + `) AND next_run_at <= ?
		ORDER BY next_run_at ASC
		LIMIT ?`

	rows, err := r.db.QueryContext(ctx, query, now.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("failed to query due email outbox rows: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			r.logger.System().Warn("Failed to close rows", "error", closeErr)
		}
	}()

	var messages []*entity.Message
	for rows.Next() {
		message, err := scanMessage(rows)
		if err != nil {
			return nil, fmt.Errorf("failed to scan email outbox row: %w", err)
		}
		messages = append(messages, message)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("row iteration error in due email outbox rows: %w", err)
	}
	return messages, nil
}

func rowsAffected(res sql.Result) (int, error) {
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("failed to get rows affected: %w", err)
	}
	return int(n), nil
}

// Claim moves a due row to sending, counting the attempt. Only one caller can move a
// given row, so two workers on one database never both send it.
func (r *SQLEmailOutboxRepository) Claim(tenantID, id string, now time.Time) (bool, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `
		UPDATE email_outbox
		SET status = 'sending', attempts = attempts + 1, claimed_at = ?, updated_at = ?
		WHERE id = ? AND status IN (` + dueStatuses + `)`

	res, err := r.db.ExecContext(ctx, query, now.UTC(), now.UTC(), id)
	if err != nil {
		return false, fmt.Errorf("failed to claim email outbox row: %w", err)
	}
	n, err := rowsAffected(res)
	if err != nil {
		return false, err
	}
	return n == 1, nil
}

// MarkSent records the send and empties the data, so no reset link or token is kept.
func (r *SQLEmailOutboxRepository) MarkSent(tenantID, id string, now time.Time) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `
		UPDATE email_outbox
		SET status = 'sent', data = '{}', sent_at = ?, last_error = NULL, updated_at = ?
		WHERE id = ? AND status = 'sending'`

	if _, err := r.db.ExecContext(ctx, query, now.UTC(), now.UTC(), id); err != nil {
		return fmt.Errorf("failed to mark email outbox row sent: %w", err)
	}
	return nil
}

// MarkRetry schedules another attempt.
func (r *SQLEmailOutboxRepository) MarkRetry(tenantID, id string, nextRunAt time.Time, lastError string, now time.Time) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `
		UPDATE email_outbox
		SET status = 'retry', next_run_at = ?, last_error = ?, updated_at = ?
		WHERE id = ? AND status = 'sending'`

	if _, err := r.db.ExecContext(ctx, query, nextRunAt.UTC(), nullable(lastError), now.UTC(), id); err != nil {
		return fmt.Errorf("failed to mark email outbox row for retry: %w", err)
	}
	return nil
}

// MarkFailed gives the row up; its data is kept until the purge.
func (r *SQLEmailOutboxRepository) MarkFailed(tenantID, id string, lastError string, now time.Time) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `
		UPDATE email_outbox
		SET status = 'failed', last_error = ?, updated_at = ?
		WHERE id = ? AND status = 'sending'`

	if _, err := r.db.ExecContext(ctx, query, nullable(lastError), now.UTC(), id); err != nil {
		return fmt.Errorf("failed to mark email outbox row failed: %w", err)
	}
	return nil
}

// ResetStaleSending returns rows left in sending by a crash mid-send: to retry, due now,
// or to failed once they have used every attempt.
func (r *SQLEmailOutboxRepository) ResetStaleSending(tenantID string, claimedBefore time.Time, maxAttempts int, now time.Time) (int, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	// Almost always there is none. A look first means a sweep sends no write then, and the
	// look is repeated by itself when Turso has closed the connection meanwhile.
	var found bool
	if err := r.db.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM email_outbox WHERE status = 'sending' AND claimed_at < ?)`, claimedBefore.UTC(),
	).Scan(&found); err != nil {
		return 0, fmt.Errorf("failed to look for stale email outbox rows: %w", err)
	}
	if !found {
		return 0, nil
	}

	query := `
		UPDATE email_outbox
		SET status = CASE WHEN attempts >= ? THEN 'failed' ELSE 'retry' END,
		    next_run_at = ?, last_error = 'send interrupted (left in sending)', updated_at = ?
		WHERE status = 'sending' AND claimed_at < ?`

	res, err := r.db.ExecContext(ctx, query, maxAttempts, now.UTC(), now.UTC(), claimedBefore.UTC())
	if err != nil {
		return 0, fmt.Errorf("failed to reset stale email outbox rows: %w", err)
	}
	return rowsAffected(res)
}

// PurgeBefore deletes sent and failed rows last changed before the boundary.
func (r *SQLEmailOutboxRepository) PurgeBefore(tenantID string, boundary time.Time) (int, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	res, err := r.db.ExecContext(ctx, `DELETE FROM email_outbox WHERE status IN ('sent','failed') AND updated_at < ?`, boundary.UTC())
	if err != nil {
		return 0, fmt.Errorf("failed to purge email outbox rows: %w", err)
	}
	return rowsAffected(res)
}
