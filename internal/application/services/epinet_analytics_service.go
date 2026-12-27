package services

import (
	"slices"
	"sort"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
)

// SankeyNode is one node of the journey. Visitors is the number of distinct visitors
// at the node, after the request's filters.
type SankeyNode struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Visitors int    `json:"visitors"`
	// Step is the column the node belongs to: 0 for a split's, then the epinet's from 1.
	Step int `json:"step"`
}

// SankeyLink is the flow between two nodes of adjacent steps: Value is the number of
// visitors who are at both.
type SankeyLink struct {
	Source int `json:"source"`
	Target int `json:"target"`
	Value  int `json:"value"`
}

// SankeyDiagram contains the complete nodes and links structure for flow visualization.
type SankeyDiagram struct {
	ID    string       `json:"id"`
	Title string       `json:"title"`
	Nodes []SankeyNode `json:"nodes"`
	Links []SankeyLink `json:"links"`
	// Steps name the diagram's columns: the split's, when there is one, then the epinet's.
	Steps []SankeyColumn `json:"steps"`
}

// SankeyColumn is the heading of one column of the diagram.
type SankeyColumn struct {
	Step  int    `json:"step"`
	Title string `json:"title"`
}

// FilterValue is one choice of a belief filter: Value is what the client sends back
// (the stored matched value), Label is what it shows.
type FilterValue struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// AvailableFilter lists the values of one belief step that have visitors in the range.
type AvailableFilter struct {
	BeliefSlug string        `json:"beliefSlug"`
	Values     []FilterValue `json:"values"`
}

// EpinetAnalyticsService handles complex flow analysis and visualization data for Epinets.
type EpinetAnalyticsService struct {
	logger *logging.ChanneledLogger
	// now replaces time.Now in tests; nil means time.Now.
	now func() time.Time
}

// NewEpinetAnalyticsService creates a new instance of EpinetAnalyticsService.
func NewEpinetAnalyticsService(logger *logging.ChanneledLogger) *EpinetAnalyticsService {
	return &EpinetAnalyticsService{
		logger: logger,
	}
}

type visitorSet map[string]struct{}

// journeyNode is a node of one step with its visitors.
type journeyNode struct {
	id       string
	name     string
	step     int
	visitors visitorSet
}

