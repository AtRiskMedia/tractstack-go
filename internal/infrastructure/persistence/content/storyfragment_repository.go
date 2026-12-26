// Package content provides storyfragments repository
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
	"github.com/AtRiskMedia/tractstack-go/internal/domain/repositories"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/interfaces"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/fts"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// StoryFragmentRepository handles the persistence, retrieval, and indexing of story fragments.
type StoryFragmentRepository struct {
	db         *sql.DB
	cache      interfaces.ContentCache
	logger     *logging.ChanneledLogger
	ftsService *fts.Service
}

// NewStoryFragmentRepository creates a new instance of the StoryFragmentRepository.
func NewStoryFragmentRepository(db *sql.DB, cache interfaces.ContentCache, logger *logging.ChanneledLogger, ftsService *fts.Service) *StoryFragmentRepository {
	return &StoryFragmentRepository{
		db:         db,
		cache:      cache,
		logger:     logger,
		ftsService: ftsService,
	}
}

// FindByID retrieves a story fragment by its unique identifier.
func (r *StoryFragmentRepository) FindByID(tenantID, id string) (*content.StoryFragmentNode, error) {
	if storyFragment, found := r.cache.GetStoryFragment(tenantID, id); found {
		return storyFragment, nil
	}

	since := r.cache.ContentVersion(tenantID)
	storyFragment, err := r.loadFromDB(id)
	if err != nil {
		return nil, err
	}
	if storyFragment == nil {
		return nil, nil
	}

	r.cache.SetStoryFragment(tenantID, storyFragment, since)
	return storyFragment, nil
}

// FindBySlug retrieves a story fragment by its URL-friendly slug.
func (r *StoryFragmentRepository) FindBySlug(tenantID, slug string) (*content.StoryFragmentNode, error) {
	if id, found := r.cache.GetContentBySlug(tenantID, "page:"+slug); found {
		return r.FindByID(tenantID, id)
	}
	since := r.cache.ContentVersion(tenantID)
	id, err := r.getIDBySlugFromDB(slug)
	if err != nil {
		return nil, err
	}
	if id == "" {
		return nil, nil
	}
	r.cache.SetPageSlug(tenantID, slug, id, since)

	return r.FindByID(tenantID, id)
}

// FindByTractStackID retrieves all story fragments associated with a specific TractStack.
func (r *StoryFragmentRepository) FindByTractStackID(tenantID, tractStackID string) ([]*content.StoryFragmentNode, error) {
	ids, err := r.getIDsByTractStackFromDB(tractStackID)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return []*content.StoryFragmentNode{}, nil
	}
	return r.FindByIDs(tenantID, ids)
}

// FindAll retrieves all storyfragments for a tenant, employing a cache-first strategy.
func (r *StoryFragmentRepository) FindAll(tenantID string) ([]*content.StoryFragmentNode, error) {
	// 1. Check cache for the master list of IDs first.
	if ids, found := r.cache.GetAllStoryFragmentIDs(tenantID); found {
		return r.FindByIDs(tenantID, ids)
	}

	// --- CACHE MISS FALLBACK ---
	// 2. Load all IDs from the database.
	since := r.cache.ContentVersion(tenantID)
	ids, err := r.loadAllIDsFromDB()
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return []*content.StoryFragmentNode{}, nil
	}

	// 3. Set the master ID list in the cache immediately.
	r.cache.SetAllStoryFragmentIDs(tenantID, ids, since)

	// 4. Use the robust FindByIDs method to load the actual objects.
	return r.FindByIDs(tenantID, ids)
}

// FindByIDs retrieves multiple story fragments using a slice of IDs.
func (r *StoryFragmentRepository) FindByIDs(tenantID string, ids []string) ([]*content.StoryFragmentNode, error) {
	var result []*content.StoryFragmentNode
	var missingIDs []string

	for _, id := range ids {
		if storyFragment, found := r.cache.GetStoryFragment(tenantID, id); found {
			result = append(result, storyFragment)
		} else {
			missingIDs = append(missingIDs, id)
		}
	}

	if len(missingIDs) > 0 {
		since := r.cache.ContentVersion(tenantID)
		missingStoryFragments, err := r.loadMultipleFromDB(missingIDs)
		if err != nil {
			return nil, err
		}

		for _, storyFragment := range missingStoryFragments {
			r.cache.SetStoryFragment(tenantID, storyFragment, since)
			result = append(result, storyFragment)
		}
	}

	return result, nil
}

