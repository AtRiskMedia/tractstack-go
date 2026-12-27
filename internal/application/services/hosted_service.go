package services

import (
	"context"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
)

const (
	hostedFirstPass = time.Minute
	hostedInterval  = time.Hour
)

// HostedService keeps what tractstack-saas says of the hosted sites on this server: the
// plan, when its free days end, and whether visitors are told the site is unavailable.
// Only an answer changes them. A site never goes offline, and never comes back, because
// tractstack-saas was away.
type HostedService struct {
	llm     *LLMService
	config  *ConfigService
	tenants *tenant.Manager
	logger  *logging.ChanneledLogger
}

// NewHostedService makes the service. tenants is needed only by Start.
func NewHostedService(llm *LLMService, config *ConfigService, tenants *tenant.Manager, logger *logging.ChanneledLogger) *HostedService {
	return &HostedService{llm: llm, config: config, tenants: tenants, logger: logger}
}

// Ask asks how a site stands and keeps what changed.
func (s *HostedService) Ask(t *tenant.Context) (*HostedState, error) {
	state, err := s.llm.Hosted(t)
	if err != nil {
		return nil, err
	}
	endsOn := ""
	if state.EndsOn != nil {
		endsOn = state.EndsOn.UTC().Format(time.RFC3339)
	}
	now := t.CurrentConfig()
	if now.HostedPlan == state.Plan && now.HostedEndsOn == endsOn && now.HostedOffline == state.Offline {
		return state, nil
	}
	_, err = s.config.UpdateAdvanced(t, func(cfg *tenant.Config) error {
		cfg.HostedPlan, cfg.HostedEndsOn, cfg.HostedOffline = state.Plan, endsOn, state.Offline
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.logger.System().Info("The plan of a hosted site was kept", "tenantId", t.TenantID, "plan", state.Plan, "endsOn", endsOn, "offline", state.Offline)
	return state, nil
}

// Start asks for every hosted site, soon after the server starts and then every hour. It
// leaves other sites alone.
func (s *HostedService) Start(ctx context.Context) {
	timer := time.NewTimer(hostedFirstPass)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			s.runPass(ctx)
			timer.Reset(hostedInterval)
		}
	}
}

func (s *HostedService) runPass(ctx context.Context) {
	for tenantID, info := range s.tenants.GetDetector().GetRegistry().Tenants {
		if ctx.Err() != nil {
			return
		}
		if info.Status != "active" {
			continue
		}
		// One tenant's panic is logged and the pass goes on to the next.
		func() {
			defer utilities.Recover("hosted plan of "+tenantID, s.logger.System(), nil)
			t, err := s.tenants.NewContextFromID(tenantID)
			if err != nil {
				s.logger.System().Error("Failed to get tenant context for the hosted plan", "tenantId", tenantID, "error", err)
				return
			}
			if !tenant.ModuleConnected(t.CurrentConfig(), tenant.ModuleIncluded) {
				return
			}
			if _, err := s.Ask(t); err != nil {
				s.logger.System().Warn("The plan of a hosted site could not be asked for", "tenantId", tenantID, "error", err)
			}
		}()
	}
}
