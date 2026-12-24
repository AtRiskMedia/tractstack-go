package services

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"
	"golang.org/x/crypto/bcrypt"
)

const (
	testProvisioningSecret = "node-secret-for-tests"
	testHydrationToken     = "0b6f2c1e-8d3a-4f5b-9c7e-1a2b3c4d5e6f"
)

// testPasswordHash is a bcrypt hash of "password-123", as the SaaS hub sends.
var testPasswordHash = func() string {
	hash, err := bcrypt.GenerateFromPassword([]byte("password-123"), bcrypt.MinCost)
	if err != nil {
		panic(err)
	}
	return string(hash)
}()

// newInitTestService builds a MultiTenantService over a temp backend holding the given
// tenants.json, in the given mode and with the given PROVISIONING_SECRET.
func newInitTestService(t *testing.T, multiTenant bool, secret, registry string) *MultiTenantService {
	t.Helper()
	logger := testsupport.QuietLogger(t)
	useResilienceBackend(t)
	previousMode, previousSecret, previousMax := pkgconfig.EnableMultiTenant, pkgconfig.ProvisioningSecret, pkgconfig.MaxTenants
	pkgconfig.EnableMultiTenant, pkgconfig.ProvisioningSecret = multiTenant, secret
	t.Cleanup(func() {
		pkgconfig.EnableMultiTenant, pkgconfig.ProvisioningSecret, pkgconfig.MaxTenants = previousMode, previousSecret, previousMax
	})
	writeBackendFile(t, "t8k/tenants.json", registry)
	manager, err := tenant.NewManager(logger)
	if err != nil {
		t.Fatal(err)
	}
	return NewMultiTenantService(manager, nil, NewConfigService(logger), logger)
}

// useRepoRoot runs the test from the repository root, so ProvisionTenant copies the real
// pkg/ files (its source paths are relative to the working directory).
func useRepoRoot(t *testing.T) {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
}

// newTenantRequest is a valid request for a new tenant on a shared node.
func newTenantRequest(id string) ProvisionRequest {
	return ProvisionRequest{
		TenantID:          id,
		AdminEmail:        "owner@example.com",
		AdminPasswordHash: testPasswordHash,
		Domain:            id + ".node.example",
	}
}

func wantRefusal(t *testing.T, err error, kind SetupRefusalKind) {
	t.Helper()
	var refusal *SetupRefusal
	if !errors.As(err, &refusal) {
		t.Fatalf("want a refusal, got %v", err)
	}
	if refusal.Kind != kind {
		t.Fatalf("refusal kind %d (%q), want %d", refusal.Kind, refusal.Message, kind)
	}
}

// assertNothingWritten checks that no folder and no registry row exist for tenantID.
func assertNothingWritten(t *testing.T, tenantID string) {
	t.Helper()
	for _, dir := range []string{"config", "db"} {
		if _, err := os.Stat(filepath.Join(pkgconfig.BackendPath, dir, tenantID)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s/%s exists (%v)", dir, tenantID, err)
		}
	}
	registry, err := tenant.LoadTenantRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if _, listed := registry.Tenants[tenantID]; listed {
		t.Fatalf("%s was registered", tenantID)
	}
}

const sharedNodeRegistry = `{"tenants":{"default":{"tenantId":"default","domains":[],"status":"inactive"}}}`

func TestInitializeSingleTenantRejectsNonDefaultID(t *testing.T) {
	svc := newInitTestService(t, false, "", sharedNodeRegistry)
	wantRefusal(t, svc.InitializeTenant(newTenantRequest("other"), ""), SetupForbidden)
	assertNothingWritten(t, "other")

	// The secret does not open another id on a single-tenant install.
	svc = newInitTestService(t, false, testProvisioningSecret, sharedNodeRegistry)
	wantRefusal(t, svc.InitializeTenant(newTenantRequest("other"), testProvisioningSecret), SetupForbidden)
	assertNothingWritten(t, "other")
}

