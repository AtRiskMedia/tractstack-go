package services

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// One site, one body of content, one set of visitors, and many identities. An identity is
// anything true of a visitor: what the site sees (new, returning, a known lead, where they
// came from) and what they say (each answer to a visitor question). A slice is the visitors
// who hold every identity chosen, and every chart is given the same one.

// Slice reports whether a visitor is in the traffic being looked at.
type Slice func(visitorID string) bool

// The groups of identities. A visitor question's group is questionGroup plus its slug.
const (
	groupArrival  = "arrival"
	groupKnown    = "known"
	groupCampaign = "campaign"
	questionGroup = "q:"

	arrivalNew       = "new"
	arrivalReturning = "returning"
)

// SliceOption is one identity to slice by, with its visitors in the range.
type SliceOption struct {
	Value    string `json:"value"`
	Name     string `json:"name"`
	Visitors int    `json:"visitors"`
}

// SliceGroup is identities of one kind. One from each group can be chosen together.
type SliceGroup struct {
	ID      string        `json:"id"`
	Name    string        `json:"name"`
	Options []SliceOption `json:"options"`
}

// inSlices reports whether a visitor is in every one of the slices; none is everyone.
func inSlices(only []Slice, visitorID string) bool {
	for _, slice := range only {
		if slice != nil && !slice(visitorID) {
			return false
		}
	}
	return true
}

// sliceBins returns the bins with only the visitors of the slices. The bins given are the
// cache's own and are not changed.
func sliceBins(bins map[string]*types.HourlyEpinetBin, only []Slice) map[string]*types.HourlyEpinetBin {
	if !slices.ContainsFunc(only, func(s Slice) bool { return s != nil }) {
		return bins
	}
	kept := make(map[string]*types.HourlyEpinetBin, len(bins))
	for hourKey, bin := range bins {
		copied := *bin
		data := *bin.Data
		data.Steps = make(map[string]*types.HourlyEpinetStepData, len(bin.Data.Steps))
		for nodeID, step := range bin.Data.Steps {
			visitors := make(map[string]struct{})
			for visitorID := range step.Visitors {
				if inSlices(only, visitorID) {
					visitors[visitorID] = struct{}{}
				}
			}
			if len(visitors) > 0 {
				data.Steps[nodeID] = &types.HourlyEpinetStepData{Visitors: visitors, Name: step.Name, StepIndex: step.StepIndex}
			}
		}
		copied.Data = &data
		kept[hourKey] = &copied
	}
	return kept
}

// heldAnswersQuery reads every answer in the order it was given.
const heldAnswersQuery = `
	SELECT b.slug, b.title, b.scale, h.fingerprint_id, h.verb, COALESCE(h.object, '')
	FROM heldbeliefs h JOIN beliefs b ON b.id = h.belief_id
	ORDER BY h.updated_at, h.rowid`

