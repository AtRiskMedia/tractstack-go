//go:build fts5

package middleware

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

// After a restart nothing is in memory. A request carrying the visitor's session id and
// signed fingerprint cookie gets the session back together with the visitor's stored
// beliefs, a known lead or not; an unsigned cookie restores nothing.
func TestTenantMiddlewareRestoresSessionWithBeliefState(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previous := pkgconfig.BackendPath
	pkgconfig.BackendPath = t.TempDir()
	t.Cleanup(func() { pkgconfig.BackendPath = previous })
	previousMultiTenant := pkgconfig.EnableMultiTenant
	pkgconfig.EnableMultiTenant = false
	t.Cleanup(func() { pkgconfig.EnableMultiTenant = previousMultiTenant })

	write := func(rel, content string) {
		path := filepath.Join(pkgconfig.BackendPath, "config", rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("t8k/tenants.json", `{"tenants":{"default":{"tenantId":"default","domains":["*"],"status":"active"}}}`)
	write("default/env.json", `{"JWT_SECRET":"test-secret-for-the-fingerprint-cookie"}`)
	write("default/brand.json", `{"ADMIN_EMAIL":"admin@example.com"}`)

	logger, err := logging.NewChanneledLogger(&logging.LoggerConfig{
		DefaultLevel:    slog.LevelError,
		ChannelLevels:   make(map[logging.Channel]slog.Level),
		TimestampFormat: time.RFC3339,
	})
	if err != nil {
		t.Fatal(err)
	}
	manager, err := tenant.NewManager(logger)
	if err != nil {
		t.Fatal(err)
	}
	manager.RunStartupMigrations()

	var tenantCtx *tenant.Context
	router := gin.New()
	router.Use(TenantMiddleware(manager))
	router.GET("/api/v1/health", func(c *gin.Context) {
		tenantCtx, _ = GetTenantContext(c)
		c.Status(http.StatusOK)
	})
	serve := func(sessionID, fingerprintCookie string) {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
		req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) Firefox/140.0")
		req.Header.Set("X-Tenant-ID", "default")
		if sessionID != "" {
			req.AddCookie(&http.Cookie{Name: "tractstack_session_id", Value: sessionID})
			req.AddCookie(&http.Cookie{Name: "tractstack_fingerprint", Value: fingerprintCookie})
		}
		router.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("request = %d: %s", w.Code, w.Body.String())
		}
	}

	serve("", "")
	if tenantCtx == nil || tenantCtx.Database == nil {
		t.Fatal("no tenant context")
	}
	t.Cleanup(func() { _ = tenantCtx.Database.Conn.Close() })
	// The cookie verifier accepts only ULID fingerprint ids.
	fpAnon, fpLead := security.GenerateULID(), security.GenerateULID()
	for _, statement := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO leads (id, first_name, email, password_hash, contact_persona) VALUES ('lead-1', 'Lee', 'lee@example.com', 'x', 'major')`, nil},
		{`INSERT INTO fingerprints (id) VALUES (?)`, []any{fpAnon}},
		{`INSERT INTO fingerprints (id, lead_id) VALUES (?, 'lead-1')`, []any{fpLead}},
		{`INSERT INTO visits (id, fingerprint_id, created_at) VALUES ('visit-old', ?, '2026-12-01 10:00:00'), ('visit-new', ?, '2026-12-02 10:00:00'), ('visit-lead', ?, '2026-12-02 10:00:00')`, []any{fpAnon, fpAnon, fpLead}},
		{`INSERT INTO beliefs (id, title, slug, scale) VALUES ('b1', 'Persona', 'Persona', 'custom')`, nil},
		{`INSERT INTO heldbeliefs (id, belief_id, fingerprint_id, verb, object, updated_at) VALUES ('h1', 'b1', ?, 'IDENTIFY_AS', 'Lead', '2026-12-02 10:00:00'), ('h2', 'b1', ?, 'IDENTIFY_AS', 'Lead', '2026-12-02 10:00:00')`, []any{fpLead, fpAnon}},
	} {
		if _, err := tenantCtx.Database.Conn.Exec(statement.query, statement.args...); err != nil {
			t.Fatalf("%s: %v", statement.query, err)
		}
	}
	sign := func(fingerprintID string) string {
		return security.SignFingerprint("default", fingerprintID, tenantCtx.Config.JWTSecret)
	}
	cache := tenantCtx.CacheManager

	// An unsigned fingerprint id restores nothing.
	serve("01SESSIONUNSIGNED0000000000", fpAnon)
	if _, ok := cache.GetSession("default", "01SESSIONUNSIGNED0000000000"); ok {
		t.Fatal("an unsigned fingerprint cookie restored a session")
	}

	// An anonymous visitor: session, latest visit, and the stored beliefs.
	serve("01SESSIONANON00000000000000", sign(fpAnon))
	session, ok := cache.GetSession("default", "01SESSIONANON00000000000000")
	if !ok || session.FingerprintID != fpAnon || session.VisitID != "visit-new" || session.LeadID != nil {
		t.Fatalf("restored anonymous session = %+v, %v", session, ok)
	}
	state, ok := cache.GetFingerprintState("default", fpAnon)
	if !ok {
		t.Fatal("the restored anonymous session has no belief state")
	}
	if len(state.HeldBeliefs["Persona"]) != 1 || state.HeldBeliefs["Persona"][0] != "Lead" {
		t.Fatalf("an anonymous visitor's restored beliefs = %v, want Persona = Lead", state.HeldBeliefs)
	}

	// A known lead: the session carries the lead and the stored beliefs come back.
	serve("01SESSIONLEAD00000000000000", sign(fpLead))
	session, ok = cache.GetSession("default", "01SESSIONLEAD00000000000000")
	if !ok || session.LeadID == nil || *session.LeadID != "lead-1" {
		t.Fatalf("restored lead session = %+v, %v", session, ok)
	}
	state, ok = cache.GetFingerprintState("default", fpLead)
	if !ok || len(state.HeldBeliefs["Persona"]) != 1 || state.HeldBeliefs["Persona"][0] != "Lead" {
		t.Fatalf("a lead's restored belief state = %+v, %v; want Persona = Lead", state, ok)
	}
}
