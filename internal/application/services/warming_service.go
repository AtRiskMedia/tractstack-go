// in: internal/application/services/warming_service.go

// Package services provides startup warming orchestration
package services

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/analytics"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/rendering"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/cleanup"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/interfaces"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/templates"
)

const (
	// defaultEventCountThreshold is the number of events in the full range above
	// which the full warm reads week by week instead of in one pass.
	defaultEventCountThreshold = 200000
	weeklyBatchSize            = 168 // 7 days * 24 hours
)

// EpinetAnalysis contains the results of a structural analysis of the epinets: what
// the warm has to read for them.
type EpinetAnalysis struct {
	// BeliefValues and IdentifyAsValues map a belief slug to the values its steps
	// accept (verbs for belief steps, chosen values for identifyAs steps). The slug
	// "" holds the values of steps that name no belief and so accept any.
	BeliefValues     map[string]map[string]bool
	IdentifyAsValues map[string]map[string]bool
	ActionVerbs      map[string]bool
	ActionTypes      map[string]bool
	ObjectIDs        map[string]bool
}

// WarmingService handles the pre-computation and caching of expensive data structures.
type WarmingService struct {
	logger                  *logging.ChanneledLogger
	beliefEvaluationService *BeliefEvaluationService
	sessionBeliefService    *SessionBeliefService

	// Dependencies injected for proper DI pattern
	tractStackService    *TractStackService
	storyFragmentService *StoryFragmentService
	paneService          *PaneService
	menuService          *MenuService
	resourceService      *ResourceService
	beliefService        *BeliefService
	epinetService        *EpinetService
	imageFileService     *ImageFileService
	contentMapService    *ContentMapService

	// warmMu guards warmFailures and orders StartWarm against recorded results.
	warmMu sync.Mutex
	// warmFailures holds, per tenant, the time of the last failed analytics warm.
	warmFailures map[string]time.Time
	// clock replaces time.Now in tests; nil means time.Now.
	clock func() time.Time
	// eventCountThreshold is defaultEventCountThreshold; tests lower it to force the
	// weekly batches.
	eventCountThreshold int
}

// NewWarmingService creates a new instance of WarmingService with required dependencies.
func NewWarmingService(
	logger *logging.ChanneledLogger,
	beliefEvaluationService *BeliefEvaluationService,
	sessionBeliefService *SessionBeliefService,
	tractStackService *TractStackService,
	storyFragmentService *StoryFragmentService,
	paneService *PaneService,
	menuService *MenuService,
	resourceService *ResourceService,
	beliefService *BeliefService,
	epinetService *EpinetService,
	imageFileService *ImageFileService,
	contentMapService *ContentMapService,
) *WarmingService {
	return &WarmingService{
		logger:                  logger,
		beliefEvaluationService: beliefEvaluationService,
		sessionBeliefService:    sessionBeliefService,
		tractStackService:       tractStackService,
		storyFragmentService:    storyFragmentService,
		paneService:             paneService,
		menuService:             menuService,
		resourceService:         resourceService,
		beliefService:           beliefService,
		epinetService:           epinetService,
		imageFileService:        imageFileService,
		contentMapService:       contentMapService,
		eventCountThreshold:     defaultEventCountThreshold,
	}
}

// WarmAllTenants iterates through all active tenants and triggers pre-computation for their data.
// Tenants in the manager's unavailable set are skipped; a tenant that fails to warm is logged.
func (ws *WarmingService) WarmAllTenants(tenantManager *tenant.Manager, cache interfaces.Cache, contentMapSvc *ContentMapService, beliefRegistrySvc *BeliefRegistryService, reporter *cleanup.Reporter) error {
	start := time.Now()

	tenants := tenantManager.AvailableActiveTenants()

	reporter.LogHeader(fmt.Sprintf("Cache Warming %d Tenants", len(tenants)))

	var successCount int
	for _, tenantID := range tenants {
		tenantCtx, err := tenantManager.NewContextFromID(tenantID)
		if err != nil {
			reporter.LogError(fmt.Sprintf("Failed to create context for tenant %s", tenantID), err)
			ws.logger.Cache().Error("Failed to create context for tenant during warming", "tenantId", tenantID, "error", err)
			continue
		}

		if err := ws.WarmTenant(tenantCtx, tenantID, cache, contentMapSvc, beliefRegistrySvc, reporter); err != nil {
			reporter.LogError(fmt.Sprintf("Failed to warm tenant %s", tenantID), err)
			ws.logger.Cache().Error("Failed to warm tenant", "tenantId", tenantID, "error", err)
		} else {
			successCount++
		}
		if closeErr := tenantCtx.Close(); closeErr != nil {
			ws.logger.Cache().Error("Failed to close tenant context after warming", "error", closeErr, "tenantId", tenantID)
		}
	}

	duration := time.Since(start)
	durationMs := float64(duration) / float64(time.Millisecond)
	reporter.LogSubHeader(fmt.Sprintf("Strategic Warming Completed in %.2fms", durationMs))
	reporter.LogSuccess("%d/%d tenants warmed successfully", successCount, len(tenants))
	ws.logger.Cache().Info("Strategic warming completed for all tenants", "successCount", successCount, "totalTenants", len(tenants), "duration", duration)

	if successCount < len(tenants) {
		return fmt.Errorf("warming failed for %d tenants", len(tenants)-successCount)
	}

	return nil
}

