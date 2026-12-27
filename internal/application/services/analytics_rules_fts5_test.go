//go:build fts5

package services

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/adapters"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

const pageViewNodeA = "commitmentAction_StoryFragment_PAGEVIEWED_A"

// The warm's epinets carry each belief step's slug, so a step matches its own belief.
func TestGetEpinetsCopiesBeliefSlug(t *testing.T) {
	f := newAnalyticsFixture(t, time.Date(2026, 1, 7, 13, 30, 0, 0, time.UTC))
	f.exec(`INSERT INTO epinets (id, title, options_payload) VALUES ('E2', 'E2', ?)`, fixtureEpinetE2)

	epinets, err := f.warming.getEpinets(f.tenantCtx)
	if err != nil || len(epinets) != 1 || len(epinets[0].Steps) != 3 {
		t.Fatalf("epinets %+v, %v", epinets, err)
	}
	if got := []string{epinets[0].Steps[0].BeliefSlug, epinets[0].Steps[1].BeliefSlug, epinets[0].Steps[2].BeliefSlug}; !reflect.DeepEqual(got, []string{"", "pricingClear", "wantsDemo"}) {
		t.Errorf("belief slugs %q; want none, pricingClear, wantsDemo", got)
	}
}

// The belief read asks for a step's verbs on its own belief: an answer with the same
// verb on a belief no step names is not read.
func TestBeliefEventsFilteredByBelief(t *testing.T) {
	f := newAnalyticsFixture(t, time.Date(2026, 1, 7, 13, 30, 0, 0, time.UTC))
	at := time.Date(2026, 1, 7, 12, 15, 0, 0, time.UTC)
	f.exec(`INSERT INTO beliefs (id, title, slug, scale) VALUES ('b1', 'Pricing', 'pricingClear', 'yn'), ('b9', 'Other', 'otherBelief', 'yn')`)
	f.visitor("V1", nil)
	f.belief("V1", "b1", "BELIEVES_YES", nil, at)
	f.belief("V1", "b9", "BELIEVES_YES", nil, at)

	analysis := f.warming.analyzeEpinets([]types.EpinetConfig{{ID: "E", Steps: []types.EpinetStep{
		{GateType: "belief", BeliefSlug: "pricingClear", Values: []string{"BELIEVES_YES"}},
	}}})
	events, err := f.warming.getBeliefEventsForRange(t.Context(), f.tenantCtx, at.Add(-time.Hour), at.Add(time.Hour), analysis)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].BeliefSlug != "pricingClear" {
		t.Errorf("belief events %+v; want only the pricingClear answer", events)
	}
}

// An identifyAs value with a space keeps its stored form in the filter choices, and
// sending that value back selects its visitors.
func TestAvailableFiltersKeepOriginalValues(t *testing.T) {
	f := newAnalyticsFixture(t, time.Date(2026, 1, 7, 13, 30, 0, 0, time.UTC))
	at := time.Date(2026, 1, 7, 12, 15, 0, 0, time.UTC)
	f.exec(`INSERT INTO epinets (id, title, options_payload) VALUES ('E3', 'E3', ?)`,
		`{"steps":[{"title":"Viewed","gateType":"commitmentAction","objectType":"StoryFragment","values":["PAGEVIEWED"]},{"title":"Who","gateType":"identifyAs","beliefSlug":"buyerType","values":["Very Likely","Unsure"]},{"title":"Content","gateType":"commitmentAction","objectType":"Pane","values":["READ"]}]}`)
	f.exec(`INSERT INTO beliefs (id, title, slug, scale, custom_values) VALUES ('b3', 'Buyer', 'buyerType', 'custom', 'Very Likely,Unsure')`)
	for _, id := range []string{"V1", "V2", "V3"} {
		f.visitor(id, nil)
		f.action(id, "PAGEVIEWED", "StoryFragment", "A", at)
		f.action(id, "READ", "Pane", "P1", at)
	}
	f.belief("V1", "b3", "IDENTIFY_AS", "Very Likely", at)
	f.belief("V2", "b3", "IDENTIFY_AS", "Unsure", at)
	f.warm()

	_, _, available := f.sankey("E3", SankeyFilters{VisitorType: "all"})
	want := []AvailableFilter{{BeliefSlug: "buyerType", Values: []FilterValue{
		{Value: "Anonymous Traffic", Label: "Anonymous Traffic"},
		{Value: "Unsure", Label: "Unsure"},
		{Value: "Very Likely", Label: "Very Likely"},
	}}}
	if !reflect.DeepEqual(available, want) {
		t.Fatalf("filters %+v; want %+v", available, want)
	}

	links, _, _ := f.sankey("E3", SankeyFilters{VisitorType: "all", AppliedFilters: []AppliedFilter{{BeliefSlug: "buyerType", Value: "Very Likely"}}})
	wantLinks := []string{"Buyer - Very Likely -> READ - P1 = 1", "PAGEVIEWED - A -> Buyer - Very Likely = 1"}
	if !reflect.DeepEqual(links, wantLinks) {
		t.Errorf("filtered by Very Likely:\n got  %v\n want %v", links, wantLinks)
	}
	// One visitor selected: the synthetic node of another visitor does not leak in.
	links, _, _ = f.sankey("E3", SankeyFilters{VisitorType: "all", SelectedUserID: "V2"})
	wantLinks = []string{"Buyer - Unsure -> READ - P1 = 1", "PAGEVIEWED - A -> Buyer - Unsure = 1"}
	if !reflect.DeepEqual(links, wantLinks) {
		t.Errorf("visitor V2:\n got  %v\n want %v", links, wantLinks)
	}
}