// StoreWithPanes creates a page with its panes in one transaction. page.IsPublished says
// whether it is public at once; the service decides that, never the request.
func (r *StoryFragmentRepository) StoreWithPanes(tenantID string, page *content.StoryFragmentNode) error {
	return r.savePage(tenantID, page.ID, func(ctx context.Context, tx *sql.Tx) error {
		if err := requirePageParents(ctx, tx, page); err != nil {
			return err
		}
		query := `INSERT INTO storyfragments (id, title, slug, tractstack_id, menu_id, tailwind_background_colour, social_image_path, created, changed, is_published) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
		if _, err := tx.ExecContext(ctx, query, page.ID, page.Title, page.Slug, page.TractStackID, page.MenuID, page.TailwindBgColour, page.SocialImagePath, page.Created, page.Changed, page.IsPublished); err != nil {
			return fmt.Errorf("failed to insert storyfragment: %w", err)
		}
		r.indexPage(ctx, tx, page, "")
		return replacePanes(ctx, tx, page.ID, page.PaneIDs)
	})
}

// UpdateComplete updates a page, its panes and, where they are given, its topics,
// description and meta, in one transaction. page.Meta holds only the keys to change.
func (r *StoryFragmentRepository) UpdateComplete(tenantID string, page *content.StoryFragmentNode, topics []string, description *string) error {
	// The video a story record links to this page, once the save has written it.
	linkedVideo := ""
	err := r.savePage(tenantID, page.ID, func(ctx context.Context, tx *sql.Tx) error {
		if err := requirePageParents(ctx, tx, page); err != nil {
			return err
		}
		query := `UPDATE storyfragments SET title = ?, slug = ?, tractstack_id = ?, menu_id = ?, tailwind_background_colour = ?, social_image_path = ?, changed = ? WHERE id = ?`
		if _, err := tx.ExecContext(ctx, query, page.Title, page.Slug, page.TractStackID, page.MenuID, page.TailwindBgColour, page.SocialImagePath, page.Changed, page.ID); err != nil {
			return fmt.Errorf("failed to update storyfragment: %w", err)
		}
		if err := replacePanes(ctx, tx, page.ID, page.PaneIDs); err != nil {
			return err
		}
		if topics != nil {
			if err := replaceTopics(ctx, tx, page.ID, topics); err != nil {
				return err
			}
		}

		var indexed string
		if description != nil {
			indexed = *description
			if _, err := tx.ExecContext(ctx, `INSERT INTO storyfragment_details (storyfragment_id, description) VALUES (?, ?) ON CONFLICT(storyfragment_id) DO UPDATE SET description = excluded.description`, page.ID, indexed); err != nil {
				return fmt.Errorf("failed to upsert description: %w", err)
			}
		} else if err := tx.QueryRowContext(ctx, `SELECT description FROM storyfragment_details WHERE storyfragment_id = ?`, page.ID).Scan(&indexed); err != nil && err != sql.ErrNoRows {
			return fmt.Errorf("failed to query existing description for fts update: %w", err)
		}
		if err := writeMeta(ctx, tx, page.ID, page.Meta); err != nil {
			return err
		}
		videoID, err := linkStoryVideo(ctx, tx, page)
		if err != nil {
			return err
		}
		linkedVideo = videoID
		r.indexPage(ctx, tx, page, indexed)
		return nil
	})
	if linkedVideo != "" {
		r.cache.InvalidateResourceFields(tenantID, linkedVideo) // whatever the answer: a write may land unanswered
	}
	return err
}

// UpdateSEO changes a page's description, topics and social image, whichever
// the update sends, and the page's changed date, in one transaction. It writes
// nothing else: the page's title, slug, menu, colour, meta and list of panes
// are as they were. The whole-page save replaces a page's panes with what it
// is sent, so a screen that edits only these fields must not use it.
func (r *StoryFragmentRepository) UpdateSEO(tenantID, id string, update content.SEOUpdate, changed time.Time) (bool, error) {
	found := false
	err := r.savePage(tenantID, id, func(ctx context.Context, tx *sql.Tx) error {
		var title string
		if err := tx.QueryRowContext(ctx, `SELECT title FROM storyfragments WHERE id = ?`, id).Scan(&title); err != nil {
			if err == sql.ErrNoRows {
				return nil
			}
			return fmt.Errorf("failed to read storyfragment %s: %w", id, err)
		}
		found = true

		if update.SocialImagePath != nil {
			var path any
			if *update.SocialImagePath != "" {
				path = *update.SocialImagePath
			}
			if _, err := tx.ExecContext(ctx, `UPDATE storyfragments SET social_image_path = ?, changed = ? WHERE id = ?`, path, changed, id); err != nil {
				return fmt.Errorf("failed to update the social image: %w", err)
			}
		} else if _, err := tx.ExecContext(ctx, `UPDATE storyfragments SET changed = ? WHERE id = ?`, changed, id); err != nil {
			return fmt.Errorf("failed to update the changed date: %w", err)
		}

		if update.Topics != nil {
			if err := replaceTopics(ctx, tx, id, *update.Topics); err != nil {
				return err
			}
		}

		if update.Description != nil {
			if _, err := tx.ExecContext(ctx, `INSERT INTO storyfragment_details (storyfragment_id, description) VALUES (?, ?) ON CONFLICT(storyfragment_id) DO UPDATE SET description = excluded.description`, id, *update.Description); err != nil {
				return fmt.Errorf("failed to upsert description: %w", err)
			}
			// The page's search row is its title and its description.
			r.indexPage(ctx, tx, &content.StoryFragmentNode{ID: id, Title: title}, *update.Description)
		}
		return nil
	})
	return found, err
}

// SetPublished publishes a page or makes it a draft again, and writes nothing else but
// its changed date, so that a page enters the feed when it is published. found is false
// when there is no such page.
func (r *StoryFragmentRepository) SetPublished(tenantID, id string, published bool, changed time.Time) (bool, error) {
	found := false
	err := r.savePage(tenantID, id, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE storyfragments SET is_published = ?, changed = ? WHERE id = ?`, published, changed, id)
		if err != nil {
			return fmt.Errorf("failed to set whether storyfragment %s is published: %w", id, err)
		}
		rows, err := result.RowsAffected()
		found = rows > 0
		return err
	})
	return found, err
}

