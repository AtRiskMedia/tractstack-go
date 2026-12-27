// Package services provides application-level services that orchestrate
// business logic and coordinate between repositories and domain entities.
package services

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/repositories"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/services/markdown"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/mitchellh/mapstructure"
)

// PaneService orchestrates pane operations with cache-first repository pattern
type PaneService struct {
	logger               *logging.ChanneledLogger
	registryOrchestrator *RegistryRebuildOrchestrator
	markdownConverter    *markdown.Converter
	llmService           *LLMService
	resourceService      *ResourceService
}

// PaneTemplatePayload represents the template format for a pane
type PaneTemplatePayload struct {
	PaneNode   *content.PaneNode `json:"paneNode"`
	ChildNodes []any             `json:"childNodes"`
}

// AITitleSlug represents the validated and sanitized struct from an AI response.
type AITitleSlug struct {
	Title string `json:"title"`
	Slug  string `json:"slug"`
}

// paneNeedingAI is a helper struct to track panes that need AI processing.
type paneNeedingAI struct {
	payload  map[string]any
	markdown string
	index    int
}

// a regex to validate the slug format strictly.
var slugRegex = regexp.MustCompile(`^[a-z0-9-]+$`)

// NewPaneService creates a new pane service singleton
func NewPaneService(
	logger *logging.ChanneledLogger,
	registryOrchestrator *RegistryRebuildOrchestrator,
	llmService *LLMService,
	resourceService *ResourceService,
) *PaneService {
	return &PaneService{
		logger:               logger,
		registryOrchestrator: registryOrchestrator,
		markdownConverter:    markdown.NewConverter(),
		llmService:           llmService,
		resourceService:      resourceService,
	}
}

// StringToTimeHookFunc is a mapstructure hook that converts string to time.Time.
func StringToTimeHookFunc() mapstructure.DecodeHookFunc {
	return func(
		f reflect.Type,
		t reflect.Type,
		data any,
	) (any, error) {
		if t != reflect.TypeOf(time.Time{}) {
			return data, nil
		}
		if f.Kind() != reflect.String {
			return data, nil
		}
		return time.Parse(time.RFC3339Nano, data.(string))
	}
}

// isSystemGenerated checks if a title and slug match the system-generated pattern.
func isSystemGenerated(title, slug any) bool {
	titleStr, titleOk := title.(string)
	slugStr, slugOk := slug.(string)

	if !titleOk || !slugOk {
		return false
	}

	titleParts := strings.Split(titleStr, "-")
	slugParts := strings.Split(slugStr, "-")

	if len(titleParts) < 2 || len(slugParts) < 2 {
		return false
	}

	lastTitlePart := titleParts[len(titleParts)-1]
	lastSlugPart := slugParts[len(slugParts)-1]

	return len(lastTitlePart) == 4 && len(lastSlugPart) == 4
}

// convertPayloadToPaneNode safely converts a map to a PaneNode struct.
func convertPayloadToPaneNode(payload map[string]any) (*content.PaneNode, error) {
	var pane content.PaneNode
	config := &mapstructure.DecoderConfig{
		Result:           &pane,
		WeaklyTypedInput: true,
		DecodeHook:       StringToTimeHookFunc(),
	}
	decoder, err := mapstructure.NewDecoder(config)
	if err != nil {
		return nil, fmt.Errorf("failed to create mapstructure decoder: %w", err)
	}
	if err := decoder.Decode(payload); err != nil {
		return nil, fmt.Errorf("failed to decode payload into PaneNode: %w", err)
	}
	return &pane, nil
}

// paneBatchSize is how many panes one transaction saves: 23 requests, 2.2 s at the slowest
// speed measured on Turso, which ends a transaction that blocks another writer after 5 s.
// A variable only so that tests can set it.
var paneBatchSize = 5

