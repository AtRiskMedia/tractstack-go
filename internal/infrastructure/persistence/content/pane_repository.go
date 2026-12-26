// Package content provides panes repository
package content

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/rendering"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/repositories"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/interfaces"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/fts"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// PaneRepository handles the persistence, retrieval, and full-text search of Pane nodes and their markdown content.
type PaneRepository struct {
	db         *sql.DB
	cache      interfaces.ContentCache
	logger     *logging.ChanneledLogger
	ftsService *fts.Service
}

// NewPaneRepository creates a new instance of the PaneRepository.
func NewPaneRepository(db *sql.DB, cache interfaces.ContentCache, logger *logging.ChanneledLogger, ftsService *fts.Service) *PaneRepository {
	return &PaneRepository{
		db:         db,
		cache:      cache,
		logger:     logger,
		ftsService: ftsService,
	}
}

// FindByID retrieves a single pane node by its unique identifier.
func (r *PaneRepository) FindByID(tenantID, id string) (*content.PaneNode, error) {
	if pane, found := r.cache.GetPane(tenantID, id); found {
		return pane, nil
	}

	since := r.cache.ContentVersion(tenantID)
	pane, err := r.loadFromDB(id)
	if err != nil {
		return nil, err
	}
	if pane == nil {
		return nil, nil
	}

	r.cache.SetPane(tenantID, pane, since)
	return pane, nil
}

// FindBySlug retrieves a single pane node by its URL-friendly slug.
func (r *PaneRepository) FindBySlug(tenantID, slug string) (*content.PaneNode, error) {
	id, err := r.getIDBySlugFromDB(slug)
	if err != nil {
		return nil, err
	}
	if id == "" {
		return nil, nil
	}

	return r.FindByID(tenantID, id)
}

// FindAll retrieves all panes for a tenant, employing a cache-first strategy.
func (r *PaneRepository) FindAll(tenantID string) ([]*content.PaneNode, error) {
	if ids, found := r.cache.GetAllPaneIDs(tenantID); found {
		return r.FindByIDs(tenantID, ids)
	}

	since := r.cache.ContentVersion(tenantID)
	ids, err := r.loadAllIDsFromDB()
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return []*content.PaneNode{}, nil
	}

	r.cache.SetAllPaneIDs(tenantID, ids, since)

	return r.FindByIDs(tenantID, ids)
}

// FindByIDs retrieves multiple pane nodes for a tenant using a slice of IDs.
func (r *PaneRepository) FindByIDs(tenantID string, ids []string) ([]*content.PaneNode, error) {
	var result []*content.PaneNode
	var missingIDs []string

	for _, id := range ids {
		if pane, found := r.cache.GetPane(tenantID, id); found {
			result = append(result, pane)
		} else {
			missingIDs = append(missingIDs, id)
		}
	}

	if len(missingIDs) > 0 {
		since := r.cache.ContentVersion(tenantID)
		missingPanes, err := r.loadMultipleFromDB(missingIDs)
		if err != nil {
			return nil, err
		}

		for _, pane := range missingPanes {
			r.cache.SetPane(tenantID, pane, since)
			result = append(result, pane)
		}
	}

	return result, nil
}

