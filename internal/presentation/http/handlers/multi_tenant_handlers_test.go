package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

const handlerTestSecret = "node-secret-for-tests"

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

	logger := testsupport.QuietLogger(t)
	manager, err := tenant.NewManager(logger)
	if err != nil {
		t.Fatal(err)
	}
	service := services.NewMultiTenantService(manager, nil, services.NewConfigService(logger), logger)
	router := gin.New()
	router.POST("/setup/initialize", NewMultiTenantHandlers(service, nil, logger).HandleSetupInitialize)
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
