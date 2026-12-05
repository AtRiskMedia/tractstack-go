package services

import (
	"fmt"
	"log/slog"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
)

const countsTestTenant = "counts-tenant"
const countsTestEpinet = "epinet-1"

func newCountsTestContext(tb testing.TB) *tenant.Context {
	tb.Helper()
	logger, err := logging.NewChanneledLogger(&logging.LoggerConfig{
		OutputToFile:    false,
		OutputToConsole: false,
		DefaultLevel:    slog.LevelError,
		ChannelLevels:   make(map[logging.Channel]slog.Level),
		TimestampFormat: time.RFC3339,
	})
	if err != nil {
		tb.Fatal(err)
	}
	cm := manager.NewManager(logger)
	cm.InitializeTenant(countsTestTenant)
	return &tenant.Context{TenantID: countsTestTenant, CacheManager: cm, Logger: logger}
}

// countsTestStep is one step of a bin: its visitors and which of them are known.
type countsTestStep map[string]bool

func storeCountsTestBin(cm *manager.Manager, hourKey string, steps map[string]countsTestStep) {
	data := &types.HourlyEpinetData{Steps: map[string]*types.HourlyEpinetStepData{}}
	for nodeID, visitors := range steps {
		sd := &types.HourlyEpinetStepData{
			Visitors:          map[string]bool{},
			KnownVisitors:     map[string]bool{},
			AnonymousVisitors: map[string]bool{},
			Name:              nodeID,
		}
		for id, known := range visitors {
			sd.Visitors[id] = true
			if known {
				sd.KnownVisitors[id] = true
			} else {
				sd.AnonymousVisitors[id] = true
			}
		}
		data.Steps[nodeID] = sd
	}
	cm.SetHourlyEpinetBin(countsTestTenant, countsTestEpinet, hourKey, &types.HourlyEpinetBin{Data: data, ComputedAt: time.Now().UTC()})
}

// filteredVisitorCountsBefore is the algorithm GetFilteredVisitorCounts used before
// plan 11: a count pass over every hour, then, per visitor, a rescan of every hour
// until a step knows the visitor.
func filteredVisitorCountsBefore(tenantCtx *tenant.Context, epinetID, visitorType string, hourKeys []string) []UserCount {
	include := func(visitorID string, stepData *types.HourlyEpinetStepData) bool {
		isKnown := stepData.KnownVisitors[visitorID]
		switch visitorType {
		case "known":
			return isKnown
		case "anonymous":
			return !isKnown
		default:
			return true
		}
	}
	visitorEventCount := make(map[string]int)
	for _, hourKey := range hourKeys {
		bin, exists := tenantCtx.CacheManager.GetHourlyEpinetBin(tenantCtx.TenantID, epinetID, hourKey)
		if !exists {
			continue
		}
		for _, stepData := range bin.Data.Steps {
			for visitorID := range stepData.Visitors {
				if include(visitorID, stepData) {
					visitorEventCount[visitorID]++
				}
			}
		}
	}
	var userCounts []UserCount
	for id, count := range visitorEventCount {
		isKnown := false
		for _, hourKey := range hourKeys {
			if bin, exists := tenantCtx.CacheManager.GetHourlyEpinetBin(tenantCtx.TenantID, epinetID, hourKey); exists {
				for _, stepData := range bin.Data.Steps {
					if stepData.KnownVisitors[id] {
						isKnown = true
						break
					}
				}
				if isKnown {
					break
				}
			}
		}
		userCounts = append(userCounts, UserCount{ID: id, Count: count, IsKnown: isKnown})
	}
	sort.Slice(userCounts, func(i, j int) bool {
		if userCounts[i].Count != userCounts[j].Count {
			return userCounts[i].Count > userCounts[j].Count
		}
		return userCounts[i].ID < userCounts[j].ID
	})
	return userCounts
}