// WarmTenant performs data warming operations for a single specific tenant.
func (ws *WarmingService) WarmTenant(tenantCtx *tenant.Context, tenantID string, cache interfaces.Cache, contentMapSvc *ContentMapService, beliefRegistrySvc *BeliefRegistryService, reporter *cleanup.Reporter) error {
	start := time.Now()
	reporter.LogSubHeader(fmt.Sprintf("Warming Tenant: %s", tenantID))
	ws.logger.Cache().Info("Starting strategic warming for tenant", "tenantId", tenantID)

	// Warm the unified content map.
	if err := ws.warmContentMap(tenantCtx, contentMapSvc, cache); err != nil {
		return fmt.Errorf("content map warming failed: %w", err)
	}
	reporter.LogStepSuccess("Content Map warmed")
	ws.logger.Cache().Debug("Content map warmed", "tenantId", tenantID)

	// Bulk-load all content types into the cache using injected service singletons.
	if _, err := ws.tractStackService.GetAllIDs(tenantCtx); err != nil {
		reporter.LogWarning("Failed to warm TractStacks: %v", err)
		ws.logger.Cache().Warn("Failed to warm TractStacks", "tenantId", tenantID, "error", err)
	}
	if _, err := ws.storyFragmentService.GetAllIDs(tenantCtx); err != nil {
		reporter.LogWarning("Failed to warm StoryFragments: %v", err)
		ws.logger.Cache().Warn("Failed to warm StoryFragments", "tenantId", tenantID, "error", err)
	}
	if _, err := ws.paneService.GetAllIDs(tenantCtx); err != nil {
		reporter.LogWarning("Failed to warm Panes: %v", err)
		ws.logger.Cache().Warn("Failed to warm Panes", "tenantId", tenantID, "error", err)
	}
	if _, err := ws.menuService.GetAllIDs(tenantCtx); err != nil {
		reporter.LogWarning("Failed to warm Menus: %v", err)
		ws.logger.Cache().Warn("Failed to warm Menus", "tenantId", tenantID, "error", err)
	}
	if _, err := ws.resourceService.GetAllIDs(tenantCtx); err != nil {
		reporter.LogWarning("Failed to warm Resources: %v", err)
		ws.logger.Cache().Warn("Failed to warm Resources", "tenantId", tenantID, "error", err)
	}
	if _, err := ws.beliefService.GetAllIDs(tenantCtx); err != nil {
		reporter.LogWarning("Failed to warm Beliefs: %v", err)
		ws.logger.Cache().Warn("Failed to warm Beliefs", "tenantId", tenantID, "error", err)
	}
	if _, err := ws.epinetService.GetAllIDs(tenantCtx); err != nil {
		reporter.LogWarning("Failed to warm Epinets: %v", err)
		ws.logger.Cache().Warn("Failed to warm Epinets", "tenantId", tenantID, "error", err)
	}
	if _, err := ws.imageFileService.GetAllIDs(tenantCtx); err != nil {
		reporter.LogWarning("Failed to warm ImageFiles: %v", err)
		ws.logger.Cache().Warn("Failed to warm ImageFiles", "tenantId", tenantID, "error", err)
	}
	reporter.LogStepSuccess("Content Repositories Warmed")
	ws.logger.Cache().Debug("Content repositories warmed", "tenantId", tenantID)

	// Build Belief Registries for all Storyfragments
	storyFragmentIDs, err := ws.storyFragmentService.GetAllIDs(tenantCtx)
	if err != nil {
		reporter.LogWarning("Could not retrieve StoryFragment IDs for belief registry warming: %v", err)
		ws.logger.Cache().Warn("Could not retrieve StoryFragment IDs for belief registry warming", "tenantId", tenantID, "error", err)
	} else {
		for _, sfID := range storyFragmentIDs {
			sf, err := ws.storyFragmentService.GetByID(tenantCtx, sfID)
			if err != nil || sf == nil {
				continue
			}
			// Load only the panes required for this specific storyfragment.
			if len(sf.PaneIDs) > 0 {
				panes, err := ws.paneService.GetByIDs(tenantCtx, sf.PaneIDs)
				if err != nil {
					log.Printf("Warning: Failed to load panes for storyfragment %s during warming: %v", sfID, err)
					ws.logger.Cache().Warn("Failed to load panes for storyfragment during warming", "tenantId", tenantID, "storyFragmentId", sfID, "error", err)
					continue
				}
				// Build and cache the registry.
				if _, err := beliefRegistrySvc.BuildRegistryFromLoadedPanes(tenantCtx, sfID, panes); err != nil {
					log.Printf("Warning: Failed to build belief registry for storyfragment %s: %v", sfID, err)
					ws.logger.Cache().Warn("Failed to build belief registry for storyfragment", "tenantId", tenantID, "storyFragmentId", sfID, "error", err)
				}
			}
		}
		reporter.LogStepSuccess("%d StoryFragment<>Beliefs registries cached", len(storyFragmentIDs))
		ws.logger.Cache().Debug("StoryFragment belief registries cached", "tenantId", tenantID, "count", len(storyFragmentIDs))
	}

	duration := time.Since(start)
	durationMs := float64(duration) / float64(time.Millisecond)
	reporter.LogStepSuccess("Tenant %s strategically warmed in %.2fms", tenantID, durationMs)
	ws.logger.Cache().Info("Strategic warming completed for tenant", "tenantId", tenantID, "duration", duration)

	return nil
}

