// Package services provides application-level services that orchestrate
// business logic and coordinate between repositories and domain entities.
package services

import (
	"errors"
	"fmt"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/repositories"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// StoryFragmentFullPayload represents the full editorial payload for a storyfragment
type StoryFragmentFullPayload struct {
	StoryFragment *content.StoryFragmentNode `json:"storyFragment"`
	TractStack    *content.TractStackNode    `json:"tractStack,omitempty"`
	Menu          *content.MenuNode          `json:"menu,omitempty"`
	Panes         []*content.PaneNode        `json:"panes,omitempty"`
}

// StoryFragmentService orchestrates storyfragment operations with cache-first repository pattern
type StoryFragmentService struct {
	logger                *logging.ChanneledLogger
	sessionBeliefService  *SessionBeliefService
	beliefRegistryService *BeliefRegistryService
}

// NewStoryFragmentService creates a new storyfragment service singleton
func NewStoryFragmentService(
	logger *logging.ChanneledLogger,
	sessionBeliefService *SessionBeliefService,
	beliefRegistryService *BeliefRegistryService,
) *StoryFragmentService {
	return &StoryFragmentService{
		logger:                logger,
		sessionBeliefService:  sessionBeliefService,
		beliefRegistryService: beliefRegistryService,
	}
}

// GetAllIDs returns all storyfragment IDs for a tenant by leveraging the robust repository.
func (s *StoryFragmentService) GetAllIDs(tenantCtx *tenant.Context) ([]string, error) {
	start := time.Now()
	storyFragmentRepo := tenantCtx.StoryFragmentRepo()

	// The repository's FindAll method is now the cache-aware entry point.
	storyFragments, err := storyFragmentRepo.FindAll(tenantCtx.TenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to get all storyfragments from repository: %w", err)
	}

	// Extract IDs from the full objects.
	ids := make([]string, len(storyFragments))
	for i, storyFragment := range storyFragments {
		ids[i] = storyFragment.ID
	}

	s.logger.Content().Info("Successfully retrieved all storyfragment IDs", "tenantId", tenantCtx.TenantID, "count", len(ids), "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetAllStoryFragmentIDs", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	return ids, nil
}

// GetByID returns a storyfragment by ID (cache-first via repository)
func (s *StoryFragmentService) GetByID(tenantCtx *tenant.Context, id string) (*content.StoryFragmentNode, error) {
	start := time.Now()
	if id == "" {
		return nil, fmt.Errorf("storyfragment ID cannot be empty")
	}

	storyFragmentRepo := tenantCtx.StoryFragmentRepo()
	storyFragment, err := storyFragmentRepo.FindByID(tenantCtx.TenantID, id)
	if err != nil {
		return nil, fmt.Errorf("failed to get storyfragment %s: %w", id, err)
	}

	s.logger.Content().Info("Successfully retrieved storyfragment by ID", "tenantId", tenantCtx.TenantID, "storyfragmentId", id, "found", storyFragment != nil, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetStoryFragmentByID", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "storyFragmentId", id)

	return storyFragment, nil
}

// GetByIDs returns multiple storyfragments by IDs (cache-first with bulk loading via repository)
func (s *StoryFragmentService) GetByIDs(tenantCtx *tenant.Context, ids []string) ([]*content.StoryFragmentNode, error) {
	start := time.Now()
	if len(ids) == 0 {
		return []*content.StoryFragmentNode{}, nil
	}

	storyFragmentRepo := tenantCtx.StoryFragmentRepo()
	storyFragments, err := storyFragmentRepo.FindByIDs(tenantCtx.TenantID, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to get storyfragments by IDs from repository: %w", err)
	}

	s.logger.Content().Info("Successfully retrieved storyfragments by IDs", "tenantId", tenantCtx.TenantID, "requestedCount", len(ids), "foundCount", len(storyFragments), "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetStoryFragmentsByIDs", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "requestedCount", len(ids))

	return storyFragments, nil
}

// GetBySlug returns a storyfragment by slug (cache-first via repository)
func (s *StoryFragmentService) GetBySlug(tenantCtx *tenant.Context, slug string) (*content.StoryFragmentNode, error) {
	start := time.Now()
	if slug == "" {
		return nil, fmt.Errorf("storyfragment slug cannot be empty")
	}

	storyFragmentRepo := tenantCtx.StoryFragmentRepo()
	storyFragment, err := storyFragmentRepo.FindBySlug(tenantCtx.TenantID, slug)
	if err != nil {
		return nil, fmt.Errorf("failed to get storyfragment by slug %s: %w", slug, err)
	}

	s.logger.Content().Info("Successfully retrieved storyfragment by slug", "tenantId", tenantCtx.TenantID, "slug", slug, "found", storyFragment != nil, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetStoryFragmentBySlug", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "slug", slug)

	return storyFragment, nil
}

// GetFullPayloadBySlug returns a storyfragment with full editorial payload (cache-first)
func (s *StoryFragmentService) GetFullPayloadBySlug(tenantCtx *tenant.Context, slug string) (*StoryFragmentFullPayload, error) {
	start := time.Now()
	if slug == "" {
		return nil, fmt.Errorf("storyfragment slug cannot be empty")
	}

	// Use factory pattern to get repositories from tenant context
	storyFragmentRepo := tenantCtx.StoryFragmentRepo()
	tractStackRepo := tenantCtx.TractStackRepo()
	menuRepo := tenantCtx.MenuRepo()
	paneRepo := tenantCtx.PaneRepo()

	// Get the storyfragment
	storyFragment, err := storyFragmentRepo.FindBySlug(tenantCtx.TenantID, slug)
	if err != nil {
		return nil, fmt.Errorf("failed to get storyfragment by slug %s: %w", slug, err)
	}
	if storyFragment == nil {
		return nil, nil
	}

	payload := &StoryFragmentFullPayload{
		StoryFragment: storyFragment,
	}

	// Get related tractstack
	if storyFragment.TractStackID != "" {
		tractStack, err := tractStackRepo.FindByID(tenantCtx.TenantID, storyFragment.TractStackID)
		if err != nil {
			return nil, fmt.Errorf("failed to get tractstack %s: %w", storyFragment.TractStackID, err)
		}
		payload.TractStack = tractStack
	}

	// Get related menu
	if storyFragment.MenuID != nil && *storyFragment.MenuID != "" {
		menu, err := menuRepo.FindByID(tenantCtx.TenantID, *storyFragment.MenuID)
		if err != nil {
			return nil, fmt.Errorf("failed to get menu %s: %w", *storyFragment.MenuID, err)
		}
		payload.Menu = menu
	}

	// Get related panes
	if len(storyFragment.PaneIDs) > 0 {
		panes, err := paneRepo.FindByIDs(tenantCtx.TenantID, storyFragment.PaneIDs)
		if err != nil {
			return nil, fmt.Errorf("failed to get panes for storyfragment %s: %w", storyFragment.ID, err)
		}
		payload.Panes = panes
	}

	s.logger.Content().Info("Successfully retrieved storyfragment full payload by slug", "tenantId", tenantCtx.TenantID, "slug", slug, "hasMenu", payload.Menu != nil, "hasTractStack", payload.TractStack != nil, "paneCount", len(payload.Panes), "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetFullPayloadBySlug", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "slug", slug)

	return payload, nil
}

// GetHome returns the home storyfragment by reading the home slug from the tenant's configuration.
func (s *StoryFragmentService) GetHome(tenantCtx *tenant.Context, sessionID string) (*content.StoryFragmentNode, error) {
	if tenantCtx == nil || tenantCtx.Config == nil || tenantCtx.Config.BrandConfig == nil {
		return nil, fmt.Errorf("tenant context or configuration is not available")
	}
	start := time.Now()

	homeSlug := tenantCtx.Config.BrandConfig.HomeSlug
	if homeSlug == "" {
		homeSlug = "hello" // Fallback to the default
	}

	storyFragmentRepo := tenantCtx.StoryFragmentRepo()
	storyFragment, err := storyFragmentRepo.FindBySlug(tenantCtx.TenantID, homeSlug)
	if err != nil {
		return nil, fmt.Errorf("failed to get home storyfragment by slug '%s': %w", homeSlug, err)
	}

	// Enrich with metadata (menu, isHome flag, etc.)
	if storyFragment != nil {
		storyFragment = s.EnrichWithMetadata(tenantCtx, storyFragment, sessionID)
	}

	s.logger.Content().Info("Successfully retrieved home storyfragment", "tenantId", tenantCtx.TenantID, "homeSlug", homeSlug, "found", storyFragment != nil, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetHomeStoryFragment", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	return storyFragment, nil
}

// Create creates a new storyfragment, as a draft whatever the request says. Only the
// home page is public at once: a site always has one.
func (s *StoryFragmentService) Create(tenantCtx *tenant.Context, sf *content.StoryFragmentNode) error {
	start := time.Now()
	if sf.ID == "" {
		sf.ID = security.GenerateULID()
	}
	if sf == nil {
		return fmt.Errorf("storyfragment cannot be nil")
	}
	if sf.Title == "" {
		return fmt.Errorf("storyfragment title cannot be empty")
	}
	if sf.Slug == "" {
		return fmt.Errorf("storyfragment slug cannot be empty")
	}
	if sf.TractStackID == "" {
		return fmt.Errorf("tractstack ID cannot be empty")
	}

	sf.IsPublished = sf.Slug == homeSlugOf(tenantCtx)
	if err := tenantCtx.StoryFragmentRepo().StoreWithPanes(tenantCtx.TenantID, sf); err != nil {
		return fmt.Errorf("failed to create storyfragment %s: %w", sf.ID, err)
	}
	s.refreshRegistry(tenantCtx, sf.ID)

	s.logger.Content().Info("Successfully created storyfragment", "tenantId", tenantCtx.TenantID, "storyfragmentId", sf.ID, "title", sf.Title, "slug", sf.Slug, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for CreateStoryFragment", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "storyFragmentId", sf.ID)

	return nil
}

// ErrHomePageIsPublic refuses to make the home page a draft.
var ErrHomePageIsPublic = errors.New("The home page is always published. Make another page the home page first.")

// homeSlugOf is the slug of the site's home page.
func homeSlugOf(tenantCtx *tenant.Context) string {
	if cfg := tenantCtx.CurrentConfig(); cfg != nil && cfg.BrandConfig != nil && cfg.BrandConfig.HomeSlug != "" {
		return cfg.BrandConfig.HomeSlug
	}
	return "hello"
}

// SetPublished publishes a page, or makes it a draft again. found is false when there is
// no such page.
func (s *StoryFragmentService) SetPublished(tenantCtx *tenant.Context, id string, published bool) (bool, error) {
	page, err := s.GetByID(tenantCtx, id)
	if err != nil || page == nil {
		return false, err
	}
	if !published && page.Slug == homeSlugOf(tenantCtx) {
		return true, ErrHomePageIsPublic
	}
	if page.IsPublished == published {
		return true, nil
	}
	return tenantCtx.StoryFragmentRepo().SetPublished(tenantCtx.TenantID, id, published, time.Now().UTC())
}

// Delete deletes a storyfragment
func (s *StoryFragmentService) Delete(tenantCtx *tenant.Context, id string) error {
	start := time.Now()
	if id == "" {
		return fmt.Errorf("storyfragment ID cannot be empty")
	}

	storyFragmentRepo := tenantCtx.StoryFragmentRepo()

	existing, err := storyFragmentRepo.FindByID(tenantCtx.TenantID, id)
	if err != nil {
		return fmt.Errorf("failed to verify storyfragment %s exists: %w", id, err)
	}
	if existing == nil {
		return fmt.Errorf("storyfragment %s not found", id)
	}

	err = storyFragmentRepo.Delete(tenantCtx.TenantID, id)
	if err != nil {
		return fmt.Errorf("failed to delete storyfragment %s: %w", id, err)
	}
	tenantCtx.CacheManager.InvalidateStoryfragmentBeliefRegistry(tenantCtx.TenantID, id)

	s.logger.Content().Info("Successfully deleted storyfragment", "tenantId", tenantCtx.TenantID, "storyfragmentId", id, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for DeleteStoryFragment", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "storyFragmentId", id)

	return nil
}

// EnrichWithMetadata returns a copy of a page with its menu, home flag and code hooks as they
// are now. The page it is given is the cached one, which all requests share.
func (s *StoryFragmentService) EnrichWithMetadata(tenantCtx *tenant.Context, cached *content.StoryFragmentNode, sessionID string) *content.StoryFragmentNode {
	enriched := *cached
	storyFragment := &enriched

	// 1. Set IsHome flag
	homeSlug := ""
	if tenantCtx.Config != nil && tenantCtx.Config.BrandConfig != nil {
		homeSlug = tenantCtx.Config.BrandConfig.HomeSlug
	}
	if homeSlug == "" {
		homeSlug = "hello"
	}
	storyFragment.IsHome = (storyFragment.Slug == homeSlug)

	// 2. Load and attach Menu
	if storyFragment.MenuID != nil {
		menuRepo := tenantCtx.MenuRepo()
		menu, err := menuRepo.FindByID(tenantCtx.TenantID, *storyFragment.MenuID)
		if err != nil {
			s.logger.Content().Debug("Failed to load menu for storyfragment", "menuId", *storyFragment.MenuID, "error", err)
		} else {
			storyFragment.Menu = menu
		}
	}

	// 3. Extract and attach CodeHookTargets with options.
	// Always recompute from the (cache-first) panes rather than short-circuiting
	// on a non-nil map, so a newly added/changed codehook pane is reflected
	// without depending on the storyfragment cache being reset.
	if len(storyFragment.PaneIDs) > 0 {
		paneRepo := tenantCtx.PaneRepo()
		panes, err := paneRepo.FindByIDs(tenantCtx.TenantID, storyFragment.PaneIDs)
		if err != nil {
			s.logger.Content().Debug("Failed to load panes for codeHook extraction", "error", err)
		} else {
			codeHookTargets := make(map[string]string)
			for _, pane := range panes {
				if pane != nil && pane.CodeHookTarget != nil && *pane.CodeHookTarget != "" {
					// Map paneId to target
					codeHookTargets[pane.ID] = *pane.CodeHookTarget

					// Map paneId-target to options if available
					if pane.CodeHookPayload != nil {
						if optionsStr, ok := pane.CodeHookPayload["options"]; ok {
							key := pane.ID + "-" + *pane.CodeHookTarget
							codeHookTargets[key] = optionsStr
						}
					}
				}
			}
			storyFragment.CodeHookTargets = codeHookTargets
		}
	}

	// 4. Session belief context warming
	if sessionID != "" {
		_, err := s.sessionBeliefService.CreateSessionBeliefContext(tenantCtx, sessionID, storyFragment.ID)
		if err != nil {
			s.logger.Content().Debug("Failed to create session belief context", "error", err)
		}
	}

	return storyFragment
}

// impressionFromNode reads one stored pane node as an impression for the visitor. A
// node counts only when it is an impression and its id and four fields are non-empty
// strings, so a missing or non-string field never reaches the visitor as null.
func impressionFromNode(paneID string, node map[string]any) (map[string]any, bool) {
	if nodeType, _ := node["nodeType"].(string); nodeType != "Impression" {
		return nil, false
	}
	if tagName, _ := node["tagName"].(string); tagName != "impression" {
		return nil, false
	}
	impression := map[string]any{
		"nodeType": "Impression",
		"tagName":  "impression",
		"parentId": paneID,
	}
	for _, field := range []string{"id", "title", "body", "buttonText", "actionsLisp"} {
		value, _ := node[field].(string)
		if value == "" {
			return nil, false
		}
		impression[field] = value
	}
	return impression, true
}

// GetImpressionsByPaneIDs retrieves interaction metrics for a specific set of panes.
func (s *StoryFragmentService) GetImpressionsByPaneIDs(tenantCtx *tenant.Context, paneIDs []string) ([]map[string]any, error) {
	start := time.Now()

	s.logger.Content().Debug("=== IMPRESSIONS DEBUG START ===", "paneIDsCount", len(paneIDs), "paneIDs", paneIDs)

	if len(paneIDs) == 0 {
		s.logger.Content().Debug("No pane IDs provided for impressions")
		return []map[string]any{}, nil
	}

	// Get the pane repository from tenant context
	paneRepo := tenantCtx.PaneRepo()

	// Use the existing bulk pane retrieval method
	panes, err := paneRepo.FindByIDs(tenantCtx.TenantID, paneIDs)
	if err != nil {
		s.logger.Content().Debug("Failed to get panes for impressions", "error", err.Error())
		return nil, fmt.Errorf("failed to get panes for impressions: %w", err)
	}

	s.logger.Content().Debug("Retrieved panes for impressions", "panesCount", len(panes))

	var impressions []map[string]any

	// Extract impressions from each pane's OptionsPayload.nodes
	for i, pane := range panes {
		s.logger.Content().Debug("Processing pane", "index", i, "paneID", pane.ID, "hasOptionsPayload", pane.OptionsPayload != nil)

		if pane == nil || pane.OptionsPayload == nil {
			s.logger.Content().Debug("Skipping pane - nil or no options payload", "paneID", pane.ID)
			continue
		}

		// Check if pane has nodes in its OptionsPayload
		if nodes, exists := pane.OptionsPayload["nodes"]; exists {
			s.logger.Content().Debug("Found nodes in pane options payload", "paneID", pane.ID, "nodesType", fmt.Sprintf("%T", nodes))

			if nodesArray, ok := nodes.([]any); ok {
				s.logger.Content().Debug("Nodes is array", "paneID", pane.ID, "nodeCount", len(nodesArray))

				// Iterate through nodes looking for impressions
				for j, nodeInterface := range nodesArray {
					nodeMap, ok := nodeInterface.(map[string]any)
					if !ok {
						s.logger.Content().Debug("Node is not a map", "paneID", pane.ID, "nodeIndex", j, "nodeType", fmt.Sprintf("%T", nodeInterface))
						continue
					}
					impression, ok := impressionFromNode(pane.ID, nodeMap)
					if !ok {
						s.logger.Content().Debug("Node is not a complete impression", "paneID", pane.ID, "nodeIndex", j, "nodeType", nodeMap["nodeType"], "tagName", nodeMap["tagName"])
						continue
					}
					s.logger.Content().Debug("Adding impression to results", "paneID", pane.ID, "impressionID", impression["id"])
					impressions = append(impressions, impression)
				}
			} else {
				s.logger.Content().Debug("Nodes is not an array", "paneID", pane.ID, "nodesType", fmt.Sprintf("%T", nodes))
			}
		} else {
			s.logger.Content().Debug("No nodes field in pane options payload", "paneID", pane.ID, "optionsKeys", func() []string {
				keys := make([]string, 0, len(pane.OptionsPayload))
				for k := range pane.OptionsPayload {
					keys = append(keys, k)
				}
				return keys
			}())
		}
	}

	s.logger.Content().Debug("=== IMPRESSIONS DEBUG END ===",
		"finalImpressionCount", len(impressions),
		"duration", time.Since(start))

	return impressions, nil
}

// refreshRegistry rebuilds a saved page's belief registry.
func (s *StoryFragmentService) refreshRegistry(tenantCtx *tenant.Context, id string) {
	if _, err := s.beliefRegistryService.Refresh(tenantCtx, id); err != nil {
		s.logger.Content().Error("Failed to rebuild belief registry after a page save", "error", err, "storyFragmentId", id, "tenantId", tenantCtx.TenantID)
	}
}

// UpdateComplete updates a storyfragment with complete payload including topics and description
func (s *StoryFragmentService) UpdateComplete(tenantCtx *tenant.Context, payload *content.StoryFragmentCompletePayload) error {
	start := time.Now()

	if payload == nil {
		return fmt.Errorf("payload cannot be nil")
	}
	if payload.ID == "" {
		return fmt.Errorf("storyfragment ID cannot be empty")
	}
	if payload.Title == "" {
		return fmt.Errorf("storyfragment title cannot be empty")
	}
	if payload.Slug == "" {
		return fmt.Errorf("storyfragment slug cannot be empty")
	}
	if payload.TractStackID == "" {
		return fmt.Errorf("tractstack ID cannot be empty")
	}

	storyFragmentRepo := tenantCtx.StoryFragmentRepo()

	// Verify storyfragment exists
	existing, err := storyFragmentRepo.FindByID(tenantCtx.TenantID, payload.ID)
	if err != nil {
		return fmt.Errorf("failed to verify storyfragment %s exists: %w", payload.ID, err)
	}
	if existing == nil {
		return fmt.Errorf("storyfragment %s not found", payload.ID)
	}

	if err := storyFragmentRepo.UpdateComplete(tenantCtx.TenantID, &payload.StoryFragmentNode, payload.Topics, payload.Description); err != nil {
		return fmt.Errorf("failed to update storyfragment %s: %w", payload.ID, err)
	}
	s.refreshRegistry(tenantCtx, payload.ID)
	// The old slug now answers with a 301 to the new one.
	if existing.Slug != payload.Slug {
		if err := pageMoved(tenantCtx.RedirectRepo(), tenantCtx.TenantID, existing.Slug, payload.Slug); err != nil {
			s.logger.Content().Error("Failed to record a redirect for a moved page", "error", err, "from", existing.Slug, "to", payload.Slug, "tenantId", tenantCtx.TenantID)
		}
	}

	s.logger.Content().Info("Successfully updated storyfragment complete", "tenantId", tenantCtx.TenantID, "storyfragmentId", payload.ID, "title", payload.Title, "slug", payload.Slug, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for UpdateStoryFragmentComplete", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "storyFragmentId", payload.ID)

	return nil
}

// SearchMetadata calls the repository to perform a prefix search on storyfragment metadata.
func (s *StoryFragmentService) SearchMetadata(tenantCtx *tenant.Context, term string) ([]repositories.FTSResult, error) {
	repo := tenantCtx.StoryFragmentRepo()
	return repo.SearchMetadata(tenantCtx.TenantID, term)
}
