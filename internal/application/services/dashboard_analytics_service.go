package services

import (
	"sort"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
)

// TimeRangeStats contains aggregated statistics for a specific time range.
type TimeRangeStats struct {
	Daily   int `json:"daily"`
	Weekly  int `json:"weekly"`
	Monthly int `json:"monthly"`
}

// LineDataPoint represents a single point in a line chart.
type LineDataPoint struct {
	X string `json:"x"`
	Y int    `json:"y"`
}

// LineDataSeries represents a series of data points for a line chart.
type LineDataSeries struct {
	ID   string          `json:"id"`
	Data []LineDataPoint `json:"data"`
}

// HotItem is one page of the hot content: Visitors is the number of distinct
// visitors who viewed the page in the range, across every epinet.
type HotItem struct {
	ID       string `json:"id"`
	Visitors int    `json:"visitors"`
}

// DashboardAnalytics contains the complete data set for the dashboard view.
type DashboardAnalytics struct {
	Stats            TimeRangeStats   `json:"stats"`
	Line             []LineDataSeries `json:"line"`
	HotContent       []HotItem        `json:"hotContent"`
	DailyKnown       int              `json:"dailyKnown"`
	DailyAnonymous   int              `json:"dailyAnonymous"`
	WeeklyKnown      int              `json:"weeklyKnown"`
	WeeklyAnonymous  int              `json:"weeklyAnonymous"`
	MonthlyKnown     int              `json:"monthlyKnown"`
	MonthlyAnonymous int              `json:"monthlyAnonymous"`
}

// EpinetConfig contains the configuration settings for an Epinet's dashboard display.
type EpinetConfig struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// DashboardAnalyticsService provides methods to aggregate and calculate data for the admin dashboard.
type DashboardAnalyticsService struct {
	logger *logging.ChanneledLogger
	// now replaces time.Now in tests; nil means time.Now.
	now func() time.Time
}

// NewDashboardAnalyticsService creates a new instance of DashboardAnalyticsService.
func NewDashboardAnalyticsService(logger *logging.ChanneledLogger) *DashboardAnalyticsService {
	return &DashboardAnalyticsService{
		logger: logger,
	}
}