// In weekly batches every event lands in the bin of its own hour: one in the last
// minutes of the hour a batch boundary falls in, one stamped exactly on a batch
// boundary, and one stamped exactly on an hour inside a batch. The warm does not
// start on the hour, as it never does.
func TestWarmBatchBoundaries(t *testing.T) {
	f := newAnalyticsFixture(t, time.Date(2026, 1, 7, 13, 37, 0, 0, time.UTC))
	f.warming.eventCountThreshold = 0
	currentHour := time.Date(2026, 1, 7, 13, 0, 0, 0, time.UTC)
	f.exec(`INSERT INTO epinets (id, title, options_payload) VALUES ('E1', 'E1', ?)`, fixtureEpinetE1)

	events := map[string]time.Time{
		"late-in-boundary-hour": currentHour.Add(-168*time.Hour + 50*time.Minute),
		"on-batch-boundary":     currentHour.Add(-167 * time.Hour),
		"on-the-hour":           currentHour.Add(-2 * time.Hour),
		"second-batch":          currentHour.Add(-300*time.Hour + 5*time.Minute),
	}
	for id, at := range events {
		f.visitor(id, nil)
		f.action(id, "PAGEVIEWED", "StoryFragment", "A", at)
	}
	f.warm()

	for id, at := range events {
		hour := at.Truncate(time.Hour)
		if got := f.nodeVisitors("E1", hour, pageViewNodeA); !reflect.DeepEqual(got, []string{id}) {
			t.Errorf("%s (%s): bin of %s holds %v; want the visitor", id, at.Format(time.DateTime), utilities.FormatHourKey(hour), got)
		}
	}
	// Each visitor is in exactly one bin of the whole range.
	binsHolding := map[string]int{}
	for offset := 0; offset <= utilities.MaxAnalyticsHour; offset++ {
		for _, id := range f.nodeVisitors("E1", currentHour.Add(-time.Duration(offset)*time.Hour), pageViewNodeA) {
			binsHolding[id]++
		}
	}
	for id := range events {
		if binsHolding[id] != 1 {
			t.Errorf("%s is in %d bins; want 1", id, binsHolding[id])
		}
	}
	// The whole range was written: 674 hours, the oldest and the current included.
	for _, offset := range []int{0, utilities.MaxAnalyticsHour} {
		hourKey := utilities.FormatHourKey(currentHour.Add(-time.Duration(offset) * time.Hour))
		if _, ok := f.tenantCtx.CacheManager.GetHourlyEpinetBin(fixtureTenant, "E1", hourKey); !ok {
			t.Errorf("no bin for hour offset %d (%s)", offset, hourKey)
		}
	}
}

