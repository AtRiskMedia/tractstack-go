package transcript

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	entity "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/transcript"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
)

const momentColumns = `id, transcript_id, resource_id, label, start_word, end_word, start_ms, end_ms, spans, position, created_at, updated_at, version`

// SQLTranscriptMomentRepository implements the transcript moment repository interface using SQLite.
type SQLTranscriptMomentRepository struct {
	db     *sql.DB
	logger *logging.ChanneledLogger
}

// NewTranscriptMomentRepository creates a new SQLite-backed transcript moment repository.
func NewTranscriptMomentRepository(db *sql.DB, logger *logging.ChanneledLogger) *SQLTranscriptMomentRepository {
	return &SQLTranscriptMomentRepository{
		db:     db,
		logger: logger,
	}
}

type momentScanner interface {
	Scan(dest ...any) error
}

func scanMoment(row momentScanner) (*entity.Moment, error) {
	var moment entity.Moment
	var spansJSON string

	if err := row.Scan(
		&moment.ID,
		&moment.TranscriptID,
		&moment.ResourceID,
		&moment.Label,
		&moment.StartWord,
		&moment.EndWord,
		&moment.StartMs,
		&moment.EndMs,
		&spansJSON,
		&moment.Position,
		&moment.CreatedAt,
		&moment.UpdatedAt,
		&moment.Version,
	); err != nil {
		return nil, err
	}

	moment.Spans = []entity.Span{}
	if err := json.Unmarshal([]byte(spansJSON), &moment.Spans); err != nil {
		return nil, fmt.Errorf("failed to read moment spans: %w", err)
	}
	if moment.Spans == nil {
		moment.Spans = []entity.Span{}
	}
	return &moment, nil
}

func encodeSpans(spans []entity.Span) (string, error) {
	if spans == nil {
		spans = []entity.Span{}
	}
	spansJSON, err := json.Marshal(spans)
	if err != nil {
		return "", fmt.Errorf("failed to encode moment spans: %w", err)
	}
	return string(spansJSON), nil
}

// Create stores a new moment at the end of its transcript's order: its position
// is the highest one in use plus one. An empty label becomes "Moment <position>".
func (r *SQLTranscriptMomentRepository) Create(tenantID string, moment *entity.Moment) error {
	spansJSON, err := encodeSpans(moment.Spans)
	if err != nil {
		return err
	}

	tx, err := r.db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction for moment creation: %w", err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && rollbackErr != sql.ErrTxDone {
			r.logger.System().Warn("Failed to rollback transaction", "error", rollbackErr)
		}
	}()

	var position int
	if err := tx.QueryRow(
		`SELECT COALESCE(MAX(position), 0) + 1 FROM transcript_moments WHERE transcript_id = ?`,
		moment.TranscriptID,
	).Scan(&position); err != nil {
		return fmt.Errorf("failed to read the next moment position: %w", err)
	}

	label := moment.Label
	if label == "" {
		label = fmt.Sprintf("Moment %d", position)
	}

	id := security.GenerateULID()
	now := time.Now().UTC()
	if _, err := tx.Exec(
		`INSERT INTO transcript_moments (`+momentColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id,
		moment.TranscriptID,
		moment.ResourceID,
		label,
		moment.StartWord,
		moment.EndWord,
		moment.StartMs,
		moment.EndMs,
		spansJSON,
		position,
		now,
		now,
		1,
	); err != nil {
		return fmt.Errorf("failed to insert moment: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit moment creation: %w", err)
	}

	moment.ID = id
	moment.Label = label
	moment.Position = position
	moment.CreatedAt = now
	moment.UpdatedAt = now
	moment.Version = 1
	return nil
}

// Update rewrites a moment's label, bounds, times and spans and raises its
// version by one, only while the row is still at expectedVersion. It returns
// false when it is not, and then nothing is written.
func (r *SQLTranscriptMomentRepository) Update(tenantID string, moment *entity.Moment, expectedVersion int) (bool, error) {
	spansJSON, err := encodeSpans(moment.Spans)
	if err != nil {
		return false, err
	}

	now := time.Now().UTC()
	result, err := r.db.Exec(
		`UPDATE transcript_moments
		SET label = ?, start_word = ?, end_word = ?, start_ms = ?, end_ms = ?, spans = ?, updated_at = ?, version = version + 1
		WHERE id = ? AND version = ?`,
		moment.Label,
		moment.StartWord,
		moment.EndWord,
		moment.StartMs,
		moment.EndMs,
		spansJSON,
		now,
		moment.ID,
		expectedVersion,
	)
	if err != nil {
		return false, fmt.Errorf("failed to update moment: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to read the moment update result: %w", err)
	}
	if affected == 0 {
		return false, nil
	}
	moment.UpdatedAt = now
	moment.Version = expectedVersion + 1
	return true, nil
}

// FindByID retrieves a moment by its id, or nil when the id is unknown.
func (r *SQLTranscriptMomentRepository) FindByID(tenantID, id string) (*entity.Moment, error) {
	moment, err := scanMoment(r.db.QueryRow(`SELECT `+momentColumns+` FROM transcript_moments WHERE id = ?`, id))
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to find moment: %w", err)
	}
	return moment, nil
}

// ListByTranscriptID returns a transcript's moments in position order.
func (r *SQLTranscriptMomentRepository) ListByTranscriptID(tenantID, transcriptID string) ([]entity.Moment, error) {
	rows, err := r.db.Query(
		`SELECT `+momentColumns+` FROM transcript_moments WHERE transcript_id = ? ORDER BY position ASC, id ASC`,
		transcriptID,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to query moments: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			r.logger.System().Warn("Failed to close rows", "error", closeErr)
		}
	}()

	moments := []entity.Moment{}
	for rows.Next() {
		moment, err := scanMoment(rows)
		if err != nil {
			return nil, fmt.Errorf("failed to scan moment: %w", err)
		}
		moments = append(moments, *moment)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("row iteration error in moments: %w", err)
	}
	return moments, nil
}

// Reorder gives the listed moments the positions 1..n, in one transaction. The
// caller has checked that ids lists every moment of the transcript exactly once.
func (r *SQLTranscriptMomentRepository) Reorder(tenantID, transcriptID string, ids []string) error {
	tx, err := r.db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction for moment reorder: %w", err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && rollbackErr != sql.ErrTxDone {
			r.logger.System().Warn("Failed to rollback transaction", "error", rollbackErr)
		}
	}()

	now := time.Now().UTC()
	for i, id := range ids {
		if _, err := tx.Exec(
			`UPDATE transcript_moments SET position = ?, updated_at = ? WHERE id = ? AND transcript_id = ?`,
			i+1,
			now,
			id,
			transcriptID,
		); err != nil {
			return fmt.Errorf("failed to set the position of moment %s: %w", id, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit moment reorder: %w", err)
	}
	return nil
}

// Delete removes one moment. The positions of the others are left as they are.
func (r *SQLTranscriptMomentRepository) Delete(tenantID, id string) error {
	if _, err := r.db.Exec(`DELETE FROM transcript_moments WHERE id = ?`, id); err != nil {
		return fmt.Errorf("failed to delete moment: %w", err)
	}
	return nil
}

// DeleteByResourceID removes every moment of a resource's transcript.
func (r *SQLTranscriptMomentRepository) DeleteByResourceID(tenantID, resourceID string) error {
	if _, err := r.db.Exec(`DELETE FROM transcript_moments WHERE resource_id = ?`, resourceID); err != nil {
		return fmt.Errorf("failed to delete moments: %w", err)
	}
	return nil
}