func (ws *WarmingService) warmContentMap(tenantCtx *tenant.Context, contentMapSvc *ContentMapService, cache interfaces.Cache) error {
	_, _, err := contentMapSvc.GetContentMap(tenantCtx, "", cache)
	if err != nil {
		return fmt.Errorf("failed to warm content map: %w", err)
	}
	return nil
}

type hourlyEvents struct {
	ActionEvents []analytics.ActionEvent
	BeliefEvents []analytics.BeliefEvent
}

func (ws *WarmingService) groupEventsByHour(actions []analytics.ActionEvent, beliefs []analytics.BeliefEvent) map[string]hourlyEvents {
	grouped := make(map[string]hourlyEvents)
	for _, event := range actions {
		hourKey := utilities.FormatHourKey(event.CreatedAt)
		data := grouped[hourKey]
		data.ActionEvents = append(data.ActionEvents, event)
		grouped[hourKey] = data
	}
	for _, event := range beliefs {
		hourKey := utilities.FormatHourKey(event.UpdatedAt)
		data := grouped[hourKey]
		data.BeliefEvents = append(data.BeliefEvents, event)
		grouped[hourKey] = data
	}
	return grouped
}

// The warm's count queries; each is served by its time index
// (idx_actions_created_at, idx_heldbeliefs_updated_at).
const (
	countActionEventsQuery = `SELECT COUNT(*) FROM actions WHERE created_at >= ? AND created_at < ?`
	countBeliefEventsQuery = `SELECT COUNT(*) FROM heldbeliefs WHERE updated_at >= ? AND updated_at < ?`
)

func (ws *WarmingService) countEventsInRange(ctx context.Context, tenantCtx *tenant.Context, startTime, endTime time.Time) (int, error) {
	var actionCount, beliefCount int
	err := tenantCtx.Database.Conn.QueryRowContext(ctx, countActionEventsQuery, sqlTime(startTime), sqlTime(endTime)).Scan(&actionCount)
	if err != nil {
		return 0, fmt.Errorf("failed to count action events: %w", err)
	}
	err = tenantCtx.Database.Conn.QueryRowContext(ctx, countBeliefEventsQuery, sqlTime(startTime), sqlTime(endTime)).Scan(&beliefCount)
	if err != nil {
		return 0, fmt.Errorf("failed to count belief events: %w", err)
	}
	return actionCount + beliefCount, nil
}

func (ws *WarmingService) parseTimestamp(timestampStr string) (time.Time, error) {
	layouts := []string{
		"2006-01-02 15:04:05",
		time.RFC3339,
		time.RFC3339Nano,
		"2006-01-02T15:04:05.000Z",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, timestampStr); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unable to parse timestamp format: %s", timestampStr)
}

func (ws *WarmingService) getActionEventsForRange(ctx context.Context, tenantCtx *tenant.Context, startTime, endTime time.Time, analysis *EpinetAnalysis) ([]analytics.ActionEvent, error) {
	var events []analytics.ActionEvent
	if len(analysis.ActionVerbs) == 0 {
		return events, nil
	}

	args := []any{sqlTime(startTime), sqlTime(endTime)}
	for verb := range analysis.ActionVerbs {
		args = append(args, verb)
	}
	query := actionEventsQuery(len(analysis.ActionVerbs))

	rows, err := tenantCtx.Database.Conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query action events: %w", err)
	}
	defer func(rows *sql.Rows) {
		err := rows.Close()
		if err != nil {
			ws.logger.Cache().Error("Failed to close rows in getActionEventsForRange", "error", err)
		}
	}(rows)

	for rows.Next() {
		var event analytics.ActionEvent
		var createdAtStr string
		if err := rows.Scan(&event.ObjectID, &event.ObjectType, &event.Verb, &event.FingerprintID, &createdAtStr); err != nil {
			return nil, fmt.Errorf("failed to scan action event row: %w", err)
		}
		createdAt, err := ws.parseTimestamp(createdAtStr)
		if err != nil {
			return nil, fmt.Errorf("failed to parse action event time: %w", err)
		}
		event.CreatedAt = createdAt
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read action events: %w", err)
	}
	return events, nil
}

