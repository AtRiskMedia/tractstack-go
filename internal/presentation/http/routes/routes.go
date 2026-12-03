// Package routes provides HTTP route configuration for the presentation layer.
package routes

import (
	"github.com/AtRiskMedia/tractstack-go/internal/application/container"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/handlers"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

// SetupRoutes configures all HTTP routes and middleware with dependency injection.
func SetupRoutes(container *container.Container) *gin.Engine {
	r := gin.Default()

	r.Use(middleware.CORSMiddleware(container.TenantManager))

	// Serve static SysOp dashboard files from the /sysop URL.
	r.Static("/sysop", "web/sysop")
	r.StaticFile("/favicon.ico", "web/sysop/favicon.ico")

	// Initialize handlers
	menuHandlers := handlers.NewMenuHandlers(container.MenuService, container.Logger, container.PerfTracker)
	paneHandlers := handlers.NewPaneHandlers(container.PaneService, container.Logger, container.PerfTracker)
	resourceHandlers := handlers.NewResourceHandlers(container.ResourceService, container.ImageFileService, container.Logger, container.PerfTracker)
	storyFragmentHandlers := handlers.NewStoryFragmentHandlers(container.StoryFragmentService, container.FragmentService, container.BeliefRegistryService, container.Logger, container.PerfTracker)
	tractStackHandlers := handlers.NewTractStackHandlers(container.TractStackService, container.Logger, container.PerfTracker)
	beliefHandlers := handlers.NewBeliefHandlers(container.BeliefService, container.Logger, container.PerfTracker)
	imageFileHandlers := handlers.NewImageFileHandlers(container.ImageFileService, container.Logger, container.PerfTracker)
	epinetHandlers := handlers.NewEpinetHandlers(container.EpinetService, container.Logger, container.PerfTracker)
	contentMapHandlers := handlers.NewContentMapHandlers(container.ContentMapService, container.Logger, container.PerfTracker)
	orphanHandlers := handlers.NewOrphanAnalysisHandlers(container.OrphanAnalysisService, container.Logger, container.PerfTracker)
	configHandlers := handlers.NewConfigHandlers(container.ConfigService, container.BunnyService, container.Logger, container.PerfTracker)
	fragmentHandlers := handlers.NewFragmentHandlers(container.FragmentService, container.Logger, container.PerfTracker)
	analyticsHandlers := handlers.NewAnalyticsHandlers(
		container.AnalyticsService,
		container.DashboardAnalyticsService,
		container.EpinetAnalyticsService,
		container.LeadAnalyticsService,
		container.ContentAnalyticsService,
		container.WarmingService,
		container.TenantManager,
		container.Logger,
		container.PerfTracker,
	)
	authHandlers := handlers.NewAuthHandlers(container.AuthService, container.Logger, container.PerfTracker)
	adminAccountHandlers := handlers.NewAdminAccountHandlers(container.AdminAccountService, container.Logger, container.PerfTracker)
	visitHandlers := handlers.NewVisitHandlers(container.SessionService, container.AuthService, container.Broadcaster, container.Logger, container.PerfTracker)
	stateHandlers := handlers.NewStateHandlers(container.EventProcessingService, container.Broadcaster, container.Logger, container.PerfTracker)
	dbHandlers := handlers.NewDBHandlers(container.DBService, container.Logger, container.PerfTracker, container.TenantManager)
	sysopHandlers := handlers.NewSysOpHandlers(container)
	multiTenantHandlers := handlers.NewMultiTenantHandlers(container.MultiTenantService, container.Logger, container.PerfTracker)
	aaiHandlers := handlers.NewAAIHandlers(container.AAIService, container.Logger, container.PerfTracker)
	tailwindHandlers := handlers.NewTailwindHandlers(container.TailwindService, container.Logger, container.PerfTracker)
	searchHandlers := handlers.NewSearchHandlers(container.SearchService, container.Logger, container.PerfTracker)
	shopifyHandlers := handlers.NewShopifyHandlers(container.ShopifyService, container.ResourceService, container.SaleService, container.Logger, container.PerfTracker)
	bunnyHandlers := handlers.NewBunnyHandlers(container.BunnyService, container.VideoPipelineService, container.Logger, container.PerfTracker)
	transcriptHandlers := handlers.NewTranscriptHandlers(container.TranscriptService, container.Logger, container.PerfTracker)
	bookingHandlers := handlers.NewBookingHandlers(container.BookingService, container.Logger, container.PerfTracker)
	saleHandlers := handlers.NewSaleHandlers(container.SaleService, container.Logger, container.PerfTracker)
	emailTemplateHandlers := handlers.NewEmailTemplateHandlers(container.EmailTemplateService, container.Logger, container.PerfTracker)
	pageRecipeHandlers := handlers.NewPageRecipeHandlers(container.PageRecipeService, container.Logger, container.PerfTracker)
	youtubeHandlers := handlers.NewYouTubeHandlers(container.YouTubeService, container.Logger, container.PerfTracker)
	googleHandlers := handlers.NewGoogleHandlers(container.GoogleOAuthService, container.YouTubeService, container.ConfigService, container.Logger, container.PerfTracker)
	extendAssetHandlers := handlers.NewExtendAssetHandlers(container.ExtendAssetService, container.Logger, container.PerfTracker)
	extendSourceHandlers := handlers.NewExtendSourceHandlers(
		container.ExtendSourceService,
		container.ExtendRegistryService,
		container.ExtendUsageService,
		container.Logger,
		container.PerfTracker,
	)
	extendRebuildHandlers := handlers.NewExtendRebuildHandlers(
		container.ExtendRebuildService,
		container.Logger,
		container.PerfTracker,
	)
	extendCustomCSSHandlers := handlers.NewExtendCustomCSSHandlers(
		container.ExtendCustomCSSService,
		container.Logger,
		container.PerfTracker,
	)
	extendHistoryHandlers := handlers.NewExtendHistoryHandlers(
		container.ExtendHistoryService,
		container.ExtendRegistryService,
		container.TenantManager,
		container.Logger,
		container.PerfTracker,
	)

	r.GET("/health", func(c *gin.Context) {
		c.JSON(200, gin.H{"status": "alive"})
	})

	sysopAPI := r.Group("/api/sysop")
	{
		sysopAPI.GET("/auth", sysopHandlers.AuthCheck)
		sysopAPI.POST("/login", sysopHandlers.Login)

		// SysOp Authenticated endpoints
		sysopAPI.Use(sysopHandlers.SysOpAuthMiddleware())
		{
			sysopAPI.GET("/tenants", sysopHandlers.GetTenants)
			sysopAPI.GET("/activity", sysopHandlers.GetActivityMetrics)
			sysopAPI.POST("/tenant-token", sysopHandlers.GetTenantToken)
			sysopAPI.GET("/logs/levels", sysopHandlers.GetLogLevels)
			sysopAPI.POST("/logs/levels", sysopHandlers.SetLogLevel)
			sysopAPI.GET("/orphan-analysis", sysopHandlers.GetOrphanAnalysis)
			sysopAPI.GET("/ws/session-map", sysopHandlers.HandleSessionMapStream)
			sysopAPI.GET("/graph", sysopHandlers.GetActivityGraph)
		}
	}
	r.GET("/sysop-logs/stream", sysopHandlers.StreamLogs)

	// Multi-tenant provisioning routes (conditional)
	if config.EnableMultiTenant {
		tenantAPI := r.Group("/api/v1/tenant")
		{
			tenantAPI.GET("/capacity", multiTenantHandlers.HandleGetCapacity)
		}
	}

	setupAPI := r.Group("/api/v1/setup")
	setupAPI.Use(middleware.CORSMiddleware(container.TenantManager))
	{
		setupAPI.POST("/initialize", multiTenantHandlers.HandleSetupInitialize)
	}

	// Public domain resolution endpoint (no tenant context required)
	r.GET("/api/v1/resolve-domain", multiTenantHandlers.HandleResolveDomain)
	hooksAPI := r.Group("/api/v1/hooks")
	hooksAPI.Use(middleware.TenantMiddleware(container.TenantManager, container.PerfTracker))
	hooksAPI.POST("/shopify", shopifyHandlers.HandleWebhook)
	hooksAPI.POST("/bunny", bunnyHandlers.HandleBunnyWebhook)
	hooksAPI.POST("/aai", bunnyHandlers.HandleAAIWebhook)
	hooksAPI.GET("/youtube", youtubeHandlers.HandleWebSubVerify)
	hooksAPI.POST("/youtube", youtubeHandlers.HandleWebSubNotification)

	// API routes with tenant middleware
	api := r.Group("/api/v1")
	api.Use(middleware.TenantMiddleware(container.TenantManager, container.PerfTracker))
	api.Use(middleware.DomainValidationMiddleware(container.TenantManager))
	{
		api.GET("/setup/suitcase", multiTenantHandlers.HandleFetchSuitcase)
		api.POST("/setup/complete", multiTenantHandlers.HandleSetupComplete)

		api.GET("/shopify/products", authHandlers.AuthMiddleware(), shopifyHandlers.HandleGetProducts)
		api.POST("/shopify/checkout", shopifyHandlers.HandleCreateCheckout)
		api.GET("/bunny/videos", authHandlers.AuthMiddleware(), bunnyHandlers.HandleGetVideos)
		api.POST("/bunny/import", authHandlers.AuthMiddleware(), bunnyHandlers.HandleImport)
		api.POST("/bunny/uploads", authHandlers.AuthMiddleware(), bunnyHandlers.HandleCreateUpload)
		api.DELETE("/bunny/uploads/:resourceId", authHandlers.AuthMiddleware(), bunnyHandlers.HandleCancelUpload)
		api.POST("/bunny/videos/:resourceId/transcribe", authHandlers.AuthMiddleware(), bunnyHandlers.HandleTranscribe)
		api.POST("/bunny/videos/:resourceId/page", authHandlers.AuthMiddleware(), bunnyHandlers.HandleLinkPage)
		api.GET("/youtube/channel", authHandlers.AuthMiddleware(), youtubeHandlers.HandleGetChannel)
		api.GET("/youtube/videos", authHandlers.AuthMiddleware(), youtubeHandlers.HandleGetVideos)
		api.GET("/youtube/videos/resolve", authHandlers.AuthMiddleware(), youtubeHandlers.HandleResolveVideo)
		api.GET("/youtube/playlists", authHandlers.AuthMiddleware(), youtubeHandlers.HandleGetPlaylists)
		api.POST("/youtube/import", authHandlers.AuthMiddleware(), youtubeHandlers.HandleImport)
		api.POST("/youtube/sync/:videoId", authHandlers.AuthMiddleware(), youtubeHandlers.HandleSync)
		api.POST("/youtube/reconcile", authHandlers.AuthMiddleware(), youtubeHandlers.HandleReconcile)
		api.POST("/youtube/websub/subscribe", authHandlers.AuthMiddleware(), youtubeHandlers.HandleSubscribe)
		api.GET("/youtube/settings", authHandlers.AuthMiddleware(), youtubeHandlers.HandleGetSettings)
		api.PUT("/youtube/settings", authHandlers.AuthMiddleware(), youtubeHandlers.HandleUpdateSettings)
		api.GET("/bunny/libraries", authHandlers.AuthMiddleware(), authHandlers.AdminOnlyMiddleware(), bunnyHandlers.HandleGetLibraries)
		api.GET("/bunny/library/status", authHandlers.AuthMiddleware(), authHandlers.AdminOnlyMiddleware(), bunnyHandlers.HandleGetLibraryStatus)
		api.POST("/bunny/library/apply-recommended", authHandlers.AuthMiddleware(), authHandlers.AdminOnlyMiddleware(), bunnyHandlers.HandleApplyRecommended)
		api.GET("/bookings/availability", bookingHandlers.HandleGetAvailability)
		api.POST("/bookings/hold", bookingHandlers.HandleHoldSlot)
		api.POST("/bookings/confirm", bookingHandlers.HandleConfirmBooking)
		api.DELETE("/bookings/hold/:traceId", bookingHandlers.HandleReleaseHold)
		api.GET("/google/oauth/callback", googleHandlers.HandleOAuthCallback)
		api.POST("/auth/verify-lead", authHandlers.HandleVerifyLead)
		api.POST("/auth/lookup-lead", authHandlers.HandleLookupLead)

		// Protected Booking endpoints (Admin/Editor)
		protectedBookings := api.Group("/bookings")
		protectedBookings.Use(authHandlers.AuthMiddleware())
		{
			protectedBookings.GET("/list", bookingHandlers.HandleListBookings)
			protectedBookings.GET("/metrics", bookingHandlers.HandleGetMetrics)
			protectedBookings.POST("/:traceId/cancel", bookingHandlers.HandleCancelBooking)
		}

		// Protected Sales endpoints (Admin/Editor)
		protectedSales := api.Group("/sales")
		protectedSales.Use(authHandlers.AuthMiddleware())
		{
			protectedSales.GET("/list", saleHandlers.HandleListSales)
			protectedSales.GET("/metrics", saleHandlers.HandleGetMetrics)
		}

		// Protected Transcripts endpoints (Admin/Editor)
		protectedTranscripts := api.Group("/transcripts")
		protectedTranscripts.Use(authHandlers.AuthMiddleware())
		{
			protectedTranscripts.GET("/:id", transcriptHandlers.HandleGetTranscript)
			protectedTranscripts.GET("/:id/words", transcriptHandlers.HandleGetTranscriptWords)
			protectedTranscripts.PUT("/:id/edits", transcriptHandlers.HandlePutTranscriptEdits)
			protectedTranscripts.GET("/:id/text", transcriptHandlers.HandleGetTranscriptText)
			protectedTranscripts.GET("/:id/moments", transcriptHandlers.HandleListTranscriptMoments)
			protectedTranscripts.POST("/:id/moments", transcriptHandlers.HandleCreateTranscriptMoment)
			protectedTranscripts.PUT("/:id/moments/order", transcriptHandlers.HandleReorderTranscriptMoments)
		}

		// Protected Transcript Moments endpoints (Admin/Editor)
		protectedMoments := api.Group("/transcript-moments")
		protectedMoments.Use(authHandlers.AuthMiddleware())
		{
			protectedMoments.PUT("/:mid", transcriptHandlers.HandleUpdateTranscriptMoment)
			protectedMoments.DELETE("/:mid", transcriptHandlers.HandleDeleteTranscriptMoment)
		}

		// Email Templates
		emailGroup := api.Group("/emails")
		emailGroup.Use(authHandlers.AuthMiddleware())
		{
			emailGroup.GET("/templates", emailTemplateHandlers.HandleListTemplates)
			emailGroup.GET("/templates/:category/:template", emailTemplateHandlers.HandleGetTemplate)
			emailGroup.POST("/templates/:category/:template", emailTemplateHandlers.HandleSaveTemplate)
			emailGroup.POST("/preview", emailTemplateHandlers.HandlePreviewTemplate)
		}

		// Page Recipes
		recipeGroup := api.Group("/recipes")
		recipeGroup.Use(authHandlers.AuthMiddleware())
		{
			recipeGroup.GET("/templates", pageRecipeHandlers.HandleListRecipes)
			recipeGroup.GET("/templates/:category/:name", pageRecipeHandlers.HandleGetRecipe)
			recipeGroup.POST("/templates/:category/:name", pageRecipeHandlers.HandleSaveRecipe)
			recipeGroup.DELETE("/templates/:category/:name", pageRecipeHandlers.HandleDeleteRecipe)
			recipeGroup.POST("/preview", pageRecipeHandlers.HandlePreviewSection)
			recipeGroup.POST("/run-section", pageRecipeHandlers.HandleRunSection)
		}

		googleGroup := api.Group("/google")
		googleGroup.Use(authHandlers.AuthMiddleware())
		{
			googleGroup.GET("/oauth/start", googleHandlers.HandleOAuthStart)
			googleGroup.GET("/oauth/status", googleHandlers.HandleOAuthStatus)
			googleGroup.POST("/oauth/disconnect", authHandlers.AdminOnlyMiddleware(), googleHandlers.HandleOAuthDisconnect)
		}

		// Config endpoints
		configGroup := api.Group("/config")
		{
			// Public brand config endpoint
			configGroup.GET("/brand", configHandlers.GetBrandConfig)

			// Protected config endpoints
			configGroup.Use(authHandlers.AuthMiddleware())
			configGroup.PUT("/brand", configHandlers.UpdateBrandConfig)
			configGroup.GET("/advanced", configHandlers.GetAdvancedConfig)
			configGroup.PUT("/advanced", authHandlers.AdminOnlyMiddleware(), configHandlers.UpdateAdvancedConfig)
			configGroup.GET("/features", configHandlers.GetFeatures)
			configGroup.PUT("/features", authHandlers.AdminOnlyMiddleware(), configHandlers.UpdateFeature)
		}

		// Extend asset endpoints (admin/editor; per-tenant under config/<tenant>/custom)
		extendAssets := api.Group("/extend/assets")
		extendAssets.Use(authHandlers.AuthMiddleware())
		{
			extendAssets.GET("/tree", extendAssetHandlers.GetTree)
			extendAssets.GET("/file", extendAssetHandlers.GetFile)
			extendAssets.PUT("/file", extendAssetHandlers.PutFile)
			extendAssets.POST("/upload", extendAssetHandlers.Upload)
			extendAssets.POST("/mkdir", extendAssetHandlers.Mkdir)
			extendAssets.POST("/rename", extendAssetHandlers.Rename)
			extendAssets.DELETE("/file", extendAssetHandlers.DeleteFile)
			extendAssets.POST("/unzip", extendAssetHandlers.Unzip)
			extendAssets.GET("/references", extendAssetHandlers.GetReferences)
		}

		// Extend custom.css (admin/editor; config/<tenant>/media/css/custom.css; bumps STYLES_VER)
		extendCustomCSS := api.Group("/extend/custom-css")
		extendCustomCSS.Use(authHandlers.AuthMiddleware())
		{
			extendCustomCSS.GET("", extendCustomCSSHandlers.Get)
			extendCustomCSS.PUT("", extendCustomCSSHandlers.Put)
		}

		// Extend source endpoints: Admin/Editor on prod/dedicated/quick; SysOp on multi (§10/11)
		extendSource := api.Group("/extend/source")
		if config.EnableMultiTenant {
			extendSource.Use(sysopHandlers.SysOpAuthMiddleware())
		} else {
			extendSource.Use(authHandlers.AuthMiddleware())
		}
		{
			extendSource.GET("/tree", extendSourceHandlers.GetTree)
			extendSource.GET("/file", extendSourceHandlers.GetFile)
			extendSource.PUT("/file", extendSourceHandlers.PutFile)
			extendSource.GET("/registry", extendSourceHandlers.GetRegistry)
			extendSource.POST("/hooks", extendSourceHandlers.CreateHook)
			extendSource.DELETE("/hooks/:id", extendSourceHandlers.DeleteHook)
			extendSource.GET("/hooks/:id/usages", extendSourceHandlers.GetHookUsages)
			extendSource.POST("/routes", extendSourceHandlers.CreateRoute)
			extendSource.DELETE("/routes/:name", extendSourceHandlers.DeleteRoute)
			extendSource.GET("/routes/:name/usages", extendSourceHandlers.GetRouteUsages)
		}

		// Extend rebuild: same source auth; GET /latest before /:jobId
		extendRebuild := api.Group("/extend/rebuild")
		if config.EnableMultiTenant {
			extendRebuild.Use(sysopHandlers.SysOpAuthMiddleware())
		} else {
			extendRebuild.Use(authHandlers.AuthMiddleware())
		}
		{
			extendRebuild.POST("", extendRebuildHandlers.PostRebuild)
			extendRebuild.GET("/latest", extendRebuildHandlers.GetLatest)
			extendRebuild.GET("/:jobId", extendRebuildHandlers.GetJob)
		}

		// Extend design history — per-kind gates match the resources they restore
		extendHistoryAssets := api.Group("/extend/history/assets")
		extendHistoryAssets.Use(authHandlers.AuthMiddleware())
		{
			extendHistoryAssets.GET("", extendHistoryHandlers.GetAssetSlots)
			extendHistoryAssets.POST("/restore", extendHistoryHandlers.RestoreAsset)
		}
		extendHistoryCSS := api.Group("/extend/history/custom-css")
		extendHistoryCSS.Use(authHandlers.AuthMiddleware())
		{
			extendHistoryCSS.GET("", extendHistoryHandlers.GetCustomCSSSlots)
			extendHistoryCSS.POST("/restore", extendHistoryHandlers.RestoreCustomCSS)
		}
		extendHistorySource := api.Group("/extend/history/source")
		if config.EnableMultiTenant {
			extendHistorySource.Use(sysopHandlers.SysOpAuthMiddleware())
		} else {
			extendHistorySource.Use(authHandlers.AuthMiddleware())
		}
		{
			extendHistorySource.GET("", extendHistoryHandlers.GetSourceSlots)
			extendHistorySource.POST("/restore", extendHistoryHandlers.RestoreSource)
		}
		extendHistorySite := api.Group("/extend/history/site")
		if config.EnableMultiTenant {
			extendHistorySite.Use(sysopHandlers.SysOpAuthMiddleware())
		} else {
			extendHistorySite.Use(authHandlers.AuthMiddleware())
		}
		{
			extendHistorySite.GET("", extendHistoryHandlers.GetSitePoints)
			extendHistorySite.GET("/:jobId", extendHistoryHandlers.GetSiteManifest)
			extendHistorySite.POST("/:jobId/restore", extendHistoryHandlers.RestoreSite)
		}

		// Tailwind
		tailwindGroup := api.Group("/tailwind")
		{
			tailwindGroup.POST("/classes", authHandlers.AuthMiddleware(), tailwindHandlers.GetTailwindClasses)
			tailwindGroup.POST("/update", authHandlers.AuthMiddleware(), tailwindHandlers.UpdateTailwindCSS)
		}

		// Authentication and system routes
		auth := api.Group("/auth")
		{
			auth.POST("/visit", visitHandlers.PostVisit)
			auth.GET("/sse", visitHandlers.GetSSE)
			auth.GET("/profile/decode", authHandlers.GetDecodeProfile)
			auth.POST("/profile", visitHandlers.PostProfile)
			auth.POST("/login", authHandlers.PostLogin)
			auth.POST("/logout", authHandlers.PostLogout)
			auth.GET("/status", authHandlers.GetAuthStatus)
			auth.POST("/refresh", authHandlers.PostRefreshToken)
			auth.POST("/password/forgot", authHandlers.PostForgotPassword)
			auth.POST("/password/reset", authHandlers.PostResetPassword)
			auth.GET("/password/token", authHandlers.GetPasswordTokenStatus)
			auth.GET("/me", authHandlers.AuthMiddleware(), authHandlers.GetMe)
			auth.PUT("/me", authHandlers.AuthMiddleware(), authHandlers.PutMe)
			auth.DELETE("/me", authHandlers.AuthMiddleware(), authHandlers.DeleteMe)
			auth.POST("/password", authHandlers.AuthMiddleware(), authHandlers.PostChangePassword)
		}

		adminsGroup := api.Group("/admins")
		adminsGroup.Use(authHandlers.AuthMiddleware(), authHandlers.AdminOnlyMiddleware())
		{
			adminsGroup.GET("", adminAccountHandlers.List)
			adminsGroup.POST("", adminAccountHandlers.Create)
			adminsGroup.PUT("/:id", adminAccountHandlers.Update)
			adminsGroup.DELETE("/:id", adminAccountHandlers.Delete)
		}

		// State management (separate from auth)
		api.POST("/state", stateHandlers.PostState)

		// General health endpoint
		api.GET("/health", dbHandlers.GetGeneralHealth)

		// Analytics endpoints
		analytics := api.Group("/analytics")
		if !config.ExposeAnalytics {
			analytics.Use(authHandlers.AuthMiddleware())
		}
		{
			analytics.GET("/dashboard", analyticsHandlers.HandleDashboardAnalytics)
			analytics.GET("/content-summary", analyticsHandlers.HandleContentSummary)
			analytics.GET("/epinet/:id", analyticsHandlers.HandleEpinetSankey)
			analytics.GET("/storyfragments", analyticsHandlers.HandleStoryfragmentAnalytics)
			analytics.GET("/leads", analyticsHandlers.HandleLeadMetrics)
			analytics.GET("/all", analyticsHandlers.HandleAllAnalytics)
		}

		// Content endpoints
		api.GET("/content/full-map", contentMapHandlers.GetContentMap)

		// Admin endpoints
		admin := api.Group("/admin")
		admin.Use(authHandlers.AuthMiddleware())
		{
			admin.GET("/orphan-analysis", orphanHandlers.GetOrphanAnalysis)
			admin.GET("/db/stats", dbHandlers.GetConnectionStats)
			admin.GET("/pulse", analyticsHandlers.HandlePulse)
			admin.GET("/leads/download", analyticsHandlers.HandleLeadsDownload)
			api.POST("/aai/aai", authHandlers.AaiAuthMiddleware(), aaiHandlers.PostAai)
		}

		// Fragment rendering endpoints
		fragments := api.Group("/fragments")
		{
			fragments.GET("/panes/:id", fragmentHandlers.GetPaneFragment)
			fragments.GET("/panes/:id/static", fragmentHandlers.GetPaneFragmentStatic)
			fragments.POST("/panes", fragmentHandlers.GetPaneFragmentBatch)
			fragments.POST("/preview", fragmentHandlers.GeneratePreviewFromPayload)
			fragments.POST("/ast-preview", fragmentHandlers.GenerateASTPreview)
		}

		// Search endpoints
		search := api.Group("/search")
		{
			search.GET("/discover", searchHandlers.HandleDiscovery)
			search.GET("/retrieve", searchHandlers.HandleRetrieval)
		}

		// Content nodes - Read operations (Public)
		nodes := api.Group("/nodes")
		{
			// Menu endpoints - Read
			nodes.GET("/menus", menuHandlers.GetAllMenuIDs)
			nodes.POST("/menus", menuHandlers.GetMenusByIDs)
			nodes.GET("/menus/:id", menuHandlers.GetMenuByID)

			// Pane endpoints - Read
			nodes.GET("/panes", paneHandlers.GetAllPaneIDs)
			nodes.POST("/panes", paneHandlers.GetPanesByIDs)
			nodes.GET("/panes/:id", paneHandlers.GetPaneByID)
			nodes.GET("/panes/:id/template", paneHandlers.GetPaneTemplate)
			nodes.GET("/panes/slug/:slug", paneHandlers.GetPaneBySlug)
			nodes.GET("/panes/context", paneHandlers.GetContextPanes)
			nodes.GET("/panes/slug/:slug/full-payload", paneHandlers.GetContextPaneFullPayload)

			// Resource endpoints - Read
			nodes.GET("/resources", resourceHandlers.GetAllResourceIDs)
			nodes.POST("/resources", resourceHandlers.GetResourcesByIDs)
			nodes.GET("/resources/:id", resourceHandlers.GetResourceByID)
			nodes.GET("/resources/slug/:slug", resourceHandlers.GetResourceBySlug)

			// Story fragment endpoints - Read
			nodes.GET("/storyfragments", storyFragmentHandlers.GetAllStoryFragmentIDs)
			nodes.GET("/storyfragments/slug/:slug/full-payload", storyFragmentHandlers.GetStoryFragmentFullPayloadBySlug)
			nodes.GET("/storyfragments/slug/:slug/personalized-payload", storyFragmentHandlers.GetStoryFragmentPersonalizedPayloadBySlug)
			nodes.GET("/storyfragments/home/personalized-payload", storyFragmentHandlers.GetStoryFragmentPersonalizedPayloadBySlug)
			nodes.POST("/storyfragments", storyFragmentHandlers.GetStoryFragmentsByIDs)
			nodes.GET("/storyfragments/:id", storyFragmentHandlers.GetStoryFragmentByID)
			nodes.GET("/storyfragments/slug/:slug", storyFragmentHandlers.GetStoryFragmentBySlug)
			nodes.GET("/storyfragments/home", storyFragmentHandlers.GetHomeStoryFragment)

			// TractStack endpoints - Read
			nodes.GET("/tractstacks", tractStackHandlers.GetAllTractStackIDs)
			nodes.POST("/tractstacks", tractStackHandlers.GetTractStacksByIDs)
			nodes.GET("/tractstacks/:id", tractStackHandlers.GetTractStackByID)
			nodes.GET("/tractstacks/slug/:slug", tractStackHandlers.GetTractStackBySlug)

			// Belief endpoints - Read
			nodes.GET("/beliefs", beliefHandlers.GetAllBeliefIDs)
			nodes.POST("/beliefs", beliefHandlers.GetBeliefsByIDs)
			nodes.GET("/beliefs/:id", beliefHandlers.GetBeliefByID)
			nodes.GET("/beliefs/slug/:slug", beliefHandlers.GetBeliefBySlug)

			// File endpoints - Read
			nodes.GET("/files", imageFileHandlers.GetAllFileIDs)
			nodes.POST("/files", imageFileHandlers.GetFilesByIDs)
			nodes.GET("/files/:id", imageFileHandlers.GetFileByID)

			// Epinet endpoints - Read
			nodes.GET("/epinets", epinetHandlers.GetAllEpinetIDs)
			nodes.POST("/epinets", epinetHandlers.GetEpinetsByIDs)
			nodes.GET("/epinets/:id", epinetHandlers.GetEpinetByID)

			// Protected Nodes - Write operations (Authenticated)
			protectedNodes := nodes.Group("")
			protectedNodes.Use(authHandlers.AuthMiddleware())
			{
				// Menu - Write
				protectedNodes.POST("/menus/create", menuHandlers.CreateMenu)
				protectedNodes.PUT("/menus/:id", menuHandlers.UpdateMenu)
				protectedNodes.DELETE("/menus/:id", menuHandlers.DeleteMenu)

				// Pane - Write
				protectedNodes.POST("/panes/bulk", paneHandlers.BulkProcessPanes)
				protectedNodes.POST("/panes/create", paneHandlers.CreatePane)
				protectedNodes.PUT("/panes/:id", paneHandlers.UpdatePane)
				protectedNodes.DELETE("/panes/:id", paneHandlers.DeletePane)
				protectedNodes.DELETE("/panes/bulk", paneHandlers.BulkDeletePanes)
				protectedNodes.POST("/panes/files/bulk", paneHandlers.BulkUpdateFilePaneRelationships)

				// Resource - Write
				protectedNodes.POST("/resources/create", resourceHandlers.CreateResource)
				protectedNodes.PUT("/resources/:id", resourceHandlers.UpdateResource)
				protectedNodes.DELETE("/resources/:id", resourceHandlers.DeleteResource)

				// Story fragment - Write
				protectedNodes.POST("/storyfragments/create", storyFragmentHandlers.CreateStoryFragment)
				protectedNodes.PUT("/storyfragments/:id", storyFragmentHandlers.UpdateStoryFragment)
				protectedNodes.DELETE("/storyfragments/:id", storyFragmentHandlers.DeleteStoryFragment)
				protectedNodes.PUT("/storyfragments/:id/complete", storyFragmentHandlers.UpdateStoryFragmentComplete)

				// TractStack - Write
				protectedNodes.POST("/tractstacks/create", tractStackHandlers.CreateTractStack)
				protectedNodes.PUT("/tractstacks/:id", tractStackHandlers.UpdateTractStack)
				protectedNodes.DELETE("/tractstacks/:id", tractStackHandlers.DeleteTractStack)

				// Belief - Write
				protectedNodes.POST("/beliefs/create", beliefHandlers.CreateBelief)
				protectedNodes.PUT("/beliefs/:id", beliefHandlers.UpdateBelief)
				protectedNodes.DELETE("/beliefs/:id", beliefHandlers.DeleteBelief)

				// File - Write
				protectedNodes.POST("/files/create", imageFileHandlers.CreateFile)
				protectedNodes.PUT("/files/:id", imageFileHandlers.UpdateFile)
				protectedNodes.DELETE("/files/:id", imageFileHandlers.DeleteFile)

				// OG Images - Write
				protectedNodes.POST("/images/og", imageFileHandlers.UploadOGImage)
				protectedNodes.DELETE("/images/og", imageFileHandlers.DeleteOGImage)

				// Epinet - Write
				protectedNodes.POST("/epinets/create", epinetHandlers.CreateEpinet)
				protectedNodes.PUT("/epinets/:id", epinetHandlers.UpdateEpinet)
				protectedNodes.DELETE("/epinets/:id", epinetHandlers.DeleteEpinet)
			}
		}
	}

	// Serve index.html for unmatched routes
	r.NoRoute(func(c *gin.Context) {
		c.File("web/index.html")
	})

	return r
}