// storyVideoCategory is the resource category a story record's video must have.
const storyVideoCategory = "bunny-video"

// linkStoryVideo records this page on the video its story record names, in the
// page's own transaction: a page that stores a story record and the link to it
// land together or not at all. It returns the video's id, or "" when the save
// stores no story record. A record that names no video, or a resource that is
// not a video, fails the save.
func linkStoryVideo(ctx context.Context, tx *sql.Tx, page *content.StoryFragmentNode) (string, error) {
	videoID, stored, err := content.StoryVideoResourceID(page.Meta)
	if err != nil || !stored {
		return "", err
	}
	if videoID == "" {
		return "", &repositories.MissingReferenceError{Kind: "video", IDs: []string{"(none named in the story record)"}}
	}
	result, err := tx.ExecContext(ctx,
		`UPDATE resources SET options_payload = json_set(options_payload, '$.pageStoryFragmentId', ?) WHERE id = ? AND category_slug = ?`,
		page.ID, videoID, storyVideoCategory)
	if err != nil {
		return "", fmt.Errorf("failed to link the page to its video: %w", err)
	}
	if affected, err := result.RowsAffected(); err == nil && affected == 0 {
		return "", &repositories.MissingReferenceError{Kind: "video", IDs: []string{videoID}}
	}
	return videoID, nil
}

// savePage runs write in one transaction and drops the cached page once it is committed.
func (r *StoryFragmentRepository) savePage(tenantID, id string, write func(ctx context.Context, tx *sql.Tx) error) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction for storyfragment %s: %w", id, err)
	}
	defer func() {
		if err := tx.Rollback(); err != nil && err != sql.ErrTxDone {
			r.logger.Database().Error("failed to rollback transaction for storyfragment", "error", err, "storyFragmentId", id)
		}
	}()

	if err := write(ctx, tx); err != nil {
		return err
	}
	err = tx.Commit()
	r.cache.InvalidateStoryFragment(tenantID, id) // whatever the answer: a write may land unanswered
	if err != nil {
		return fmt.Errorf("failed to commit transaction for storyfragment %s: %w", id, err)
	}
	return nil
}

// indexPage replaces the page's search row. A failed search row does not fail the save.
func (r *StoryFragmentRepository) indexPage(ctx context.Context, tx *sql.Tx, page *content.StoryFragmentNode, description string) {
	if err := r.ftsService.IndexStoryFragmentMetadata(ctx, tx, page.ID, page.Title, description); err != nil {
		r.logger.System().Warn("Failed to index storyfragment metadata", "error", err, "storyFragmentId", page.ID)
	}
}

// requirePageParents checks that the tractstack and the menu a page names exist.
func requirePageParents(ctx context.Context, tx *sql.Tx, storyFragment *content.StoryFragmentNode) error {
	if err := requireRows(ctx, tx, "tractstacks", "tractstack", []string{storyFragment.TractStackID}); err != nil {
		return err
	}
	if storyFragment.MenuID != nil {
		if err := requireRows(ctx, tx, "menus", "menu", []string{*storyFragment.MenuID}); err != nil {
			return err
		}
	}
	return nil
}

