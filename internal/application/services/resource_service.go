// Package services provides application-level services that orchestrate
// business logic and coordinate between repositories and domain entities.
package services

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/repositories"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/media"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// ResourceService orchestrates resource operations with cache-first repository pattern
type ResourceService struct {
	logger            *logging.ChanneledLogger
	contentMapService *ContentMapService
	imageFileService  *ImageFileService
}

// shopifyStatusField is the optionsPayload key that says whether Shopify still offers a
// product: shopifyStatusAvailable, shopifyStatusUnavailable (Shopify returned no product
// for its gid) or shopifyStatusDeleted (a products/delete webhook). A missing key reads as
// available. The product row, its images and every link to it are kept in all three.
const (
	shopifyStatusField       = "shopifyStatus"
	shopifyStatusAvailable   = "available"
	shopifyStatusUnavailable = "unavailable"
	shopifyStatusDeleted     = "deleted"
)

// NewResourceService creates a new resource service singleton
func NewResourceService(logger *logging.ChanneledLogger, contentMapService *ContentMapService, imageFileService *ImageFileService) *ResourceService {
	return &ResourceService{
		logger:            logger,
		contentMapService: contentMapService,
		imageFileService:  imageFileService,
	}
}

func getResourceCategory(resource *content.ResourceNode) string {
	if resource == nil || resource.CategorySlug == nil {
		return ""
	}
	return *resource.CategorySlug
}

// GetAll returns all resources for a tenant, leveraging the cache-first repository.
func (s *ResourceService) GetAll(tenantCtx *tenant.Context) ([]*content.ResourceNode, error) {
	start := time.Now()
	resourceRepo := tenantCtx.ResourceRepo()

	resources, err := resourceRepo.FindAll(tenantCtx.TenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to get all resources from repository: %w", err)
	}

	s.logger.Content().Info("Successfully retrieved all resources", "tenantId", tenantCtx.TenantID, "count", len(resources), "duration", time.Since(start))
	return resources, nil
}

