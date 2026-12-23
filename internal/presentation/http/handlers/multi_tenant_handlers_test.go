package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

const handlerTestSecret = "node-secret-for-tests"

func quietHandlerLogger(t *testing.T) *logging.ChanneledLogger {
	t.Helper()
	loggerConfig := logging.DefaultLoggerConfig()
	loggerConfig.OutputToFile = false
	loggerConfig.OutputToConsole = false
	logger, err := logging.NewChanneledLogger(loggerConfig)
	if err != nil {
		t.Fatal(err)
	}
	return logger
}

// suitcaseRouter serves GET /setup/suitcase for a tenant whose stored hydration token is
// token, with the local agent replaced by agent.
func suitcaseRouter(t *testing.T, token string, agent *httptest.Server) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	previousBase, previousClient := suitcaseAgentBase, suitcaseClient
	suitcaseAgentBase = agent.URL
	t.Cleanup(func() { suitcaseAgentBase, suitcaseClient = previousBase, previousClient })

	handlers := NewMultiTenantHandlers(nil, quietHandlerLogger(t))
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("tenant", &tenant.Context{TenantID: "default", Config: &tenant.Config{
			TenantID:       "default",
			HydrationToken: token,
			BrandConfig:    &types.BrandConfig{},
		}})
	})
	router.GET("/setup/suitcase", handlers.HandleFetchSuitcase)
	return router
}

func getSuitcase(router *gin.Engine) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/setup/suitcase", nil))
	return recorder
}

func TestFetchSuitcaseRejectsNonUUIDToken(t *testing.T) {
	var hits atomic.Int32
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer agent.Close()

	for _, token := range []string{"../../api/local/provision", "0B6F2C1E-8D3A-4F5B-9C7E-1A2B3C4D5E6F", "x?y=1"} {
		recorder := getSuitcase(suitcaseRouter(t, token, agent))
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("%q: status %d, want 404", token, recorder.Code)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("the agent was called %d times", hits.Load())
	}
}

func TestFetchSuitcaseEscapesToken(t *testing.T) {
	const token = "0b6f2c1e-8d3a-4f5b-9c7e-1a2b3c4d5e6f"
	var path, secret string
	previousSecret := config.ProvisioningSecret
	config.ProvisioningSecret = handlerTestSecret
	t.Cleanup(func() { config.ProvisioningSecret = previousSecret })
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.EscapedPath()
		secret = r.Header.Get("X-Provisioning-Secret")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"panes":[]}`))
	}))
	defer agent.Close()

	recorder := getSuitcase(suitcaseRouter(t, token, agent))
	if recorder.Code != http.StatusOK || recorder.Body.String() != `{"panes":[]}` {
		t.Fatalf("status %d, body %q", recorder.Code, recorder.Body.String())
	}
	if path != "/api/local/suitcase/"+token {
		t.Fatalf("agent path %q", path)
	}
	// The agent answers only a caller that proves itself with the node's secret.
	if secret != handlerTestSecret {
		t.Fatalf("the agent was sent the secret %q, want the node's provisioning secret", secret)
	}
}

func TestFetchSuitcaseTimesOut(t *testing.T) {
	release := make(chan struct{})
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer agent.Close()
	defer close(release)

	router := suitcaseRouter(t, "0b6f2c1e-8d3a-4f5b-9c7e-1a2b3c4d5e6f", agent)
	suitcaseClient = &http.Client{Timeout: 50 * time.Millisecond}
	if recorder := getSuitcase(router); recorder.Code != http.StatusBadGateway {
		t.Fatalf("status %d, want 502 from a hung agent", recorder.Code)
	}
}

// initializeRouter serves POST /setup/initialize with the real service over a temp
// backend: multi-tenant, PROVISIONING_SECRET set, an inactive "default".
func initializeRouter(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	previousPath, previousMode, previousSecret := config.BackendPath, config.EnableMultiTenant, config.ProvisioningSecret
	config.BackendPath, config.EnableMultiTenant, config.ProvisioningSecret = t.TempDir(), true, handlerTestSecret
	t.Cleanup(func() {
		config.BackendPath, config.EnableMultiTenant, config.ProvisioningSecret = previousPath, previousMode, previousSecret
	})
	registry := filepath.Join(config.BackendPath, "config", "t8k", "tenants.json")
	if err := os.MkdirAll(filepath.Dir(registry), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(registry, []byte(`{"tenants":{"default":{"tenantId":"default","domains":[],"status":"inactive"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	logger := quietHandlerLogger(t)
	manager, err := tenant.NewManager(logger)
	if err != nil {
		t.Fatal(err)
	}
	service := services.NewMultiTenantService(manager, nil, services.NewConfigService(logger), logger)
	router := gin.New()
	router.POST("/setup/initialize", NewMultiTenantHandlers(service, logger).HandleSetupInitialize)
	return router
}

func postInitialize(router *gin.Engine, body, secret string) (int, map[string]any) {
	request := httptest.NewRequest(http.MethodPost, "/setup/initialize", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if secret != "" {
		request.Header.Set("X-Provisioning-Secret", secret)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	var answer map[string]any
	_ = json.Unmarshal(recorder.Body.Bytes(), &answer)
	return recorder.Code, answer
}

func TestHandleSetupInitializeReadsProvisioningSecret(t *testing.T) {
	router := initializeRouter(t)
	// A reserved id: past the secret, the service refuses it with 400 before writing.
	body := `{"tenantId":"t8k","adminEmail":"owner@example.com","adminPassword":"password-123","domain":"t8k.node.example"}`

	for _, secret := range []string{"", "wrong"} {
		code, answer := postInitialize(router, body, secret)
		if code != http.StatusForbidden {
			t.Fatalf("secret %q: status %d, want 403", secret, code)
		}
		if _, leaked := answer["details"]; leaked {
			t.Fatalf("secret %q: answer carries details", secret)
		}
	}
	code, answer := postInitialize(router, body, handlerTestSecret)
	if code != http.StatusBadRequest || answer["error"] != "This tenant ID is reserved" {
		t.Fatalf("right secret: status %d, answer %v; want the service's 400", code, answer)
	}
}

func TestHandleSetupInitializeFailureHasNoDetails(t *testing.T) {
	router := initializeRouter(t)
	root, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root) // ProvisionTenant copies the real pkg/ files
	// db/ unwritable: activation fails after provisioning wrote its files.
	dbDir := filepath.Join(config.BackendPath, "db")
	if err := os.MkdirAll(dbDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dbDir, 0o755) })

	code, answer := postInitialize(router, `{"tenantId":"alpha","adminEmail":"owner@example.com","adminPassword":"password-123","domain":"alpha.node.example"}`, handlerTestSecret)
	if code != http.StatusInternalServerError || len(answer) != 1 || answer["error"] != "Setup failed" {
		t.Fatalf("status %d, answer %v; want 500 with only the generic error", code, answer)
	}
	if _, err := os.Stat(filepath.Join(config.BackendPath, "config", "alpha")); !os.IsNotExist(err) {
		t.Fatalf("the failed tenant's folder was kept: %v", err)
	}
}
