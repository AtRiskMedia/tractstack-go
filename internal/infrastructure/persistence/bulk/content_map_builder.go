// Package bulk provides efficient content map building via single UNION query
package bulk

import (
	"database/sql"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
)

// ContentMapBuilder implements efficient content map construction
type ContentMapBuilder struct {
	db     *database.DB
	logger *logging.ChanneledLogger
}

// NewContentMapBuilder creates a new content map builder
func NewContentMapBuilder(db *database.DB, logger *logging.ChanneledLogger) *ContentMapBuilder {
	return &ContentMapBuilder{
		db:     db,
		logger: logger,
	}
}

// BuildContentMap executes single UNION query to build complete content map
func (cmb *ContentMapBuilder) BuildContentMap(tenantID string) ([]*content.MapItem, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	start := time.Now()
	cmb.logger.Database().Debug("Starting content map build", "tenantID", tenantID)

	query := `
		SELECT 
			id, 
			id as slug, 
			title, 
			'Menu' as type, 
			theme as extra, 
			NULL as parent_id, 
			NULL as parent_title, 
			NULL as parent_slug, 
			NULL as changed,
			NULL as pane_ids, 
			NULL as description,
			NULL as topics,
			NULL as is_context,
			NULL as category_slug,
			NULL as scale,
			NULL as promoted,
			NULL as social_image_path,
			NULL as code_hook,
			NULL as is_published,
			NULL as created
		FROM menus
		
		UNION ALL
		
		SELECT 
			p.id, 
			p.slug, 
			p.title, 
			'Pane' as type, 
			NULL as extra,
			NULL as parent_id, 
			NULL as parent_title, 
			NULL as parent_slug,
			p.changed as changed,
			NULL as pane_ids, 
			pd.description as description,
			NULL as topics,
			p.is_context_pane as is_context,
			NULL as category_slug,
			NULL as scale,
			NULL as promoted,
			pd.social_image_path as social_image_path,
			json_extract(p.options_payload, '$.codeHookTarget') as code_hook,
			NULL as is_published,
			NULL as created
		FROM panes p
		LEFT JOIN pane_details pd ON pd.pane_id = p.id
		
		UNION ALL
		
		SELECT 
			id, 
			slug, 
			title, 
			'Resource' as type, 
			NULL as extra,
			NULL as parent_id, 
			NULL as parent_title, 
			NULL as parent_slug,
			NULL as changed,
			NULL as pane_ids, 
			NULL as description,
			NULL as topics,
			NULL as is_context,
			category_slug,
			NULL as scale,
			NULL as promoted,
			NULL as social_image_path,
			NULL as code_hook,
			NULL as is_published,
			NULL as created
		FROM resources
		
		UNION ALL
		
		SELECT 
			id, 
			id as slug, 
			title, 
			'Epinet' as type, 
			options_payload as extra,
			NULL as parent_id, 
			NULL as parent_title, 
			NULL as parent_slug,
			NULL as changed,
			NULL as pane_ids, 
			NULL as description,
			NULL as topics,
			NULL as is_context,
			NULL as category_slug,
			NULL as scale,
			json_extract(options_payload, '$.promoted') as promoted,
			NULL as social_image_path,
			NULL as code_hook,
			NULL as is_published,
			NULL as created
		FROM epinets
		
		UNION ALL
		
		SELECT 
			sf.id, 
			sf.slug, 
			sf.title, 
			'StoryFragment' as type, 
			NULL as extra,
			ts.id as parent_id,
			ts.title as parent_title,
			ts.slug as parent_slug,
			sf.changed,
			(
				SELECT GROUP_CONCAT(pane_id)
				FROM storyfragment_panes sp
				WHERE sp.storyfragment_id = sf.id
			) as pane_ids,
			sfd.description,
			(
				SELECT GROUP_CONCAT(st.title)
				FROM storyfragment_has_topic sht
				JOIN storyfragment_topics st ON sht.topic_id = st.id
				WHERE sht.storyfragment_id = sf.id
			) as topics,
			NULL as is_context,
			NULL as category_slug,
			NULL as scale,
			NULL as promoted,
			sf.social_image_path,
			NULL as code_hook,
			sf.is_published,
			sf.created
		FROM storyfragments sf
		JOIN tractstacks ts ON sf.tractstack_id = ts.id
		LEFT JOIN storyfragment_details sfd ON sfd.storyfragment_id = sf.id
		
		UNION ALL
		
		SELECT 
			id, 
			slug, 
			title, 
			'TractStack' as type, 
			NULL as extra,
			NULL as parent_id, 
			NULL as parent_title, 
			NULL as parent_slug,
			NULL as changed,
			NULL as pane_ids, 
			NULL as description,
			NULL as topics,
			NULL as is_context,
			NULL as category_slug,
			NULL as scale,
			NULL as promoted,
			social_image_path,
			NULL as code_hook,
			NULL as is_published,
			NULL as created
		FROM tractstacks
		
		UNION ALL
		
		SELECT 
			id, 
			slug, 
			title, 
			'Belief' as type, 
			NULL as extra,
			NULL as parent_id, 
			NULL as parent_title, 
			NULL as parent_slug,
			NULL as changed,
			NULL as pane_ids, 
			NULL as description,
			NULL as topics,
			NULL as is_context,
			NULL as category_slug,
			scale,
			NULL as promoted,
			NULL as social_image_path,
			NULL as code_hook,
			NULL as is_published,
			NULL as created
		FROM beliefs
		
		ORDER BY title`

	cmb.logger.Database().Debug("Executing content map UNION query")

	rows, err := cmb.db.QueryContext(ctx, query)
	if err != nil {
		cmb.logger.Database().Error("Content map UNION query failed", "error", err.Error(), "tenantID", tenantID)
		return nil, fmt.Errorf("failed to execute content map query: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			cmb.logger.Database().Error("Failed to close rows", "error", err)
		}
	}()

	var items []*content.MapItem
	rowCount := 0
	for rows.Next() {
		item, err := cmb.scanContentMapRow(rows)
		if err != nil {
			cmb.logger.Database().Error("Failed to scan content map row", "error", err.Error(), "rowNumber", rowCount+1)
			return nil, fmt.Errorf("failed to scan content map row: %w", err)
		}
		items = append(items, item)
		rowCount++
	}

	if err := rows.Err(); err != nil {
		cmb.logger.Database().Error("Content map row iteration error", "error", err.Error(), "rowsProcessed", rowCount)
		return nil, fmt.Errorf("row iteration error: %w", err)
	}

	// Collect unique topics from StoryFragment items
	topicSet := make(map[string]bool)
	for _, item := range items {
		if item.Type == "StoryFragment" && item.Topics != nil {
			for _, topic := range item.Topics {
				if topic != "" {
					topicSet[topic] = true
				}
			}
		}
	}

	// Create all-topics entry if we have topics
	if len(topicSet) > 0 {
		allTopics := make([]string, 0, len(topicSet))
		for topic := range topicSet {
			allTopics = append(allTopics, topic)
		}

		allTopicsItem := &content.MapItem{
			ID:     "all-topics",
			Slug:   "all-topics",
			Title:  "All Topics",
			Type:   "Topic",
			Topics: allTopics,
		}
		items = append(items, allTopicsItem)
	}

	cmb.logger.Database().Info("Content map build completed", "tenantID", tenantID, "itemCount", len(items), "duration", time.Since(start))
	return items, nil
}

