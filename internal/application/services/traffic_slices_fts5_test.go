//go:build fts5

package services

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// A site's traffic for one morning: Ann is new, came by a link and says she is a
// Developer; Bo is new and says nothing; Cy is returning, a known lead, and said Marketer
// last month; Di is returning, said Developer, then Marketer; Ed took his answer back.
func newSliceFixture(t *testing.T) *analyticsFixture {
	t.Helper()
	f := newAnalyticsFixture(t, time.Date(2026, 3, 7, 13, 30, 0, 0, time.UTC))
	now := time.Date(2026, 3, 7, 12, 0, 0, 0, time.UTC)
	before := now.AddDate(0, -1, -3)
	f.exec(`INSERT INTO epinets (id, title, options_payload) VALUES ('E', 'My Tract Stack', '{"promoted":true,"steps":[
		{"title":"Who they are","gateType":"identifyAs","beliefSlug":"Persona","values":["Developer","Marketer"]},
		{"title":"Entered Site","gateType":"commitmentAction","objectType":"StoryFragment","values":["ENTERED"]},
		{"title":"Experienced Site","gateType":"commitmentAction","objectType":"StoryFragment","values":["PAGEVIEWED"]}]}')`)
	f.exec(`INSERT INTO beliefs (id, title, slug, scale) VALUES ('b1', 'Who are you?', 'Persona', 'custom'), ('b2', 'Want a demo?', 'Demo', 'yn')`)
	f.exec(`INSERT INTO leads (id, first_name, email, password_hash, contact_persona) VALUES ('L', 'Cy', 'cy@example.org', 'x', 'major')`)
	f.exec(`INSERT INTO campaigns (id, name) VALUES ('c1', 'Talk')`)
	for _, id := range []string{"Ann", "Bo", "Di", "Ed"} {
		f.visitor(id, nil)
	}
	f.visitor("Cy", "L")
	f.exec(`INSERT INTO visits (id, fingerprint_id, campaign_id, created_at) VALUES ('va', 'Ann', 'c1', ?)`, now)
	for _, id := range []string{"Ann", "Bo"} {
		f.action(id, "ENTERED", "StoryFragment", "A", now)
	}
	f.action("Di", "ENTERED", "StoryFragment", "A", before)
	for i, id := range []string{"Ann", "Bo", "Cy", "Di", "Ed"} {
		f.action(id, "PAGEVIEWED", "StoryFragment", "A", now.Add(time.Duration(i)*time.Minute))
	}
	f.belief("Ann", "b1", "IDENTIFY_AS", "Developer", now)
	f.belief("Ann", "b2", "BELIEVES_YES", nil, now)
	f.belief("Cy", "b1", "IDENTIFY_AS", "Marketer", before)
	f.belief("Di", "b1", "IDENTIFY_AS", "Developer", now)
	f.belief("Di", "b1", "UNSET", nil, now)
	f.belief("Di", "b1", "IDENTIFY_AS", "Marketer", now)
	f.belief("Ed", "b1", "IDENTIFY_AS", "Developer", before)
	f.belief("Ed", "b1", "UNSET", nil, before)
	f.warm()
	return f
}

func (f *analyticsFixture) sliced(filters SankeyFilters) Slice {
	f.t.Helper()
	filters.StartHour, filters.EndHour = 24, 0
	svc := NewEpinetAnalyticsService(f.tenantCtx.Logger)
	svc.now = f.clock
	slice, err := svc.Slice(f.tenantCtx, filters)
	if err != nil {
		f.t.Fatal(err)
	}
	return slice
}