// Delete removes a story fragment and its associated data from the persistence layer.
func (r *StoryFragmentRepository) Delete(tenantID, id string) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() {
		if err := tx.Rollback(); err != nil && err != sql.ErrTxDone {
			r.logger.Database().Error("Failed to rollback transaction", "error", err)
		}
	}()

	start := time.Now()
	r.logger.Database().Debug("Executing storyfragment delete with cleanup", "id", id)

	// Delete related data first (to handle foreign key constraints)

	// 1. Delete pane relationships
	_, err = tx.ExecContext(ctx, "DELETE FROM storyfragment_panes WHERE storyfragment_id = ?", id)
	if err != nil {
		return fmt.Errorf("failed to delete pane relationships: %w", err)
	}

	// 2. Delete topic relationships
	_, err = tx.ExecContext(ctx, "DELETE FROM storyfragment_has_topic WHERE storyfragment_id = ?", id)
	if err != nil {
		return fmt.Errorf("failed to delete topic relationships: %w", err)
	}

	// 3. Delete description details
	_, err = tx.ExecContext(ctx, "DELETE FROM storyfragment_details WHERE storyfragment_id = ?", id)
	if err != nil {
		return fmt.Errorf("failed to delete description details: %w", err)
	}

	// 4. Delete the page's meta rows
	_, err = tx.ExecContext(ctx, "DELETE FROM storyfragment_meta WHERE storyfragment_id = ?", id)
	if err != nil {
		return fmt.Errorf("failed to delete page meta: %w", err)
	}

	// 5. Finally delete the main storyfragment record
	_, err = tx.ExecContext(ctx, "DELETE FROM storyfragments WHERE id = ?", id)
	if err != nil {
		r.logger.Database().Error("Storyfragment delete failed", "error", err.Error(), "id", id)
		return fmt.Errorf("failed to delete storyfragment: %w", err)
	}

	// 6. Delete from FTS index
	if _, err = tx.ExecContext(ctx, "DELETE FROM storyfragment_metadata_fts WHERE storyfragment_id = ?", id); err != nil {
		return fmt.Errorf("failed to delete storyfragment fts metadata: %w", err)
	}

	err = tx.Commit()
	r.cache.InvalidateStoryFragment(tenantID, id) // whatever the answer: a write may land unanswered
	if err != nil {
		return fmt.Errorf("failed to commit delete transaction: %w", err)
	}

	r.logger.Database().Info("Storyfragment delete completed", "id", id, "duration", time.Since(start))
	duration := time.Since(start)
	if duration > config.SlowQueryThreshold {
		r.logger.LogSlowQuery("DELETE storyfragment with cleanup", duration, tenantID)
	}
	return nil
}

func (r *StoryFragmentRepository) loadAllIDsFromDB() ([]string, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `SELECT id FROM storyfragments ORDER BY title`

	start := time.Now()
	r.logger.Database().Debug("Loading all storyfragment IDs from database")

	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		r.logger.Database().Error("Failed to query storyfragment IDs", "error", err.Error())
		return nil, fmt.Errorf("failed to query storyfragments: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			r.logger.Database().Error("Failed to close rows in loadAllIDsFromDB", "error", err)
		}
	}()

	var storyFragmentIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("failed to scan storyfragment ID: %w", err)
		}
		storyFragmentIDs = append(storyFragmentIDs, id)
	}

	r.logger.Database().Info("Loaded storyfragment IDs from database", "count", len(storyFragmentIDs), "duration", time.Since(start))
	duration := time.Since(start)
	if duration > config.SlowQueryThreshold {
		r.logger.LogSlowQuery(query, duration, "system")
	}
	return storyFragmentIDs, rows.Err()
}

func (r *StoryFragmentRepository) loadFromDB(id string) (*content.StoryFragmentNode, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `SELECT id, title, slug, tractstack_id, menu_id, tailwind_background_colour, 
              social_image_path, created, changed, is_published 
              FROM storyfragments WHERE id = ?`

	start := time.Now()
	r.logger.Database().Debug("Loading storyfragment from database", "id", id)

	row := r.db.QueryRowContext(ctx, query, id)

	var sf content.StoryFragmentNode
	var menuID, tailwindBg, socialImage, changed sql.NullString
	var createdStr string

	err := row.Scan(&sf.ID, &sf.Title, &sf.Slug, &sf.TractStackID, &menuID,
		&tailwindBg, &socialImage, &createdStr, &changed, &sf.IsPublished)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		r.logger.Database().Error("Failed to scan storyfragment", "error", err.Error(), "id", id)
		return nil, fmt.Errorf("failed to scan storyfragment: %w", err)
	}

	sf.Created, err = time.Parse(time.RFC3339, createdStr)
	if err != nil {
		sf.Created, err = time.Parse("2006-01-02 15:04:05", createdStr)
		if err != nil {
			return nil, fmt.Errorf("failed to parse created timestamp: %w", err)
		}
	}
	if changed.Valid {
		if changedTime, err := time.Parse("2006-01-02 15:04:05", changed.String); err == nil {
			sf.Changed = &changedTime
		}
	}

	if menuID.Valid {
		sf.MenuID = &menuID.String
	}
	if tailwindBg.Valid {
		sf.TailwindBgColour = &tailwindBg.String
	}
	if socialImage.Valid {
		sf.SocialImagePath = &socialImage.String
	}

	paneIDs, err := r.getPaneIDsForStoryFragment(id)
	if err != nil {
		return nil, fmt.Errorf("failed to get pane relationships: %w", err)
	}
	sf.PaneIDs = paneIDs

	meta, err := r.loadMeta([]string{id})
	if err != nil {
		return nil, fmt.Errorf("failed to get page meta: %w", err)
	}
	sf.Meta = meta[id]

	sf.NodeType = "StoryFragment"

	r.logger.Database().Info("Storyfragment loaded from database", "id", id, "duration", time.Since(start))
	duration := time.Since(start)
	if duration > config.SlowQueryThreshold {
		r.logger.LogSlowQuery(query, duration, "system")
	}
	return &sf, nil
}

