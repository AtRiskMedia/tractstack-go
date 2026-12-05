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

// UserCount represents a count of users grouped by a specific dimension.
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
	VisitorType    string          `json:"visitorType"`
	SelectedUserID *string         `json:"selectedUserID,omitempty"`
	StartHour      *int            `json:"startHour,omitempty"`
	EndHour        *int            `json:"endHour,omitempty"`
	AppliedFilters []AppliedFilter `json:"appliedFilters,omitempty"`
}

// AnalyticsService handles retrieval and processing of visitor analytics data.
type AnalyticsService struct {
	broadcaster messaging.Broadcaster
	logger      *logging.ChanneledLogger
}

// PulseMetrics contains real-time activity data.
type PulseMetrics struct {
	ActiveVisitors int `json:"activeVisitors"`
	Velocity       int `json:"velocity"`
}

// NewAnalyticsService creates a new instance of AnalyticsService.
func NewAnalyticsService(broadcaster messaging.Broadcaster, logger *logging.ChanneledLogger) *AnalyticsService {
	return &AnalyticsService{
		broadcaster: broadcaster,
		logger:      logger,
	}
}

// GetFilteredVisitorCounts retrieves visitor counts filtered by time range and other criteria.
func (s *AnalyticsService) GetFilteredVisitorCounts(tenantCtx *tenant.Context, epinetID string, visitorType string, startHour, endHour *int) ([]UserCount, error) {
	start := time.Now()
	var hourKeys []string
	if startHour != nil && endHour != nil {
		hourKeys = utilities.GetHourKeysForCustomRange(*startHour, *endHour)
	} else {
		hourKeys = s.getHourKeysForTimeRange(168)
	}

	bins, _ := tenantCtx.CacheManager.GetHourlyEpinetRange(tenantCtx.TenantID, epinetID, hourKeys)
	userCounts := countVisitors(bins, visitorType)

	s.logger.Analytics().Info("Successfully retrieved filtered visitor counts", "tenantId", tenantCtx.TenantID, "epinetId", epinetID, "visitorType", visitorType, "count", len(userCounts), "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetFilteredVisitorCounts", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	return userCounts, nil
}

// countVisitors makes one pass over the bins. Per visitor it counts the steps that
// pass the visitor-type filter, judged by that step's own known flag, and marks the
// visitor known if any step in the bins knows them. Visitors with no counted step
// are left out. Sorted by count, highest first, then by id.
func countVisitors(bins map[string]*types.HourlyEpinetBin, visitorType string) []UserCount {
	counts := make(map[string]int)
	known := make(map[string]bool)
	for _, bin := range bins {
		for _, stepData := range bin.Data.Steps {
			for visitorID := range stepData.Visitors {
				isKnown := stepData.KnownVisitors[visitorID]
				if isKnown {
					known[visitorID] = true
				}
				if visitorTypeIncludes(visitorType, isKnown) {
					counts[visitorID]++
				}
			}
		}
	}

	var userCounts []UserCount
	for id, count := range counts {
		userCounts = append(userCounts, UserCount{ID: id, Count: count, IsKnown: known[id]})
	}
	sort.Slice(userCounts, func(i, j int) bool {
		if userCounts[i].Count != userCounts[j].Count {
			return userCounts[i].Count > userCounts[j].Count
		}
		return userCounts[i].ID < userCounts[j].ID
	})
	return userCounts
}

// visitorTypeIncludes applies the "known" and "anonymous" visitor filters; any other
// value includes everyone.
func visitorTypeIncludes(visitorType string, isKnown bool) bool {
	switch visitorType {
	case "known":
		return isKnown
	case "anonymous":
		return !isKnown
	default:
		return true
	}
}

func (s *AnalyticsService) getHourKeysForTimeRange(hoursBack int) []string {
	hourKeys := make([]string, hoursBack)
	now := time.Now().UTC()

	for i := range hoursBack {
		hourTime := now.Add(-time.Duration(i) * time.Hour)
		hourKeys[i] = hourTime.Format("2006-01-02-15")
	}

	return hourKeys
}

// GetPulseMetrics retrieves real-time and recent activity metrics.
func (s *AnalyticsService) GetPulseMetrics(tenantCtx *tenant.Context) (*PulseMetrics, error) {
	// 1. Get Live Session Metrics (SSE Connections)
	activeVisitors := s.broadcaster.GetActiveSessionCount(tenantCtx.TenantID)

	// 2. Get Velocity (Last Full Hour Site Bin)
	// We use the last full hour to avoid the "sawtooth" effect of the current hour resetting.
	lastHour := time.Now().UTC().Add(-1 * time.Hour)
	lastHourKey := utilities.FormatHourKey(lastHour)

	velocity := 0
	if bin, exists := tenantCtx.CacheManager.GetHourlySiteBin(tenantCtx.TenantID, lastHourKey); exists && bin.Data != nil {
		velocity = bin.Data.PageViews
	}

	return &PulseMetrics{
		ActiveVisitors: activeVisitors,
		Velocity:       velocity,
	}, nil
}
