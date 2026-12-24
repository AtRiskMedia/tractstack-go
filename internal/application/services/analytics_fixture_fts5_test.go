//go:build fts5

package services

import (
	"database/sql"
	"encoding/csv"
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/adapters"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	_ "github.com/mattn/go-sqlite3"
)

const fixtureTenant = "fixture"

// The seeded journey (ENTERED, PAGEVIEWED, then pane verbs) and a belief journey.
const (
	fixtureEpinetE1 = `{"steps":[{"title":"Entered","gateType":"commitmentAction","objectType":"StoryFragment","values":["ENTERED"]},{"title":"Viewed","gateType":"commitmentAction","objectType":"StoryFragment","values":["PAGEVIEWED"]},{"title":"Content","gateType":"commitmentAction","objectType":"Pane","values":["READ","GLOSSED","CLICKED","WATCHED"]}]}`
	fixtureEpinetE2 = `{"steps":[{"title":"Viewed","gateType":"commitmentAction","objectType":"StoryFragment","values":["PAGEVIEWED"]},{"title":"Pricing","gateType":"belief","beliefSlug":"pricingClear","values":["BELIEVES_YES"]},{"title":"Demo","gateType":"belief","beliefSlug":"wantsDemo","values":["BELIEVES_YES"]}]}`
)

// analyticsFixture is a tenant on a SQLite file with the full schema, a content map,
// and a fixed clock shared by the warm and every analytics service.
type analyticsFixture struct {
	t         *testing.T
	db        *sql.DB
	tenantCtx *tenant.Context
	now       time.Time
	warming   *WarmingService
	rows      int
}