// savePanes stores new panes and updates known ones, paneBatchSize to a transaction, and
// stops at the first batch that fails: the batches before it stay. It returns the ids saved.
func (s *PaneService) savePanes(tenantCtx *tenant.Context, panes []*content.PaneNode, metas map[string]map[string]json.RawMessage) ([]string, error) {
	for _, pane := range panes {
		if pane.ID == "" || pane.Title == "" || pane.Slug == "" {
			return nil, fmt.Errorf("pane %q needs an id, a title and a slug", pane.ID)
		}
	}
	writes := make([]repositories.PaneWrite, len(panes))
	for i, pane := range panes {
		body, err := s.markdownConverter.PaneMarkdown(pane.ID, pane.OptionsPayload)
		if err != nil {
			return nil, fmt.Errorf("markdown generation failed for pane %s: %w", pane.ID, err)
		}
		writes[i] = repositories.PaneWrite{Pane: pane, MarkdownBody: body, Meta: metas[pane.ID]}
	}

	var saved, tried []string
	var err error
	for batch := range slices.Chunk(writes, paneBatchSize) {
		for _, write := range batch {
			tried = append(tried, write.Pane.ID)
		}
		if err = tenantCtx.PaneRepo().SaveMany(tenantCtx.TenantID, batch); err != nil {
			break
		}
		saved = slices.Clone(tried)
	}
	// Also for the batch that failed: it may have landed.
	s.enqueueRegistries(tenantCtx, s.pagesOf(tenantCtx, tried))
	if err != nil {
		return saved, fmt.Errorf("saved %d of %d panes: %w", len(saved), len(panes), err)
	}
	return saved, nil
}

// paneMetaOf reads the "meta" of a pane as a save sends it: an object of keys,
// each any JSON value (null deletes the key). A save that sends none changes none.
func paneMetaOf(payload map[string]any) (map[string]json.RawMessage, error) {
	raw, ok := payload["meta"]
	if !ok || raw == nil {
		return nil, nil
	}
	object, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("pane %v: meta must be an object", payload["id"])
	}
	meta := make(map[string]json.RawMessage, len(object))
	for key, value := range object {
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, fmt.Errorf("pane %v: meta %q: %w", payload["id"], key, err)
		}
		meta[key] = encoded
	}
	if err := content.ValidPaneMeta(meta); err != nil {
		return nil, fmt.Errorf("pane %v: %w", payload["id"], err)
	}
	return meta, nil
}

// BulkProcessPanes handles the efficient processing of multiple panes,
// including batch AI title/slug generation for system-generated panes.
func (s *PaneService) BulkProcessPanes(tenantCtx *tenant.Context, panePayloads []map[string]any, _ *http.Request) ([]string, error) {
	start := time.Now()
	var panesNeedingAI []paneNeedingAI

	for i, payload := range panePayloads {
		id, _ := payload["id"].(string)
		title, _ := payload["title"].(string)
		slug, _ := payload["slug"].(string)
		optionsPayload, _ := payload["optionsPayload"].(map[string]any)

		// Saving never takes points: a hosted site keeps the plain names.
		if vendor, _ := tenant.TextVendor(tenantCtx.CurrentConfig()); isSystemGenerated(title, slug) && vendor != tenant.ModuleIncluded {
			markdownBody, _ := s.markdownConverter.PaneMarkdown(id, optionsPayload)
			if markdownBody != "" {
				panesNeedingAI = append(panesNeedingAI, paneNeedingAI{payload, markdownBody, i})
			}
		}
	}

	if len(panesNeedingAI) > 0 {
		s.logger.Content().Info("Found system-generated panes, attempting batch AI title generation.", "count", len(panesNeedingAI), "tenantId", tenantCtx.TenantID)
		aiResults, err := s.batchGetAITitles(tenantCtx, panesNeedingAI)
		if err != nil {
			s.logger.System().Warn("Batch AI title generation failed. Proceeding with system-generated names.", "error", err, "tenantId", tenantCtx.TenantID)
		} else {
			for i, result := range aiResults {
				originalIndex := panesNeedingAI[i].index
				panePayloads[originalIndex]["title"] = result.Title
				panePayloads[originalIndex]["slug"] = result.Slug
			}
			s.logger.Content().Info("Successfully updated panes with AI-generated titles and slugs.", "count", len(aiResults), "tenantId", tenantCtx.TenantID)
		}
	}

	// A pane's meta is sent beside its fields and stored beside the pane. It is
	// never put on the pane itself, which is cached and served by public reads.
	metas := make(map[string]map[string]json.RawMessage)
	panes := make([]*content.PaneNode, len(panePayloads))
	for i, payload := range panePayloads {
		meta, err := paneMetaOf(payload)
		if err != nil {
			return nil, err
		}
		if id, _ := payload["id"].(string); id != "" && len(meta) > 0 {
			metas[id] = meta
		}
		// Taken off the payload before it becomes the pane that is cached.
		delete(payload, "meta")
		pane, err := convertPayloadToPaneNode(payload)
		if err == nil {
			pane.Meta = nil
		}
		if err != nil {
			s.logger.Content().Error("Failed to convert payload to PaneNode, failing the save.", "error", err, "payloadId", payload["id"], "tenantId", tenantCtx.TenantID)
			return nil, err
		}
		panes[i] = pane
	}
	processedIDs, err := s.savePanes(tenantCtx, panes, metas)
	if err != nil {
		return nil, err
	}

	s.logger.Content().Info("Successfully processed bulk panes", "tenantId", tenantCtx.TenantID, "count", len(processedIDs), "duration", time.Since(start))
	s.logger.Perf().Info("Performance for BulkProcessPanes", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "paneCount", len(panePayloads))
	return processedIDs, nil
}

