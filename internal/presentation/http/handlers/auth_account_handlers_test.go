package handlers

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	"github.com/gin-gonic/gin"
	_ "github.com/mattn/go-sqlite3"
	"golang.org/x/crypto/bcrypt"
)

// accountTestSite is the own-account routes behind the real login middleware, over a
// SQLite admins table with the main admin ("admin", password "main-pass-1", checked
// against the tenant's stored hash) and an editor ("editor1", password "editorpass1").
type accountTestSite struct {
	t      *testing.T
	router *gin.Engine
	db     *sql.DB
	auth   *services.AuthService
	ctx    *tenant.Context
}

func newAccountTestSite(t *testing.T) *accountTestSite {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`CREATE TABLE admins (
		id TEXT PRIMARY KEY,
		username TEXT NOT NULL COLLATE NOCASE UNIQUE,
		email TEXT NOT NULL COLLATE NOCASE UNIQUE,
		display_name TEXT,
		role TEXT NOT NULL CHECK (role IN ('admin','editor')),
		is_main INTEGER NOT NULL DEFAULT 0 CHECK (is_main IN (0,1)),
		password_hash TEXT NOT NULL,
		must_change_password INTEGER NOT NULL DEFAULT 0,
		token_version INTEGER NOT NULL DEFAULT 0,
		created_by TEXT,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		changed TIMESTAMP,
		last_login_at TIMESTAMP,
		CHECK (is_main = 0 OR role = 'admin')
	)`); err != nil {
		t.Fatal(err)
	}
	hash := func(password string) string {
		hashed, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
		if err != nil {
			t.Fatal(err)
		}
		return string(hashed)
	}
	if _, err := db.Exec(`INSERT INTO admins (id, username, email, display_name, role, is_main, password_hash) VALUES
		('main-id', 'admin', 'main@example.com', 'Main', 'admin', 1, 'unused'),
		('editor-id', 'editor1', 'editor@example.com', 'Ed', 'editor', 0, ?),
		('other-id', 'editor2', 'taken@example.com', 'Other', 'editor', 0, 'unused')`, hash("editorpass1")); err != nil {
		t.Fatal(err)
	}

	logger := testsupport.QuietLogger(t)
	site := &accountTestSite{
		t:    t,
		db:   db,
		auth: services.NewAuthService(logger, nil, nil),
		ctx: &tenant.Context{
			TenantID: "default",
			Config:   &tenant.Config{TenantID: "default", AdminPasswordHash: hash("main-pass-1"), JWTSecret: "test-jwt-secret-at-least-32-bytes!!"},
			Database: &tenant.Database{Conn: db},
			Status:   "active",
		},
	}
	authHandlers := NewAuthHandlers(site.auth, logger)
	site.router = gin.New()
	api := site.router.Group("/api/v1", func(c *gin.Context) { c.Set("tenant", site.ctx) })
	api.GET("/auth/me", authHandlers.AuthMiddleware(), authHandlers.GetMe)
	api.PUT("/auth/me", authHandlers.AuthMiddleware(), authHandlers.PutMe)
	return site
}

// login returns the session cookie of an account.
func (s *accountTestSite) login(username, password string) *http.Cookie {
	s.t.Helper()
	result := s.auth.AuthenticateAdminUsername(username, password, s.ctx)
	if !result.Success {
		s.t.Fatalf("login %s failed: %s", username, result.Error)
	}
	return &http.Cookie{Name: authCookieName("default", result.Role), Value: result.Token}
}

func (s *accountTestSite) do(method, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	s.t.Helper()
	request := httptest.NewRequest(method, "/api/v1/auth/me", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(cookie)
	recorder := httptest.NewRecorder()
	s.router.ServeHTTP(recorder, request)
	return recorder
}

func (s *accountTestSite) row(id string) (email, displayName string, tokenVersion int) {
	s.t.Helper()
	if err := s.db.QueryRow(`SELECT email, display_name, token_version FROM admins WHERE id = ?`, id).Scan(&email, &displayName, &tokenVersion); err != nil {
		s.t.Fatal(err)
	}
	return
}

// A save that changes only the display name (the form sends the email with it) keeps
// the session.
func TestPutMe_DisplayNameOnly_KeepsSession(t *testing.T) {
	site := newAccountTestSite(t)
	cookie := site.login("editor1", "editorpass1")
	recorder := site.do(http.MethodPut, `{"displayName":"Ed Two","email":"Editor@Example.com","currentPassword":"editorpass1"}`, cookie)
	if recorder.Code != http.StatusOK {
		t.Fatalf("PUT = %d %s", recorder.Code, recorder.Body.String())
	}
	if email, name, tv := site.row("editor-id"); email != "editor@example.com" || name != "Ed Two" || tv != 0 {
		t.Errorf("row = %q %q tv %d; want the name changed and token version 0", email, name, tv)
	}
	if len(recorder.Result().Cookies()) != 0 {
		t.Error("a new cookie was set though the session did not change")
	}
	if me := site.do(http.MethodGet, "", cookie); me.Code != http.StatusOK {
		t.Errorf("GET /me with the same session = %d; want 200", me.Code)
	}
}

// Every account change needs the caller's current password.
func TestPutMe_RequiresCurrentPassword(t *testing.T) {
	site := newAccountTestSite(t)
	cookie := site.login("editor1", "editorpass1")
	for body, want := range map[string]string{
		`{"displayName":"X","email":"editor@example.com"}`:                                 "current password is required",
		`{"displayName":"X","email":"new@example.com","currentPassword":""}`:               "current password is required",
		`{"displayName":"X","email":"new@example.com","currentPassword":"wrong-password"}`: "current password is incorrect",
		`{"displayName":"X","email":"editor@example.com","currentPassword":"main-pass-1"}`: "current password is incorrect",
	} {
		recorder := site.do(http.MethodPut, body, cookie)
		if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), want) {
			t.Errorf("%s = %d %s; want 400 %q", body, recorder.Code, recorder.Body.String(), want)
		}
	}
	if email, name, tv := site.row("editor-id"); email != "editor@example.com" || name != "Ed" || tv != 0 {
		t.Errorf("row = %q %q tv %d; want it unchanged", email, name, tv)
	}
}

