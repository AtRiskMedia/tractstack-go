package services

import (
	"sort"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
)

// HourlyActivity is the hourly node activity of a range. Each visitor id appears
// once, in Visitors; Hours maps hour key -> content id -> that content's activity in
// the hour, whose Visitors are indexes into the top-level list.
type HourlyActivity struct {
	Visitors []string                                `json:"visitors"`
	Hours    map[string]map[string]*HourNodeActivity `json:"hours"`
}

// HourNodeActivity is one content item's activity in one hour: event counts by verb,
// and its unique visitors as indexes into HourlyActivity.Visitors (ascending).
type HourNodeActivity struct {
	Events   map[string]int `json:"events"`
	Visitors []int          `json:"visitors"`
}

// NewHourlyActivity returns an empty HourlyActivity (no visitors, no hours).
func NewHourlyActivity() *HourlyActivity {
	return &HourlyActivity{Visitors: []string{}, Hours: map[string]map[string]*HourNodeActivity{}}
}

// StoryfragmentAnalytics contains analytics data for a specific story fragment.
type StoryfragmentAnalytics struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	EventCounts int    `json:"eventCounts"`
}

// ContentAnalyticsService handles analysis of content usage and engagement.
type ContentAnalyticsService struct {
	logger *logging.ChanneledLogger
}

// NewContentAnalyticsService creates a new instance of ContentAnalyticsService.
func NewContentAnalyticsService(logger *logging.ChanneledLogger) *ContentAnalyticsService {
	return &ContentAnalyticsService{
		logger: logger,
	}
}

