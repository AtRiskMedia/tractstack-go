package routes

import "testing"

// The analytics group holds the four routes the screens and SysOp call. The lead
// metrics and storyfragment routes, which nothing called, are gone.
func TestAnalyticsRouteTable(t *testing.T) {
	registered := map[string]bool{}
	for _, info := range newFullRouter(t).Routes() {
		registered[info.Method+" "+info.Path] = true
	}
	for _, route := range []string{
		"GET /api/v1/analytics/all",
		"GET /api/v1/analytics/epinet/:id",
		"GET /api/v1/analytics/dashboard",
		"GET /api/v1/analytics/content-summary",
	} {
		if !registered[route] {
			t.Errorf("%s is not registered", route)
		}
	}
	for _, route := range []string{"GET /api/v1/analytics/leads", "GET /api/v1/analytics/storyfragments"} {
		if registered[route] {
			t.Errorf("%s is registered; nothing calls it", route)
		}
	}
}
