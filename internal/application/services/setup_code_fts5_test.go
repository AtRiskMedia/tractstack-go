//go:build fts5

package services

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"
)

const testSetupCode = "3f9a1c-7b20de-55aa01-c4e8f2"

// withSetupCode sets SETUP_CODE for one test.
func withSetupCode(t *testing.T, code string) {
	t.Helper()
	previous := pkgconfig.SetupCode
	pkgconfig.SetupCode = code
	t.Cleanup(func() { pkgconfig.SetupCode = previous })
}

func firstRunRequest(code string) ProvisionRequest {
	return ProvisionRequest{TenantID: "default", AdminEmail: "owner@example.com", AdminPassword: "password-123", SetupCode: code}
}

func wantRefusalMessage(t *testing.T, err error, kind SetupRefusalKind, message string) {
	t.Helper()
	wantRefusal(t, err, kind)
	var refusal *SetupRefusal
	errors.As(err, &refusal)
	if refusal.Message != message {
		t.Fatalf("refusal says %q, want %q", refusal.Message, message)
	}
}

func assertDefaultNotSetUp(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(pkgconfig.BackendPath, "config", "default", "env.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("default was set up (env.json: %v)", err)
	}
	if info, _ := registryRow(t, "default"); info.Status != "inactive" {
		t.Fatalf("default is %q, want inactive", info.Status)
	}
}

const wrongCodeMessage = "The setup code is missing or wrong. It was printed at the end of the install, and is SETUP_CODE in the Go backend's .env"

// A fresh production site is not for whoever opens it first: the browser first run of
// "default" needs the installer's one-time setup code.
func TestInitializeDefaultRefusedWithoutSetupCode(t *testing.T) {
	svc := newInitTestService(t, false, "", sharedNodeRegistry)
	withSetupCode(t, testSetupCode)
	useRepoRoot(t)

	for _, presented := range []string{"", "wrong", testSetupCode + "0", testSetupCode[1:], "3F9A1C-7B20DE-55AA01-C4E8F2"} {
		wantRefusalMessage(t, svc.InitializeTenant(firstRunRequest(presented), ""), SetupForbidden, wrongCodeMessage)
		assertDefaultNotSetUp(t)
	}
	// Presenting the code as the provisioning secret is not presenting the code.
	wantRefusal(t, svc.InitializeTenant(firstRunRequest(""), testSetupCode), SetupForbidden)
	assertDefaultNotSetUp(t)
	if _, err := os.Stat(setupCodeMarker()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused setup marked the code as used: %v", err)
	}
}

// The right code sets the site up once. After that the code is spent.
func TestInitializeDefaultAcceptsSetupCodeOnce(t *testing.T) {
	svc := newInitTestService(t, false, "", sharedNodeRegistry)
	withSetupCode(t, testSetupCode)
	useRepoRoot(t)

	// As typed into the form, with a space either side.
	if err := svc.InitializeTenant(firstRunRequest("  "+testSetupCode+" "), ""); err != nil {
		t.Fatal(err)
	}
	if info, _ := registryRow(t, "default"); info.Status != "active" {
		t.Fatalf("default is %q after setup with the code", info.Status)
	}
	if _, err := os.Stat(setupCodeMarker()); err != nil {
		t.Fatalf("the code was not marked as used: %v", err)
	}
	if marker, _ := os.ReadFile(setupCodeMarker()); string(marker) == testSetupCode+"\n" || len(marker) != 65 {
		t.Fatalf("the marker holds %q, want the code's hash, not the code", marker)
	}

	wantRefusalMessage(t, svc.InitializeTenant(firstRunRequest(testSetupCode), ""), SetupForbidden, "The setup code has already been used")

	before := readBackendJSON(t, "default/env.json")["JWT_SECRET"]
	wantRefusalMessage(t, svc.InitializeTenant(firstRunRequest(testSetupCode), ""), SetupForbidden, "The setup code has already been used")
	if readBackendJSON(t, "default/env.json")["JWT_SECRET"] != before {
		t.Fatal("a refused reuse of the code rewrote env.json")
	}
	// The refusal is the code's own, not "already set up": a spent code opens nothing,
	// whatever state "default" is in.
	if err := authorizeSetupCode(testSetupCode); err == nil {
		t.Fatal("a spent code is still accepted")
	}

	// A new code (the site installed again) is a new code.
	withSetupCode(t, "aaaaaa-bbbbbb-cccccc-dddddd")
	if err := authorizeSetupCode("aaaaaa-bbbbbb-cccccc-dddddd"); err != nil {
		t.Fatalf("a new code is refused because an older one was used: %v", err)
	}
}