// GetHourlyNodeActivity retrieves activity data for nodes grouped by hour. Each
// content's visitor set is built once per hour, from every step of that content.
func (s *ContentAnalyticsService) GetHourlyNodeActivity(tenantCtx *tenant.Context, epinetID string, startHour, endHour *int) (*HourlyActivity, error) {
	start := time.Now()
	var hourKeys []string
	if startHour != nil && endHour != nil {
		hourKeys = utilities.GetHourKeysForCustomRange(*startHour, *endHour)
	} else {
		hourKeys = s.getHourKeysForTimeRange(168)
	}

	activity := NewHourlyActivity()
	visitorIndex := make(map[string]int)
	indexOf := func(visitorID string) int {
		if i, ok := visitorIndex[visitorID]; ok {
			return i
		}
		i := len(activity.Visitors)
		visitorIndex[visitorID] = i
		activity.Visitors = append(activity.Visitors, visitorID)
		return i
	}

	bins, _ := tenantCtx.CacheManager.GetHourlyEpinetRange(tenantCtx.TenantID, epinetID, hourKeys)
	for _, hourKey := range hourKeys {
		bin, exists := bins[hourKey]
		if !exists {
			continue
		}

		events := make(map[string]map[string]int)
		visitorSets := make(map[string]map[int]struct{})

		for nodeID, stepData := range bin.Data.Steps {
			if len(stepData.Visitors) == 0 {
				continue
			}

			var contentID string
			var verb string

			if strings.HasPrefix(nodeID, "identifyAs_") || strings.HasPrefix(nodeID, "belief_") {
				parts := strings.SplitN(nodeID, "_", 3)
				if len(parts) == 3 {
					contentID = nodeID
					verb = parts[2]
				}
			} else if strings.HasPrefix(nodeID, "commitmentAction_") || strings.HasPrefix(nodeID, "conversionAction_") {
				parts := strings.Split(nodeID, "_")
				if len(parts) >= 4 {
					contentID = parts[len(parts)-1]
					verb = parts[len(parts)-2]
				}
			}

			if contentID == "" || verb == "" {
				continue
			}

			if events[contentID] == nil {
				events[contentID] = make(map[string]int)
				visitorSets[contentID] = make(map[int]struct{})
			}
			events[contentID][verb] += len(stepData.Visitors)
			for visitorID := range stepData.Visitors {
				visitorSets[contentID][indexOf(visitorID)] = struct{}{}
			}
		}

		if len(events) == 0 {
			continue
		}
		hourNodes := make(map[string]*HourNodeActivity, len(events))
		for contentID, verbCounts := range events {
			indexes := make([]int, 0, len(visitorSets[contentID]))
			for i := range visitorSets[contentID] {
				indexes = append(indexes, i)
			}
			sort.Ints(indexes)
			hourNodes[contentID] = &HourNodeActivity{Events: verbCounts, Visitors: indexes}
		}
		activity.Hours[hourKey] = hourNodes
	}

	s.logger.Analytics().Info("Successfully computed hourly node activity", "tenantId", tenantCtx.TenantID, "epinetId", epinetID, "hourCount", len(hourKeys), "activityHours", len(activity.Hours), "visitors", len(activity.Visitors), "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetHourlyNodeActivity", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	return activity, nil
}

// GetStoryfragmentAnalytics retrieves analytics for specific story fragments within a time range.
func (s *ContentAnalyticsService) GetStoryfragmentAnalytics(tenantCtx *tenant.Context, epinetIDs []string, startHour, endHour int) ([]StoryfragmentAnalytics, error) {
	start := time.Now()
	hourKeys := utilities.GetHourKeysForCustomRange(startHour, endHour)

	storyFragmentCounts := make(map[string]int)
	storyFragmentTitles := make(map[string]string)

	storyFragmentRepo := tenantCtx.StoryFragmentRepo()
	storyFragments, err := storyFragmentRepo.FindAll(tenantCtx.TenantID)
	if err != nil {
		return nil, err
	}
	for _, sf := range storyFragments {
		if sf != nil {
			storyFragmentTitles[sf.ID] = sf.Title
		}
	}

	for _, epinetID := range epinetIDs {
		bins, _ := tenantCtx.CacheManager.GetHourlyEpinetRange(tenantCtx.TenantID, epinetID, hourKeys)
		for _, bin := range bins {
			for stepID, stepData := range bin.Data.Steps {
				if s.isStoryFragmentStep(stepID) {
					contentID := s.extractContentIDFromNodeID(stepID)
					if contentID != "" && storyFragmentTitles[contentID] != "" {
						storyFragmentCounts[contentID] += len(stepData.Visitors)
					}
				}
			}
		}
	}

	var result []StoryfragmentAnalytics
	for sfID, count := range storyFragmentCounts {
		result = append(result, StoryfragmentAnalytics{
			ID:          sfID,
			Title:       storyFragmentTitles[sfID],
			EventCounts: count,
		})
	}

	for i := 0; i < len(result)-1; i++ {
		for j := i + 1; j < len(result); j++ {
			if result[i].EventCounts < result[j].EventCounts {
				result[i], result[j] = result[j], result[i]
			}
		}
	}

	s.logger.Analytics().Info("Successfully computed storyfragment analytics", "tenantId", tenantCtx.TenantID, "epinetCount", len(epinetIDs), "storyfragmentCount", len(result), "duration", time.Since(start))
	s.logger.Perf().Info("Performance for GetStoryfragmentAnalytics", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	return result, nil
}

func (s *ContentAnalyticsService) extractContentIDFromNodeID(nodeID string) string {
	parts := strings.Split(nodeID, "-")
	if len(parts) >= 1 {
		return parts[len(parts)-1]
	}
	return ""
}

func (s *ContentAnalyticsService) isStoryFragmentStep(stepID string) bool {
	return strings.Contains(stepID, "storyfragment")
}

func (s *ContentAnalyticsService) getHourKeysForTimeRange(hoursBack int) []string {
	hourKeys := make([]string, hoursBack)
	now := time.Now().UTC()

	for i := range hoursBack {
		hourTime := now.Add(-time.Duration(i) * time.Hour)
		hourKeys[i] = hourTime.Format("2006-01-02-15")
	}

	return hourKeys
}