func TestSlices(t *testing.T) {
	f := newSliceFixture(t)
	says := func(slug, value string) []AppliedFilter { return []AppliedFilter{{BeliefSlug: slug, Value: value}} }
	for _, test := range []struct {
		why     string
		filters SankeyFilters
		want    string
	}{
		{"everyone", SankeyFilters{}, "Ann Bo Cy Di Ed"},
		{"new", SankeyFilters{Arrival: "new"}, "Ann Bo"},
		{"returning", SankeyFilters{Arrival: "returning"}, "Cy Di Ed"},
		{"known leads", SankeyFilters{VisitorType: "known"}, "Cy"},
		{"anonymous", SankeyFilters{VisitorType: "anonymous"}, "Ann Bo Di Ed"},
		{"by a link", SankeyFilters{CampaignID: "c1"}, "Ann"},
		{"by no link", SankeyFilters{CampaignID: "direct"}, "Bo Cy Di Ed"},
		{"an answer given last month", SankeyFilters{AppliedFilters: says("Persona", "Marketer")}, "Cy Di"},
		{"the last answer counts", SankeyFilters{AppliedFilters: says("Persona", "Developer")}, "Ann"},
		{"no answer, or taken back", SankeyFilters{AppliedFilters: says("Persona", "Anonymous Traffic")}, "Bo Ed"},
		{"a question that is no step", SankeyFilters{AppliedFilters: says("Demo", "BELIEVES_YES")}, "Ann"},
		{"a question nobody was asked", SankeyFilters{AppliedFilters: says("Gone", "Yes")}, ""},
		{"three at once", SankeyFilters{Arrival: "returning", VisitorType: "known", AppliedFilters: says("Persona", "Marketer")}, "Cy"},
		{"two answers at once", SankeyFilters{AppliedFilters: append(says("Persona", "Developer"), says("Demo", "BELIEVES_YES")...)}, "Ann"},
	} {
		slice := f.sliced(test.filters)
		var in []string
		for _, id := range []string{"Ann", "Bo", "Cy", "Di", "Ed"} {
			if slice == nil || slice(id) {
				in = append(in, id)
			}
		}
		if got := strings.Join(in, " "); got != test.want {
			t.Errorf("%s: %q, want %q", test.why, got, test.want)
		}

		// The chart, the cards, the table and the visitor list all count the same people.
		_, nodes, _ := f.sankey("E", test.filters)
		dashboard, err := func() (*DashboardAnalytics, error) {
			svc := NewDashboardAnalyticsService(f.tenantCtx.Logger)
			svc.now = f.clock
			return svc.ComputeDashboard(f.tenantCtx, 24, 0, slice)
		}()
		if err != nil {
			t.Fatal(err)
		}
		content := NewContentAnalyticsService(f.tenantCtx.Logger)
		content.now = f.clock
		activity, err := content.GetHourlyNodeActivity(f.tenantCtx, "E", 24, 0, slice)
		if err != nil {
			t.Fatal(err)
		}
		visitors := NewAnalyticsService(nil, f.tenantCtx.Logger)
		visitors.now = f.clock
		counts, err := visitors.GetFilteredVisitorCounts(f.tenantCtx, "E", "all", 24, 0, slice)
		if err != nil {
			t.Fatal(err)
		}
		pages := 0
		for _, item := range dashboard.HotContent {
			pages += item.Visitors
		}
		if n := len(in); nodes["PAGEVIEWED - A"] != n || dashboard.Stats.Daily != n || pages != n || len(activity.Visitors) != n || len(counts) != n {
			t.Errorf("%s: chart %d, card %d, pages %d, table %d, list %d; want %d everywhere",
				test.why, nodes["PAGEVIEWED - A"], dashboard.Stats.Daily, pages, len(activity.Visitors), len(counts), n)
		}
	}
	// Slicing changed nothing for the next request.
	if dashboard := f.dashboard(24, 0); dashboard.Stats.Daily != 5 {
		t.Errorf("after slicing everyone is %d", dashboard.Stats.Daily)
	}
}

