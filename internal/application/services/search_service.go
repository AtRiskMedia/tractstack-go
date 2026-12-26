// Package services provides application-level services that orchestrate
// business logic and coordinate between repositories and domain entities.
package services

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/repositories"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// DiscoverySuggestion represents a single, unique suggestion for the search modal.
type DiscoverySuggestion struct {
	Term string `json:"term"`
	Type string `json:"type"` // "TITLE", "TOPIC", "CONTENT", or "COLLECTION"
}

// CategorizedResults holds the final, de-duplicated search results.
type CategorizedResults struct {
	StoryFragmentResults []repositories.FTSResult `json:"storyFragmentResults"`
	ContextPaneResults   []repositories.FTSResult `json:"contextPaneResults"`
	ResourceResults      []repositories.FTSResult `json:"resourceResults"`
}

// SearchService orchestrates search operations across multiple content types.
type SearchService struct {
	logger               *logging.ChanneledLogger
	paneService          *PaneService
	storyFragmentService *StoryFragmentService
	resourceService      *ResourceService
	contentMapService    *ContentMapService
}

// NewSearchService creates a new search service.
func NewSearchService(logger *logging.ChanneledLogger, ps *PaneService, sfs *StoryFragmentService, rs *ResourceService, cms *ContentMapService) *SearchService {
	return &SearchService{
		logger:               logger,
		paneService:          ps,
		storyFragmentService: sfs,
		resourceService:      rs,
		contentMapService:    cms,
	}
}

// GetDiscoverSuggestions provides "as-you-type" suggestions.
func (s *SearchService) GetDiscoverSuggestions(tenantCtx *tenant.Context, query string) ([]DiscoverySuggestion, error) {
	var wg sync.WaitGroup
	var mutex sync.Mutex
	suggestions := make(map[string]string) // Use map for easy de-duplication: term -> type
	var firstError error

	addSuggestion := func(term, termType string) {
		mutex.Lock()
		defer mutex.Unlock()

		// Remove the snippet markers and ellipses
		term = strings.ReplaceAll(term, ">>>", "")
		term = strings.ReplaceAll(term, "<<<", "")
		term = strings.ReplaceAll(term, "...", "")
		cleanedTerm := strings.ToLower(strings.TrimSpace(term))

		// Prioritize better match types (TITLE > COLLECTION > TOPIC > CONTENT)
		if existingType, exists := suggestions[cleanedTerm]; exists {
			switch {
			case existingType == "CONTENT" && (termType == "TITLE" || termType == "COLLECTION" || termType == "TOPIC"):
				suggestions[cleanedTerm] = termType
			case existingType == "TOPIC" && (termType == "TITLE" || termType == "COLLECTION"):
				suggestions[cleanedTerm] = termType
			case existingType == "COLLECTION" && termType == "TITLE":
				suggestions[cleanedTerm] = termType
			}
		} else {
			suggestions[cleanedTerm] = termType
		}
	}

	setError := func(err error) {
		mutex.Lock()
		defer mutex.Unlock()
		if firstError == nil {
			firstError = err
		}
	}

	// recoverInto turns a panic in one search goroutine into the request's error. It is
	// deferred after wg.Done, so it runs first and the error is recorded before Wait returns.
	recoverInto := func(name string) func(any) {
		return func(v any) { setError(fmt.Errorf("panic in %s: %v", name, v)) }
	}

	// The search tables hold drafts too; no words of one are suggested.
	view, err := s.contentMapService.PublicView(tenantCtx)
	if err != nil {
		return nil, err
	}
	anyID := func(string) bool { return true }

	// Wrapper for FTS searches
	runFTSSearch := func(name string, searcher func(*tenant.Context, string) ([]repositories.FTSResult, error), public func(id string) bool) {
		defer wg.Done()
		defer utilities.Recover(name, s.logger.Content(), recoverInto(name))
		results, err := searcher(tenantCtx, query)
		if err != nil {
			setError(err)
			return
		}
		for _, res := range results {
			if public(res.ID) {
				addSuggestion(res.Term, "TEXT")
			}
		}
	}

	// Goroutine 1, 2, 3: FTS Searches
	wg.Add(3)
	go runFTSSearch("search suggestions panes", s.paneService.SearchContent, view.Pane)
	go runFTSSearch("search suggestions storyfragments", s.storyFragmentService.SearchMetadata, view.Page)
	go runFTSSearch("search suggestions resources", s.resourceService.SearchBodies, anyID)

	// Goroutine 4: Topic Search using ContentMap
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer utilities.Recover("search suggestions topics", s.logger.Content(), recoverInto("search suggestions topics"))

		// Get cached content map
		cachedItems, err := s.contentMapService.PublicContentMap(tenantCtx)
		if err != nil {
			setError(err)
			return
		}

		// Find the special "all-topics" entry
		var allTopics []string
		for _, item := range cachedItems {
			if item.Type == "Topic" && item.ID == "all-topics" {
				allTopics = item.Topics
				break
			}
		}

		// Filter topics by query (case-insensitive substring match)
		queryLower := strings.ToLower(query)
		for _, topic := range allTopics {
			if strings.Contains(strings.ToLower(topic), queryLower) {
				addSuggestion(topic, "TOPIC")
			}
		}
	}()

	// Goroutine 5: Resource Title N-gram Search (COLLECTION)
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer utilities.Recover("search suggestions collections", s.logger.Content(), recoverInto("search suggestions collections"))
		// Only search collection resources if COLLECTION_ROUTES is configured
		if len(config.CollectionRoutes) == 0 {
			return
		}

		// Get all resources from cache-first repository
		resources, err := s.resourceService.GetAll(tenantCtx)
		if err != nil {
			setError(err)
			return
		}

		// Filter and search resource titles for n-gram matches
		queryLower := strings.ToLower(query)
		for _, resource := range resources {
			// Only include resources from collection routes
			if resource.CategorySlug != nil {
				isInCollection := false
				for _, route := range config.CollectionRoutes {
					if *resource.CategorySlug == route {
						isInCollection = true
						break
					}
				}

				if isInCollection {
					titleLower := strings.ToLower(resource.Title)
					// Simple n-gram match: check if query is contained in title
					if strings.Contains(titleLower, queryLower) {
						addSuggestion(resource.Title, "EXACT")
					}
				}
			}
		}
	}()

	wg.Wait()

	if firstError != nil {
		return nil, firstError
	}

	resultList := make([]DiscoverySuggestion, 0, len(suggestions))
	for term, termType := range suggestions {
		resultList = append(resultList, DiscoverySuggestion{Term: term, Type: termType})
	}

	// Sort with priority: TITLE > COLLECTION > TOPIC > CONTENT, then alphabetically
	sort.Slice(resultList, func(i, j int) bool {
		typeI, typeJ := resultList[i].Type, resultList[j].Type

		// Define type priorities
		priorityMap := map[string]int{
			"TITLE": 1,
			"EXACT": 2,
			"TOPIC": 3,
			"TEXT":  4,
		}

		priorityI := priorityMap[typeI]
		priorityJ := priorityMap[typeJ]

		if priorityI != priorityJ {
			return priorityI < priorityJ
		}

		// Same priority, sort alphabetically
		return resultList[i].Term < resultList[j].Term
	})

	return resultList, nil
}

