//go:build fts5

package handlers

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
)

// seedRange stores a fresh bin for every hour of startHour..0 for the epinet, with
// the given steps in the current hour; currentComputedAt sets the current hour's
// computation time (an hour ago makes it expired).
func seedRange(tenantCtx *tenant.Context, epinetID string, startHour int, currentSteps map[string]*types.HourlyEpinetStepData, currentComputedAt time.Time) {
	hourKeys := utilities.GetHourKeysForCustomRange(startHour, 0)
	for i, hourKey := range hourKeys {
		steps := map[string]*types.HourlyEpinetStepData{}
		computedAt := time.Now().UTC()
		if i == len(hourKeys)-1 {
			steps = currentSteps
			computedAt = currentComputedAt
		}
		tenantCtx.CacheManager.SetHourlyEpinetBin(tenantCtx.TenantID, epinetID, hourKey, &types.HourlyEpinetBin{
			Data:       &types.HourlyEpinetData{Steps: steps},
			ComputedAt: computedAt,
		})
	}
}

func visitorStep(n int, prefix string) map[string]*types.HourlyEpinetStepData {
	visitors := make(map[string]struct{}, n)
	for i := range n {
		visitors[fmt.Sprintf("%s-%05d", prefix, i)] = struct{}{}
	}
	return map[string]*types.HourlyEpinetStepData{
		"commitmentAction_StoryFragment_PAGEVIEWED_sf1": {Visitors: visitors, Name: "PAGEVIEWED", StepIndex: 1},
	}
}

// With the current hour expired and older bins present, every range handler answers
// with the data and a top-level "refreshing": true (not a status), also while the
// tenant backs off after the refresh it started has failed.
func TestRangeHandlersServeStaleWithRefreshing(t *testing.T) {
	router, _, tenantCtx := newAnalyticsTestRouter(t, "stale-tenant", "ep1")
	seedRange(tenantCtx, "ep1", 673, visitorStep(3, "v"), time.Now().UTC().Add(-time.Hour))

	for path, key := range map[string]string{
		"/analytics/all":             "dashboard",
		"/analytics/dashboard":       "dashboard",
		"/analytics/storyfragments":  "storyfragments",
		"/analytics/leads":           "leads",
		"/analytics/content-summary": "hotContent",
		"/analytics/epinet/ep1":      "epinet",
	} {
		code, body := getJSON(t, router, path)
		if code != http.StatusOK {
			t.Errorf("%s: %d %v; want 200", path, code, body)
			continue
		}
		if body["refreshing"] != true {
			t.Errorf("%s: refreshing %v; want true", path, body["refreshing"])
		}
		if m, ok := body[key].(map[string]any); ok && m["status"] != nil {
			t.Errorf("%s: %s has status %v; want data", path, key, m["status"])
		}
	}
	code, body := getJSON(t, router, "/analytics/all")
	dashboard, _ := body["dashboard"].(map[string]any)
	stats, _ := dashboard["stats"].(map[string]any)
	if code != http.StatusOK || stats["daily"] != float64(3) {
		t.Errorf("/all stale data: %d stats %v; want the 3 visitors of the expired hour", code, stats)
	}
}

// With no bin at all, the first request answers loading (content-summary now with
// status "loading") and starts a warm; once that warm has failed, requests answer 503
// during the back-off.
func TestRangeHandlersBackOffAnswers503(t *testing.T) {
	router, _, _ := newAnalyticsTestRouter(t, "backoff-tenant", "ep1")

	code, body := getJSON(t, router, "/analytics/content-summary")
	if code != http.StatusOK || body["status"] != "loading" || body["hotContent"] != nil {
		t.Fatalf("first request: %d %v; want 200 {hotContent: null, status: loading}", code, body)
	}

	deadline := time.Now().Add(3 * time.Second)
	for {
		// The warm has no tenant manager here, so it fails at once.
		code, body = getJSON(t, router, "/analytics/all")
		if code == http.StatusServiceUnavailable {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no 503 within 3 s after the failed warm; last %d %v", code, body)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if body["error"] != "analytics are temporarily unavailable" {
		t.Errorf("503 body %v", body)
	}
}

// userCounts on /all and /epinet/:id keeps the 1,000 highest counts and says so with
// userCountsTruncated; a short list is sent whole, without the flag.
func TestUserCountsCappedOnAllAndEpinet(t *testing.T) {
	for _, tc := range []struct {
		visitors      int
		wantCount     int
		wantTruncated bool
	}{
		{1001, 1000, true},
		{5, 5, false},
	} {
		router, _, tenantCtx := newAnalyticsTestRouter(t, fmt.Sprintf("cap-tenant-%d", tc.visitors), "ep1")
		seedRange(tenantCtx, "ep1", 168, visitorStep(tc.visitors, "v"), time.Now().UTC())

		for _, path := range []string{"/analytics/all", "/analytics/epinet/ep1"} {
			code, body := getJSON(t, router, path)
			if code != http.StatusOK {
				t.Fatalf("%s: %d %v", path, code, body)
			}
			counts, _ := body["userCounts"].([]any)
			if len(counts) != tc.wantCount {
				t.Errorf("%d visitors, %s: %d userCounts; want %d", tc.visitors, path, len(counts), tc.wantCount)
			}
			if truncated := body["userCountsTruncated"] == true; truncated != tc.wantTruncated {
				t.Errorf("%d visitors, %s: userCountsTruncated %v; want %v", tc.visitors, path, body["userCountsTruncated"], tc.wantTruncated)
			}
			if body["refreshing"] != nil {
				t.Errorf("%s: refreshing %v on a fresh range", path, body["refreshing"])
			}
		}
	}
}

// /analytics/all answers its journey, user list and hourly activity for the promoted
// epinet, not for the one with the lowest id, and names a visitor's active hours.
func TestAllAnalyticsAnswersForThePromotedEpinet(t *testing.T) {
	router, _, tenantCtx := newAnalyticsTestRouter(t, "primary-tenant", "01-first")
	if _, err := tenantCtx.Database.Conn.Exec(`INSERT INTO epinets (id, title, options_payload) VALUES ('02-promoted', 'Promoted', '{"promoted":true,"steps":[]}')`); err != nil {
		t.Fatal(err)
	}
	seedRange(tenantCtx, "01-first", 168, visitorStep(2, "first"), time.Now().UTC())
	seedRange(tenantCtx, "02-promoted", 168, visitorStep(1, "promoted"), time.Now().UTC())

	code, body := getJSON(t, router, "/analytics/all")
	if code != http.StatusOK {
		t.Fatalf("/all: %d %v", code, body)
	}
	counts, _ := body["userCounts"].([]any)
	if len(counts) != 1 {
		t.Fatalf("userCounts %v; want the promoted epinet's one visitor", body["userCounts"])
	}
	if first, _ := counts[0].(map[string]any); first["id"] != "promoted-00000" || first["count"] != float64(1) {
		t.Errorf("userCounts[0] %v; want promoted-00000 with 1 active hour", counts[0])
	}
	activity, _ := body["hourlyNodeActivity"].(map[string]any)
	if visitors, _ := activity["visitors"].([]any); len(visitors) != 1 || visitors[0] != "promoted-00000" {
		t.Errorf("hourlyNodeActivity visitors %v; want the promoted epinet's", activity["visitors"])
	}
	// The dashboard totals still cover every epinet.
	dashboard, _ := body["dashboard"].(map[string]any)
	if stats, _ := dashboard["stats"].(map[string]any); stats["daily"] != float64(3) {
		t.Errorf("dashboard stats %v; want 3 visitors across both epinets", dashboard["stats"])
	}
}
