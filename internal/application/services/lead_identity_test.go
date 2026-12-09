package services

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

const leadTestTenant = "lead-test"

// leadTestDDL is the visitor part of table_creator.go's schema (leads, fingerprints,
// visits, lead_tokens), plus the outbox, for tests that build their schema by hand.
var leadTestDDL = []string{
	`CREATE TABLE IF NOT EXISTS leads (id TEXT PRIMARY KEY, first_name TEXT NOT NULL, email TEXT NOT NULL UNIQUE, password_hash TEXT NOT NULL, contact_persona TEXT NOT NULL, short_bio TEXT, encrypted_email TEXT, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, changed TIMESTAMP)`,
	`CREATE TABLE IF NOT EXISTS fingerprints (id TEXT PRIMARY KEY, lead_id TEXT REFERENCES leads(id), created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
	`CREATE TABLE IF NOT EXISTS visits (id TEXT PRIMARY KEY, fingerprint_id TEXT NOT NULL REFERENCES fingerprints(id), campaign_id TEXT, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
	`CREATE TABLE IF NOT EXISTS lead_tokens (id TEXT PRIMARY KEY, lead_id TEXT NOT NULL REFERENCES leads(id), purpose TEXT NOT NULL CHECK (purpose IN ('reset')), token_hash TEXT NOT NULL UNIQUE, expires_at TIMESTAMP NOT NULL, used_at TIMESTAMP, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
	testEmailOutboxDDL,
}

type leadTestSite struct {
	tenantCtx *tenant.Context
	auth      *AuthService
	sessions  *SessionService
	outbox    *testOutbox
}

// setupLeadTest is an in-memory tenant (one connection) with a JWT secret, an AES key,
// a site URL (so a link base exists) and a real cache manager.
func setupLeadTest(t *testing.T) *leadTestSite {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	for _, ddl := range leadTestDDL {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}

	logger, err := logging.NewChanneledLogger(&logging.LoggerConfig{
		OutputToFile:    false,
		OutputToConsole: false,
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
	cacheManager.InitializeTenant(leadTestTenant)

	tenantCtx := &tenant.Context{
		TenantID: leadTestTenant,
		Config: &tenant.Config{
			TenantID:    leadTestTenant,
			JWTSecret:   "lead-test-jwt-secret",
			AESKey:      aesKey,
			BrandConfig: &types.BrandConfig{SiteURL: "https://example.com"},
		},
		Database:     &tenant.Database{Conn: db, TenantID: leadTestTenant},
		CacheManager: cacheManager,
		Logger:       logger,
	}
	worker := NewEmailWorker(nil, nil, nil, logger)
	return &leadTestSite{
		tenantCtx: tenantCtx,
		auth:      NewAuthService(logger, worker, nil),
		sessions:  NewSessionService(NewBeliefBroadcastService(cacheManager, nil, nil), logger),
		outbox:    &testOutbox{tenantCtx: tenantCtx, seen: map[string]bool{}},
	}
}

func (s *leadTestSite) createLead(t *testing.T, email, codeword string) *CreateLeadResult {
	t.Helper()
	result, err := s.auth.CreateLead("Ada", email, codeword, "major", "", s.tenantCtx)
	if err != nil {
		t.Fatalf("CreateLead(%s): %v", email, err)
	}
	return result
}

// visitJSON runs a visit and returns the reply as the client sees it.
func (s *leadTestSite) visitJSON(t *testing.T, body string) map[string]any {
	t.Helper()
	var req VisitRequest
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatal(err)
	}
	result := s.sessions.ProcessVisitRequest(&req, "sf-1", s.tenantCtx)
	if !result.Success {
		t.Fatalf("visit failed: %s", result.Error)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		t.Fatal(err)
	}
	return reply
}

func assertNoProfileKeys(t *testing.T, reply map[string]any) {
	t.Helper()
	for _, key := range []string{"profile", "token", "hasProfile"} {
		if _, ok := reply[key]; ok {
			t.Errorf("visit reply has %q: %v", key, reply)
		}
	}
}

// A cached session that belongs to a lead: the visit reply carries no profile, no
// token and no hasProfile, and does carry the signed fingerprint.
func TestVisitExistingLeadSessionReturnsNoProfile(t *testing.T) {
	site := setupLeadTest(t)
	lead := site.createLead(t, "ada@example.com", "secret-codeword")
	session, err := site.sessions.HandleProfileSession(site.tenantCtx, lead.Profile, "lead-session-1")
	if err != nil {
		t.Fatal(err)
	}

	reply := site.visitJSON(t, `{"sessionId":"lead-session-1"}`)
	assertNoProfileKeys(t, reply)
	if reply["fingerprint"] != session.Fingerprint {
		t.Errorf("fingerprint = %v, want the lead session's %s", reply["fingerprint"], session.Fingerprint)
	}
	token, _ := reply["fingerprintToken"].(string)
	id, ok := security.VerifyFingerprintToken(leadTestTenant, token, site.tenantCtx.Config.JWTSecret)
	if !ok || id != session.Fingerprint {
		t.Errorf("fingerprintToken %q does not verify to %s", token, session.Fingerprint)
	}
}

// The old clone key and encrypted credentials are ignored: the caller gets a new,
// anonymous fingerprint, never the lead's.
func TestVisitIgnoresCloneAndEncryptedFields(t *testing.T) {
	site := setupLeadTest(t)
	lead := site.createLead(t, "ada@example.com", "secret-codeword")
	session, err := site.sessions.HandleProfileSession(site.tenantCtx, lead.Profile, "lead-session-1")
	if err != nil {
		t.Fatal(err)
	}

	body := `{"sessionId":"stranger-session","tractstack_session_id":"lead-session-1","encryptedEmail":"` +
		lead.EncryptedEmail + `","encryptedCode":"` + lead.EncryptedCode + `","fingerprintId":"` + session.Fingerprint + `"}`
	reply := site.visitJSON(t, body)
	assertNoProfileKeys(t, reply)
	if reply["fingerprint"] == session.Fingerprint {
		t.Fatalf("stranger got the lead's fingerprint %s", session.Fingerprint)
	}
	stranger, ok := site.tenantCtx.CacheManager.GetSession(leadTestTenant, "stranger-session")
	if !ok {
		t.Fatal("stranger session not cached")
	}
	if stranger.LeadID != nil {
		t.Errorf("stranger session bound to lead %s", *stranger.LeadID)
	}
}

func TestCreateLeadDuplicateReturnsErrLeadExists(t *testing.T) {
	site := setupLeadTest(t)
	site.createLead(t, "ada@example.com", "secret-codeword")
	result, err := site.auth.CreateLead("Eve", "ada@example.com", "other", "major", "", site.tenantCtx)
	if !errors.Is(err, ErrLeadExists) || result != nil {
		t.Fatalf("duplicate create = %v, %v; want nil, ErrLeadExists", result, err)
	}
	var count int
	if err := site.tenantCtx.Database.Conn.QueryRow(`SELECT COUNT(*) FROM leads`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Errorf("%d leads, want 1", count)
	}
}

// Creating a profile queues no email, although the tenant has a link base and the
// service has an email worker.
func TestCreateLeadEnqueuesNoEmail(t *testing.T) {
	site := setupLeadTest(t)
	if TenantSiteBase(site.tenantCtx) == "" {
		t.Fatal("test tenant has no link base; the check would prove nothing")
	}
	site.createLead(t, "ada@example.com", "secret-codeword")
	if queued := site.outbox.unseen(t); len(queued) != 0 {
		t.Fatalf("queued %d emails on create: %+v", len(queued), queued)
	}
}

// The shipped lead-activation template with a first name holding a link, an image and
// a template action: the mail shows them as text, and the action is not run.
func TestParseEmailBlocksEscapesDataValues(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(recipeTestRepoRoot, "pkg", "emails", "system", "lead-activation.json"))
	if err != nil {
		t.Fatal(err)
	}
	var tmpl EmailTemplate
	if err := json.Unmarshal(raw, &tmpl); err != nil {
		t.Fatal(err)
	}
	data := map[string]any{
		"FirstName":     `<a href="https://evil.example/phish">Ada</a><img src="https://evil.example/pixel.png">{{.ActivationURL}}`,
		"ActivationURL": "https://example.com/activate?token=SECRET-TOKEN",
	}
	_, html, err := NewEmailTemplateService(nil, nil).Compile(&tmpl, data, nil, "https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, `href="https://evil.example`) || strings.Contains(html, "<img") {
		t.Errorf("markup from the name reached the email:\n%s", html)
	}
	if n := strings.Count(html, "SECRET-TOKEN"); n != 1 {
		t.Errorf("activation URL appears %d times, want once (the button only):\n%s", n, html)
	}
	if !strings.Contains(html, "&lt;a href=") {
		t.Errorf("the name is not shown as text:\n%s", html)
	}
}

// Booking emails send their service and pickup lists as plain text, one line each: the
// renderer escapes every value and turns each line break into <br>, so a list shows one
// item per line and a title with & or < shows as written.
func TestParseEmailBlocksDataLineBreaks(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(recipeTestRepoRoot, "pkg", "emails", "bookings", "booking-confirmed.json"))
	if err != nil {
		t.Fatal(err)
	}
	var tmpl EmailTemplate
	if err := json.Unmarshal(raw, &tmpl); err != nil {
		t.Fatal(err)
	}
	data := map[string]any{
		"LeadName":                "Ada",
		"BookingForDisplayString": "Jan 2, 2027 3:04 PM",
		"ShopifyOrderID":          "1001",
		"ServicesDisplay":         "Services:\n- Consult & Co\n- <b>Follow-up</b>",
		"PickupProductsDisplay":   "Local pickup:\r\n- Book & Mug",
	}
	_, html, err := NewEmailTemplateService(nil, nil).Compile(&tmpl, data, nil, "https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Services:<br>- Consult &amp; Co<br>- &lt;b&gt;Follow-up&lt;/b&gt;",
		"Local pickup:<br>- Book &amp; Mug",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("email lacks %q:\n%s", want, html)
		}
	}
	if strings.Contains(html, "&lt;br&gt;") || strings.Contains(html, "&amp;amp;") {
		t.Errorf("a line break or ampersand was escaped twice:\n%s", html)
	}
}
