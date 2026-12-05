package handlers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/user"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

// statusReachedService marks a request that got past the lead proof into the booking
// service (nil here, so it panics; the recovery answers this code).
const statusReachedService = 599

// The hold needs a profile token whose leadId is the body's: 401 without one, for an
// admin token or a bad signature; 403 for another lead's token; a matching token, in
// either shape, reaches the service.
func TestHoldLeadProof(t *testing.T) {
	site := newVisitTestSite(t)
	secret := site.tenantCtx.Config.JWTSecret
	h := NewBookingHandlers(nil, site.tenantCtx.Logger)
	router := gin.New()
	router.Use(gin.CustomRecovery(func(c *gin.Context, _ any) { c.AbortWithStatus(statusReachedService) }))
	router.Use(func(c *gin.Context) { c.Set("tenant", site.tenantCtx); c.Next() })
	router.POST("/api/v1/bookings/hold", h.HandleHoldSlot)

	sign := func(claims jwt.MapClaims) string {
		claims["exp"] = time.Now().Add(time.Hour).Unix()
		token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	mapShape, err := security.GenerateProfileToken(profileFor("lead-a"), secret, site.tenantCtx.Config.AESKey)
	if err != nil {
		t.Fatal(err)
	}
	flatShape := sign(jwt.MapClaims{"leadId": "lead-a", "type": "profile"})
	admin := sign(jwt.MapClaims{"type": "admin_auth", "role": "admin", "sub": "x", "leadId": "lead-a"})
	otherLead := sign(jwt.MapClaims{"leadId": "lead-b", "type": "profile"})

	hold := func(authorization string) int {
		body, _ := json.Marshal(map[string]any{
			"traceId": security.GenerateULID(), "resourceIds": []string{"x"}, "leadId": "lead-a",
			"startTime": time.Now().Add(time.Hour), "endTime": time.Now().Add(2 * time.Hour), "appointmentMode": "IN_PERSON",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/bookings/hold", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Code
	}
	cases := []struct {
		name, authorization string
		want                int
	}{
		{"no token", "", http.StatusUnauthorized},
		{"not a bearer", mapShape, http.StatusUnauthorized},
		{"bad signature", "Bearer " + mapShape + "x", http.StatusUnauthorized},
		{"admin token", "Bearer " + admin, http.StatusUnauthorized},
		{"other lead", "Bearer " + otherLead, http.StatusForbidden},
		{"matching map-shaped token", "Bearer " + mapShape, statusReachedService},
		{"matching codeword sign-in token", "Bearer " + flatShape, statusReachedService},
	}
	for _, tc := range cases {
		if got := hold(tc.authorization); got != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, got, tc.want)
		}
	}
}

// The codeword sign-in is limited per email: after 10 failures the eleventh attempt
// (in any letter case, even with the right codeword) gets 429 with Retry-After; a
// success clears the count.
func TestLeadSignInLimitPerEmail(t *testing.T) {
	site := newVisitTestSite(t)
	for _, email := range []string{"ada@example.com", "bob@example.com"} {
		if w, _ := site.post(t, "/api/v1/auth/profile", createProfileBody(email, "right-codeword", "s-"+email[:3])); w.Code != http.StatusOK {
			t.Fatalf("create %s = %d", email, w.Code)
		}
	}
	signIn := func(email, codeword string) *httptest.ResponseRecorder {
		w, _ := site.post(t, "/api/v1/auth/profile", map[string]any{"email": email, "codeword": codeword, "sessionId": "sign-in", "isUpdate": true})
		return w
	}

	// A success clears earlier failures.
	for range 9 {
		signIn("bob@example.com", "wrong")
	}
	if w := signIn("bob@example.com", "right-codeword"); w.Code != http.StatusOK {
		t.Fatalf("bob right codeword = %d", w.Code)
	}
	if w := signIn("bob@example.com", "wrong"); w.Code != http.StatusUnauthorized {
		t.Fatalf("bob after a success = %d, want 401 (count cleared)", w.Code)
	}

	for i := range 10 {
		if w := signIn("ada@example.com", "wrong"); w.Code != http.StatusUnauthorized {
			t.Fatalf("failure %d = %d, want 401", i+1, w.Code)
		}
	}
	w := signIn("ADA@example.com", "right-codeword")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Fatalf("eleventh attempt (case variant, right codeword) = %d, Retry-After %q; want 429 with Retry-After", w.Code, w.Header().Get("Retry-After"))
	}
}

func TestSSELimiterPerTenant(t *testing.T) {
	limiter := newSSELimiter(func() int { return 3 })
	for i := range 3 {
		if _, ok := limiter.Acquire("tenant-a"); !ok {
			t.Fatalf("acquire %d refused", i+1)
		}
	}
	if _, ok := limiter.Acquire("tenant-a"); ok {
		t.Fatal("fourth stream for tenant-a accepted")
	}
	if _, ok := limiter.Acquire("tenant-b"); !ok {
		t.Fatal("tenant-b refused while tenant-a is full")
	}
}

