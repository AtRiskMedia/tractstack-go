package bulk

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/admin"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/lisp"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
)

// DependencyScanner analyzes content to build dependency graphs for cache invalidation.
type DependencyScanner struct {
	db     *database.DB
	logger *logging.ChanneledLogger
}

// NewDependencyScanner creates a new instance of DependencyScanner.
func NewDependencyScanner(db *database.DB, logger *logging.ChanneledLogger) *DependencyScanner {
	return &DependencyScanner{
		db:     db,
		logger: logger,
	}
}

// BrandConfigAdapter adapts homeSlug to lisp parser interface
type BrandConfigAdapter struct {
	homeSlug string
}

// GetHomeSlug returns the configured home page slug for the brand.
func (b *BrandConfigAdapter) GetHomeSlug() string {
	return b.homeSlug
}

// ScanAllContentIDs retrieves all content identifiers for a specific tenant.
func (ds *DependencyScanner) ScanAllContentIDs(tenantID string) (*admin.ContentIDMap, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	start := time.Now()
	ds.logger.Database().Debug("Starting content IDs scan", "tenantID", tenantID)

	contentMap := &admin.ContentIDMap{
		StoryFragments: make(map[string][]string),
		Panes:          make(map[string][]string),
		Menus:          make(map[string][]string),
		Files:          make(map[string][]string),
		Beliefs:        make(map[string][]string),
	}

	queries := map[string]*map[string][]string{
		"SELECT id FROM storyfragments": &contentMap.StoryFragments,
		"SELECT id FROM panes":          &contentMap.Panes,
		"SELECT id FROM menus":          &contentMap.Menus,
		"SELECT id FROM files":          &contentMap.Files,
		"SELECT id FROM beliefs":        &contentMap.Beliefs,
	}

	totalItems := 0
	for query, targetMap := range queries {
		queryStart := time.Now()
		ds.logger.Database().Debug("Executing content ID query", "query", query)

		rows, err := ds.db.QueryContext(ctx, query)
		if err != nil {
			ds.logger.Database().Error("Content ID query failed", "error", err.Error(), "query", query)
			return nil, err
		}
		defer func() {
			if err := rows.Close(); err != nil {
				ds.logger.Database().Error("Failed to close content ID rows", "error", err)
			}
		}()

		count := 0
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err == nil {
				(*targetMap)[id] = []string{}
				count++
				totalItems++
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}

		ds.logger.Database().Info("Content ID query completed", "query", query, "count", count, "duration", time.Since(queryStart))
	}

	ds.logger.Database().Info("Content IDs scan completed", "tenantID", tenantID, "totalItems", totalItems, "duration", time.Since(start))
	return contentMap, nil
}

