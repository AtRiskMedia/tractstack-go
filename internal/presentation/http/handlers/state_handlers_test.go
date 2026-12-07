package handlers

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/messaging"
)

// The event a page sends as it closes carries no custom headers: the session and the page
// come from the form. A header wins over the form field, and a request with neither is
// refused.
func TestPostStateFormFallback(t *testing.T) {
	site := newVisitTestSite(t)
	if _, err := site.tenantCtx.Database.Conn.Exec(`CREATE TABLE actions (id TEXT PRIMARY KEY, object_id TEXT NOT NULL, object_type TEXT NOT NULL, duration INTEGER, visit_id TEXT NOT NULL, fingerprint_id TEXT NOT NULL, verb TEXT NOT NULL, created_at TIMESTAMP NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	broadcast := services.NewBeliefBroadcastService(site.tenantCtx.CacheManager, nil, nil)
	processor := services.NewEventProcessingService(broadcast, services.NewBeliefEvaluationService(), site.tenantCtx.Logger)
	h := NewStateHandlers(processor, messaging.NewSSEBroadcaster(site.tenantCtx.Logger), site.tenantCtx.Logger)
	site.router.POST("/api/v1/state", h.PostState)

	visitor := map[string]string{}
	for _, session := range []string{"session-form", "session-header"} {
		_, reply := site.post(t, "/api/v1/auth/visit", map[string]any{"sessionId": session})
		visitor[session], _ = reply["fingerprint"].(string)
	}

	send := func(pane, formSession, headerSession string) int {
		t.Helper()
		form := url.Values{"beliefId": {pane}, "beliefType": {"Pane"}, "beliefValue": {"READ"}, "duration": {"43000"}, "storyfragmentId": {"sf-1"}}
		if formSession != "" {
			form.Set("sessionId", formSession)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/state?tenantId="+visitTestTenant, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=UTF-8")
		if headerSession != "" {
			req.Header.Set("X-TractStack-Session-ID", headerSession)
		}
		w := httptest.NewRecorder()
		site.router.ServeHTTP(w, req)
		return w.Code
	}
	stored := func(pane string) (fingerprint string, duration int) {
		_ = site.tenantCtx.Database.Conn.QueryRow(`SELECT fingerprint_id, duration FROM actions WHERE object_id = ? AND verb = 'READ'`, pane).Scan(&fingerprint, &duration)
		return fingerprint, duration
	}

	if code := send("pane-form", "session-form", ""); code != http.StatusOK {
		t.Fatalf("form only = %d", code)
	}
	if fingerprint, duration := stored("pane-form"); fingerprint != visitor["session-form"] || duration != 43000 {
		t.Errorf("form only stored %q, %d; want the form session's visitor and 43000", fingerprint, duration)
	}
	if code := send("pane-both", "session-form", "session-header"); code != http.StatusOK {
		t.Fatalf("header and form = %d", code)
	}
	if fingerprint, _ := stored("pane-both"); fingerprint != visitor["session-header"] {
		t.Errorf("header and form stored %q, want the header session's visitor", fingerprint)
	}
	if code := send("pane-none", "", ""); code != http.StatusBadRequest {
		t.Errorf("no session = %d, want 400", code)
	}
}
