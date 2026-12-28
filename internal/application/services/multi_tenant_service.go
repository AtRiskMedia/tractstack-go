// Package services provides the multi-tenant service for tenant lifecycle management.
package services

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/email"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	persistence "github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"
	"golang.org/x/crypto/bcrypt"
)

// MultiTenantService orchestrates tenant lifecycle operations.
type MultiTenantService struct {
	tenantManager *tenant.Manager
	emailService  email.Service
	configService *ConfigService
	logger        *logging.ChanneledLogger

	// initMu serialises InitializeTenant: its checks read the registry and its writes
	// change it, so two calls must never interleave.
	initMu sync.Mutex
}

// NewMultiTenantService creates a new MultiTenantService.
func NewMultiTenantService(
	tenantManager *tenant.Manager,
	emailService email.Service,
	configService *ConfigService,
	logger *logging.ChanneledLogger,
) *MultiTenantService {
	return &MultiTenantService{
		tenantManager: tenantManager,
		emailService:  emailService,
		configService: configService,
		logger:        logger,
	}
}

// ProvisionRequest defines the input for creating a new tenant. Domain is the one
// hostname the caller asks for; an empty Domain keeps "default"'s registered domains.
type ProvisionRequest struct {
	TenantID          string
	AdminEmail        string
	AdminPassword     string
	AdminPasswordHash string
	Domain            string
	HydrationToken    string
	TursoDatabaseURL  string
	TursoAuthToken    string
	AAIAPIKey         string
	ClaudeAPIKey      string
	// SaaSEndpoint is where the site's host answers it: the one thing that makes a site
	// a hosted one. Only a caller with the provisioning secret may give it.
	SaaSEndpoint string
	// SetupCode is the one-time code the installer printed, presented by the browser
	// first-run form.
	SetupCode string
	// WantedDomain is the domain the customer named when they ordered, if any. It is not
	// registered and nothing is ordered for it: it is written as a note in the tenant's
	// configuration folder, and the Domains section offers it to the main admin.
	WantedDomain string
}

// CapacityResult defines the output for the capacity check.
type CapacityResult struct {
	Available      bool `json:"available"`
	CurrentTenants int  `json:"currentTenants"`
	// MaxTenants is 0 when there is no limit.
	MaxTenants int `json:"maxTenants"`
	// AvailableSlots is MaxTenants minus CurrentTenants, never negative; 0 when there is
	// no limit.
	AvailableSlots int `json:"availableSlots"`
}

// SetupRefusalKind says why an initialize was refused before anything was written.
type SetupRefusalKind int

const (
	// SetupForbidden: the caller may not set up this tenant.
	SetupForbidden SetupRefusalKind = iota + 1
	// SetupInvalid: a field of the request is not acceptable.
	SetupInvalid
	// SetupConflict: the tenant id or domain is taken, or the server is full.
	SetupConflict
)

// SetupRefusal is an initialize refused before anything was written. Message is safe to
// show the caller: it never carries a secret, token or URL.
type SetupRefusal struct {
	Kind    SetupRefusalKind
	Message string
	cause   error
}

func (e *SetupRefusal) Error() string { return e.Message }

// Unwrap returns the check's own error, when the refusal came from one.
func (e *SetupRefusal) Unwrap() error { return e.cause }

func refuse(kind SetupRefusalKind, message string) error {
	return &SetupRefusal{Kind: kind, Message: message}
}

