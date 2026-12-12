// Package services provides application-level services.
package services

import (
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// StripePane is what the striping rule needs to know about one pane of a
// striped page. The rule itself runs where the page is drawn (the frontend's
// computeStriping): which break shapes are flipped is known only there.
type StripePane struct {
	// IsBreak is true for a pane whose background node is a visual break.
	IsBreak bool `json:"isBreak,omitempty"`
	// OwnColour is the pane's stored bgColour, when it has one.
	OwnColour string `json:"ownColour,omitempty"`
	// BreakVariant is a break's shape, without its collection.
	BreakVariant string `json:"breakVariant,omitempty"`
}

// StripePaneOf reads a stored pane for the striping rule.
func StripePaneOf(pane *content.PaneNode) StripePane {
	var result StripePane
	if pane == nil || pane.OptionsPayload == nil {
		return result
	}
	if colour, ok := pane.OptionsPayload["bgColour"].(string); ok {
		result.OwnColour = colour
	}
	nodes, _ := pane.OptionsPayload["nodes"].([]any)
	for _, raw := range nodes {
		node, ok := raw.(map[string]any)
		if !ok || node["nodeType"] != "BgPane" || node["type"] != "visual-break" {
			continue
		}
		result.IsBreak = true
		for _, viewport := range []string{"breakDesktop", "breakTablet", "breakMobile"} {
			data, ok := node[viewport].(map[string]any)
			if !ok {
				continue
			}
			if image, ok := data["image"].(string); ok && image != "" {
				result.BreakVariant = image
				break
			}
		}
		break
	}
	return result
}

// StripePanes returns what the striping rule needs for each pane of a page, in
// no order (the page's paneIds give it). It returns nil for a page that is not
// striped, and reads nothing then.
func (s *StoryFragmentService) StripePanes(tenantCtx *tenant.Context, storyFragment *content.StoryFragmentNode) (map[string]StripePane, error) {
	if storyFragment == nil || content.MetaValueIsNull(storyFragment.Meta[content.MetaKeyStriping]) {
		return nil, nil
	}
	result := make(map[string]StripePane, len(storyFragment.PaneIDs))
	if len(storyFragment.PaneIDs) == 0 {
		return result, nil
	}
	panes, err := tenantCtx.PaneRepo().FindByIDs(tenantCtx.TenantID, storyFragment.PaneIDs)
	if err != nil {
		return nil, err
	}
	for _, pane := range panes {
		if pane != nil {
			result[pane.ID] = StripePaneOf(pane)
		}
	}
	return result, nil
}
