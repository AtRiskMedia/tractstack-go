package services

import (
	"slices"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// GoBackTarget is the pane a visitor returns to when they close a section with its "Go
// Back" button: the one whose button or widget gives the answer that opened the section.
// It is worked out from the page's content and the answers held now, so it is called
// before the answers are taken back. It returns "" when no pane on the page gives it.
func (s *EventProcessingService) GoBackTarget(tenantCtx *tenant.Context, sessionID, storyfragmentID, paneID string, unsetBeliefs []string) string {
	registry, exists := tenantCtx.CacheManager.GetStoryfragmentBeliefRegistry(tenantCtx.TenantID, storyfragmentID)
	if !exists {
		return ""
	}
	session, exists := tenantCtx.CacheManager.GetSession(tenantCtx.TenantID, sessionID)
	if !exists {
		return ""
	}
	state, exists := tenantCtx.CacheManager.GetFingerprintState(tenantCtx.TenantID, session.FingerprintID)
	if !exists {
		return ""
	}
	storyfragment, err := tenantCtx.StoryFragmentRepo().FindByID(tenantCtx.TenantID, storyfragmentID)
	if err != nil || storyfragment == nil {
		return ""
	}
	return s.findGoBackTarget(registry, storyfragment.PaneIDs, paneID, state.HeldBeliefs, unsetBeliefs)
}

func (s *EventProcessingService) findGoBackTarget(registry *types.StoryfragmentBeliefRegistry, pageOrder []string, paneID string, held map[string][]string, unsetBeliefs []string) string {
	section, gated := registry.PaneBeliefPayloads[paneID]
	position := slices.Index(pageOrder, paneID)
	if !gated || position < 0 {
		return ""
	}

	// The answers that opened the section. Its linked beliefs are only taken back with it.
	opened := s.beliefEvaluator.CalculateEffectiveFilter(section, held)
	delete(opened, "LINKED-BELIEFS")
	delete(opened, "MATCH-ACROSS")

	after := make(map[string][]string, len(held))
	for slug, values := range held {
		if !slices.Contains(unsetBeliefs, slug) {
			after[slug] = values
		}
	}

	opensSection := func(candidate string) bool {
		if rules, ok := registry.PaneBeliefPayloads[candidate]; ok && s.beliefEvaluator.EvaluatePaneVisibility(rules, after) != "visible" {
			return false
		}
		return slices.ContainsFunc(registry.PaneBeliefControls[candidate], func(control types.BeliefControl) bool {
			_, required := opened[control.Slug]
			return required && (control.Value == "" || slices.Contains(held[control.Slug], control.Value))
		})
	}

	// The nearest above the section, else the nearest below it.
	for i := position - 1; i >= 0; i-- {
		if opensSection(pageOrder[i]) {
			return pageOrder[i]
		}
	}
	for _, candidate := range pageOrder[position+1:] {
		if opensSection(candidate) {
			return candidate
		}
	}
	return ""
}
