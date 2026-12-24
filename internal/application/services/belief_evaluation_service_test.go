package services

import (
	"reflect"
	"sort"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
)

type held = map[string][]string

// A pane is visible when the visitor holds every held rule that is not matched across,
// at least one of the rules matched across (when there are any), and no withheld rule.
func TestEvaluatePaneVisibility(t *testing.T) {
	yes, no := []string{"BELIEVES_YES"}, []string{"BELIEVES_NO"}
	for _, c := range []struct {
		name    string
		pane    types.PaneBeliefData
		visitor held
		want    string
	}{
		{"no rules, no beliefs", types.PaneBeliefData{}, nil, "visible"},
		{"no rules, some beliefs", types.PaneBeliefData{}, held{"tea": yes}, "visible"},

		{"held: visitor holds the value", types.PaneBeliefData{HeldBeliefs: held{"tea": yes}}, held{"tea": yes}, "visible"},
		{"held: visitor holds another value", types.PaneBeliefData{HeldBeliefs: held{"tea": yes}}, held{"tea": no}, "hidden"},
		{"held: visitor holds nothing", types.PaneBeliefData{HeldBeliefs: held{"tea": yes}}, nil, "hidden"},
		{"held: any of the rule's values will do", types.PaneBeliefData{HeldBeliefs: held{"tea": {"BELIEVES_YES", "BELIEVES_NO"}}}, held{"tea": no}, "visible"},
		{"held: the value is case sensitive", types.PaneBeliefData{HeldBeliefs: held{"tea": yes}}, held{"tea": {"believes_yes"}}, "hidden"},
		{"held *: any value of that belief", types.PaneBeliefData{HeldBeliefs: held{"tea": {"*"}}}, held{"tea": {"anything"}}, "visible"},
		{"held *: the belief must be held", types.PaneBeliefData{HeldBeliefs: held{"tea": {"*"}}}, held{"milk": yes}, "hidden"},
		{"held *: a belief held with no values does not count", types.PaneBeliefData{HeldBeliefs: held{"tea": {"*"}}}, held{"tea": {}}, "hidden"},
		{"held: a rule with no values is never met", types.PaneBeliefData{HeldBeliefs: held{"tea": {}}}, held{"tea": yes}, "hidden"},

		{"two held: both needed, both held", types.PaneBeliefData{HeldBeliefs: held{"tea": yes, "milk": yes}}, held{"tea": yes, "milk": yes}, "visible"},
		{"two held: both needed, one held", types.PaneBeliefData{HeldBeliefs: held{"tea": yes, "milk": yes}}, held{"tea": yes}, "hidden"},

		{"match across: one of two is enough", types.PaneBeliefData{HeldBeliefs: held{"tea": yes, "milk": yes}, MatchAcross: []string{"tea", "milk"}}, held{"milk": yes}, "visible"},
		{"match across: none held", types.PaneBeliefData{HeldBeliefs: held{"tea": yes, "milk": yes}, MatchAcross: []string{"tea", "milk"}}, held{"sugar": yes}, "hidden"},
		{"match across and a plain rule: both parts met", types.PaneBeliefData{HeldBeliefs: held{"tea": yes, "milk": yes, "sugar": yes}, MatchAcross: []string{"tea", "milk"}}, held{"tea": yes, "sugar": yes}, "visible"},
		{"match across and a plain rule: plain rule not met", types.PaneBeliefData{HeldBeliefs: held{"tea": yes, "milk": yes, "sugar": yes}, MatchAcross: []string{"tea", "milk"}}, held{"tea": yes}, "hidden"},
		{"match across and a plain rule: across part not met", types.PaneBeliefData{HeldBeliefs: held{"tea": yes, "milk": yes, "sugar": yes}, MatchAcross: []string{"tea", "milk"}}, held{"sugar": yes}, "hidden"},
		{"match across naming a belief with no held rule changes nothing", types.PaneBeliefData{HeldBeliefs: held{"tea": yes}, MatchAcross: []string{"milk"}}, held{"tea": yes}, "visible"},
		{"match across with no held rules at all", types.PaneBeliefData{MatchAcross: []string{"tea"}}, nil, "visible"},

		{"withheld: visitor holds the value", types.PaneBeliefData{WithheldBeliefs: held{"tea": yes}}, held{"tea": yes}, "hidden"},
		{"withheld: visitor holds another value", types.PaneBeliefData{WithheldBeliefs: held{"tea": yes}}, held{"tea": no}, "visible"},
		{"withheld: visitor holds nothing", types.PaneBeliefData{WithheldBeliefs: held{"tea": yes}}, nil, "visible"},
		{"withheld *: any value hides", types.PaneBeliefData{WithheldBeliefs: held{"tea": {"*"}}}, held{"tea": no}, "hidden"},
		{"two withheld: one held is enough to hide", types.PaneBeliefData{WithheldBeliefs: held{"tea": yes, "milk": yes}}, held{"milk": yes}, "hidden"},

		{"held and withheld: held met, withheld not", types.PaneBeliefData{HeldBeliefs: held{"tea": yes}, WithheldBeliefs: held{"milk": yes}}, held{"tea": yes}, "visible"},
		{"held and withheld: both met", types.PaneBeliefData{HeldBeliefs: held{"tea": yes}, WithheldBeliefs: held{"milk": yes}}, held{"tea": yes, "milk": yes}, "hidden"},
		{"held and withheld: neither met", types.PaneBeliefData{HeldBeliefs: held{"tea": yes}, WithheldBeliefs: held{"milk": yes}}, nil, "hidden"},
		{"linked beliefs take no part in visibility", types.PaneBeliefData{LinkedBeliefs: []string{"tea"}}, nil, "visible"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := NewBeliefEvaluationService().EvaluatePaneVisibility(c.pane, c.visitor); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// The effective filter is what the unset button undoes: the visitor's values for each
// held rule they meet and for every belief matched across that they hold, plus the
// pane's linked and matched-across lists under their two reserved keys.
func TestCalculateEffectiveFilter(t *testing.T) {
	yes, no := []string{"BELIEVES_YES"}, []string{"BELIEVES_NO"}
	for _, c := range []struct {
		name    string
		pane    types.PaneBeliefData
		visitor held
		want    map[string]any
	}{
		{"nothing", types.PaneBeliefData{}, held{"tea": yes}, map[string]any{}},
		{"a held rule the visitor meets carries the visitor's values", types.PaneBeliefData{HeldBeliefs: held{"tea": {"*"}}}, held{"tea": no}, map[string]any{"tea": no}},
		{"a held rule the visitor does not meet is left out", types.PaneBeliefData{HeldBeliefs: held{"tea": yes}}, held{"tea": no}, map[string]any{}},
		{"withheld rules are never in it", types.PaneBeliefData{WithheldBeliefs: held{"tea": yes}}, held{"tea": yes}, map[string]any{}},
		{"a belief matched across is in it whenever the visitor holds it, met or not",
			types.PaneBeliefData{HeldBeliefs: held{"tea": yes, "milk": yes}, MatchAcross: []string{"tea", "milk"}}, held{"tea": no, "milk": yes},
			map[string]any{"tea": no, "milk": yes, "MATCH-ACROSS": []string{"tea", "milk"}}},
		{"linked beliefs are listed under their key, held or not", types.PaneBeliefData{LinkedBeliefs: []string{"sugar"}}, nil, map[string]any{"LINKED-BELIEFS": []string{"sugar"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := NewBeliefEvaluationService().CalculateEffectiveFilter(c.pane, c.visitor); !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %#v, want %#v", got, c.want)
			}
		})
	}
}

func sortedCopy(values []string) []string {
	out := append([]string(nil), values...)
	sort.Strings(out)
	return out
}

// The beliefs to unset are the filter's own beliefs and then the linked ones, each once.
func TestExtractBeliefsToUnset(t *testing.T) {
	for _, c := range []struct {
		name   string
		filter map[string]any
		want   []string
	}{
		{"empty", map[string]any{}, nil},
		{"the reserved keys are not beliefs", map[string]any{"MATCH-ACROSS": []string{"tea"}}, nil},
		{"the filter's beliefs", map[string]any{"tea": []string{"x"}, "milk": []string{"y"}, "MATCH-ACROSS": []string{"tea"}}, []string{"milk", "tea"}},
		{"linked beliefs are added", map[string]any{"tea": []string{"x"}, "LINKED-BELIEFS": []string{"sugar"}}, []string{"sugar", "tea"}},
		{"a linked belief already listed is not listed twice", map[string]any{"tea": []string{"x"}, "LINKED-BELIEFS": []string{"tea", "sugar"}}, []string{"sugar", "tea"}},
		{"linked beliefs alone", map[string]any{"LINKED-BELIEFS": []string{"sugar"}}, []string{"sugar"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := sortedCopy(NewBeliefEvaluationService().ExtractBeliefsToUnset(c.filter))
			if len(got) == 0 && len(c.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

// A code hook pane is false when hidden, true when visible with nothing to unset, and
// the list of beliefs to unset otherwise.
func TestCalculateCodeHookVisibilityState(t *testing.T) {
	yes := []string{"BELIEVES_YES"}
	engine := NewBeliefEvaluationService()
	if got := engine.CalculateCodeHookVisibilityState(types.PaneBeliefData{HeldBeliefs: held{"tea": yes}}, nil); got != false {
		t.Errorf("hidden pane: %#v, want false", got)
	}
	if got := engine.CalculateCodeHookVisibilityState(types.PaneBeliefData{}, held{"tea": yes}); got != true {
		t.Errorf("visible pane with no rules: %#v, want true", got)
	}
	if got := engine.CalculateCodeHookVisibilityState(types.PaneBeliefData{WithheldBeliefs: held{"tea": yes}}, nil); got != true {
		t.Errorf("visible pane with only a withheld rule: %#v, want true", got)
	}
	got := engine.CalculateCodeHookVisibilityState(types.PaneBeliefData{HeldBeliefs: held{"tea": yes}, LinkedBeliefs: []string{"sugar"}}, held{"tea": yes})
	if list, ok := got.([]string); !ok || !reflect.DeepEqual(sortedCopy(list), []string{"sugar", "tea"}) {
		t.Errorf("visible pane with a met rule and a linked belief: %#v, want [sugar tea]", got)
	}
	// A visible pane whose only filter entry is the matched-across list has nothing to unset.
	if got := engine.CalculateCodeHookVisibilityState(types.PaneBeliefData{MatchAcross: []string{"tea"}}, nil); got != true {
		t.Errorf("only a matched-across list: %#v, want true", got)
	}
}