// The recent-hours refresh reads from the oldest hour it was given, whatever their
// order, and includes an event stamped exactly on that hour.
func TestWarmRecentHoursUsesOldestKey(t *testing.T) {
	f := newAnalyticsFixture(t, time.Date(2026, 1, 7, 13, 37, 0, 0, time.UTC))
	currentHour := time.Date(2026, 1, 7, 13, 0, 0, 0, time.UTC)
	f.exec(`INSERT INTO epinets (id, title, options_payload) VALUES ('E1', 'E1', ?)`, fixtureEpinetE1)
	f.visitor("on-the-hour", nil)
	f.action("on-the-hour", "PAGEVIEWED", "StoryFragment", "A", currentHour.Add(-2*time.Hour))
	f.visitor("now", nil)
	f.action("now", "PAGEVIEWED", "StoryFragment", "A", currentHour.Add(10*time.Minute))

	newestFirst := []string{utilities.FormatHourKey(currentHour), utilities.FormatHourKey(currentHour.Add(-2 * time.Hour))}
	if err := f.warming.WarmRecentHours(f.tenantCtx, adapters.NewWriteOnlyAnalyticsCacheAdapter(f.tenantCtx.CacheManager), newestFirst); err != nil {
		t.Fatal(err)
	}
	if got := f.nodeVisitors("E1", currentHour.Add(-2*time.Hour), pageViewNodeA); !reflect.DeepEqual(got, []string{"on-the-hour"}) {
		t.Errorf("oldest hour holds %v; want the event stamped on the hour", got)
	}
	if got := f.nodeVisitors("E1", currentHour, pageViewNodeA); !reflect.DeepEqual(got, []string{"now"}) {
		t.Errorf("current hour holds %v; want its visitor", got)
	}
	if _, ok := f.tenantCtx.CacheManager.GetHourlyEpinetBin(fixtureTenant, "E1", utilities.FormatHourKey(currentHour.Add(-time.Hour))); ok {
		t.Error("an hour that was not asked for was written")
	}
}

// A warm that cannot read the epinets fails (so the back-off starts) instead of
// ending as if the tenant had none; a tenant with no epinets warms nothing, with no
// error.
func TestWarmFailsWhenEpinetsUnreadable(t *testing.T) {
	f := newAnalyticsFixture(t, time.Date(2026, 1, 7, 13, 30, 0, 0, time.UTC))
	cache := adapters.NewWriteOnlyAnalyticsCacheAdapter(f.tenantCtx.CacheManager)
	if err := f.warming.WarmHourlyEpinetData(f.tenantCtx, cache, 168); err != nil {
		t.Fatalf("no epinets: %v; want no error", err)
	}

	f.exec(`DROP TABLE epinets`)
	if err := f.warming.WarmHourlyEpinetData(f.tenantCtx, cache, 168); err == nil {
		t.Error("full warm with an unreadable epinets table returned no error")
	}
	if err := f.warming.WarmRecentHours(f.tenantCtx, cache, []string{"2026-01-07-13"}); err == nil {
		t.Error("recent-hours refresh with an unreadable epinets table returned no error")
	}
}

// A warm that cannot read its events fails instead of caching the hours as empty.
func TestWarmFailsWhenEventsUnreadable(t *testing.T) {
	for _, table := range []string{"actions", "heldbeliefs"} {
		f := newAnalyticsFixture(t, time.Date(2026, 1, 7, 13, 30, 0, 0, time.UTC))
		f.exec(`INSERT INTO epinets (id, title, options_payload) VALUES ('E2', 'E2', ?)`, fixtureEpinetE2)
		f.exec(`DROP TABLE ` + table)
		if err := f.warming.WarmHourlyEpinetData(f.tenantCtx, adapters.NewWriteOnlyAnalyticsCacheAdapter(f.tenantCtx.CacheManager), 168); err == nil {
			t.Errorf("warm without the %s table returned no error", table)
		}
		if _, ok := f.tenantCtx.CacheManager.GetHourlyEpinetBin(fixtureTenant, "E2", "2026-01-07-13"); ok {
			t.Errorf("warm without the %s table wrote a bin", table)
		}
	}
}

// Updating or deleting an epinet removes its analytics bins and leaves the others'.
func TestEpinetUpdateClearsBins(t *testing.T) {
	f := newPlan30Fixture(t)
	hourKey := "2026-01-07-12"
	has := func(epinetID string) bool {
		_, ok := f.tenantCtx.CacheManager.GetHourlyEpinetBin(fixtureTenant, epinetID, hourKey)
		return ok
	}
	if !has("E1") || !has("E2") {
		t.Fatal("the fixture's bins are missing")
	}

	svc := NewEpinetService(f.tenantCtx.Logger)
	if err := svc.Update(f.tenantCtx, &content.EpinetNode{ID: "E1", Title: "E1 edited", NodeType: "Epinet", Steps: []*content.EpinetStep{{
		Title: "Viewed", GateType: "commitmentAction", ObjectType: new("StoryFragment"), Values: []string{"PAGEVIEWED"},
	}}}); err != nil {
		t.Fatal(err)
	}
	if has("E1") {
		t.Error("E1's bins survived its update")
	}
	if !has("E2") {
		t.Error("E2's bins were removed by E1's update")
	}
	if err := svc.Delete(f.tenantCtx, "E2"); err != nil {
		t.Fatal(err)
	}
	if has("E2") {
		t.Error("E2's bins survived its delete")
	}
}

