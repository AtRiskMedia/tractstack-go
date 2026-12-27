//go:build fts5

package services

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport/tenanttest"
)

// The path of a campaign's link: open on arrival, again after a restart, and never over
// what the visitor said or took back.
func TestCampaignLinkOpensAPath(t *testing.T) {
	db := testsupport.SchemaDB(t)
	for _, statement := range []string{
		`INSERT INTO beliefs (id, title, slug, scale, custom_values) VALUES ('b1', 'Why', 'WhyHere', 'custom', '["Lighting","Editing"]')`,
		`INSERT INTO campaigns (id, name) VALUES ('c1', 'Lighting'), ('c2', 'Editing')`,
		`INSERT INTO campaign_links (code, campaign_id, page_slug, belief_slug, answer) VALUES ('light', 'c1', 'hello', 'WhyHere', 'Lighting'), ('edit', 'c2', 'hello', 'WhyHere', 'Editing')`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	tenantCtx := tenanttest.Context(t, "campaigns", db)
	tenantCtx.Config.JWTSecret = "secret"
	registry := NewBeliefRegistryService(tenantCtx.Logger)
	broadcast := NewBeliefBroadcastService(tenantCtx.CacheManager, registry, nil)
	sessions := NewSessionService(broadcast, tenantCtx.Logger)
	events := NewEventProcessingService(broadcast, NewBeliefEvaluationService(), tenantCtx.Logger)

	visit := func(sessionID, token, code string) *SessionResult {
		t.Helper()
		result := sessions.ProcessVisitRequest(&VisitRequest{SessionID: &sessionID, FingerprintToken: token, Arrival: &Arrival{Code: code}}, "home", tenantCtx)
		if !result.Success {
			t.Fatalf("visit = %+v", result)
		}
		// The page view every browser sends first.
		if err := WriteVisitor(tenantCtx, sessionID); err != nil {
			t.Fatal(err)
		}
		return result
	}
	held := func(who *SessionResult) string {
		t.Helper()
		state, ok := tenantCtx.CacheManager.GetFingerprintState("campaigns", who.FingerprintID)
		if !ok {
			t.Fatal("no state")
		}
		return strings.Join(state.HeldBeliefs["WhyHere"], ",")
	}
	say := func(sessionID, verb, object string) {
		t.Helper()
		if changed, err := events.processBelief(tenantCtx, sessionID, beliefEvent("WhyHere", verb, object)); err != nil || !changed {
			t.Fatalf("%s %s: changed %v, %v", verb, object, changed, err)
		}
	}
	restart := func() { tenantCtx.CacheManager.InvalidateUserStateCache("campaigns") }

	first := visit("s1", "", "light")
	if got := held(first); got != "Lighting" {
		t.Fatalf("on arrival %q, want Lighting", got)
	}
	restart()
	if got := held(visit("s1", first.FingerprintToken, "")); got != "Lighting" {
		t.Fatalf("after a restart %q, want Lighting", got)
	}
	// Another link does not replace the path that is open.
	if got := held(visit("s1", "", "edit")); got != "Lighting" {
		t.Fatalf("by a second link %q, want Lighting", got)
	}
	say("s1", "UNSET", "WhyHere")
	restart()
	if got := held(visit("s1", first.FingerprintToken, "")); got != "" {
		t.Fatalf("taken back, then a restart: %q, want none", got)
	}

	// What someone said themselves stands, before and after a restart.
	other := visit("s2", "", "")
	say("s2", "IDENTIFY_AS", "Editing")
	if got := held(visit("s2", "", "light")); got != "Editing" {
		t.Fatalf("a link over an answer: %q, want Editing", got)
	}
	restart()
	if got := held(visit("s2", other.FingerprintToken, "")); got != "Editing" {
		t.Fatalf("after a restart %q, want Editing", got)
	}
}

// Knowing where someone came from never costs them the page.
func TestVisitSurvivesAFailedArrival(t *testing.T) {
	db := testsupport.SchemaDB(t)
	if _, err := db.Exec(`DROP TABLE campaign_links`); err != nil {
		t.Fatal(err)
	}
	tenantCtx := tenanttest.Context(t, "campaigns", db)
	sessions := NewSessionService(NewBeliefBroadcastService(tenantCtx.CacheManager, NewBeliefRegistryService(tenantCtx.Logger), nil), tenantCtx.Logger)
	sessionID := "s1"
	for range 2 { // a new session, then the same one
		if result := sessions.ProcessVisitRequest(&VisitRequest{SessionID: &sessionID, Arrival: &Arrival{Code: "light"}}, "home", tenantCtx); !result.Success {
			t.Fatalf("visit = %+v", result)
		}
	}
}

// The Referer header is anyone's to send, so the rows made from it are bounded.
func TestReferrerRowsAreBounded(t *testing.T) {
	db := testsupport.SchemaDB(t)
	tenantCtx := tenanttest.Context(t, "campaigns", db)
	for i := range maxReferrerCampaigns + 5 {
		by, err := campaignByReferrer(tenantCtx, fmt.Sprintf("site-%d.example", i))
		if err != nil || (by != nil) != (i < maxReferrerCampaigns) {
			t.Fatalf("site %d: %+v, %v", i, by, err)
		}
	}
	if by, err := campaignByReferrer(tenantCtx, "www.site-3.example"); err != nil || by == nil {
		t.Errorf("a site already known: %+v, %v", by, err)
	}
	if by, _ := campaignByReferrer(tenantCtx, "192.168.0.1"); by != nil {
		t.Error("a network address was recorded")
	}
}

func TestCampaignVisitorsQueryUsesIndex(t *testing.T) {
	db := testsupport.SchemaDB(t)
	plan := queryPlan(t, db, strings.Replace(campaignVisitorsQuery, "?", "'2026-01-01'", 1))
	if !strings.Contains(plan, "SEARCH v USING INDEX idx_visits_campaign_id") {
		t.Errorf("plan %q does not search idx_visits_campaign_id", plan)
	}
}

// The column in front of the journey, for a visitor who came by two campaigns, for more
// campaigns than fit, and with the other filters.
func TestCampaignColumn(t *testing.T) {
	f := newPlan30Fixture(t)
	came := func(campaignID, name string, at time.Time, visitors ...string) {
		f.exec(`INSERT OR IGNORE INTO campaigns (id, name) VALUES (?, ?)`, campaignID, name)
		for _, visitorID := range visitors {
			f.exec(`INSERT INTO visits (id, fingerprint_id, campaign_id, created_at) VALUES (?, ?, ?, ?)`, campaignID+visitorID, visitorID, campaignID, at)
		}
	}
	at := time.Date(2026, 1, 7, 10, 0, 0, 0, time.UTC)
	came("c1", "Lighting", at, "V1", "V2")
	came("c2", "Newsletter", at, "V2")
	came("c3", "Last spring", at.AddDate(0, -3, 0), "V3")

	_, nodes, _ := f.sankey("E1", SankeyFilters{VisitorType: "all", SplitBy: "campaign"})
	want := map[string]int{"Lighting": 2, "Newsletter": 1, "Direct or unknown": 2}
	for name, visitors := range want {
		if nodes[name] != visitors {
			t.Errorf("%s holds %d; want %d (%v)", name, nodes[name], visitors, nodes)
		}
	}
	if _, ok := nodes["Last spring"]; ok {
		t.Error("a visit from before the charts' range is shown")
	}

	before, plain, _ := f.sankey("E1", SankeyFilters{VisitorType: "all"})
	after, _, _ := f.sankey("E1", SankeyFilters{VisitorType: "all", SplitBy: "campaign"})
	var rest []string
	for _, link := range after {
		if from, _, _ := strings.Cut(link, " -> "); want[from] == 0 {
			rest = append(rest, link)
		}
	}
	if !reflect.DeepEqual(before, rest) {
		t.Errorf("the column changed the journey behind it:\n got  %v\n want %v", rest, before)
	}

	_, nodes, _ = f.sankey("E1", SankeyFilters{VisitorType: "known", SplitBy: "campaign", CampaignID: directArrival})
	if nodes["Direct or unknown"] != 0 || nodes["ENTERED - A"] != 1 {
		t.Errorf("known and direct: %v; want V4 alone, and no column with nothing to tell apart", nodes)
	}
	if _, nodes, _ = f.sankey("E1", SankeyFilters{VisitorType: "all", CampaignID: "c2"}); nodes["ENTERED - A"] != 1 || plain["ENTERED - A"] == 1 {
		t.Errorf("sliced by Newsletter: %v", nodes)
	}
	if _, nodes, _ = f.sankey("E1", SankeyFilters{VisitorType: "all", CampaignID: "gone"}); len(nodes) != 0 {
		t.Errorf("a campaign nobody came by shows %v", nodes)
	}

	visitors := &types.CampaignVisitors{Names: map[string]string{}, Visitors: map[string]map[string]struct{}{}}
	for i := range 20 {
		id := fmt.Sprintf("c%02d", i)
		visitors.Names[id], visitors.Visitors[id] = id, map[string]struct{}{fmt.Sprintf("V%d", i): {}}
	}
	everyone := make(visitorSet)
	for i := range 20 {
		everyone[fmt.Sprintf("V%d", i)] = struct{}{}
	}
	who := &identities{campaigns: visitors, answers: &types.HeldAnswers{}}
	column, _ := withSplit(&types.EpinetConfig{}, []*journeyNode{{id: "n", step: 1, visitors: everyone}}, who, "campaign")
	if len(column) != maxCampaignNodes+2 && len(column) != maxCampaignNodes+1 {
		t.Errorf("20 campaigns drew %d nodes", len(column)-1)
	}
	others := 0
	for _, node := range column {
		if node.name == "Others" {
			others = len(node.visitors)
		}
	}
	if others != 8 {
		t.Errorf("the rest share a node of %d visitors; want 8", others)
	}
}