// SaveMany stores new panes and updates stored ones, with their markdown and search rows in one
// transaction: all of them land or none does.
func (r *PaneRepository) SaveMany(tenantID string, writes []repositories.PaneWrite) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { // after the transaction, however it ended: a commit may land unanswered
		for _, write := range writes {
			r.cache.InvalidatePane(tenantID, write.Pane.ID)
		}
	}()
	defer func() {
		if err := tx.Rollback(); err != nil && err != sql.ErrTxDone {
			r.logger.Database().Error("Failed to rollback pane save", "error", err)
		}
	}()

	markdownIDs, err := settlePanes(ctx, tx, writes)
	if err != nil {
		return err
	}
	for _, write := range writes {
		if err := r.savePane(ctx, tx, write, markdownIDs); err != nil {
			return fmt.Errorf("pane %s: %w", write.Pane.ID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	return nil
}

// settlePanes returns the markdown id, or "", of every pane that is stored. It also gives a pane whose slug
// another pane has, stored or in this save, the first free of slug-2, slug-3 and so on. The
// transaction holds the write lock, so the slugs stay free until it ends.
func settlePanes(ctx context.Context, tx *sql.Tx, writes []repositories.PaneWrite) (map[string]string, error) {
	markdownIDs := make(map[string]string, len(writes))
	owners := make(map[string]string, len(writes))
	open := make(map[*content.PaneNode]string, len(writes)) // the slug asked for
	for _, write := range writes {
		open[write.Pane] = write.Pane.Slug
	}
	for try := 2; len(open) > 0; try++ {
		var args []any
		for _, write := range writes {
			if _, waiting := open[write.Pane]; waiting {
				args = append(args, write.Pane.ID, write.Pane.Slug)
			}
		}
		marks := "?" + strings.Repeat(", ?", len(args)-1)
		rows, err := tx.QueryContext(ctx, "SELECT id, slug, markdown_id FROM panes WHERE id IN ("+marks+") OR slug IN ("+marks+")", append(args, args...)...)
		if err != nil {
			return nil, fmt.Errorf("failed to read the stored panes: %w", err)
		}
		for rows.Next() {
			var id, slug string
			var markdownID sql.NullString
			if err := rows.Scan(&id, &slug, &markdownID); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("failed to scan a stored pane: %w", err)
			}
			markdownIDs[id] = markdownID.String
			if owners[slug] == "" {
				owners[slug] = id
			}
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("failed to read the stored panes: %w", err)
		}
		for _, write := range writes {
			asked, waiting := open[write.Pane]
			if !waiting {
				continue
			}
			if owner := owners[write.Pane.Slug]; owner != "" && owner != write.Pane.ID {
				write.Pane.Slug = fmt.Sprintf("%s-%d", asked, try)
				continue
			}
			owners[write.Pane.Slug] = write.Pane.ID
			delete(open, write.Pane)
		}
	}
	return markdownIDs, nil
}

// savePane writes one pane, its markdown and its search row. markdownIDs is what settlePanes
// returned.
func (r *PaneRepository) savePane(ctx context.Context, tx *sql.Tx, write repositories.PaneWrite, markdownIDs map[string]string) error {
	pane := write.Pane
	storedMarkdownID, stored := markdownIDs[pane.ID]
	var markdownID *string
	switch {
	case write.MarkdownBody == "":
	case storedMarkdownID != "":
		markdownID = &storedMarkdownID
		if _, err := tx.ExecContext(ctx, `UPDATE markdowns SET body = ? WHERE id = ?`, write.MarkdownBody, storedMarkdownID); err != nil {
			return fmt.Errorf("failed to update markdown: %w", err)
		}
	default:
		id := security.GenerateULID()
		markdownID = &id
		if _, err := tx.ExecContext(ctx, `INSERT INTO markdowns (id, body) VALUES (?, ?)`, id, write.MarkdownBody); err != nil {
			return fmt.Errorf("failed to insert markdown: %w", err)
		}
	}

	options, err := json.Marshal(pane.OptionsPayload)
	if err != nil {
		return fmt.Errorf("failed to encode pane options: %w", err)
	}
	if !stored {
		query := `INSERT INTO panes (id, title, slug, pane_type, created, changed, options_payload, is_context_pane, markdown_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`
		if _, err := tx.ExecContext(ctx, query, pane.ID, pane.Title, pane.Slug, "component", pane.Created, pane.Changed, string(options), pane.IsContextPane, markdownID); err != nil {
			return fmt.Errorf("failed to insert pane: %w", err)
		}
	} else {
		query := `UPDATE panes SET title = ?, slug = ?, changed = ?, options_payload = ?, is_context_pane = ?, markdown_id = ? WHERE id = ?`
		if _, err := tx.ExecContext(ctx, query, pane.Title, pane.Slug, pane.Changed, string(options), pane.IsContextPane, markdownID, pane.ID); err != nil {
			return fmt.Errorf("failed to update pane: %w", err)
		}
	}

	// After the pane's own row: a new pane's meta points at it.
	if err := writeMetaRows(ctx, tx, "pane_meta", "pane_id", pane.ID, write.Meta); err != nil {
		return err
	}

	// The pane no longer points at its old markdown, so the row can go.
	if write.MarkdownBody == "" && storedMarkdownID != "" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM markdowns WHERE id = ?`, storedMarkdownID); err != nil {
			return fmt.Errorf("failed to delete unused markdown: %w", err)
		}
	}

	// A failed search row does not fail the save.
	if err := r.ftsService.IndexPaneContent(ctx, tx, pane.ID, fts.PaneText(pane.OptionsPayload, write.MarkdownBody)); err != nil {
		r.logger.System().Warn("Failed to index pane content", "error", err, "paneId", pane.ID)
	}
	return nil
}

func (r *PaneRepository) loadAllIDsFromDB() ([]string, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `SELECT id FROM panes ORDER BY title`
	start := time.Now()
	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("failed to query panes: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			r.logger.Database().Error("Failed to close rows in loadAllIDsFromDB", "error", err)
		}
	}()

	var paneIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("failed to scan pane ID: %w", err)
		}
		paneIDs = append(paneIDs, id)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("row iteration error: %w", err)
	}
	duration := time.Since(start)
	if duration > config.SlowQueryThreshold {
		r.logger.LogSlowQuery(query, duration, "system")
	}
	return paneIDs, nil
}

func (r *PaneRepository) loadFromDB(id string) (*content.PaneNode, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `SELECT id, title, slug, pane_type, created, changed, options_payload, is_context_pane, markdown_id FROM panes WHERE id = ?`
	start := time.Now()
	row := r.db.QueryRowContext(ctx, query, id)

	var pane content.PaneNode
	var paneType, optionsPayloadStr, createdStr string
	var markdownID, changed sql.NullString

	err := row.Scan(&pane.ID, &pane.Title, &pane.Slug, &paneType, &createdStr, &changed, &optionsPayloadStr, &pane.IsContextPane, &markdownID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to scan pane: %w", err)
	}

	pane.Created, err = time.Parse(time.RFC3339, createdStr)
	if err != nil {
		pane.Created, err = time.Parse("2006-01-02 15:04:05", createdStr)
		if err != nil {
			return nil, fmt.Errorf("failed to parse created timestamp: %w", err)
		}
	}
	if changed.Valid {
		if changedTime, err := time.Parse("2006-01-02 15:04:05", changed.String); err == nil {
			pane.Changed = &changedTime
		}
	}
	if err := json.Unmarshal([]byte(optionsPayloadStr), &pane.OptionsPayload); err != nil {
		return nil, fmt.Errorf("failed to parse options payload: %w", err)
	}
	if markdownID.Valid {
		pane.MarkdownID = &markdownID.String
		markdownBody, err := r.getMarkdownBody(markdownID.String)
		if err != nil {
			return nil, fmt.Errorf("failed to get markdown body: %w", err)
		}
		if markdownBody != "" {
			pane.MarkdownBody = &markdownBody
		}
	}
	r.extractPaneDataFromOptions(&pane)
	pane.NodeType = "Pane"
	duration := time.Since(start)
	if duration > config.SlowQueryThreshold {
		r.logger.LogSlowQuery(query, duration, "system")
	}
	return &pane, nil
}

func (r *PaneRepository) loadMultipleFromDB(ids []string) ([]*content.PaneNode, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	if len(ids) == 0 {
		return []*content.PaneNode{}, nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	query := `SELECT id, title, slug, pane_type, created, changed, options_payload, is_context_pane, markdown_id FROM panes WHERE id IN (` + strings.Join(placeholders, ",") + `)`
	start := time.Now()
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query panes: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			r.logger.Database().Error("Failed to close rows in loadMultipleFromDB", "error", err)
		}
	}()

	var panes []*content.PaneNode
	var markdownIDs []string
	paneMarkdownMap := make(map[string]string)

	for rows.Next() {
		var pane content.PaneNode
		var paneType, optionsPayloadStr, createdStr string
		var markdownID, changed sql.NullString

		err := rows.Scan(&pane.ID, &pane.Title, &pane.Slug, &paneType, &createdStr, &changed, &optionsPayloadStr, &pane.IsContextPane, &markdownID)
		if err != nil {
			return nil, fmt.Errorf("failed to scan pane: %w", err)
		}
		pane.Created, err = time.Parse(time.RFC3339, createdStr)
		if err != nil {
			pane.Created, err = time.Parse("2006-01-02 15:04:05", createdStr)
			if err != nil {
				return nil, fmt.Errorf("failed to parse created timestamp: %w", err)
			}
		}
		if changed.Valid {
			if changedTime, err := time.Parse("2006-01-02 15:04:05", changed.String); err == nil {
				pane.Changed = &changedTime
			}
		}
		if err := json.Unmarshal([]byte(optionsPayloadStr), &pane.OptionsPayload); err != nil {
			return nil, fmt.Errorf("failed to parse options payload: %w", err)
		}
		if markdownID.Valid {
			pane.MarkdownID = &markdownID.String
			markdownIDs = append(markdownIDs, markdownID.String)
			paneMarkdownMap[pane.ID] = markdownID.String
		}
		r.extractPaneDataFromOptions(&pane)
		pane.NodeType = "Pane"
		panes = append(panes, &pane)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("row iteration error: %w", err)
	}
	if len(markdownIDs) > 0 {
		markdownMap, err := r.loadMultipleMarkdownFromDB(markdownIDs)
		if err != nil {
			return nil, fmt.Errorf("failed to load markdown data: %w", err)
		}
		for _, pane := range panes {
			if markdownIDForPane, exists := paneMarkdownMap[pane.ID]; exists {
				if body, exists := markdownMap[markdownIDForPane]; exists {
					pane.MarkdownBody = &body
				}
			}
		}
	}
	duration := time.Since(start)
	if duration > config.SlowQueryThreshold {
		r.logger.LogSlowQuery(query, duration, "system")
	}
	return panes, nil
}

func (r *PaneRepository) getIDBySlugFromDB(slug string) (string, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `SELECT id FROM panes WHERE slug = ? LIMIT 1`
	start := time.Now()
	var id string
	err := r.db.QueryRowContext(ctx, query, slug).Scan(&id)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("failed to get pane by slug: %w", err)
	}
	duration := time.Since(start)
	if duration > config.SlowQueryThreshold {
		r.logger.LogSlowQuery(query, duration, "system")
	}
	return id, nil
}

func (r *PaneRepository) getMarkdownBody(id string) (string, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `SELECT body FROM markdowns WHERE id = ?`
	start := time.Now()
	var body string
	err := r.db.QueryRowContext(ctx, query, id).Scan(&body)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("failed to query markdown: %w", err)
	}
	duration := time.Since(start)
	if duration > config.SlowQueryThreshold {
		r.logger.LogSlowQuery(query, duration, "system")
	}
	return body, nil
}

func (r *PaneRepository) loadMultipleMarkdownFromDB(ids []string) (map[string]string, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	if len(ids) == 0 {
		return make(map[string]string), nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	query := `SELECT id, body FROM markdowns WHERE id IN (` + strings.Join(placeholders, ",") + `)`
	start := time.Now()
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query markdowns: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			r.logger.Database().Error("Failed to close rows in loadMultipleMarkdownFromDB", "error", err)
		}
	}()

	markdownMap := make(map[string]string)
	for rows.Next() {
		var id, body string
		if err := rows.Scan(&id, &body); err != nil {
			return nil, fmt.Errorf("failed to scan markdown: %w", err)
		}
		markdownMap[id] = body
	}
	duration := time.Since(start)
	if duration > config.SlowQueryThreshold {
		r.logger.LogSlowQuery(query, duration, "system")
	}
	return markdownMap, rows.Err()
}

func (r *PaneRepository) extractPaneDataFromOptions(pane *content.PaneNode) {
	if pane.OptionsPayload == nil {
		return
	}
	if bg, ok := pane.OptionsPayload["bgColour"].(string); ok {
		pane.BgColour = &bg
	}
	if target, ok := pane.OptionsPayload["codeHookTarget"].(string); ok {
		pane.CodeHookTarget = &target
	}
	if payload, ok := pane.OptionsPayload["codeHookPayload"].(map[string]any); ok {
		pane.CodeHookPayload = make(map[string]string)
		for k, v := range payload {
			if str, ok := v.(string); ok {
				pane.CodeHookPayload[k] = str
			}
		}
	}
	if astData, ok := pane.OptionsPayload["htmlAst"]; ok {
		bytes, _ := json.Marshal(astData)
		var htmlAst rendering.HTMLAST
		if err := json.Unmarshal(bytes, &htmlAst); err == nil {
			pane.HTMLAST = &htmlAst
		}
	}
	if decorative, ok := pane.OptionsPayload["isDecorative"].(bool); ok {
		pane.IsDecorative = decorative
	}
	if held, ok := pane.OptionsPayload["heldBeliefs"].(map[string]any); ok {
		pane.HeldBeliefs = make(map[string][]string)
		for k, v := range held {
			if arr, ok := v.([]any); ok {
				var strs []string
				for _, item := range arr {
					if str, ok := item.(string); ok {
						strs = append(strs, str)
					}
				}
				pane.HeldBeliefs[k] = strs
			}
		}
	}
	if withheld, ok := pane.OptionsPayload["withheldBeliefs"].(map[string]any); ok {
		pane.WithheldBeliefs = make(map[string][]string)
		for k, v := range withheld {
			if arr, ok := v.([]any); ok {
				var strs []string
				for _, item := range arr {
					if str, ok := item.(string); ok {
						strs = append(strs, str)
					}
				}
				pane.WithheldBeliefs[k] = strs
			}
		}
	}
}

// FindContext retrieves all panes marked as context panes for a specific tenant.
// UpdateSEO changes a context page's description and social image, whichever
// the update sends, and the pane's changed date, in one transaction. It writes
// nothing else of the pane. found is false when there is no such pane or it is
// not a context pane: only a context page has an address of its own to describe.
func (r *PaneRepository) UpdateSEO(tenantID, id string, update content.SEOUpdate, changed time.Time) (bool, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { // after the transaction, however it ended: a commit may land unanswered
		r.cache.InvalidatePane(tenantID, id)
		if err := tx.Rollback(); err != nil && err != sql.ErrTxDone {
			r.logger.Database().Error("failed to rollback transaction", "error", err, "paneId", id)
		}
	}()

	var isContext bool
	if err := tx.QueryRowContext(ctx, `SELECT is_context_pane FROM panes WHERE id = ?`, id).Scan(&isContext); err != nil {
		if err == sql.ErrNoRows {
			return false, nil
		}
		return false, fmt.Errorf("failed to read pane %s: %w", id, err)
	}
	if !isContext {
		return false, nil
	}

	if _, err := tx.ExecContext(ctx, `INSERT INTO pane_details (pane_id) VALUES (?) ON CONFLICT(pane_id) DO NOTHING`, id); err != nil {
		return false, fmt.Errorf("failed to make the pane's details row: %w", err)
	}
	if update.Description != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE pane_details SET description = ? WHERE pane_id = ?`, *update.Description, id); err != nil {
			return false, fmt.Errorf("failed to store the description: %w", err)
		}
	}
	if update.SocialImagePath != nil {
		var path any
		if *update.SocialImagePath != "" {
			path = *update.SocialImagePath
		}
		if _, err := tx.ExecContext(ctx, `UPDATE pane_details SET social_image_path = ? WHERE pane_id = ?`, path, id); err != nil {
			return false, fmt.Errorf("failed to store the social image: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE panes SET changed = ? WHERE id = ?`, changed, id); err != nil {
		return false, fmt.Errorf("failed to update the changed date: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("failed to commit: %w", err)
	}
	return true, nil
}

// FindDetails returns a pane's description and social image path, "" for each
// it does not have. It reads the database: a pane's details are not cached
// with the pane.
func (r *PaneRepository) FindDetails(_, id string) (string, string, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()
	var description string
	var path sql.NullString
	err := r.db.QueryRowContext(ctx, `SELECT description, social_image_path FROM pane_details WHERE pane_id = ?`, id).Scan(&description, &path)
	if err == sql.ErrNoRows {
		return "", "", nil
	}
	if err != nil {
		return "", "", fmt.Errorf("failed to read pane details: %w", err)
	}
	return description, path.String, nil
}

// FindMeta returns the rows of pane_meta for the given panes, by pane id and
// key. It reads the database every time: pane meta is never cached, and never
// put on the panes the other reads return.
func (r *PaneRepository) FindMeta(_ string, ids []string) (map[string]map[string]json.RawMessage, error) {
	result := make(map[string]map[string]json.RawMessage)
	if len(ids) == 0 {
		return result, nil
	}
	ctx, cancel := database.QueryContext()
	defer cancel()

	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	rows, err := r.db.QueryContext(ctx, `SELECT pane_id, key, value FROM pane_meta WHERE pane_id IN (`+strings.Join(placeholders, ",")+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query pane meta: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id, key, value string
		if err := rows.Scan(&id, &key, &value); err != nil {
			return nil, fmt.Errorf("failed to scan pane meta: %w", err)
		}
		if result[id] == nil {
			result[id] = make(map[string]json.RawMessage)
		}
		result[id][key] = json.RawMessage(value)
	}
	return result, rows.Err()
}

func (r *PaneRepository) FindContext(tenantID string) ([]*content.PaneNode, error) {
	allPanes, err := r.FindAll(tenantID)
	if err != nil {
		return nil, err
	}
	var contextPanes []*content.PaneNode
	for _, pane := range allPanes {
		if pane.IsContextPane {
			contextPanes = append(contextPanes, pane)
		}
	}
	return contextPanes, nil
}

// UpdateFilePaneRelationships updates file-pane relationships for multiple panes
func (r *PaneRepository) UpdateFilePaneRelationships(tenantID string, relationships map[string][]string) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	start := time.Now()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() {
		if err := tx.Rollback(); err != nil && err != sql.ErrTxDone {
			r.logger.Database().Error("Failed to rollback UpdateFilePaneRelationships transaction", "error", err)
		}
	}()

	var paneIDs, allFileIDs []string
	for paneID, fileIDs := range relationships {
		paneIDs = append(paneIDs, paneID)
		allFileIDs = append(allFileIDs, fileIDs...)
	}
	sort.Strings(paneIDs)
	sort.Strings(allFileIDs)
	if err := requireRows(ctx, tx, "panes", "pane", paneIDs); err != nil {
		return err
	}
	if err := requireRows(ctx, tx, "files", "file", allFileIDs); err != nil {
		return err
	}

	if len(paneIDs) > 0 {
		args := make([]any, len(paneIDs))
		for i, paneID := range paneIDs {
			args[i] = paneID
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM file_panes WHERE pane_id IN (?"+strings.Repeat(", ?", len(args)-1)+")", args...); err != nil {
			return fmt.Errorf("failed to delete existing file-pane relationships: %w", err)
		}
	}
	var links [][]any
	for _, paneID := range paneIDs {
		for _, fileID := range relationships[paneID] {
			links = append(links, []any{security.GenerateULID(), fileID, paneID})
		}
	}
	if err := database.InsertRows(ctx, tx, "file_panes", []string{"id", "file_id", "pane_id"}, links); err != nil {
		return fmt.Errorf("failed to insert file-pane relationships: %w", err)
	}

	err = tx.Commit()
	// What uses which file has changed. Whatever the answer: a write may land unanswered.
	for _, paneID := range paneIDs {
		r.cache.InvalidatePane(tenantID, paneID)
	}
	if err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	duration := time.Since(start)
	if duration > config.SlowQueryThreshold {
		r.logger.LogSlowQuery("BULK UPDATE file_panes", duration, tenantID)
	}

	return nil
}

// SearchMarkdownContent performs a full-text search across all markdown nodes and returns the IDs of matching content.
func (r *PaneRepository) SearchMarkdownContent(tenantID, searchTerm string) ([]string, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `SELECT id FROM markdowns WHERE body LIKE ?`
	start := time.Now()
	rows, err := r.db.QueryContext(ctx, query, "%"+searchTerm+"%")
	if err != nil {
		return nil, fmt.Errorf("failed to search markdown content: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			r.logger.Database().Error("Failed to close rows in SearchMarkdownContent", "error", err)
		}
	}()

	var markdownIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("failed to scan markdown ID: %w", err)
		}
		markdownIDs = append(markdownIDs, id)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("row iteration error during markdown search: %w", err)
	}
	duration := time.Since(start)
	if duration > config.SlowQueryThreshold {
		r.logger.LogSlowQuery(query, duration, tenantID)
	}
	return markdownIDs, nil
}

