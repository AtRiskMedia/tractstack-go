package handlers

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/gin-gonic/gin"
)

// Both journey handlers read their filters through parseSankeyFilters: the visitor
// is named by userId, the name both UI callers send, holding the alias the answers
// show; it is mapped back to the visitor among the epinet's visitors of the range.
func TestParseSankeyFiltersReadsUserID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	loggerConfig := logging.DefaultLoggerConfig()
	loggerConfig.OutputToFile = false
	loggerConfig.OutputToConsole = false
	logger, err := logging.NewChanneledLogger(loggerConfig)
	if err != nil {
		t.Fatal(err)
	}
	cm := manager.NewManager(logger)
	cm.InitializeTenant("tenant")
	tenantCtx := &tenant.Context{TenantID: "tenant", Config: &tenant.Config{TenantID: "tenant", JWTSecret: "secret"}, CacheManager: cm, Logger: logger}
	cm.SetHourlyEpinetBin("tenant", "ep", utilities.GetHourKeysForCustomRange(0, 0)[0], &types.HourlyEpinetBin{
		Data: &types.HourlyEpinetData{Steps: map[string]*types.HourlyEpinetStepData{
			"commitmentAction_StoryFragment_PAGEVIEWED_sf": {Visitors: map[string]struct{}{"visitor-1": {}, "visitor-2": {}}},
		}},
		ComputedAt: time.Now().UTC(),
	})
	alias := security.VisitorAlias("tenant", "visitor-1", "secret")

	h := &AnalyticsHandlers{logger: logger, analyticsService: services.NewAnalyticsService(nil, logger)}
	parse := func(query string) services.SankeyFilters {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "/analytics/all?"+query, nil)
		return h.parseSankeyFilters(c, tenantCtx, "ep", 24, 0)
	}

	got := parse("userId=" + alias + `&visitorType=known&appliedFilters=%5B%7B%22beliefSlug%22%3A%22buyerType%22%2C%22value%22%3A%22Very%20Likely%22%7D%5D`)
	want := services.SankeyFilters{
		VisitorType:    "known",
		SelectedUserID: "visitor-1",
		StartHour:      24,
		EndHour:        0,
		AppliedFilters: []services.AppliedFilter{{BeliefSlug: "buyerType", Value: "Very Likely"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("filters %+v; want %+v", got, want)
	}

	if got := parse(""); got.VisitorType != "all" || got.SelectedUserID != "" || got.AppliedFilters != nil {
		t.Errorf("no query: %+v; want all visitors, no user, no belief filter", got)
	}
	if got := parse("appliedFilters=not-json"); got.AppliedFilters != nil {
		t.Errorf("unparseable appliedFilters: %+v; want none", got.AppliedFilters)
	}
	// The old parameter name is not read; a raw fingerprint id selects nobody.
	if got := parse("selectedUserId=" + alias); got.SelectedUserID != "" {
		t.Errorf("selectedUserId was read: %+v", got)
	}
	if got := parse("userId=visitor-1"); got.SelectedUserID == "" || got.SelectedUserID == "visitor-1" {
		t.Errorf("a raw fingerprint id as userId selected %q; want nobody", got.SelectedUserID)
	}
}

// The one epinet /analytics/all answers for: the promoted one, the lowest id among
// several promoted, else the lowest id, whatever the order.
func TestPrimaryEpinetIDPrefersPromoted(t *testing.T) {
	epinet := func(id string, promoted bool) *content.EpinetNode {
		return &content.EpinetNode{ID: id, Promoted: promoted}
	}
	for _, tc := range []struct {
		name    string
		epinets []*content.EpinetNode
		want    string
	}{
		{"a later epinet is promoted", []*content.EpinetNode{epinet("01A", false), epinet("01B", true)}, "01B"},
		{"none promoted", []*content.EpinetNode{epinet("01B", false), epinet("01A", false), epinet("01C", false)}, "01A"},
		{"two promoted", []*content.EpinetNode{epinet("01A", false), epinet("01C", true), nil, epinet("01B", true)}, "01B"},
		{"one epinet", []*content.EpinetNode{epinet("01Z", false)}, "01Z"},
		{"none", nil, ""},
	} {
		if got := primaryEpinetID(tc.epinets); got != tc.want {
			t.Errorf("%s: %q; want %q", tc.name, got, tc.want)
		}
	}
}