// titlesSchema is the shape of the titles reply. A schema cannot limit a
// string's length, so the lengths stay a prompt rule and a check below.
var titlesSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "items": {
      "type": "array",
      "items": {
        "type": "object",
        "properties": {
          "title": {"type": "string"},
          "slug": {"type": "string"}
        },
        "required": ["title", "slug"],
        "additionalProperties": false
      }
    }
  },
  "required": ["items"],
  "additionalProperties": false
}`)

const (
	aiTitleMaxLength = 60
	aiSlugMaxLength  = 50
)

const titlesSystemPrompt = `You write the title and the URL slug of sections of a web page. You are given a JSON array of sections, each with an index and its content as markdown. Reply with one item per section, in the same order.

For each section:
- title: what the section is about, in plain words, at most 60 characters.
- slug: lowercase words joined by hyphens, using only a-z, 0-9 and hyphens, at most 50 characters and ideally under 40.`

var (
	slugDisallowed   = regexp.MustCompile(`[^a-z0-9-]`)
	slugHyphenRepeat = regexp.MustCompile(`--+`)
)

// batchGetAITitles gets titles and slugs from the text model and validates the
// output. The reply's shape is enforced by titlesSchema; what a schema cannot
// say (count, lengths, slug characters) is checked here.
func (s *PaneService) batchGetAITitles(tenantCtx *tenant.Context, panes []paneNeedingAI) ([]AITitleSlug, error) {
	type titleInput struct {
		Index    int    `json:"index"`
		Markdown string `json:"markdown"`
	}
	batchInput := make([]titleInput, len(panes))
	for i, pane := range panes {
		batchInput[i] = titleInput{Index: i, Markdown: pane.markdown}
	}

	batchJSON, err := json.Marshal(batchInput)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal the sections for titles: %w", err)
	}

	result, err := s.llmService.Complete(tenantCtx, LLMCall{
		System:     titlesSystemPrompt,
		User:       string(batchJSON),
		Schema:     titlesSchema,
		SchemaName: "pane_titles",
	})
	if err != nil {
		return nil, fmt.Errorf("titles call failed: %w", err)
	}

	var reply struct {
		Items []AITitleSlug `json:"items"`
	}
	if err := json.Unmarshal([]byte(result.Content), &reply); err != nil {
		return nil, fmt.Errorf("the titles reply is not the expected JSON: %w", err)
	}
	results := reply.Items

	if len(results) != len(panes) {
		return nil, fmt.Errorf("the titles reply has %d items, expected %d", len(results), len(panes))
	}

	for i := range results {
		title := strings.TrimSpace(results[i].Title)
		if title == "" {
			return nil, fmt.Errorf("item %d has an empty title", i)
		}
		if runes := []rune(title); len(runes) > aiTitleMaxLength {
			title = strings.TrimSpace(string(runes[:aiTitleMaxLength]))
		}
		results[i].Title = title

		if len(results[i].Slug) == 0 {
			return nil, fmt.Errorf("item %d has an empty slug", i)
		}
		sanitizedSlug := strings.ToLower(results[i].Slug)
		sanitizedSlug = strings.ReplaceAll(sanitizedSlug, " ", "-")
		sanitizedSlug = slugDisallowed.ReplaceAllString(sanitizedSlug, "")
		sanitizedSlug = slugHyphenRepeat.ReplaceAllString(sanitizedSlug, "-")
		sanitizedSlug = strings.Trim(sanitizedSlug, "-")

		if len(sanitizedSlug) > aiSlugMaxLength {
			sanitizedSlug = sanitizedSlug[:aiSlugMaxLength]
			sanitizedSlug = strings.Trim(sanitizedSlug, "-")
		}

		if !slugRegex.MatchString(sanitizedSlug) || len(sanitizedSlug) == 0 {
			return nil, fmt.Errorf("slug for item %d ('%s') is invalid after sanitization", i, results[i].Slug)
		}
		results[i].Slug = sanitizedSlug
	}

	return results, nil
}

// GetAllIDs returns all pane IDs for a tenant by leveraging the robust repository.
func (s *PaneService) GetAllIDs(tenantCtx *tenant.Context) ([]string, error) {
	start := time.Now()
	paneRepo := tenantCtx.PaneRepo()

	panes, err := paneRepo.FindAll(tenantCtx.TenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to get all panes from repository: %w", err)
	}

	ids := make([]string, len(panes))
	for i, pane := range panes {
		ids[i] = pane.ID
	}

	s.logger.Content().Info("Successfully retrieved all pane IDs", "tenantId", tenantCtx.TenantID, "count", len(ids), "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetAllPaneIDs", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	return ids, nil
}

// GetByID returns a pane by ID (cache-first via repository)
func (s *PaneService) GetByID(tenantCtx *tenant.Context, id string) (*content.PaneNode, error) {
	start := time.Now()
	if id == "" {
		return nil, fmt.Errorf("pane ID cannot be empty")
	}

	paneRepo := tenantCtx.PaneRepo()
	pane, err := paneRepo.FindByID(tenantCtx.TenantID, id)
	if err != nil {
		return nil, fmt.Errorf("failed to get pane %s: %w", id, err)
	}

	s.logger.Content().Info("Successfully retrieved pane by ID", "tenantId", tenantCtx.TenantID, "paneId", id, "found", pane != nil, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetPaneByID", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "paneId", id)

	return pane, nil
}

// GetByIDs returns multiple panes by IDs (cache-first with bulk loading via repository)
func (s *PaneService) GetByIDs(tenantCtx *tenant.Context, ids []string) ([]*content.PaneNode, error) {
	start := time.Now()
	if len(ids) == 0 {
		return []*content.PaneNode{}, nil
	}

	paneRepo := tenantCtx.PaneRepo()
	panes, err := paneRepo.FindByIDs(tenantCtx.TenantID, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to get panes by IDs from repository: %w", err)
	}

	s.logger.Content().Info("Successfully retrieved panes by IDs", "tenantId", tenantCtx.TenantID, "requestedCount", len(ids), "foundCount", len(panes), "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetPanesByIDs", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "requestedCount", len(ids))

	return panes, nil
}

// GetBySlug returns a pane by slug (cache-first via repository)
func (s *PaneService) GetBySlug(tenantCtx *tenant.Context, slug string) (*content.PaneNode, error) {
	start := time.Now()
	if slug == "" {
		return nil, fmt.Errorf("pane slug cannot be empty")
	}

	paneRepo := tenantCtx.PaneRepo()
	pane, err := paneRepo.FindBySlug(tenantCtx.TenantID, slug)
	if err != nil {
		return nil, fmt.Errorf("failed to get pane by slug %s: %w", slug, err)
	}

	s.logger.Content().Info("Successfully retrieved pane by slug", "tenantId", tenantCtx.TenantID, "slug", slug, "found", pane != nil, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetPaneBySlug", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "slug", slug)

	return pane, nil
}

// GetContextPanes returns all context panes (cache-first with filtering via repository)
func (s *PaneService) GetContextPanes(tenantCtx *tenant.Context) ([]*content.PaneNode, error) {
	start := time.Now()
	paneRepo := tenantCtx.PaneRepo()
	contextPanes, err := paneRepo.FindContext(tenantCtx.TenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to get context panes: %w", err)
	}

	s.logger.Content().Info("Successfully retrieved context panes", "tenantId", tenantCtx.TenantID, "count", len(contextPanes), "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetContextPanes", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	return contextPanes, nil
}

// GetPaneTemplate returns a pane template in the same format as full-payload
func (s *PaneService) GetPaneTemplate(tenantCtx *tenant.Context, paneID string) (*PaneTemplatePayload, error) {
	start := time.Now()
	if paneID == "" {
		return nil, fmt.Errorf("pane ID cannot be empty")
	}

	pane, err := s.GetByID(tenantCtx, paneID)
	if err != nil {
		return nil, fmt.Errorf("failed to get pane %s: %w", paneID, err)
	}
	if pane == nil {
		return nil, fmt.Errorf("pane not found with ID %s", paneID)
	}

	var childNodes []any
	if pane.OptionsPayload != nil {
		if nodes, exists := pane.OptionsPayload["nodes"]; exists {
			if nodesArray, ok := nodes.([]any); ok {
				childNodes = nodesArray
			}
		}
	}

	cleanedPane := *pane
	cleanedPane.OptionsPayload = make(map[string]any)
	if pane.OptionsPayload != nil {
		for k, v := range pane.OptionsPayload {
			if k != "nodes" {
				cleanedPane.OptionsPayload[k] = v
			}
		}
	}

	payload := &PaneTemplatePayload{
		PaneNode:   &cleanedPane,
		ChildNodes: childNodes,
	}

	s.logger.Content().Info("Successfully generated pane template", "tenantId", tenantCtx.TenantID, "paneId", paneID, "childNodeCount", len(childNodes), "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetPaneTemplate", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "paneId", paneID)

	return payload, nil
}

// BulkUpdateFilePaneRelationships updates file-pane relationships for multiple panes
func (s *PaneService) BulkUpdateFilePaneRelationships(tenantCtx *tenant.Context, relationships map[string][]string) error {
	start := time.Now()
	if len(relationships) == 0 {
		return fmt.Errorf("relationships map cannot be empty")
	}

	paneRepo := tenantCtx.PaneRepo()
	for paneID := range relationships {
		if paneID == "" {
			return fmt.Errorf("pane ID cannot be empty")
		}
	}

	if err := paneRepo.UpdateFilePaneRelationships(tenantCtx.TenantID, relationships); err != nil {
		return fmt.Errorf("failed to bulk update file-pane relationships: %w", err)
	}

	s.logger.Content().Info("Successfully bulk updated file-pane relationships", "tenantId", tenantCtx.TenantID, "paneCount", len(relationships), "duration", time.Since(start))
	s.logger.Perf().Info("Performance for BulkUpdateFilePaneRelationships", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "paneCount", len(relationships))

	return nil
}

// pagesOf returns the pages that hold any of the panes.
func (s *PaneService) pagesOf(tenantCtx *tenant.Context, paneIDs []string) []string {
	pageIDs, err := tenantCtx.StoryFragmentRepo().FindIDsByPaneIDs(paneIDs)
	if err != nil {
		s.logger.Content().Error("Failed to find the pages of saved panes", "error", err, "paneIds", paneIDs)
	}
	return pageIDs
}

// enqueueRegistries has the belief registries of pages rebuilt.
func (s *PaneService) enqueueRegistries(tenantCtx *tenant.Context, pageIDs []string) {
	for _, id := range pageIDs {
		if !s.registryOrchestrator.EnqueueRebuild(tenantCtx.TenantID, id) {
			tenantCtx.CacheManager.InvalidateStoryfragmentBeliefRegistry(tenantCtx.TenantID, id)
		}
	}
}

// SearchContent calls the repository to perform a prefix search on pane markdown content.
func (s *PaneService) SearchContent(tenantCtx *tenant.Context, term string) ([]repositories.FTSResult, error) {
	repo := tenantCtx.PaneRepo()
	return repo.SearchContent(tenantCtx.TenantID, term)
}

// FindPaneContextStatus calls the repository to check the context status for a list of pane IDs.
func (s *PaneService) FindPaneContextStatus(tenantCtx *tenant.Context, paneIDs []string) (map[string]bool, error) {
	repo := tenantCtx.PaneRepo()
	return repo.FindPaneContextStatus(tenantCtx.TenantID, paneIDs)
}

// BulkDelete deletes multiple panes efficiently by deduplicating side effects
func (s *PaneService) BulkDelete(tenantCtx *tenant.Context, ids []string) error {
	start := time.Now()
	if len(ids) == 0 {
		return nil
	}

	pageIDs := s.pagesOf(tenantCtx, ids) // before the delete: it removes the panes from their pages
	err := tenantCtx.PaneRepo().DeleteMany(tenantCtx.TenantID, ids)
	s.enqueueRegistries(tenantCtx, pageIDs) // also after an error: the delete may have landed
	if err != nil {
		return fmt.Errorf("failed to bulk delete panes: %w", err)
	}

	s.logger.Content().Info("Successfully bulk deleted panes", "tenantId", tenantCtx.TenantID, "count", len(ids), "duration", time.Since(start))
	s.logger.Perf().Info("Performance for BulkDeletePanes", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true, "count", len(ids))

	return nil
}