// FindPaneIDsByMarkdownIDs resolves a list of markdown node IDs to the IDs of the panes that contain them.
func (r *PaneRepository) FindPaneIDsByMarkdownIDs(tenantID string, markdownIDs []string) ([]string, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	if len(markdownIDs) == 0 {
		return []string{}, nil
	}
	placeholders := make([]string, len(markdownIDs))
	args := make([]any, len(markdownIDs))
	for i, id := range markdownIDs {
		placeholders[i] = "?"
		args[i] = id
	}
	query := `SELECT id FROM panes WHERE markdown_id IN (` + strings.Join(placeholders, ",") + `)`
	start := time.Now()
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query pane IDs by markdown IDs: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			r.logger.Database().Error("Failed to close rows in FindPaneIDsByMarkdownIDs", "error", err)
		}
	}()

	var paneIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("failed to scan pane ID: %w", err)
		}
		paneIDs = append(paneIDs, id)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("row iteration error during pane ID lookup: %w", err)
	}
	duration := time.Since(start)
	if duration > config.SlowQueryThreshold {
		r.logger.LogSlowQuery(query, duration, tenantID)
	}
	return paneIDs, nil
}

// SearchContent finds panes by their text. A pane a visitor cannot open, one that is on no
// page and is not a context pane, is left out.
func (r *PaneRepository) SearchContent(_, term string) ([]repositories.FTSResult, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	// Drafts are left out here and not from the answer: they would use up its ten places.
	match := fts.BuildMatchQuery(term)
	if match == "" {
		return nil, nil
	}
	query := `SELECT pane_id, rank, snippet(pane_content_fts, 1, '>>>', '<<<', '...', 1) FROM pane_content_fts WHERE content MATCH ? AND pane_id IN (SELECT id FROM panes WHERE is_context_pane = 1 UNION SELECT sp.pane_id FROM storyfragment_panes sp JOIN storyfragments sf ON sf.id = sp.storyfragment_id WHERE sf.is_published = 1) ORDER BY rank LIMIT 10`
	rows, err := r.db.QueryContext(ctx, query, match)
	if err != nil {
		return nil, fmt.Errorf("failed to search pane content: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			r.logger.Database().Error("Failed to close rows in SearchContent", "error", err)
		}
	}()

	var results []repositories.FTSResult
	for rows.Next() {
		var res repositories.FTSResult
		if err := rows.Scan(&res.ID, &res.Relevance, &res.Term); err != nil {
			return nil, fmt.Errorf("failed to scan pane content search result: %w", err)
		}
		results = append(results, res)
	}
	return results, rows.Err()
}

