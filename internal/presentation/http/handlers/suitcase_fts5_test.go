//go:build fts5

package handlers

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/press"
	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

const (
	suitcaseToken = "0b6f2c1e-8d3a-4f5b-9c7e-1a2b3c4d5e6f"
	aSuitcase     = `{"format":"tractstack-suitcase","version":1,"site":{"name":"A"},"pages":[{"key":"home","home":true,"title":"Home","slug":"a","panes":[{"key":"a","title":"A","kind":"creative","pane":{"htmlAst":{"tree":[{"tag":"p"}]}}}]}]}`
)

// hostedSite is a site ordered with a suitcase, and the agent of the node it is on.
type hostedSite struct {
	router *gin.Engine
	cfg    *tenant.Config
	mu     sync.Mutex
	asked  []string
	secret string
	main   bool
}

func newHostedSite(t *testing.T, token string, status int, body string) *hostedSite {
	t.Helper()
	gin.SetMode(gin.TestMode)
	path, secret := config.BackendPath, config.ProvisioningSecret
	config.BackendPath, config.ProvisioningSecret = t.TempDir(), handlerTestSecret
	db, err := sql.Open("sqlite3", database.SQLiteDSN(filepath.Join(t.TempDir(), "site.db")))
	if err != nil {
		t.Fatal(err)
	}
	if err := database.NewTableCreator().CreateSchema(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	site := &hostedSite{main: true, cfg: &tenant.Config{TenantID: "default", HydrationToken: token, BrandConfig: &types.BrandConfig{SiteInit: true}}}
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		site.mu.Lock()
		site.asked, site.secret = append(site.asked, r.Method+" "+r.URL.EscapedPath()), r.Header.Get("X-Provisioning-Secret")
		site.mu.Unlock()
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	// The site's own setting is where its host answers it.
	site.cfg.SaaSEndpoint = agent.URL + "/api/local"
	t.Cleanup(func() {
		agent.Close()
		_ = db.Close()
		config.BackendPath, config.ProvisioningSecret = path, secret
	})
	logger := testsupport.QuietLogger(t)
	handlers := NewMultiTenantHandlers(nil, press.NewService(nil, nil, nil, logger), logger)
	handlers.forget = func(*tenant.Context) error {
		site.cfg.HydrationToken = ""
		return nil
	}
	site.router = gin.New()
	site.router.POST("/setup/suitcase", func(c *gin.Context) {
		c.Set("tenant", &tenant.Context{TenantID: "default", Logger: logger, Config: site.cfg, Database: &tenant.Database{Conn: db, TenantID: "default"}})
		c.Set("principal", &services.AdminPrincipal{Sub: "a1", IsMain: site.main})
	}, handlers.HandleFetchSuitcase)
	return site
}

func (s *hostedSite) ask() *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	s.router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/setup/suitcase", nil))
	return recorder
}

func TestAHostedDraftIsTakenInOnce(t *testing.T) {
	site := newHostedSite(t, suitcaseToken, http.StatusOK, aSuitcase)
	site.main = false
	if got := site.ask(); got.Code != http.StatusForbidden {
		t.Fatalf("another admin: %d", got.Code)
	}
	site.main = true
	var tabs sync.WaitGroup
	var mu sync.Mutex
	taken := 0
	for range 5 {
		tabs.Go(func() {
			if site.ask().Code == http.StatusOK {
				mu.Lock()
				taken++
				mu.Unlock()
			}
		})
	}
	tabs.Wait()
	want := []string{"GET /api/local/suitcase/" + suitcaseToken, "DELETE /api/local/suitcase/" + suitcaseToken}
	if taken != 1 || strings.Join(site.asked, ",") != strings.Join(want, ",") || site.secret != handlerTestSecret || site.cfg.HydrationToken != "" {
		t.Errorf("taken %d times, asked %v with %q, token %q", taken, site.asked, site.secret, site.cfg.HydrationToken)
	}
}

func TestAHostedDraftThatIsNotThere(t *testing.T) {
	for name, test := range map[string]struct {
		token  string
		status int
		body   string
		want   int
		kept   bool
	}{
		"no token":               {"", 200, aSuitcase, http.StatusNotFound, false},
		"a token that is a path": {"../../api/local/provision", 200, aSuitcase, http.StatusNotFound, true},
		"an order with no draft": {suitcaseToken, 200, "{}", http.StatusNotFound, false},
		"none at the node":       {suitcaseToken, 404, "", http.StatusNotFound, false},
		"a node in trouble":      {suitcaseToken, 500, "", http.StatusBadGateway, true},
		"not a suitcase":         {suitcaseToken, 200, `{"panes":[]}`, http.StatusConflict, true},
	} {
		t.Run(name, func(t *testing.T) {
			site := newHostedSite(t, test.token, test.status, test.body)
			if got := site.ask(); got.Code != test.want || (site.cfg.HydrationToken != "") != test.kept {
				t.Errorf("%d, token kept %v", got.Code, site.cfg.HydrationToken != "")
			}
		})
	}
}

func TestAHungAgent(t *testing.T) {
	site := newHostedSite(t, suitcaseToken, http.StatusOK, aSuitcase)
	release := make(chan struct{})
	hung := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	client := suitcaseClient
	site.cfg.SaaSEndpoint, suitcaseClient = hung.URL+"/api/local", &http.Client{Timeout: 50 * time.Millisecond}
	defer func() { suitcaseClient = client; close(release); hung.Close() }()
	if got := site.ask(); got.Code != http.StatusBadGateway {
		t.Errorf("%d, want 502", got.Code)
	}
}
