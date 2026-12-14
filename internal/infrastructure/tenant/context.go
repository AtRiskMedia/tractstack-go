// Package tenant provides tenant context management for multi-tenant support.
package tenant

import (
	"github.com/AtRiskMedia/tractstack-go/internal/domain/analytics"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/repositories"
	domainUser "github.com/AtRiskMedia/tractstack-go/internal/domain/user"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/fts"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	persistenceAnalytics "github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/analytics"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/booking"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/bulk"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/emailoutbox"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/redirect"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/sale"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/shopifywebhook"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/transcript"
	persistenceUser "github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/user"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/videopipeline"
)

// Context holds tenant-specific request context. A context the manager publishes is
// never changed: config changes go through UpdateConfig, which publishes a new one.
type Context struct {
	TenantID     string
	Config       *Config
	Database     *Database
	Status       string
	CacheManager *manager.Manager
	Logger       *logging.ChanneledLogger
	ftsService   *fts.Service
	Domains      []string

	// manager publishes config changes (UpdateConfig); nil for contexts built by hand.
	manager *Manager
}

// Close cleans up the tenant context
func (ctx *Context) Close() error {
	if ctx.Database != nil {
		return ctx.Database.Close()
	}
	return nil
}

// GetTenantID returns the tenant ID for this context
func (ctx *Context) GetTenantID() string {
	return ctx.TenantID
}

// GetConfig returns the tenant configuration
func (ctx *Context) GetConfig() *Config {
	return ctx.Config
}

// GetDatabase returns the tenant database connection
func (ctx *Context) GetDatabase() *Database {
	return ctx.Database
}

// GetStatus returns the tenant status
func (ctx *Context) GetStatus() string {
	return ctx.Status
}

// GetCacheManager returns the cache manager
func (ctx *Context) GetCacheManager() *manager.Manager {
	return ctx.CacheManager
}

// GetLogger returns the channeled logger associated with the current tenant context.
func (ctx *Context) GetLogger() *logging.ChanneledLogger {
	return ctx.Logger
}

// IsActive returns true if the tenant is active
func (ctx *Context) IsActive() bool {
	return ctx.Status == "active"
}

// IsReserved returns true if the tenant is reserved (awaiting activation)
func (ctx *Context) IsReserved() bool {
	return ctx.Status == "reserved"
}

// GetDatabaseInfo returns database connection information for logging
func (ctx *Context) GetDatabaseInfo() string {
	if ctx.Database != nil {
		return ctx.Database.GetConnectionInfo()
	}
	return "no database connection"
}

// =============================================================================
// Repository Factory Methods
// =============================================================================

// EventRepo returns an analytics event repository instance.
func (ctx *Context) EventRepo() analytics.EventRepository {
	db := &database.DB{DB: ctx.Database.Conn}
	return persistenceAnalytics.NewSQLEventRepository(db, ctx.Logger)
}

// BeliefRepo returns a belief repository instance
func (ctx *Context) BeliefRepo() repositories.BeliefRepository {
	return content.NewBeliefRepository(ctx.Database.Conn, ctx.CacheManager, ctx.Logger)
}

// MenuRepo returns a menu repository instance
func (ctx *Context) MenuRepo() repositories.MenuRepository {
	return content.NewMenuRepository(ctx.Database.Conn, ctx.CacheManager, ctx.Logger)
}

// PaneRepo returns a pane repository instance
func (ctx *Context) PaneRepo() repositories.PaneRepository {
	return content.NewPaneRepository(ctx.Database.Conn, ctx.CacheManager, ctx.Logger, ctx.ftsService)
}

// ResourceRepo returns a resource repository instance
func (ctx *Context) ResourceRepo() repositories.ResourceRepository {
	return content.NewResourceRepository(ctx.Database.Conn, ctx.CacheManager, ctx.Logger, ctx.ftsService)
}

// StoryFragmentRepo returns a storyfragment repository instance
func (ctx *Context) StoryFragmentRepo() repositories.StoryFragmentRepository {
	return content.NewStoryFragmentRepository(ctx.Database.Conn, ctx.CacheManager, ctx.Logger, ctx.ftsService)
}

// TractStackRepo returns a tractstack repository instance
func (ctx *Context) TractStackRepo() repositories.TractStackRepository {
	return content.NewTractStackRepository(ctx.Database.Conn, ctx.CacheManager, ctx.Logger)
}

// EpinetRepo returns an epinet repository instance
func (ctx *Context) EpinetRepo() repositories.EpinetRepository {
	return content.NewEpinetRepository(ctx.Database.Conn, ctx.CacheManager, ctx.Logger)
}