// actionEventsQuery is the warm's action query for verbCount verbs (at least one);
// it is served by idx_actions_verb_created_at (verb, created_at).
func actionEventsQuery(verbCount int) string {
	verbPlaceholders := strings.Repeat("?,", verbCount-1) + "?"
	return fmt.Sprintf(`
        SELECT object_id, object_type, verb, fingerprint_id, created_at
        FROM actions
        WHERE created_at >= ? AND created_at < ? AND verb IN (%s)
    `, verbPlaceholders)
}

func (ws *WarmingService) getEpinets(tenantCtx *tenant.Context) ([]types.EpinetConfig, error) {
	epinetRepo := tenantCtx.EpinetRepo()
	epinetNodes, err := epinetRepo.FindAll(tenantCtx.TenantID)
	if err != nil {
		return nil, err
	}

	var epinets []types.EpinetConfig
	for _, node := range epinetNodes {
		var steps []types.EpinetStep
		for _, nodeStep := range node.Steps {
			step := types.EpinetStep{
				GateType:  nodeStep.GateType,
				Title:     nodeStep.Title,
				Values:    nodeStep.Values,
				ObjectIDs: nodeStep.ObjectIDs,
			}
			if nodeStep.ObjectType != nil {
				step.ObjectType = *nodeStep.ObjectType
			}
			if nodeStep.BeliefSlug != nil {
				step.BeliefSlug = *nodeStep.BeliefSlug
			}
			steps = append(steps, step)
		}
		epinets = append(epinets, types.EpinetConfig{
			ID:    node.ID,
			Title: node.Title,
			Steps: steps,
		})
	}
	return epinets, nil
}

func (ws *WarmingService) analyzeEpinets(epinets []types.EpinetConfig) *EpinetAnalysis {
	analysis := &EpinetAnalysis{
		BeliefValues:     make(map[string]map[string]bool),
		IdentifyAsValues: make(map[string]map[string]bool),
		ActionVerbs:      make(map[string]bool),
		ActionTypes:      make(map[string]bool),
		ObjectIDs:        make(map[string]bool),
	}
	for _, epinet := range epinets {
		for _, step := range epinet.Steps {
			switch step.GateType {
			case "belief":
				addStepValues(analysis.BeliefValues, step)
			case "identifyAs":
				addStepValues(analysis.IdentifyAsValues, step)
			case "commitmentAction", "conversionAction":
				for _, val := range step.Values {
					analysis.ActionVerbs[val] = true
				}
				if step.ObjectType != "" {
					analysis.ActionTypes[step.ObjectType] = true
				}
				for _, id := range step.ObjectIDs {
					analysis.ObjectIDs[id] = true
				}
			}
		}
	}
	return analysis
}

func addStepValues(bySlug map[string]map[string]bool, step types.EpinetStep) {
	if len(step.Values) == 0 {
		return
	}
	if bySlug[step.BeliefSlug] == nil {
		bySlug[step.BeliefSlug] = make(map[string]bool)
	}
	for _, val := range step.Values {
		bySlug[step.BeliefSlug][val] = true
	}
}

func (ws *WarmingService) eventMatchesStep(event analytics.ActionEvent, step types.EpinetStep) bool {
	if step.GateType != "commitmentAction" && step.GateType != "conversionAction" {
		return false
	}
	if !slices.Contains(step.Values, event.Verb) {
		return false
	}
	if step.ObjectType != "" && step.ObjectType != event.ObjectType {
		return false
	}
	if len(step.ObjectIDs) > 0 {
		return slices.Contains(step.ObjectIDs, event.ObjectID)
	}
	return true
}