// FindPaneContextStatus checks a list of pane IDs and returns a map indicating which are context panes.
func (r *PaneRepository) FindPaneContextStatus(_ string, paneIDs []string) (map[string]bool, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	if len(paneIDs) == 0 {
		return make(map[string]bool), nil
	}

	placeholders := make([]string, len(paneIDs))
	args := make([]any, len(paneIDs))
	for i, id := range paneIDs {
		placeholders[i] = "?"
		args[i] = id
	}

	query := `SELECT id, is_context_pane FROM panes WHERE id IN (` + strings.Join(placeholders, ",") + `)`
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query pane context status: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			r.logger.Database().Error("Failed to close rows in FindPaneContextStatus", "error", err)
		}
	}()

	statusMap := make(map[string]bool)
	for rows.Next() {
		var id string
		var isContext bool
		if err := rows.Scan(&id, &isContext); err != nil {
			return nil, fmt.Errorf("failed to scan pane context status: %w", err)
		}
		statusMap[id] = isContext
	}
	return statusMap, rows.Err()
}

// DeleteMany removes panes within a single transaction, children first: the rows that
// place them on pages, their file relationships and search rows, the panes, and then
// the markdown the panes pointed at. A pane that is on a page leaves that page.
func (r *PaneRepository) DeleteMany(tenantID string, ids []string) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	if len(ids) == 0 {
		return nil
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() {
		if err := tx.Rollback(); err != nil && err != sql.ErrTxDone {
			r.logger.Database().Error("failed to rollback transaction", "error", err)
		}
	}()

	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	inClause := strings.Join(placeholders, ",")

	markdownIDs, err := paneMarkdownIDs(ctx, tx, inClause, args)
	if err != nil {
		return err
	}

	query := fmt.Sprintf("DELETE FROM storyfragment_panes WHERE pane_id IN (%s)", inClause)
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("failed to delete page relationships: %w", err)
	}

	query = fmt.Sprintf("DELETE FROM file_panes WHERE pane_id IN (%s)", inClause)
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("failed to delete file relationships: %w", err)
	}

	query = fmt.Sprintf("DELETE FROM pane_meta WHERE pane_id IN (%s)", inClause)
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("failed to delete pane meta: %w", err)
	}

	query = fmt.Sprintf("DELETE FROM pane_details WHERE pane_id IN (%s)", inClause)
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("failed to delete pane details: %w", err)
	}

	if err := r.ftsService.DeletePaneContents(ctx, tx, ids); err != nil {
		r.logger.System().Warn("Failed to delete pane FTS content", "error", err, "paneIds", ids)
	}

	query = fmt.Sprintf("DELETE FROM panes WHERE id IN (%s)", inClause)
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("failed to delete panes: %w", err)
	}

	if len(markdownIDs) > 0 {
		markdownPlaceholders := make([]string, len(markdownIDs))
		markdownArgs := make([]any, len(markdownIDs))
		for i, id := range markdownIDs {
			markdownPlaceholders[i] = "?"
			markdownArgs[i] = id
		}
		query = fmt.Sprintf("DELETE FROM markdowns WHERE id IN (%s)", strings.Join(markdownPlaceholders, ","))
		if _, err := tx.ExecContext(ctx, query, markdownArgs...); err != nil {
			return fmt.Errorf("failed to delete markdowns: %w", err)
		}
	}

	err = tx.Commit()
	r.cache.InvalidateDeletedPanes(tenantID, ids) // whatever the answer: a write may land unanswered
	if err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	return nil
}

// paneMarkdownIDs reads the markdown ids of the panes named by inClause.
func paneMarkdownIDs(ctx context.Context, tx *sql.Tx, inClause string, args []any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, fmt.Sprintf("SELECT markdown_id FROM panes WHERE id IN (%s) AND markdown_id IS NOT NULL", inClause), args...)
	if err != nil {
		return nil, fmt.Errorf("failed to read markdown ids: %w", err)
	}
	defer rows.Close()

	var markdownIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("failed to scan markdown id: %w", err)
		}
		markdownIDs = append(markdownIDs, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read markdown ids: %w", err)
	}
	return markdownIDs, nil
}