func (r *StoryFragmentRepository) loadMultipleFromDB(ids []string) ([]*content.StoryFragmentNode, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	if len(ids) == 0 {
		return []*content.StoryFragmentNode{}, nil
	}

	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}

	query := `SELECT id, title, slug, tractstack_id, menu_id, tailwind_background_colour, 
              social_image_path, created, changed, is_published 
              FROM storyfragments WHERE id IN (` + strings.Join(placeholders, ",") + `)`

	start := time.Now()
	r.logger.Database().Debug("Loading multiple storyfragments from database", "count", len(ids))

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		r.logger.Database().Error("Failed to query multiple storyfragments", "error", err.Error(), "count", len(ids))
		return nil, fmt.Errorf("failed to query storyfragments: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			r.logger.Database().Error("Failed to close rows in loadMultipleFromDB", "error", err)
		}
	}()

	var storyFragments []*content.StoryFragmentNode
	var sfIDs []string

	for rows.Next() {
		var sf content.StoryFragmentNode
		var menuID, tailwindBg, socialImage, changed sql.NullString
		var createdStr string

		err := rows.Scan(&sf.ID, &sf.Title, &sf.Slug, &sf.TractStackID, &menuID,
			&tailwindBg, &socialImage, &createdStr, &changed, &sf.IsPublished)
		if err != nil {
			return nil, fmt.Errorf("failed to scan storyfragment: %w", err)
		}

		sf.Created, err = time.Parse(time.RFC3339, createdStr)
		if err != nil {
			sf.Created, err = time.Parse("2006-01-02 15:04:05", createdStr)
			if err != nil {
				return nil, fmt.Errorf("failed to parse created timestamp: %w", err)
			}
		}
		if changed.Valid {
			if changedTime, err := time.Parse("2006-01-02 15:04:05", changed.String); err == nil {
				sf.Changed = &changedTime
			}
		}

		if menuID.Valid {
			sf.MenuID = &menuID.String
		}
		if tailwindBg.Valid {
			sf.TailwindBgColour = &tailwindBg.String
		}
		if socialImage.Valid {
			sf.SocialImagePath = &socialImage.String
		}

		sf.NodeType = "StoryFragment"
		storyFragments = append(storyFragments, &sf)
		sfIDs = append(sfIDs, sf.ID)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("row iteration error: %w", err)
	}

	allPaneRelationships, err := r.getAllPaneRelationships(sfIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to get pane relationships: %w", err)
	}

	allMeta, err := r.loadMeta(sfIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to get page meta: %w", err)
	}

	for _, sf := range storyFragments {
		if paneIDs, exists := allPaneRelationships[sf.ID]; exists {
			sf.PaneIDs = paneIDs
		} else {
			sf.PaneIDs = make([]string, 0)
		}
		sf.Meta = allMeta[sf.ID]
	}

	r.logger.Database().Info("Multiple storyfragments loaded from database", "requested", len(ids), "loaded", len(storyFragments), "duration", time.Since(start))
	duration := time.Since(start)
	if duration > config.SlowQueryThreshold {
		r.logger.LogSlowQuery(query, duration, "system")
	}
	return storyFragments, nil
}

func (r *StoryFragmentRepository) getIDBySlugFromDB(slug string) (string, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `SELECT id FROM storyfragments WHERE slug = ?`

	start := time.Now()
	r.logger.Database().Debug("Loading storyfragment ID by slug from database", "slug", slug)

	var id string
	err := r.db.QueryRowContext(ctx, query, slug).Scan(&id)
	if err == sql.ErrNoRows {
		r.logger.Database().Debug("Storyfragment not found by slug", "slug", slug)
		return "", nil
	}
	if err != nil {
		r.logger.Database().Error("Failed to query storyfragment by slug", "error", err.Error(), "slug", slug)
		return "", fmt.Errorf("failed to query storyfragment by slug: %w", err)
	}

	r.logger.Database().Info("Storyfragment ID loaded by slug", "slug", slug, "id", id, "duration", time.Since(start))
	duration := time.Since(start)
	if duration > config.SlowQueryThreshold {
		r.logger.LogSlowQuery(query, duration, "system")
	}
	return id, nil
}