// WarmHTMLFragmentWithBeliefEvaluation generates and caches HTML with belief evaluation
func (ws *WarmingService) WarmHTMLFragmentWithBeliefEvaluation(
	tenantCtx *tenant.Context,
	paneNode *content.PaneNode,
	storyFragmentID string,
	beliefRegistry *types.StoryfragmentBeliefRegistry,
) {
	start := time.Now()

	// Generate base HTML (same as legacy warmHTMLFragmentForPane)
	nodesData, parentChildMap, treeCuts, err := templates.ExtractNodesFromPane(paneNode)
	if err != nil {
		ws.logger.Cache().Warn("Failed to parse pane nodes during warming", "paneId", paneNode.ID, "error", err)
		return
	}

	paneNodeData := &rendering.NodeRenderData{
		ID:       paneNode.ID,
		NodeType: "Pane",
		PaneData: &rendering.PaneRenderData{
			Title:           paneNode.Title,
			Slug:            paneNode.Slug,
			IsDecorative:    paneNode.IsDecorative,
			BgColour:        paneNode.BgColour,
			HeldBeliefs:     ws.convertStringMapToInterface(paneNode.HeldBeliefs),
			WithheldBeliefs: ws.convertStringMapToInterface(paneNode.WithheldBeliefs),
			CodeHookTarget:  paneNode.CodeHookTarget,
			CodeHookPayload: ws.convertStringMapToInterfaceMap(paneNode.CodeHookPayload),
		},
	}
	nodesData[paneNode.ID] = paneNodeData

	renderCtx := &rendering.RenderContext{
		AllNodes:         nodesData,
		ParentNodes:      parentChildMap,
		TenantID:         tenantCtx.TenantID,
		SessionID:        "", // No session during warming
		StoryfragmentID:  storyFragmentID,
		ContainingPaneID: paneNode.ID,
		WidgetContext:    nil,
	}

	generator := templates.NewGenerator(renderCtx)
	htmlContent := generator.RenderPaneFragment(paneNode.ID)
	logTreeCuts(ws.logger, paneNode.ID, treeCuts, generator.Cuts())

	if beliefRegistry != nil {
		if paneBeliefs, exists := beliefRegistry.PaneBeliefPayloads[paneNode.ID]; exists {
			emptyUserBeliefs := make(map[string][]string) // Anonymous user = empty beliefs
			visibility := ws.beliefEvaluationService.EvaluatePaneVisibility(paneBeliefs, emptyUserBeliefs)
			htmlContent = ws.applyVisibilityWrapper(htmlContent, visibility)

			ws.logger.Cache().Debug("Applied belief evaluation during warming",
				"paneId", paneNode.ID,
				"visibility", visibility,
				"heldRequirements", len(paneBeliefs.HeldBeliefs),
				"withheldRequirements", len(paneBeliefs.WithheldBeliefs))
		}
	}

	// Cache the properly evaluated HTML
	variant := types.PaneVariant{
		BeliefMode:      "default",
		HeldBeliefs:     []string{},
		WithheldBeliefs: []string{},
	}

	dependencies := []string{paneNode.ID}
	tenantCtx.CacheManager.SetHTMLChunk(tenantCtx.TenantID, paneNode.ID, variant, htmlContent, dependencies)

	ws.logger.Cache().Debug("HTML fragment warmed with belief evaluation",
		"paneId", paneNode.ID,
		"duration", time.Since(start),
		"htmlLength", len(htmlContent))
}

// Helper methods for new warming method
func (ws *WarmingService) convertStringMapToInterface(input map[string][]string) map[string]any {
	if input == nil {
		return nil
	}
	result := make(map[string]any)
	for k, v := range input {
		result[k] = v
	}
	return result
}

func (ws *WarmingService) convertStringMapToInterfaceMap(input map[string]string) map[string]any {
	if input == nil {
		return nil
	}
	result := make(map[string]any)
	for k, v := range input {
		result[k] = v
	}
	return result
}

// applyVisibilityWrapper wraps content based on visibility state
func (ws *WarmingService) applyVisibilityWrapper(htmlContent, visibility string) string {
	switch visibility {
	case "visible":
		return htmlContent
	case "hidden":
		return fmt.Sprintf(`<div style="display:none !important;">%s</div>`, htmlContent)
	case "empty":
		// Support for future heldBadges feature
		return `<div style="display:none !important;"></div>`
	default:
		return htmlContent
	}
}

func (ws *WarmingService) getBeliefEventsForRange(ctx context.Context, tenantCtx *tenant.Context, startTime, endTime time.Time, analysis *EpinetAnalysis) ([]analytics.BeliefEvent, error) {
	var events []analytics.BeliefEvent
	if len(analysis.BeliefValues) == 0 && len(analysis.IdentifyAsValues) == 0 {
		return events, nil
	}

	query, valueArgs := beliefEventsQuery(analysis)
	args := append([]any{sqlTime(startTime), sqlTime(endTime)}, valueArgs...)

	rows, err := tenantCtx.Database.Conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query belief events: %w", err)
	}
	defer func(rows *sql.Rows) {
		err := rows.Close()
		if err != nil {
			ws.logger.Cache().Error("Failed to close rows in getBeliefEventsForRange", "error", err)
		}
	}(rows)

	for rows.Next() {
		var event analytics.BeliefEvent
		var updatedAtStr string
		if err := rows.Scan(
			&event.BeliefID,
			&event.FingerprintID,
			&event.Verb,
			&event.Object,
			&updatedAtStr,
			&event.BeliefSlug,
			&event.BeliefTitle,
			&event.BeliefScale,
		); err != nil {
			return nil, fmt.Errorf("failed to scan belief event row: %w", err)
		}
		updatedAt, err := ws.parseTimestamp(updatedAtStr)
		if err != nil {
			return nil, fmt.Errorf("failed to parse belief event time: %w", err)
		}
		event.UpdatedAt = updatedAt
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read belief events: %w", err)
	}
	return events, nil
}