// heldAnswers returns, for each visitor question, who holds which answer now: the last one
// each visitor gave, whenever that was, and nothing for one they took back. Like the known
// visitors, it is read at most once per tenant per current-hour TTL.
func heldAnswers(tenantCtx *tenant.Context, now time.Time) (*types.HeldAnswers, error) {
	if cached := tenantCtx.CacheManager.GetHeldAnswers(tenantCtx.TenantID); cached != nil {
		if age := now.Sub(cached.ReadAt); age >= 0 && age <= config.CurrentHourTTL {
			return cached, nil
		}
	}
	ctx, cancel := database.QueryContext()
	defer cancel()
	rows, err := tenantCtx.Database.Conn.QueryContext(ctx, heldAnswersQuery)
	if err != nil {
		return nil, fmt.Errorf("failed to read the visitors' answers: %w", err)
	}
	defer func() { _ = rows.Close() }()

	result := &types.HeldAnswers{ReadAt: now, Questions: map[string]*types.HeldQuestion{}}
	for rows.Next() {
		var slug, title, scale, visitorID, verb, object string
		if err := rows.Scan(&slug, &title, &scale, &visitorID, &verb, &object); err != nil {
			return nil, fmt.Errorf("failed to read the visitors' answers: %w", err)
		}
		question := result.Questions[slug]
		if question == nil {
			question = &types.HeldQuestion{Title: title, Custom: scale == "custom", Answers: map[string]string{}}
			result.Questions[slug] = question
		}
		switch {
		case verb == "UNSET":
			delete(question.Answers, visitorID)
		case question.Custom && object != "":
			question.Answers[visitorID] = object
		case !question.Custom:
			question.Answers[visitorID] = verb
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read the visitors' answers: %w", err)
	}
	tenantCtx.CacheManager.SetHeldAnswers(tenantCtx.TenantID, result)
	return result, nil
}

// firstArrivals returns the visitors whose browser came to the site for the first time in
// the hours. Everyone else seen in those hours is returning.
func firstArrivals(tenantCtx *tenant.Context, hourKeys []string) (visitorSet, error) {
	arrived := make(visitorSet)
	if len(hourKeys) == 0 {
		return arrived, nil
	}
	from, err := utilities.ParseHourKeyToDate(hourKeys[0])
	if err != nil {
		return nil, err
	}
	to, err := utilities.ParseHourKeyToDate(hourKeys[len(hourKeys)-1])
	if err != nil {
		return nil, err
	}
	ctx, cancel := database.QueryContext()
	defer cancel()
	rows, err := tenantCtx.Database.Conn.QueryContext(ctx, `SELECT DISTINCT fingerprint_id FROM actions WHERE created_at >= ? AND created_at < ? AND verb = 'ENTERED'`,
		sqlTime(from), sqlTime(to.Add(time.Hour)))
	if err != nil {
		return nil, fmt.Errorf("failed to read first arrivals: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var visitorID string
		if err := rows.Scan(&visitorID); err != nil {
			return nil, fmt.Errorf("failed to read first arrivals: %w", err)
		}
		arrived[visitorID] = struct{}{}
	}
	return arrived, rows.Err()
}

// identities is what slicing knows about a site's visitors for one request.
type identities struct {
	known     map[string]struct{}
	arrived   visitorSet
	campaigns *types.CampaignVisitors
	answers   *types.HeldAnswers
}

// readIdentities reads what the filters, and the groups when all is set, need.
func readIdentities(tenantCtx *tenant.Context, now time.Time, filters SankeyFilters, all bool) (*identities, error) {
	who := &identities{}
	var err error
	needs := func(group string, chosen bool) bool { return err == nil && (all || chosen || filters.SplitBy == group) }
	if needs(groupKnown, filters.VisitorType == "known" || filters.VisitorType == "anonymous") {
		who.known, err = knownVisitors(tenantCtx, now)
	}
	if needs(groupArrival, filters.Arrival != "") {
		who.arrived, err = firstArrivals(tenantCtx, utilities.GetHourKeysForCustomRangeAt(now, filters.StartHour, filters.EndHour))
	}
	if needs(groupCampaign, filters.CampaignID != "") {
		who.campaigns, err = campaignVisitors(tenantCtx, now)
	}
	if err == nil {
		who.answers, err = heldAnswers(tenantCtx, now)
	}
	return who, err
}

// slice is the visitors who pass every identity chosen in the filters.
func (who *identities) slice(filters SankeyFilters) Slice {
	return func(visitorID string) bool {
		if who.known != nil {
			if _, isKnown := who.known[visitorID]; !visitorTypeIncludes(filters.VisitorType, isKnown) {
				return false
			}
		}
		if filters.Arrival != "" {
			if _, isNew := who.arrived[visitorID]; isNew != (filters.Arrival == arrivalNew) {
				return false
			}
		}
		if filters.CampaignID != "" && !cameBy(who.campaigns, filters.CampaignID, visitorID) {
			return false
		}
		for _, filter := range filters.AppliedFilters {
			if who.answer(filter.BeliefSlug, visitorID) != filter.Value {
				return false
			}
		}
		return true
	}
}

// answer is what a visitor holds for a question, as the filters name it.
func (who *identities) answer(slug, visitorID string) string {
	if question := who.answers.Questions[slug]; question != nil {
		if answer, held := question.Answers[visitorID]; held {
			return answer
		}
	}
	return anonymousTrafficValue
}

// Slice is the visitors chosen by a request's filters, for every chart of its answer. It
// is nil when nothing is chosen.
func (s *EpinetAnalyticsService) Slice(tenantCtx *tenant.Context, filters SankeyFilters) (Slice, error) {
	if (filters.VisitorType == "" || filters.VisitorType == "all") && filters.Arrival == "" && filters.CampaignID == "" && len(filters.AppliedFilters) == 0 {
		return nil, nil
	}
	who, err := readIdentities(tenantCtx, timeNow(s.now), filters, false)
	if err != nil {
		return nil, err
	}
	return who.slice(filters), nil
}

// answerName is how an answer reads: a visitor question's own words, or a verb in words.
func answerName(question *types.HeldQuestion, answer string) string {
	if question.Custom {
		return answer
	}
	name := strings.ToLower(strings.ReplaceAll(answer, "_", " "))
	name = strings.TrimPrefix(name, "believes ")
	return strings.ToUpper(name[:1]) + name[1:]
}

// Groups lists every identity the visitors of the range hold, counted over all of them
// whatever is chosen, so a choice never hides the others.
func (s *EpinetAnalyticsService) Groups(tenantCtx *tenant.Context, epinetID string, filters SankeyFilters) ([]SliceGroup, error) {
	now := timeNow(s.now)
	who, err := readIdentities(tenantCtx, now, filters, true)
	if err != nil {
		return nil, err
	}
	everyone := make(visitorSet)
	bins, _ := tenantCtx.CacheManager.GetHourlyEpinetRange(tenantCtx.TenantID, epinetID, utilities.GetHourKeysForCustomRangeAt(now, filters.StartHour, filters.EndHour))
	for _, bin := range bins {
		for _, step := range bin.Data.Steps {
			for visitorID := range step.Visitors {
				everyone[visitorID] = struct{}{}
			}
		}
	}
	groups := []SliceGroup{}
	for _, id := range append([]string{groupArrival, groupKnown, groupCampaign}, who.questions()...) {
		nodes, name := who.split(id, everyone)
		if len(nodes) == 0 {
			continue
		}
		group := SliceGroup{ID: id, Name: name}
		for _, node := range nodes {
			_, value, _ := strings.Cut(node.id, splitSeparator)
			group.Options = append(group.Options, SliceOption{Value: value, Name: node.name, Visitors: len(node.visitors)})
		}
		groups = append(groups, group)
	}
	return groups, nil
}

// questions lists the groups of the visitor questions, by title.
func (who *identities) questions() []string {
	var ids []string
	for slug := range who.answers.Questions {
		ids = append(ids, questionGroup+slug)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := who.answers.Questions[strings.TrimPrefix(ids[i], questionGroup)], who.answers.Questions[strings.TrimPrefix(ids[j], questionGroup)]
		if a.Title != b.Title {
			return a.Title < b.Title
		}
		return ids[i] < ids[j]
	})
	return ids
}

// splitSeparator parts a group from a value in the id of a node made by split.
const splitSeparator = "="

// split parts visitors by the identities of one group, as nodes of a column. It returns
// none when there is nothing to tell apart: nobody came by a campaign, or answered.
func (who *identities) split(group string, visitors visitorSet) ([]*journeyNode, string) {
	parts := map[string]*journeyNode{}
	put := func(value, name, visitorID string) {
		if parts[value] == nil {
			parts[value] = &journeyNode{id: group + splitSeparator + value, name: name, visitors: make(visitorSet)}
		}
		parts[value].visitors[visitorID] = struct{}{}
	}
	ordered := func(values ...string) []*journeyNode {
		var nodes []*journeyNode
		for _, value := range values {
			if parts[value] != nil {
				nodes = append(nodes, parts[value])
			}
		}
		return nodes
	}

	slug, isQuestion := strings.CutPrefix(group, questionGroup)
	switch {
	case group == groupArrival && who.arrived != nil:
		for visitorID := range visitors {
			if _, isNew := who.arrived[visitorID]; isNew {
				put(arrivalNew, "New", visitorID)
			} else {
				put(arrivalReturning, "Returning", visitorID)
			}
		}
		return ordered(arrivalNew, arrivalReturning), ""
	case group == groupKnown && who.known != nil:
		for visitorID := range visitors {
			if _, isKnown := who.known[visitorID]; isKnown {
				put("known", "Known leads", visitorID)
			} else {
				put("anonymous", "Anonymous", visitorID)
			}
		}
		return ordered("known", "anonymous"), ""
	case group == groupCampaign && who.campaigns != nil:
		nodes, direct := arrivalsOf(visitors, who.campaigns)
		if len(nodes) == 0 {
			return nil, ""
		}
		if len(direct) > 0 {
			nodes = append(nodes, &journeyNode{id: groupCampaign + splitSeparator + directArrival, name: directArrivalName, visitors: direct})
		}
		return nodes, "Came from"
	case isQuestion && who.answers.Questions[slug] != nil:
		question := who.answers.Questions[slug]
		for visitorID := range visitors {
			if answer, held := question.Answers[visitorID]; held {
				put(answer, answerName(question, answer), visitorID)
			} else {
				put(anonymousTrafficValue, "No answer", visitorID)
			}
		}
		if len(parts) == 0 || len(parts) == 1 && parts[anonymousTrafficValue] != nil {
			return nil, ""
		}
		var nodes []*journeyNode
		for value, node := range parts {
			if value != anonymousTrafficValue {
				nodes = append(nodes, node)
			}
		}
		sortByVisitors(nodes)
		return append(nodes, ordered(anonymousTrafficValue)...), question.Title
	}
	return nil, ""
}

func sortByVisitors(nodes []*journeyNode) {
	sort.Slice(nodes, func(i, j int) bool {
		if a, b := len(nodes[i].visitors), len(nodes[j].visitors); a != b {
			return a > b
		}
		return nodes[i].id < nodes[j].id
	})
}

// withSplit starts a journey with a column of the identities of one group. It is a way of
// looking and no step of the epinet. When the epinet has a step for the same question, the
// column stands in its place. A journey with nothing to tell apart is returned as it is.
func withSplit(epinetConfig *types.EpinetConfig, nodes []*journeyNode, who *identities, group string) ([]*journeyNode, string) {
	if slug, isQuestion := strings.CutPrefix(group, questionGroup); isQuestion {
		for _, step := range epinetConfig.Steps {
			if step.BeliefSlug == slug && (step.GateType == "identifyAs" || step.GateType == "belief") {
				nodes = slices.DeleteFunc(slices.Clone(nodes), func(n *journeyNode) bool { return n.step == step.StepIndex })
			}
		}
	}
	steps := stepsOf(nodes)
	if len(steps) == 0 {
		return nodes, ""
	}
	first := make(visitorSet)
	for _, node := range nodesOfStep(nodes, steps[0]) {
		for visitorID := range node.visitors {
			first[visitorID] = struct{}{}
		}
	}
	column, name := who.split(group, first)
	if len(column) == 0 {
		return nodes, ""
	}
	if len(column) > maxCampaignNodes {
		// The last is who came by none, or gave no answer: it keeps its own place.
		last := column[len(column)-1]
		other := &journeyNode{id: group + splitSeparator + "other", name: "Others", visitors: make(visitorSet)}
		for _, node := range column[maxCampaignNodes-1 : len(column)-1] {
			for visitorID := range node.visitors {
				other.visitors[visitorID] = struct{}{}
			}
		}
		column = append(slices.Clone(column[:maxCampaignNodes-1]), other, last)
	}
	for _, node := range column {
		node.step = splitColumn
	}
	return append(column, nodes...), name
}

// splitColumn is the step index of the column a split puts first; steps count from 1.
const splitColumn = 0

// withHeldAnswers adds to a question's step the visitors who gave their answer before the
// range. Without it they would be drawn as if they had never answered.
func withHeldAnswers(epinetConfig *types.EpinetConfig, stored map[string]*journeyNode, who *identities) {
	everyone, at := make(visitorSet), map[int]visitorSet{}
	for _, node := range stored {
		if at[node.step] == nil {
			at[node.step] = make(visitorSet)
		}
		for visitorID := range node.visitors {
			everyone[visitorID] = struct{}{}
			at[node.step][visitorID] = struct{}{}
		}
	}
	for _, step := range epinetConfig.Steps {
		question := who.answers.Questions[step.BeliefSlug]
		if step.GateType != "identifyAs" && step.GateType != "belief" || question == nil || question.Custom != (step.GateType == "identifyAs") {
			continue
		}
		for visitorID := range everyone {
			answer, held := question.Answers[visitorID]
			if _, there := at[step.StepIndex][visitorID]; there || !held || !slices.Contains(step.Values, answer) {
				continue
			}
			id := stepNodeID(step, step.BeliefSlug, answer)
			if stored[id] == nil {
				stored[id] = &journeyNode{id: id, name: question.Title + " - " + answer, step: step.StepIndex, visitors: make(visitorSet)}
			}
			stored[id].visitors[visitorID] = struct{}{}
		}
	}
}