// scanContentMapRow scans a single row into MapItem
func (cmb *ContentMapBuilder) scanContentMapRow(rows *sql.Rows) (*content.MapItem, error) {
	var item content.MapItem
	var extra, parentID, parentTitle, parentSlug sql.NullString
	var changed, paneIDs, description, topics sql.NullString
	var isContext sql.NullBool
	var categorySlug, scale sql.NullString
	var promoted sql.NullBool
	var socialImagePath, codeHook sql.NullString
	var isPublished sql.NullBool
	var created sql.NullString

	err := rows.Scan(
		&item.ID,
		&item.Slug,
		&item.Title,
		&item.Type,
		&extra,
		&parentID,
		&parentTitle,
		&parentSlug,
		&changed,
		&paneIDs,
		&description,
		&topics,
		&isContext,
		&categorySlug,
		&scale,
		&promoted,
		&socialImagePath,
		&codeHook,
		&isPublished,
		&created,
	)
	if err != nil {
		return nil, err
	}

	// Set type-specific fields directly on domain entity (like legacy does)
	switch item.Type {
	case "Menu":
		if extra.Valid {
			item.Theme = &extra.String
		}
	case "Pane":
		if isContext.Valid {
			item.IsContext = &isContext.Bool
		}
		if codeHook.Valid && codeHook.String != "" {
			item.CodeHook = &codeHook.String
		}
		// A context page's own description and social image (pane_details), and
		// its date, as a page's row carries them.
		if description.Valid && description.String != "" {
			item.Description = &description.String
		}
		if socialImagePath.Valid && socialImagePath.String != "" {
			item.SocialImagePath = &socialImagePath.String
			cmb.addThumbnailPaths(&item, socialImagePath.String)
		}
		if changed.Valid && isContext.Valid && isContext.Bool {
			item.Changed = &changed.String
		}
	case "Resource":
		if categorySlug.Valid {
			item.CategorySlug = &categorySlug.String
		}
	case "Belief":
		if scale.Valid {
			item.Scale = &scale.String
		}
	case "Epinet":
		if promoted.Valid {
			item.Promoted = &promoted.Bool
		}
	case "StoryFragment":
		// A page whose state is not known is taken for a draft: it is not shown.
		published := isPublished.Valid && isPublished.Bool
		item.IsPublished = &published
		if parentID.Valid {
			item.ParentID = &parentID.String
		}
		if parentTitle.Valid {
			item.ParentTitle = &parentTitle.String
		}
		if parentSlug.Valid {
			item.ParentSlug = &parentSlug.String
		}
		if changed.Valid {
			item.Changed = &changed.String
		}
		if created.Valid {
			item.Created = &created.String
		}
		if paneIDs.Valid && paneIDs.String != "" {
			item.Panes = strings.Split(paneIDs.String, ",")
		}
		if topics.Valid && topics.String != "" {
			topicsSlice := strings.Split(topics.String, ",")
			for i, topic := range topicsSlice {
				topicsSlice[i] = strings.TrimSpace(topic)
			}
			item.Topics = topicsSlice
		}
		if description.Valid {
			item.Description = &description.String
		}
		if socialImagePath.Valid {
			item.SocialImagePath = &socialImagePath.String
			// Generate thumbnail paths
			cmb.addThumbnailPaths(&item, socialImagePath.String)
		}
	case "TractStack":
		if socialImagePath.Valid {
			item.SocialImagePath = &socialImagePath.String
		}
	}

	return &item, nil
}

func (cmb *ContentMapBuilder) addThumbnailPaths(item *content.MapItem, socialImagePath string) {
	if socialImagePath == "" {
		return
	}

	basename := path.Base(socialImagePath)
	if dotIndex := strings.LastIndex(basename, "."); dotIndex != -1 {
		basename = basename[:dotIndex]
	}

	cacheBuster := time.Now().Unix()

	thumbSrc := fmt.Sprintf("/media/images/thumbs/%s_1200px.webp?v=%d", basename, cacheBuster)
	thumbSrcSet := fmt.Sprintf(
		"/media/images/thumbs/%s_1200px.webp?v=%d 1200w, /media/images/thumbs/%s_600px.webp?v=%d 600w, /media/images/thumbs/%s_300px.webp?v=%d 300w",
		basename, cacheBuster, basename, cacheBuster, basename, cacheBuster,
	)

	item.ThumbSrc = &thumbSrc
	item.ThumbSrcSet = &thumbSrcSet
}
