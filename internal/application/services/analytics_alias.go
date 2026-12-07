package services

import (
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
)

// visitorAlias is the code an analytics answer shows for a visitor (see
// security.VisitorAlias).
func visitorAlias(tenantCtx *tenant.Context, fingerprintID string) string {
	return security.VisitorAlias(tenantCtx.TenantID, fingerprintID, tenantCtx.Config.JWTSecret)
}

// AliasUserCounts returns the user list with each visitor's id replaced by the
// visitor's alias.
func AliasUserCounts(tenantCtx *tenant.Context, userCounts []UserCount) []UserCount {
	aliased := make([]UserCount, len(userCounts))
	for i, userCount := range userCounts {
		userCount.ID = visitorAlias(tenantCtx, userCount.ID)
		aliased[i] = userCount
	}
	return aliased
}

// AliasActivity replaces the visitor ids of the hourly activity by their aliases.
// The per-content indexes keep pointing at the same visitors.
func AliasActivity(tenantCtx *tenant.Context, activity *HourlyActivity) {
	aliases := make([]string, len(activity.Visitors))
	for i, visitorID := range activity.Visitors {
		aliases[i] = visitorAlias(tenantCtx, visitorID)
	}
	activity.Visitors = aliases
}

// noSuchVisitor is what an alias that matches no visitor resolves to. No fingerprint
// id equals it, so a journey filtered by it holds nobody; in particular a raw
// fingerprint id sent in place of an alias selects nobody.
const noSuchVisitor = "\x00no-such-visitor"

// ResolveVisitorAlias finds the visitor of the epinet's range whose alias is the
// given one, by computing the alias of each visitor in the range. It returns
// noSuchVisitor when none matches.
func (s *AnalyticsService) ResolveVisitorAlias(tenantCtx *tenant.Context, epinetID, alias string, startHour, endHour int) string {
	hourKeys := utilities.GetHourKeysForCustomRangeAt(timeNow(s.now), startHour, endHour)
	bins, _ := tenantCtx.CacheManager.GetHourlyEpinetRange(tenantCtx.TenantID, epinetID, hourKeys)
	checked := make(map[string]struct{})
	for _, bin := range bins {
		for _, stepData := range bin.Data.Steps {
			for visitorID := range stepData.Visitors {
				if _, done := checked[visitorID]; done {
					continue
				}
				checked[visitorID] = struct{}{}
				if visitorAlias(tenantCtx, visitorID) == alias {
					return visitorID
				}
			}
		}
	}
	return noSuchVisitor
}