// ScanStoryFragmentDependencies identifies dependencies between StoryFragments and other content items.
func (ds *DependencyScanner) ScanStoryFragmentDependencies(tenantID string) (map[string][]string, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	start := time.Now()
	ds.logger.Database().Debug("Starting story fragment dependencies scan", "tenantID", tenantID)

	dependencies := make(map[string][]string)

	// Step 1: Initialize all story fragments with empty arrays
	query := "SELECT id FROM storyfragments"
	ds.logger.Database().Debug("Executing story fragment dependency query", "query", query)

	rows, err := ds.db.QueryContext(ctx, query)
	if err != nil {
		ds.logger.Database().Error("Story fragment dependency query failed", "error", err.Error(), "query", query)
		return nil, err
	}
	defer func() {
		if err := rows.Close(); err != nil {
			ds.logger.Database().Error("Failed to close storyfragment dependency rows", "error", err)
		}
	}()

	count := 0
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			dependencies[id] = []string{}
			count++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	ds.logger.Database().Info("Story fragment IDs loaded", "sfCount", count)

	// Step 2: Get home slug from brand config (simplified - in real implementation this would come from tenant context)
	// For now, we'll mark home page if it exists
	var homeSlug string
	if err := ds.db.QueryRowContext(ctx, "SELECT value FROM config WHERE key = 'homeSlug' LIMIT 1").Scan(&homeSlug); err == nil && homeSlug != "" {
		var homeID string
		if err := ds.db.QueryRowContext(ctx, "SELECT id FROM storyfragments WHERE slug = ?", homeSlug).Scan(&homeID); err == nil {
			if _, exists := dependencies[homeID]; exists {
				dependencies[homeID] = append(dependencies[homeID], "Home Page")
			}
		}
	}

	// Step 3: Menu ActionLisp references - PORT THE ACTUAL WORKING LOGIC
	brandConfig := &BrandConfigAdapter{homeSlug: homeSlug}
	menuRows, err := ds.db.QueryContext(ctx, "SELECT id, options_payload FROM menus")
	if err != nil {
		ds.logger.Database().Error("Menu query failed", "error", err.Error())
		return nil, err
	}
	// The menus are read in full and the query closed before any page lookup, so the
	// scan never holds one pooled connection while it waits for another.
	type menuTarget struct {
		menuID string
		slug   string
	}
	var targets []menuTarget
	for menuRows.Next() {
		var menuID, optionsPayload string
		if err := menuRows.Scan(&menuID, &optionsPayload); err != nil {
			continue
		}
		if optionsPayload == "" {
			continue
		}
		var options []map[string]any
		if err := json.Unmarshal([]byte(optionsPayload), &options); err != nil {
			continue
		}
		for _, option := range options {
			actionLisp, ok := option["actionLisp"].(string)
			if !ok || actionLisp == "" {
				continue
			}
			// Parse ActionLisp using full legacy logic
			tokens, _, err := lisp.Lexer(actionLisp, false)
			if err != nil {
				continue
			}
			targetURL := lisp.PreParseAction(tokens, "", false, brandConfig)
			if targetURL == "" {
				continue
			}
			if slug := ds.extractSlugFromURL(targetURL, homeSlug); slug != "" {
				targets = append(targets, menuTarget{menuID: menuID, slug: slug})
			}
		}
	}
	if err := menuRows.Err(); err != nil {
		_ = menuRows.Close()
		return nil, err
	}
	if err := menuRows.Close(); err != nil {
		ds.logger.Database().Error("Failed to close menu rows", "error", err)
	}

	menuDepCount := 0
	for _, target := range targets {
		var sfID string
		err := ds.db.QueryRowContext(ctx, "SELECT id FROM storyfragments WHERE slug = ?", target.slug).Scan(&sfID)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return nil, err
		}
		if _, exists := dependencies[sfID]; exists {
			dependencies[sfID] = append(dependencies[sfID], target.menuID)
			menuDepCount++
		}
	}

	ds.logger.Database().Info("Story fragment dependencies scan completed", "tenantID", tenantID, "sfCount", count, "menuDeps", menuDepCount, "duration", time.Since(start))
	return dependencies, nil
}

// ScanPaneDependencies identifies dependencies between Panes and other content.
func (ds *DependencyScanner) ScanPaneDependencies(tenantID string) (map[string][]string, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	start := time.Now()
	ds.logger.Database().Debug("Starting pane dependencies scan", "tenantID", tenantID)

	dependencies := make(map[string][]string)

	// First query: Get all pane IDs
	query1 := "SELECT id FROM panes"
	ds.logger.Database().Debug("Executing pane IDs query", "query", query1)

	rows, err := ds.db.QueryContext(ctx, query1)
	if err != nil {
		ds.logger.Database().Error("Pane IDs query failed", "error", err.Error(), "query", query1)
		return nil, err
	}
	defer func() {
		if err := rows.Close(); err != nil {
			ds.logger.Database().Error("Failed to pane rows", "error", err)
		}
	}()

	paneCount := 0
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			dependencies[id] = []string{}
			paneCount++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	ds.logger.Database().Info("Pane IDs loaded", "paneCount", paneCount)

	// Second query: Get pane dependencies
	query2 := "SELECT pane_id, storyfragment_id FROM storyfragment_panes"
	ds.logger.Database().Debug("Executing pane dependencies query", "query", query2)

	sfPaneRows, err := ds.db.QueryContext(ctx, query2)
	if err != nil {
		ds.logger.Database().Error("Pane dependencies query failed", "error", err.Error(), "query", query2)
		return nil, err
	}
	defer func() {
		if err := sfPaneRows.Close(); err != nil {
			ds.logger.Database().Error("Failed to storyfragment pane rows", "error", err)
		}
	}()

	depCount := 0
	for sfPaneRows.Next() {
		var paneID, sfID string
		if err := sfPaneRows.Scan(&paneID, &sfID); err == nil {
			if _, exists := dependencies[paneID]; exists {
				dependencies[paneID] = append(dependencies[paneID], sfID)
				depCount++
			}
		}
	}
	if err := sfPaneRows.Err(); err != nil {
		return nil, err
	}

	ds.logger.Database().Info("Pane dependencies scan completed", "tenantID", tenantID, "paneCount", paneCount, "depCount", depCount, "duration", time.Since(start))
	return dependencies, nil
}