// beliefEventsQuery is the warm's belief query for the analysis' steps (at least one
// belief or identifyAs value), with the value arguments that follow the start and end
// times. Each step's values are asked for its own belief only (b.slug = ?), so a verb
// one belief accepts is not read for every belief; a step that names no belief asks
// for its values on any. It is served by idx_heldbeliefs_updated_at: the slug term is
// written +b.slug so SQLite does not start from the belief and read its whole
// history through idx_heldbeliefs_belief_id.
func beliefEventsQuery(analysis *EpinetAnalysis) (string, []any) {
	var conditions []string
	var args []any

	add := func(bySlug map[string]map[string]bool, scale, column string) {
		slugs := make([]string, 0, len(bySlug))
		for slug := range bySlug {
			slugs = append(slugs, slug)
		}
		sort.Strings(slugs)
		for _, slug := range slugs {
			values := make([]string, 0, len(bySlug[slug]))
			for value := range bySlug[slug] {
				values = append(values, value)
			}
			sort.Strings(values)
			placeholders := strings.Repeat("?,", len(values)-1) + "?"
			if slug == "" {
				conditions = append(conditions, fmt.Sprintf("(%s AND %s IN (%s))", scale, column, placeholders))
			} else {
				conditions = append(conditions, fmt.Sprintf("(%s AND +b.slug = ? AND %s IN (%s))", scale, column, placeholders))
				args = append(args, slug)
			}
			for _, value := range values {
				args = append(args, value)
			}
		}
	}
	add(analysis.IdentifyAsValues, "b.scale = 'custom'", "hb.object")
	add(analysis.BeliefValues, "b.scale != 'custom'", "hb.verb")

	query := fmt.Sprintf(`
		SELECT
			hb.belief_id,
			hb.fingerprint_id,
			hb.verb,
			hb.object,
			hb.updated_at,
			b.slug,
			b.title,
			b.scale
		FROM heldbeliefs hb
		JOIN beliefs b ON hb.belief_id = b.id
		WHERE
			hb.updated_at >= ? AND hb.updated_at < ?
			AND (%s)
	`, strings.Join(conditions, " OR "))
	return query, args
}

func (ws *WarmingService) beliefEventMatchesStep(event analytics.BeliefEvent, step types.EpinetStep) bool {
	if step.BeliefSlug != "" && event.BeliefSlug != step.BeliefSlug {
		return false
	}

	switch step.GateType {
	case "identifyAs":
		if event.BeliefScale != "custom" || event.Object == nil {
			return false
		}
		return slices.Contains(step.Values, *event.Object)
	case "belief":
		if event.BeliefScale == "custom" {
			return false
		}
		return slices.Contains(step.Values, event.Verb)
	default:
		return false
	}
}

// visitorInterner gives one shared string per visitor id for the length of one warm,
// so every bin the warm writes holds the same string for a visitor. It lives only for
// that warm; a process-wide table would never shrink.
type visitorInterner map[string]string

func (in visitorInterner) intern(id string) string {
	if shared, ok := in[id]; ok {
		return shared
	}
	in[id] = id
	return id
}

// buildStepsFromEvents turns one hour's events into the hour's journey nodes for one
// epinet. Every event that matches a step puts its visitor in that step's node: a
// visitor may be in several nodes of one step, and needs no earlier step in the hour.
// Action events on content that no longer exists are left out.
func (ws *WarmingService) buildStepsFromEvents(epinet types.EpinetConfig, actionEvents []analytics.ActionEvent, beliefEvents []analytics.BeliefEvent, contentMap map[string]types.FullContentMapItem, ids visitorInterner) map[string]*types.HourlyEpinetStepData {
	steps := make(map[string]*types.HourlyEpinetStepData)
	add := func(nodeID, name string, stepIndex int, visitorID string) {
		node := steps[nodeID]
		if node == nil {
			node = &types.HourlyEpinetStepData{
				Visitors:  make(map[string]struct{}),
				Name:      name,
				StepIndex: stepIndex,
			}
			steps[nodeID] = node
		}
		node.Visitors[ids.intern(visitorID)] = struct{}{}
	}

	for _, event := range actionEvents {
		if _, exists := contentMap[event.ObjectID]; !exists {
			continue
		}
		for stepIndex, step := range epinet.Steps {
			if ws.eventMatchesStep(event, step) {
				add(stepNodeID(step, event.ObjectID, event.Verb), ws.getNodeName(step, event.ObjectID, contentMap, event.Verb), stepIndex+1, event.FingerprintID)
			}
		}
	}

	for _, event := range beliefEvents {
		for stepIndex, step := range epinet.Steps {
			if ws.beliefEventMatchesStep(event, step) {
				matchedValue := event.Verb
				if event.BeliefScale == "custom" && event.Object != nil {
					matchedValue = *event.Object
				}
				add(stepNodeID(step, event.BeliefSlug, matchedValue), ws.getNodeName(step, event.BeliefTitle, contentMap, matchedValue), stepIndex+1, event.FingerprintID)
			}
		}
	}

	return steps
}

