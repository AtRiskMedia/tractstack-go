package transcript

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	entity "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/transcript"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
)

// SQLTranscriptEditsRepository implements the transcript edits repository interface using SQLite.
type SQLTranscriptEditsRepository struct {
	db     *sql.DB
	logger *logging.ChanneledLogger
}

// NewTranscriptEditsRepository creates a new SQLite-backed transcript edits repository.
func NewTranscriptEditsRepository(db *sql.DB, logger *logging.ChanneledLogger) *SQLTranscriptEditsRepository {
	return &SQLTranscriptEditsRepository{
		db:     db,
		logger: logger,
	}
}

// Find returns the edits row of a transcript, or nil when it has none.
func (r *SQLTranscriptEditsRepository) Find(tenantID, transcriptID string) (*entity.Edits, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	var edits entity.Edits
	var dataJSON string

	err := r.db.QueryRowContext(ctx,
		`SELECT transcript_id, data, version, updated_at FROM transcript_edits WHERE transcript_id = ?`,
		transcriptID,
	).Scan(&edits.TranscriptID, &dataJSON, &edits.Version, &edits.UpdatedAt)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to find transcript edits: %w", err)
	}

	edits.Data = entity.NewEditsData()
	if err := json.Unmarshal([]byte(dataJSON), &edits.Data); err != nil {
		return nil, fmt.Errorf("failed to read transcript edits: %w", err)
	}
	if edits.Data.WordOverrides == nil {
		edits.Data.WordOverrides = map[string]string{}
	}
	if edits.Data.Excluded == nil {
		edits.Data.Excluded = []entity.WordRange{}
	}
	return &edits, nil
}

// Insert creates the row at version 1. It returns false when the transcript
// already has a row: the insert then changes nothing.
func (r *SQLTranscriptEditsRepository) Insert(tenantID, transcriptID string, data entity.EditsData) (bool, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	dataJSON, err := json.Marshal(data)
	if err != nil {
		return false, fmt.Errorf("failed to encode transcript edits: %w", err)
	}

	res, err := r.db.ExecContext(ctx,
		`INSERT INTO transcript_edits (transcript_id, data, version, updated_at) VALUES (?, ?, 1, ?)
		ON CONFLICT(transcript_id) DO NOTHING`,
		transcriptID,
		string(dataJSON),
		time.Now().UTC(),
	)
	if err != nil {
		return false, fmt.Errorf("failed to insert transcript edits: %w", err)
	}
	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to get rows affected: %w", err)
	}
	return rowsAffected > 0, nil
}

// Update replaces the data and raises the version by one, only while the row
// is still at the given version. It returns false when it is not.
func (r *SQLTranscriptEditsRepository) Update(tenantID, transcriptID string, data entity.EditsData, version int) (bool, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	dataJSON, err := json.Marshal(data)
	if err != nil {
		return false, fmt.Errorf("failed to encode transcript edits: %w", err)
	}

	res, err := r.db.ExecContext(ctx,
		`UPDATE transcript_edits SET data = ?, version = version + 1, updated_at = ? WHERE transcript_id = ? AND version = ?`,
		string(dataJSON),
		time.Now().UTC(),
		transcriptID,
		version,
	)
	if err != nil {
		return false, fmt.Errorf("failed to update transcript edits: %w", err)
	}
	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to get rows affected: %w", err)
	}
	return rowsAffected > 0, nil
}

// DeleteByResourceID removes the edits of a resource's transcript. It runs
// before the transcript itself is deleted.
func (r *SQLTranscriptEditsRepository) DeleteByResourceID(tenantID, resourceID string) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	if _, err := r.db.ExecContext(ctx,
		`DELETE FROM transcript_edits WHERE transcript_id IN (SELECT id FROM transcripts WHERE resource_id = ?)`,
		resourceID,
	); err != nil {
		return fmt.Errorf("failed to delete transcript edits: %w", err)
	}
	return nil
}