// 200 concurrent acquires against a cap of 50 for one tenant: the count never passes 50.
func TestSSELimiterNeverExceeded(t *testing.T) {
	limiter := newSSELimiter(func() int { return 50 })
	var open, peak, granted atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 200 {
		wg.Go(func() {
			<-start
			release, ok := limiter.Acquire("tenant-a")
			if !ok {
				return
			}
			granted.Add(1)
			n := open.Add(1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			time.Sleep(time.Millisecond)
			open.Add(-1)
			release()
		})
	}
	close(start)
	wg.Wait()
	if peak.Load() > 50 {
		t.Fatalf("peak %d open streams, cap 50", peak.Load())
	}
	if limiter.Count("tenant-a") != 0 {
		t.Fatalf("count %d after every release", limiter.Count("tenant-a"))
	}
	if granted.Load() < 50 {
		t.Fatalf("only %d granted", granted.Load())
	}
}

func TestSSELimiterReleaseFrees(t *testing.T) {
	limiter := newSSELimiter(func() int { return 1 })
	release, ok := limiter.Acquire("tenant-a")
	if !ok {
		t.Fatal("first acquire refused")
	}
	if _, ok := limiter.Acquire("tenant-a"); ok {
		t.Fatal("over the cap")
	}
	release()
	release() // a second call frees nothing more
	if limiter.Count("tenant-a") != 0 {
		t.Fatalf("count %d after release", limiter.Count("tenant-a"))
	}
	if _, ok := limiter.Acquire("tenant-a"); !ok {
		t.Fatal("slot not freed")
	}
	if limiter.Count("tenant-a") != 1 {
		t.Fatalf("count %d, want 1", limiter.Count("tenant-a"))
	}
}

func (s *visitTestSite) sse(t *testing.T, sessionID string, hold time.Duration) *httptest.ResponseRecorder {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), hold)
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/sse?sessionId="+url.QueryEscape(sessionID)+"&storyfragmentId=sf-1", nil).WithContext(ctx)
	req.Header.Set("Origin", "http://localhost:4321")
	w := httptest.NewRecorder()
	s.router.ServeHTTP(w, req)
	return w
}

// An unknown session gets 404 and a malformed one 400, before any stream slot is taken.
func TestGetSSERejectsUnknownSession(t *testing.T) {
	site := newVisitTestSite(t)
	if w := site.sse(t, "never-seen-session", time.Second); w.Code != http.StatusNotFound {
		t.Errorf("unknown session = %d, want 404", w.Code)
	}
	if w := site.sse(t, `bad"id`, time.Second); w.Code != http.StatusBadRequest {
		t.Errorf("malformed session = %d, want 400", w.Code)
	}
	if n := sseStreams.Count(visitTestTenant); n != 0 {
		t.Errorf("%d stream slots taken by refused requests", n)
	}
}

