// Package services provides application-level services that orchestrate
// business logic and coordinate between repositories and domain entities.
package services

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/repositories"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
)

// ImageFileService orchestrates imagefile operations with cache-first repository pattern
type ImageFileService struct {
	logger            *logging.ChanneledLogger
	contentMapService *ContentMapService
}

// NewImageFileService creates a new imagefile service singleton
func NewImageFileService(logger *logging.ChanneledLogger, contentMapService *ContentMapService) *ImageFileService {
	return &ImageFileService{
		logger:            logger,
		contentMapService: contentMapService,
	}
}

// GetAllIDs returns all imagefile IDs for a tenant by leveraging the robust repository.
func (s *ImageFileService) GetAllIDs(tenantCtx *tenant.Context) ([]string, error) {
	start := time.Now()
	imageFileRepo := tenantCtx.ImageFileRepo()

	// The repository's FindAll method is now the cache-aware entry point.
	imageFiles, err := imageFileRepo.FindAll(tenantCtx.TenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to get all imagefiles from repository: %w", err)
	}

	// Extract IDs from the full objects.
	ids := make([]string, len(imageFiles))
	for i, imageFile := range imageFiles {
		ids[i] = imageFile.ID
	}

	s.logger.Content().Info("Successfully retrieved all imagefile IDs", "tenantId", tenantCtx.TenantID, "count", len(ids), "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetAllImageFileIDs", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	return ids, nil
}

// GetByID returns an imagefile by ID (cache-first via repository)
func (s *ImageFileService) GetByID(tenantCtx *tenant.Context, id string) (*content.ImageFileNode, error) {
	start := time.Now()
	if id == "" {
		return nil, fmt.Errorf("imagefile ID cannot be empty")
	}

	imageFileRepo := tenantCtx.ImageFileRepo()
	imageFile, err := imageFileRepo.FindByID(tenantCtx.TenantID, id)
	if err != nil {
		return nil, fmt.Errorf("failed to get imagefile %s: %w", id, err)
	}

	s.logger.Content().Info("Successfully retrieved imagefile by ID", "tenantId", tenantCtx.TenantID, "imagefileId", id, "found", imageFile != nil, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetImageFileByID", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "imageFileId", id)

	return imageFile, nil
}

// GetByIDs returns multiple imagefiles by IDs (cache-first with bulk loading via repository)
func (s *ImageFileService) GetByIDs(tenantCtx *tenant.Context, ids []string) ([]*content.ImageFileNode, error) {
	start := time.Now()
	if len(ids) == 0 {
		return []*content.ImageFileNode{}, nil
	}

	imageFileRepo := tenantCtx.ImageFileRepo()
	imageFiles, err := imageFileRepo.FindByIDs(tenantCtx.TenantID, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to get imagefiles by IDs from repository: %w", err)
	}

	s.logger.Content().Info("Successfully retrieved imagefiles by IDs", "tenantId", tenantCtx.TenantID, "requestedCount", len(ids), "foundCount", len(imageFiles), "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetImageFilesByIDs", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "requestedCount", len(ids))

	return imageFiles, nil
}

// Create creates a new imagefile
func (s *ImageFileService) Create(tenantCtx *tenant.Context, imageFile *content.ImageFileNode) error {
	start := time.Now()
	if imageFile.ID == "" {
		imageFile.ID = security.GenerateULID()
	}
	if imageFile == nil {
		return fmt.Errorf("imagefile cannot be nil")
	}
	if imageFile.Filename == "" {
		return fmt.Errorf("imagefile filename cannot be empty")
	}
	if imageFile.Src == "" {
		return fmt.Errorf("imagefile Src cannot be empty")
	}

	imageFileRepo := tenantCtx.ImageFileRepo()
	err := imageFileRepo.Store(tenantCtx.TenantID, imageFile)
	if err != nil {
		return fmt.Errorf("failed to create imagefile %s: %w", imageFile.ID, err)
	}

	// Surgically add the new item to the item cache and the master ID list
	tenantCtx.CacheManager.SetFile(tenantCtx.TenantID, imageFile)
	tenantCtx.CacheManager.AddFileID(tenantCtx.TenantID, imageFile.ID)
	if err := s.contentMapService.RefreshContentMap(tenantCtx, tenantCtx.GetCacheManager()); err != nil {
		s.logger.Content().Error("Failed to refresh content map after imagefile creation",
			"error", err, "imageFileId", imageFile.ID, "tenantId", tenantCtx.TenantID)
	}

	s.logger.Content().Info("Successfully created imagefile", "tenantId", tenantCtx.TenantID, "imagefileId", imageFile.ID, "filename", imageFile.Filename, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for CreateImageFile", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "imageFileId", imageFile.ID)

	return nil
}

// Delete deletes an imagefile from the database and then removes its associated physical files from disk.
func (s *ImageFileService) Delete(tenantCtx *tenant.Context, id string) error {
	start := time.Now()
	if id == "" {
		return fmt.Errorf("imagefile ID cannot be empty")
	}

	imageFileRepo := tenantCtx.ImageFileRepo()

	// Step 1: Find the file record to get its paths before deleting it.
	imageFileToDelete, err := imageFileRepo.FindByID(tenantCtx.TenantID, id)
	if err != nil {
		return fmt.Errorf("failed to verify imagefile %s exists: %w", id, err)
	}
	// If the record doesn't exist, we can consider the operation successful.
	if imageFileToDelete == nil {
		s.logger.Content().Warn("Attempted to delete a non-existent imagefile record", "tenantId", tenantCtx.TenantID, "imagefileId", id)
		return nil
	}

	// Step 2: Delete the database record. A row that cannot be deleted keeps its files.
	err = imageFileRepo.Delete(tenantCtx.TenantID, id)
	if err != nil {
		return fmt.Errorf("failed to delete imagefile record %s: %w", id, err)
	}

	// Step 3: The row is gone, so the physical files can go.
	s.removeDiskFiles(tenantCtx.TenantID, id, imageFileToDelete.Src, imageFileToDelete.SrcSet)

	// Step 4: Invalidate caches.
	tenantCtx.CacheManager.InvalidateFile(tenantCtx.TenantID, id)
	tenantCtx.CacheManager.RemoveFileID(tenantCtx.TenantID, id)
	if err := s.contentMapService.RefreshContentMap(tenantCtx, tenantCtx.GetCacheManager()); err != nil {
		s.logger.Content().Error("Failed to refresh content map after imagefile deletion",
			"error", err, "imageFileId", id, "tenantId", tenantCtx.TenantID)
	}

	s.logger.Content().Info("Successfully deleted imagefile", "tenantId", tenantCtx.TenantID, "imagefileId", id, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for DeleteImageFile", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "imageFileId", id)

	return nil
}

// DeleteIfUnused deletes an image file that a caller no longer needs. A file that a
// pane or another resource still uses is kept, which is logged and is not an error.
func (s *ImageFileService) DeleteIfUnused(tenantCtx *tenant.Context, id string) error {
	err := s.Delete(tenantCtx, id)
	var inUse *repositories.InUseError
	if errors.As(err, &inUse) {
		s.logger.Content().Info("Kept an image file that is still in use", "tenantId", tenantCtx.TenantID, "imagefileId", id, "usedBy", len(inUse.UsedBy))
		return nil
	}
	return err
}

// removeDiskFiles removes an image's src and srcSet files from disk. Only paths under
// the tenant's media/images directory are removed; a missing file is not an error. It
// also serves files written for an image whose row was never stored.
func (s *ImageFileService) removeDiskFiles(tenantID, id, src string, srcSet *string) {
	diskPaths, refused := imageFileDiskPaths(tenant.MediaPath(tenantID), src, srcSet)
	for _, refusedPath := range refused {
		s.logger.Content().Warn("Refused to delete image file outside the media images directory", "path", refusedPath, "imagefileId", id)
	}
	for _, absolutePath := range diskPaths {
		err := os.Remove(absolutePath)
		// We log an error but don't fail the whole operation if a file doesn't exist.
		if err != nil && !os.IsNotExist(err) {
			s.logger.Content().Error("Failed to delete physical image file", "path", absolutePath, "error", err)
		} else if err == nil {
			s.logger.Content().Debug("Successfully deleted physical image file", "path", absolutePath)
		}
	}
}

// imageFileDiskPaths returns the files on disk behind an image file record: its src
// and every srcSet entry, each resolved under mediaPath's images directory. Stored
// paths that are not /media/images/... or that leave the media root are returned as
// refused. A missing media root means there is nothing to delete.
func imageFileDiskPaths(mediaPath, src string, srcSet *string) (paths, refused []string) {
	var urlPaths []string
	if src != "" {
		urlPaths = append(urlPaths, src)
	}
	if srcSet != nil && *srcSet != "" {
		// Example srcSet: "/path1 1920w, /path2 1080w"
		for _, pair := range strings.Split(*srcSet, ",") {
			parts := strings.Fields(strings.TrimSpace(pair))
			if len(parts) > 0 {
				urlPaths = append(urlPaths, parts[0])
			}
		}
	}
	for _, urlPath := range urlPaths {
		resolved, err := utilities.ResolveMediaURL(mediaPath, urlPath, "images")
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				refused = append(refused, urlPath)
			}
			continue
		}
		paths = append(paths, resolved)
	}
	return paths, refused
}
