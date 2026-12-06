// Package tenant manages tenant-specific configurations and context,
// isolating multi-tenancy logic from the rest of the application.
package tenant

import (
	"errors"
	"fmt"
	"log"
	"sort"
	"sync"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/fts"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

// Back-off for a tenant that failed its boot steps: the first retry is allowed this
// long after the failure, and each failed retry doubles the wait up to the cap.
const (
	unavailableInitialBackoff = 30 * time.Second
	unavailableMaxBackoff     = 10 * time.Minute
)

// ErrTenantUnavailable is matched (errors.Is) by the error GetContext and
// NewContextFromID return for a tenant that failed its boot steps and is waiting
// for its next retry. The error is an *UnavailableError.
var ErrTenantUnavailable = errors.New("tenant unavailable")

// UnavailableError reports a tenant in the unavailable set and when it is next retried.
type UnavailableError struct {
	TenantID string
	RetryAt  time.Time
}

func (e *UnavailableError) Error() string {
	return fmt.Sprintf("tenant %s is unavailable until %s", e.TenantID, e.RetryAt.UTC().Format(time.RFC3339))
}

// Unwrap lets errors.Is(err, ErrTenantUnavailable) match.
func (e *UnavailableError) Unwrap() error {
	return ErrTenantUnavailable
}

// unavailableEntry records a tenant whose boot steps failed. It lives only in memory:
// it is never written to tenants.json or Info.Status.
type unavailableEntry struct {
	since     time.Time
	nextRetry time.Time
	attempts  int
}

// Manager coordinates tenant detection and context creation
type Manager struct {
	detector       *Detector
	cacheManager   *manager.Manager
	contexts       map[string]*Context
	contextMutexes sync.Map // Per-tenant mutexes for fine-grained locking
	globalMutex    sync.RWMutex
	logger         *logging.ChanneledLogger
	ftsService     *fts.Service

	unavailableMu sync.RWMutex
	unavailable   map[string]*unavailableEntry
	now           func() time.Time
}

// NewManager creates and initializes a new tenant manager. It fails when the tenant
// registry cannot be read.
func NewManager(logger *logging.ChanneledLogger) (*Manager, error) {
	detector, err := NewDetector(logger)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize tenant detector: %w", err)
	}

	cacheManager := manager.NewManager(logger)

	return &Manager{
		detector:     detector,
		cacheManager: cacheManager,
		contexts:     make(map[string]*Context),
		logger:       logger,
		unavailable:  make(map[string]*unavailableEntry),
		now:          time.Now,
	}, nil
}

func (m *Manager) tenantMutex(tenantID string) *sync.Mutex {
	tenantMutexInterface, _ := m.contextMutexes.LoadOrStore(tenantID, &sync.Mutex{})
	return tenantMutexInterface.(*sync.Mutex)
}

// GetContext returns the tenant's published context for the request, building it on
// first use.
func (m *Manager) GetContext(c *gin.Context) (*Context, error) {
	tenantID, err := m.detector.DetectTenant(c)
	if err != nil {
		return nil, fmt.Errorf("tenant detection failed: %w", err)
	}
	return m.getOrBuild(tenantID)
}

// NewContextFromID returns the tenant's published context, building it on first use.
// It does not re-read the config files: a published context changes only through
// Context.UpdateConfig and ReloadTenant.
func (m *Manager) NewContextFromID(tenantID string) (*Context, error) {
	return m.getOrBuild(tenantID)
}

// getOrBuild returns the cached context, or builds, stores and returns one under the
// tenant mutex. A failed build is not cached. A tenant in the unavailable set is checked
// before the cached-context lookup, so a context being built by a retry is never served
// before its boot steps pass. getOrBuild must not be called with the tenant mutex held.
func (m *Manager) getOrBuild(tenantID string) (*Context, error) {
	if m.isUnavailable(tenantID) {
		tenantMutex := m.tenantMutex(tenantID)
		tenantMutex.Lock()
		defer tenantMutex.Unlock()
		return m.retryUnavailable(tenantID)
	}

	if ctx := m.cachedContext(tenantID); ctx != nil {
		return ctx, nil
	}

	tenantMutex := m.tenantMutex(tenantID)
	tenantMutex.Lock()
	defer tenantMutex.Unlock()
	return m.cachedOrBuildLocked(tenantID)
}

