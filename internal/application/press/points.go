package press

import (
	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// Points is how a hosted site that writes with points stands. It is nil on any other site,
// and when the site's host does not answer.
func (s *Service) Points(t *tenant.Context) *services.HostedState {
	if s.llm == nil || !s.llm.Included(t.CurrentConfig()) {
		return nil
	}
	state, err := s.llm.Hosted(t)
	if err != nil {
		s.logger.System().Warn("The points of a site could not be asked for", "tenantId", t.TenantID, "error", err)
		return nil
	}
	return state
}

// enoughPoints looks, before anything is read, whether a hosted site has the points a draft
// needs to begin. How many that is, is the host's to say.
func (s *Service) enoughPoints(t *tenant.Context, owner Owner) error {
	if !s.llm.Included(t.CurrentConfig()) {
		return nil
	}
	state := s.Points(t)
	if state == nil || owner.Sandbox && state.Left < state.ToBegin {
		return &services.LLMError{Kind: services.LLMBusy, Vendor: tenant.ModuleIncluded}
	}
	if state.Left >= state.ToBegin {
		return nil
	}
	limit := &LimitError{Which: "points", Left: state.Left, Need: state.ToBegin}
	if state.NewOn != nil {
		limit.Resets = *state.NewOn
	}
	return limit
}