// ImageFileRepo returns an imagefile repository instance
func (ctx *Context) ImageFileRepo() repositories.ImageFileRepository {
	return content.NewImageFileRepository(ctx.Database.Conn, ctx.CacheManager, ctx.Logger)
}

// BulkRepo returns a bulk repository instance for complex operations
func (ctx *Context) BulkRepo() bulk.QueryRepository {
	db := &database.DB{DB: ctx.Database.Conn}
	return bulk.NewRepository(db, ctx.Logger)
}

// LeadRepo returns a lead repository instance.
// It returns the interface type from the domain layer.
func (ctx *Context) LeadRepo() domainUser.LeadRepository {
	db := &database.DB{DB: ctx.Database.Conn}
	return persistenceUser.NewSQLLeadRepository(db, ctx.Logger)
}

// AdminRepo returns an admin repository instance.
func (ctx *Context) AdminRepo() domainUser.AdminRepository {
	db := &database.DB{DB: ctx.Database.Conn}
	return persistenceUser.NewSQLAdminRepository(db, ctx.Logger)
}

// AdminTokenRepo returns an admin token repository instance.
func (ctx *Context) AdminTokenRepo() domainUser.AdminTokenRepository {
	db := &database.DB{DB: ctx.Database.Conn}
	return persistenceUser.NewSQLAdminTokenRepository(db, ctx.Logger)
}

// LeadTokenRepo returns a lead codeword-reset token repository instance.
func (ctx *Context) LeadTokenRepo() domainUser.LeadTokenRepository {
	db := &database.DB{DB: ctx.Database.Conn}
	return persistenceUser.NewSQLLeadTokenRepository(db, ctx.Logger)
}

// FingerprintRepo returns a fingerprint repository instance.
// It returns the interface type from the domain layer.
func (ctx *Context) FingerprintRepo() domainUser.FingerprintRepository {
	db := &database.DB{DB: ctx.Database.Conn}
	return persistenceUser.NewSQLFingerprintRepository(db, ctx.Logger)
}

// VisitRepo returns a visit repository instance.
// It returns the interface type from the domain layer.
func (ctx *Context) VisitRepo() domainUser.VisitRepository {
	db := &database.DB{DB: ctx.Database.Conn}
	return persistenceUser.NewSQLVisitRepository(db, ctx.Logger)
}

// BookingRepo returns the repository for appointments
func (ctx *Context) BookingRepo() repositories.BookingRepository {
	return booking.NewBookingRepository(ctx.Database.Conn, ctx.Logger)
}

// SaleRepo returns the repository for paid Shopify receipt logs.
func (ctx *Context) SaleRepo() repositories.SaleRepository {
	return sale.NewSaleRepository(ctx.Database.Conn, ctx.Logger)
}

// VideoPipelineRepo returns the repository for video pipeline jobs and Bunny webhook events.
func (ctx *Context) VideoPipelineRepo() repositories.VideoPipelineRepository {
	return videopipeline.NewVideoPipelineRepository(ctx.Database.Conn, ctx.Logger)
}

// EmailOutboxRepo returns the repository for the durable email outbox.
func (ctx *Context) EmailOutboxRepo() repositories.EmailOutboxRepository {
	return emailoutbox.NewEmailOutboxRepository(ctx.Database.Conn, ctx.Logger)
}

// RedirectRepo returns the repository for the redirects for moved pages.
func (ctx *Context) RedirectRepo() repositories.RedirectRepository {
	return redirect.NewRedirectRepository(ctx.Database.Conn, ctx.Logger)
}

// ShopifyWebhookRepo returns the repository for recorded Shopify webhook deliveries.
func (ctx *Context) ShopifyWebhookRepo() repositories.ShopifyWebhookRepository {
	return shopifywebhook.NewShopifyWebhookRepository(ctx.Database.Conn, ctx.Logger)
}

// TranscriptRepo returns the repository for stored video transcripts.
func (ctx *Context) TranscriptRepo() repositories.TranscriptRepository {
	return transcript.NewTranscriptRepository(ctx.Database.Conn, ctx.Logger)
}

// TranscriptEditsRepo returns the repository for the corrections of stored transcripts.
func (ctx *Context) TranscriptEditsRepo() repositories.TranscriptEditsRepository {
	return transcript.NewTranscriptEditsRepository(ctx.Database.Conn, ctx.Logger)
}

// TranscriptMomentRepo returns the repository for the moments of stored transcripts.
func (ctx *Context) TranscriptMomentRepo() repositories.TranscriptMomentRepository {
	return transcript.NewTranscriptMomentRepository(ctx.Database.Conn, ctx.Logger)
}