// RetrieveFullResults performs a deep search based on a selected term.
func (s *SearchService) RetrieveFullResults(tenantCtx *tenant.Context, term string, isTopic bool) (*CategorizedResults, error) {
	// Get the entire content map from cache once. This is our primary lookup table.
	cachedItems, err := s.contentMapService.PublicContentMap(tenantCtx)
	if err != nil {
		return nil, err
	}

	// Initialize results
	results := &CategorizedResults{
		StoryFragmentResults: []repositories.FTSResult{},
		ContextPaneResults:   []repositories.FTSResult{},
		ResourceResults:      []repositories.FTSResult{},
	}

	// --- Topic Search Path (uses content map) ---
	if isTopic {
		termLower := strings.ToLower(term)
		for _, item := range cachedItems {
			if item.Type == "StoryFragment" && item.Topics != nil {
				for _, topic := range item.Topics {
					if strings.EqualFold(topic, termLower) {
						results.StoryFragmentResults = append(results.StoryFragmentResults, repositories.FTSResult{
							ID:        item.ID,
							Relevance: 0.99, // High relevance for topic matches
							Term:      term,
						})
						break // Only add once per story fragment
					}
				}
			}
		}
		return results, nil
	}

	// --- Standard Term Search Path (uses FTS then content map) ---
	// The map read above holds no draft, but the search tables do.
	view := publicView(cachedItems)

	var wg sync.WaitGroup
	var mutex sync.Mutex
	var firstError error

	setError := func(err error) {
		mutex.Lock()
		defer mutex.Unlock()
		if firstError == nil {
			firstError = err
		}
	}

	// withLock runs fn holding mutex and releases it with a defer, so a panic inside fn
	// cannot leave mutex held (the recover's setError takes it).
	withLock := func(fn func()) {
		mutex.Lock()
		defer mutex.Unlock()
		fn()
	}

	// recoverInto turns a panic in one search goroutine into the request's error. It is
	// deferred after wg.Done, so it runs first and the error is recorded before Wait returns.
	recoverInto := func(name string) func(any) {
		return func(v any) { setError(fmt.Errorf("panic in %s: %v", name, v)) }
	}

	// 1. Search StoryFragment metadata (FTS)
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer utilities.Recover("search storyfragments", s.logger.Content(), recoverInto("search storyfragments"))
		sfResults, err := s.storyFragmentService.SearchMetadata(tenantCtx, term)
		if err != nil {
			setError(err)
			return
		}
		withLock(func() {
			for _, result := range sfResults {
				if view.Page(result.ID) {
					results.StoryFragmentResults = append(results.StoryFragmentResults, result)
				}
			}
		})
	}()

	// 2. Search Resource bodies (FTS)
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer utilities.Recover("search resources", s.logger.Content(), recoverInto("search resources"))
		resourceResults, err := s.resourceService.SearchBodies(tenantCtx, term)
		if err != nil {
			setError(err)
			return
		}
		withLock(func() {
			results.ResourceResults = append(results.ResourceResults, resourceResults...)
		})
	}()

	// 3. Search Pane content (FTS) and then resolve parents using the Content Map
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer utilities.Recover("search panes", s.logger.Content(), recoverInto("search panes"))
		// Hit the FTS table to get matching pane IDs
		paneFTSResults, err := s.paneService.SearchContent(tenantCtx, term)
		if err != nil {
			setError(err)
			return
		}
		if len(paneFTSResults) == 0 {
			return
		}

		// Create a quick lookup map of paneID -> FTS result
		ftsResultMap := make(map[string]repositories.FTSResult)
		for _, res := range paneFTSResults {
			ftsResultMap[res.ID] = res
		}

		// Now, iterate through the *cached content map* to find parents and context panes
		// This avoids any further database hits.
		parentStoryFragmentIDs := make(map[string]bool)

		withLock(func() {
			for _, item := range cachedItems {
				// Case A: The map item is a Pane that matched our FTS search
				if item.Type == "Pane" {
					if _, ok := ftsResultMap[item.ID]; ok {
						// Check if it's a context pane
						if item.IsContext != nil && *item.IsContext {
							results.ContextPaneResults = append(results.ContextPaneResults, ftsResultMap[item.ID])
						}
					}
				}

				// Case B: The map item is a StoryFragment. Check if it contains a pane that matched our FTS search.
				if item.Type == "StoryFragment" && item.Panes != nil {
					for _, paneIDInSF := range item.Panes {
						if _, ok := ftsResultMap[paneIDInSF]; ok {
							parentStoryFragmentIDs[item.ID] = true // Found a parent
							break                                  // Move to the next story fragment
						}
					}
				}
			}

			// Add the discovered parent StoryFragments to the results
			for sfID := range parentStoryFragmentIDs {
				results.StoryFragmentResults = append(results.StoryFragmentResults, repositories.FTSResult{
					ID:        sfID,
					Relevance: 0.5, // Indicate that this was a match via pane content
					Term:      term,
				})
			}
		})
	}()

	wg.Wait()

	if firstError != nil {
		return nil, firstError
	}

	// Non-topic search: Check for COLLECTION title matches first (uses cache-first GetAll)
	if len(config.CollectionRoutes) > 0 {
		resources, err := s.resourceService.GetAll(tenantCtx) // This uses cache
		if err == nil {
			for _, resource := range resources {
				if resource.CategorySlug != nil {
					isInCollection := false
					for _, route := range config.CollectionRoutes {
						if *resource.CategorySlug == route {
							isInCollection = true
							break
						}
					}
					if isInCollection && strings.EqualFold(resource.Title, term) {
						results.ResourceResults = append(results.ResourceResults, repositories.FTSResult{
							ID: resource.ID, Relevance: 0.95, Term: term,
						})
					}
				}
			}
		}
	}

	// De-duplicate results within each category by ID
	results.StoryFragmentResults = s.deduplicateFTSResults(results.StoryFragmentResults)
	results.ContextPaneResults = s.deduplicateFTSResults(results.ContextPaneResults)
	results.ResourceResults = s.deduplicateFTSResults(results.ResourceResults)

	return results, nil
}

// deduplicateFTSResults removes duplicate entries based on ID, keeping the one with the highest relevance.
func (s *SearchService) deduplicateFTSResults(results []repositories.FTSResult) []repositories.FTSResult {
	if len(results) <= 1 {
		return results
	}

	seen := make(map[string]repositories.FTSResult)
	for _, result := range results {
		if existing, exists := seen[result.ID]; exists {
			if result.Relevance > existing.Relevance {
				seen[result.ID] = result
			}
		} else {
			seen[result.ID] = result
		}
	}

	deduplicated := make([]repositories.FTSResult, 0, len(seen))
	for _, result := range seen {
		deduplicated = append(deduplicated, result)
	}

	// Sort by relevance descending
	sort.Slice(deduplicated, func(i, j int) bool {
		return deduplicated[i].Relevance > deduplicated[j].Relevance
	})

	return deduplicated
}
