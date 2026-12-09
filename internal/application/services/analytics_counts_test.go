package services

import (
	"fmt"
	"log/slog"
	"reflect"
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

// storeCountsTestBin stores one hour's bin: node id -> its visitors.
func storeCountsTestBin(cm *manager.Manager, hourKey string, steps map[string][]string) {
	data := &types.HourlyEpinetData{Steps: map[string]*types.HourlyEpinetStepData{}}
	for nodeID, visitors := range steps {
		sd := &types.HourlyEpinetStepData{Visitors: map[string]struct{}{}, Name: nodeID}
		for _, id := range visitors {
			sd.Visitors[id] = struct{}{}
		}
		data.Steps[nodeID] = sd
	}
	cm.SetHourlyEpinetBin(countsTestTenant, countsTestEpinet, hourKey, &types.HourlyEpinetBin{Data: data, ComputedAt: time.Now().UTC()})
}

// setCountsTestKnown puts the known set in the tenant's cache, as a fresh read.
func setCountsTestKnown(cm *manager.Manager, ids ...string) {
	known := map[string]struct{}{}
	for _, id := range ids {
		known[id] = struct{}{}
	}
	cm.SetKnownVisitors(countsTestTenant, known, time.Now())
}

// One pass over the range gives, per visitor, the hours in which the visitor did
// anything (not the nodes), with known status from the known set, for every visitor
// type, highest count first and then by id. The fixture has a visitor in two nodes of
// one hour, a bin with no steps and an hour with no bin.
func TestFilteredVisitorCountsSinglePass(t *testing.T) {
	tenantCtx := newCountsTestContext(t)
	hourKeys := utilities.GetHourKeysForCustomRange(5, 0)
	storeCountsTestBin(tenantCtx.CacheManager, hourKeys[0], map[string][]string{
		"commitmentAction_StoryFragment_PAGEVIEWED_a": {"v1", "v2", "v3"},
		"commitmentAction_StoryFragment_ENTERED_a":    {"v1"},
	})
	storeCountsTestBin(tenantCtx.CacheManager, hourKeys[1], map[string][]string{
		"commitmentAction_StoryFragment_PAGEVIEWED_b": {"v1", "v4"},
	})
	storeCountsTestBin(tenantCtx.CacheManager, hourKeys[2], map[string][]string{})
	// hourKeys[3] has no bin.
	storeCountsTestBin(tenantCtx.CacheManager, hourKeys[4], map[string][]string{
		"identifyAs_who_Customer": {"v3", "v5"},
		"belief_rate_AGREES":      {"v5", "v2"},
	})
	storeCountsTestBin(tenantCtx.CacheManager, hourKeys[5], map[string][]string{
		"commitmentAction_StoryFragment_PAGEVIEWED_a": {"v6"},
	})
	setCountsTestKnown(tenantCtx.CacheManager, "v1", "v3", "v6")

	svc := NewAnalyticsService(nil, tenantCtx.Logger)
	want := map[string][]UserCount{
		"all": {
			{ID: "v1", Count: 2, IsKnown: true}, {ID: "v2", Count: 2}, {ID: "v3", Count: 2, IsKnown: true},
			{ID: "v4", Count: 1}, {ID: "v5", Count: 1}, {ID: "v6", Count: 1, IsKnown: true},
		},
		"known": {
			{ID: "v1", Count: 2, IsKnown: true}, {ID: "v3", Count: 2, IsKnown: true}, {ID: "v6", Count: 1, IsKnown: true},
		},
		"anonymous": {{ID: "v2", Count: 2}, {ID: "v4", Count: 1}, {ID: "v5", Count: 1}},
	}
	for visitorType, wantCounts := range want {
		got, err := svc.GetFilteredVisitorCounts(tenantCtx, countsTestEpinet, visitorType, 5, 0)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, wantCounts) {
			t.Errorf("%s:\n got  %+v\n want %+v", visitorType, got, wantCounts)
		}
	}
}

// storeBenchmarkBins stores 673 hours with visitors spread over them, three nodes
// per hour.
func storeBenchmarkBins(cm *manager.Manager, visitors int) {
	hourKeys := utilities.GetHourKeysForCustomRange(672, 0)
	perHour := map[string]map[string][]string{}
	for i := range visitors {
		hourKey := hourKeys[i%len(hourKeys)]
		if perHour[hourKey] == nil {
			perHour[hourKey] = map[string][]string{}
		}
		node := fmt.Sprintf("commitmentAction_StoryFragment_PAGEVIEWED_%d", i%3)
		perHour[hourKey][node] = append(perHour[hourKey][node], fmt.Sprintf("visitor-%05d", i))
	}
	for _, hourKey := range hourKeys {
		storeCountsTestBin(cm, hourKey, perHour[hourKey])
	}
}

// 5,000 visitors over 673 hours, one pass per request.
func BenchmarkFilteredVisitorCounts(b *testing.B) {
	tenantCtx := newCountsTestContext(b)
	storeBenchmarkBins(tenantCtx.CacheManager, 5000)
	setCountsTestKnown(tenantCtx.CacheManager)
	svc := NewAnalyticsService(nil, tenantCtx.Logger)

	for b.Loop() {
		if _, err := svc.GetFilteredVisitorCounts(tenantCtx, countsTestEpinet, "all", 672, 0); err != nil {
			b.Fatal(err)
		}
	}
}