// A setup that fails after the code was accepted does not spend the code: the same
// call can be made again.
func TestFailedSetupKeepsTheSetupCode(t *testing.T) {
	svc := newInitTestService(t, false, "", sharedNodeRegistry)
	withSetupCode(t, testSetupCode)
	useRepoRoot(t)

	// db/ unwritable: activation fails after provisioning wrote its files.
	dbDir := filepath.Join(pkgconfig.BackendPath, "db")
	if err := os.MkdirAll(dbDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dbDir, 0o755) })
	err := svc.InitializeTenant(firstRunRequest(testSetupCode), "")
	var refusal *SetupRefusal
	if err == nil || errors.As(err, &refusal) {
		t.Fatalf("want a failed setup, got %v", err)
	}
	if _, statErr := os.Stat(setupCodeMarker()); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("a failed setup spent the code: %v", statErr)
	}
	if err := os.Chmod(dbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := svc.InitializeTenant(firstRunRequest(testSetupCode), ""); err != nil {
		t.Fatalf("the same call after the fault was fixed: %v", err)
	}
}

// An install with no setup code (a development copy, or one from before the code)
// keeps the open first run.
func TestInitializeDefaultWithoutConfiguredCodeStaysOpen(t *testing.T) {
	svc := newInitTestService(t, false, "", sharedNodeRegistry)
	withSetupCode(t, "")
	useRepoRoot(t)
	if err := svc.InitializeTenant(firstRunRequest(""), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(setupCodeMarker()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a marker was written with no code configured: %v", err)
	}
}

// The SaaS path is unchanged: with PROVISIONING_SECRET set, the secret decides and no
// setup code is asked for, used or spent, even when one is configured.
func TestSetupCodeLeavesProvisioningSecretPathAlone(t *testing.T) {
	svc := newInitTestService(t, true, testProvisioningSecret, sharedNodeRegistry)
	withSetupCode(t, testSetupCode)
	useRepoRoot(t)

	// The code is not a way round the secret.
	wantRefusal(t, svc.InitializeTenant(firstRunRequest(testSetupCode), ""), SetupForbidden)
	wantRefusal(t, svc.InitializeTenant(newTenantRequest("alpha"), ""), SetupForbidden)

	if err := svc.InitializeTenant(newTenantRequest("alpha"), testProvisioningSecret); err != nil {
		t.Fatalf("a new tenant with the secret and no code: %v", err)
	}
	if err := svc.InitializeTenant(firstRunRequest(""), testProvisioningSecret); err != nil {
		t.Fatalf("default with the secret and no code: %v", err)
	}
	if _, err := os.Stat(setupCodeMarker()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the secret path spent the setup code: %v", err)
	}
}

// On a multi-tenant install with no secret, "default" needs the code and no other
// tenant can be set up, as before.
func TestSetupCodeOnMultiTenantWithoutSecret(t *testing.T) {
	svc := newInitTestService(t, true, "", sharedNodeRegistry)
	withSetupCode(t, testSetupCode)
	useRepoRoot(t)

	wantRefusal(t, svc.InitializeTenant(newTenantRequest("alpha"), ""), SetupForbidden)
	alpha := newTenantRequest("alpha")
	alpha.SetupCode = testSetupCode
	wantRefusal(t, svc.InitializeTenant(alpha, ""), SetupForbidden)
	assertNothingWritten(t, "alpha")

	wantRefusalMessage(t, svc.InitializeTenant(firstRunRequest(""), ""), SetupForbidden, wrongCodeMessage)
	if err := svc.InitializeTenant(firstRunRequest(testSetupCode), ""); err != nil {
		t.Fatal(err)
	}
}
