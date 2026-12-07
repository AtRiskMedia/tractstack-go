package services

import (
	"reflect"
	"sort"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/analytics"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
)

// Node ids parse by structure: the verb of a belief keeps its underscores, and the
// synthetic nodes are not stored nodes.
func TestParseNodeID(t *testing.T) {
	for _, tc := range []struct {
		id    string
		want  analyticsNode
		verb  string
		value string
		label string
	}{
		{"commitmentAction_StoryFragment_PAGEVIEWED_01ABC", analyticsNode{Gate: "commitmentAction", ObjectType: "StoryFragment", Verb: "PAGEVIEWED", ContentID: "01ABC"}, "PAGEVIEWED", "", ""},
		{"conversionAction_Pane_CLICKED_pane_with_underscores", analyticsNode{Gate: "conversionAction", ObjectType: "Pane", Verb: "CLICKED", ContentID: "pane_with_underscores"}, "CLICKED", "", ""},
		{"belief_pricingClear_BELIEVES_YES", analyticsNode{Gate: "belief", BeliefSlug: "pricingClear", Value: "BELIEVES_YES"}, "BELIEVES_YES", "BELIEVES_YES", "BELIEVES YES"},
		{"belief_rate_NEITHER_AGREES_NOR_DISAGREES", analyticsNode{Gate: "belief", BeliefSlug: "rate", Value: "NEITHER_AGREES_NOR_DISAGREES"}, "NEITHER_AGREES_NOR_DISAGREES", "NEITHER_AGREES_NOR_DISAGREES", "NEITHER AGREES NOR DISAGREES"},
		{"identifyAs_buyerType_Very-Likely", analyticsNode{Gate: "identifyAs", BeliefSlug: "buyerType", Value: "Very-Likely"}, "IDENTIFY_AS", "Very Likely", "Very Likely"},
	} {
		got, ok := parseNodeID(tc.id)
		if !ok || got != tc.want {
			t.Errorf("%s: %+v, %v; want %+v", tc.id, got, ok, tc.want)
			continue
		}
		if got.activityVerb() != tc.verb {
			t.Errorf("%s: activity verb %q; want %q", tc.id, got.activityVerb(), tc.verb)
		}
		if !got.isAction() && (got.filterValue() != tc.value || got.filterLabel() != tc.label) {
			t.Errorf("%s: filter value %q label %q; want %q and %q", tc.id, got.filterValue(), got.filterLabel(), tc.value, tc.label)
		}
	}
	for _, id := range []string{previouslyEnteredNodeID, anonymousTrafficNodeID, "", "belief_onlyslug", "commitmentAction_StoryFragment_PAGEVIEWED", "unknown_a_b_c"} {
		if node, ok := parseNodeID(id); ok {
			t.Errorf("%q parsed as %+v; want not a stored node", id, node)
		}
	}
	// stepNodeID and parseNodeID agree.
	step := types.EpinetStep{GateType: "identifyAs", BeliefSlug: "buyerType"}
	if node, ok := parseNodeID(stepNodeID(step, "buyerType", "Very Likely")); !ok || node.filterValue() != "Very Likely" {
		t.Errorf("round trip of an identifyAs value with a space: %+v, %v", node, ok)
	}
}

// Every matched event counts: several nodes of one step for one visitor, a later
// step with no earlier step in the hour, and a visitor in a node only once.
func TestBuildStepsKeepsSameStepNodes(t *testing.T) {
	ws := &WarmingService{}
	epinet := types.EpinetConfig{ID: "ep1", Steps: []types.EpinetStep{
		{GateType: "commitmentAction", Values: []string{"ENTERED"}, ObjectType: "StoryFragment"},
		{GateType: "commitmentAction", Values: []string{"PAGEVIEWED"}, ObjectType: "StoryFragment"},
		{GateType: "commitmentAction", Values: []string{"READ"}, ObjectType: "Pane"},
	}}
	contentMap := map[string]types.FullContentMapItem{
		"home": {ID: "home", Title: "Home"}, "pricing": {ID: "pricing", Title: "Pricing"},
		"contact": {ID: "contact", Title: "Contact"}, "pane": {ID: "pane", Title: "Pane"},
	}
	event := func(visitor, verb, objectType, objectID string) analytics.ActionEvent {
		return analytics.ActionEvent{ObjectID: objectID, ObjectType: objectType, Verb: verb, FingerprintID: visitor}
	}
	steps := ws.buildStepsFromEvents(epinet, []analytics.ActionEvent{
		// A returning visitor: no ENTERED this hour, two pages, the first one twice.
		event("returning", "PAGEVIEWED", "StoryFragment", "pricing"),
		event("returning", "PAGEVIEWED", "StoryFragment", "contact"),
		event("returning", "PAGEVIEWED", "StoryFragment", "pricing"),
		// A visitor with only a pane read this hour.
		event("reader", "READ", "Pane", "pane"),
		// A new visitor.
		event("new", "ENTERED", "StoryFragment", "home"),
		event("new", "PAGEVIEWED", "StoryFragment", "home"),
		// Content that no longer exists is left out.
		event("new", "PAGEVIEWED", "StoryFragment", "deleted"),
	}, nil, contentMap, make(visitorInterner))

	got := map[string][]string{}
	for nodeID, step := range steps {
		for visitor := range step.Visitors {
			got[nodeID] = append(got[nodeID], visitor)
		}
		sort.Strings(got[nodeID])
	}
	want := map[string][]string{
		"commitmentAction_StoryFragment_ENTERED_home":       {"new"},
		"commitmentAction_StoryFragment_PAGEVIEWED_home":    {"new"},
		"commitmentAction_StoryFragment_PAGEVIEWED_pricing": {"returning"},
		"commitmentAction_StoryFragment_PAGEVIEWED_contact": {"returning"},
		"commitmentAction_Pane_READ_pane":                   {"reader"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("nodes %v; want %v", got, want)
	}
	if step := steps["commitmentAction_Pane_READ_pane"]; step.StepIndex != 3 || step.Name != "READ - Pane" {
		t.Errorf("pane node %+v; want step 3 named READ - Pane", step)
	}
}