// cachedContext returns the published context of a tenant, or nil when none is cached
// or its database is not set.
func (m *Manager) cachedContext(tenantID string) *Context {
	m.globalMutex.RLock()
	ctx, exists := m.contexts[tenantID]
	m.globalMutex.RUnlock()
	if exists && ctx.Database != nil && ctx.Database.Conn != nil {
		return ctx
	}
	return nil
}

// cachedOrBuildLocked runs with the tenant mutex held: it returns the cached context,
// or builds one and stores it.
func (m *Manager) cachedOrBuildLocked(tenantID string) (*Context, error) {
	if ctx := m.cachedContext(tenantID); ctx != nil {
		return ctx, nil
	}
	ctx, err := m.buildContext(tenantID)
	if err != nil {
		return nil, err
	}
	m.storeContext(ctx)
	return ctx, nil
}

func (m *Manager) storeContext(ctx *Context) {
	m.globalMutex.Lock()
	m.contexts[ctx.TenantID] = ctx
	m.globalMutex.Unlock()
}

func (m *Manager) isUnavailable(tenantID string) bool {
	m.unavailableMu.RLock()
	defer m.unavailableMu.RUnlock()
	_, exists := m.unavailable[tenantID]
	return exists
}

// retryUnavailable runs with the tenant mutex held. Inside the back-off window it
// returns an *UnavailableError without touching disk or database. After it, it re-runs
// the tenant's boot steps: on success the entry is cleared and the migrated context is
// returned; on failure the back-off doubles.
func (m *Manager) retryUnavailable(tenantID string) (*Context, error) {
	m.unavailableMu.RLock()
	entry, exists := m.unavailable[tenantID]
	var retryAt time.Time
	if exists {
		retryAt = entry.nextRetry
	}
	m.unavailableMu.RUnlock()

	if !exists {
		// Another request's retry succeeded while this one waited for the mutex.
		return m.cachedOrBuildLocked(tenantID)
	}

	if m.now().Before(retryAt) {
		return nil, &UnavailableError{TenantID: tenantID, RetryAt: retryAt}
	}

	if err := m.migrateTenant(tenantID); err != nil {
		next := m.markUnavailable(tenantID, err)
		return nil, &UnavailableError{TenantID: tenantID, RetryAt: next}
	}

	m.unavailableMu.Lock()
	delete(m.unavailable, tenantID)
	m.unavailableMu.Unlock()
	m.logger.System().Info("Tenant recovered after failing its boot steps", "tenantId", tenantID)

	m.globalMutex.RLock()
	ctx := m.contexts[tenantID]
	m.globalMutex.RUnlock()
	return ctx, nil
}

// markUnavailable records a failed boot step for a tenant and returns its next retry
// time. The first failure waits unavailableInitialBackoff; each later one doubles the
// wait, up to unavailableMaxBackoff. The full error goes to the log only.
func (m *Manager) markUnavailable(tenantID string, cause error) time.Time {
	now := m.now()

	m.unavailableMu.Lock()
	entry, exists := m.unavailable[tenantID]
	if !exists {
		entry = &unavailableEntry{since: now}
		m.unavailable[tenantID] = entry
	}
	entry.attempts++
	backoff := unavailableInitialBackoff
	for i := 1; i < entry.attempts && backoff < unavailableMaxBackoff; i++ {
		backoff *= 2
	}
	backoff = min(backoff, unavailableMaxBackoff)
	entry.nextRetry = now.Add(backoff)
	attempts := entry.attempts
	next := entry.nextRetry
	m.unavailableMu.Unlock()

	m.logger.System().Error("Tenant unavailable: boot steps failed",
		"tenantId", tenantID, "error", cause, "attempts", attempts, "retryAt", next)
	return next
}

