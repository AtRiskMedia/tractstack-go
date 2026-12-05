// in: internal/application/services/warming_service.go

// Package services provides startup warming orchestration
package services

import (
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
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/templates"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

const (
	eventCountThreshold = 200000
	weeklyBatchSize     = 168 // 7 days * 24 hours
)

// EpinetAnalysis contains the results of a structural analysis for a specific Epinet.
type EpinetAnalysis struct {
	BeliefValues     map[string]bool
	IdentifyAsValues map[string]bool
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

func (ws *WarmingService) countEventsInRange(tenantCtx *tenant.Context, startTime, endTime time.Time) (int, error) {
	var actionCount, beliefCount int
	err := tenantCtx.Database.Conn.QueryRow(countActionEventsQuery, startTime, endTime).Scan(&actionCount)
	if err != nil {
		return 0, fmt.Errorf("failed to count action events: %w", err)
	}
	err = tenantCtx.Database.Conn.QueryRow(countBeliefEventsQuery, startTime, endTime).Scan(&beliefCount)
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

func (ws *WarmingService) getActionEventsForRange(tenantCtx *tenant.Context, startTime, endTime time.Time, analysis *EpinetAnalysis) ([]analytics.ActionEvent, error) {
	var events []analytics.ActionEvent
	if len(analysis.ActionVerbs) == 0 {
		return events, nil
	}

	args := []any{startTime, endTime}
	for verb := range analysis.ActionVerbs {
		args = append(args, verb)
	}
	query := actionEventsQuery(len(analysis.ActionVerbs))

	rows, err := tenantCtx.Database.Conn.Query(query, args...)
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
			log.Printf("WARN: Failed to scan action event row: %v", err)
			ws.logger.Cache().Warn("Failed to scan action event row", "error", err)
			continue
		}
		createdAt, err := ws.parseTimestamp(createdAtStr)
		if err != nil {
			log.Printf("WARN: Failed to parse created_at timestamp '%s': %v", createdAtStr, err)
			ws.logger.Cache().Warn("Failed to parse created_at timestamp", "timestamp", createdAtStr, "error", err)
			continue
		}
		event.CreatedAt = createdAt
		events = append(events, event)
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
		BeliefValues:     make(map[string]bool),
		IdentifyAsValues: make(map[string]bool),
		ActionVerbs:      make(map[string]bool),
		ActionTypes:      make(map[string]bool),
		ObjectIDs:        make(map[string]bool),
	}
	for _, epinet := range epinets {
		for _, step := range epinet.Steps {
			switch step.GateType {
			case "belief":
				for _, val := range step.Values {
					analysis.BeliefValues[val] = true
				}
			case "identifyAs":
				for _, val := range step.Values {
					analysis.IdentifyAsValues[val] = true
				}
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

func (ws *WarmingService) getTTLForHour(hourKey string) time.Duration {
	now := time.Now().UTC()
	currentHour := utilities.FormatHourKey(time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), 0, 0, 0, time.UTC))
	if hourKey == currentHour {
		return config.CurrentHourTTL
	}
	return 24 * time.Hour
}

func (ws *WarmingService) getHourKeysForBatch(startHourOffset, endHourOffset int) []string {
	now := time.Now().UTC()
	var hourKeys []string
	for i := startHourOffset; i < endHourOffset; i++ {
		hourTime := now.Add(-time.Duration(i) * time.Hour)
		hourKey := utilities.FormatHourKey(hourTime)
		hourKeys = append(hourKeys, hourKey)
	}
	return hourKeys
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

func (ws *WarmingService) getKnownFingerprints(tenantCtx *tenant.Context) (map[string]bool, error) {
	query := `SELECT id, CASE WHEN lead_id IS NOT NULL THEN 1 ELSE 0 END as is_known FROM fingerprints`
	rows, err := tenantCtx.Database.Conn.Query(query)
	if err != nil {
		return nil, err
	}
	defer func(rows *sql.Rows) {
		err := rows.Close()
		if err != nil {
			ws.logger.Cache().Error("Failed to close rows in getKnownFingerprints", "error", err)
		}
	}(rows)

	knownFingerprints := make(map[string]bool)
	for rows.Next() {
		var fingerprintID string
		var isKnown bool
		if err := rows.Scan(&fingerprintID, &isKnown); err != nil {
			return nil, err
		}
		knownFingerprints[fingerprintID] = isKnown
	}
	return knownFingerprints, nil
}

func (ws *WarmingService) getBeliefEventsForRange(tenantCtx *tenant.Context, startTime, endTime time.Time, analysis *EpinetAnalysis) ([]analytics.BeliefEvent, error) {
	var events []analytics.BeliefEvent
	if len(analysis.BeliefValues) == 0 && len(analysis.IdentifyAsValues) == 0 {
		return events, nil
	}

	query, valueArgs := beliefEventsQuery(analysis)
	args := append([]any{startTime, endTime}, valueArgs...)

	rows, err := tenantCtx.Database.Conn.Query(query, args...)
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
			log.Printf("WARN: Failed to scan belief event row: %v", err)
			ws.logger.Cache().Warn("Failed to scan belief event row", "error", err)
			continue
		}
		updatedAt, err := ws.parseTimestamp(updatedAtStr)
		if err != nil {
			log.Printf("WARN: Failed to parse updated_at timestamp '%s': %v", updatedAtStr, err)
			ws.logger.Cache().Warn("Failed to parse updated_at timestamp", "timestamp", updatedAtStr, "error", err)
			continue
		}
		event.UpdatedAt = updatedAt
		events = append(events, event)
	}
	return events, nil
}

// beliefEventsQuery is the warm's belief query for the analysis' values (at least
// one belief or identifyAs value), with the value arguments that follow the start
// and end times; it is served by idx_heldbeliefs_updated_at.
func beliefEventsQuery(analysis *EpinetAnalysis) (string, []any) {
	var conditions []string
	var args []any

	if len(analysis.IdentifyAsValues) > 0 {
		placeholders := strings.Repeat("?,", len(analysis.IdentifyAsValues)-1) + "?"
		conditions = append(conditions, fmt.Sprintf("(b.scale = 'custom' AND hb.object IN (%s))", placeholders))
		for val := range analysis.IdentifyAsValues {
			args = append(args, val)
		}
	}

	if len(analysis.BeliefValues) > 0 {
		placeholders := strings.Repeat("?,", len(analysis.BeliefValues)-1) + "?"
		conditions = append(conditions, fmt.Sprintf("(b.scale != 'custom' AND hb.verb IN (%s))", placeholders))
		for val := range analysis.BeliefValues {
			args = append(args, val)
		}
	}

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

func (ws *WarmingService) buildStepsFromEvents(epinet types.EpinetConfig, actionEvents []analytics.ActionEvent, beliefEvents []analytics.BeliefEvent, contentMap map[string]types.FullContentMapItem, knownFingerprints map[string]bool, ids visitorInterner) map[string]*types.HourlyEpinetStepData {
	type potentialNode struct {
		id        string
		name      string
		stepIndex int
	}
	visitorJourneys := make(map[string][]potentialNode)

	for _, event := range actionEvents {
		if _, exists := contentMap[event.ObjectID]; !exists {
			continue
		}
		for stepIndex, step := range epinet.Steps {
			if ws.eventMatchesStep(event, step) {
				nodeID := ws.getStepNodeID(step, event.ObjectID, event.Verb)
				nodeName := ws.getNodeName(step, event.ObjectID, contentMap, event.Verb)
				visitorJourneys[event.FingerprintID] = append(visitorJourneys[event.FingerprintID], potentialNode{
					id:        nodeID,
					name:      nodeName,
					stepIndex: stepIndex + 1,
				})
			}
		}
	}

	for _, event := range beliefEvents {
		for stepIndex, step := range epinet.Steps {
			if ws.beliefEventMatchesStep(event, step) {
				var matchedValue string
				if event.BeliefScale == "custom" && event.Object != nil {
					matchedValue = *event.Object
				} else {
					matchedValue = event.Verb
				}
				nodeID := ws.getStepNodeID(step, event.BeliefSlug, matchedValue)
				nodeName := ws.getNodeName(step, event.BeliefTitle, contentMap, matchedValue)
				visitorJourneys[event.FingerprintID] = append(visitorJourneys[event.FingerprintID], potentialNode{
					id:        nodeID,
					name:      nodeName,
					stepIndex: stepIndex + 1,
				})
			}
		}
	}

	finalSteps := make(map[string]*types.HourlyEpinetStepData)

	for visitorID, journey := range visitorJourneys {
		sort.Slice(journey, func(i, j int) bool {
			return journey[i].stepIndex < journey[j].stepIndex
		})

		validStepsAchieved := make(map[int]bool)
		for _, node := range journey {
			if len(validStepsAchieved) == 0 || validStepsAchieved[node.stepIndex-1] {
				if finalSteps[node.id] == nil {
					finalSteps[node.id] = &types.HourlyEpinetStepData{
						Visitors:  make(map[string]bool),
						Name:      node.name,
						StepIndex: node.stepIndex,
					}
				}
				finalSteps[node.id].Visitors[ids.intern(visitorID)] = knownFingerprints[visitorID]
				validStepsAchieved[node.stepIndex] = true
			}
		}
	}

	return finalSteps
}

func (ws *WarmingService) getStepNodeID(step types.EpinetStep, contextID string, matchedValue string) string {
	parts := []string{step.GateType}
	switch step.GateType {
	case "belief", "identifyAs":
		sanitizedValue := strings.ReplaceAll(matchedValue, " ", "-")
		parts = append(parts, contextID, sanitizedValue)
	case "commitmentAction", "conversionAction":
		parts = append(parts, step.ObjectType, matchedValue, contextID)
	}
	return strings.Join(parts, "_")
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

// WarmHourlyEpinetData pre-computes analytics bins for Epinets over a historical time range.
func (ws *WarmingService) WarmHourlyEpinetData(tenantCtx *tenant.Context, cache interfaces.WriteOnlyAnalyticsCache, hoursBack int) error {
	const fullAnalyticsRange = utilities.MaxAnalyticsHour + 1

	log.Printf("Starting analytics cache warming for tenant '%s' - full %d hour range (requested: %d)",
		tenantCtx.TenantID, fullAnalyticsRange, hoursBack)
	ws.logger.Cache().Info("Starting analytics cache warming", "tenantId", tenantCtx.TenantID, "range", fullAnalyticsRange, "requestedHours", hoursBack)

	epinets, err := ws.getEpinets(tenantCtx)
	if err != nil || len(epinets) == 0 {
		log.Printf("No epinets found for tenant '%s'. Aborting analytics warming task.", tenantCtx.TenantID)
		ws.logger.Cache().Info("No epinets found for tenant. Aborting analytics warming task.", "tenantId", tenantCtx.TenantID)
		return nil
	}
	cachedContentMap, err := ws.contentMapService.GetCachedContentMap(tenantCtx)
	if err != nil {
		ws.logger.Cache().Error("Could not get content map for analytics warming", "tenantId", tenantCtx.TenantID, "error", err)
		return fmt.Errorf("could not get content map for warming: %w", err)
	}
	contentMap := make(map[string]types.FullContentMapItem, len(cachedContentMap))
	for _, item := range cachedContentMap {
		contentMap[item.ID] = item
	}

	now := time.Now().UTC()
	fullRangeStartTime := now.Add(-time.Duration(fullAnalyticsRange) * time.Hour)

	estimatedEvents, err := ws.countEventsInRange(tenantCtx, fullRangeStartTime, now)
	if err != nil {
		estimatedEvents = eventCountThreshold + 1
	}

	batchSizeInHours := fullAnalyticsRange
	if estimatedEvents > eventCountThreshold {
		batchSizeInHours = weeklyBatchSize
	}

	ids := make(visitorInterner)
	for startHourOffset := 0; startHourOffset < fullAnalyticsRange; startHourOffset += batchSizeInHours {
		endHourOffset := min(startHourOffset+batchSizeInHours, fullAnalyticsRange)
		batchStartTime := now.Add(-time.Duration(endHourOffset) * time.Hour)
		batchEndTime := now.Add(-time.Duration(startHourOffset) * time.Hour)

		knownFingerprints, err := ws.getKnownFingerprints(tenantCtx)
		if err != nil {
			ws.logger.Cache().Error("Analytics warming batch failed: could not get known fingerprints", "tenantId", tenantCtx.TenantID, "error", err)
			return fmt.Errorf("batch failed for tenant '%s': could not get known fingerprints: %w", tenantCtx.TenantID, err)
		}

		analysis := ws.analyzeEpinets(epinets)
		allActionEvents, err := ws.getActionEventsForRange(tenantCtx, batchStartTime, batchEndTime, analysis)
		if err != nil {
			ws.logger.Cache().Error("Analytics warming batch failed: could not get action events", "tenantId", tenantCtx.TenantID, "error", err)
			return fmt.Errorf("batch failed for tenant '%s': could not get action events: %w", tenantCtx.TenantID, err)
		}
		allBeliefEvents, err := ws.getBeliefEventsForRange(tenantCtx, batchStartTime, batchEndTime, analysis)
		if err != nil {
			ws.logger.Cache().Error("Analytics warming batch failed: could not get belief events", "tenantId", tenantCtx.TenantID, "error", err)
			return fmt.Errorf("batch failed for tenant '%s': could not get belief events: %w", tenantCtx.TenantID, err)
		}

		eventsByHour := ws.groupEventsByHour(allActionEvents, allBeliefEvents)
		batchHourKeys := ws.getHourKeysForBatch(startHourOffset, endHourOffset)

		for _, hourKey := range batchHourKeys {
			for _, epinet := range epinets {
				events, hasEvents := eventsByHour[hourKey]

				var steps map[string]*types.HourlyEpinetStepData
				if hasEvents {
					steps = ws.buildStepsFromEvents(epinet, events.ActionEvents, events.BeliefEvents, contentMap, knownFingerprints, ids)
				} else {
					steps = make(map[string]*types.HourlyEpinetStepData)
				}

				bin := &types.HourlyEpinetBin{
					Data: &types.HourlyEpinetData{
						Steps:       steps,
						Transitions: make(map[string]map[string]*types.HourlyEpinetTransitionData),
					},
					ComputedAt: time.Now().UTC(),
					TTL:        ws.getTTLForHour(hourKey),
				}
				cache.SetHourlyEpinetBin(tenantCtx.TenantID, epinet.ID, hourKey, bin)
			}
		}
	}

	log.Printf("Analytics cache warming process for tenant '%s' completed successfully.", tenantCtx.TenantID)
	ws.logger.Cache().Info("Analytics cache warming process completed successfully", "tenantId", tenantCtx.TenantID)
	return nil
}

// WarmRecentHours ensures analytics bins for the most recent hours are computed and cached.
func (ws *WarmingService) WarmRecentHours(tenantCtx *tenant.Context, cache interfaces.WriteOnlyAnalyticsCache, missingHourKeys []string) error {
	if len(missingHourKeys) == 0 {
		return nil
	}

	log.Printf("Rapid catch-up refresh for tenant '%s' - %d hours", tenantCtx.TenantID, len(missingHourKeys))
	ws.logger.Cache().Info("Starting rapid catch-up refresh", "tenantId", tenantCtx.TenantID, "missingHours", len(missingHourKeys))

	epinets, err := ws.getEpinets(tenantCtx)
	if err != nil || len(epinets) == 0 {
		ws.logger.Cache().Info("No epinets found for tenant. Aborting rapid catch-up.", "tenantId", tenantCtx.TenantID)
		return nil
	}

	cachedContentMap, err := ws.contentMapService.GetCachedContentMap(tenantCtx)
	if err != nil {
		ws.logger.Cache().Error("Could not get content map for rapid catch-up", "tenantId", tenantCtx.TenantID, "error", err)
		return fmt.Errorf("could not get content map for rapid catch-up: %w", err)
	}
	contentMap := make(map[string]types.FullContentMapItem, len(cachedContentMap))
	for _, item := range cachedContentMap {
		contentMap[item.ID] = item
	}

	now := time.Now().UTC()
	oldestHour, err := oldestHourOf(missingHourKeys)
	if err != nil {
		ws.logger.Cache().Error("Invalid hour key during rapid catch-up", "tenantId", tenantCtx.TenantID, "error", err)
		return fmt.Errorf("invalid hour key: %w", err)
	}

	analysis := ws.analyzeEpinets(epinets)
	allActionEvents, err := ws.getActionEventsForRange(tenantCtx, oldestHour, now, analysis)
	if err != nil {
		ws.logger.Cache().Error("Failed to get action events for rapid catch-up", "tenantId", tenantCtx.TenantID, "error", err)
		return fmt.Errorf("failed to get action events: %w", err)
	}
	allBeliefEvents, err := ws.getBeliefEventsForRange(tenantCtx, oldestHour, now, analysis)
	if err != nil {
		ws.logger.Cache().Error("Failed to get belief events for rapid catch-up", "tenantId", tenantCtx.TenantID, "error", err)
		return fmt.Errorf("failed to get belief events: %w", err)
	}

	eventsByHour := ws.groupEventsByHour(allActionEvents, allBeliefEvents)

	knownFingerprints, err := ws.getKnownFingerprints(tenantCtx)
	if err != nil {
		ws.logger.Cache().Error("Recent hours warming failed: could not get known fingerprints", "tenantId", tenantCtx.TenantID, "error", err)
		return fmt.Errorf("recent hours warming failed for tenant '%s': could not get known fingerprints: %w", tenantCtx.TenantID, err)
	}

	ids := make(visitorInterner)
	for _, hourKey := range missingHourKeys {
		for _, epinet := range epinets {
			events, hasEvents := eventsByHour[hourKey]

			var steps map[string]*types.HourlyEpinetStepData
			if hasEvents {
				steps = ws.buildStepsFromEvents(epinet, events.ActionEvents, events.BeliefEvents, contentMap, knownFingerprints, ids)
			} else {
				steps = make(map[string]*types.HourlyEpinetStepData)
			}

			bin := &types.HourlyEpinetBin{
				Data: &types.HourlyEpinetData{
					Steps:       steps,
					Transitions: make(map[string]map[string]*types.HourlyEpinetTransitionData),
				},
				ComputedAt: time.Now().UTC(),
				TTL:        ws.getTTLForHour(hourKey),
			}
			cache.SetHourlyEpinetBin(tenantCtx.TenantID, epinet.ID, hourKey, bin)
		}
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
