//go:build fts5

package press

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// hostedTest is a press test on a hosted site: a stand-in for its host counts, and says
// how many points a draft needs to begin.
type hostedTest struct {
	*pressTest
	left   int
	need   int
	away   bool
	drafts map[bool]int
}

func newHostedTest(t *testing.T) *hostedTest {
	h := &hostedTest{pressTest: newPressTest(t), left: 1250, need: 500, drafts: map[bool]int{}}
	secret := config.ProvisioningSecret
	config.ProvisioningSecret = "secret"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		left, away, toBegin := h.left, h.away, h.need
		if r.URL.Path != "/ai/state" {
			h.drafts[r.Header.Get("X-Draft") == "1"]++
		}
		h.mu.Unlock()
		w.Header().Set("x-should-retry", "false")
		switch {
		case away:
			w.WriteHeader(529)
			_, _ = fmt.Fprint(w, `{"type":"error","error":{"type":"overloaded_error","message":"no"}}`)
		case r.URL.Path == "/ai/state":
			_ = json.NewEncoder(w).Encode(map[string]any{"plan": "Free", "left": left, "pointsAWeek": 1250, "newOn": "2026-12-28T05:00:00Z", "toBegin": toBegin, "notice": "", "contact": "host@example.com", "offers": []any{}})
		case left <= 0:
			w.WriteHeader(402)
			_, _ = fmt.Fprint(w, `{"type":"error","error":{"type":"billing_error","message":"no"}}`)
		default:
			h.reply(w, r)
		}
	}))
	t.Cleanup(func() { server.Close(); config.ProvisioningSecret = secret })
	h.tenant.Config.ClaudeAPIKey, h.tenant.Config.SaaSEndpoint = "", server.URL
	return h
}

func (h *hostedTest) set(left int, away bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.left, h.away = left, away
}

func TestPointsToBegin(t *testing.T) {
	h := newHostedTest(t)
	source := Source{Kind: "website", Address: "http://bikes.example"}
	h.set(499, false)
	var limit *LimitError
	if _, err := h.Begin(h.tenant, staff, source, nil); !errors.As(err, &limit) || limit.Which != "points" || limit.Left != 499 || limit.Need != 500 || limit.Resets.IsZero() {
		t.Errorf("499 points: %v", err)
	}
	h.set(500, true)
	if _, err := h.Begin(h.tenant, staff, source, nil); func() bool { e, ok := services.AsLLMError(err); return !ok || e.Kind != services.LLMBusy }() {
		t.Errorf("no answer: %v", err)
	}
	h.set(500, false)
	if view := h.make(staff, h.begin(staff)); view.Cost != 0 {
		t.Errorf("a cost is told: %d", view.Cost)
	}
	if h.drafts[false] != 0 || h.drafts[true] == 0 {
		t.Errorf("calls that say they are a draft's: %v", h.drafts)
	}
	var spent int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM llm_spend`).Scan(&spent); err != nil || spent != 0 {
		t.Errorf("%d rows of dollars, %v", spent, err)
	}
}

func TestADraftThatRunsOutGoesOn(t *testing.T) {
	h := newHostedTest(t)
	id := h.begin(staff)
	view := h.until(staff, id, "the plan", isReady)
	pane := view.Pages[0].Panes[0]
	h.set(0, false)
	asked := DraftRequest{Brief: pane.Brief.Key, System: "s", User: "u"}
	for n := range 6 {
		if err := h.Draft(h.tenant, staff, id, pane.Key, asked); err != nil {
			t.Fatalf("try %d: %v", n+1, err)
		}
		h.until(staff, id, "the refusal", func(*View) bool { return h.steps(staff, id, "draft:"+pane.Key).State == failed })
	}
	if got := h.steps(staff, id, "draft:"+pane.Key).Error; got != "llm:credit:included" {
		t.Errorf("the refusal reads %q", got)
	}
	// Six refusals, more than the four tries a section has, and with points it goes on.
	h.set(1000, false)
	if err := h.Draft(h.tenant, staff, id, pane.Key, asked); err != nil {
		t.Fatalf("with points again: %v", err)
	}
	h.make(staff, id)
}

func (h *hostedTest) steps(owner Owner, id, name string) step {
	b, err := h.find(h.tenant, owner, id)
	if err != nil {
		h.Fatal(err)
	}
	return b.get(name)
}

func TestPointsOnlyWhenTheyWrite(t *testing.T) {
	h := newHostedTest(t)
	if points := h.Points(h.tenant); points == nil || points.Left != 1250 || points.NewOn == nil || points.NewOn.Weekday() != time.Monday {
		t.Errorf("%+v", points)
	}
	h.tenant.Config.ClaudeAPIKey, h.tenant.Config.TextService = "key", string(tenant.ModuleClaude)
	if h.Points(h.tenant) != nil {
		t.Error("points on a site that writes with its own key")
	}
	if raw, _ := json.Marshal(services.HostedState{Plan: "Free"}); strings.Contains(string(raw), "newOn") {
		t.Errorf("a date that is not there: %s", raw)
	}
}

// How many points a draft needs to begin is the host's to say: this server has no number
// of its own.
func TestTheHostSaysHowManyPointsADraftNeeds(t *testing.T) {
	h := newHostedTest(t)
	source := Source{Kind: "website", Address: "http://bikes.example"}
	h.mu.Lock()
	h.left, h.need = 700, 800
	h.mu.Unlock()
	var limit *LimitError
	if _, err := h.Begin(h.tenant, staff, source, nil); !errors.As(err, &limit) || limit.Which != "points" || limit.Left != 700 || limit.Need != 800 {
		t.Errorf("700 points where 800 are needed: %v", err)
	}
	h.mu.Lock()
	h.left, h.need = 30, 20
	h.mu.Unlock()
	if _, err := h.Begin(h.tenant, staff, source, nil); err != nil {
		t.Errorf("30 points where 20 are needed: %v", err)
	}
}