func TestInitializeRequiresProvisioningSecret(t *testing.T) {
	svc := newInitTestService(t, true, testProvisioningSecret, sharedNodeRegistry)
	for _, presented := range []string{"", "wrong", testProvisioningSecret + "x"} {
		wantRefusal(t, svc.InitializeTenant(newTenantRequest("alpha"), presented), SetupForbidden)
		assertNothingWritten(t, "alpha")
	}
	if err := svc.AuthorizeInitialize("alpha", testProvisioningSecret); err != nil {
		t.Fatalf("the right secret was refused: %v", err)
	}
}

func TestInitializeDefaultRequiresSecretWhenSet(t *testing.T) {
	for _, multiTenant := range []bool{false, true} {
		svc := newInitTestService(t, multiTenant, testProvisioningSecret, sharedNodeRegistry)
		request := ProvisionRequest{TenantID: "default", AdminEmail: "owner@example.com", AdminPassword: "password-123"}
		wantRefusal(t, svc.InitializeTenant(request, ""), SetupForbidden)
		if _, err := os.Stat(filepath.Join(pkgconfig.BackendPath, "config", "default", "env.json")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("multi-tenant %v: env.json written without the secret", multiTenant)
		}
		if err := svc.AuthorizeInitialize("default", testProvisioningSecret); err != nil {
			t.Fatalf("multi-tenant %v: the right secret was refused: %v", multiTenant, err)
		}
	}
	// Without a secret, "default" stays open: the self-host first-run form sends none.
	svc := newInitTestService(t, false, "", sharedNodeRegistry)
	if err := svc.AuthorizeInitialize("default", ""); err != nil {
		t.Fatalf("self-host first run refused: %v", err)
	}
}

func TestInitializeMultiTenantWithoutSecretRefusesNewID(t *testing.T) {
	svc := newInitTestService(t, true, "", sharedNodeRegistry)
	for _, presented := range []string{"", "anything"} {
		wantRefusal(t, svc.InitializeTenant(newTenantRequest("alpha"), presented), SetupForbidden)
		assertNothingWritten(t, "alpha")
	}
}

func TestInitializeRejectsReservedIDs(t *testing.T) {
	svc := newInitTestService(t, true, testProvisioningSecret, sharedNodeRegistry)
	for _, id := range []string{"t8k", "sysop"} {
		wantRefusal(t, svc.InitializeTenant(newTenantRequest(id), testProvisioningSecret), SetupInvalid)
	}
	if _, err := os.Stat(filepath.Join(pkgconfig.BackendPath, "config", "sysop")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("config/sysop was written")
	}
}

func TestInitializeRejectsBlankAdminEmail(t *testing.T) {
	svc := newInitTestService(t, true, testProvisioningSecret, sharedNodeRegistry)
	request := newTenantRequest("alpha")
	request.AdminEmail = "  \t "
	wantRefusal(t, svc.InitializeTenant(request, testProvisioningSecret), SetupInvalid)
	assertNothingWritten(t, "alpha")
}

func TestInitializeRejectsNonBcryptHash(t *testing.T) {
	svc := newInitTestService(t, true, testProvisioningSecret, sharedNodeRegistry)
	for _, hash := range []string{"plaintext-password", "$2a$04$short", "sha256:abcdef"} {
		request := newTenantRequest("alpha")
		request.AdminPasswordHash = hash
		wantRefusal(t, svc.InitializeTenant(request, testProvisioningSecret), SetupInvalid)
		assertNothingWritten(t, "alpha")
	}
}

func TestInitializeRejectsNonUUIDHydrationToken(t *testing.T) {
	svc := newInitTestService(t, true, testProvisioningSecret, sharedNodeRegistry)
	for _, token := range []string{
		"../../api/local/provision",
		"0B6F2C1E-8D3A-4F5B-9C7E-1A2B3C4D5E6F",
		"0b6f2c1e8d3a4f5b9c7e1a2b3c4d5e6f",
		testHydrationToken + "/x",
	} {
		request := newTenantRequest("alpha")
		request.HydrationToken = token
		wantRefusal(t, svc.InitializeTenant(request, testProvisioningSecret), SetupInvalid)
		assertNothingWritten(t, "alpha")
	}
}

