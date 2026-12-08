// Package transcript provides the SQLite implementation for transcript persistence.
package transcript

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	entity "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/transcript"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
)

const transcriptColumns = `id, resource_id, bunny_guid, aai_transcript_id, language_code, speech_model, audio_duration_ms, word_count, chunk_size, sentences_json, paragraphs_json, created_at, updated_at`

// SQLTranscriptRepository implements the transcript repository interface using SQLite.
type SQLTranscriptRepository struct {
	db     *sql.DB
	logger *logging.ChanneledLogger
}

// NewTranscriptRepository creates a new SQLite-backed transcript repository.
func NewTranscriptRepository(db *sql.DB, logger *logging.ChanneledLogger) *SQLTranscriptRepository {
	return &SQLTranscriptRepository{
		db:     db,
		logger: logger,
	}
}

// Store upserts the transcript of a resource and replaces its chunks in one transaction.
// The caller builds the row and every chunk in memory first: nothing here waits on the
// network, because a Turso stream expires after 10 s idle.
func (r *SQLTranscriptRepository) Store(tenantID string, t *entity.Transcript, chunks []entity.WordChunk) (string, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("failed to begin transaction for transcript store: %w", err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && rollbackErr != sql.ErrTxDone {
			r.logger.System().Warn("Failed to rollback transaction", "error", rollbackErr)
		}
	}()

	// An upsert alone does not return the id of an existing row: read it first, so a
	// replay keeps the id that the resource and later edits point at.
	var id string
	err = tx.QueryRowContext(ctx, `SELECT id FROM transcripts WHERE resource_id = ?`, t.ResourceID).Scan(&id)
	if err != nil && err != sql.ErrNoRows {
		return "", fmt.Errorf("failed to look up existing transcript: %w", err)
	}
	if err == sql.ErrNoRows {
		id = security.GenerateULID()
	}

	now := time.Now().UTC()
	upsert := `
		INSERT INTO transcripts (` + transcriptColumns + `)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(resource_id) DO UPDATE SET
			bunny_guid = excluded.bunny_guid,
			aai_transcript_id = excluded.aai_transcript_id,
			language_code = excluded.language_code,
			speech_model = excluded.speech_model,
			audio_duration_ms = excluded.audio_duration_ms,
			word_count = excluded.word_count,
			chunk_size = excluded.chunk_size,
			sentences_json = excluded.sentences_json,
			paragraphs_json = excluded.paragraphs_json,
			updated_at = excluded.updated_at`

	if _, err := tx.ExecContext(ctx,
		upsert,
		id,
		t.ResourceID,
		t.BunnyGUID,
		t.AAITranscriptID,
		t.LanguageCode,
		t.SpeechModel,
		t.AudioDurationMs,
		t.WordCount,
		t.ChunkSize,
		string(t.SentencesJSON),
		string(t.ParagraphsJSON),
		now,
		now,
	); err != nil {
		return "", fmt.Errorf("failed to upsert transcript: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM transcript_word_chunks WHERE transcript_id = ?`, id); err != nil {
		return "", fmt.Errorf("failed to clear transcript word chunks: %w", err)
	}

	rows := make([][]any, 0, len(chunks))
	for _, chunk := range chunks {
		rows = append(rows, []any{id, chunk.ChunkIndex, chunk.FirstWord, string(chunk.WordsJSON)})
	}
	if err := database.InsertRows(ctx, tx, "transcript_word_chunks", []string{"transcript_id", "chunk_index", "first_word", "words_json"}, rows); err != nil {
		return "", fmt.Errorf("failed to insert transcript word chunks: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("failed to commit transcript store: %w", err)
	}
	return id, nil
}

func (r *SQLTranscriptRepository) findOne(where string, arg any) (*entity.Transcript, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `SELECT ` + transcriptColumns + ` FROM transcripts WHERE ` + where

	var t entity.Transcript
	var languageCode, speechModel sql.NullString
	var audioDurationMs sql.NullInt64
	var sentencesJSON, paragraphsJSON string

	err := r.db.QueryRowContext(ctx, query, arg).Scan(
		&t.ID,
		&t.ResourceID,
		&t.BunnyGUID,
		&t.AAITranscriptID,
		&languageCode,
		&speechModel,
		&audioDurationMs,
		&t.WordCount,
		&t.ChunkSize,
		&sentencesJSON,
		&paragraphsJSON,
		&t.CreatedAt,
		&t.UpdatedAt,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to find transcript: %w", err)
	}

	t.LanguageCode = languageCode.String
	t.SpeechModel = speechModel.String
	t.AudioDurationMs = audioDurationMs.Int64
	t.SentencesJSON = json.RawMessage(sentencesJSON)
	t.ParagraphsJSON = json.RawMessage(paragraphsJSON)
	return &t, nil
}

// FindByID retrieves a transcript's row (no words) by its id.
func (r *SQLTranscriptRepository) FindByID(tenantID, id string) (*entity.Transcript, error) {
	return r.findOne(`id = ?`, id)
}

// FindByResourceID retrieves the transcript of a bunny-video resource.
func (r *SQLTranscriptRepository) FindByResourceID(tenantID, resourceID string) (*entity.Transcript, error) {
	return r.findOne(`resource_id = ?`, resourceID)
}

// FindChunks returns the word chunks fromChunk..toChunk (inclusive), in order.
func (r *SQLTranscriptRepository) FindChunks(tenantID, transcriptID string, fromChunk, toChunk int) ([]entity.WordChunk, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `
		SELECT chunk_index, first_word, words_json
		FROM transcript_word_chunks
		WHERE transcript_id = ? AND chunk_index >= ? AND chunk_index <= ?
		ORDER BY chunk_index ASC`

	rows, err := r.db.QueryContext(ctx, query, transcriptID, fromChunk, toChunk)
	if err != nil {
		return nil, fmt.Errorf("failed to query transcript word chunks: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			r.logger.System().Warn("Failed to close rows", "error", closeErr)
		}
	}()

	chunks := make([]entity.WordChunk, 0, toChunk-fromChunk+1)
	for rows.Next() {
		var chunk entity.WordChunk
		var wordsJSON string
		if err := rows.Scan(&chunk.ChunkIndex, &chunk.FirstWord, &wordsJSON); err != nil {
			return nil, fmt.Errorf("failed to scan transcript word chunk: %w", err)
		}
		chunk.WordsJSON = json.RawMessage(wordsJSON)
		chunks = append(chunks, chunk)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("row iteration error in transcript word chunks: %w", err)
	}
	return chunks, nil
}

// DeleteByResourceID removes the transcript of a resource and its word chunks.
func (r *SQLTranscriptRepository) DeleteByResourceID(tenantID, resourceID string) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction for transcript deletion: %w", err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && rollbackErr != sql.ErrTxDone {
			r.logger.System().Warn("Failed to rollback transaction", "error", rollbackErr)
		}
	}()

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM transcript_word_chunks WHERE transcript_id IN (SELECT id FROM transcripts WHERE resource_id = ?)`,
		resourceID,
	); err != nil {
		return fmt.Errorf("failed to delete transcript word chunks: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM transcripts WHERE resource_id = ?`, resourceID); err != nil {
		return fmt.Errorf("failed to delete transcript: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transcript deletion: %w", err)
	}
	return nil
}