func TestPutMe_InvalidEmail_Rejected(t *testing.T) {
	site := newAccountTestSite(t)
	cookie := site.login("editor1", "editorpass1")
	for _, email := range []string{"not an email", "Ed <ed@example.com>", "ed@", ""} {
		recorder := site.do(http.MethodPut, `{"email":"`+email+`","currentPassword":"editorpass1"}`, cookie)
		if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "invalid email address") {
			t.Errorf("email %q = %d %s; want 400 invalid email address", email, recorder.Code, recorder.Body.String())
		}
	}
	recorder := site.do(http.MethodPut, `{"email":"taken@example.com","currentPassword":"editorpass1"}`, cookie)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "email already exists") {
		t.Errorf("taken email = %d %s; want 400 email already exists", recorder.Code, recorder.Body.String())
	}
	if email, _, tv := site.row("editor-id"); email != "editor@example.com" || tv != 0 {
		t.Errorf("row = %q tv %d; want it unchanged", email, tv)
	}
}

// A changed email ends the old session and the answer carries the new one.
func TestPutMe_EmailChange_ReissuesCookie(t *testing.T) {
	site := newAccountTestSite(t)
	cookie := site.login("editor1", "editorpass1")
	recorder := site.do(http.MethodPut, `{"displayName":"Ed","email":" New@Example.com ","currentPassword":"editorpass1"}`, cookie)
	if recorder.Code != http.StatusOK {
		t.Fatalf("PUT = %d %s", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "token") {
		t.Errorf("the answer carries a token: %s", recorder.Body.String())
	}
	if email, _, tv := site.row("editor-id"); email != "new@example.com" || tv != 1 {
		t.Errorf("row = %q tv %d; want new@example.com and token version 1", email, tv)
	}
	if me := site.do(http.MethodGet, "", cookie); me.Code != http.StatusUnauthorized {
		t.Errorf("GET /me with the old session = %d; want 401", me.Code)
	}
	cookies := recorder.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "editor_auth_default" || !cookies[0].HttpOnly {
		t.Fatalf("cookies = %v; want one HttpOnly editor_auth_default", cookies)
	}
	if me := site.do(http.MethodGet, "", cookies[0]); me.Code != http.StatusOK || !strings.Contains(me.Body.String(), "new@example.com") {
		t.Errorf("GET /me with the new session = %d %s; want 200 with the new email", me.Code, me.Body.String())
	}
}

// The main admin's password is the tenant's stored one, and their session does not
// depend on the row's token version.
func TestPutMe_MainAdminUsesTheSitePassword(t *testing.T) {
	site := newAccountTestSite(t)
	cookie := site.login("admin", "main-pass-1")
	if recorder := site.do(http.MethodPut, `{"email":"owner@example.com","currentPassword":"editorpass1"}`, cookie); recorder.Code != http.StatusBadRequest {
		t.Fatalf("wrong password = %d; want 400", recorder.Code)
	}
	recorder := site.do(http.MethodPut, `{"email":"owner@example.com","currentPassword":"main-pass-1"}`, cookie)
	if recorder.Code != http.StatusOK {
		t.Fatalf("PUT = %d %s", recorder.Code, recorder.Body.String())
	}
	cookies := recorder.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "admin_auth_default" {
		t.Fatalf("cookies = %v; want one admin_auth_default", cookies)
	}
	if me := site.do(http.MethodGet, "", cookies[0]); me.Code != http.StatusOK || !strings.Contains(me.Body.String(), "owner@example.com") {
		t.Errorf("GET /me with the new session = %d %s", me.Code, me.Body.String())
	}
}