func TestSliceGroupsAndSplits(t *testing.T) {
	f := newSliceFixture(t)
	svc := NewEpinetAnalyticsService(f.tenantCtx.Logger)
	svc.now = f.clock
	groups, err := svc.Groups(f.tenantCtx, "E", SankeyFilters{StartHour: 24, Arrival: "new"})
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, group := range groups {
		line := group.ID + "|" + group.Name + ":"
		for _, option := range group.Options {
			line += fmt.Sprintf(" %s(%s)=%d", option.Name, option.Value, option.Visitors)
		}
		lines = append(lines, line)
	}
	want := `arrival|: New(new)=2 Returning(returning)=3
known|: Known leads(known)=1 Anonymous(anonymous)=4
campaign|Came from: Talk(c1)=1 Direct or unknown(direct)=4
q:Demo|Want a demo?: Yes(BELIEVES_YES)=1 No answer(Anonymous Traffic)=4
q:Persona|Who are you?: Marketer(Marketer)=2 Developer(Developer)=1 No answer(Anonymous Traffic)=2`
	if got := strings.Join(lines, "\n"); got != want {
		t.Errorf("groups:\n%s\nwant:\n%s", got, want)
	}

	columns := func(split string) string {
		diagram, _, err := svc.ComputeEpinetSankey(f.tenantCtx, "E", SankeyFilters{StartHour: 24, SplitBy: split})
		if err != nil {
			t.Fatal(err)
		}
		var titles []string
		for _, step := range diagram.Steps {
			n := 0
			for _, node := range diagram.Nodes {
				if node.Step == step.Step {
					n += node.Visitors
				}
			}
			titles = append(titles, fmt.Sprintf("%d %s=%d", step.Step, step.Title, n))
		}
		return strings.Join(titles, ", ")
	}
	const rest = "2 Entered Site=5, 3 Experienced Site=5"
	for split, want := range map[string]string{
		"":          "1 Who they are=6, " + rest,
		"arrival":   "0 =5, 1 Who they are=6, " + rest,
		"campaign":  "0 Came from=5, 1 Who they are=6, " + rest,
		"q:Demo":    "0 Want a demo?=5, 1 Who they are=6, " + rest,
		"q:Persona": "0 Who are you?=5, " + rest, // in place of the epinet's own step
		"q:Gone":    "1 Who they are=6, " + rest,
		"nonsense":  "1 Who they are=6, " + rest,
	} {
		if got := columns(split); got != want {
			t.Errorf("split by %q: %s; want %s", split, got, want)
		}
	}
}

// Someone who browses and then makes a profile is a known lead, and so is someone who
// joined the list.
func TestKnownLeadsAreCounted(t *testing.T) {
	f := newSliceFixture(t)
	f.exec(`INSERT INTO leads (id, first_name, email, password_hash, contact_persona) VALUES ('L2', 'Bo', 'bo@example.org', 'x', 'major'), ('L3', 'Ed', 'ed@example.org', 'x', 'major')`)
	if err := linkLead(f.tenantCtx, "Bo", "L2"); err != nil {
		t.Fatal(err)
	}
	if err := linkLead(f.tenantCtx, "Cy", "L2"); err != nil { // Cy's row names another lead
		t.Fatal(err)
	}
	f.exec(`INSERT INTO lead_consents (id, lead_id, preference, source, visitor_id, created_at) VALUES ('1', 'L3', 'major', 'list', 'Ed', '2026-03-07 12:00:00')`)
	slice := f.sliced(SankeyFilters{VisitorType: "known"})
	for id, want := range map[string]bool{"Ann": false, "Bo": true, "Cy": true, "Di": false, "Ed": true} {
		if slice(id) != want {
			t.Errorf("%s known: %v, want %v", id, slice(id), want)
		}
	}
	var lead string
	if err := f.db.QueryRow(`SELECT lead_id FROM fingerprints WHERE id = 'Cy'`).Scan(&lead); err != nil || lead != "L" {
		t.Errorf("Cy's row now names %q", lead)
	}
}