func (r *StoryFragmentRepository) getIDsByTractStackFromDB(tractStackID string) ([]string, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `SELECT id FROM storyfragments WHERE tractstack_id = ? ORDER BY title`

	start := time.Now()
	r.logger.Database().Debug("Loading storyfragment IDs by tractstack from database", "tractStackID", tractStackID)

	rows, err := r.db.QueryContext(ctx, query, tractStackID)
	if err != nil {
		r.logger.Database().Error("Failed to query storyfragments by tractstack", "error", err.Error(), "tractStackID", tractStackID)
		return nil, fmt.Errorf("failed to query storyfragments by tractstack: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			r.logger.Database().Error("Failed to close rows in getIDsByTractStackFromDB", "error", err)
		}
	}()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("failed to scan storyfragment ID: %w", err)
		}
		ids = append(ids, id)
	}

	r.logger.Database().Info("Storyfragment IDs loaded by tractstack", "tractStackID", tractStackID, "count", len(ids), "duration", time.Since(start))
	duration := time.Since(start)
	if duration > config.SlowQueryThreshold {
		r.logger.LogSlowQuery(query, duration, "system")
	}
	return ids, rows.Err()
}

func (r *StoryFragmentRepository) getPaneIDsForStoryFragment(storyFragmentID string) ([]string, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `SELECT pane_id FROM storyfragment_panes WHERE storyfragment_id = ? ORDER BY weight`

	start := time.Now()
	r.logger.Database().Debug("Loading pane relationships for storyfragment", "storyFragmentID", storyFragmentID)

	rows, err := r.db.QueryContext(ctx, query, storyFragmentID)
	if err != nil {
		r.logger.Database().Error("Failed to query pane relationships", "error", err.Error(), "storyFragmentID", storyFragmentID)
		return nil, fmt.Errorf("failed to query pane relationships: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			r.logger.Database().Error("Failed to close rows in getPaneIDsForStoryFragment", "error", err)
		}
	}()

	paneIDs := make([]string, 0)
	for rows.Next() {
		var paneID string
		if err := rows.Scan(&paneID); err != nil {
			return nil, fmt.Errorf("failed to scan pane ID: %w", err)
		}
		paneIDs = append(paneIDs, paneID)
	}

	r.logger.Database().Info("Pane relationships loaded for storyfragment", "storyFragmentID", storyFragmentID, "paneCount", len(paneIDs), "duration", time.Since(start))
	duration := time.Since(start)
	if duration > config.SlowQueryThreshold {
		r.logger.LogSlowQuery(query, duration, "system")
	}
	return paneIDs, rows.Err()
}

func (r *StoryFragmentRepository) getAllPaneRelationships(storyFragmentIDs []string) (map[string][]string, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	if len(storyFragmentIDs) == 0 {
		return make(map[string][]string), nil
	}

	placeholders := make([]string, len(storyFragmentIDs))
	args := make([]any, len(storyFragmentIDs))
	for i, id := range storyFragmentIDs {
		placeholders[i] = "?"
		args[i] = id
	}

	query := `SELECT storyfragment_id, pane_id FROM storyfragment_panes 
              WHERE storyfragment_id IN (` + strings.Join(placeholders, ",") + `) ORDER BY weight`

	start := time.Now()
	r.logger.Database().Debug("Loading all pane relationships", "storyFragmentCount", len(storyFragmentIDs))

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		r.logger.Database().Error("Failed to query all pane relationships", "error", err.Error(), "storyFragmentCount", len(storyFragmentIDs))
		return nil, fmt.Errorf("failed to query pane relationships: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			r.logger.Database().Error("Failed to close rows in getAllPaneRelationships", "error", err)
		}
	}()

	relationships := make(map[string][]string)
	for rows.Next() {
		var storyFragmentID, paneID string
		if err := rows.Scan(&storyFragmentID, &paneID); err != nil {
			return nil, fmt.Errorf("failed to scan pane relationship: %w", err)
		}
		relationships[storyFragmentID] = append(relationships[storyFragmentID], paneID)
	}

	r.logger.Database().Info("All pane relationships loaded", "storyFragmentCount", len(storyFragmentIDs), "relationshipCount", len(relationships), "duration", time.Since(start))
	duration := time.Since(start)
	if duration > config.SlowQueryThreshold {
		r.logger.LogSlowQuery(query, duration, "system")
	}
	return relationships, rows.Err()
}