// Known status is read from the database once and then served from memory until the
// current-hour TTL has passed: a lead made meanwhile shows after it, not before.
func TestKnownVisitorsCachedForCurrentHourTTL(t *testing.T) {
	f := newPlan30Fixture(t)
	read := func() int {
		t.Helper()
		return f.dashboard(24, 0).DailyKnown
	}
	if got := read(); got != 1 {
		t.Fatalf("known %d; want 1 (V4)", got)
	}

	f.exec(`INSERT INTO leads (id, first_name, email, password_hash, contact_persona) VALUES ('L1', 'New', 'new@example.com', 'h', 'major')`)
	f.exec(`UPDATE fingerprints SET lead_id = 'L1' WHERE id = 'V1'`)
	f.now = f.now.Add(config.CurrentHourTTL - time.Second)
	if got := read(); got != 1 {
		t.Errorf("within the TTL: known %d; want the cached 1", got)
	}
	f.now = f.now.Add(2 * time.Second)
	dashboard := f.dashboard(24, 0)
	if dashboard.DailyKnown != 2 || dashboard.DailyAnonymous != 2 || dashboard.Stats.Daily != 4 {
		t.Errorf("after the TTL: known %d, anonymous %d of %d; want 2 and 2 of 4", dashboard.DailyKnown, dashboard.DailyAnonymous, dashboard.Stats.Daily)
	}

	// An unreadable fingerprints table is an error, not "nobody is known".
	f.now = f.now.Add(config.CurrentHourTTL + time.Second)
	f.exec(`ALTER TABLE fingerprints RENAME TO fingerprints_gone`)
	svc := NewDashboardAnalyticsService(f.tenantCtx.Logger)
	svc.now = f.clock
	if _, err := svc.ComputeDashboard(f.tenantCtx, 24, 0); err == nil {
		t.Error("dashboard with an unreadable fingerprints table returned no error")
	}
}

// Hot content lists every viewed page, not the ten busiest.
func TestHotContentListsEveryPage(t *testing.T) {
	f := newAnalyticsFixture(t, time.Date(2026, 1, 7, 13, 30, 0, 0, time.UTC))
	at := time.Date(2026, 1, 7, 12, 15, 0, 0, time.UTC)
	f.exec(`INSERT INTO epinets (id, title, options_payload) VALUES ('E1', 'E1', ?)`, fixtureEpinetE1)
	var pages []types.FullContentMapItem
	for i := range 12 {
		pages = append(pages, types.FullContentMapItem{ID: fmt.Sprintf("page%02d", i), Title: "Page", Type: "StoryFragment"})
	}
	f.tenantCtx.CacheManager.SetFullContentMap(fixtureTenant, pages, f.tenantCtx.CacheManager.ContentVersion(fixtureTenant))
	f.visitor("V1", nil)
	f.visitor("V2", nil)
	for _, page := range pages {
		f.action("V1", "PAGEVIEWED", "StoryFragment", page.ID, at)
	}
	f.action("V2", "PAGEVIEWED", "StoryFragment", "page11", at)
	f.warm()

	hot := f.dashboard(24, 0).HotContent
	if len(hot) != 12 {
		t.Fatalf("%d hot pages; want all 12", len(hot))
	}
	if hot[0] != (HotItem{ID: "page11", Visitors: 2}) || hot[1] != (HotItem{ID: "page00", Visitors: 1}) || hot[11] != (HotItem{ID: "page10", Visitors: 1}) {
		t.Errorf("hot content order %+v; want most visitors first, then by id", hot)
	}
	// The requested range is honoured: nothing in the hours before the views.
	if early := f.dashboard(24, 3).HotContent; len(early) != 0 {
		t.Errorf("hot content of hours 24 to 3 back: %+v; want none", early)
	}
}
