package handlers

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/messaging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/gin-gonic/gin"
	_ "github.com/mattn/go-sqlite3"
)

const visitTestTenant = "visit-test"

// visitTestSite is the profile and visit handlers over an in-memory tenant, behind a
// stub middleware that sets the tenant context.
type visitTestSite struct {
	tenantCtx *tenant.Context
	router    *gin.Engine
}

func newVisitTestSite(t *testing.T) *visitTestSite {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	for _, ddl := range []string{
		`CREATE TABLE leads (id TEXT PRIMARY KEY, first_name TEXT NOT NULL, email TEXT NOT NULL UNIQUE, password_hash TEXT NOT NULL, contact_persona TEXT NOT NULL, short_bio TEXT, encrypted_email TEXT, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, changed TIMESTAMP)`,
		`CREATE TABLE fingerprints (id TEXT PRIMARY KEY, lead_id TEXT REFERENCES leads(id), created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE TABLE visits (id TEXT PRIMARY KEY, fingerprint_id TEXT NOT NULL REFERENCES fingerprints(id), campaign_id TEXT, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE TABLE lead_tokens (id TEXT PRIMARY KEY, lead_id TEXT NOT NULL REFERENCES leads(id), purpose TEXT NOT NULL CHECK (purpose IN ('reset')), token_hash TEXT NOT NULL UNIQUE, expires_at TIMESTAMP NOT NULL, used_at TIMESTAMP, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
	} {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}
	logger, err := logging.NewChanneledLogger(&logging.LoggerConfig{
		DefaultLevel:    slog.LevelError,
		ChannelLevels:   make(map[logging.Channel]slog.Level),
		TimestampFormat: time.RFC3339,
	})
	if err != nil {
		t.Fatal(err)
	}
	aesKey, err := security.GenerateSecureKey(64)
	if err != nil {
		t.Fatal(err)
	}
	cacheManager := manager.NewManager(logger)
	cacheManager.InitializeTenant(visitTestTenant)
	tenantCtx := &tenant.Context{
		TenantID: visitTestTenant,
		Config: &tenant.Config{
			TenantID:    visitTestTenant,
			JWTSecret:   "visit-test-jwt-secret",
			AESKey:      aesKey,
			BrandConfig: &types.BrandConfig{SiteURL: "https://example.com"},
		},
		Database:     &tenant.Database{Conn: db, TenantID: visitTestTenant},
		CacheManager: cacheManager,
		Logger:       logger,
	}

	sessionService := services.NewSessionService(services.NewBeliefBroadcastService(cacheManager, nil, nil), logger)
	authService := services.NewAuthService(logger, nil, nil)
	h := NewVisitHandlers(sessionService, authService, messaging.NewSSEBroadcaster(logger), logger)

	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("tenant", tenantCtx); c.Next() })
	router.POST("/api/v1/auth/profile", h.PostProfile)
	router.POST("/api/v1/auth/visit", h.PostVisit)
	router.GET("/api/v1/auth/sse", h.GetSSE)
	router.POST("/api/v1/auth/codeword/forgot", h.PostCodewordForgot)
	router.GET("/api/v1/auth/codeword/token", h.GetCodewordTokenStatus)
	router.POST("/api/v1/auth/codeword/reset", h.PostCodewordReset)
	useFreshLeadLimiter(t)
	return &visitTestSite{tenantCtx: tenantCtx, router: router}
}

func (s *visitTestSite) post(t *testing.T, path string, body map[string]any) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.router.ServeHTTP(w, req)
	var reply map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &reply)
	return w, reply
}

func createProfileBody(email, codeword, session string) map[string]any {
	return map[string]any{
		"firstName":      "Ada",
		"email":          email,
		"codeword":       codeword,
		"contactPersona": "major",
		"sessionId":      session,
		"isUpdate":       false,
	}
}

// A second profile for the same email: 409 with a generic error, and no lead id,
// profile or token in the body.
func TestPostProfileDuplicateEmailReturns409Generic(t *testing.T) {
	site := newVisitTestSite(t)
	if w, _ := site.post(t, "/api/v1/auth/profile", createProfileBody("ada@example.com", "first-codeword", "session-a")); w.Code != http.StatusOK {
		t.Fatalf("first create = %d %s", w.Code, w.Body.String())
	}
	w, reply := site.post(t, "/api/v1/auth/profile", createProfileBody("ada@example.com", "other", "session-b"))
	if w.Code != http.StatusConflict {
		t.Fatalf("duplicate create = %d %s, want 409", w.Code, w.Body.String())
	}
	if reply["error"] != "profile could not be created" || len(reply) != 1 {
		t.Errorf("duplicate body = %s, want only the generic error", w.Body.String())
	}
}

// A codeword sign-in hands back a fast-pass ciphertext made from the codeword it just
// checked (the server keeps no copy).
func TestLeadSignInReturnsFreshEncryptedCode(t *testing.T) {
	site := newVisitTestSite(t)
	if w, _ := site.post(t, "/api/v1/auth/profile", createProfileBody("ada@example.com", "secret-codeword", "session-a")); w.Code != http.StatusOK {
		t.Fatalf("create = %d %s", w.Code, w.Body.String())
	}
	w, reply := site.post(t, "/api/v1/auth/profile", map[string]any{
		"email":     "ada@example.com",
		"codeword":  "secret-codeword",
		"sessionId": "session-b",
		"isUpdate":  true,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("sign-in = %d %s", w.Code, w.Body.String())
	}
	cipher, _ := reply["encryptedCode"].(string)
	plain, err := security.Decrypt(cipher, site.tenantCtx.Config.AESKey)
	if err != nil || plain != "secret-codeword" {
		t.Fatalf("encryptedCode decrypts to %q, %v", plain, err)
	}
	if w, _ := site.post(t, "/api/v1/auth/profile", map[string]any{
		"email": "ada@example.com", "codeword": "wrong", "sessionId": "session-c", "isUpdate": true,
	}); w.Code != http.StatusUnauthorized {
		t.Errorf("wrong codeword = %d, want 401", w.Code)
	}
}

// A malformed session id is refused before any visit work.
func TestPostVisitRejectsMalformedSessionID(t *testing.T) {
	site := newVisitTestSite(t)
	for _, id := range []string{`bad"id`, "bad\nid", "a/b"} {
		if w, _ := site.post(t, "/api/v1/auth/visit", map[string]any{"sessionId": id}); w.Code != http.StatusBadRequest {
			t.Errorf("sessionId %q = %d, want 400", id, w.Code)
		}
	}
	if w, reply := site.post(t, "/api/v1/auth/visit", map[string]any{}); w.Code != http.StatusOK || reply["fingerprintToken"] == "" {
		t.Errorf("new visit = %d %v", w.Code, reply)
	}
}

// useFreshLeadLimiter gives the test its own lead limiter.
func useFreshLeadLimiter(t *testing.T) {
	t.Helper()
	previous := leadLimiter
	leadLimiter = newAttemptLimiter(10, 15*time.Minute, 10000)
	t.Cleanup(func() { leadLimiter = previous })
}
