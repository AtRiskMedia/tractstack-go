package services

import (
	"slices"
	"sort"
	"strings"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
)

// PageInsight is what is known of one page for the dates and slices asked for.
type PageInsight struct {
	ID string `json:"id"`
	// Visitors opened the page. Readers and Clickers are those of them who read or watched
	// a section that is on it, and who clicked in one.
	Visitors int `json:"visitors"`
	Readers  int `json:"readers"`
	Clickers int `json:"clickers"`
	// CameFrom is the campaign most of them came by; empty when none is known.
	CameFrom string `json:"cameFrom"`
	// SpeaksTo are the answers that sections of the page are held for.
	SpeaksTo []string `json:"speaksTo"`
}

// Pages returns what is known of every page, drafts too, in the order of their ids.
func (s *EpinetAnalyticsService) Pages(tenantCtx *tenant.Context, epinetID string, filters SankeyFilters) ([]PageInsight, error) {
	now := timeNow(s.now)
	filters.SplitBy = groupCampaign
	who, err := readIdentities(tenantCtx, now, filters, false)
	if err != nil {
		return nil, err
	}
	inSlice := who.slice(filters)

	opened, read, clicked := map[string]visitorSet{}, map[string]visitorSet{}, map[string]visitorSet{}
	bins, _ := tenantCtx.CacheManager.GetHourlyEpinetRange(tenantCtx.TenantID, epinetID, utilities.GetHourKeysForCustomRangeAt(now, filters.StartHour, filters.EndHour))
	for _, bin := range bins {
		for nodeID, step := range bin.Data.Steps {
			node, ok := parseNodeID(nodeID)
			if !ok || !node.isAction() {
				continue
			}
			var into map[string]visitorSet
			switch node.Verb {
			case "PAGEVIEWED":
				into = opened
			case "READ", "GLOSSED", "WATCHED":
				into = read
			case "CLICKED":
				into = clicked
			default:
				continue
			}
			if into[node.ContentID] == nil {
				into[node.ContentID] = make(visitorSet)
			}
			for visitorID := range step.Visitors {
				if inSlice(visitorID) {
					into[node.ContentID][visitorID] = struct{}{}
				}
			}
		}
	}

	pages, err := tenantCtx.StoryFragmentRepo().FindAll(tenantCtx.TenantID)
	if err != nil {
		return nil, err
	}
	insights := []PageInsight{}
	for _, page := range pages {
		if page == nil {
			continue
		}
		insight := PageInsight{ID: page.ID, Visitors: len(opened[page.ID]), SpeaksTo: []string{}}
		// A section may be on several pages: what was done there counts for this one only
		// when its visitor opened it.
		insight.Readers = len(whoAlso(opened[page.ID], read, page.PaneIDs))
		insight.Clickers = len(whoAlso(opened[page.ID], clicked, page.PaneIDs))
		if came, _ := arrivalsOf(opened[page.ID], who.campaigns); len(came) > 0 {
			insight.CameFrom = came[0].name
		}
		panes, err := tenantCtx.PaneRepo().FindByIDs(tenantCtx.TenantID, page.PaneIDs)
		if err != nil {
			return nil, err
		}
		for _, pane := range panes {
			if pane == nil {
				continue
			}
			for slug, answers := range pane.HeldBeliefs {
				if slug == "MATCH-ACROSS" || slug == "LINKED-BELIEFS" {
					continue
				}
				for _, answer := range answers {
					name := answer
					if question := who.answers.Questions[slug]; question != nil {
						name = answerName(question, answer)
					}
					if strings.HasPrefix(name, "BELIEVES_") || name == "Yes" || name == "No" {
						continue // a second step's yes or no says nothing on its own
					}
					if !slices.Contains(insight.SpeaksTo, name) {
						insight.SpeaksTo = append(insight.SpeaksTo, name)
					}
				}
			}
		}
		sort.Strings(insight.SpeaksTo)
		insights = append(insights, insight)
	}
	sort.Slice(insights, func(i, j int) bool { return insights[i].ID < insights[j].ID })
	return insights, nil
}

// whoAlso returns the visitors who are also in the sets of any of the sections.
func whoAlso(visitors visitorSet, bySection map[string]visitorSet, sections []string) visitorSet {
	found := make(visitorSet)
	for _, section := range sections {
		for visitorID := range bySection[section] {
			if _, ok := visitors[visitorID]; ok {
				found[visitorID] = struct{}{}
			}
		}
	}
	return found
}