func newAnalyticsFixture(t *testing.T, now time.Time) *analyticsFixture {
	t.Helper()
	db, err := sql.Open("sqlite3", database.SQLiteDSN(filepath.Join(t.TempDir(), "analytics.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.NewTableCreator().CreateSchema(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	logger := testsupport.QuietLogger(t)
	cm := manager.NewManager(logger)
	cm.InitializeTenant(fixtureTenant)
	f := &analyticsFixture{
		t:  t,
		db: db,
		tenantCtx: &tenant.Context{
			TenantID:     fixtureTenant,
			Config:       &tenant.Config{TenantID: fixtureTenant},
			Database:     &tenant.Database{Conn: db, TenantID: fixtureTenant},
			CacheManager: cm,
			Logger:       logger,
		},
		now: now,
	}
	f.warming = NewWarmingService(logger, nil, nil, nil, nil, nil, nil, nil, nil, nil, NewContentMapService(logger))
	f.warming.clock = f.clock
	cm.SetFullContentMap(fixtureTenant, []types.FullContentMapItem{
		{ID: "A", Title: "A", Type: "StoryFragment"}, {ID: "B", Title: "B", Type: "StoryFragment"},
		{ID: "C", Title: "C", Type: "StoryFragment"}, {ID: "P1", Title: "P1", Type: "Pane"},
	}, types.ContentVersion{})
	return f
}

func (f *analyticsFixture) clock() time.Time { return f.now }

func (f *analyticsFixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(query, args...); err != nil {
		f.t.Fatalf("%s: %v", query, err)
	}
}

func (f *analyticsFixture) visitor(id string, leadID any) {
	f.t.Helper()
	f.exec(`INSERT INTO fingerprints (id, lead_id) VALUES (?, ?)`, id, leadID)
	f.exec(`INSERT INTO visits (id, fingerprint_id) VALUES (?, ?)`, "visit-"+id, id)
}

// action stores one action event at the given time, in the stored format.
func (f *analyticsFixture) action(visitorID, verb, objectType, objectID string, at time.Time) {
	f.t.Helper()
	f.rows++
	f.exec(`INSERT INTO actions (id, object_id, object_type, duration, visit_id, fingerprint_id, verb, created_at) VALUES (?, ?, ?, 0, ?, ?, ?, ?)`,
		fmt.Sprint("a", f.rows), objectID, objectType, "visit-"+visitorID, visitorID, verb, at.UTC().Format("2006-01-02 15:04:05"))
}

// belief stores one held belief with the given verb at the given time.
func (f *analyticsFixture) belief(visitorID, beliefID, verb string, object any, at time.Time) {
	f.t.Helper()
	f.rows++
	f.exec(`INSERT INTO heldbeliefs (id, belief_id, fingerprint_id, verb, object, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		fmt.Sprint("h", f.rows), beliefID, visitorID, verb, object, at.UTC().Format("2006-01-02 15:04:05"))
}

func (f *analyticsFixture) warm() {
	f.t.Helper()
	if err := f.warming.WarmHourlyEpinetData(f.tenantCtx, adapters.NewWriteOnlyAnalyticsCacheAdapter(f.tenantCtx.CacheManager), 168); err != nil {
		f.t.Fatal(err)
	}
}

// nodeVisitors returns the sorted visitors of a node in an hour's bin, nil when the
// bin or the node is not there.
func (f *analyticsFixture) nodeVisitors(epinetID string, hour time.Time, nodeID string) []string {
	bin, ok := f.tenantCtx.CacheManager.GetHourlyEpinetBin(fixtureTenant, epinetID, utilities.FormatHourKey(hour.UTC()))
	if !ok || bin.Data.Steps[nodeID] == nil {
		return nil
	}
	var ids []string
	for id := range bin.Data.Steps[nodeID].Visitors {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// The plan 30 fixture: now is 2026-01-07 13:30 UTC; hours 10, 11 and 12 hold the
// events and hour 13 (current) is empty. V1, V2 and V3 are anonymous, V4 is a lead.
func newPlan30Fixture(t *testing.T) *analyticsFixture {
	t.Helper()
	f := newAnalyticsFixture(t, time.Date(2026, 1, 7, 13, 30, 0, 0, time.UTC))
	at := func(hour, minute int) time.Time { return time.Date(2026, 1, 7, hour, minute, 0, 0, time.UTC) }

	f.exec(`INSERT INTO epinets (id, title, options_payload) VALUES ('E1', 'E1', ?), ('E2', 'E2', ?)`, fixtureEpinetE1, fixtureEpinetE2)
	f.exec(`INSERT INTO beliefs (id, title, slug, scale) VALUES ('b1', 'Pricing', 'pricingClear', 'yn'), ('b2', 'Demo', 'wantsDemo', 'yn')`)
	f.exec(`INSERT INTO leads (id, first_name, email, password_hash, contact_persona, created_at) VALUES ('L4', 'Lee', 'lee@example.com', 'h', 'major', ?)`, at(11, 30))
	f.exec(`INSERT INTO leads (id, first_name, email, password_hash, contact_persona, created_at) VALUES ('L0', ?, 'zero@example.com', 'h', 'major', '2025-11-01 00:00:00')`, `=HYPERLINK("x"), "y"`)
	for _, id := range []string{"V1", "V2", "V3"} {
		f.visitor(id, nil)
	}
	f.visitor("V4", "L4")
	f.exec(`INSERT INTO visits (id, fingerprint_id) VALUES ('visit-V4-second', 'V4')`)

	page := func(visitorID, verb, objectID string, hour, minute int) {
		f.action(visitorID, verb, "StoryFragment", objectID, at(hour, minute))
	}
	yes := func(visitorID, beliefID string, hour, minute int) {
		f.belief(visitorID, beliefID, "BELIEVES_YES", nil, at(hour, minute))
	}
	page("V2", "ENTERED", "A", 10, 10)
	page("V2", "PAGEVIEWED", "A", 10, 10)
	page("V2", "PAGEVIEWED", "B", 10, 20)
	yes("V2", "b1", 10, 25)
	page("V1", "ENTERED", "A", 10, 50)
	page("V1", "PAGEVIEWED", "A", 10, 50)
	page("V1", "PAGEVIEWED", "B", 11, 5)
	page("V1", "PAGEVIEWED", "C", 11, 10)
	f.action("V1", "READ", "Pane", "P1", at(11, 12))
	yes("V1", "b2", 11, 15)
	page("V4", "ENTERED", "A", 11, 20)
	page("V4", "PAGEVIEWED", "A", 11, 20)
	page("V4", "PAGEVIEWED", "A", 12, 10)
	yes("V4", "b1", 12, 15)
	yes("V4", "b2", 12, 16)
	page("V3", "PAGEVIEWED", "B", 12, 5)
	page("V3", "PAGEVIEWED", "C", 12, 6)
	page("V3", "PAGEVIEWED", "A", 12, 7)

	f.warm()
	return f
}

func (f *analyticsFixture) dashboard(startHour, endHour int) *DashboardAnalytics {
	f.t.Helper()
	svc := NewDashboardAnalyticsService(f.tenantCtx.Logger)
	svc.now = f.clock
	dashboard, err := svc.ComputeDashboard(f.tenantCtx, startHour, endHour)
	if err != nil {
		f.t.Fatal(err)
	}
	return dashboard
}

// sankey returns the journey's links as "source -> target = value" lines, sorted,
// its nodes' visitor counts by name, and the available filters.
func (f *analyticsFixture) sankey(epinetID string, filters SankeyFilters) ([]string, map[string]int, []AvailableFilter) {
	f.t.Helper()
	svc := NewEpinetAnalyticsService(f.tenantCtx.Logger)
	svc.now = f.clock
	filters.StartHour, filters.EndHour = 24, 0
	diagram, available, err := svc.ComputeEpinetSankey(f.tenantCtx, epinetID, filters)
	if err != nil {
		f.t.Fatal(err)
	}
	links := []string{}
	for _, link := range diagram.Links {
		links = append(links, fmt.Sprintf("%s -> %s = %d", diagram.Nodes[link.Source].Name, diagram.Nodes[link.Target].Name, link.Value))
	}
	sort.Strings(links)
	nodes := map[string]int{}
	for _, node := range diagram.Nodes {
		nodes[node.Name] = node.Visitors
	}
	return links, nodes, available
}

// Dashboard numbers for the fixture: every one is a count of distinct visitors.
func TestAnalyticsFixtureDashboard(t *testing.T) {
	f := newPlan30Fixture(t)
	dashboard := f.dashboard(24, 0)

	// Page C counts (V1 and V3 viewed it after another page in the same hour), the
	// entry page A is not counted twice, and no page is counted once per epinet.
	wantHot := []HotItem{{ID: "A", Visitors: 4}, {ID: "B", Visitors: 3}, {ID: "C", Visitors: 2}}
	if !reflect.DeepEqual(dashboard.HotContent, wantHot) {
		t.Errorf("hot content %+v; want %+v", dashboard.HotContent, wantHot)
	}
	if dashboard.Stats != (TimeRangeStats{Daily: 4, Weekly: 4, Monthly: 4}) {
		t.Errorf("stats %+v; want 4 / 4 / 4", dashboard.Stats)
	}
	if dashboard.DailyKnown != 1 || dashboard.DailyAnonymous != 3 || dashboard.WeeklyKnown != 1 || dashboard.WeeklyAnonymous != 3 || dashboard.MonthlyKnown != 1 || dashboard.MonthlyAnonymous != 3 {
		t.Errorf("known/anonymous %d/%d %d/%d %d/%d; want 1/3 each", dashboard.DailyKnown, dashboard.DailyAnonymous, dashboard.WeeklyKnown, dashboard.WeeklyAnonymous, dashboard.MonthlyKnown, dashboard.MonthlyAnonymous)
	}

	// Per verb, the visitors of hours 10, 11 and 12. The belief series is the whole
	// verb, and V4's two YES answers in hour 12 are one visitor.
	line := map[string][3]int{}
	for _, series := range dashboard.Line {
		var perHour [3]int
		for _, point := range series.Data {
			for i, hour := range []string{"2026-01-07-10", "2026-01-07-11", "2026-01-07-12"} {
				if point.X == hour {
					perHour[i] = point.Y
				}
			}
		}
		line[series.ID] = perHour
	}
	wantLine := map[string][3]int{
		"PAGEVIEWED":   {2, 2, 2},
		"ENTERED":      {2, 1, 0},
		"READ":         {0, 1, 0},
		"BELIEVES_YES": {1, 1, 1},
	}
	if !reflect.DeepEqual(line, wantLine) {
		t.Errorf("line %v; want %v", line, wantLine)
	}

	// Velocity: the visitors of the last full hour (12), V3 and V4.
	analytics := NewAnalyticsService(noSessionsBroadcaster{}, f.tenantCtx.Logger)
	analytics.now = f.clock
	pulse, err := analytics.GetPulseMetrics(f.tenantCtx)
	if err != nil {
		t.Fatal(err)
	}
	if pulse.Velocity == nil || *pulse.Velocity != 2 {
		t.Errorf("velocity %v; want 2", pulse.Velocity)
	}
}

// With no epinet, or no bin for the last full hour, the velocity is not known, not
// zero.
func TestVelocityUnknownWithoutBins(t *testing.T) {
	for _, withEpinet := range []bool{false, true} {
		f := newAnalyticsFixture(t, time.Date(2026, 1, 7, 13, 30, 0, 0, time.UTC))
		if withEpinet {
			f.exec(`INSERT INTO epinets (id, title, options_payload) VALUES ('E1', 'E1', ?)`, fixtureEpinetE1)
		}
		analytics := NewAnalyticsService(noSessionsBroadcaster{}, f.tenantCtx.Logger)
		analytics.now = f.clock
		pulse, err := analytics.GetPulseMetrics(f.tenantCtx)
		if err != nil {
			t.Fatal(err)
		}
		if pulse.Velocity != nil {
			t.Errorf("epinet %v, no bins: velocity %d; want none", withEpinet, *pulse.Velocity)
		}
	}
}

// The journeys of the fixture: links count the visitors at both ends, the filters
// select visitors by exact id, and known status comes from the leads as they are now.
func TestAnalyticsFixtureSankey(t *testing.T) {
	f := newPlan30Fixture(t)

	links, nodes, _ := f.sankey("E1", SankeyFilters{VisitorType: "all"})
	wantLinks := []string{
		"ENTERED - A -> PAGEVIEWED - A = 3",
		"ENTERED - A -> PAGEVIEWED - B = 2",
		"ENTERED - A -> PAGEVIEWED - C = 1",
		"PAGEVIEWED - A -> READ - P1 = 1",
		"PAGEVIEWED - B -> READ - P1 = 1",
		"PAGEVIEWED - C -> READ - P1 = 1",
		"Previously Entered -> PAGEVIEWED - A = 1",
		"Previously Entered -> PAGEVIEWED - B = 1",
		"Previously Entered -> PAGEVIEWED - C = 1",
	}
	if !reflect.DeepEqual(links, wantLinks) {
		t.Errorf("E1, all:\n got  %v\n want %v", links, wantLinks)
	}
	wantNodes := map[string]int{"ENTERED - A": 3, "Previously Entered": 1, "PAGEVIEWED - A": 4, "PAGEVIEWED - B": 3, "PAGEVIEWED - C": 2, "READ - P1": 1}
	if !reflect.DeepEqual(nodes, wantNodes) {
		t.Errorf("E1, all: node visitors %v; want %v", nodes, wantNodes)
	}

	// One visitor: only V1's journey; V3's Previously Entered link is gone.
	links, _, _ = f.sankey("E1", SankeyFilters{VisitorType: "all", SelectedUserID: "V1"})
	wantLinks = []string{
		"ENTERED - A -> PAGEVIEWED - A = 1",
		"ENTERED - A -> PAGEVIEWED - B = 1",
		"ENTERED - A -> PAGEVIEWED - C = 1",
		"PAGEVIEWED - A -> READ - P1 = 1",
		"PAGEVIEWED - B -> READ - P1 = 1",
		"PAGEVIEWED - C -> READ - P1 = 1",
	}
	if !reflect.DeepEqual(links, wantLinks) {
		t.Errorf("E1, V1:\n got  %v\n want %v", links, wantLinks)
	}

	// Known leads: V4, the only lead (it became one after its first events).
	links, _, _ = f.sankey("E1", SankeyFilters{VisitorType: "known"})
	if want := []string{"ENTERED - A -> PAGEVIEWED - A = 1"}; !reflect.DeepEqual(links, want) {
		t.Errorf("E1, known:\n got  %v\n want %v", links, want)
	}
	links, _, _ = f.sankey("E1", SankeyFilters{VisitorType: "anonymous"})
	for _, link := range links {
		if link == "ENTERED - A -> PAGEVIEWED - A = 3" {
			t.Errorf("E1, anonymous still counts the lead: %v", links)
		}
	}

	// Each belief step holds only its own belief's answers.
	links, _, available := f.sankey("E2", SankeyFilters{VisitorType: "all"})
	wantLinks = []string{
		"Anonymous Traffic -> Demo - BELIEVES_YES = 1",
		"PAGEVIEWED - A -> Anonymous Traffic = 1",
		"PAGEVIEWED - A -> Pricing - BELIEVES_YES = 2",
		"PAGEVIEWED - B -> Anonymous Traffic = 1",
		"PAGEVIEWED - B -> Pricing - BELIEVES_YES = 1",
		"PAGEVIEWED - C -> Anonymous Traffic = 1",
		"Pricing - BELIEVES_YES -> Demo - BELIEVES_YES = 1",
	}
	if !reflect.DeepEqual(links, wantLinks) {
		t.Errorf("E2, all:\n got  %v\n want %v", links, wantLinks)
	}
	wantAvailable := []AvailableFilter{
		{BeliefSlug: "pricingClear", Values: []FilterValue{{Value: "Anonymous Traffic", Label: "Anonymous Traffic"}, {Value: "BELIEVES_YES", Label: "BELIEVES YES"}}},
		{BeliefSlug: "wantsDemo", Values: []FilterValue{{Value: "BELIEVES_YES", Label: "BELIEVES YES"}}},
	}
	if !reflect.DeepEqual(available, wantAvailable) {
		t.Errorf("E2 filters %+v; want %+v", available, wantAvailable)
	}

	// A belief filter sends its value back unchanged and selects that node's visitors.
	links, _, available = f.sankey("E2", SankeyFilters{VisitorType: "all", AppliedFilters: []AppliedFilter{{BeliefSlug: "pricingClear", Value: "BELIEVES_YES"}}})
	wantLinks = []string{
		"PAGEVIEWED - A -> Pricing - BELIEVES_YES = 2",
		"PAGEVIEWED - B -> Pricing - BELIEVES_YES = 1",
		"Pricing - BELIEVES_YES -> Demo - BELIEVES_YES = 1",
	}
	if !reflect.DeepEqual(links, wantLinks) {
		t.Errorf("E2, pricingClear = BELIEVES_YES:\n got  %v\n want %v", links, wantLinks)
	}
	if !reflect.DeepEqual(available, wantAvailable) {
		t.Errorf("E2 filters while filtered %+v; want the unfiltered choices", available)
	}
	links, _, _ = f.sankey("E2", SankeyFilters{VisitorType: "all", AppliedFilters: []AppliedFilter{{BeliefSlug: "pricingClear", Value: "Anonymous Traffic"}}})
	wantLinks = []string{
		"Anonymous Traffic -> Demo - BELIEVES_YES = 1",
		"PAGEVIEWED - A -> Anonymous Traffic = 1",
		"PAGEVIEWED - B -> Anonymous Traffic = 1",
		"PAGEVIEWED - C -> Anonymous Traffic = 1",
	}
	if !reflect.DeepEqual(links, wantLinks) {
		t.Errorf("E2, pricingClear = Anonymous Traffic:\n got  %v\n want %v", links, wantLinks)
	}
	// A value nobody gave selects nobody, instead of being ignored.
	links, _, _ = f.sankey("E2", SankeyFilters{VisitorType: "all", AppliedFilters: []AppliedFilter{{BeliefSlug: "pricingClear", Value: "BELIEVES_NO"}}})
	if len(links) != 0 {
		t.Errorf("E2, a value with no visitors: %v; want no links", links)
	}
}

// The stored bins: a visitor's second page in an hour counts without an ENTERED in
// that hour, and a belief answer is stored for its own belief's step only.
func TestAnalyticsFixtureBins(t *testing.T) {
	f := newPlan30Fixture(t)
	hour := func(h int) time.Time { return time.Date(2026, 1, 7, h, 0, 0, 0, time.UTC) }

	if got := f.nodeVisitors("E1", hour(12), "commitmentAction_StoryFragment_PAGEVIEWED_C"); !reflect.DeepEqual(got, []string{"V3"}) {
		t.Errorf("E1 hour 12, page C: %v; want V3", got)
	}
	if got := f.nodeVisitors("E1", hour(11), "commitmentAction_StoryFragment_PAGEVIEWED_C"); !reflect.DeepEqual(got, []string{"V1"}) {
		t.Errorf("E1 hour 11, page C: %v; want V1", got)
	}
	if got := f.nodeVisitors("E2", hour(11), "belief_wantsDemo_BELIEVES_YES"); !reflect.DeepEqual(got, []string{"V1"}) {
		t.Errorf("E2 hour 11, wantsDemo: %v; want V1", got)
	}
	if got := f.nodeVisitors("E2", hour(11), "belief_pricingClear_BELIEVES_YES"); got != nil {
		t.Errorf("E2 hour 11, pricingClear: %v; want nobody (V1 answered wantsDemo)", got)
	}
	bin, _ := f.tenantCtx.CacheManager.GetHourlyEpinetBin(fixtureTenant, "E2", utilities.FormatHourKey(hour(11)))
	if step := bin.Data.Steps["belief_wantsDemo_BELIEVES_YES"]; step == nil || step.StepIndex != 3 {
		t.Errorf("wantsDemo node %+v; want step 3", step)
	}
}

// The user list counts the hours a visitor was active in, most first.
func TestAnalyticsFixtureUserCounts(t *testing.T) {
	f := newPlan30Fixture(t)
	analytics := NewAnalyticsService(noSessionsBroadcaster{}, f.tenantCtx.Logger)
	analytics.now = f.clock
	got, err := analytics.GetFilteredVisitorCounts(f.tenantCtx, "E1", "all", 24, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := []UserCount{{ID: "V1", Count: 2}, {ID: "V4", Count: 2, IsKnown: true}, {ID: "V2", Count: 1}, {ID: "V3", Count: 1}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("user counts %+v; want %+v", got, want)
	}
}

// noSessionsBroadcaster is a broadcaster with no open sessions.
type noSessionsBroadcaster struct{}

func (noSessionsBroadcaster) AddClientWithSession(string, string) chan string { return nil }
func (noSessionsBroadcaster) RemoveClientWithSession(chan string, string, string) {
}
func (noSessionsBroadcaster) GetSessionConnectionCount(string, string) int { return 0 }
func (noSessionsBroadcaster) BroadcastToSpecificSession(string, string, string, []string, *string, map[string]any) {
}
func (noSessionsBroadcaster) HasViewingSessions(string, string) bool { return false }
func (noSessionsBroadcaster) GetActiveSessionCount(string) int       { return 0 }

// The fixture's leads: the total, and an export with one row per lead (V4's lead has
// two visits) whose formula-like first name is written as text.
func TestAnalyticsFixtureLeads(t *testing.T) {
	f := newPlan30Fixture(t)
	svc := NewLeadAnalyticsService(f.tenantCtx.Logger)
	metrics, err := svc.ComputeLeadMetrics(f.tenantCtx)
	if err != nil || metrics.TotalLeads != 2 {
		t.Fatalf("lead metrics %+v, %v; want 2 leads", metrics, err)
	}

	data, err := svc.GenerateLeadsCSV(f.tenantCtx)
	if err != nil {
		t.Fatal(err)
	}
	records, err := csv.NewReader(strings.NewReader(string(data))).ReadAll()
	if err != nil {
		t.Fatalf("the CSV does not parse: %v\n%s", err, data)
	}
	if len(records) != 3 {
		t.Fatalf("%d records; want a header and 2 leads:\n%s", len(records), data)
	}
	if records[1][0] != "L4" || records[2][0] != "L0" {
		t.Errorf("lead order %s, %s; want L4 (newest) then L0", records[1][0], records[2][0])
	}
	if records[2][1] != `'=HYPERLINK("x"), "y"` {
		t.Errorf("L0's first name %q; want the formula as text", records[2][1])
	}
}

// Visitor aliases: stable per visitor and tenant, 16 hex characters, never the id,
// and an alias resolves back to its visitor among the range's visitors only.
func TestVisitorAliases(t *testing.T) {
	f := newPlan30Fixture(t)
	f.tenantCtx.Config.JWTSecret = "fixture-secret"
	analytics := NewAnalyticsService(noSessionsBroadcaster{}, f.tenantCtx.Logger)
	analytics.now = f.clock

	counts, err := analytics.GetFilteredVisitorCounts(f.tenantCtx, "E1", "all", 24, 0)
	if err != nil {
		t.Fatal(err)
	}
	aliased := AliasUserCounts(f.tenantCtx, counts)
	seen := map[string]bool{}
	for i, userCount := range aliased {
		if !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(userCount.ID) {
			t.Errorf("alias %q is not 16 hex characters", userCount.ID)
		}
		if seen[userCount.ID] {
			t.Errorf("alias %q names two visitors", userCount.ID)
		}
		seen[userCount.ID] = true
		if userCount.Count != counts[i].Count || userCount.IsKnown != counts[i].IsKnown {
			t.Errorf("alias %d changed the count or known flag: %+v from %+v", i, userCount, counts[i])
		}
		if got := analytics.ResolveVisitorAlias(f.tenantCtx, "E1", userCount.ID, 24, 0); got != counts[i].ID {
			t.Errorf("alias of %s resolves to %q", counts[i].ID, got)
		}
	}
	if counts[0].ID != "V1" {
		t.Fatalf("the unaliased list was changed in place: %+v", counts)
	}

	// A raw fingerprint id, an unknown alias, and an alias of a visitor outside the
	// range select nobody.
	for _, userID := range []string{"V1", "0000000000000000"} {
		if got := analytics.ResolveVisitorAlias(f.tenantCtx, "E1", userID, 24, 0); got != noSuchVisitor {
			t.Errorf("userId %q resolves to %q; want nobody", userID, got)
		}
	}
	v3 := visitorAlias(f.tenantCtx, "V3")
	if got := analytics.ResolveVisitorAlias(f.tenantCtx, "E1", v3, 24, 2); got != noSuchVisitor {
		t.Errorf("V3 was only active in the last two hours, but its alias resolves to %q in hours 24 to 2 back", got)
	}
	links, _, _ := f.sankey("E1", SankeyFilters{VisitorType: "all", SelectedUserID: noSuchVisitor})
	if len(links) != 0 {
		t.Errorf("a journey for nobody has links: %v", links)
	}

	// Another secret or tenant gives other aliases.
	first := visitorAlias(f.tenantCtx, "V1")
	f.tenantCtx.Config.JWTSecret = "another-secret"
	if visitorAlias(f.tenantCtx, "V1") == first {
		t.Error("the alias does not depend on the tenant's secret")
	}
	if security.VisitorAlias("tenant-a", "V1", "s") == security.VisitorAlias("tenant-b", "V1", "s") {
		t.Error("the alias does not depend on the tenant")
	}

	// The hourly activity keeps its indexes and names visitors by alias.
	content := NewContentAnalyticsService(f.tenantCtx.Logger)
	content.now = f.clock
	activity, err := content.GetHourlyNodeActivity(f.tenantCtx, "E1", 24, 0)
	if err != nil {
		t.Fatal(err)
	}
	raw := append([]string(nil), activity.Visitors...)
	AliasActivity(f.tenantCtx, activity)
	for i, alias := range activity.Visitors {
		if alias != visitorAlias(f.tenantCtx, raw[i]) || alias == raw[i] {
			t.Errorf("activity visitor %d: %q for %q", i, alias, raw[i])
		}
	}
}