// ComputeEpinetSankey builds the journey of an epinet over the range. A visitor is at
// a node when they have a matched event for it anywhere in the range; a link between
// two nodes of adjacent steps counts the visitors who are at both, in any order. The
// visitor-type, single-visitor and belief filters select the visitors first; the two
// synthetic nodes are then worked out from the selected visitors.
func (s *EpinetAnalyticsService) ComputeEpinetSankey(tenantCtx *tenant.Context, epinetID string, filters SankeyFilters) (*SankeyDiagram, []AvailableFilter, error) {
	start := time.Now()
	now := timeNow(s.now)
	hourKeys := utilities.GetHourKeysForCustomRangeAt(now, filters.StartHour, filters.EndHour)

	epinetConfig, err := s.getEpinetConfig(tenantCtx, epinetID)
	if err != nil {
		s.logger.Analytics().Error("Failed to get epinet config", "epinetId", epinetID, "error", err)
		return nil, nil, err
	}
	empty := &SankeyDiagram{ID: epinetID, Title: "User Journey Flow", Nodes: []SankeyNode{}, Links: []SankeyLink{}}
	if epinetConfig == nil {
		return empty, []AvailableFilter{}, nil
	}

	// Every stored node of the range, with the union of its visitors over the hours.
	stored := make(map[string]*journeyNode)
	bins, _ := tenantCtx.CacheManager.GetHourlyEpinetRange(tenantCtx.TenantID, epinetID, hourKeys)
	for _, bin := range bins {
		for nodeID, stepData := range bin.Data.Steps {
			node := stored[nodeID]
			if node == nil {
				node = &journeyNode{id: nodeID, name: stepData.Name, step: stepData.StepIndex, visitors: make(visitorSet)}
				stored[nodeID] = node
			}
			for visitorID := range stepData.Visitors {
				node.visitors[visitorID] = struct{}{}
			}
		}
	}
	if len(stored) == 0 {
		return empty, []AvailableFilter{}, nil
	}
	who, err := readIdentities(tenantCtx, now, filters, false)
	if err != nil {
		return nil, nil, err
	}
	withHeldAnswers(epinetConfig, stored, who)
	allNodes := withSyntheticNodes(epinetConfig, stored)

	inSlice := who.slice(filters)
	include := func(visitorID string) bool {
		return (filters.SelectedUserID == "" || visitorID == filters.SelectedUserID) && inSlice(visitorID)
	}
	selected := make(map[string]*journeyNode)
	for nodeID, node := range stored {
		visitors := make(visitorSet)
		for visitorID := range node.visitors {
			if include(visitorID) {
				visitors[visitorID] = struct{}{}
			}
		}
		if len(visitors) > 0 {
			selected[nodeID] = &journeyNode{id: node.id, name: node.name, step: node.step, visitors: visitors}
		}
	}
	nodes := withSyntheticNodes(epinetConfig, selected)
	var splitTitle string
	if filters.SplitBy != "" {
		nodes, splitTitle = withSplit(epinetConfig, nodes, who, filters.SplitBy)
	}

	steps := stepsOf(nodes)
	diagram := &SankeyDiagram{ID: epinetID, Title: "User Journey Flow", Nodes: []SankeyNode{}, Links: []SankeyLink{}}
	for _, step := range steps {
		title := ""
		if step == splitColumn {
			title = splitTitle
		} else if step <= len(epinetConfig.Steps) { // an hour counted by steps since removed names more
			title = epinetConfig.Steps[step-1].Title
		}
		diagram.Steps = append(diagram.Steps, SankeyColumn{Step: step, Title: title})
	}
	nodeIndex := make(map[*journeyNode]int)
	indexOf := func(node *journeyNode) int {
		if i, ok := nodeIndex[node]; ok {
			return i
		}
		i := len(diagram.Nodes)
		nodeIndex[node] = i
		diagram.Nodes = append(diagram.Nodes, SankeyNode{ID: node.id, Name: node.name, Visitors: len(node.visitors), Step: node.step})
		return i
	}
	for i := 0; i+1 < len(steps); i++ {
		for _, source := range nodesOfStep(nodes, steps[i]) {
			for _, target := range nodesOfStep(nodes, steps[i+1]) {
				if both := countBoth(source.visitors, target.visitors); both > 0 {
					diagram.Links = append(diagram.Links, SankeyLink{Source: indexOf(source), Target: indexOf(target), Value: both})
				}
			}
		}
	}

	availableFilters := availableBeliefFilters(epinetConfig, allNodes)

	s.logger.Analytics().Info("Successfully computed epinet sankey", "tenantId", tenantCtx.TenantID, "epinetId", epinetID, "nodeCount", len(diagram.Nodes), "linkCount", len(diagram.Links), "duration", time.Since(start))

	return diagram, availableFilters, nil
}

// withSyntheticNodes returns the stored nodes plus the synthetic node of each
// ENTERED, belief or identifyAs step that has a later step with visitors: the
// visitors of the next step with visitors who are at no node of this one. For a step
// that accepts ENTERED they are "Previously Entered" (they entered before the range);
// for a belief or identifyAs step they are "Anonymous Traffic" (they gave no answer
// in the range). The step itself may have no stored node at all. The result is
// ordered by step, then node id.
func withSyntheticNodes(epinetConfig *types.EpinetConfig, stored map[string]*journeyNode) []*journeyNode {
	nodes := make([]*journeyNode, 0, len(stored)+2)
	at := make(map[int]visitorSet)
	add := func(node *journeyNode) {
		nodes = append(nodes, node)
		if at[node.step] == nil {
			at[node.step] = make(visitorSet)
		}
		for visitorID := range node.visitors {
			at[node.step][visitorID] = struct{}{}
		}
	}
	for _, node := range stored {
		add(node)
	}

	// From the last step back, so a step's missing visitors include those the step after it
	// is missing: someone who came before the range and gave no answer is at both nodes.
	for _, def := range slices.Backward(epinetConfig.Steps) {
		var id, name string
		switch {
		case def.GateType == "commitmentAction" && slices.Contains(def.Values, "ENTERED"):
			id, name = previouslyEnteredNodeID, "Previously Entered"
		case def.GateType == "identifyAs" || def.GateType == "belief":
			id, name = anonymousTrafficNodeID, anonymousTrafficValue
		default:
			continue
		}
		next := -1
		for step := range at {
			if step > def.StepIndex && (next == -1 || step < next) {
				next = step
			}
		}
		if next == -1 {
			continue
		}
		missing := make(visitorSet)
		for visitorID := range at[next] {
			if _, ok := at[def.StepIndex][visitorID]; !ok {
				missing[visitorID] = struct{}{}
			}
		}
		if len(missing) > 0 {
			add(&journeyNode{id: id, name: name, step: def.StepIndex, visitors: missing})
		}
	}
	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].step != nodes[j].step {
			return nodes[i].step < nodes[j].step
		}
		return nodes[i].id < nodes[j].id
	})
	return nodes
}

