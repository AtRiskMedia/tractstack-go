//go:build fts5

package handlers

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// The browser first run sends the installer's setup code in the body. Without it the
// answer is 403 with the reason, which an older first-run form shows as it is.
func TestHandleSetupInitializeReadsSetupCode(t *testing.T) {
	router := initializeRouter(t)
	previousSecret, previousCode, previousMode := config.ProvisioningSecret, config.SetupCode, config.EnableMultiTenant
	config.ProvisioningSecret, config.SetupCode, config.EnableMultiTenant = "", "3f9a1c-7b20de-55aa01-c4e8f2", false
	t.Cleanup(func() {
		config.ProvisioningSecret, config.SetupCode, config.EnableMultiTenant = previousSecret, previousCode, previousMode
	})
	root, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root) // ProvisionTenant copies the real pkg/ files

	// What a first-run form from before the setup code sends.
	old := `{"adminEmail":"owner@example.com","adminPassword":"password-123"}`
	code, answer := postInitialize(router, old, "")
	reason, _ := answer["error"].(string)
	if code != http.StatusForbidden || !strings.HasPrefix(reason, "The setup code is missing or wrong.") || len(answer) != 1 {
		t.Fatalf("no code: status %d, answer %v", code, answer)
	}
	code, _ = postInitialize(router, `{"adminEmail":"owner@example.com","adminPassword":"password-123","setupCode":"nope"}`, "")
	if code != http.StatusForbidden {
		t.Fatalf("wrong code: status %d, want 403", code)
	}

	withCode := `{"adminEmail":"owner@example.com","adminPassword":"password-123","setupCode":"3f9a1c-7b20de-55aa01-c4e8f2"}`
	if code, answer := postInitialize(router, withCode, ""); code != http.StatusOK {
		t.Fatalf("right code: status %d, answer %v", code, answer)
	}
	code, answer = postInitialize(router, withCode, "")
	if code != http.StatusForbidden || answer["error"] != "The setup code has already been used" {
		t.Fatalf("the code again: status %d, answer %v", code, answer)
	}
}