// GetAllIDs returns all resource IDs for a tenant by leveraging the robust repository.
func (s *ResourceService) GetAllIDs(tenantCtx *tenant.Context) ([]string, error) {
	start := time.Now()
	resourceRepo := tenantCtx.ResourceRepo()

	// The repository's FindAll method is now the cache-aware entry point.
	resources, err := resourceRepo.FindAll(tenantCtx.TenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to get all resources from repository: %w", err)
	}

	// Extract IDs from the full objects.
	ids := make([]string, len(resources))
	for i, resource := range resources {
		ids[i] = resource.ID
	}

	s.logger.Content().Info("Successfully retrieved all resource IDs", "tenantId", tenantCtx.TenantID, "count", len(ids), "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetAllResourceIDs", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	return ids, nil
}

// GetByID returns a resource by ID (cache-first via repository)
func (s *ResourceService) GetByID(tenantCtx *tenant.Context, id string) (*content.ResourceNode, error) {
	start := time.Now()
	if id == "" {
		return nil, fmt.Errorf("resource ID cannot be empty")
	}

	resourceRepo := tenantCtx.ResourceRepo()
	resource, err := resourceRepo.FindByID(tenantCtx.TenantID, id)
	if err != nil {
		return nil, fmt.Errorf("failed to get resource %s: %w", id, err)
	}

	s.logger.Content().Info("Successfully retrieved resource by ID", "tenantId", tenantCtx.TenantID, "resourceId", id, "found", resource != nil, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetResourceByID", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "resourceId", id)

	return resource, nil
}

// GetByIDs returns multiple resources by IDs (cache-first with bulk loading via repository)
func (s *ResourceService) GetByIDs(tenantCtx *tenant.Context, ids []string) ([]*content.ResourceNode, error) {
	start := time.Now()
	if len(ids) == 0 {
		return []*content.ResourceNode{}, nil
	}

	resourceRepo := tenantCtx.ResourceRepo()
	resources, err := resourceRepo.FindByIDs(tenantCtx.TenantID, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to get resources by IDs from repository: %w", err)
	}

	s.logger.Content().Info("Successfully retrieved resources by IDs", "tenantId", tenantCtx.TenantID, "requestedCount", len(ids), "foundCount", len(resources), "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetResourcesByIDs", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "requestedCount", len(ids))

	return resources, nil
}

// GetBySlug returns a resource by slug (cache-first via repository)
func (s *ResourceService) GetBySlug(tenantCtx *tenant.Context, slug string) (*content.ResourceNode, error) {
	start := time.Now()
	if slug == "" {
		return nil, fmt.Errorf("resource slug cannot be empty")
	}

	resourceRepo := tenantCtx.ResourceRepo()
	resource, err := resourceRepo.FindBySlug(tenantCtx.TenantID, slug)
	if err != nil {
		return nil, fmt.Errorf("failed to get resource by slug %s: %w", slug, err)
	}

	s.logger.Content().Info("Successfully retrieved resource by slug", "tenantId", tenantCtx.TenantID, "slug", slug, "found", resource != nil, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetResourceBySlug", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "slug", slug)

	return resource, nil
}

// GetByFilters returns resources by multiple filter criteria (cache-first via repository)
func (s *ResourceService) GetByFilters(tenantCtx *tenant.Context, ids []string, categories []string, slugs []string) ([]*content.ResourceNode, error) {
	start := time.Now()
	if len(ids) == 0 && len(categories) == 0 && len(slugs) == 0 {
		return []*content.ResourceNode{}, nil
	}

	resourceRepo := tenantCtx.ResourceRepo()
	resources, err := resourceRepo.FindByFilters(tenantCtx.TenantID, ids, categories, slugs)
	if err != nil {
		return nil, fmt.Errorf("failed to get resources by filters from repository: %w", err)
	}

	s.logger.Content().Info("Successfully retrieved resources by filters", "tenantId", tenantCtx.TenantID, "idCount", len(ids), "categoryCount", len(categories), "slugCount", len(slugs), "foundCount", len(resources), "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetByFilters", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	return resources, nil
}

// Create creates a new resource and links any associated files
func (s *ResourceService) Create(tenantCtx *tenant.Context, resource *content.ResourceNode, fileIDs []string) error {
	start := time.Now()
	if resource.ID == "" {
		resource.ID = security.GenerateULID()
	}
	if resource == nil {
		return fmt.Errorf("resource cannot be nil")
	}
	if resource.Title == "" {
		return fmt.Errorf("resource title cannot be empty")
	}
	if resource.Slug == "" {
		return fmt.Errorf("resource slug cannot be empty")
	}

	resourceRepo := tenantCtx.ResourceRepo()
	err := resourceRepo.Store(tenantCtx.TenantID, resource, fileIDs)
	if err != nil {
		return fmt.Errorf("failed to create resource %s: %w", resource.ID, err)
	}

	tenantCtx.CacheManager.SetResource(tenantCtx.TenantID, resource)
	tenantCtx.CacheManager.AddResourceID(tenantCtx.TenantID, resource.ID)
	if err := s.contentMapService.RefreshContentMap(tenantCtx, tenantCtx.GetCacheManager()); err != nil {
		s.logger.Content().Error("Failed to refresh content map after resource creation",
			"error", err, "resourceId", resource.ID, "tenantId", tenantCtx.TenantID)
	}

	s.logger.Content().Info("Successfully created resource", "tenantId", tenantCtx.TenantID, "resourceId", resource.ID, "title", resource.Title, "slug", resource.Slug, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for CreateResource", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "resourceId", resource.ID)

	return nil
}

// Update updates an existing resource and links any associated files
func (s *ResourceService) Update(tenantCtx *tenant.Context, resource *content.ResourceNode, fileIDs []string) error {
	start := time.Now()
	if resource == nil {
		return fmt.Errorf("resource cannot be nil")
	}
	if resource.ID == "" {
		return fmt.Errorf("resource ID cannot be empty")
	}
	if resource.Title == "" {
		return fmt.Errorf("resource title cannot be empty")
	}
	if resource.Slug == "" {
		return fmt.Errorf("resource slug cannot be empty")
	}

	resourceRepo := tenantCtx.ResourceRepo()

	existing, err := resourceRepo.FindByID(tenantCtx.TenantID, resource.ID)
	if err != nil {
		return fmt.Errorf("failed to verify resource %s exists: %w", resource.ID, err)
	}
	if existing == nil {
		return fmt.Errorf("resource %s not found", resource.ID)
	}

	err = resourceRepo.Update(tenantCtx.TenantID, resource, fileIDs)
	if err != nil {
		return fmt.Errorf("failed to update resource %s: %w", resource.ID, err)
	}

	tenantCtx.CacheManager.SetResource(tenantCtx.TenantID, resource)
	if err := s.contentMapService.RefreshContentMap(tenantCtx, tenantCtx.GetCacheManager()); err != nil {
		s.logger.Content().Error("Failed to refresh content map after resource update",
			"error", err, "resourceId", resource.ID, "tenantId", tenantCtx.TenantID)
	}

	s.logger.Content().Info("Successfully updated resource", "tenantId", tenantCtx.TenantID, "resourceId", resource.ID, "title", resource.Title, "slug", resource.Slug, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for UpdateResource", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "resourceId", resource.ID)

	return nil
}

// Delete deletes a resource and orchestrates the deletion of its associated image files.
func (s *ResourceService) Delete(tenantCtx *tenant.Context, id string) error {
	if id == "" {
		return fmt.Errorf("resource ID cannot be empty")
	}

	resource, err := s.GetByID(tenantCtx, id)
	if err != nil {
		return fmt.Errorf("failed to load resource before delete: %w", err)
	}
	if resource == nil {
		return fmt.Errorf("resource %s not found", id)
	}

	category := getResourceCategory(resource)
	gid, _ := resource.OptionsPayload["gid"].(string)

	if category == "product" && gid != "" {
		services, err := s.GetByCategory(tenantCtx, "service")
		if err != nil {
			return fmt.Errorf("failed to load services for product delete guard: %w", err)
		}
		for _, svc := range services {
			if linkedGID, _ := svc.OptionsPayload["gid"].(string); linkedGID == gid {
				return fmt.Errorf("cannot delete product linked to services; unlink services first")
			}
		}
	}

	if category == "service" && gid != "" {
		services, err := s.GetByCategory(tenantCtx, "service")
		if err != nil {
			return fmt.Errorf("failed to load services for delete workflow: %w", err)
		}
		var linkedServiceCount int
		for _, svc := range services {
			if linkedGID, _ := svc.OptionsPayload["gid"].(string); linkedGID == gid {
				linkedServiceCount++
			}
		}

		if err := s.deleteResourceByID(tenantCtx, id); err != nil {
			return err
		}

		if linkedServiceCount == 1 {
			products, err := s.GetByCategory(tenantCtx, "product")
			if err != nil {
				return fmt.Errorf("failed to load products for cascading delete: %w", err)
			}
			for _, product := range products {
				if productGID, _ := product.OptionsPayload["gid"].(string); productGID == gid {
					if err := s.deleteResourceByID(tenantCtx, product.ID); err != nil {
						return fmt.Errorf("failed to delete canonical product %s after service delete: %w", product.ID, err)
					}
				}
			}
		}
		return nil
	}

	if category == BunnyVideoCategory {
		// A video's pipeline job, transcript, word chunks, edits and moments go with it, so importing
		// the same Bunny video again later does not collide with their unique keys.
		if err := tenantCtx.VideoPipelineRepo().DeleteByResourceID(tenantCtx.TenantID, id); err != nil {
			return fmt.Errorf("failed to delete the video's pipeline job: %w", err)
		}
		// The edits are found through the transcript row, so they go before it.
		if err := tenantCtx.TranscriptEditsRepo().DeleteByResourceID(tenantCtx.TenantID, id); err != nil {
			return fmt.Errorf("failed to delete the video's transcript edits: %w", err)
		}
		if err := tenantCtx.TranscriptMomentRepo().DeleteByResourceID(tenantCtx.TenantID, id); err != nil {
			return fmt.Errorf("failed to delete the video's moments: %w", err)
		}
		if err := tenantCtx.TranscriptRepo().DeleteByResourceID(tenantCtx.TenantID, id); err != nil {
			return fmt.Errorf("failed to delete the video's transcript: %w", err)
		}
	}

	if category == YouTubePlaylistCategory {
		// The videos of a playlist stay; they only stop naming it. The slug is read
		// before the delete: the resource is a cached pointer.
		slug := resource.Slug
		if err := s.deleteResourceByID(tenantCtx, id); err != nil {
			return err
		}
		if _, err := s.ClearYouTubeVideoPlaylist(tenantCtx, slug); err != nil {
			return err
		}
		return nil
	}

	return s.deleteResourceByID(tenantCtx, id)
}

func (s *ResourceService) deleteResourceByID(tenantCtx *tenant.Context, id string) error {
	start := time.Now()

	resourceRepo := tenantCtx.ResourceRepo()

	// Step 1: Find all file IDs associated with this resource before deleting it.
	fileIDs, err := resourceRepo.FindFileIDsByResourceID(tenantCtx.TenantID, id)
	if err != nil {
		// Log the error but proceed. It's better to have an orphaned file than a resource that can't be deleted.
		s.logger.Content().Error("Failed to find associated file IDs for resource deletion", "error", err, "resourceId", id)
	}

	// Step 2: Delete the resource itself. The repository's Delete method handles the resource and junction table relationships.
	err = resourceRepo.Delete(tenantCtx.TenantID, id)
	if err != nil {
		return fmt.Errorf("failed to delete resource %s: %w", id, err)
	}

	// Step 3: Now that the resource is gone, clean up the associated image files.
	if len(fileIDs) > 0 {
		s.logger.Content().Info("Deleting associated image files for resource", "resourceId", id, "fileCount", len(fileIDs))
		for _, fileID := range fileIDs {
			if err := s.imageFileService.DeleteIfUnused(tenantCtx, fileID); err != nil {
				// Log errors for individual file deletions but don't stop the overall process.
				s.logger.Content().Error("Failed to delete associated image file", "error", err, "fileId", fileID, "resourceId", id)
			}
		}
	}

	// Step 4: Invalidate caches.
	tenantCtx.CacheManager.InvalidateResource(tenantCtx.TenantID, id)
	tenantCtx.CacheManager.RemoveResourceID(tenantCtx.TenantID, id)
	if err := s.contentMapService.RefreshContentMap(tenantCtx, tenantCtx.GetCacheManager()); err != nil {
		s.logger.Content().Error("Failed to refresh content map after resource deletion",
			"error", err, "resourceId", id, "tenantId", tenantCtx.TenantID)
	}

	s.logger.Content().Info("Successfully deleted resource", "tenantId", tenantCtx.TenantID, "resourceId", id, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for DeleteResource", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "resourceId", id)

	return nil
}

// SearchBodies calls the repository to perform a prefix search on resource bodies.
func (s *ResourceService) SearchBodies(tenantCtx *tenant.Context, term string) ([]repositories.FTSResult, error) {
	repo := tenantCtx.ResourceRepo()
	return repo.SearchBodies(tenantCtx.TenantID, term)
}

// GetByCategory returns all resources associated with a specific category slug.
// This is required to support in-memory lookups for integrations.
func (s *ResourceService) GetByCategory(tenantCtx *tenant.Context, category string) ([]*content.ResourceNode, error) {
	start := time.Now()

	resourceRepo := tenantCtx.ResourceRepo()
	resources, err := resourceRepo.FindByCategory(tenantCtx.TenantID, category)
	if err != nil {
		return nil, fmt.Errorf("failed to get resources by category %s: %w", category, err)
	}

	s.logger.Content().Debug("Retrieved resources by category",
		"tenantId", tenantCtx.TenantID,
		"category", category,
		"count", len(resources),
		"duration", time.Since(start))

	return resources, nil
}

// ExistsByShopifyGID checks if a Shopify resource is tracked locally without hydrating the full node.
func (s *ResourceService) ExistsByShopifyGID(tenantCtx *tenant.Context, gid string) (bool, error) {
	start := time.Now()

	resourceRepo := tenantCtx.ResourceRepo()
	exists, err := resourceRepo.ExistsByShopifyGID(tenantCtx.TenantID, gid)
	if err != nil {
		return false, fmt.Errorf("repository check for shopify gid failed: %w", err)
	}

	s.logger.Perf().Info("Performance for ExistsByShopifyGID", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "exists", exists)
	return exists, nil
}

// optionValuesEqual compares two optionsPayload values. Comparing two any values with ==
// panics when both hold the same uncomparable type (a slice or a map), which a stored
// payload can, so values that are not both strings are compared as JSON.
func optionValuesEqual(a, b any) bool {
	as, aIsString := a.(string)
	bs, bIsString := b.(string)
	if aIsString && bIsString {
		return as == bs
	}
	aJSON, aErr := json.Marshal(a)
	bJSON, bErr := json.Marshal(b)
	if aErr != nil || bErr != nil {
		return false
	}
	return bytes.Equal(aJSON, bJSON)
}

// shopifyImageFetch downloads one Shopify image and writes its responsive files. It is
// the processor's ProcessURL; tests replace it, because ProcessURL fetches only from
// Shopify's https hosts.
var shopifyImageFetch = func(processor *media.ImageProcessor, sourceURL, fileID string, allowedHosts []string) (string, *string, error) {
	return processor.ProcessURL(sourceURL, fileID, allowedHosts)
}

// shopifySlugTries is how many slugs a new product tries: product-<handle>, then -2 to -20.
const shopifySlugTries = 20

// UpsertShopifyResource handles single-item synchronization from a Shopify webhook or reconciliation scan.
// It merges fresh Shopify data with existing local metadata to preserve tracking keys like 'group' or 'serviceBound'.
// A product Shopify returned is available. On update the slug, the action and the
// oneliner are StoryKeep's and are kept; on create the slug gets a suffix when taken.
// Each distinct image URL is downloaded at most once per call, and the image files this
// call created are removed again when the product cannot be saved.
func (s *ResourceService) UpsertShopifyResource(tenantCtx *tenant.Context, resource *content.ResourceNode) (string, error) {
	start := time.Now()

	// 1. Ensure cache is populated for lookup (in-memory scan)
	products, err := s.GetByCategory(tenantCtx, "product")
	if err != nil {
		return "", fmt.Errorf("failed to pre-load products for upsert lookup: %w", err)
	}

	// 2. Identify the Target GID from the incoming payload
	targetGID, ok := resource.OptionsPayload["gid"].(string)
	if !ok || targetGID == "" {
		return "", fmt.Errorf("incoming shopify resource missing required 'gid' in optionsPayload")
	}

	// 3. Scan for existing canonical product resource only.
	var existing *content.ResourceNode
	for _, p := range products {
		if gid, ok := p.OptionsPayload["gid"].(string); ok && gid == targetGID {
			existing = p
			break
		}
	}

	// 4. NON-DESTRUCTIVE MERGE: Preserve local-only metadata
	if existing != nil {
		for k, v := range existing.OptionsPayload {
			// If the fresh GraphQL payload doesn't contain a key present in the DB,
			// it is likely a local-only attribute (e.g., 'group', 'serviceBound') and must be kept.
			if _, incomingExists := resource.OptionsPayload[k]; !incomingExists {
				resource.OptionsPayload[k] = v
			}
		}
		resource.Slug = existing.Slug
		resource.ActionLisp = existing.ActionLisp
		resource.OneLiner = existing.OneLiner
	}
	// Set after the merge, which would otherwise copy a stored "unavailable" back.
	resource.OptionsPayload[shopifyStatusField] = shopifyStatusAvailable

	// 5. Canonicalize Shopify image warm fields when missing/empty.
	// This keeps manual import payloads aligned with reconcile/webhook payload shape.
	incomingMainURL, _ := resource.OptionsPayload["shopifyImageSourceUrl"].(string)
	incomingVariantRaw, _ := resource.OptionsPayload["shopifyImage"].(string)
	if strings.TrimSpace(incomingMainURL) == "" || !hasUsableShopifyVariantSourceMap(incomingVariantRaw) {
		if rawData, ok := resource.OptionsPayload["shopifyData"].(string); ok && rawData != "" {
			var node map[string]any
			if err := json.Unmarshal([]byte(rawData), &node); err == nil {
				warmMainURL, warmVariantJSON := buildShopifyImageWarmFieldsFromNode(node)
				if strings.TrimSpace(incomingMainURL) == "" && warmMainURL != "" {
					resource.OptionsPayload["shopifyImageSourceUrl"] = warmMainURL
				}
				if !hasUsableShopifyVariantSourceMap(incomingVariantRaw) && warmVariantJSON != "" {
					resource.OptionsPayload["shopifyImage"] = warmVariantJSON
				}
			}
		}
	}

	// 6. Image Processing and Change Detection
	mediaPath := tenant.MediaPath(tenantCtx.TenantID)
	processor := media.NewImageProcessor(mediaPath)
	// Images are fetched only from Shopify's CDN and the tenant's own store domain.
	imageHosts := []string{"cdn.shopify.com", tenantCtx.Config.ShopifyStoreDomain}
	// The file id each source URL resolved to in this call ("" when it failed), so a URL
	// shared by the main image and its variants is downloaded once.
	urlFileIDs := make(map[string]string)
	var createdFileIDs []string
	fetchImage := func(sourceURL, altText string) string {
		if fileID, done := urlFileIDs[sourceURL]; done {
			return fileID
		}
		urlFileIDs[sourceURL] = ""
		newFileID := security.GenerateULID()
		src, srcSet, err := shopifyImageFetch(processor, sourceURL, newFileID, imageHosts)
		if err != nil {
			if errors.Is(err, media.ErrImageURLRefused) {
				s.logger.Content().Warn("Refused image URL", "host", media.ImageURLHost(sourceURL), "error", err,
					"tenantId", tenantCtx.TenantID, "gid", targetGID)
			}
			return ""
		}
		imageFile := &content.ImageFileNode{
			ID:             newFileID,
			NodeType:       "File",
			Filename:       filepath.Base(src),
			AltDescription: altText,
			Src:            src,
			SrcSet:         srcSet,
		}
		if err := s.imageFileService.Create(tenantCtx, imageFile); err != nil {
			// No row was written, so only the files on disk are removed.
			s.logger.Content().Warn("Failed to record a Shopify image; its files are removed", "error", err,
				"tenantId", tenantCtx.TenantID, "gid", targetGID, "fileId", newFileID)
			s.imageFileService.removeDiskFiles(tenantCtx.TenantID, newFileID, src, srcSet)
			return ""
		}
		createdFileIDs = append(createdFileIDs, newFileID)
		urlFileIDs[sourceURL] = newFileID
		return newFileID
	}

	// Process Main Image
	activeMainFileID := ""
	if existing != nil {
		if val, ok := existing.OptionsPayload["image"].(string); ok {
			activeMainFileID = val
		}
	}

	incomingMainURL, _ = resource.OptionsPayload["shopifyImageSourceUrl"].(string)
	storedMainURL := ""
	if existing != nil {
		storedMainURL, _ = existing.OptionsPayload["shopifyImageSourceUrl"].(string)
	}

	var allActiveFileIDs []string
	var filesToDelete []string

	if incomingMainURL != "" && (incomingMainURL != storedMainURL || activeMainFileID == "") {
		if newFileID := fetchImage(incomingMainURL, resource.Title); newFileID != "" {
			if activeMainFileID != "" {
				filesToDelete = append(filesToDelete, activeMainFileID)
			}
			activeMainFileID = newFileID
		}
	} else if incomingMainURL != "" {
		// The stored main image is current: variants showing the same URL use its file.
		urlFileIDs[incomingMainURL] = activeMainFileID
	}
	if activeMainFileID != "" {
		resource.OptionsPayload["image"] = activeMainFileID
		allActiveFileIDs = append(allActiveFileIDs, activeMainFileID)
	}

	// Process Variant Map
	type variantEntry struct {
		FileID    string `json:"fileId,omitempty"`
		SourceURL string `json:"sourceUrl"`
	}

	incomingVariantMap := make(map[string]variantEntry)
	if raw, ok := resource.OptionsPayload["shopifyImage"].(string); ok && raw != "" {
		_ = json.Unmarshal([]byte(raw), &incomingVariantMap)
	}

	storedVariantMap := make(map[string]variantEntry)
	if existing != nil {
		if raw, ok := existing.OptionsPayload["shopifyImage"].(string); ok && raw != "" {
			_ = json.Unmarshal([]byte(raw), &storedVariantMap)
		}
	}

	finalVariantMap := make(map[string]variantEntry)
	variantChangeDetected := false

	for vGID, incoming := range incomingVariantMap {
		stored := storedVariantMap[vGID]
		useFileID := stored.FileID

		if incoming.SourceURL != "" && (incoming.SourceURL != stored.SourceURL || useFileID == "") {
			if newFileID := fetchImage(incoming.SourceURL, fmt.Sprintf("%s - variant", resource.Title)); newFileID != "" && newFileID != useFileID {
				if stored.FileID != "" {
					filesToDelete = append(filesToDelete, stored.FileID)
				}
				useFileID = newFileID
				variantChangeDetected = true
			}
		}

		if useFileID != "" {
			finalVariantMap[vGID] = variantEntry{
				FileID:    useFileID,
				SourceURL: incoming.SourceURL,
			}
			allActiveFileIDs = append(allActiveFileIDs, useFileID)
		}
	}

	if mapData, err := json.Marshal(finalVariantMap); err == nil {
		resource.OptionsPayload["shopifyImage"] = string(mapData)
	}

	// A file can serve several variants: link it once, and never delete one in use.
	allActiveFileIDs = uniqueStrings(allActiveFileIDs)
	active := make(map[string]bool, len(allActiveFileIDs))
	for _, id := range allActiveFileIDs {
		active[id] = true
	}
	replaced := make([]string, 0, len(filesToDelete))
	for _, id := range uniqueStrings(filesToDelete) {
		if !active[id] {
			replaced = append(replaced, id)
		}
	}
	filesToDelete = replaced

	// 7. Persistence
	resourceRepo := tenantCtx.ResourceRepo()
	operation := "none"
	productCategory := "product"

	if existing != nil {
		incomingData, _ := resource.OptionsPayload["shopifyData"].(string)
		existingData, _ := existing.OptionsPayload["shopifyData"].(string)
		existingStatus, _ := existing.OptionsPayload[shopifyStatusField].(string)

		hasChanged := variantChangeDetected ||
			resource.Title != existing.Title ||
			incomingData != existingData ||
			existingStatus != shopifyStatusAvailable ||
			!optionValuesEqual(resource.OptionsPayload["image"], existing.OptionsPayload["image"])

		if hasChanged {
			resource.ID = existing.ID
			resource.CategorySlug = &productCategory
			if err := resourceRepo.Update(tenantCtx.TenantID, resource, allActiveFileIDs); err != nil {
				s.removeCreatedShopifyFiles(tenantCtx, createdFileIDs)
				return "", fmt.Errorf("failed to update shopify resource %s: %w", resource.ID, err)
			}
			operation = "updated"
		}
	} else {
		if resource.ID == "" {
			resource.ID = security.GenerateULID()
		}
		resource.CategorySlug = &productCategory
		slug, err := s.freeShopifyProductSlug(tenantCtx, resource.Slug)
		if err != nil {
			s.removeCreatedShopifyFiles(tenantCtx, createdFileIDs)
			return "", err
		}
		resource.Slug = slug
		if err := resourceRepo.Store(tenantCtx.TenantID, resource, allActiveFileIDs); err != nil {
			s.removeCreatedShopifyFiles(tenantCtx, createdFileIDs)
			return "", fmt.Errorf("failed to create shopify resource: %w", err)
		}
		operation = "created"
	}

	// 8. Post-Sync Orchestration
	if operation != "none" {
		for _, fileID := range filesToDelete {
			if err := s.imageFileService.DeleteIfUnused(tenantCtx, fileID); err != nil {
				s.logger.Content().Warn("Failed to cleanup replaced shopify image", "error", err, "fileId", fileID)
			}
		}
		tenantCtx.CacheManager.SetResource(tenantCtx.TenantID, resource)
		if err := s.contentMapService.RefreshContentMap(tenantCtx, tenantCtx.GetCacheManager()); err != nil {
			s.logger.Content().Error("Failed to refresh content map after shopify upsert", "error", err)
		}
	}

	s.logger.Content().Info("Shopify resource sync complete",
		"tenantId", tenantCtx.TenantID,
		"gid", targetGID,
		"operation", operation,
		"duration", time.Since(start))

	return operation, nil
}

// freeShopifyProductSlug returns base when no resource has it, else the first free of
// base-2 to base-20.
func (s *ResourceService) freeShopifyProductSlug(tenantCtx *tenant.Context, base string) (string, error) {
	for try := 1; try <= shopifySlugTries; try++ {
		slug := base
		if try > 1 {
			slug = fmt.Sprintf("%s-%d", base, try)
		}
		taken, err := tenantCtx.ResourceRepo().FindBySlug(tenantCtx.TenantID, slug)
		if err != nil {
			return "", fmt.Errorf("failed to check slug %s: %w", slug, err)
		}
		if taken == nil {
			return slug, nil
		}
	}
	return "", fmt.Errorf("no free slug for %s after %d tries", base, shopifySlugTries)
}

// removeCreatedShopifyFiles deletes the image files an upsert created before its product
// write failed: their rows and their files on disk.
func (s *ResourceService) removeCreatedShopifyFiles(tenantCtx *tenant.Context, fileIDs []string) {
	for _, fileID := range fileIDs {
		if err := s.imageFileService.DeleteIfUnused(tenantCtx, fileID); err != nil {
			s.logger.Content().Error("Failed to remove an image file of a failed Shopify sync", "error", err, "fileId", fileID)
		}
	}
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func hasUsableShopifyVariantSourceMap(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}

	var variantMap map[string]shopifyVariantImagePayload
	if err := json.Unmarshal([]byte(raw), &variantMap); err != nil {
		return false
	}
	if len(variantMap) == 0 {
		return false
	}

	for _, entry := range variantMap {
		if strings.TrimSpace(entry.SourceURL) != "" {
			return true
		}
	}
	return false
}

// SetShopifyProductStatus writes status into shopifyStatus on every product row with
// the gid, with a targeted write that keeps every other field, the row, its images and
// every service linked to it. It returns "marked" when a row changed and "none" when no
// product has the gid or every one already has the status.
func (s *ResourceService) SetShopifyProductStatus(tenantCtx *tenant.Context, gid, status string) (string, error) {
	if gid == "" {
		return "", fmt.Errorf("shopify GID cannot be empty")
	}
	products, err := s.GetByCategory(tenantCtx, "product")
	if err != nil {
		return "", fmt.Errorf("failed to load products for the Shopify status: %w", err)
	}

	operation := "none"
	for _, product := range products {
		if productGID, _ := product.OptionsPayload["gid"].(string); productGID != gid {
			continue
		}
		if current, _ := product.OptionsPayload[shopifyStatusField].(string); current == status {
			continue
		}
		if err := tenantCtx.ResourceRepo().MergeOptionsPayloadFields(tenantCtx.TenantID, product.ID, map[string]any{shopifyStatusField: status}); err != nil {
			return "", fmt.Errorf("failed to set the Shopify status of product %s: %w", product.ID, err)
		}
		operation = "marked"
		s.logger.Content().Info("Shopify product status set", "tenantId", tenantCtx.TenantID, "resourceId", product.ID, "gid", gid, "status", status)
	}
	return operation, nil
}

// GetByBunnyGUID finds the bunny-video resource for a Bunny video guid. It scans the
// category in memory, as UpsertShopifyResource does for products. It returns nil when
// no resource holds the guid.
func (s *ResourceService) GetByBunnyGUID(tenantCtx *tenant.Context, guid string) (*content.ResourceNode, error) {
	if guid == "" {
		return nil, fmt.Errorf("bunny video guid cannot be empty")
	}

	videos, err := s.GetByCategory(tenantCtx, BunnyVideoCategory)
	if err != nil {
		return nil, fmt.Errorf("failed to load bunny videos for guid lookup: %w", err)
	}

	for _, video := range videos {
		if existingGUID, ok := video.OptionsPayload["guid"].(string); ok && existingGUID == guid {
			return video, nil
		}
	}
	return nil, nil
}

// MergeSystemFields writes system-managed fields of a bunny-video resource with a
// targeted update of only those optionsPayload keys.
//
// It deliberately does not go through Update: that rewrites the resource's file links
// and refreshes the whole content map. System fields are not in the content map, so no
// refresh is needed. The resources version is touched so cached bulk reads see the change.
func (s *ResourceService) MergeSystemFields(tenantCtx *tenant.Context, resourceID string, partial map[string]any) error {
	start := time.Now()

	if resourceID == "" {
		return fmt.Errorf("resource ID cannot be empty")
	}
	if len(partial) == 0 {
		return nil
	}
	for key := range partial {
		if !isBunnyVideoSystemField(key) {
			return fmt.Errorf("%q is not a system field of %s resources", key, BunnyVideoCategory)
		}
	}

	resourceRepo := tenantCtx.ResourceRepo()
	existing, err := resourceRepo.FindByID(tenantCtx.TenantID, resourceID)
	if err != nil {
		return fmt.Errorf("failed to load resource %s: %w", resourceID, err)
	}
	if existing == nil {
		return fmt.Errorf("resource %s not found", resourceID)
	}
	if getResourceCategory(existing) != BunnyVideoCategory {
		return fmt.Errorf("resource %s is not a %s resource", resourceID, BunnyVideoCategory)
	}

	if err := resourceRepo.MergeOptionsPayloadFields(tenantCtx.TenantID, resourceID, partial); err != nil {
		return fmt.Errorf("failed to merge system fields for resource %s: %w", resourceID, err)
	}

	s.logger.Content().Info("Merged resource system fields", "tenantId", tenantCtx.TenantID, "resourceId", resourceID, "fields", len(partial), "duration", time.Since(start))
	return nil
}

func isBunnyVideoSystemField(name string) bool {
	for _, field := range BunnyVideoSystemFields {
		if field == name {
			return true
		}
	}
	return false
}

// GuardBunnyVideoUpdate protects a bunny-video resource from editor writes. When the
// existing resource's category is bunny-video, the stored values of every system field,
// guid, libraryId, the slug and the category are overlaid onto the incoming node, so
// only the title and the oneliner can change. It returns true when the guard applied.
// The existing node is a shared cache pointer and is only read.
func GuardBunnyVideoUpdate(existing *content.ResourceNode, incoming *content.ResourceNode) bool {
	if existing == nil || incoming == nil || getResourceCategory(existing) != BunnyVideoCategory {
		return false
	}

	category := BunnyVideoCategory
	incoming.CategorySlug = &category
	incoming.Slug = existing.Slug

	if incoming.OptionsPayload == nil {
		incoming.OptionsPayload = make(map[string]any)
	}
	protected := make([]string, 0, len(BunnyVideoFixedFields)+len(BunnyVideoSystemFields))
	protected = append(protected, BunnyVideoFixedFields...)
	protected = append(protected, BunnyVideoSystemFields...)
	for _, field := range protected {
		if stored, found := existing.OptionsPayload[field]; found {
			incoming.OptionsPayload[field] = stored
		} else {
			delete(incoming.OptionsPayload, field)
		}
	}
	return true
}

// GuardShopifyProductUpdate protects a Shopify product from editor writes. When the
// existing resource is a product with a gid, the stored title (Shopify's) and the stored
// shopifyStatus (the sync's) are overlaid onto the incoming node, so an editor save made
// from a stale copy cannot mark a product Shopify dropped as available again. It returns
// true when the guard applied. The existing node is a shared cache pointer and is only read.
func GuardShopifyProductUpdate(existing *content.ResourceNode, incoming *content.ResourceNode) bool {
	if existing == nil || incoming == nil || getResourceCategory(existing) != "product" {
		return false
	}
	if gid, _ := existing.OptionsPayload["gid"].(string); gid == "" {
		return false
	}

	incoming.Title = existing.Title
	if incoming.OptionsPayload == nil {
		incoming.OptionsPayload = make(map[string]any)
	}
	if stored, found := existing.OptionsPayload[shopifyStatusField]; found {
		incoming.OptionsPayload[shopifyStatusField] = stored
	} else {
		delete(incoming.OptionsPayload, shopifyStatusField)
	}
	return true
}

// IsBunnyVideoResource reports whether a resource node is in the bunny-video category.
func IsBunnyVideoResource(resource *content.ResourceNode) bool {
	return getResourceCategory(resource) == BunnyVideoCategory
}

// GetByYouTubeVideoID finds the youtube-video resource for a YouTube video id. It scans
// the category in memory, as GetByBunnyGUID does. It returns nil when no resource holds
// the id.
func (s *ResourceService) GetByYouTubeVideoID(tenantCtx *tenant.Context, videoID string) (*content.ResourceNode, error) {
	if videoID == "" {
		return nil, fmt.Errorf("youtube video id cannot be empty")
	}

	videos, err := s.GetByCategory(tenantCtx, YouTubeVideoCategory)
	if err != nil {
		return nil, fmt.Errorf("failed to load youtube videos for id lookup: %w", err)
	}

	for _, video := range videos {
		if existingID, ok := video.OptionsPayload["videoId"].(string); ok && existingID == videoID {
			return video, nil
		}
	}
	return nil, nil
}

// GuardYouTubeVideoUpdate protects a youtube-video resource from editor writes. When the
// existing resource's category is youtube-video, the stored values of videoId, every
// system field, the playlist field, the title, the slug and the category are overlaid
// onto the incoming node, so only the oneliner, the action and the local fields can
// change. It returns true when the guard applied. The existing node is a shared cache
// pointer and is only read.
func GuardYouTubeVideoUpdate(existing *content.ResourceNode, incoming *content.ResourceNode) bool {
	if existing == nil || incoming == nil || getResourceCategory(existing) != YouTubeVideoCategory {
		return false
	}

	category := YouTubeVideoCategory
	incoming.CategorySlug = &category
	incoming.Slug = existing.Slug
	incoming.Title = existing.Title

	if incoming.OptionsPayload == nil {
		incoming.OptionsPayload = make(map[string]any)
	}
	protected := make([]string, 0, len(YouTubeVideoFixedFields)+len(YouTubeVideoSystemFields)+1)
	protected = append(protected, YouTubeVideoFixedFields...)
	protected = append(protected, YouTubeVideoSystemFields...)
	// Only the playlist sync writes which playlist a video belongs to.
	protected = append(protected, YouTubeVideoPlaylistField)
	for _, field := range protected {
		if stored, found := existing.OptionsPayload[field]; found {
			incoming.OptionsPayload[field] = stored
		} else {
			delete(incoming.OptionsPayload, field)
		}
	}
	return true
}

// IsYouTubeVideoResource reports whether a resource node is in the youtube-video category.
func IsYouTubeVideoResource(resource *content.ResourceNode) bool {
	return getResourceCategory(resource) == YouTubeVideoCategory
}

// SetYouTubeVideoPlaylist writes the playlist field of a youtube-video resource: the
// slug of the imported playlist the video belongs to, or nothing when slug is empty.
// The given node is a shared cache pointer and is only read.
func (s *ResourceService) SetYouTubeVideoPlaylist(tenantCtx *tenant.Context, video *content.ResourceNode, slug string) error {
	if video == nil || getResourceCategory(video) != YouTubeVideoCategory {
		return fmt.Errorf("resource is not a %s resource", YouTubeVideoCategory)
	}

	next := *video
	next.OptionsPayload = make(map[string]any, len(video.OptionsPayload)+1)
	for k, v := range video.OptionsPayload {
		next.OptionsPayload[k] = v
	}
	if slug == "" {
		delete(next.OptionsPayload, YouTubeVideoPlaylistField)
	} else {
		next.OptionsPayload[YouTubeVideoPlaylistField] = slug
	}

	if err := s.Update(tenantCtx, &next, nil); err != nil {
		return fmt.Errorf("failed to set the playlist of youtube video resource %s: %w", video.ID, err)
	}
	return nil
}

// ClearYouTubeVideoPlaylist clears the playlist field of every youtube-video resource
// that names the given playlist slug. It returns how many resources it changed.
func (s *ResourceService) ClearYouTubeVideoPlaylist(tenantCtx *tenant.Context, slug string) (int, error) {
	if slug == "" {
		return 0, nil
	}
	cached, err := s.GetByCategory(tenantCtx, YouTubeVideoCategory)
	if err != nil {
		return 0, fmt.Errorf("failed to load youtube videos for playlist %s: %w", slug, err)
	}
	// GetByCategory returns cached pointers: collect the videos before writing any.
	videos := make([]*content.ResourceNode, 0)
	for _, video := range cached {
		if current, _ := video.OptionsPayload[YouTubeVideoPlaylistField].(string); current == slug {
			videos = append(videos, video)
		}
	}
	for _, video := range videos {
		if err := s.SetYouTubeVideoPlaylist(tenantCtx, video, ""); err != nil {
			return 0, err
		}
	}
	return len(videos), nil
}

// GetByYouTubePlaylistID finds the youtube-playlist resource for a YouTube playlist id.
// It scans the category in memory, as GetByYouTubeVideoID does. It returns nil when no
// resource holds the id.
func (s *ResourceService) GetByYouTubePlaylistID(tenantCtx *tenant.Context, playlistID string) (*content.ResourceNode, error) {
	if playlistID == "" {
		return nil, fmt.Errorf("youtube playlist id cannot be empty")
	}

	playlists, err := s.GetByCategory(tenantCtx, YouTubePlaylistCategory)
	if err != nil {
		return nil, fmt.Errorf("failed to load youtube playlists for id lookup: %w", err)
	}

	for _, playlist := range playlists {
		if existingID, ok := playlist.OptionsPayload["playlistId"].(string); ok && existingID == playlistID {
			return playlist, nil
		}
	}
	return nil, nil
}

// GuardYouTubePlaylistUpdate protects a youtube-playlist resource from editor writes.
// When the existing resource's category is youtube-playlist, the stored values of
// playlistId, every system field, the title, the slug and the category are overlaid onto
// the incoming node, so only the oneliner and the action can change. It returns true
// when the guard applied. The existing node is a shared cache pointer and is only read.
func GuardYouTubePlaylistUpdate(existing *content.ResourceNode, incoming *content.ResourceNode) bool {
	if existing == nil || incoming == nil || getResourceCategory(existing) != YouTubePlaylistCategory {
		return false
	}

	category := YouTubePlaylistCategory
	incoming.CategorySlug = &category
	incoming.Slug = existing.Slug
	incoming.Title = existing.Title

	if incoming.OptionsPayload == nil {
		incoming.OptionsPayload = make(map[string]any)
	}
	protected := make([]string, 0, len(YouTubePlaylistFixedFields)+len(YouTubePlaylistSystemFields))
	protected = append(protected, YouTubePlaylistFixedFields...)
	protected = append(protected, YouTubePlaylistSystemFields...)
	for _, field := range protected {
		if stored, found := existing.OptionsPayload[field]; found {
			incoming.OptionsPayload[field] = stored
		} else {
			delete(incoming.OptionsPayload, field)
		}
	}
	return true
}

// IsYouTubePlaylistResource reports whether a resource node is in the youtube-playlist
// category.
func IsYouTubePlaylistResource(resource *content.ResourceNode) bool {
	return getResourceCategory(resource) == YouTubePlaylistCategory
}