// ScanMenuDependencies identifies dependencies within Menus.
func (ds *DependencyScanner) ScanMenuDependencies(tenantID string) (map[string][]string, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	start := time.Now()
	ds.logger.Database().Debug("Starting menu dependencies scan", "tenantID", tenantID)

	dependencies := make(map[string][]string)

	// First query: Get all menu IDs
	query1 := "SELECT id FROM menus"
	ds.logger.Database().Debug("Executing menu IDs query", "query", query1)

	rows, err := ds.db.QueryContext(ctx, query1)
	if err != nil {
		ds.logger.Database().Error("Menu IDs query failed", "error", err.Error(), "query", query1)
		return nil, err
	}
	defer func() {
		if err := rows.Close(); err != nil {
			ds.logger.Database().Error("Failed to menu rows", "error", err)
		}
	}()

	menuCount := 0
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			dependencies[id] = []string{}
			menuCount++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	ds.logger.Database().Info("Menu IDs loaded", "menuCount", menuCount)

	// Second query: Get menu dependencies
	query2 := "SELECT menu_id, id FROM storyfragments WHERE menu_id IS NOT NULL"
	ds.logger.Database().Debug("Executing menu dependencies query", "query", query2)

	sfMenuRows, err := ds.db.QueryContext(ctx, query2)
	if err != nil {
		ds.logger.Database().Error("Menu dependencies query failed", "error", err.Error(), "query", query2)
		return nil, err
	}
	defer func() {
		if err := sfMenuRows.Close(); err != nil {
			ds.logger.Database().Error("Failed to close storyfragment menu rows", "error", err)
		}
	}()

	depCount := 0
	for sfMenuRows.Next() {
		var menuID, sfID string
		if err := sfMenuRows.Scan(&menuID, &sfID); err == nil {
			if _, exists := dependencies[menuID]; exists {
				dependencies[menuID] = append(dependencies[menuID], sfID)
				depCount++
			}
		}
	}
	if err := sfMenuRows.Err(); err != nil {
		return nil, err
	}

	ds.logger.Database().Info("Menu dependencies scan completed", "tenantID", tenantID, "menuCount", menuCount, "depCount", depCount, "duration", time.Since(start))
	return dependencies, nil
}

