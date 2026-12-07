// Package services provides application-level services that orchestrate
// business logic and coordinate between repositories and domain entities.
package services

import (
	"fmt"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// EpinetService orchestrates epinet operations with cache-first repository pattern
type EpinetService struct {
	logger            *logging.ChanneledLogger
	contentMapService *ContentMapService
}

// NewEpinetService creates a new epinet service singleton
func NewEpinetService(logger *logging.ChanneledLogger, contentMapService *ContentMapService) *EpinetService {
	return &EpinetService{
		logger:            logger,
		contentMapService: contentMapService,
	}
}

// GetAllIDs returns all epinet IDs for a tenant by leveraging the robust repository.
func (s *EpinetService) GetAllIDs(tenantCtx *tenant.Context) ([]string, error) {
	start := time.Now()
	epinetRepo := tenantCtx.EpinetRepo()

	// The repository's FindAll method is now the cache-aware entry point.
	epinets, err := epinetRepo.FindAll(tenantCtx.TenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to get all epinets from repository: %w", err)
	}

	// Extract IDs from the full objects.
	ids := make([]string, len(epinets))
	for i, epinet := range epinets {
		ids[i] = epinet.ID
	}

	s.logger.Content().Info("Successfully retrieved all epinet IDs", "tenantId", tenantCtx.TenantID, "count", len(ids), "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetAllEpinetIDs", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	return ids, nil
}

// GetByID returns an epinet by ID (cache-first via repository)
func (s *EpinetService) GetByID(tenantCtx *tenant.Context, id string) (*content.EpinetNode, error) {
	start := time.Now()
	if id == "" {
		return nil, fmt.Errorf("epinet ID cannot be empty")
	}

	epinetRepo := tenantCtx.EpinetRepo()
	epinet, err := epinetRepo.FindByID(tenantCtx.TenantID, id)
	if err != nil {
		return nil, fmt.Errorf("failed to get epinet %s: %w", id, err)
	}

	s.logger.Content().Info("Successfully retrieved epinet by ID", "tenantId", tenantCtx.TenantID, "epinetId", id, "found", epinet != nil, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetEpinetByID", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "epinetId", id)

	return epinet, nil
}

// GetByIDs returns multiple epinets by IDs (cache-first with bulk loading via repository)
func (s *EpinetService) GetByIDs(tenantCtx *tenant.Context, ids []string) ([]*content.EpinetNode, error) {
	start := time.Now()
	if len(ids) == 0 {
		return []*content.EpinetNode{}, nil
	}

	epinetRepo := tenantCtx.EpinetRepo()
	epinets, err := epinetRepo.FindByIDs(tenantCtx.TenantID, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to get epinets by IDs from repository: %w", err)
	}

	s.logger.Content().Info("Successfully retrieved epinets by IDs", "tenantId", tenantCtx.TenantID, "requestedCount", len(ids), "foundCount", len(epinets), "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetEpinetsByIDs", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "requestedCount", len(ids))

	return epinets, nil
}

// Create creates a new epinet
func (s *EpinetService) Create(tenantCtx *tenant.Context, epinet *content.EpinetNode) error {
	start := time.Now()
	if epinet.ID == "" {
		epinet.ID = security.GenerateULID()
	}
	if epinet == nil {
		return fmt.Errorf("epinet cannot be nil")
	}
	if epinet.Title == "" {
		return fmt.Errorf("epinet title cannot be empty")
	}

	epinetRepo := tenantCtx.EpinetRepo()
	err := epinetRepo.Store(tenantCtx.TenantID, epinet)
	if err != nil {
		return fmt.Errorf("failed to create epinet %s: %w", epinet.ID, err)
	}

	// Surgically add the new item to the item cache and the master ID list
	tenantCtx.CacheManager.SetEpinet(tenantCtx.TenantID, epinet)
	tenantCtx.CacheManager.AddEpinetID(tenantCtx.TenantID, epinet.ID)
	if err := s.contentMapService.RefreshContentMap(tenantCtx, tenantCtx.GetCacheManager()); err != nil {
		s.logger.Content().Error("Failed to refresh content map after epinet creation",
			"error", err, "epinetId", epinet.ID, "tenantId", tenantCtx.TenantID)
	}

	s.logger.Content().Info("Successfully created epinet", "tenantId", tenantCtx.TenantID, "epinetId", epinet.ID, "title", epinet.Title, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for CreateEpinet", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "epinetId", epinet.ID)

	return nil
}

// Update updates an existing epinet
func (s *EpinetService) Update(tenantCtx *tenant.Context, epinet *content.EpinetNode) error {
	start := time.Now()
	if epinet == nil {
		return fmt.Errorf("epinet cannot be nil")
	}
	if epinet.ID == "" {
		return fmt.Errorf("epinet ID cannot be empty")
	}
	if epinet.Title == "" {
		return fmt.Errorf("epinet title cannot be empty")
	}

	epinetRepo := tenantCtx.EpinetRepo()

	existing, err := epinetRepo.FindByID(tenantCtx.TenantID, epinet.ID)
	if err != nil {
		return fmt.Errorf("failed to verify epinet %s exists: %w", epinet.ID, err)
	}
	if existing == nil {
		return fmt.Errorf("epinet %s not found", epinet.ID)
	}

	err = epinetRepo.Update(tenantCtx.TenantID, epinet)
	if err != nil {
		return fmt.Errorf("failed to update epinet %s: %w", epinet.ID, err)
	}

	// Surgically update the item in the item cache. The ID list is not affected.
	tenantCtx.CacheManager.SetEpinet(tenantCtx.TenantID, epinet)
	// The bins were computed from the old steps; the next analytics request finds
	// them missing and warms them from the new ones.
	tenantCtx.CacheManager.DeleteEpinetBins(tenantCtx.TenantID, epinet.ID)
	if err := s.contentMapService.RefreshContentMap(tenantCtx, tenantCtx.GetCacheManager()); err != nil {
		s.logger.Content().Error("Failed to refresh content map after epinet update",
			"error", err, "epinetId", epinet.ID, "tenantId", tenantCtx.TenantID)
	}

	s.logger.Content().Info("Successfully updated epinet", "tenantId", tenantCtx.TenantID, "epinetId", epinet.ID, "title", epinet.Title, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for UpdateEpinet", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "epinetId", epinet.ID)

	return nil
}

// Delete deletes an epinet
func (s *EpinetService) Delete(tenantCtx *tenant.Context, id string) error {
	start := time.Now()
	if id == "" {
		return fmt.Errorf("epinet ID cannot be empty")
	}

	epinetRepo := tenantCtx.EpinetRepo()

	existing, err := epinetRepo.FindByID(tenantCtx.TenantID, id)
	if err != nil {
		return fmt.Errorf("failed to verify epinet %s exists: %w", id, err)
	}
	if existing == nil {
		return fmt.Errorf("epinet %s not found", id)
	}

	err = epinetRepo.Delete(tenantCtx.TenantID, id)
	if err != nil {
		return fmt.Errorf("failed to delete epinet %s: %w", id, err)
	}

	// Surgically remove the single item from the item cache.
	tenantCtx.CacheManager.InvalidateEpinet(tenantCtx.TenantID, id)
	// Surgically remove the ID from the master ID list.
	tenantCtx.CacheManager.RemoveEpinetID(tenantCtx.TenantID, id)
	// A deleted epinet's analytics bins are never read again.
	tenantCtx.CacheManager.DeleteEpinetBins(tenantCtx.TenantID, id)
	if err := s.contentMapService.RefreshContentMap(tenantCtx, tenantCtx.GetCacheManager()); err != nil {
		s.logger.Content().Error("Failed to refresh content map after epinet deletion",
			"error", err, "epinetId", id, "tenantId", tenantCtx.TenantID)
	}

	s.logger.Content().Info("Successfully deleted epinet", "tenantId", tenantCtx.TenantID, "epinetId", id, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for DeleteEpinet", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "epinetId", id)

	return nil
}