// A stream for a known session sets no wildcard ACAO (the CORS middleware answers
// allowed origins), writes the session id as JSON, and frees its slot when it ends.
func TestGetSSENoWildcardOrigin(t *testing.T) {
	site := newVisitTestSite(t)
	if w, reply := site.post(t, "/api/v1/auth/visit", map[string]any{"sessionId": "known-session"}); w.Code != http.StatusOK {
		t.Fatalf("visit = %d %v", w.Code, reply)
	}
	w := site.sse(t, "known-session", 200*time.Millisecond)
	if w.Code != http.StatusOK {
		t.Fatalf("stream = %d %s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("Access-Control-Allow-Origin = %q, want none from the handler", got)
	}
	if !strings.Contains(w.Body.String(), `event: connected`) || !strings.Contains(w.Body.String(), `"sessionId":"known-session"`) {
		t.Errorf("stream body %q", w.Body.String())
	}
	if n := sseStreams.Count(visitTestTenant); n != 0 {
		t.Errorf("%d stream slots still taken after the stream ended", n)
	}
}

// The reset routes: an unknown token is refused (400 on reset, valid:false on the
// check) and counted; after 10 refusals the next gets 429. A good token resets the
// codeword and answers as a sign-in.
func TestCodewordResetLimiter(t *testing.T) {
	site := newVisitTestSite(t)
	for i := range 10 {
		w, reply := site.post(t, "/api/v1/auth/codeword/reset", map[string]any{"token": "guess", "codeword": "x", "sessionId": "s1"})
		if w.Code != http.StatusBadRequest || reply["success"] != false {
			t.Fatalf("refusal %d = %d %v", i+1, w.Code, reply)
		}
	}
	if w, _ := site.post(t, "/api/v1/auth/codeword/reset", map[string]any{"token": "guess", "codeword": "x", "sessionId": "s1"}); w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Fatalf("eleventh reset = %d, want 429 with Retry-After", w.Code)
	}

	for range 10 {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/codeword/token?token=other-guess", nil)
		w := httptest.NewRecorder()
		site.router.ServeHTTP(w, req)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"valid":false`) {
			t.Fatalf("token check = %d %s", w.Code, w.Body.String())
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/codeword/token?token=other-guess", nil)
	w := httptest.NewRecorder()
	site.router.ServeHTTP(w, req)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("eleventh token check = %d, want 429", w.Code)
	}

	// Forgot counts every request and always answers 200.
	for range 11 {
		if w, reply := site.post(t, "/api/v1/auth/codeword/forgot", map[string]any{"email": "Ada@Example.com"}); w.Code != http.StatusOK || reply["success"] != true {
			t.Fatalf("forgot = %d %v", w.Code, reply)
		}
	}
	if ok, _ := leadLimiter.Check(visitTestTenant, "192.0.2.1", "ada@example.com"); ok {
		t.Error("forgot requests were not counted")
	}
}

// A good reset token answers as a codeword sign-in: profile, token, fast-pass copy.
func TestCodewordResetSignsIn(t *testing.T) {
	site := newVisitTestSite(t)
	if w, _ := site.post(t, "/api/v1/auth/profile", createProfileBody("ada@example.com", "old-codeword", "s0")); w.Code != http.StatusOK {
		t.Fatalf("create = %d", w.Code)
	}
	lead, err := site.tenantCtx.LeadRepo().FindByEmail("ada@example.com")
	if err != nil || lead == nil {
		t.Fatal(err)
	}
	raw := "test-reset-token"
	if err := site.tenantCtx.LeadTokenRepo().Store(testLeadToken(lead.ID, raw)); err != nil {
		t.Fatal(err)
	}
	w, reply := site.post(t, "/api/v1/auth/codeword/reset", map[string]any{"token": raw, "codeword": "new-codeword", "sessionId": "reset-session"})
	if w.Code != http.StatusOK || reply["success"] != true || reply["token"] == "" {
		t.Fatalf("reset = %d %v", w.Code, reply)
	}
	plain, err := security.Decrypt(reply["encryptedCode"].(string), site.tenantCtx.Config.AESKey)
	if err != nil || plain != "new-codeword" {
		t.Errorf("encryptedCode decrypts to %q, %v", plain, err)
	}
	if session, ok := site.tenantCtx.CacheManager.GetSession(visitTestTenant, "reset-session"); !ok || session.LeadID == nil || *session.LeadID != lead.ID {
		t.Errorf("reset session not bound to the lead: %+v", session)
	}
	if w, _ := site.post(t, "/api/v1/auth/profile", map[string]any{"email": "ada@example.com", "codeword": "old-codeword", "sessionId": "s2", "isUpdate": true}); w.Code != http.StatusUnauthorized {
		t.Errorf("old codeword after reset = %d, want 401", w.Code)
	}
}

func profileFor(leadID string) *user.Profile {
	return &user.Profile{LeadID: leadID, Firstname: "Ada", Email: "ada@example.com", ContactPersona: "major"}
}

// testLeadToken is an unused reset token for the lead, valid for an hour.
func testLeadToken(leadID, raw string) *user.LeadToken {
	sum := sha256.Sum256([]byte(raw))
	now := time.Now().UTC()
	return &user.LeadToken{
		ID: security.GenerateULID(), LeadID: leadID, Purpose: "reset",
		TokenHash: hex.EncodeToString(sum[:]), ExpiresAt: now.Add(time.Hour), CreatedAt: now,
	}
}

// GetSSE takes its slot from the per-tenant limiter: over the cap a known session gets
// 429, and an open stream counts against the cap while it lasts.
func TestGetSSERefusesOverTenantCap(t *testing.T) {
	site := newVisitTestSite(t)
	previous := sseStreams
	sseStreams = newSSELimiter(func() int { return 1 })
	t.Cleanup(func() { sseStreams = previous })
	if w, _ := site.post(t, "/api/v1/auth/visit", map[string]any{"sessionId": "known-session"}); w.Code != http.StatusOK {
		t.Fatalf("visit = %d", w.Code)
	}

	done := make(chan *httptest.ResponseRecorder)
	go func() { done <- site.sse(t, "known-session", 500*time.Millisecond) }()
	deadline := time.Now().Add(time.Second)
	for sseStreams.Count(visitTestTenant) != 1 {
		if time.Now().After(deadline) {
			t.Fatal("the open stream took no slot")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if w := site.sse(t, "known-session", time.Second); w.Code != http.StatusTooManyRequests {
		t.Errorf("second stream over a cap of 1 = %d, want 429", w.Code)
	}
	if w := <-done; w.Code != http.StatusOK {
		t.Errorf("first stream = %d", w.Code)
	}
	if n := sseStreams.Count(visitTestTenant); n != 0 {
		t.Errorf("%d slots after the stream ended", n)
	}
}