// replacePanes places exactly paneIDs on a page, in their order.
// loadMeta returns the meta rows of the given pages, by page and key, in one
// request. A page with no rows is not in the result.
func (r *StoryFragmentRepository) loadMeta(storyFragmentIDs []string) (map[string]map[string]json.RawMessage, error) {
	result := make(map[string]map[string]json.RawMessage)
	if len(storyFragmentIDs) == 0 {
		return result, nil
	}

	ctx, cancel := database.QueryContext()
	defer cancel()

	placeholders := make([]string, len(storyFragmentIDs))
	args := make([]any, len(storyFragmentIDs))
	for i, id := range storyFragmentIDs {
		placeholders[i] = "?"
		args[i] = id
	}
	query := `SELECT storyfragment_id, key, value FROM storyfragment_meta WHERE storyfragment_id IN (` + strings.Join(placeholders, ",") + `)`

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query page meta: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id, key, value string
		if err := rows.Scan(&id, &key, &value); err != nil {
			return nil, fmt.Errorf("failed to scan page meta: %w", err)
		}
		if result[id] == nil {
			result[id] = make(map[string]json.RawMessage)
		}
		result[id][key] = json.RawMessage(value)
	}
	return result, rows.Err()
}

// writeMeta applies the meta sent with a page save: a JSON null deletes its
// key, any other value replaces it, and keys that were not sent stay as they
// are. It makes at most two requests, and none when no meta was sent.
func writeMeta(ctx context.Context, tx *sql.Tx, storyFragmentID string, meta map[string]json.RawMessage) error {
	return writeMetaRows(ctx, tx, "storyfragment_meta", "storyfragment_id", storyFragmentID, meta)
}

// writeMetaRows is writeMeta for either meta table: storyfragment_meta or
// pane_meta. table and ownerColumn are written by the caller, never by a request.
func writeMetaRows(ctx context.Context, tx *sql.Tx, table, ownerColumn, ownerID string, meta map[string]json.RawMessage) error {
	if len(meta) == 0 {
		return nil
	}
	keys := make([]string, 0, len(meta))
	for key := range meta {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	var removed, stored []string
	for _, key := range keys {
		if content.MetaValueIsNull(meta[key]) {
			removed = append(removed, key)
		} else {
			stored = append(stored, key)
		}
	}

	if len(removed) > 0 {
		args := []any{ownerID}
		for _, key := range removed {
			args = append(args, key)
		}
		query := `DELETE FROM ` + table + ` WHERE ` + ownerColumn + ` = ? AND key IN (?` + strings.Repeat(", ?", len(removed)-1) + `)`
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("failed to delete %s rows: %w", table, err)
		}
	}

	if len(stored) > 0 {
		args := make([]any, 0, len(stored)*3)
		for _, key := range stored {
			args = append(args, ownerID, key, string(meta[key]))
		}
		query := `INSERT INTO ` + table + ` (` + ownerColumn + `, key, value) VALUES (?, ?, ?)` + strings.Repeat(", (?, ?, ?)", len(stored)-1) +
			` ON CONFLICT (` + ownerColumn + `, key) DO UPDATE SET value = excluded.value`
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("failed to store %s rows: %w", table, err)
		}
	}
	return nil
}

func replacePanes(ctx context.Context, tx *sql.Tx, storyFragmentID string, paneIDs []string) error {
	if err := requireRows(ctx, tx, "panes", "pane", paneIDs); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM storyfragment_panes WHERE storyfragment_id = ?", storyFragmentID); err != nil {
		return fmt.Errorf("failed to delete existing pane relationships: %w", err)
	}
	links := make([][]any, 0, len(paneIDs))
	for i, paneID := range paneIDs {
		links = append(links, []any{security.GenerateULID(), storyFragmentID, paneID, i})
	}
	if err := database.InsertRows(ctx, tx, "storyfragment_panes", []string{"id", "storyfragment_id", "pane_id", "weight"}, links); err != nil {
		return fmt.Errorf("failed to insert pane relationships: %w", err)
	}
	return nil
}

// replaceTopics gives a page exactly these topics.
func replaceTopics(ctx context.Context, tx *sql.Tx, storyFragmentID string, topics []string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM storyfragment_has_topic WHERE storyfragment_id = ?", storyFragmentID); err != nil {
		return fmt.Errorf("failed to delete existing topic relationships: %w", err)
	}
	topicIDs, err := ensureTopics(ctx, tx, topics)
	if err != nil {
		return err
	}
	links := make([][]any, 0, len(topics))
	for _, title := range topics {
		links = append(links, []any{storyFragmentID, topicIDs[title]})
	}
	if err := database.InsertRows(ctx, tx, "storyfragment_has_topic", []string{"storyfragment_id", "topic_id"}, links); err != nil {
		return fmt.Errorf("failed to create topic relationships: %w", err)
	}
	return nil
}