// UnavailableTenants returns the tenants that failed their boot steps and are waiting
// for a retry, sorted.
func (m *Manager) UnavailableTenants() []string {
	m.unavailableMu.RLock()
	defer m.unavailableMu.RUnlock()
	ids := make([]string, 0, len(m.unavailable))
	for id := range m.unavailable {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// AvailableActiveTenants returns the tenants whose registry status is "active" and
// that are not in the unavailable set.
func (m *Manager) AvailableActiveTenants() []string {
	registry := m.detector.GetRegistry()
	ids := make([]string, 0, len(registry.Tenants))
	for tenantID, info := range registry.Tenants {
		if info.Status != "active" || m.isUnavailable(tenantID) {
			continue
		}
		ids = append(ids, tenantID)
	}
	sort.Strings(ids)
	return ids
}

// buildContext loads the tenant's config from disk, opens or reuses its pool and stamps
// the registry's status and domains. It stores nothing.
func (m *Manager) buildContext(tenantID string) (*Context, error) {
	config, err := LoadTenantConfig(tenantID, m.logger)
	if err != nil {
		return nil, fmt.Errorf("failed to load tenant config: %w", err)
	}

	db, err := NewDatabase(config, m.logger)
	if err != nil {
		return nil, fmt.Errorf("failed to create database connection: %w", err)
	}

	status := m.detector.GetTenantStatus(tenantID)

	var domains []string
	if registry := m.detector.GetRegistry(); registry != nil {
		if info, ok := registry.Tenants[tenantID]; ok {
			domains = info.Domains
		}
	}

	ctx := &Context{
		TenantID:     tenantID,
		Domains:      domains,
		Config:       config,
		Database:     db,
		Status:       status,
		CacheManager: m.cacheManager,
		Logger:       m.logger,
		ftsService:   m.ftsService,
		manager:      m,
	}

	return ctx, nil
}

// migrateTenant runs one tenant's boot steps: build its context, create the schema,
// repair content rows that point at missing rows, seed the main admin row and prime the
// FTS index if it is empty. Only when every step passes is the context stored. On any failure the tenant's cached context is evicted,
// so a half-built one is never served (A05-5), and the error is returned.
func (m *Manager) migrateTenant(tenantID string) error {
	ctx, err := m.buildContext(tenantID)
	if err != nil {
		m.InvalidateTenantContext(tenantID)
		return fmt.Errorf("context: %w", err)
	}

	// 1. Run schema migrations to ensure all tables and indexes exist (idempotent)
	tableCreator := database.NewTableCreator()
	if err := tableCreator.CreateSchema(ctx.Database.Conn); err != nil {
		m.InvalidateTenantContext(tenantID)
		return fmt.Errorf("schema: %w", err)
	}

	if err := database.RepairContentForeignKeys(ctx.Database.Conn, tenantID, m.logger); err != nil {
		m.InvalidateTenantContext(tenantID)
		return fmt.Errorf("foreign key repair: %w", err)
	}

	adminEmail := ""
	if ctx.Config != nil && ctx.Config.BrandConfig != nil {
		adminEmail = ctx.Config.BrandConfig.AdminEmail
	}
	if err := database.EnsureMainAdmin(ctx.Database.Conn, adminEmail); err != nil {
		m.InvalidateTenantContext(tenantID)
		return fmt.Errorf("main admin: %w", err)
	}

	// 2. Check if FTS tables are populated
	var paneCount, sfCount int

	err = ctx.Database.Conn.QueryRow("SELECT count(*) FROM pane_content_fts").Scan(&paneCount)
	if err != nil {
		m.logger.System().Debug("Could not query pane_content_fts table, assuming re-index is needed", "error", err, "tenantId", tenantID)
		paneCount = 0
	}

	err = ctx.Database.Conn.QueryRow("SELECT count(*) FROM storyfragment_metadata_fts").Scan(&sfCount)
	if err != nil {
		m.logger.System().Debug("Could not query storyfragment_metadata_fts table, assuming re-index is needed", "error", err, "tenantId", tenantID)
		sfCount = 0
	}

	needsReindex := false
	if paneCount == 0 || sfCount == 0 {
		needsReindex = true
	}

	// Only check resource_body_fts if COLLECTION_ROUTES is configured
	if len(config.CollectionRoutes) > 0 {
		var resourceCount int
		err = ctx.Database.Conn.QueryRow("SELECT count(*) FROM resource_body_fts").Scan(&resourceCount)
		if err != nil {
			m.logger.System().Debug("Could not query resource_body_fts table, assuming re-index is needed", "error", err, "tenantId", tenantID)
			resourceCount = 0
		}
		if resourceCount == 0 {
			needsReindex = true
		}
	}

	// 3. If any FTS tables are empty, trigger a one-time re-index
	if needsReindex {
		log.Printf("    %s▒▓ Priming FTS Index for: %s%s", "\033[35;1m", tenantID, "\033[0m")
		if err := database.ReindexFTSTables(ctx.Database.Conn, m.ftsService, m.logger); err != nil {
			// Log as a warning but don't prevent startup for FTS failure
			m.logger.System().Warn("FTS re-indexing failed for tenant", "error", err, "tenantId", tenantID)
		}
	}

	m.storeContext(ctx)
	return nil
}

// RunStartupMigrations runs every active or reserved tenant's boot steps. A tenant
// that fails is logged at Error, evicted and put in the unavailable set; the others
// carry on. Any other status is skipped.
func (m *Manager) RunStartupMigrations() {
	registry := m.GetDetector().GetRegistry()

	tenantIDs := make([]string, 0, len(registry.Tenants))
	for tenantID := range registry.Tenants {
		tenantIDs = append(tenantIDs, tenantID)
	}
	sort.Strings(tenantIDs)

	for _, tenantID := range tenantIDs {
		status := registry.Tenants[tenantID].Status
		if status != "active" && status != "reserved" {
			log.Printf("[MIGRATION] Skipping %s tenant: %s", status, tenantID)
			continue
		}

		log.Printf("[MIGRATION] Processing tenant: %s", tenantID)

		if err := m.migrateTenant(tenantID); err != nil {
			m.markUnavailable(tenantID, err)
		}
	}
}

// preActivateSingleTenant activates a reserved tenant during startup: a tenant whose
// initialize stopped after provisioning. RunStartupMigrations has already created its
// schema and main admin; this seeds the initial content (idempotent), writes "active"
// and the database type to tenants.json, and drops the cached "reserved" context. The
// context it builds is not cached.
func (m *Manager) preActivateSingleTenant(tenantID string) error {
	ctx, err := m.buildContext(tenantID)
	if err != nil {
		return fmt.Errorf("failed to create context for tenant %s: %w", tenantID, err)
	}
	defer func() {
		if err := ctx.Close(); err != nil {
			m.logger.System().Warn("Failed to close context in preActivateSingleTenant", "error", err, "tenantId", tenantID)
		}
	}()

	// Test database connection
	if err := ctx.Database.Conn.Ping(); err != nil {
		return fmt.Errorf("database connection test failed for tenant %s: %w", tenantID, err)
	}

	if err := database.NewTableCreator().SeedInitialContent(ctx.Database.Conn); err != nil {
		return fmt.Errorf("seeding failed for tenant %s: %w", tenantID, err)
	}

	dbType := "sqlite3"
	if ctx.Database.UseTurso {
		dbType = "turso"
	}
	registry, err := UpdateRegistry(func(r *Registry) error {
		info, exists := r.Tenants[tenantID]
		if !exists {
			return fmt.Errorf("tenant %s is not in the registry", tenantID)
		}
		info.Status = "active"
		info.DatabaseType = dbType
		r.Tenants[tenantID] = info
		return nil
	})
	if err != nil {
		return fmt.Errorf("failed to record tenant %s as active: %w", tenantID, err)
	}
	m.detector.SetRegistry(registry)
	m.ReloadTenant(tenantID)

	return nil
}

// GetCacheManager returns the cache manager for external access
func (m *Manager) GetCacheManager() *manager.Manager {
	return m.cacheManager
}

// GetDetector returns the detector for external access (needed by startup code)
func (m *Manager) GetDetector() *Detector {
	return m.detector
}

// Close cleans up all tenant contexts
func (m *Manager) Close() error {
	m.globalMutex.Lock()
	defer m.globalMutex.Unlock()

	for _, ctx := range m.contexts {
		if err := ctx.Close(); err != nil {
			continue
		}
	}

	m.contexts = make(map[string]*Context)
	return nil
}

// SetLogger sets the logger for the tenant manager after container initialization
func (m *Manager) SetLogger(logger *logging.ChanneledLogger) {
	m.logger = logger

	if m.detector != nil && logger != nil {
		m.detector.logger = logger
	}
}

// SetService sets the FTS service for the manager to pass to tenant contexts.
func (m *Manager) SetService(ftsService *fts.Service) {
	m.ftsService = ftsService
}

// GetLogger returns the logger for middleware access
func (m *Manager) GetLogger() *logging.ChanneledLogger {
	return m.logger
}

// InvalidateTenantContext removes a tenant context from cache to force recreation
func (m *Manager) InvalidateTenantContext(tenantID string) {
	m.globalMutex.Lock()
	defer m.globalMutex.Unlock()

	if ctx, exists := m.contexts[tenantID]; exists {
		if err := ctx.Close(); err != nil {
			m.logger.Tenant().Warn("Error closing tenant context during invalidation",
				"error", err, "tenantId", tenantID)
		}
		delete(m.contexts, tenantID)
		m.logger.Tenant().Debug("Tenant context invalidated", "tenantId", tenantID)
	}
}

// ReloadTenant drops the tenant's cached context, so the next get builds it from disk.
// It is for changes made outside Context.UpdateConfig: provisioning, activation and
// status changes. When the config on disk maps to a different pool than the cached
// context's, the old pool is taken out of the pool map and closed after poolCloseGrace,
// so requests still holding the old context can finish. It takes the tenant mutex.
func (m *Manager) ReloadTenant(tenantID string) {
	tenantMutex := m.tenantMutex(tenantID)
	tenantMutex.Lock()
	defer tenantMutex.Unlock()

	m.globalMutex.Lock()
	old, exists := m.contexts[tenantID]
	delete(m.contexts, tenantID)
	m.globalMutex.Unlock()

	if !exists || old.Database == nil || old.Database.Conn == nil {
		return
	}
	cfg, err := LoadTenantConfig(tenantID, m.logger)
	if err != nil {
		m.logger.Tenant().Warn("Tenant reloaded without a readable config; its pool is kept", "tenantId", tenantID, "error", err)
		return
	}
	if getPoolKey(cfg) != old.Database.poolKey {
		retirePool(old.Database, m.logger)
	}
	m.logger.Tenant().Debug("Tenant context reloaded", "tenantId", tenantID)
}

// EvictTenant drops a tenant's cached context and closes its pooled database at once.
// It is for a tenant whose files are about to be
// removed (a rolled-back initialize): a later tenant with the same id must open a new
// pool, never a handle to a deleted file. It takes the tenant mutex.
func (m *Manager) EvictTenant(tenantID string) {
	tenantMutex := m.tenantMutex(tenantID)
	tenantMutex.Lock()
	defer tenantMutex.Unlock()

	m.globalMutex.Lock()
	old, exists := m.contexts[tenantID]
	delete(m.contexts, tenantID)
	m.globalMutex.Unlock()

	if exists && old.Database != nil && old.Database.Conn != nil {
		closePool(old.Database, m.logger)
	}
	m.logger.Tenant().Info("Tenant evicted", "tenantId", tenantID)
}

// GetActiveTenantCount returns the number of active tenants
func (m *Manager) GetActiveTenantCount() (int, error) {
	// Use detector's in-memory registry instead of reading filesystem
	detector := m.GetDetector()
	registry := detector.GetRegistry()

	activeCount := 0
	for _, tenantInfo := range registry.Tenants {
		if tenantInfo.Status == "active" {
			activeCount++
		}
	}

	return activeCount, nil
}

// ValidatePreActivation verifies all tenants are active after pre-activation
func (m *Manager) ValidatePreActivation() error {
	log.Println("=== Validating pre-activation results ===")

	// Use detector's in-memory registry instead of reading filesystem
	detector := m.GetDetector()
	registry := detector.GetRegistry()

	if len(registry.Tenants) == 0 {
		log.Println("No tenants to validate")
		return nil
	}

	inactiveTenants := make([]string, 0)
	activeTenants := make([]string, 0)
	reservedTenants := make([]string, 0)

	for tenantID, tenantInfo := range registry.Tenants {
		switch tenantInfo.Status {
		case "active":
			activeTenants = append(activeTenants, tenantID)
		case "reserved":
			reservedTenants = append(reservedTenants, tenantID)
		default:
			inactiveTenants = append(inactiveTenants, tenantID)
		}
	}

	log.Printf("Active tenants: %v", activeTenants)
	if len(reservedTenants) > 0 {
		log.Printf("Reserved tenants (awaiting activation): %v", reservedTenants)
	}

	if len(inactiveTenants) > 0 {
		log.Printf("Inactive tenants (awaiting setup): %v", inactiveTenants)
	}

	log.Printf("✓ Validation passed - %d tenants active, %d reserved", len(activeTenants), len(reservedTenants))
	return nil
}

// PreActivateAllTenants activates all tenants in the registry during startup. A
// reserved tenant that fails is logged, evicted and put in the unavailable set; a
// tenant already in that set is skipped. Only a registry refresh failure is returned.
func (m *Manager) PreActivateAllTenants() error {
	detector := m.GetDetector()
	registry := detector.GetRegistry()

	if len(registry.Tenants) == 0 {
		return nil
	}

	for tenantID, tenantInfo := range registry.Tenants {
		// Only "reserved" tenants (which have config files) are pre-activated.
		if tenantInfo.Status != "reserved" || m.isUnavailable(tenantID) {
			continue
		}

		if err := m.preActivateSingleTenant(tenantID); err != nil {
			m.InvalidateTenantContext(tenantID)
			m.markUnavailable(tenantID, err)
		}
	}

	if err := detector.RefreshRegistry(); err != nil {
		return fmt.Errorf("failed to refresh detector registry: %w", err)
	}

	return nil
}