// ScanFileDependencies identifies where specific files are used across the content.
func (ds *DependencyScanner) ScanFileDependencies(tenantID string) (map[string][]string, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	start := time.Now()
	ds.logger.Database().Debug("Starting file dependencies scan", "tenantID", tenantID)

	dependencies := make(map[string][]string)

	// First query: Get all file IDs
	query1 := "SELECT id FROM files"
	ds.logger.Database().Debug("Executing file IDs query", "query", query1)

	rows, err := ds.db.QueryContext(ctx, query1)
	if err != nil {
		ds.logger.Database().Error("File IDs query failed", "error", err.Error(), "query", query1)
		return nil, err
	}
	defer func() {
		if err := rows.Close(); err != nil {
			ds.logger.Database().Error("Failed to close file rows", "error", err)
		}
	}()

	fileCount := 0
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			dependencies[id] = []string{}
			fileCount++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	ds.logger.Database().Info("File IDs loaded", "fileCount", fileCount)

	// Second query: Get file dependencies
	query2 := "SELECT file_id, pane_id FROM file_panes"
	ds.logger.Database().Debug("Executing file dependencies query", "query", query2)

	filePaneRows, err := ds.db.QueryContext(ctx, query2)
	if err != nil {
		ds.logger.Database().Error("File dependencies query failed", "error", err.Error(), "query", query2)
		return nil, err
	}
	defer func() {
		if err := filePaneRows.Close(); err != nil {
			ds.logger.Database().Error("Failed to close file pane rows", "error", err)
		}
	}()

	depCount := 0
	for filePaneRows.Next() {
		var fileID, paneID string
		if err := filePaneRows.Scan(&fileID, &paneID); err == nil {
			if _, exists := dependencies[fileID]; exists {
				dependencies[fileID] = append(dependencies[fileID], paneID)
				depCount++
			}
		}
	}
	if err := filePaneRows.Err(); err != nil {
		return nil, err
	}

	// Query for file_resources dependencies
	query3 := "SELECT file_id, resource_id FROM file_resources"
	ds.logger.Database().Debug("Executing file dependencies query (resources)", "query", query3)

	fileResourceRows, err := ds.db.QueryContext(ctx, query3)
	if err != nil {
		ds.logger.Database().Error("File resource dependencies query failed", "error", err.Error(), "query", query3)
		return nil, err
	}
	defer func() {
		if err := fileResourceRows.Close(); err != nil {
			ds.logger.Database().Error("Failed to close file resource rows", "error", err)
		}
	}()

	for fileResourceRows.Next() {
		var fileID, resourceID string
		if err := fileResourceRows.Scan(&fileID, &resourceID); err == nil {
			if _, exists := dependencies[fileID]; exists {
				// Prevent duplicates if a file is linked multiple ways
				if !slices.Contains(dependencies[fileID], resourceID) {
					dependencies[fileID] = append(dependencies[fileID], resourceID)
					depCount++
				}
			}
		}
	}
	if err := fileResourceRows.Err(); err != nil {
		return nil, err
	}

	// Third query: pane options_payload fileId references
	paneRows, err := ds.db.QueryContext(ctx, "SELECT id, options_payload FROM panes WHERE options_payload LIKE '%fileId%'")
	if err != nil {
		ds.logger.Database().Error("Pane fileId query failed", "error", err.Error())
		return nil, err
	}
	defer func() {
		if err := paneRows.Close(); err != nil {
			ds.logger.Database().Error("Failed to close pane rows", "error", err)
		}
	}()

	for paneRows.Next() {
		var paneID, optionsPayload string
		if err := paneRows.Scan(&paneID, &optionsPayload); err != nil {
			continue
		}

		for fileID := range dependencies {
			if strings.Contains(optionsPayload, fmt.Sprintf(`"fileId":"%s"`, fileID)) {
				if _, exists := dependencies[fileID]; exists {
					// Check for duplicates
					found := false
					for _, dep := range dependencies[fileID] {
						if dep == paneID {
							found = true
							break
						}
					}
					if !found {
						dependencies[fileID] = append(dependencies[fileID], paneID)
						depCount++
					}
				}
			}
		}
	}
	if err := paneRows.Err(); err != nil {
		return nil, err
	}

	ds.logger.Database().Info("File dependencies scan completed", "tenantID", tenantID, "fileCount", fileCount, "depCount", depCount, "duration", time.Since(start))
	return dependencies, nil
}

