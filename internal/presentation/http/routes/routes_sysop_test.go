package routes

import (
	"bufio"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/container"
	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/messaging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/gorilla/websocket"
)

// createAdminsTable creates the admins table the way the schema does.
func createAdminsTable(t *testing.T, db *sql.DB) {
	t.Helper()
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS admins (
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
	)`)
	if err != nil {
		t.Fatal(err)
	}
}

// insertAdmin adds an account; id doubles as username and email local part.
func insertAdmin(t *testing.T, db *sql.DB, id, role string, isMain bool) {
	t.Helper()
	main := 0
	if isMain {
		main = 1
	}
	_, err := db.Exec(`INSERT INTO admins (id, username, email, role, is_main, password_hash)
		VALUES (?, ?, ?, ?, ?, 'unused')`, id, id, id+"@example.com", role, main)
	if err != nil {
		t.Fatal(err)
	}
}

// signAdminToken mints a StoryKeep login token for an account added by insertAdmin, with
// the token version Go expects: token_version 0, or for the main admin the first 16 hex
// of sha256 of the tenant's admin password hash, which these tests leave empty.
func signAdminToken(t *testing.T, secret, tenantID, sub, role string, isMain bool) string {
	t.Helper()
	tv := "0"
	if isMain {
		sum := sha256.Sum256([]byte(""))
		tv = hex.EncodeToString(sum[:])[:16]
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"type":     "admin_auth",
		"tenantId": tenantID,
		"role":     role,
		"sub":      sub,
		"tv":       tv,
		"exp":      time.Now().Add(time.Hour).Unix(),
	}).SignedString([]byte(secret))
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// loginCookieName is the session cookie StoryKeep holds for a tenant. The tests send
// every account's token in it; Go judges the role by the token, not the name.
func loginCookieName(tenantID string) string {
	return "admin_auth_" + tenantID
}

// sysopTestSite is the full router with active tenants on disk, each with a SQLite
// database holding four accounts: "<tenant>-main" (main admin), "<tenant>-admin",
// "<tenant>-editor" and "<tenant>-mustchange" (an admin who must change their password).
type sysopTestSite struct {
	t      *testing.T
	router *gin.Engine
	cm     interface {
		InitializeTenant(string)
		SetSession(string, *types.SessionData)
	}
}

func newSysOpTestSite(t *testing.T, multiTenant bool, tenantIDs ...string) *sysopTestSite {
	t.Helper()
	previous := config.EnableMultiTenant
	config.EnableMultiTenant = multiTenant
	t.Cleanup(func() { config.EnableMultiTenant = previous })

	site := &sysopTestSite{t: t}
	site.router = newFullRouterWith(t, func(c *container.Container) {
		for _, id := range tenantIDs {
			dir := filepath.Join(config.BackendPath, "config", id)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			env, _ := json.Marshal(map[string]any{"JWT_SECRET": routesTestJWTSecret})
			if err := os.WriteFile(filepath.Join(dir, "env.json"), env, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		_, err := tenant.UpdateRegistry(func(r *tenant.Registry) error {
			for _, id := range tenantIDs {
				r.Tenants[id] = tenant.Info{TenantID: id, Domains: []string{"*"}, Status: "active", DatabaseType: "sqlite3"}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := c.TenantManager.GetDetector().RefreshRegistry(); err != nil {
			t.Fatal(err)
		}
		for _, id := range tenantIDs {
			ctx, err := c.TenantManager.NewContextFromID(id)
			if err != nil {
				t.Fatal(err)
			}
			createAdminsTable(t, ctx.Database.Conn)
			insertAdmin(t, ctx.Database.Conn, id+"-main", "admin", true)
			insertAdmin(t, ctx.Database.Conn, id+"-admin", "admin", false)
			insertAdmin(t, ctx.Database.Conn, id+"-editor", "editor", false)
			// An admin who must change their password at first sign-in.
			insertAdmin(t, ctx.Database.Conn, id+"-mustchange", "admin", false)
			if _, err := ctx.Database.Conn.Exec(`UPDATE admins SET must_change_password = 1 WHERE id = ?`, id+"-mustchange"); err != nil {
				t.Fatal(err)
			}
		}

		cm := c.TenantManager.GetCacheManager()
		configService := services.NewConfigService(c.Logger)
		c.CacheManager = cm
		c.ConfigService = configService
		c.AuthService = services.NewAuthService(c.Logger, nil, configService)
		c.LogBroadcaster = logging.GetBroadcaster()
		c.SysOpBroadcaster = messaging.NewSysOpBroadcaster(cm, c.Logger)
		go c.SysOpBroadcaster.Run()
		c.SysOpService = services.NewSysOpService(cm, c.TenantManager, nil, c.Logger)
		site.cm = cm
	})
	return site
}

// token is the login of an account: "main", "admin", "editor" or "mustchange" (an
// admin) of a tenant.
func (s *sysopTestSite) token(tenantID, account string) string {
	role := "admin"
	if account == "editor" {
		role = "editor"
	}
	return signAdminToken(s.t, routesTestJWTSecret, tenantID, tenantID+"-"+account, role, account == "main")
}

// request sends one request with the tenant header and the login cookie
// (when set), the way the SysOp page sends them.
func (s *sysopTestSite) request(method, path, tenantID, token string) *httptest.ResponseRecorder {
	s.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	if tenantID != "" {
		req.Header.Set("X-Tenant-ID", tenantID)
	}
	if token != "" {
		req.AddCookie(&http.Cookie{Name: loginCookieName(tenantID), Value: token})
	}
	w := httptest.NewRecorder()
	s.router.ServeHTTP(w, req)
	return w
}

// openStream opens a stream route on a real server and returns its status and the
// response, which the caller closes.
func openStream(t *testing.T, srv *httptest.Server, path, token string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.AddCookie(&http.Cookie{Name: loginCookieName(req.URL.Query().Get("tenantId")), Value: token})
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// dialSessionMap opens the session-map websocket of tenant default with a login cookie
// and an Origin, the way the SysOp page does (the tenant in ?tenantId=).
func dialSessionMap(t *testing.T, srv *httptest.Server, token, origin string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	header := http.Header{}
	if origin != "" {
		header.Set("Origin", origin)
	}
	if token != "" {
		header.Set("Cookie", loginCookieName("default")+"="+token)
	}
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/sysop/ws/session-map?tenantId=default"
	return websocket.DefaultDialer.Dial(url, header)
}

func TestSysOpRoutesRequireAdmin(t *testing.T) {
	site := newSysOpTestSite(t, false, "default")
	srv := httptest.NewServer(site.router)
	defer srv.Close()

	logins := map[string]string{
		"no login": "",
		"editor":   site.token("default", "editor"),
	}
	for _, path := range []string{"/api/v1/sysop/activity", "/api/v1/sysop/graph", "/api/v1/sysop/logs/stream", "/api/v1/sysop/ws/session-map"} {
		for name, token := range logins {
			w := site.request(http.MethodGet, path, "default", token)
			if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "Admin access required") {
				t.Errorf("%s with %s: status %d, body %q; want 403", path, name, w.Code, w.Body.String())
			}
		}
	}

	admin := site.token("default", "admin")
	for _, path := range []string{"/api/v1/sysop/activity", "/api/v1/sysop/graph"} {
		if w := site.request(http.MethodGet, path, "default", admin); w.Code != http.StatusOK {
			t.Errorf("%s as admin: status %d, body %q; want 200", path, w.Code, w.Body.String())
		}
	}
	resp := openStream(t, srv, "/api/v1/sysop/logs/stream?tenantId=default", admin)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("log stream as admin: status %d; want 200", resp.StatusCode)
	}
	conn, resp, err := dialSessionMap(t, srv, admin, srv.URL)
	if err != nil {
		t.Fatalf("session map as admin: %v (status %v); want 101", err, resp)
	}
	conn.Close()
}

func TestOldSysOpRoutesGone(t *testing.T) {
	site := newSysOpTestSite(t, false, "default")
	for _, route := range []string{"GET /api/sysop/auth", "POST /api/sysop/login", "GET /api/sysop/tenants", "POST /api/sysop/tenant-token", "GET /sysop-logs/stream"} {
		method, path, _ := strings.Cut(route, " ")
		if w := site.request(method, path, "default", site.token("default", "main")); w.Code != http.StatusNotFound {
			t.Errorf("%s: status %d; want 404", route, w.Code)
		}
	}
}

func TestSysOpLogLevelsMultiTenant(t *testing.T) {
	t.Run("multi-tenant", func(t *testing.T) {
		site := newSysOpTestSite(t, true, "default", "t2")
		cases := []struct {
			name, tenantID, account string
			want                    int
		}{
			{"default main admin", "default", "main", http.StatusOK},
			{"default non-main admin", "default", "admin", http.StatusForbidden},
			{"another tenant's main admin", "t2", "main", http.StatusForbidden},
		}
		for _, tc := range cases {
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				w := site.request(method, "/api/v1/sysop/logs/levels", tc.tenantID, site.token(tc.tenantID, tc.account))
				if method == http.MethodPost && tc.want == http.StatusOK {
					// An empty body passes the gate and is refused by the handler.
					if w.Code != http.StatusBadRequest {
						t.Errorf("%s %s: status %d, body %q; want the handler's 400", method, tc.name, w.Code, w.Body.String())
					}
					continue
				}
				if w.Code != tc.want {
					t.Errorf("%s %s: status %d, body %q; want %d", method, tc.name, w.Code, w.Body.String(), tc.want)
				}
			}
		}
	})
	t.Run("single-tenant", func(t *testing.T) {
		site := newSysOpTestSite(t, false, "default")
		if w := site.request(http.MethodGet, "/api/v1/sysop/logs/levels", "default", site.token("default", "admin")); w.Code != http.StatusOK {
			t.Errorf("single-tenant non-main admin: status %d, body %q; want 200", w.Code, w.Body.String())
		}
	})
}

func TestSysOpServesRequestTenantOnly(t *testing.T) {
	site := newSysOpTestSite(t, true, "t1", "other")
	for tenantID, sessions := range map[string]int{"t1": 1, "other": 3} {
		site.cm.InitializeTenant(tenantID)
		for i := range sessions {
			site.cm.SetSession(tenantID, &types.SessionData{
				SessionID:    tenantID + "-s" + string(rune('a'+i)),
				LastActivity: time.Now().UTC(),
				ExpiresAt:    time.Now().UTC().Add(time.Hour),
			})
		}
	}

	w := site.request(http.MethodGet, "/api/v1/sysop/activity?tenant=other", "t1", site.token("t1", "admin"))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d, body %q; want 200", w.Code, w.Body.String())
	}
	var body struct{ Sessions int }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Sessions != 1 {
		t.Fatalf("sessions %d; want t1's 1 (?tenant=other must be ignored)", body.Sessions)
	}

	// A login of one tenant is not a login of another.
	if w := site.request(http.MethodGet, "/api/v1/sysop/activity", "other", site.token("t1", "main")); w.Code != http.StatusForbidden {
		t.Fatalf("t1's admin on other: status %d; want 403", w.Code)
	}
}

func TestStreamLogsSetsTenantFilterOnMultiTenant(t *testing.T) {
	site := newSysOpTestSite(t, true, "t1", "t2")
	srv := httptest.NewServer(site.router)
	defer srv.Close()

	resp := openStream(t, srv, "/api/v1/sysop/logs/stream?tenantId=t1&level=INFO", site.token("t1", "admin"))
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d; want 200", resp.StatusCode)
	}
	lines := make(chan string)
	go func() {
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()
	// The client is registered before the first comment line is written.
	if first := <-lines; !strings.HasPrefix(first, ": connection established") {
		t.Fatalf("first line %q", first)
	}

	broadcaster := logging.GetBroadcaster()
	broadcaster.SubmitLog(logging.LogEntry{Level: "ERROR", Channel: "system", Message: "stream-test other tenant", TenantID: "t2"})
	broadcaster.SubmitLog(logging.LogEntry{Level: "ERROR", Channel: "system", Message: "stream-test own tenant", TenantID: "t1"})

	timeout := time.After(5 * time.Second)
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatal("stream ended before the tenant's line")
			}
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			var entry logging.LogEntry
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &entry); err != nil {
				t.Fatal(err)
			}
			if entry.TenantID != "t1" {
				t.Fatalf("stream for t1 sent a line of tenant %q: %q", entry.TenantID, entry.Message)
			}
			if entry.Message == "stream-test own tenant" {
				return
			}
		case <-timeout:
			t.Fatal("the tenant's own line never arrived")
		}
	}
}

func TestStreamLogsNoWildcardCORS(t *testing.T) {
	site := newSysOpTestSite(t, false, "default")
	srv := httptest.NewServer(site.router)
	defer srv.Close()

	resp := openStream(t, srv, "/api/v1/sysop/logs/stream?tenantId=default", site.token("default", "admin"))
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d; want 200", resp.StatusCode)
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got == "*" {
		t.Fatal("the log stream allows every origin")
	}
}

func TestSessionMapRejectsForeignOrigin(t *testing.T) {
	site := newSysOpTestSite(t, false, "default")
	srv := httptest.NewServer(site.router)
	defer srv.Close()
	admin := site.token("default", "admin")

	_, resp, err := dialSessionMap(t, srv, admin, "http://localhost.example")
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign origin: err %v, response %v; want a 403 refusal", err, resp)
	}

	conn, resp, err := dialSessionMap(t, srv, admin, srv.URL)
	if err != nil {
		t.Fatalf("same origin: %v (response %v); want 101", err, resp)
	}
	conn.Close()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("same origin: status %d; want 101", resp.StatusCode)
	}
}

// sharedExtendPrefixes are the Extend groups that edit the install's one my-tractstack.
var sharedExtendPrefixes = []string{"/api/v1/extend/source", "/api/v1/extend/rebuild", "/api/v1/extend/history/source", "/api/v1/extend/history/site"}

// tenantExtendPrefixes are the Extend groups kept per tenant on every install.
var tenantExtendPrefixes = []string{"/api/v1/extend/custom-css", "/api/v1/extend/assets", "/api/v1/extend/history/assets", "/api/v1/extend/history/custom-css"}

func hasAnyPrefix(path string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

const sharedSourceRefusal = "Extend source editing is not available on multi-tenant installs"

func TestExtendSharedRoutesRefusedOnMultiTenant(t *testing.T) {
	for _, multiTenant := range []bool{true, false} {
		name := "single-tenant"
		if multiTenant {
			name = "multi-tenant"
		}
		t.Run(name, func(t *testing.T) {
			previous := config.EnableMultiTenant
			config.EnableMultiTenant = multiTenant
			t.Cleanup(func() { config.EnableMultiTenant = previous })
			site := newRoutesTestSite(t, allConnectedEnv())

			shared, perTenant := 0, 0
			for _, info := range site.router.Routes() {
				route := info.Method + " " + info.Path
				recorder := site.request(route, false)
				refused := recorder.Code == http.StatusForbidden && strings.Contains(recorder.Body.String(), sharedSourceRefusal)
				switch {
				case hasAnyPrefix(info.Path, sharedExtendPrefixes):
					shared++
					if refused != multiTenant {
						t.Errorf("%s: status %d, body %q; refused=%t, want %t", route, recorder.Code, recorder.Body.String(), refused, multiTenant)
					}
				case hasAnyPrefix(info.Path, tenantExtendPrefixes):
					perTenant++
					if recorder.Code == http.StatusForbidden || recorder.Code == http.StatusUnauthorized {
						t.Errorf("%s: status %d, body %q; want it to reach its handler", route, recorder.Code, recorder.Body.String())
					}
				}
			}
			if shared == 0 || perTenant == 0 {
				t.Fatalf("found %d shared and %d per-tenant Extend routes", shared, perTenant)
			}
		})
	}
}