// The single pass (one range read, then countVisitors) gives the same counts, known
// flags and order as the old per-visitor rescan, for every visitor type. The fixture
// has a visitor known in one hour and anonymous in another, a visitor in two steps of
// one hour, a bin with no steps and an hour with no bin.
func TestFilteredVisitorCountsSinglePass(t *testing.T) {
	tenantCtx := newCountsTestContext(t)
	hourKeys := utilities.GetHourKeysForCustomRange(5, 0)
	storeCountsTestBin(tenantCtx.CacheManager, hourKeys[0], map[string]countsTestStep{
		"commitmentAction_StoryFragment_PAGEVIEWED_a": {"v1": false, "v2": false, "v3": true},
		"commitmentAction_StoryFragment_ENTERED_a":    {"v1": false},
	})
	storeCountsTestBin(tenantCtx.CacheManager, hourKeys[1], map[string]countsTestStep{
		"commitmentAction_StoryFragment_PAGEVIEWED_b": {"v1": true, "v4": false},
	})
	storeCountsTestBin(tenantCtx.CacheManager, hourKeys[2], map[string]countsTestStep{})
	// hourKeys[3] has no bin.
	storeCountsTestBin(tenantCtx.CacheManager, hourKeys[4], map[string]countsTestStep{
		"identifyAs_who_Customer": {"v3": true, "v5": false},
		"belief_rate_AGREES":      {"v5": false, "v2": false},
	})
	storeCountsTestBin(tenantCtx.CacheManager, hourKeys[5], map[string]countsTestStep{
		"commitmentAction_StoryFragment_PAGEVIEWED_a": {"v6": true},
	})

	svc := NewAnalyticsService(nil, tenantCtx.Logger)
	start, end := 5, 0
	for _, visitorType := range []string{"all", "known", "anonymous"} {
		got, err := svc.GetFilteredVisitorCounts(tenantCtx, countsTestEpinet, visitorType, &start, &end)
		if err != nil {
			t.Fatal(err)
		}
		want := filteredVisitorCountsBefore(tenantCtx, countsTestEpinet, visitorType, hourKeys)
		if len(want) == 0 {
			t.Fatalf("%s: the fixture gives no visitors", visitorType)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got  %+v\n want %+v", visitorType, got, want)
		}
	}

	// v1 is anonymous in the oldest hour and known in the next: known, as before.
	all, _ := svc.GetFilteredVisitorCounts(tenantCtx, countsTestEpinet, "all", &start, &end)
	for _, uc := range all {
		if uc.ID == "v1" && (!uc.IsKnown || uc.Count != 3) {
			t.Errorf("v1: %+v; want count 3, known", uc)
		}
	}
}

// storeBenchmarkBins stores 673 hours with visitors anonymous visitors spread over
// them, three steps per hour.
func storeBenchmarkBins(cm *manager.Manager, visitors int) []string {
	hourKeys := utilities.GetHourKeysForCustomRange(672, 0)
	perHour := map[string]map[string]countsTestStep{}
	for i := range visitors {
		hourKey := hourKeys[i%len(hourKeys)]
		if perHour[hourKey] == nil {
			perHour[hourKey] = map[string]countsTestStep{}
		}
		node := fmt.Sprintf("commitmentAction_StoryFragment_PAGEVIEWED_%d", i%3)
		if perHour[hourKey][node] == nil {
			perHour[hourKey][node] = countsTestStep{}
		}
		perHour[hourKey][node][fmt.Sprintf("visitor-%05d", i)] = false
	}
	for _, hourKey := range hourKeys {
		storeCountsTestBin(cm, hourKey, perHour[hourKey])
	}
	return hourKeys
}

// 5,000 anonymous visitors over 673 hours: the case where the old rescan never
// exits early (5,000 × 673 lookups per request).
func BenchmarkFilteredVisitorCounts(b *testing.B) {
	tenantCtx := newCountsTestContext(b)
	hourKeys := storeBenchmarkBins(tenantCtx.CacheManager, 5000)
	svc := NewAnalyticsService(nil, tenantCtx.Logger)
	start, end := 672, 0

	b.Run("single-pass", func(b *testing.B) {
		for b.Loop() {
			if _, err := svc.GetFilteredVisitorCounts(tenantCtx, countsTestEpinet, "all", &start, &end); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("per-visitor-rescan-before", func(b *testing.B) {
		for b.Loop() {
			filteredVisitorCountsBefore(tenantCtx, countsTestEpinet, "all", hourKeys)
		}
	})
}
