package services

import (
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
)

const (
	// directArrival is the campaign filter's value, and the node, for visitors who came by
	// no known campaign: they typed the address, or nothing said where they were.
	directArrival     = "direct"
	directArrivalName = "Direct or unknown"

	// maxCampaignNodes keeps a split column readable; the rest share one node.
	maxCampaignNodes = 12
)

// cameBy reports whether a visitor came by a campaign, or by none for directArrival. A
// visitor may have come by several.
func cameBy(campaigns *types.CampaignVisitors, campaignID, visitorID string) bool {
	if campaignID != directArrival {
		_, ok := campaigns.Visitors[campaignID][visitorID]
		return ok
	}
	for _, visitors := range campaigns.Visitors {
		if _, ok := visitors[visitorID]; ok {
			return false
		}
	}
	return true
}

// arrivalsOf parts visitors by the campaigns they came by, busiest first, and those who
// came by none.
func arrivalsOf(visitors visitorSet, campaigns *types.CampaignVisitors) (byCampaign []*journeyNode, direct visitorSet) {
	direct = make(visitorSet, len(visitors))
	for visitorID := range visitors {
		direct[visitorID] = struct{}{}
	}
	for campaignID, came := range campaigns.Visitors {
		here := make(visitorSet)
		for visitorID := range came {
			if _, ok := visitors[visitorID]; ok {
				here[visitorID] = struct{}{}
				delete(direct, visitorID)
			}
		}
		if len(here) > 0 {
			byCampaign = append(byCampaign, &journeyNode{id: groupCampaign + splitSeparator + campaignID, name: campaigns.Names[campaignID], visitors: here})
		}
	}
	sortByVisitors(byCampaign)
	return byCampaign, direct
}