func (ws *WarmingService) getNodeName(step types.EpinetStep, contextValue string, contentMap map[string]types.FullContentMapItem, matchedValue string) string {
	switch step.GateType {
	case "belief", "identifyAs":
		return fmt.Sprintf("%s - %s", contextValue, matchedValue)
	case "commitmentAction", "conversionAction":
		var parts []string
		parts = append(parts, matchedValue)
		if item, exists := contentMap[contextValue]; exists {
			parts = append(parts, item.Title)
		}
		return strings.Join(parts, " - ")
	}
	return ""
}

// warmInputs reads what both warms need before any event: the epinets and the
// content map by id. With no epinets it returns nil epinets and no error.
func (ws *WarmingService) warmInputs(tenantCtx *tenant.Context) ([]types.EpinetConfig, map[string]types.FullContentMapItem, error) {
	epinets, err := ws.getEpinets(tenantCtx)
	if err != nil {
		return nil, nil, fmt.Errorf("could not read epinets for warming: %w", err)
	}
	if len(epinets) == 0 {
		return nil, nil, nil
	}
	cachedContentMap, err := ws.contentMapService.GetCachedContentMap(tenantCtx)
	if err != nil {
		return nil, nil, fmt.Errorf("could not get content map for warming: %w", err)
	}
	contentMap := make(map[string]types.FullContentMapItem, len(cachedContentMap))
	for _, item := range cachedContentMap {
		contentMap[item.ID] = item
	}
	return epinets, contentMap, nil
}

// warmWindow reads the events of [windowStart, windowEnd) and writes one bin per
// epinet for each of hourKeys, all of which lie in the window. Each bin's ComputedAt
// is the time just before the read, so events inserted while it ran are not taken
// for included.
func (ws *WarmingService) warmWindow(ctx context.Context, tenantCtx *tenant.Context, cache interfaces.WriteOnlyAnalyticsCache, epinets []types.EpinetConfig, analysis *EpinetAnalysis, contentMap map[string]types.FullContentMapItem, ids visitorInterner, windowStart, windowEnd time.Time, hourKeys []string) error {
	readAt := ws.currentTime().UTC()
	actionEvents, err := ws.getActionEventsForRange(ctx, tenantCtx, windowStart, windowEnd, analysis)
	if err != nil {
		return fmt.Errorf("could not get action events: %w", err)
	}
	beliefEvents, err := ws.getBeliefEventsForRange(ctx, tenantCtx, windowStart, windowEnd, analysis)
	if err != nil {
		return fmt.Errorf("could not get belief events: %w", err)
	}
	eventsByHour := ws.groupEventsByHour(actionEvents, beliefEvents)

	for _, hourKey := range hourKeys {
		events := eventsByHour[hourKey]
		for _, epinet := range epinets {
			bin := &types.HourlyEpinetBin{
				Data: &types.HourlyEpinetData{
					Steps:       ws.buildStepsFromEvents(epinet, events.ActionEvents, events.BeliefEvents, contentMap, ids),
					Transitions: make(map[string]map[string]*types.HourlyEpinetTransitionData),
				},
				ComputedAt: readAt,
			}
			cache.SetHourlyEpinetBin(tenantCtx.TenantID, epinet.ID, hourKey, bin)
		}
	}
	return nil
}

