// Package services provides application-level services that orchestrate
// business logic and coordinate between repositories and domain entities.
package services

import (
	"sort"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/messaging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
)

// UserCount is one visitor of the journey's user list. Count is the number of hours
// of the range in which the visitor did anything (active hours).
type UserCount struct {
	ID      string `json:"id"`
	Count   int    `json:"count"`
	IsKnown bool   `json:"isKnown"`
}

// AppliedFilter represents a filter applied to an analytics query.
type AppliedFilter struct {
	BeliefSlug string `json:"beliefSlug"`
	Value      string `json:"value"`
}

// SankeyFilters contains specific filters for generating Sankey diagrams.
type SankeyFilters struct {
	VisitorType string
	// SelectedUserID limits the journey to one visitor; empty means everyone.
	SelectedUserID string
	StartHour      int
	EndHour        int
	AppliedFilters []AppliedFilter
	// CampaignID limits the journey to who came by one campaign, or by none that is known
	// (directArrival); empty means everyone.
	CampaignID string
	// Arrival limits the journey to new or returning visitors; empty means both.
	Arrival string
	// SplitBy starts the journey with a column of the identities of one group (arrival,
	// known, campaign, or q: and a question's slug); empty draws the epinet alone.
	SplitBy string
}

// AnalyticsService handles retrieval and processing of visitor analytics data.
type AnalyticsService struct {
	broadcaster messaging.Broadcaster
	logger      *logging.ChanneledLogger
	// now replaces time.Now in tests; nil means time.Now.
	now func() time.Time
}

// PulseMetrics contains real-time activity data.
type PulseMetrics struct {
	ActiveVisitors int `json:"activeVisitors"`
	// Velocity is the number of distinct visitors in the last full hour, across every
	// epinet. It is nil while that hour's bins are not loaded.
	Velocity *int `json:"velocity"`
}

// NewAnalyticsService creates a new instance of AnalyticsService.
func NewAnalyticsService(broadcaster messaging.Broadcaster, logger *logging.ChanneledLogger) *AnalyticsService {
	return &AnalyticsService{
		broadcaster: broadcaster,
		logger:      logger,
	}
}

// GetFilteredVisitorCounts lists the visitors of an epinet in the range who pass the
// visitor-type filter and the slices, with each one's active hours.
func (s *AnalyticsService) GetFilteredVisitorCounts(tenantCtx *tenant.Context, epinetID string, visitorType string, startHour, endHour int, only ...Slice) ([]UserCount, error) {
	start := time.Now()
	now := timeNow(s.now)
	hourKeys := utilities.GetHourKeysForCustomRangeAt(now, startHour, endHour)

	known, err := knownVisitors(tenantCtx, now)
	if err != nil {
		return nil, err
	}

	bins, _ := tenantCtx.CacheManager.GetHourlyEpinetRange(tenantCtx.TenantID, epinetID, hourKeys)
	userCounts := countVisitors(sliceBins(bins, only), known, visitorType)

	s.logger.Analytics().Info("Successfully retrieved filtered visitor counts", "tenantId", tenantCtx.TenantID, "epinetId", epinetID, "visitorType", visitorType, "count", len(userCounts), "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetFilteredVisitorCounts", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	return userCounts, nil
}

// countVisitors makes one pass over the bins and counts, per visitor who passes the
// visitor-type filter, the hours in which the visitor is in any node. Known status
// comes from the known set. Sorted by count, highest first, then by id.
func countVisitors(bins map[string]*types.HourlyEpinetBin, known map[string]struct{}, visitorType string) []UserCount {
	counts := make(map[string]int)
	for _, bin := range bins {
		inHour := make(map[string]struct{})
		for _, stepData := range bin.Data.Steps {
			for visitorID := range stepData.Visitors {
				inHour[visitorID] = struct{}{}
			}
		}
		for visitorID := range inHour {
			counts[visitorID]++
		}
	}

	userCounts := make([]UserCount, 0, len(counts))
	for id, count := range counts {
		_, isKnown := known[id]
		if visitorTypeIncludes(visitorType, isKnown) {
			userCounts = append(userCounts, UserCount{ID: id, Count: count, IsKnown: isKnown})
		}
	}
	sort.Slice(userCounts, func(i, j int) bool {
		if userCounts[i].Count != userCounts[j].Count {
			return userCounts[i].Count > userCounts[j].Count
		}
		return userCounts[i].ID < userCounts[j].ID
	})
	return userCounts
}

// GetPulseMetrics retrieves real-time and recent activity metrics.
func (s *AnalyticsService) GetPulseMetrics(tenantCtx *tenant.Context) (*PulseMetrics, error) {
	activeVisitors := s.broadcaster.GetActiveSessionCount(tenantCtx.TenantID)

	velocity, err := s.lastFullHourVisitors(tenantCtx)
	if err != nil {
		return nil, err
	}

	return &PulseMetrics{
		ActiveVisitors: activeVisitors,
		Velocity:       velocity,
	}, nil
}

// lastFullHourVisitors counts the distinct visitors of the last full hour across
// every epinet, from the hourly bins. The last full hour is used so the number does
// not restart with each new hour. It returns nil when the tenant has no epinet or an
// epinet's bin for that hour is not loaded: the count is then not known.
func (s *AnalyticsService) lastFullHourVisitors(tenantCtx *tenant.Context) (*int, error) {
	epinets, err := tenantCtx.EpinetRepo().FindAll(tenantCtx.TenantID)
	if err != nil {
		return nil, err
	}

	lastHourKey := utilities.FormatHourKey(timeNow(s.now).UTC().Truncate(time.Hour).Add(-time.Hour))
	visitors := make(map[string]struct{})
	loaded := false
	for _, epinet := range epinets {
		if epinet == nil {
			continue
		}
		bin, exists := tenantCtx.CacheManager.GetHourlyEpinetBin(tenantCtx.TenantID, epinet.ID, lastHourKey)
		if !exists {
			return nil, nil
		}
		loaded = true
		for _, stepData := range bin.Data.Steps {
			for visitorID := range stepData.Visitors {
				visitors[visitorID] = struct{}{}
			}
		}
	}
	if !loaded {
		return nil, nil
	}
	count := len(visitors)
	return &count, nil
}
