package routes

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// Through the real router (no trusted proxies), the login limiter keys on the
// connection's address: a different X-Forwarded-For on every attempt does not get the
// attacker a fresh bucket.
func TestLoginLimiterIgnoresSpoofedForwardedFor(t *testing.T) {
	site := newSysOpTestSite(t, false, "default")
	login := func(i int) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
			strings.NewReader(`{"username":"spoof-limit-test","password":"wrong-password"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Tenant-ID", "default")
		req.Header.Set("X-Forwarded-For", "203.0.113."+strconv.Itoa(i))
		w := httptest.NewRecorder()
		site.router.ServeHTTP(w, req)
		return w
	}
	for i := 1; i <= 10; i++ {
		if w := login(i); w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d %s, want 401", i, w.Code, w.Body.String())
		}
	}
	w := login(11)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("attempt 11: %d, want 429", w.Code)
	}
	if seconds, err := strconv.Atoi(w.Header().Get("Retry-After")); err != nil || seconds < 1 || seconds > 900 {
		t.Fatalf("Retry-After %q, want 1-900 seconds", w.Header().Get("Retry-After"))
	}
}

// The real AuthMiddleware and AdminOnlyMiddleware refuse a principal who must change
// their password, except on the account page's routes; the flag comes from the account
// row (the token carries no mcp claim here).
func TestMustChangeGateInRouter(t *testing.T) {
	site := newSysOpTestSite(t, false, "default")
	token := site.token("default", "mustchange")
	for _, route := range [][2]string{{"GET", "/api/v1/config/advanced"}, {"GET", "/api/v1/sysop/activity"}} {
		w := site.request(route[0], route[1], "default", token)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "Password change required") {
			t.Errorf("%s %s: %d %s; want 403 Password change required", route[0], route[1], w.Code, w.Body.String())
		}
	}
	if w := site.request("GET", "/api/v1/auth/me", "default", token); w.Code != http.StatusOK {
		t.Errorf("GET /api/v1/auth/me: %d %s; want 200", w.Code, w.Body.String())
	}
	// Another admin of the same tenant is not held back.
	if w := site.request("GET", "/api/v1/sysop/activity", "default", site.token("default", "admin")); w.Code == http.StatusForbidden {
		t.Errorf("admin without the flag refused: %s", w.Body.String())
	}
}