// ensureTopics returns the id of every title, storing the titles that are new.
func ensureTopics(ctx context.Context, tx *sql.Tx, titles []string) (map[string]int64, error) {
	ids := make(map[string]int64, len(titles))
	if len(titles) == 0 {
		return ids, nil
	}
	args := make([]any, len(titles))
	for i, title := range titles {
		args[i] = title
	}
	// Lowest id last, so that it is the one kept when a title is stored twice.
	rows, err := tx.QueryContext(ctx, "SELECT id, title FROM storyfragment_topics WHERE title IN (?"+strings.Repeat(", ?", len(args)-1)+") ORDER BY id DESC", args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query existing topics: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var title string
		if err := rows.Scan(&id, &title); err != nil {
			return nil, fmt.Errorf("failed to scan topic: %w", err)
		}
		ids[title] = id
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to query existing topics: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("failed to query existing topics: %w", err)
	}

	var missing []string
	for _, title := range titles {
		if _, found := ids[title]; !found {
			missing = append(missing, title)
		}
	}
	if len(missing) == 0 {
		return ids, nil
	}
	var maxID int64
	if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(id), 0) FROM storyfragment_topics").Scan(&maxID); err != nil {
		return nil, fmt.Errorf("failed to get max topic ID: %w", err)
	}
	created := make([][]any, 0, len(missing))
	for _, title := range missing {
		maxID++
		ids[title] = maxID
		created = append(created, []any{maxID, title})
	}
	if err := database.InsertRows(ctx, tx, "storyfragment_topics", []string{"id", "title"}, created); err != nil {
		return nil, fmt.Errorf("failed to insert new topics: %w", err)
	}
	return ids, nil
}

// FindIDsByPaneIDs returns the pages that hold any of the panes.
func (r *StoryFragmentRepository) FindIDsByPaneIDs(paneIDs []string) ([]string, error) {
	if len(paneIDs) == 0 {
		return nil, nil
	}
	ctx, cancel := database.QueryContext()
	defer cancel()

	args := make([]any, len(paneIDs))
	for i, id := range paneIDs {
		args[i] = id
	}
	query := `SELECT DISTINCT storyfragment_id FROM storyfragment_panes WHERE pane_id IN (?` + strings.Repeat(", ?", len(args)-1) + `)`

	start := time.Now()
	r.logger.Database().Debug("Loading storyfragment IDs by pane ID from database", "paneIds", paneIDs)

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		r.logger.Database().Error("Failed to query storyfragment IDs by pane ID", "error", err.Error(), "paneIds", paneIDs)
		return nil, fmt.Errorf("failed to query storyfragments by pane ID: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			r.logger.Database().Error("Failed to close rows in FindIDsByPaneID", "error", err)
		}
	}()

	var storyFragmentIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("failed to scan storyfragment ID: %w", err)
		}
		storyFragmentIDs = append(storyFragmentIDs, id)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("row iteration error while finding storyfragments by pane ID: %w", err)
	}

	r.logger.Database().Info("Loaded storyfragment IDs by pane ID", "paneIds", paneIDs, "count", len(storyFragmentIDs), "duration", time.Since(start))
	duration := time.Since(start)
	if duration > config.SlowQueryThreshold {
		r.logger.LogSlowQuery(query, duration, "system")
	}
	return storyFragmentIDs, nil
}

// SearchMetadata performs a prefix search on the storyfragment_metadata_fts table.
func (r *StoryFragmentRepository) SearchMetadata(_, term string) ([]repositories.FTSResult, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	match := fts.BuildMatchQuery(term)
	if match == "" {
		return nil, nil
	}
	query := `SELECT storyfragment_id, rank, snippet(storyfragment_metadata_fts, 1, '>>>', '<<<', '...', 1) FROM storyfragment_metadata_fts WHERE content MATCH ? AND storyfragment_id IN (SELECT id FROM storyfragments WHERE is_published = 1) ORDER BY rank LIMIT 10`
	rows, err := r.db.QueryContext(ctx, query, match)
	if err != nil {
		return nil, fmt.Errorf("failed to search storyfragment metadata: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			r.logger.Database().Error("Failed to close rows in SearchMetadata", "error", err)
		}
	}()

	var results []repositories.FTSResult
	for rows.Next() {
		var res repositories.FTSResult
		if err := rows.Scan(&res.ID, &res.Relevance, &res.Term); err != nil {
			return nil, fmt.Errorf("failed to scan storyfragment metadata search result: %w", err)
		}
		results = append(results, res)
	}
	return results, rows.Err()
}