// WarmHourlyEpinetData pre-computes the analytics bins of every epinet for the full
// served range. One clock reading fixes the current hour H for the whole warm; every
// read window is cut on whole hours, so each event falls in exactly one window and
// under a key that window writes: the batch of hour offsets [s, e) reads
// [H-(e-1)h, H-(s-1)h) and writes the keys of offsets s to e-1.
func (ws *WarmingService) WarmHourlyEpinetData(tenantCtx *tenant.Context, cache interfaces.WriteOnlyAnalyticsCache, hoursBack int) error {
	ctx, cancel := database.StartupContext()
	defer cancel()

	const fullAnalyticsRange = utilities.MaxAnalyticsHour + 1

	log.Printf("Starting analytics cache warming for tenant '%s' - full %d hour range (requested: %d)",
		tenantCtx.TenantID, fullAnalyticsRange, hoursBack)
	ws.logger.Cache().Info("Starting analytics cache warming", "tenantId", tenantCtx.TenantID, "range", fullAnalyticsRange, "requestedHours", hoursBack)

	epinets, contentMap, err := ws.warmInputs(tenantCtx)
	if err != nil {
		ws.logger.Cache().Error("Analytics warming failed before reading events", "tenantId", tenantCtx.TenantID, "error", err)
		return err
	}
	if len(epinets) == 0 {
		ws.logger.Cache().Info("No epinets found for tenant. Aborting analytics warming task.", "tenantId", tenantCtx.TenantID)
		return nil
	}

	currentHour := ws.currentTime().UTC().Truncate(time.Hour)
	hourAt := func(offset int) time.Time {
		return currentHour.Add(-time.Duration(offset) * time.Hour)
	}

	estimatedEvents, err := ws.countEventsInRange(ctx, tenantCtx, hourAt(fullAnalyticsRange-1), hourAt(-1))
	if err != nil {
		estimatedEvents = ws.eventCountThreshold + 1
	}

	batchSizeInHours := fullAnalyticsRange
	if estimatedEvents > ws.eventCountThreshold {
		batchSizeInHours = weeklyBatchSize
	}

	analysis := ws.analyzeEpinets(epinets)
	ids := make(visitorInterner)
	for startHourOffset := 0; startHourOffset < fullAnalyticsRange; startHourOffset += batchSizeInHours {
		endHourOffset := min(startHourOffset+batchSizeInHours, fullAnalyticsRange)

		hourKeys := make([]string, 0, endHourOffset-startHourOffset)
		for offset := startHourOffset; offset < endHourOffset; offset++ {
			hourKeys = append(hourKeys, utilities.FormatHourKey(hourAt(offset)))
		}

		if err := ws.warmWindow(ctx, tenantCtx, cache, epinets, analysis, contentMap, ids, hourAt(endHourOffset-1), hourAt(startHourOffset-1), hourKeys); err != nil {
			ws.logger.Cache().Error("Analytics warming batch failed", "tenantId", tenantCtx.TenantID, "error", err)
			return fmt.Errorf("batch failed for tenant '%s': %w", tenantCtx.TenantID, err)
		}
	}

	log.Printf("Analytics cache warming process for tenant '%s' completed successfully.", tenantCtx.TenantID)
	ws.logger.Cache().Info("Analytics cache warming process completed successfully", "tenantId", tenantCtx.TenantID)
	return nil
}

// WarmRecentHours recomputes the bins of the given hours (the current hour, a closed
// hour whose bin was computed before it ended, or a gap in the newest hours) from one
// read of the events from the oldest of them to the end of the current hour.
func (ws *WarmingService) WarmRecentHours(tenantCtx *tenant.Context, cache interfaces.WriteOnlyAnalyticsCache, missingHourKeys []string) error {
	ctx, cancel := database.StartupContext()
	defer cancel()

	if len(missingHourKeys) == 0 {
		return nil
	}

	log.Printf("Rapid catch-up refresh for tenant '%s' - %d hours", tenantCtx.TenantID, len(missingHourKeys))
	ws.logger.Cache().Info("Starting rapid catch-up refresh", "tenantId", tenantCtx.TenantID, "missingHours", len(missingHourKeys))

	epinets, contentMap, err := ws.warmInputs(tenantCtx)
	if err != nil {
		ws.logger.Cache().Error("Rapid catch-up failed before reading events", "tenantId", tenantCtx.TenantID, "error", err)
		return err
	}
	if len(epinets) == 0 {
		ws.logger.Cache().Info("No epinets found for tenant. Aborting rapid catch-up.", "tenantId", tenantCtx.TenantID)
		return nil
	}

	oldestHour, err := oldestHourOf(missingHourKeys)
	if err != nil {
		ws.logger.Cache().Error("Invalid hour key during rapid catch-up", "tenantId", tenantCtx.TenantID, "error", err)
		return fmt.Errorf("invalid hour key: %w", err)
	}
	endOfCurrentHour := ws.currentTime().UTC().Truncate(time.Hour).Add(time.Hour)

	if err := ws.warmWindow(ctx, tenantCtx, cache, epinets, ws.analyzeEpinets(epinets), contentMap, make(visitorInterner), oldestHour, endOfCurrentHour, missingHourKeys); err != nil {
		ws.logger.Cache().Error("Rapid catch-up failed", "tenantId", tenantCtx.TenantID, "error", err)
		return fmt.Errorf("recent hours warming failed for tenant '%s': %w", tenantCtx.TenantID, err)
	}

	log.Printf("Rapid catch-up completed for tenant '%s'", tenantCtx.TenantID)
	ws.logger.Cache().Info("Rapid catch-up completed", "tenantId", tenantCtx.TenantID)
	return nil
}

// oldestHourOf returns the start of the oldest hour among the keys, in whatever
// order they come (GetRangeCacheStatus lists missing hours oldest first, then
// expired ones in map order).
func oldestHourOf(hourKeys []string) (time.Time, error) {
	var oldest time.Time
	for i, hourKey := range hourKeys {
		hour, err := utilities.ParseHourKeyToDate(hourKey)
		if err != nil {
			return time.Time{}, err
		}
		if i == 0 || hour.Before(oldest) {
			oldest = hour
		}
	}
	return oldest, nil
}
