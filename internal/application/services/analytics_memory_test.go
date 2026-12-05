package services

import (
	"reflect"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/analytics"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
)

// Each step holds every visitor once, in Visitors, with the known flag as the value,
// and a warm's bins share one string per visitor id.
func TestStepDataSingleVisitorMap(t *testing.T) {
	ws := &WarmingService{}
	epinet := types.EpinetConfig{ID: "ep1", Steps: []types.EpinetStep{
		{GateType: "commitmentAction", Values: []string{"PAGEVIEWED"}, ObjectType: "StoryFragment"},
	}}
	contentMap := map[string]types.FullContentMapItem{"sf1": {ID: "sf1", Title: "Page"}}
	known := map[string]bool{"lead-visitor": true}
	// Two scans of the same id give two separate strings, as rows from the database do.
	idA1 := strings.Clone("anon-visitor")
	idA2 := strings.Clone("anon-visitor")
	ids := make(visitorInterner)

	hour1 := ws.buildStepsFromEvents(epinet, []analytics.ActionEvent{
		{ObjectID: "sf1", ObjectType: "StoryFragment", Verb: "PAGEVIEWED", FingerprintID: idA1},
		{ObjectID: "sf1", ObjectType: "StoryFragment", Verb: "PAGEVIEWED", FingerprintID: "lead-visitor"},
	}, nil, contentMap, known, ids)
	hour2 := ws.buildStepsFromEvents(epinet, []analytics.ActionEvent{
		{ObjectID: "sf1", ObjectType: "StoryFragment", Verb: "PAGEVIEWED", FingerprintID: idA2},
	}, nil, contentMap, known, ids)

	node := "commitmentAction_StoryFragment_PAGEVIEWED_sf1"
	want := map[string]bool{"anon-visitor": false, "lead-visitor": true}
	if got := hour1[node].Visitors; !reflect.DeepEqual(got, want) {
		t.Errorf("hour 1 visitors %v; want %v", got, want)
	}

	var key1, key2 string
	for id := range hour1[node].Visitors {
		if id == "anon-visitor" {
			key1 = id
		}
	}
	for id := range hour2[node].Visitors {
		key2 = id
	}
	if unsafe.StringData(key1) != unsafe.StringData(key2) {
		t.Error("the two hours hold separate strings for the same visitor; want one shared string")
	}
}

// hourlyNodeActivity sends each visitor id once and per content the indexes of its
// unique visitors (over every step of the content in the hour) and the event counts.
func TestHourlyNodeActivityVisitorIndex(t *testing.T) {
	tenantCtx := newCountsTestContext(t)
	hourKeys := utilities.GetHourKeysForCustomRange(2, 0)
	store := func(hourKey string, steps map[string]map[string]bool) {
		data := &types.HourlyEpinetData{Steps: map[string]*types.HourlyEpinetStepData{}}
		for nodeID, visitors := range steps {
			data.Steps[nodeID] = &types.HourlyEpinetStepData{Visitors: visitors}
		}
		tenantCtx.CacheManager.SetHourlyEpinetBin(countsTestTenant, countsTestEpinet, hourKey, &types.HourlyEpinetBin{Data: data, ComputedAt: time.Now().UTC()})
	}
	store(hourKeys[0], map[string]map[string]bool{
		"commitmentAction_StoryFragment_PAGEVIEWED_sf1": {"a": false, "b": true},
		"commitmentAction_StoryFragment_ENTERED_sf1":    {"a": false},
		"commitmentAction_Pane_CLICKED_pane1":           {"c": false},
	})
	store(hourKeys[2], map[string]map[string]bool{
		"commitmentAction_StoryFragment_PAGEVIEWED_sf1": {"b": true},
	})

	start, end := 2, 0
	activity, err := NewContentAnalyticsService(tenantCtx.Logger).GetHourlyNodeActivity(tenantCtx, countsTestEpinet, &start, &end)
	if err != nil {
		t.Fatal(err)
	}

	if len(activity.Visitors) != 3 {
		t.Fatalf("visitors %v; want a, b and c once each", activity.Visitors)
	}
	idsOf := func(hourKey, contentID string) map[string]bool {
		got := map[string]bool{}
		for _, i := range activity.Hours[hourKey][contentID].Visitors {
			got[activity.Visitors[i]] = true
		}
		return got
	}
	if got := idsOf(hourKeys[0], "sf1"); !reflect.DeepEqual(got, map[string]bool{"a": true, "b": true}) {
		t.Errorf("hour 0 sf1 visitors %v; want a and b", got)
	}
	if got := activity.Hours[hourKeys[0]]["sf1"].Events; !reflect.DeepEqual(got, map[string]int{"PAGEVIEWED": 2, "ENTERED": 1}) {
		t.Errorf("hour 0 sf1 events %v", got)
	}
	if got := idsOf(hourKeys[0], "pane1"); !reflect.DeepEqual(got, map[string]bool{"c": true}) {
		t.Errorf("hour 0 pane1 visitors %v; want c", got)
	}
	if got := idsOf(hourKeys[2], "sf1"); !reflect.DeepEqual(got, map[string]bool{"b": true}) {
		t.Errorf("hour 2 sf1 visitors %v; want b", got)
	}
	if _, ok := activity.Hours[hourKeys[1]]; ok {
		t.Error("an hour with no bin has an entry")
	}
}