var (
	// tenantIDPattern is the site id rule: 3 to 12 characters, lowercase letters and
	// digits, with "-" only between the first and the last. A tenant id becomes the first
	// part of a hostname. The installer, the concierge, the uninstaller, the upgrade
	// script, extend_paths.go and the frontend's tenantResolver.ts hold the same rule.
	tenantIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,10}[a-z0-9]$`)
	// hydrationTokenPattern is a lowercase UUID, the form the SaaS hub generates.
	hydrationTokenPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	hostLabelPattern      = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	// reservedTenantIDs name folders and principals that are never tenants.
	reservedTenantIDs = map[string]bool{"t8k": true, "sysop": true}
)

// ValidHydrationToken reports whether a hydration token has the lowercase UUID form.
func ValidHydrationToken(token string) bool {
	return hydrationTokenPattern.MatchString(token)
}

// validHostname reports whether domain is a lowercase hostname: labels of letters,
// digits and inner hyphens, with no "*", scheme, port or path.
func validHostname(domain string) bool {
	if domain == "" || len(domain) > 253 {
		return false
	}
	for _, label := range strings.Split(domain, ".") {
		if !hostLabelPattern.MatchString(label) {
			return false
		}
	}
	return true
}

// provisionDomains is what a requested domain registers: the domain, and for a name of
// three or more labels also its parent, the shared node's hostname (plan 14's cookie
// Domain). An empty domain registers nothing new (nil keeps the row's domains).
func provisionDomains(domain string) []string {
	if domain == "" {
		return nil
	}
	domains := []string{domain}
	if parts := strings.Split(domain, "."); len(parts) >= 3 {
		domains = append(domains, strings.Join(parts[1:], "."))
	}
	return domains
}

// AuthorizeInitialize decides whether a caller may set up tenantID. Single-tenant mode
// sets up only "default". When PROVISIONING_SECRET is set, every tenant needs it in
// presentedSecret; when it is unset, a multi-tenant server sets up only "default".
func (s *MultiTenantService) AuthorizeInitialize(tenantID, presentedSecret string) error {
	if !pkgconfig.EnableMultiTenant && tenantID != "default" {
		return refuse(SetupForbidden, "Only the default tenant can be set up on a single-tenant install")
	}
	if secret := pkgconfig.ProvisioningSecret; secret != "" {
		if !hmac.Equal([]byte(presentedSecret), []byte(secret)) {
			return refuse(SetupForbidden, "Setup is not allowed for this caller")
		}
		return nil
	}
	if tenantID != "default" {
		return refuse(SetupForbidden, "Setup is not allowed for this caller")
	}
	return nil
}

// setupCodeMarker is the file that records a used setup code, by its hash.
func setupCodeMarker() string {
	return filepath.Join(pkgconfig.BackendPath, "config", "setup-code.used")
}

func setupCodeHash(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

// SetupCodeNeeded reports whether this install asks for the one-time setup code: it has
// one, and no provisioning secret (with a secret, the SaaS node is the caller and
// AuthorizeInitialize has already checked it).
func SetupCodeNeeded() bool {
	return pkgconfig.SetupCode != "" && pkgconfig.ProvisioningSecret == ""
}

// authorizeSetupCode refuses a first-run setup that does not present the install's
// one-time setup code, or presents it after it was used. Without it, whoever opens a
// fresh site first becomes its admin.
func authorizeSetupCode(presented string) error {
	if !SetupCodeNeeded() {
		return nil
	}
	if !hmac.Equal([]byte(strings.TrimSpace(presented)), []byte(pkgconfig.SetupCode)) {
		return refuse(SetupForbidden, "The setup code is missing or wrong. It was printed at the end of the install, and is SETUP_CODE in the Go backend's .env")
	}
	used, err := os.ReadFile(setupCodeMarker())
	if err == nil && strings.TrimSpace(string(used)) == setupCodeHash(pkgconfig.SetupCode) {
		return refuse(SetupForbidden, "The setup code has already been used")
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("reading the setup code marker: %w", err)
	}
	return nil
}

// consumeSetupCode records that the install's setup code has been used.
func consumeSetupCode() error {
	if !SetupCodeNeeded() {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(setupCodeMarker()), 0o755); err != nil {
		return err
	}
	return os.WriteFile(setupCodeMarker(), []byte(setupCodeHash(pkgconfig.SetupCode)+"\n"), 0o600)
}

// InitializeTenant runs one initialize: authorize, then, under initMu, validate,
// provision and activate. A *SetupRefusal means nothing was written. Any other error
// means something was written and has been rolled back, so the same call can be retried.
func (s *MultiTenantService) InitializeTenant(req ProvisionRequest, presentedSecret string) error {
	if err := s.AuthorizeInitialize(req.TenantID, presentedSecret); err != nil {
		return err
	}

	s.initMu.Lock()
	defer s.initMu.Unlock()

	// Under the lock, so two requests with the code cannot both pass.
	if err := authorizeSetupCode(req.SetupCode); err != nil {
		var refusal *SetupRefusal
		if errors.As(err, &refusal) {
			return err
		}
		return fmt.Errorf("setup code check failed: %w", err)
	}

	var prior *tenant.Info
	if info, ok := s.tenantManager.GetDetector().GetRegistry().Tenants[req.TenantID]; ok {
		prior = &info
	}

	if err := s.ProvisionTenant(req); err != nil {
		var refusal *SetupRefusal
		if errors.As(err, &refusal) {
			return err
		}
		s.rollbackInitialize(req.TenantID, prior)
		return fmt.Errorf("provisioning failed: %w", err)
	}
	if err := s.ActivateTenant(req.TenantID); err != nil {
		s.rollbackInitialize(req.TenantID, prior)
		return fmt.Errorf("activation failed: %w", err)
	}
	// The site is set up. A code that cannot be marked used is logged, not undone: the
	// tenant is active, so a second setup is refused as already set up anyway.
	if err := consumeSetupCode(); err != nil {
		s.logger.Tenant().Error("Could not record the setup code as used", "error", err)
	}
	return nil
}

// rollbackInitialize removes what a failed initialize wrote. A new tenant loses its
// registry row, config/<id>/ and db/<id>/ (validation refused an id whose folders
// existed, so both are this call's). "default" gets its registry row back as it was and
// loses only env.json, the file that makes it buildable; an inactive "default" is served
// from brand.json alone and the next initialize overwrites the rest. The tenant's
// context is dropped and its pool closed first, so a retry never reuses a handle to a
// deleted file. A remote Turso database is never touched.
func (s *MultiTenantService) rollbackInitialize(tenantID string, prior *tenant.Info) {
	s.tenantManager.EvictTenant(tenantID)

	registry, err := tenant.UpdateRegistry(func(r *tenant.Registry) error {
		if prior != nil {
			r.Tenants[tenantID] = *prior
		} else {
			delete(r.Tenants, tenantID)
		}
		return nil
	})
	if err != nil {
		s.logger.System().Error("Rollback of a failed initialize could not restore the registry", "tenantId", tenantID, "error", err)
	} else {
		s.tenantManager.GetDetector().SetRegistry(registry)
	}

	configDir := filepath.Join(pkgconfig.BackendPath, "config", tenantID)
	if tenantID == "default" {
		if err := os.Remove(filepath.Join(configDir, "env.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.logger.System().Error("Rollback of a failed initialize could not remove env.json", "tenantId", tenantID, "error", err)
		}
	} else {
		for _, dir := range []string{configDir, filepath.Join(pkgconfig.BackendPath, "db", tenantID)} {
			if err := os.RemoveAll(dir); err != nil {
				s.logger.System().Error("Rollback of a failed initialize could not remove a folder", "tenantId", tenantID, "dir", dir, "error", err)
			}
		}
	}
	s.logger.System().Warn("Failed initialize rolled back", "tenantId", tenantID)
}

// ProvisionTenant writes a new tenant's files and registers it as reserved. Its checks
// read the registry, so it runs under initMu (InitializeTenant).
func (s *MultiTenantService) ProvisionTenant(req ProvisionRequest) error {
	req.AdminEmail = strings.TrimSpace(req.AdminEmail)

	if err := s.validateProvisionRequest(req); err != nil {
		return err
	}
	// Checked before anything is written: a token needs a Turso database's own URL.
	if err := tenant.ValidateProvisionDatabase(req.TursoDatabaseURL, req.TursoAuthToken); err != nil {
		return &SetupRefusal{Kind: SetupInvalid, Message: err.Error(), cause: err}
	}
	// Without a token Turso stays off (the sandbox shape), so the URL is not stored.
	databaseURL := req.TursoDatabaseURL
	if req.TursoAuthToken == "" {
		databaseURL = ""
	}

	jwtSecret, err := security.GenerateSecureKey(64)
	if err != nil {
		return fmt.Errorf("failed to generate JWT secret: %w", err)
	}
	aesKey, err := security.GenerateSecureKey(64)
	if err != nil {
		return fmt.Errorf("failed to generate AES key: %w", err)
	}

	var finalPasswordHash string
	if req.AdminPasswordHash != "" {
		finalPasswordHash = req.AdminPasswordHash
	} else {
		hashedBytes, err := bcrypt.GenerateFromPassword([]byte(req.AdminPassword), bcrypt.DefaultCost)
		if err != nil {
			return fmt.Errorf("failed to hash password: %w", err)
		}
		finalPasswordHash = string(hashedBytes)
	}

	newConfig := &tenant.Config{
		TenantID:          req.TenantID,
		TursoDatabase:     databaseURL,
		TursoToken:        req.TursoAuthToken,
		JWTSecret:         jwtSecret,
		AESKey:            aesKey,
		TursoEnabled:      req.TursoAuthToken != "",
		HydrationToken:    req.HydrationToken,
		AdminPasswordHash: finalPasswordHash,
		AAIAPIKey:         req.AAIAPIKey,
		ClaudeAPIKey:      strings.TrimSpace(req.ClaudeAPIKey),
		SaaSEndpoint:      strings.TrimSpace(req.SaaSEndpoint),
	}

	if err := s.saveTenantConfig(newConfig); err != nil {
		return err
	}

	if err := s.saveInitialBrandConfig(req.TenantID, req.Domain, req.AdminEmail); err != nil {
		return err
	}
	// The note of the domain the customer asked for. A site is set up whether or not
	// the note can be kept, so a failure here is logged and nothing more.
	if err := SaveWantedDomain(req.TenantID, req.WantedDomain, req.Domain); err != nil {
		s.logger.System().Warn("The wanted domain was not noted", "tenantId", req.TenantID, "error", err.Error())
	}

	if err := s.copyDefaultStyles(req.TenantID); err != nil {
		return err
	}

	if err := s.copyDefaultFonts(req.TenantID); err != nil {
		return err
	}

	if err := s.copyDefaultDesigns(req.TenantID); err != nil {
		return err
	}

	if err := s.copyDefaultEmails(req.TenantID); err != nil {
		return err
	}

	if err := s.copyDefaultRecipes(req.TenantID); err != nil {
		return err
	}

	// nil domains (no domain asked for "default") keep the row's registered domains.
	if err := s.updateTenantRegistry(req.TenantID, "reserved", provisionDomains(req.Domain)); err != nil {
		return err
	}

	// A context cached before this provisioning (re-initialising an inactive "default")
	// holds the old config; activation must build from the files just written.
	s.tenantManager.ReloadTenant(req.TenantID)

	s.logger.Tenant().Info("Tenant successfully provisioned", "tenantId", req.TenantID)
	return nil
}

// validateProvisionRequest refuses, before anything is written, a request that may not
// or cannot be provisioned. req.AdminEmail is already trimmed.
func (s *MultiTenantService) validateProvisionRequest(req ProvisionRequest) error {
	if !tenantIDPattern.MatchString(req.TenantID) {
		return refuse(SetupInvalid, "The tenant ID must be 3-12 characters: lowercase letters and digits, with hyphens only between the first and last")
	}
	if reservedTenantIDs[req.TenantID] {
		return refuse(SetupInvalid, "This tenant ID is reserved")
	}
	if req.AdminEmail == "" {
		return refuse(SetupInvalid, "The admin email is required")
	}
	if req.AdminPasswordHash != "" {
		if _, err := bcrypt.Cost([]byte(req.AdminPasswordHash)); err != nil {
			return refuse(SetupInvalid, "The admin password hash is not a bcrypt hash")
		}
	} else if len(req.AdminPassword) < 8 {
		return refuse(SetupInvalid, "The password must be at least 8 characters")
	}
	if req.HydrationToken != "" && !ValidHydrationToken(req.HydrationToken) {
		return refuse(SetupInvalid, "The hydration token must be a lowercase UUID")
	}
	if req.Domain != "" && !validHostname(req.Domain) {
		return refuse(SetupInvalid, "The domain must be a lowercase hostname, with no scheme, port, path or wildcard")
	}

	// Only a host gives its address, and the site's secret is sent there. Without a
	// secret on this install the caller is a browser.
	if endpoint := strings.TrimSpace(req.SaaSEndpoint); endpoint != "" && (pkgconfig.ProvisioningSecret == "" || !ValidSaaSEndpoint(endpoint)) {
		return refuse(SetupInvalid, "This host is not known here")
	}

	registry := s.tenantManager.GetDetector().GetRegistry()

	if info, exists := registry.Tenants[req.TenantID]; exists {
		if req.TenantID != "default" || info.Status != "inactive" {
			return refuse(SetupConflict, "This tenant is already set up")
		}
	} else if req.TenantID != "default" {
		for _, dir := range []string{
			filepath.Join(pkgconfig.BackendPath, "config", req.TenantID),
			filepath.Join(pkgconfig.BackendPath, "db", req.TenantID),
		} {
			if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
				return refuse(SetupInvalid, "This tenant ID has files left on the server")
			}
		}
	}

	if req.TenantID != "default" {
		if req.Domain == "" {
			return refuse(SetupInvalid, "A domain is required")
		}
		if pkgconfig.MaxTenants > 0 && provisionedTenantCount(registry) >= pkgconfig.MaxTenants {
			return refuse(SetupConflict, "This server has no room for another tenant")
		}
	}

	if req.Domain != "" {
		if err := checkDomainFree(registry, req.TenantID, req.Domain); err != nil {
			return err
		}
	}
	return nil
}

// provisionedTenantCount counts the registry rows that are not "inactive": the tenants
// that hold a slot of MAX_TENANTS.
func provisionedTenantCount(registry *tenant.Registry) int {
	count := 0
	for _, info := range registry.Tenants {
		if info.Status != "inactive" {
			count++
		}
	}
	return count
}

// checkDomainFree applies the domain rule to a requested domain (decision 3(a)): the
// domain is refused if another tenant registers it in any form; its derived parent is
// refused only if another tenant registers that parent as one of its own domains, that
// is not as the parent of another of its domains (ResolveTenantByDomain's rule).
func checkDomainFree(registry *tenant.Registry, tenantID, domain string) error {
	domains := provisionDomains(domain)
	for otherID, info := range registry.Tenants {
		if otherID == tenantID {
			continue
		}
		hosts := registeredHosts(info.Domains)
		for _, host := range hosts {
			if host == domains[0] {
				return refuse(SetupConflict, "This domain is already registered to another tenant")
			}
			if len(domains) > 1 && host == domains[1] && !isInfrastructureParent(host, hosts) {
				return refuse(SetupConflict, "This domain's parent is registered to another tenant")
			}
		}
	}
	return nil
}

// isInfrastructureParent reports whether host is the parent of another of the same
// tenant's hosts.
func isInfrastructureParent(host string, hosts []string) bool {
	for _, other := range hosts {
		if strings.HasSuffix(other, "."+host) {
			return true
		}
	}
	return false
}

// ActivateTenant finalizes tenant setup by creating the database schema.
func (s *MultiTenantService) ActivateTenant(tenantID string) error {
	dbCtx, cancel := persistence.QueryContext()
	defer cancel()

	ctx, err := s.tenantManager.NewContextFromID(tenantID)
	if err != nil {
		return fmt.Errorf("failed to create context for activation: %w", err)
	}
	defer func() {
		if closeErr := ctx.Close(); closeErr != nil {
			s.logger.System().Warn("Failed to close activation context", "error", closeErr)
		}
	}()

	tableCreator := database.NewTableCreator()
	if err := tableCreator.CreateSchema(dbCtx, ctx.Database.Conn); err != nil {
		return fmt.Errorf("database schema creation failed: %w", err)
	}
	if err := tableCreator.SeedInitialContent(dbCtx, ctx.Database.Conn); err != nil {
		return fmt.Errorf("database seeding failed: %w", err)
	}

	adminEmail := ""
	if ctx.Config != nil && ctx.Config.BrandConfig != nil {
		adminEmail = ctx.Config.BrandConfig.AdminEmail
	}
	if err := database.EnsureMainAdmin(dbCtx, ctx.Database.Conn, adminEmail); err != nil {
		return fmt.Errorf("main admin seed failed: %w", err)
	}

	if err := s.updateTenantRegistry(tenantID, "active", nil); err != nil {
		return err
	}

	detector := s.tenantManager.GetDetector()
	if err := detector.RefreshRegistry(); err != nil {
		return fmt.Errorf("failed to refresh tenant registry: %w", err)
	}
	s.tenantManager.ReloadTenant(tenantID)

	s.logger.Tenant().Info("Tenant successfully activated", "tenantId", tenantID)
	return nil
}

// GetCapacity reports how many tenants hold a slot and whether another fits. It counts
// as the initialize check does; MAX_TENANTS 0 means no limit.
func (s *MultiTenantService) GetCapacity() (*CapacityResult, error) {
	currentTenants := provisionedTenantCount(s.tenantManager.GetDetector().GetRegistry())
	maxTenants := pkgconfig.MaxTenants
	if maxTenants == 0 {
		return &CapacityResult{Available: true, CurrentTenants: currentTenants}, nil
	}
	availableSlots := max(0, maxTenants-currentTenants)
	return &CapacityResult{
		Available:      availableSlots > 0,
		CurrentTenants: currentTenants,
		MaxTenants:     maxTenants,
		AvailableSlots: availableSlots,
	}, nil
}

func (s *MultiTenantService) saveTenantConfig(config *tenant.Config) error {
	configPath := filepath.Join(pkgconfig.BackendPath, "config", config.TenantID, "env.json")
	configDir := filepath.Dir(configPath)
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}

	configData, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}

	return utilities.WriteFileAtomic(configPath, configData, 0o600)
}

// updateTenantRegistry sets one tenant's row in tenants.json, read from disk under the
// registry lock and written atomically, then hands the written registry to the detector.
func (s *MultiTenantService) updateTenantRegistry(tenantID, status string, domains []string) error {
	registry, err := tenant.UpdateRegistry(func(r *tenant.Registry) error {
		info, exists := r.Tenants[tenantID]
		if !exists {
			info = tenant.Info{TenantID: tenantID}
		}
		info.Status = status
		if domains != nil {
			info.Domains = domains
		}
		r.Tenants[tenantID] = info
		return nil
	})
	if err != nil {
		return fmt.Errorf("failed to update registry: %w", err)
	}

	s.tenantManager.GetDetector().SetRegistry(registry)
	return nil
}

// GetTenantManager returns the tenant manager instance
func (s *MultiTenantService) GetTenantManager() *tenant.Manager {
	return s.tenantManager
}

func copyFile(src, dst string) (err error) {
	sourceFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := sourceFile.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()

	destFile, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := destFile.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()

	if _, err = io.Copy(destFile, sourceFile); err != nil {
		return err
	}

	return destFile.Sync()
}

func (s *MultiTenantService) copyDefaultStyles(tenantID string) error {
	sourceDir := filepath.Join("pkg", "styles")
	targetDir := filepath.Join(pkgconfig.BackendPath, "config", tenantID, "media", "css")

	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return fmt.Errorf("failed to create CSS directory: %w", err)
	}

	if err := copyFile(
		filepath.Join(sourceDir, "frontend.css"),
		filepath.Join(targetDir, "frontend.css"),
	); err != nil {
		return fmt.Errorf("failed to copy frontend.css: %w", err)
	}

	if err := copyFile(
		filepath.Join(sourceDir, "custom.css"),
		filepath.Join(targetDir, "custom.css"),
	); err != nil {
		return fmt.Errorf("failed to copy custom.css: %w", err)
	}

	if err := copyFile(
		filepath.Join(sourceDir, "storykeep.css"),
		filepath.Join(targetDir, "storykeep.css"),
	); err != nil {
		return fmt.Errorf("failed to copy storykeep.css: %w", err)
	}

	return nil
}

func (s *MultiTenantService) copyDefaultFonts(tenantID string) error {
	sourceDir := filepath.Join("pkg", "fonts")
	targetDir := filepath.Join(pkgconfig.BackendPath, "config", tenantID, "media", "fonts")

	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return fmt.Errorf("failed to create fonts directory: %w", err)
	}

	if err := copyFile(
		filepath.Join(sourceDir, "Inter-Regular.woff2"),
		filepath.Join(targetDir, "Inter-Regular.woff2"),
	); err != nil {
		return fmt.Errorf("failed to copy Inter-Regular.woff2: %w", err)
	}

	if err := copyFile(
		filepath.Join(sourceDir, "Inter-Bold.woff2"),
		filepath.Join(targetDir, "Inter-Bold.woff2"),
	); err != nil {
		return fmt.Errorf("failed to copy Inter-Bold.woff2: %w", err)
	}

	if err := copyFile(
		filepath.Join(sourceDir, "Inter-Black.woff2"),
		filepath.Join(targetDir, "Inter-Black.woff2"),
	); err != nil {
		return fmt.Errorf("failed to copy Inter-Black.woff2: %w", err)
	}

	return nil
}

// HasEmailService checks if the email service is configured and available.
func (s *MultiTenantService) HasEmailService() bool {
	return s.emailService != nil
}

func (s *MultiTenantService) copyDefaultDesigns(tenantID string) error {
	sourcePath := filepath.Join("pkg", "designs", "designLibrary.json")
	targetPath := filepath.Join(pkgconfig.BackendPath, "config", tenantID, "designLibrary.json")
	data, err := os.ReadFile(sourcePath)
	if err != nil {
		return err
	}
	return utilities.WriteFileAtomic(targetPath, data, 0o644)
}

// saveInitialBrandConfig writes the new tenant's brand.json; with no domain SITE_URL
// stays empty until the first branding save sets it.
func (s *MultiTenantService) saveInitialBrandConfig(tenantID, domain, adminEmail string) error {
	siteURL := ""
	if domain != "" {
		siteURL = fmt.Sprintf("https://%s", domain)
	}

	brandConfig := map[string]any{
		"SITE_URL":             siteURL,
		"HOME_SLUG":            "hello",
		"TRACTSTACK_HOME_SLUG": "HELLO",
		"THEME":                "light-bold",
		"ADMIN_EMAIL":          adminEmail,
	}

	configPath := filepath.Join(pkgconfig.BackendPath, "config", tenantID, "brand.json")

	data, err := json.MarshalIndent(brandConfig, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal initial brand config: %w", err)
	}

	return utilities.WriteFileAtomic(configPath, data, 0o644)
}

// CompleteSetup ends a tenant's hydration window: it clears the hydration token in
// env.json and in the published config. The caller is the tenant's signed-in admin
// (the route's middleware); the token is not a proof, since the browser never holds it.
func (s *MultiTenantService) CompleteSetup(tenantCtx *tenant.Context) error {
	tenantID := tenantCtx.TenantID

	// The inactive-tenant fallback context (no env.json yet) has no database and an
	// empty config: refuse it, so nothing is written for a tenant that is not set up.
	if tenantCtx.Database == nil {
		return fmt.Errorf("tenant %s is not set up", tenantID)
	}

	if _, err := s.configService.UpdateAdvanced(tenantCtx, func(cfg *tenant.Config) error {
		cfg.HydrationToken = ""
		return nil
	}); err != nil {
		return err
	}

	// Refresh Registry (to ensure status/domains are current, though token is gone)
	detector := s.tenantManager.GetDetector()
	if err := detector.RefreshRegistry(); err != nil {
		return fmt.Errorf("failed to refresh registry: %w", err)
	}

	s.logger.Tenant().Info("Setup completed and hydration token cleared", "tenantId", tenantID)
	return nil
}

// copyDefaultEmails recursively copies the baseline email JSON templates to the tenant's specific config directory.
// This includes pkg/emails/manifest.json (merged with the system default at list time) alongside category folders.
// filepath.Walk is required here because the emails directory contains domain-specific subdirectories (e.g., shopify/, system/).
func (s *MultiTenantService) copyDefaultEmails(tenantID string) error {
	sourceDir := filepath.Join("pkg", "emails")
	targetDir := filepath.Join(pkgconfig.BackendPath, "config", tenantID, "emails")

	return filepath.Walk(sourceDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil // If no defaults exist yet, gracefully skip
			}
			return err
		}

		relPath, err := filepath.Rel(sourceDir, path)
		if err != nil {
			return err
		}

		targetPath := filepath.Join(targetDir, relPath)

		if info.IsDir() {
			return os.MkdirAll(targetPath, 0o755)
		}

		return copyFile(path, targetPath)
	})
}

// copyDefaultRecipes recursively copies the baseline page recipes to the tenant's specific config directory.
// This includes pkg/recipes/manifest.json (merged with the system default at list time) alongside category folders.
func (s *MultiTenantService) copyDefaultRecipes(tenantID string) error {
	sourceDir := filepath.Join("pkg", "recipes")
	targetDir := filepath.Join(pkgconfig.BackendPath, "config", tenantID, "recipes")

	return filepath.Walk(sourceDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil // If no defaults exist yet, gracefully skip
			}
			return err
		}

		relPath, err := filepath.Rel(sourceDir, path)
		if err != nil {
			return err
		}

		targetPath := filepath.Join(targetDir, relPath)

		if info.IsDir() {
			return os.MkdirAll(targetPath, 0o755)
		}

		return copyFile(path, targetPath)
	})
}
