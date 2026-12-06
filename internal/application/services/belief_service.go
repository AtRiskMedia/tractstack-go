// Package services provides application-level services that orchestrate
// business logic and coordinate between repositories and domain entities.
package services

import (
	"fmt"
	"regexp"
	"sort"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/repositories"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// BeliefService orchestrates belief operations with cache-first repository pattern
type BeliefService struct {
	logger            *logging.ChanneledLogger
	contentMapService *ContentMapService
}

// NewBeliefService creates a new belief service singleton
func NewBeliefService(logger *logging.ChanneledLogger, contentMapService *ContentMapService) *BeliefService {
	return &BeliefService{
		logger:            logger,
		contentMapService: contentMapService,
	}
}

// GetAllIDs returns all belief IDs for a tenant by leveraging the robust repository.
func (s *BeliefService) GetAllIDs(tenantCtx *tenant.Context) ([]string, error) {
	start := time.Now()
	beliefRepo := tenantCtx.BeliefRepo()

	// The repository's FindAll method is now the cache-aware entry point.
	beliefs, err := beliefRepo.FindAll(tenantCtx.TenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to get all beliefs from repository: %w", err)
	}

	// Extract IDs from the full objects.
	ids := make([]string, len(beliefs))
	for i, belief := range beliefs {
		ids[i] = belief.ID
	}

	s.logger.Content().Info("Successfully retrieved all belief IDs", "tenantId", tenantCtx.TenantID, "count", len(ids), "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetAllBeliefIDs", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	return ids, nil
}

// GetByID returns a belief by ID (cache-first via repository)
func (s *BeliefService) GetByID(tenantCtx *tenant.Context, id string) (*content.BeliefNode, error) {
	start := time.Now()
	if id == "" {
		return nil, fmt.Errorf("belief ID cannot be empty")
	}

	beliefRepo := tenantCtx.BeliefRepo()
	belief, err := beliefRepo.FindByID(tenantCtx.TenantID, id)
	if err != nil {
		return nil, fmt.Errorf("failed to get belief %s: %w", id, err)
	}

	s.logger.Content().Info("Successfully retrieved belief by ID", "tenantId", tenantCtx.TenantID, "beliefId", id, "found", belief != nil, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetBeliefByID", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "beliefId", id)

	return belief, nil
}

// GetByIDs returns multiple beliefs by IDs (cache-first with bulk loading via repository)
func (s *BeliefService) GetByIDs(tenantCtx *tenant.Context, ids []string) ([]*content.BeliefNode, error) {
	start := time.Now()
	if len(ids) == 0 {
		return []*content.BeliefNode{}, nil
	}

	beliefRepo := tenantCtx.BeliefRepo()
	beliefs, err := beliefRepo.FindByIDs(tenantCtx.TenantID, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to get beliefs by IDs from repository: %w", err)
	}

	s.logger.Content().Info("Successfully retrieved beliefs by IDs", "tenantId", tenantCtx.TenantID, "requestedCount", len(ids), "foundCount", len(beliefs), "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetBeliefsByIDs", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "requestedCount", len(ids))

	return beliefs, nil
}

// GetBySlug returns a belief by slug (cache-first via repository)
func (s *BeliefService) GetBySlug(tenantCtx *tenant.Context, slug string) (*content.BeliefNode, error) {
	start := time.Now()
	if slug == "" {
		return nil, fmt.Errorf("belief slug cannot be empty")
	}

	beliefRepo := tenantCtx.BeliefRepo()
	belief, err := beliefRepo.FindBySlug(tenantCtx.TenantID, slug)
	if err != nil {
		return nil, fmt.Errorf("failed to get belief by slug %s: %w", slug, err)
	}

	s.logger.Content().Info("Successfully retrieved belief by slug", "tenantId", tenantCtx.TenantID, "slug", slug, "found", belief != nil, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetBeliefBySlug", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "slug", slug)

	return belief, nil
}

// MaxBeliefValueLength caps, in bytes, a belief custom value (validateBelief)
// and a visitor's belief verb or IDENTIFY_AS object (processBelief), so every
// value the editor accepts is also accepted from a visitor. The frontend's
// MAX_BELIEF_VALUE_LENGTH (utils/api/beliefHelpers.ts) must match.
const MaxBeliefValueLength = 128

// validateBelief performs validation on a belief's fields.
func (s *BeliefService) validateBelief(belief *content.BeliefNode) error {
	// Slug must be alphabetic only
	slugRegex := regexp.MustCompile("^[a-zA-Z]+$")
	if !slugRegex.MatchString(belief.Slug) {
		return fmt.Errorf("belief slug '%s' is invalid; must contain only letters (a-z, A-Z)", belief.Slug)
	}

	// Custom values must contain only allowed characters
	if belief.Scale == "custom" {
		valueRegex := regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9?!]*( [a-zA-Z0-9?!]+)*$")
		for _, value := range belief.CustomValues {
			if len(value) > MaxBeliefValueLength {
				return fmt.Errorf("custom value '%s' is too long: at most %d characters", value, MaxBeliefValueLength)
			}
			if !valueRegex.MatchString(value) {
				return fmt.Errorf("custom value '%s' is invalid: must start with a letter and use only letters, numbers, !, ?, and single spaces (no trailing space)", value)
			}
		}
	}

	return nil
}

// Create creates a new belief
func (s *BeliefService) Create(tenantCtx *tenant.Context, belief *content.BeliefNode) error {
	start := time.Now()
	if belief == nil {
		return fmt.Errorf("belief cannot be nil")
	}
	if belief.ID == "" {
		belief.ID = security.GenerateULID()
	}

	// Emptiness checks
	if belief.Title == "" {
		return fmt.Errorf("belief title cannot be empty")
	}
	if belief.Slug == "" {
		return fmt.Errorf("belief slug cannot be empty")
	}
	if belief.Scale == "" {
		return fmt.Errorf("belief scale cannot be empty")
	}

	// Stricter validation
	if err := s.validateBelief(belief); err != nil {
		return err
	}

	beliefRepo := tenantCtx.BeliefRepo()
	err := beliefRepo.Store(tenantCtx.TenantID, belief)
	if err != nil {
		return fmt.Errorf("failed to create belief %s: %w", belief.ID, err)
	}

	// Surgically add the new item to the item cache and the master ID list
	tenantCtx.CacheManager.SetBelief(tenantCtx.TenantID, belief)
	tenantCtx.CacheManager.AddBeliefID(tenantCtx.TenantID, belief.ID)
	if err := s.contentMapService.RefreshContentMap(tenantCtx, tenantCtx.GetCacheManager()); err != nil {
		s.logger.Content().Error("Failed to refresh content map after belief creation",
			"error", err, "beliefId", belief.ID, "tenantId", tenantCtx.TenantID)
	}

	s.logger.Content().Info("Successfully created belief", "tenantId", tenantCtx.TenantID, "beliefId", belief.ID, "title", belief.Title, "slug", belief.Slug, "scale", belief.Scale, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for CreateBelief", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "beliefId", belief.ID)

	return nil
}

// Update updates an existing belief
func (s *BeliefService) Update(tenantCtx *tenant.Context, belief *content.BeliefNode) error {
	start := time.Now()
	if belief == nil {
		return fmt.Errorf("belief cannot be nil")
	}
	if belief.ID == "" {
		return fmt.Errorf("belief ID cannot be empty")
	}
	if belief.Title == "" {
		return fmt.Errorf("belief title cannot be empty")
	}
	if belief.Slug == "" {
		return fmt.Errorf("belief slug cannot be empty")
	}
	if belief.Scale == "" {
		return fmt.Errorf("belief scale cannot be empty")
	}

	// Stricter validation
	if err := s.validateBelief(belief); err != nil {
		return err
	}

	beliefRepo := tenantCtx.BeliefRepo()

	existing, err := beliefRepo.FindByID(tenantCtx.TenantID, belief.ID)
	if err != nil {
		return fmt.Errorf("failed to verify belief %s exists: %w", belief.ID, err)
	}
	if existing == nil {
		return fmt.Errorf("belief %s not found", belief.ID)
	}

	err = beliefRepo.Update(tenantCtx.TenantID, belief)
	if err != nil {
		return fmt.Errorf("failed to update belief %s: %w", belief.ID, err)
	}

	// Surgically update the item in the item cache. The ID list is not affected.
	tenantCtx.CacheManager.SetBelief(tenantCtx.TenantID, belief)
	if err := s.contentMapService.RefreshContentMap(tenantCtx, tenantCtx.GetCacheManager()); err != nil {
		s.logger.Content().Error("Failed to refresh content map after belief update",
			"error", err, "beliefId", belief.ID, "tenantId", tenantCtx.TenantID)
	}

	s.logger.Content().Info("Successfully updated belief", "tenantId", tenantCtx.TenantID, "beliefId", belief.ID, "title", belief.Title, "slug", belief.Slug, "scale", belief.Scale, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for UpdateBelief", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "beliefId", belief.ID)

	return nil
}

// Delete deletes a belief
func (s *BeliefService) Delete(tenantCtx *tenant.Context, id string) error {
	start := time.Now()
	if id == "" {
		return fmt.Errorf("belief ID cannot be empty")
	}

	beliefRepo := tenantCtx.BeliefRepo()

	existing, err := beliefRepo.FindByID(tenantCtx.TenantID, id)
	if err != nil {
		return fmt.Errorf("failed to verify belief %s exists: %w", id, err)
	}
	if existing == nil {
		return fmt.Errorf("belief %s not found", id)
	}

	panes, err := s.panesUsingBelief(tenantCtx, id)
	if err != nil {
		return fmt.Errorf("failed to check what uses belief %s: %w", id, err)
	}
	if len(panes) > 0 {
		return &repositories.InUseError{Kind: "belief", ID: id, UsedBy: panes}
	}

	err = beliefRepo.Delete(tenantCtx.TenantID, id)
	if err != nil {
		return fmt.Errorf("failed to delete belief %s: %w", id, err)
	}

	// Surgically remove the single item from the item cache.
	tenantCtx.CacheManager.InvalidateBelief(tenantCtx.TenantID, id)
	// Surgically remove the ID from the master ID list.
	tenantCtx.CacheManager.RemoveBeliefID(tenantCtx.TenantID, id)
	if err := s.contentMapService.RefreshContentMap(tenantCtx, tenantCtx.GetCacheManager()); err != nil {
		s.logger.Content().Error("Failed to refresh content map after belief deletion",
			"error", err, "beliefId", id, "tenantId", tenantCtx.TenantID)
	}

	s.logger.Content().Info("Successfully deleted belief", "tenantId", tenantCtx.TenantID, "beliefId", id, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for DeleteBelief", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "beliefId", id)

	return nil
}

// panesUsingBelief lists the panes whose stored content names the belief: as a held or
// withheld belief, or in a belief widget. It reads every pane from the database.
func (s *BeliefService) panesUsingBelief(tenantCtx *tenant.Context, beliefID string) ([]repositories.UsageRef, error) {
	dependencies, err := tenantCtx.BulkRepo().ScanBeliefDependencies(tenantCtx.TenantID)
	if err != nil {
		return nil, err
	}
	paneIDs := dependencies[beliefID]
	if len(paneIDs) == 0 {
		return nil, nil
	}
	panes, err := tenantCtx.PaneRepo().FindByIDs(tenantCtx.TenantID, paneIDs)
	if err != nil {
		return nil, err
	}
	users := make([]repositories.UsageRef, 0, len(panes))
	for _, pane := range panes {
		users = append(users, repositories.UsageRef{ID: pane.ID, Title: pane.Title})
	}
	sort.Slice(users, func(i, j int) bool { return users[i].Title < users[j].Title })
	return users, nil
}