// ScanBeliefDependencies identifies which content items rely on specific beliefs.
func (ds *DependencyScanner) ScanBeliefDependencies(tenantID string) (map[string][]string, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	start := time.Now()
	ds.logger.Database().Debug("Starting belief dependencies scan", "tenantID", tenantID)

	dependencies := make(map[string][]string)

	// First query: Get all belief IDs
	query := "SELECT id FROM beliefs"
	ds.logger.Database().Debug("Executing belief IDs query", "query", query)

	rows, err := ds.db.QueryContext(ctx, query)
	if err != nil {
		ds.logger.Database().Error("Belief IDs query failed", "error", err.Error(), "query", query)
		return nil, err
	}
	defer func() {
		if err := rows.Close(); err != nil {
			ds.logger.Database().Error("Failed to close belief rows", "error", err)
		}
	}()

	beliefCount := 0
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			dependencies[id] = []string{}
			beliefCount++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	ds.logger.Database().Info("Belief IDs loaded", "beliefCount", beliefCount)

	// Second query: PORT THE COMPREHENSIVE BELIEF DETECTION LOGIC
	paneRows, err := ds.db.QueryContext(ctx, "SELECT id, options_payload FROM panes")
	if err != nil {
		ds.logger.Database().Error("Pane belief query failed", "error", err.Error())
		return nil, err
	}
	defer func() {
		if err := paneRows.Close(); err != nil {
			ds.logger.Database().Error("Failed to close pane belief rows", "error", err)
		}
	}()

	// Collect all belief slugs first, then bulk lookup belief IDs
	beliefSlugs := make(map[string][]string) // beliefSlug -> []paneIDs
	depCount := 0

	for paneRows.Next() {
		var paneID, optionsPayload string
		if err := paneRows.Scan(&paneID, &optionsPayload); err != nil {
			continue
		}

		if optionsPayload == "" {
			continue
		}

		// Parse options payload once
		var options map[string]any
		if err := json.Unmarshal([]byte(optionsPayload), &options); err != nil {
			continue
		}

		// 1. Traditional pane-level beliefs
		if heldBeliefs, ok := options["heldBeliefs"].(map[string]any); ok {
			for beliefSlug := range heldBeliefs {
				if beliefSlug != "MATCH-ACROSS" && beliefSlug != "LINKED-BELIEFS" {
					beliefSlugs[beliefSlug] = append(beliefSlugs[beliefSlug], paneID)
				}
			}
		}

		if withheldBeliefs, ok := options["withheldBeliefs"].(map[string]any); ok {
			for beliefSlug := range withheldBeliefs {
				if beliefSlug != "MATCH-ACROSS" && beliefSlug != "LINKED-BELIEFS" {
					beliefSlugs[beliefSlug] = append(beliefSlugs[beliefSlug], paneID)
				}
			}
		}

		// 2. Belief widgets in optionsPayload - scan for code elements with belief widgets
		var beliefs []string
		ds.scanMapForBeliefWidgets(options, &beliefs)
		for _, beliefSlug := range beliefs {
			if beliefSlug != "" {
				beliefSlugs[beliefSlug] = append(beliefSlugs[beliefSlug], paneID)
			}
		}
	}
	if err := paneRows.Err(); err != nil {
		return nil, err
	}

	// Convert belief slugs to IDs and add dependencies
	for beliefSlug, paneIDs := range beliefSlugs {
		var beliefID string
		if err := ds.db.QueryRowContext(ctx, "SELECT id FROM beliefs WHERE slug = ?", beliefSlug).Scan(&beliefID); err == nil {
			if _, exists := dependencies[beliefID]; exists {
				// Add all pane dependencies for this belief
				for _, paneID := range paneIDs {
					// Check for duplicates
					found := false
					for _, dep := range dependencies[beliefID] {
						if dep == paneID {
							found = true
							break
						}
					}
					if !found {
						dependencies[beliefID] = append(dependencies[beliefID], paneID)
						depCount++
					}
				}
			}
		}
	}

	ds.logger.Database().Info("Belief dependencies scan completed", "tenantID", tenantID, "beliefCount", beliefCount, "depCount", depCount, "duration", time.Since(start))
	return dependencies, nil
}

// extractSlugFromURL extracts slug from URL path - ported from working logic
func (ds *DependencyScanner) extractSlugFromURL(url, homeSlug string) string {
	if url == "/" || url == "" {
		return homeSlug
	}

	url = strings.TrimPrefix(url, "/")

	if idx := strings.Index(url, "#"); idx != -1 {
		url = url[:idx]
	}
	if idx := strings.Index(url, "?"); idx != -1 {
		url = url[:idx]
	}

	if strings.HasPrefix(url, "storykeep") ||
		strings.HasPrefix(url, "concierge") ||
		strings.HasPrefix(url, "context") ||
		strings.HasPrefix(url, "sandbox") {
		return ""
	}

	return url
}

// scanMapForBeliefWidgets recursively scans for belief widget references - ported from working logic
func (ds *DependencyScanner) scanMapForBeliefWidgets(data any, beliefs *[]string) {
	switch v := data.(type) {
	case map[string]any:
		// Check if this is a code TagElement with belief widget
		if tagName, ok := v["tagName"].(string); ok && tagName == "code" {
			if copyVal, ok := v["copy"].(string); ok {
				if params, ok := v["codeHookParams"].([]any); ok && len(params) > 0 {
					// Use a slice for extensible widget detection
					beliefWidgetPrefixes := []string{"belief(", "toggle(", "identifyAs(", "interactiveDisclosure("}

					for _, prefix := range beliefWidgetPrefixes {
						if strings.HasPrefix(copyVal, prefix) {
							if beliefSlug, ok := params[0].(string); ok && beliefSlug != "" {
								// Prevent duplicates
								if !slices.Contains(*beliefs, beliefSlug) {
									*beliefs = append(*beliefs, beliefSlug)
								}
								break // Found a match, no need to check other prefixes
							}
						}
					}
				}
			}
		}

		// Recursively scan all values
		for _, value := range v {
			ds.scanMapForBeliefWidgets(value, beliefs)
		}
	case []any:
		// Recursively scan array elements
		for _, item := range v {
			ds.scanMapForBeliefWidgets(item, beliefs)
		}
	}
}