// ComputeDashboard calculates all metrics required for the dashboard display. Every
// number is a count of distinct visitors, de-duplicated across epinets: the visitor
// totals of the last 24, 168 and 672 hours with their known and anonymous parts, and,
// for the requested range, the visitors per verb per hour and per viewed page. One
// clock reading and one read of each epinet's bins serve them all. Only the visitors of
// the slices are counted.
func (s *DashboardAnalyticsService) ComputeDashboard(tenantCtx *tenant.Context, startHour, endHour int, only ...Slice) (*DashboardAnalytics, error) {
	start := time.Now()
	epinets, err := s.getEpinets(tenantCtx)
	if err != nil {
		return nil, err
	}
	if len(epinets) == 0 {
		return s.createEmptyDashboardAnalytics(), nil
	}

	now := timeNow(s.now)
	known, err := knownVisitors(tenantCtx, now)
	if err != nil {
		return nil, err
	}

	allHourKeys := utilities.GetHourKeysForCustomRangeAt(now, utilities.MaxAnalyticsHour, 0)
	bins := make([]map[string]*types.HourlyEpinetBin, 0, len(epinets))
	for _, epinet := range epinets {
		epinetBins, _ := tenantCtx.CacheManager.GetHourlyEpinetRange(tenantCtx.TenantID, epinet.ID, allHourKeys)
		bins = append(bins, sliceBins(epinetBins, only))
	}

	hourKeys := utilities.GetHourKeysForCustomRangeAt(now, startHour, endHour)
	dailyTotal, dailyKnown := countVisitorsIn(bins, utilities.GetHourKeysForCustomRangeAt(now, 24, 0), known)
	weeklyTotal, weeklyKnown := countVisitorsIn(bins, utilities.GetHourKeysForCustomRangeAt(now, 168, 0), known)
	monthlyTotal, monthlyKnown := countVisitorsIn(bins, utilities.GetHourKeysForCustomRangeAt(now, 672, 0), known)

	s.logger.Analytics().Info("Successfully computed dashboard analytics", "tenantId", tenantCtx.TenantID, "startHour", startHour, "endHour", endHour, "epinetCount", len(epinets), "duration", time.Since(start))
	s.logger.Perf().Info("Performance for ComputeDashboard", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	return &DashboardAnalytics{
		Stats:            TimeRangeStats{Daily: dailyTotal, Weekly: weeklyTotal, Monthly: monthlyTotal},
		Line:             computeLineData(bins, hourKeys),
		HotContent:       computeHotContent(bins, hourKeys),
		DailyKnown:       dailyKnown,
		DailyAnonymous:   dailyTotal - dailyKnown,
		WeeklyKnown:      weeklyKnown,
		WeeklyAnonymous:  weeklyTotal - weeklyKnown,
		MonthlyKnown:     monthlyKnown,
		MonthlyAnonymous: monthlyTotal - monthlyKnown,
	}, nil
}

func (s *DashboardAnalyticsService) getEpinets(tenantCtx *tenant.Context) ([]EpinetConfig, error) {
	epinetRepo := tenantCtx.EpinetRepo()
	epinets, err := epinetRepo.FindAll(tenantCtx.TenantID)
	if err != nil {
		return nil, err
	}

	configs := make([]EpinetConfig, 0, len(epinets))
	for _, epinet := range epinets {
		if epinet != nil {
			configs = append(configs, EpinetConfig{
				ID:    epinet.ID,
				Title: epinet.Title,
			})
		}
	}
	return configs, nil
}

// countVisitorsIn counts the distinct visitors of the hours across every epinet, and
// how many of them are known. Anonymous is the rest, so the two always add up.
func countVisitorsIn(bins []map[string]*types.HourlyEpinetBin, hourKeys []string, known map[string]struct{}) (total, knownCount int) {
	visitors := make(map[string]struct{})
	for _, epinetBins := range bins {
		for _, hourKey := range hourKeys {
			bin, exists := epinetBins[hourKey]
			if !exists {
				continue
			}
			for _, stepData := range bin.Data.Steps {
				for visitorID := range stepData.Visitors {
					visitors[visitorID] = struct{}{}
				}
			}
		}
	}
	for visitorID := range visitors {
		if _, isKnown := known[visitorID]; isKnown {
			knownCount++
		}
	}
	return len(visitors), knownCount
}

// computeLineData gives, per verb, the distinct visitors of each hour who did it,
// across every epinet and every content item. The series are sorted by verb.
func computeLineData(bins []map[string]*types.HourlyEpinetBin, hourKeys []string) []LineDataSeries {
	visitorsByVerbAndHour := make(map[string]map[string]map[string]struct{})
	for _, epinetBins := range bins {
		for _, hourKey := range hourKeys {
			bin, exists := epinetBins[hourKey]
			if !exists {
				continue
			}
			for nodeID, stepData := range bin.Data.Steps {
				node, ok := parseNodeID(nodeID)
				if !ok {
					continue
				}
				verb := node.activityVerb()
				if visitorsByVerbAndHour[verb] == nil {
					visitorsByVerbAndHour[verb] = make(map[string]map[string]struct{})
				}
				if visitorsByVerbAndHour[verb][hourKey] == nil {
					visitorsByVerbAndHour[verb][hourKey] = make(map[string]struct{})
				}
				for visitorID := range stepData.Visitors {
					visitorsByVerbAndHour[verb][hourKey][visitorID] = struct{}{}
				}
			}
		}
	}

	lineSeriesList := make([]LineDataSeries, 0, len(visitorsByVerbAndHour))
	for verb, byHour := range visitorsByVerbAndHour {
		lineData := make([]LineDataPoint, 0, len(hourKeys))
		for _, hourKey := range hourKeys {
			lineData = append(lineData, LineDataPoint{X: hourKey, Y: len(byHour[hourKey])})
		}
		lineSeriesList = append(lineSeriesList, LineDataSeries{ID: verb, Data: lineData})
	}
	sort.Slice(lineSeriesList, func(i, j int) bool { return lineSeriesList[i].ID < lineSeriesList[j].ID })
	return lineSeriesList
}

// computeHotContent gives every page with at least one visitor in the range: the
// distinct visitors who viewed it (StoryFragment PAGEVIEWED), across every epinet.
// ENTERED is not counted: it would only name the same visitors again. Sorted by
// visitors, most first, then by id.
func computeHotContent(bins []map[string]*types.HourlyEpinetBin, hourKeys []string) []HotItem {
	visitorsByPage := make(map[string]map[string]struct{})
	for _, epinetBins := range bins {
		for _, hourKey := range hourKeys {
			bin, exists := epinetBins[hourKey]
			if !exists {
				continue
			}
			for nodeID, stepData := range bin.Data.Steps {
				node, ok := parseNodeID(nodeID)
				if !ok || !node.isAction() || node.ObjectType != "StoryFragment" || node.Verb != "PAGEVIEWED" {
					continue
				}
				if visitorsByPage[node.ContentID] == nil {
					visitorsByPage[node.ContentID] = make(map[string]struct{})
				}
				for visitorID := range stepData.Visitors {
					visitorsByPage[node.ContentID][visitorID] = struct{}{}
				}
			}
		}
	}

	hotContent := make([]HotItem, 0, len(visitorsByPage))
	for id, visitors := range visitorsByPage {
		hotContent = append(hotContent, HotItem{ID: id, Visitors: len(visitors)})
	}
	sort.Slice(hotContent, func(i, j int) bool {
		if hotContent[i].Visitors != hotContent[j].Visitors {
			return hotContent[i].Visitors > hotContent[j].Visitors
		}
		return hotContent[i].ID < hotContent[j].ID
	})
	return hotContent
}

func (s *DashboardAnalyticsService) createEmptyDashboardAnalytics() *DashboardAnalytics {
	return &DashboardAnalytics{
		Stats:      TimeRangeStats{Daily: 0, Weekly: 0, Monthly: 0},
		Line:       []LineDataSeries{},
		HotContent: []HotItem{},
	}
}