func TestInitializeRefusesLeftoverTenantDirs(t *testing.T) {
	for _, dir := range []string{"config", "db"} {
		svc := newInitTestService(t, true, testProvisioningSecret, sharedNodeRegistry)
		leftover := filepath.Join(pkgconfig.BackendPath, dir, "alpha")
		if err := os.MkdirAll(leftover, 0o755); err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(leftover, "keep.txt")
		if err := os.WriteFile(marker, []byte("left"), 0o644); err != nil {
			t.Fatal(err)
		}
		wantRefusal(t, svc.InitializeTenant(newTenantRequest("alpha"), testProvisioningSecret), SetupInvalid)
		if _, err := os.Stat(marker); err != nil {
			t.Fatalf("%s/alpha was touched: %v", dir, err)
		}
	}
}

func TestInitializeEnforcesMaxTenants(t *testing.T) {
	registry := `{"tenants":{
		"default":{"tenantId":"default","domains":[],"status":"inactive"},
		"alpha":{"tenantId":"alpha","domains":["alpha.node.example","node.example"],"status":"active"},
		"beta":{"tenantId":"beta","domains":["beta.node.example","node.example"],"status":"reserved"}}}`
	svc := newInitTestService(t, true, testProvisioningSecret, registry)

	pkgconfig.MaxTenants = 2 // alpha and beta hold slots; the inactive default does not
	wantRefusal(t, svc.InitializeTenant(newTenantRequest("gamma"), testProvisioningSecret), SetupConflict)
	assertNothingWritten(t, "gamma")

	capacity, err := svc.GetCapacity()
	if err != nil {
		t.Fatal(err)
	}
	if capacity.Available || capacity.CurrentTenants != 2 || capacity.AvailableSlots != 0 {
		t.Fatalf("capacity %+v, want full at 2", capacity)
	}

	pkgconfig.MaxTenants = 3
	if err := svc.validateProvisionRequest(newTenantRequest("gamma")); err != nil {
		t.Fatalf("a free slot was refused: %v", err)
	}
}

func TestGetCapacityZeroMeansNoLimit(t *testing.T) {
	registry := `{"tenants":{"alpha":{"tenantId":"alpha","domains":["alpha.node.example","node.example"],"status":"active"}}}`
	svc := newInitTestService(t, true, testProvisioningSecret, registry)
	pkgconfig.MaxTenants = 0

	capacity, err := svc.GetCapacity()
	if err != nil {
		t.Fatal(err)
	}
	if !capacity.Available || capacity.CurrentTenants != 1 || capacity.MaxTenants != 0 {
		t.Fatalf("capacity %+v, want available with no limit", capacity)
	}
	if err := svc.validateProvisionRequest(newTenantRequest("gamma")); err != nil {
		t.Fatalf("MAX_TENANTS 0 refused a tenant: %v", err)
	}
}

func TestInitializeNewIDRequiresDomain(t *testing.T) {
	svc := newInitTestService(t, true, testProvisioningSecret, sharedNodeRegistry)
	for _, domain := range []string{"", "*", "*.node.example", "https://alpha.node.example", "alpha.node.example:8443", "alpha.node.example/x", "Alpha.Node.Example", "alpha..example"} {
		request := newTenantRequest("alpha")
		request.Domain = domain
		wantRefusal(t, svc.InitializeTenant(request, testProvisioningSecret), SetupInvalid)
		assertNothingWritten(t, "alpha")
	}
}

func TestInitializeRejectsDuplicateDomain(t *testing.T) {
	registry := `{"tenants":{
		"alpha":{"tenantId":"alpha","domains":["alpha.node.example","node.example"],"status":"active"},
		"owner":{"tenantId":"owner","domains":["https://site.example:4321"],"status":"active"},
		"apex":{"tenantId":"apex","domains":["other.example"],"status":"active"}}}`
	svc := newInitTestService(t, true, testProvisioningSecret, registry)

	for _, domain := range []string{
		"alpha.node.example", // another tenant's own domain
		"node.example",       // another tenant's parent, in any form
		"site.example",       // stored with a scheme and port
		"www.other.example",  // its parent is another tenant's own domain
	} {
		request := newTenantRequest("beta")
		request.Domain = domain
		wantRefusal(t, svc.InitializeTenant(request, testProvisioningSecret), SetupConflict)
		assertNothingWritten(t, "beta")
	}
}
