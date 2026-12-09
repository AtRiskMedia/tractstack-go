package user

import (
	"database/sql"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/user"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
)

// SQLLeadTokenRepository persists lead codeword-reset tokens.
type SQLLeadTokenRepository struct {
	db     *database.DB
	logger *logging.ChanneledLogger
}

// NewSQLLeadTokenRepository creates a SQLLeadTokenRepository.
func NewSQLLeadTokenRepository(db *database.DB, logger *logging.ChanneledLogger) *SQLLeadTokenRepository {
	return &SQLLeadTokenRepository{db: db, logger: logger}
}

func (r *SQLLeadTokenRepository) Store(token *user.LeadToken) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	_, err := r.db.ExecContext(ctx, `
		INSERT INTO lead_tokens (id, lead_id, purpose, token_hash, expires_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
	`,
		token.ID,
		token.LeadID,
		token.Purpose,
		token.TokenHash,
		token.ExpiresAt.UTC().Format(time.RFC3339),
		token.CreatedAt.UTC().Format(time.RFC3339),
	)
	return err
}

func (r *SQLLeadTokenRepository) FindValidByHash(tokenHash string) (*user.LeadToken, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	row := r.db.QueryRowContext(ctx, `
		SELECT id, lead_id, purpose, token_hash, expires_at, created_at
		FROM lead_tokens
		WHERE token_hash = ? AND used_at IS NULL
	`, tokenHash)

	var tok user.LeadToken
	var expiresStr, createdStr string
	err := row.Scan(&tok.ID, &tok.LeadID, &tok.Purpose, &tok.TokenHash, &expiresStr, &createdStr)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if tok.ExpiresAt, err = parseTimestamp(expiresStr); err != nil {
		return nil, err
	}
	if tok.CreatedAt, err = parseTimestamp(createdStr); err != nil {
		return nil, err
	}
	if !time.Now().UTC().Before(tok.ExpiresAt) {
		return nil, nil
	}
	return &tok, nil
}

func (r *SQLLeadTokenRepository) MarkUsed(id string) (bool, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	result, err := r.db.ExecContext(ctx, `UPDATE lead_tokens SET used_at = ? WHERE id = ? AND used_at IS NULL`,
		time.Now().UTC().Format(time.RFC3339), id)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return n == 1, nil
}

func (r *SQLLeadTokenRepository) InvalidateFor(leadID, purpose string) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	_, err := r.db.ExecContext(ctx, `
		UPDATE lead_tokens SET used_at = ?
		WHERE lead_id = ? AND purpose = ? AND used_at IS NULL
	`, time.Now().UTC().Format(time.RFC3339), leadID, purpose)
	return err
}

func (r *SQLLeadTokenRepository) PruneExpired() error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	_, err := r.db.ExecContext(ctx, `
		DELETE FROM lead_tokens
		WHERE used_at IS NOT NULL OR expires_at < ?
	`, time.Now().UTC().Format(time.RFC3339))
	return err
}