// stepsOf returns the step indexes that have a node, ascending.
func stepsOf(nodes []*journeyNode) []int {
	seen := make(map[int]bool)
	var steps []int
	for _, node := range nodes {
		if !seen[node.step] {
			seen[node.step] = true
			steps = append(steps, node.step)
		}
	}
	sort.Ints(steps)
	return steps
}

func nodesOfStep(nodes []*journeyNode, step int) []*journeyNode {
	var ofStep []*journeyNode
	for _, node := range nodes {
		if node.step == step {
			ofStep = append(ofStep, node)
		}
	}
	return ofStep
}

// countBoth returns how many visitors are in both sets.
func countBoth(a, b visitorSet) int {
	if len(b) < len(a) {
		a, b = b, a
	}
	n := 0
	for visitorID := range a {
		if _, ok := b[visitorID]; ok {
			n++
		}
	}
	return n
}

// availableBeliefFilters lists, per belief or identifyAs step that names a belief,
// the values that have visitors in the range, taken from the stored node ids with no
// rewriting, plus Anonymous Traffic when the step has that node. Values are sorted.
func availableBeliefFilters(epinetConfig *types.EpinetConfig, allNodes []*journeyNode) []AvailableFilter {
	availableFilters := []AvailableFilter{}
	for _, step := range epinetConfig.Steps {
		if (step.GateType != "identifyAs" && step.GateType != "belief") || step.BeliefSlug == "" {
			continue
		}
		var values []FilterValue
		for _, node := range allNodes {
			if node.step != step.StepIndex {
				continue
			}
			if node.id == anonymousTrafficNodeID {
				values = append(values, FilterValue{Value: anonymousTrafficValue, Label: anonymousTrafficValue})
				continue
			}
			if parsed, ok := parseNodeID(node.id); ok && parsed.Gate == step.GateType && parsed.BeliefSlug == step.BeliefSlug {
				values = append(values, FilterValue{Value: parsed.filterValue(), Label: parsed.filterLabel()})
			}
		}
		if len(values) == 0 {
			continue
		}
		sort.Slice(values, func(i, j int) bool { return values[i].Value < values[j].Value })
		availableFilters = append(availableFilters, AvailableFilter{BeliefSlug: step.BeliefSlug, Values: values})
	}
	return availableFilters
}

func (s *EpinetAnalyticsService) getEpinetConfig(tenantCtx *tenant.Context, epinetID string) (*types.EpinetConfig, error) {
	epinetRepo := tenantCtx.EpinetRepo()
	allEpinets, err := epinetRepo.FindAll(tenantCtx.TenantID)
	if err != nil {
		return nil, err
	}

	for _, node := range allEpinets {
		if node != nil && node.ID == epinetID {
			var steps []types.EpinetStep
			for i, nodeStep := range node.Steps {
				step := types.EpinetStep{
					GateType:  nodeStep.GateType,
					Title:     nodeStep.Title,
					Values:    nodeStep.Values,
					ObjectIDs: nodeStep.ObjectIDs,
					StepIndex: i + 1,
				}
				if nodeStep.ObjectType != nil {
					step.ObjectType = *nodeStep.ObjectType
				}
				if nodeStep.BeliefSlug != nil {
					step.BeliefSlug = *nodeStep.BeliefSlug
				}
				steps = append(steps, step)
			}

			return &types.EpinetConfig{
				ID:    node.ID,
				Title: node.Title,
				Steps: steps,
			}, nil
		}
	}

	return nil, nil
}
