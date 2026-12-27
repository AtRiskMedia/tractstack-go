// Package container provides dependency injection for all singleton services
package container

import (
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/AtRiskMedia/tractstack-go/internal/application/press"
	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/user"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/email"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/fts"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/messaging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/templates"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// Container holds all singleton services and infrastructure dependencies
type Container struct {
	// Content Services
	MenuService                 *services.MenuService
	PaneService                 *services.PaneService
	ResourceService             *services.ResourceService
	StoryFragmentService        *services.StoryFragmentService
	TractStackService           *services.TractStackService
	BeliefService               *services.BeliefService
	ImageFileService            *services.ImageFileService
	EpinetService               *services.EpinetService
	ContentMapService           *services.ContentMapService
	OrphanAnalysisService       *services.OrphanAnalysisService
	RedirectService             *services.RedirectService
	CampaignService             *services.CampaignService
	FontService                 *services.FontService
	Press                       *press.Service
	LeadListService             *services.LeadListService
	BeliefRegistryService       *services.BeliefRegistryService
	WarmingService              *services.WarmingService
	RegistryRebuildOrchestrator *services.RegistryRebuildOrchestrator
	SearchService               *services.SearchService
	BookingService              *services.BookingService
	SaleService                 *services.SaleService
	BookingReconciliationWorker *services.BookingReconciliationWorker

	// Fragment Services
	SessionBeliefService *services.SessionBeliefService
	WidgetContextService *services.WidgetContextService
	FragmentService      *services.FragmentService
	UnsetButtonRenderer  *templates.UnsetButtonRenderer

	// Analytics Services
	AnalyticsService          *services.AnalyticsService
	DashboardAnalyticsService *services.DashboardAnalyticsService
	EpinetAnalyticsService    *services.EpinetAnalyticsService
	LeadAnalyticsService      *services.LeadAnalyticsService
	ContentAnalyticsService   *services.ContentAnalyticsService

	// System & State Services
	AuthService                 *services.AuthService
	AdminAccountService         *services.AdminAccountService
	SessionService              *services.SessionService
	EventProcessingService      *services.EventProcessingService
	DBService                   *services.DBService
	ConfigService               *services.ConfigService
	EmailTemplateService        *services.EmailTemplateService
	PageRecipeService           *services.PageRecipeService
	EmailWorker                 *services.EmailWorker
	GoogleOAuthService          *services.GoogleOAuthService
	GoogleCalendarService       *services.GoogleCalendarService
	YouTubeService              *services.YouTubeService
	YouTubeWorker               *services.YouTubeWorker
	HostedService               *services.HostedService
	TailwindService             *services.TailwindService
	MultiTenantService          *services.MultiTenantService
	LLMService                  *services.LLMService
	LogBroadcaster              *logging.LogBroadcaster
	Broadcaster                 messaging.Broadcaster
	SysOpBroadcaster            *messaging.SysOpBroadcaster
	SysOpService                *services.SysOpService
	ShopifyService              *services.ShopifyService
	ShopifyReconciliationWorker *services.ShopifyReconciliationWorker
	ShopifyWebhookWorker        *services.ShopifyWebhookWorker
	BunnyService                *services.BunnyService
	AssemblyAITranscriptService *services.AssemblyAITranscriptService
	VideoPipelineService        *services.VideoPipelineService
	VideoPipelineWorker         *services.VideoPipelineWorker
	TranscriptService           *services.TranscriptService
	Service                     *fts.Service
	ExtendAssetService          *services.ExtendAssetService
	ExtendSourceService         *services.ExtendSourceService
	ExtendRegistryService       *services.ExtendRegistryService
	ExtendUsageService          *services.ExtendUsageService
	ExtendRebuildService        *services.ExtendRebuildService
	DomainsService              *services.DomainsService
	ExtendCustomCSSService      *services.ExtendCustomCSSService
	ExtendHistoryService        *services.ExtendHistoryService

	// Infrastructure Dependencies
	TenantManager  *tenant.Manager
	CacheManager   *manager.Manager
	Logger         *logging.ChanneledLogger
	EmailService   email.Service
	LeadRepository user.LeadRepository
}

// NewContainer creates and wires all singleton services
func NewContainer(tenantManager *tenant.Manager, cacheManager *manager.Manager) *Container {
	// Initialize observability infrastructure

	loggerConfig := logging.DefaultLoggerConfig()
	loggerConfig.LogDirectory = filepath.Join(config.BackendPath, "log")

	switch strings.ToUpper(config.LogVerbosity) {
	case "TRACE":
		loggerConfig.DefaultLevel = slog.LevelDebug - 4
	case "DEBUG":
		loggerConfig.DefaultLevel = slog.LevelDebug
	case "INFO":
		loggerConfig.DefaultLevel = slog.LevelInfo
	case "WARN":
		loggerConfig.DefaultLevel = slog.LevelWarn
	case "ERROR":
		loggerConfig.DefaultLevel = slog.LevelError
	default:
		loggerConfig.DefaultLevel = slog.LevelInfo
	}
	loggerConfig.ChannelLevels = make(map[logging.Channel]slog.Level)

	logger, err := logging.NewChanneledLogger(loggerConfig)
	if err != nil {
		panic("Failed to initialize logger: " + err.Error())
	}
	logger.Startup().Info("Channeled logger initialized successfully", "logDirectory", loggerConfig.LogDirectory)

	// Each send reads the tenant's published config (a cached context, not a disk read).
	emailService := email.NewService(func(tenantID string) (*tenant.Config, error) {
		tenantCtx, err := tenantManager.NewContextFromID(tenantID)
		if err != nil {
			return nil, err
		}
		return tenantCtx.Config, nil
	})
	logger.Startup().Info("Email service ready; tenant email readiness checked at send time")

	llmService := services.NewLLMService(logger)
	ftsService := fts.NewService(logger)
	beliefEvaluationService := services.NewBeliefEvaluationService()
	beliefRegistryService := services.NewBeliefRegistryService(logger)
	sessionBeliefService := services.NewSessionBeliefService()
	widgetContextService := services.NewWidgetContextService(sessionBeliefService)
	unsetButtonRenderer := templates.NewUnsetButtonRenderer()
	fragmentService := services.NewFragmentService(
		widgetContextService,
		sessionBeliefService,
		beliefEvaluationService,
		logger,
		unsetButtonRenderer,
	)

	// --- Core Content Services (Ordered by Dependency) ---
	contentMapService := services.NewContentMapService(logger)
	imageFileService := services.NewImageFileService(logger)
	resourceService := services.NewResourceService(logger, imageFileService)

	// Shopify integration with now-defined ResourceService
	shopifyService := services.NewShopifyService(logger, tenantManager, resourceService)
	shopifyReconciliationWorker := services.NewShopifyReconciliationWorker(shopifyService, tenantManager, logger)

	// Bunny Stream integration (video resources)
	bunnyService := services.NewBunnyService(logger, tenantManager, resourceService)

	// Video pipeline (upload, encode, transcribe on request)
	assemblyAITranscriptService := services.NewAssemblyAITranscriptService(logger)
	videoPipelineService := services.NewVideoPipelineService(logger, bunnyService, resourceService, assemblyAITranscriptService)
	videoPipelineWorker := services.NewVideoPipelineWorker(videoPipelineService, tenantManager, logger)
	transcriptService := services.NewTranscriptService(logger)

	emailConfigLoader := tenant.NewLocalEmailConfigLoader()
	emailTemplateService := services.NewEmailTemplateService(emailConfigLoader, logger)
	emailWorker := services.NewEmailWorker(emailService, emailTemplateService, tenantManager, logger)

	recipeConfigLoader := tenant.NewLocalRecipeConfigLoader()
	pageRecipeService := services.NewPageRecipeService(recipeConfigLoader, llmService, transcriptService, logger)

	beliefBroadcastService := services.NewBeliefBroadcastService(cacheManager, beliefRegistryService, tenantManager)
	sessionService := services.NewSessionService(beliefBroadcastService, logger)
	eventProcessingService := services.NewEventProcessingService(beliefBroadcastService, beliefEvaluationService, logger)
	dbService := services.NewDBService(logger)
	configService := services.NewConfigService(logger)
	authService := services.NewAuthService(logger, emailWorker, configService)
	adminAccountService := services.NewAdminAccountService(logger, authService)
	googleOAuthService := services.NewGoogleOAuthService(logger)
	googleCalendarService := services.NewGoogleCalendarService(logger, googleOAuthService, configService)
	youtubeService := services.NewYouTubeService(logger, googleOAuthService, configService, resourceService)
	youtubeWorker := services.NewYouTubeWorker(youtubeService, tenantManager, logger)

	registryRebuildOrchestrator := services.NewRegistryRebuildOrchestrator(
		logger,
		tenantManager,
		beliefRegistryService,
	)

	// Create PaneService, injecting the orchestrator and other dependencies.
	paneService := services.NewPaneService(
		logger,
		registryRebuildOrchestrator,
		llmService,
		resourceService,
	)

	storyFragmentService := services.NewStoryFragmentService(logger, sessionBeliefService, beliefRegistryService)
	tractStackService := services.NewTractStackService(logger)
	menuService := services.NewMenuService(logger)
	beliefService := services.NewBeliefService(logger)
	epinetService := services.NewEpinetService(logger)
	searchService := services.NewSearchService(logger, paneService, storyFragmentService, resourceService, contentMapService)
	bookingService := services.NewBookingService(logger, resourceService, emailWorker, googleCalendarService)
	saleService := services.NewSaleService(resourceService, bookingService, emailWorker, logger)
	shopifyWebhookWorker := services.NewShopifyWebhookWorker(tenantManager, saleService, shopifyService, resourceService, emailWorker, logger)
	bookingReconciliationWorker := services.NewBookingReconciliationWorker(tenantManager, bookingService, logger)

	// Create WarmingService, now injecting all its required content service dependencies.
	warmingService := services.NewWarmingService(
		logger,
		sessionBeliefService,
		tractStackService,
		storyFragmentService,
		paneService,
		menuService,
		resourceService,
		beliefService,
		epinetService,
		imageFileService,
		contentMapService,
	)

	tailwindService := services.NewTailwindService(paneService, configService, logger)

	multiTenantService := services.NewMultiTenantService(tenantManager, emailService, configService, logger)
	logBroadcaster := logging.GetBroadcaster()
	broadcaster := messaging.NewSSEBroadcaster(logger)
	sysOpService := services.NewSysOpService(
		cacheManager,
		tenantManager,
		contentMapService,
		logger,
	)
	sysOpBroadcaster := messaging.NewSysOpBroadcaster(cacheManager, logger)
	go sysOpBroadcaster.Run()

	extendAssetService := services.NewExtendAssetService(logger)
	extendSourceService := services.NewExtendSourceService(logger)
	extendRegistryService := services.NewExtendRegistryService(logger)
	extendUsageService := services.NewExtendUsageService(tenantManager, logger)
	extendRegistryService.SetUsageService(extendUsageService)
	extendRebuildService := services.NewExtendRebuildService(logger)
	domainsService := services.NewDomainsService(logger)
	extendCustomCSSService := services.NewExtendCustomCSSService(configService, logger)
	extendHistoryService := services.NewExtendHistoryService(logger)
	extendHistoryService.SetCustomCSSService(extendCustomCSSService)
	extendAssetService.SetHistory(extendHistoryService)
	extendSourceService.SetHistory(extendHistoryService)
	extendRegistryService.SetHistory(extendHistoryService)
	extendCustomCSSService.SetHistory(extendHistoryService)
	extendRebuildService.SetHistory(extendHistoryService)

	logger.Startup().Info("Dependency injection container services initialized")

	return &Container{
		// Content Services
		MenuService:                 menuService,
		PaneService:                 paneService,
		ResourceService:             resourceService,
		StoryFragmentService:        storyFragmentService,
		TractStackService:           tractStackService,
		BeliefService:               beliefService,
		ImageFileService:            imageFileService,
		EpinetService:               epinetService,
		ContentMapService:           contentMapService,
		OrphanAnalysisService:       services.NewOrphanAnalysisService(logger),
		RedirectService:             services.NewRedirectService(logger),
		CampaignService:             services.NewCampaignService(logger),
		FontService:                 services.NewFontService(configService, logger),
		Press:                       press.NewService(llmService, youtubeService, epinetService, logger),
		LeadListService:             services.NewLeadListService(logger),
		BeliefRegistryService:       beliefRegistryService,
		WarmingService:              warmingService,
		RegistryRebuildOrchestrator: registryRebuildOrchestrator,
		SearchService:               searchService,
		BookingService:              bookingService,
		SaleService:                 saleService,
		BookingReconciliationWorker: bookingReconciliationWorker,

		// Fragment Services
		SessionBeliefService: sessionBeliefService,
		WidgetContextService: widgetContextService,
		FragmentService:      fragmentService,
		UnsetButtonRenderer:  unsetButtonRenderer,

		// Analytics Services
		AnalyticsService:          services.NewAnalyticsService(broadcaster, logger),
		DashboardAnalyticsService: services.NewDashboardAnalyticsService(logger),
		EpinetAnalyticsService:    services.NewEpinetAnalyticsService(logger),
		LeadAnalyticsService:      services.NewLeadAnalyticsService(logger),
		ContentAnalyticsService:   services.NewContentAnalyticsService(logger),

		// System & State Services
		AuthService:                 authService,
		AdminAccountService:         adminAccountService,
		SessionService:              sessionService,
		EventProcessingService:      eventProcessingService,
		DBService:                   dbService,
		ConfigService:               configService,
		EmailTemplateService:        emailTemplateService,
		PageRecipeService:           pageRecipeService,
		EmailWorker:                 emailWorker,
		GoogleOAuthService:          googleOAuthService,
		GoogleCalendarService:       googleCalendarService,
		YouTubeService:              youtubeService,
		YouTubeWorker:               youtubeWorker,
		HostedService:               services.NewHostedService(llmService, configService, tenantManager, logger),
		TailwindService:             tailwindService,
		MultiTenantService:          multiTenantService,
		LLMService:                  llmService,
		LogBroadcaster:              logBroadcaster,
		Broadcaster:                 broadcaster,
		SysOpService:                sysOpService,
		SysOpBroadcaster:            sysOpBroadcaster,
		ShopifyService:              shopifyService,
		ShopifyReconciliationWorker: shopifyReconciliationWorker,
		ShopifyWebhookWorker:        shopifyWebhookWorker,
		BunnyService:                bunnyService,
		AssemblyAITranscriptService: assemblyAITranscriptService,
		VideoPipelineService:        videoPipelineService,
		VideoPipelineWorker:         videoPipelineWorker,
		TranscriptService:           transcriptService,
		Service:                     ftsService,
		ExtendAssetService:          extendAssetService,
		ExtendSourceService:         extendSourceService,
		ExtendRegistryService:       extendRegistryService,
		ExtendUsageService:          extendUsageService,
		ExtendRebuildService:        extendRebuildService,
		DomainsService:              domainsService,
		ExtendCustomCSSService:      extendCustomCSSService,
		ExtendHistoryService:        extendHistoryService,

		// Infrastructure
		TenantManager: tenantManager,
		CacheManager:  cacheManager,
		Logger:        logger,
		EmailService:  emailService,
	}
}
