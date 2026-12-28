// Package routes provides HTTP route configuration for the presentation layer.
package routes

import (
	"context"
	"net/http"

	"github.com/AtRiskMedia/tractstack-go/internal/application/container"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/handlers"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

// SetupRoutes configures all HTTP routes and middleware with dependency injection.
// streamCtx is cancelled when the server shuts down; it ends the open streams.
func SetupRoutes(container *container.Container, streamCtx context.Context) *gin.Engine {
	r := gin.Default()
	// No proxy sits in front of Go, so X-Forwarded-For and X-Real-IP are never trusted
	// and ClientIP() is the connection's own address.
	if err := r.SetTrustedProxies(nil); err != nil {
		container.Logger.System().Error("Failed to clear trusted proxies", "error", err.Error())
	}
	r.MaxMultipartMemory = defaultBodyCap

	r.Use(middleware.CORSMiddleware(container.TenantManager))
	// Registered before any route, so every route gets it; after CORS, so a 413 keeps
	// the CORS headers and the browser can read it.
	r.Use(middleware.BodyLimit(container.Logger, defaultBodyCap, bodyCaps))

	// Serve static SysOp dashboard files from the /sysop URL.
	r.Static("/sysop", "web/sysop")
	r.StaticFile("/favicon.ico", "web/sysop/favicon.ico")

	sysopHandlers := handlers.NewSysOpHandlers(container)
	multiTenantHandlers := handlers.NewMultiTenantHandlers(container.MultiTenantService, container.Press, container.Logger)

	r.GET("/health", func(c *gin.Context) {
		c.JSON(200, gin.H{"status": "alive"})
	})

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

	// The core fonts, outside the tenant group: a stylesheet's request names no tenant.
	r.GET("/api/v1/fonts/core/:file", handlers.NewFontHandlers(container.FontService).CoreFile)

	hooksAPI := r.Group("/api/v1/hooks")
	hooksAPI.Use(middleware.TenantMiddleware(container.TenantManager))

	// API routes with tenant middleware
	api := r.Group("/api/v1")
	api.Use(middleware.TenantMiddleware(container.TenantManager))
	// After the tenant is resolved and before any route's own auth: an Origin must be the tenant's.
	api.Use(middleware.TenantOriginMiddleware(container.Logger))

	registerTenantRoutes(hooksAPI, api, container, sysopHandlers, multiTenantHandlers, streamCtx)

	// Serve index.html for unmatched routes
	r.NoRoute(func(c *gin.Context) {
		c.File("web/index.html")
	})

	return r
}

// registerTenantRoutes registers every route that runs with a tenant context: the vendor
// webhooks on hooksAPI and everything else on api. A route that belongs to a feature
// carries that feature's middleware here and nowhere else.
func registerTenantRoutes(
	hooksAPI, api *gin.RouterGroup,
	container *container.Container,
	sysopHandlers *handlers.SysOpHandlers,
	multiTenantHandlers *handlers.MultiTenantHandlers,
	streamCtx context.Context,
) {
	menuHandlers := handlers.NewMenuHandlers(container.MenuService, container.Logger)
	paneHandlers := handlers.NewPaneHandlers(container.PaneService, container.Logger)
	resourceHandlers := handlers.NewResourceHandlers(container.ResourceService, container.ImageFileService, container.Logger)
	storyFragmentHandlers := handlers.NewStoryFragmentHandlers(container.StoryFragmentService, container.FragmentService, container.BeliefRegistryService, container.Logger)
	tractStackHandlers := handlers.NewTractStackHandlers(container.TractStackService, container.Logger)
	beliefHandlers := handlers.NewBeliefHandlers(container.BeliefService, container.Logger)
	imageFileHandlers := handlers.NewImageFileHandlers(container.ImageFileService, container.Logger)
	epinetHandlers := handlers.NewEpinetHandlers(container.EpinetService, container.Logger)
	contentMapHandlers := handlers.NewContentMapHandlers(container.ContentMapService, container.Logger)
	orphanHandlers := handlers.NewOrphanAnalysisHandlers(container.OrphanAnalysisService, container.Logger)
	configHandlers := handlers.NewConfigHandlers(container.ConfigService, container.BunnyService, container.LLMService, container.Logger)
	fragmentHandlers := handlers.NewFragmentHandlers(container.FragmentService, container.Logger)
	analyticsHandlers := handlers.NewAnalyticsHandlers(
		container.AnalyticsService,
		container.DashboardAnalyticsService,
		container.EpinetAnalyticsService,
		container.LeadAnalyticsService,
		container.ContentAnalyticsService,
		container.WarmingService,
		container.TenantManager,
		container.Logger,
	)
	authHandlers := handlers.NewAuthHandlers(container.AuthService, container.Logger)
	adminAccountHandlers := handlers.NewAdminAccountHandlers(container.AdminAccountService, container.Logger)
	redirectHandlers := handlers.NewRedirectHandlers(container.RedirectService, container.Logger)
	campaignHandlers := handlers.NewCampaignHandlers(container.CampaignService)
	fontHandlers := handlers.NewFontHandlers(container.FontService)
	leadListHandlers := handlers.NewLeadListHandlers(container.LeadListService, container.AuthService, container.Logger)
	visitHandlers := handlers.NewVisitHandlers(container.SessionService, container.AuthService, container.Broadcaster, container.Logger)
	stateHandlers := handlers.NewStateHandlers(container.EventProcessingService, container.Broadcaster, container.Logger)
	dbHandlers := handlers.NewDBHandlers(container.DBService, container.Logger, container.TenantManager)
	pressHandlers := handlers.NewPressHandlers(container.Press, container.Logger)
	llmHandlers := handlers.NewLLMHandlers(container.LLMService, container.Logger)
	tailwindHandlers := handlers.NewTailwindHandlers(container.TailwindService, container.Logger)
	searchHandlers := handlers.NewSearchHandlers(container.SearchService, container.Logger)
	shopifyHandlers := handlers.NewShopifyHandlers(container.ShopifyService, container.SaleService, container.BookingService, container.ShopifyWebhookWorker, container.Logger)
	bunnyHandlers := handlers.NewBunnyHandlers(container.BunnyService, container.VideoPipelineService, container.Logger)
	transcriptHandlers := handlers.NewTranscriptHandlers(container.TranscriptService, container.Logger)
	bookingHandlers := handlers.NewBookingHandlers(container.BookingService, container.Logger)
	saleHandlers := handlers.NewSaleHandlers(container.SaleService, container.Logger)
	emailTemplateHandlers := handlers.NewEmailTemplateHandlers(container.EmailTemplateService, container.Logger)
	pageRecipeHandlers := handlers.NewPageRecipeHandlers(container.PageRecipeService, container.Logger)
	youtubeHandlers := handlers.NewYouTubeHandlers(container.YouTubeService, container.Logger)
	googleHandlers := handlers.NewGoogleHandlers(container.GoogleOAuthService, container.YouTubeService, container.ConfigService, container.Logger)
	extendAssetHandlers := handlers.NewExtendAssetHandlers(container.ExtendAssetService, container.Logger)
	extendSourceHandlers := handlers.NewExtendSourceHandlers(
		container.ExtendSourceService,
		container.ExtendRegistryService,
		container.ExtendUsageService,
		container.Logger,
	)
	extendRebuildHandlers := handlers.NewExtendRebuildHandlers(
		container.ExtendRebuildService,
		container.Logger,
	)
	domainsHandlers := handlers.NewDomainsHandlers(container.DomainsService, container.Logger)
	extendCustomCSSHandlers := handlers.NewExtendCustomCSSHandlers(
		container.ExtendCustomCSSService,
		container.Logger,
	)
	extendHistoryHandlers := handlers.NewExtendHistoryHandlers(
		container.ExtendHistoryService,
		container.ExtendRegistryService,
		container.ExtendRebuildService,
		container.TenantManager,
		container.Logger,
	)

	// A route of a feature refuses while the feature is off. On a route that needs a
	// login the feature is asked after the login, so a signed-out caller still gets 401.
	requireStore := middleware.RequireFeature(tenant.FeatureStore)
	requireBookings := middleware.RequireFeature(tenant.FeatureBookings)
	requireVideo := middleware.RequireFeature(tenant.FeatureVideo)
	requireYouTube := middleware.RequireFeature(tenant.FeatureYouTube)
	// Routes that wait on long work answer after the server's write timeout would end.
	noWriteDeadline := middleware.NoWriteDeadline(container.Logger)

	// A refused webhook answers what its vendor takes as "not for me": Shopify deletes a
	// subscription that keeps failing, so it is acknowledged; Bunny and AssemblyAI do not
	// retry a 4xx; YouTube's hub retries everything but a 2xx.
	hooksAPI.POST("/shopify", middleware.RequireFeatureWebhook(tenant.FeatureStore, http.StatusOK), shopifyHandlers.HandleWebhook)
	hooksAPI.POST("/bunny", middleware.RequireFeatureWebhook(tenant.FeatureVideo, http.StatusForbidden), bunnyHandlers.HandleBunnyWebhook)
	hooksAPI.POST("/aai", middleware.RequireFeatureWebhook(tenant.FeatureVideo, http.StatusForbidden), bunnyHandlers.HandleAAIWebhook)
	// The hub's verification has no feature: it also confirms the unsubscribe that
	// Disconnect YouTube asks for, by when the channel is gone. The handler refuses
	// whatever this tenant did not ask for.
	hooksAPI.GET("/youtube", youtubeHandlers.HandleWebSubVerify)
	hooksAPI.POST("/youtube", middleware.RequireFeatureWebhook(tenant.FeatureYouTube, http.StatusNoContent), youtubeHandlers.HandleWebSubNotification)

	// The draft a hosted site was ordered with, taken in once by its main admin.
	api.POST("/setup/suitcase", authHandlers.AuthMiddleware(), authHandlers.AdminOnlyMiddleware(), noWriteDeadline, multiTenantHandlers.HandleFetchSuitcase)

	api.GET("/shopify/products", authHandlers.AuthMiddleware(), requireStore, shopifyHandlers.HandleGetProducts)
	api.POST("/shopify/checkout", requireStore, shopifyHandlers.HandleCreateCheckout)
	api.GET("/bunny/videos", authHandlers.AuthMiddleware(), requireVideo, bunnyHandlers.HandleGetVideos)
	api.POST("/bunny/import", authHandlers.AuthMiddleware(), requireVideo, bunnyHandlers.HandleImport)
	api.POST("/bunny/uploads", authHandlers.AuthMiddleware(), requireVideo, bunnyHandlers.HandleCreateUpload)
	api.DELETE("/bunny/uploads/:resourceId", authHandlers.AuthMiddleware(), requireVideo, bunnyHandlers.HandleCancelUpload)
	// Transcribe first looks whether AssemblyAI already holds the video's transcript.
	api.POST("/bunny/videos/:resourceId/transcribe", authHandlers.AuthMiddleware(), requireVideo, noWriteDeadline, bunnyHandlers.HandleTranscribe)
	// The first listing reads each transcript at AssemblyAI once, which can take a while.
	api.GET("/bunny/transcripts/recoverable", authHandlers.AuthMiddleware(), requireVideo, noWriteDeadline, bunnyHandlers.HandleGetRecoverableTranscripts)
	api.POST("/bunny/transcripts/recover", authHandlers.AuthMiddleware(), requireVideo, noWriteDeadline, bunnyHandlers.HandleRecoverTranscript)
	api.GET("/youtube/channel", authHandlers.AuthMiddleware(), requireYouTube, youtubeHandlers.HandleGetChannel)
	api.GET("/youtube/videos", authHandlers.AuthMiddleware(), requireYouTube, youtubeHandlers.HandleGetVideos)
	api.GET("/youtube/videos/resolve", authHandlers.AuthMiddleware(), requireYouTube, youtubeHandlers.HandleResolveVideo)
	api.GET("/youtube/playlists", authHandlers.AuthMiddleware(), requireYouTube, youtubeHandlers.HandleGetPlaylists)
	api.POST("/youtube/import", authHandlers.AuthMiddleware(), requireYouTube, noWriteDeadline, youtubeHandlers.HandleImport)
	api.POST("/youtube/sync/:videoId", authHandlers.AuthMiddleware(), requireYouTube, youtubeHandlers.HandleSync)
	api.POST("/youtube/reconcile", authHandlers.AuthMiddleware(), requireYouTube, noWriteDeadline, youtubeHandlers.HandleReconcile)
	api.POST("/youtube/websub/subscribe", authHandlers.AuthMiddleware(), authHandlers.AdminOnlyMiddleware(), requireYouTube, youtubeHandlers.HandleSubscribe)
	api.GET("/youtube/settings", authHandlers.AuthMiddleware(), requireYouTube, youtubeHandlers.HandleGetSettings)
	api.PUT("/youtube/settings", authHandlers.AuthMiddleware(), requireYouTube, youtubeHandlers.HandleUpdateSettings)
	api.GET("/bunny/libraries", authHandlers.AuthMiddleware(), authHandlers.AdminOnlyMiddleware(), bunnyHandlers.HandleGetLibraries)
	api.GET("/bunny/library/status", authHandlers.AuthMiddleware(), authHandlers.AdminOnlyMiddleware(), bunnyHandlers.HandleGetLibraryStatus)
	api.POST("/bunny/library/apply-recommended", authHandlers.AuthMiddleware(), authHandlers.AdminOnlyMiddleware(), bunnyHandlers.HandleApplyRecommended)
	api.GET("/bookings/availability", requireBookings, bookingHandlers.HandleGetAvailability)
	api.POST("/bookings/hold", requireBookings, bookingHandlers.HandleHoldSlot)
	api.POST("/bookings/confirm", requireBookings, bookingHandlers.HandleConfirmBooking)
	api.DELETE("/bookings/hold/:traceId", requireBookings, bookingHandlers.HandleReleaseHold)
	api.GET("/google/oauth/callback", googleHandlers.HandleOAuthCallback)

	// Protected Booking endpoints (Admin/Editor)
	protectedBookings := api.Group("/bookings")
	protectedBookings.Use(authHandlers.AuthMiddleware(), requireBookings)
	{
		protectedBookings.GET("/list", bookingHandlers.HandleListBookings)
		protectedBookings.GET("/metrics", bookingHandlers.HandleGetMetrics)
		protectedBookings.POST("/:traceId/cancel", bookingHandlers.HandleCancelBooking)
	}

	// Protected Sales endpoints (Admin/Editor)
	protectedSales := api.Group("/sales")
	protectedSales.Use(authHandlers.AuthMiddleware(), requireStore)
	{
		protectedSales.GET("/list", saleHandlers.HandleListSales)
		protectedSales.GET("/metrics", saleHandlers.HandleGetMetrics)
	}

	// Protected Transcripts endpoints (Admin/Editor)
	protectedTranscripts := api.Group("/transcripts")
	protectedTranscripts.Use(authHandlers.AuthMiddleware(), requireVideo)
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
	protectedMoments.Use(authHandlers.AuthMiddleware(), requireVideo)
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
	recipeGroup.Use(authHandlers.AuthMiddleware(), requireVideo)
	{
		recipeGroup.GET("/templates", pageRecipeHandlers.HandleListRecipes)
		recipeGroup.GET("/templates/:category/:name", pageRecipeHandlers.HandleGetRecipe)
		recipeGroup.POST("/templates/:category/:name", pageRecipeHandlers.HandleSaveRecipe)
		recipeGroup.DELETE("/templates/:category/:name", pageRecipeHandlers.HandleDeleteRecipe)
		recipeGroup.POST("/preview", noWriteDeadline, pageRecipeHandlers.HandlePreviewSection)
		recipeGroup.POST("/run-section", noWriteDeadline, pageRecipeHandlers.HandleRunSection)
		recipeGroup.POST("/input-hashes", pageRecipeHandlers.HandleInputHashes)
	}

	// Connecting and disconnecting Google Calendar or YouTube binds the site to a Google
	// account, so both are for admins.
	googleGroup := api.Group("/google")
	googleGroup.Use(authHandlers.AuthMiddleware(), authHandlers.AdminOnlyMiddleware())
	{
		googleGroup.POST("/oauth/start", googleHandlers.HandleOAuthStart)
		googleGroup.POST("/oauth/disconnect", googleHandlers.HandleOAuthDisconnect)
	}

	// Config endpoints
	configGroup := api.Group("/config")
	{
		// Public brand config endpoint
		configGroup.GET("/brand", configHandlers.GetBrandConfig)
		configGroup.GET("/fonts", fontHandlers.Options)

		// Protected config endpoints
		configGroup.Use(authHandlers.AuthMiddleware())
		configGroup.PUT("/brand", configHandlers.UpdateBrandConfig)
		configGroup.GET("/brand/full", configHandlers.GetFullBrandConfig)
		configGroup.GET("/advanced", configHandlers.GetAdvancedConfig)
		configGroup.PUT("/advanced", authHandlers.AdminOnlyMiddleware(), configHandlers.UpdateAdvancedConfig)
		configGroup.GET("/host", authHandlers.AdminOnlyMiddleware(), configHandlers.GetHost)
		configGroup.POST("/buy", authHandlers.AdminOnlyMiddleware(), configHandlers.Buy)
		configGroup.GET("/export", authHandlers.AdminOnlyMiddleware(), configHandlers.ExportContent)
		configGroup.GET("/features", configHandlers.GetFeatures)
		configGroup.PUT("/fonts", authHandlers.AdminOnlyMiddleware(), fontHandlers.Choose)
		if !config.EnableMultiTenant {
			// A site with a server of its own can add fonts to it.
			configGroup.GET("/fonts/find", authHandlers.AdminOnlyMiddleware(), fontHandlers.Find)
			configGroup.POST("/fonts/install", authHandlers.AdminOnlyMiddleware(), fontHandlers.Install)
			configGroup.POST("/fonts/upload", authHandlers.AdminOnlyMiddleware(), fontHandlers.Upload)
			configGroup.DELETE("/fonts/:id", authHandlers.AdminOnlyMiddleware(), fontHandlers.Remove)
		}
		configGroup.PUT("/features", authHandlers.AdminOnlyMiddleware(), configHandlers.UpdateFeature)
	}

	// The site's domain and its redirect domains, for the wizard on StoryKeep's Advanced
	// page. Only the main admin of the default tenant passes; on an install where no
	// job could run (a developer copy) every route answers "not found".
	domainsGroup := api.Group("/domains")
	domainsGroup.Use(authHandlers.AuthMiddleware(), authHandlers.AdminOnlyMiddleware(), domainsHandlers.DomainsAccess())
	{
		domainsGroup.GET("", domainsHandlers.GetState)
		domainsGroup.POST("/lookup", domainsHandlers.PostLookup)
		domainsGroup.POST("/jobs", domainsHandlers.PostJob)
		domainsGroup.GET("/jobs/:jobId", domainsHandlers.GetJob)
		domainsGroup.DELETE("/wanted", domainsHandlers.DeleteWanted)
	}

	// Extend is for single-tenant installs, where the site owns its server: admins and
	// editors edit the site's code, assets and custom.css there. A multi-tenant install
	// has nothing to extend, so there every Extend route is refused after the login.
	extendAccess := []gin.HandlerFunc{authHandlers.AuthMiddleware()}
	if config.EnableMultiTenant {
		extendAccess = append(extendAccess, func(c *gin.Context) {
			c.JSON(http.StatusForbidden, gin.H{"error": "Extend is not available on multi-tenant installs"})
			c.Abort()
		})
	}

	// Extend assets (config/<tenant>/custom)
	extendAssets := api.Group("/extend/assets")
	extendAssets.Use(extendAccess...)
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

	// Extend custom.css (config/<tenant>/media/css/custom.css; bumps STYLES_VER)
	extendCustomCSS := api.Group("/extend/custom-css")
	extendCustomCSS.Use(extendAccess...)
	{
		extendCustomCSS.GET("", extendCustomCSSHandlers.Get)
		extendCustomCSS.PUT("", extendCustomCSSHandlers.Put)
	}

	// Extend source (<install>/src/my-tractstack)
	extendSource := api.Group("/extend/source")
	extendSource.Use(extendAccess...)
	{
		extendSource.GET("/tree", extendSourceHandlers.GetTree)
		extendSource.GET("/file", extendSourceHandlers.GetFile)
		extendSource.POST("/file", extendSourceHandlers.CreateFile)
		extendSource.PUT("/file", extendSourceHandlers.PutFile)
		extendSource.DELETE("/file", extendSourceHandlers.DeleteFile)
		extendSource.GET("/registry", extendSourceHandlers.GetRegistry)
		extendSource.POST("/hooks", extendSourceHandlers.CreateHook)
		extendSource.DELETE("/hooks/:id", extendSourceHandlers.DeleteHook)
		extendSource.GET("/hooks/:id/usages", extendSourceHandlers.GetHookUsages)
		extendSource.POST("/routes", extendSourceHandlers.CreateRoute)
		extendSource.DELETE("/routes/:name", extendSourceHandlers.DeleteRoute)
		extendSource.GET("/routes/:name/usages", extendSourceHandlers.GetRouteUsages)
	}

	// Extend rebuild: GET /latest before /:jobId
	extendRebuild := api.Group("/extend/rebuild")
	extendRebuild.Use(extendAccess...)
	{
		extendRebuild.POST("", extendRebuildHandlers.PostRebuild)
		extendRebuild.GET("/latest", extendRebuildHandlers.GetLatest)
		extendRebuild.GET("/:jobId", extendRebuildHandlers.GetJob)
	}

	// Extend design history
	extendHistoryAssets := api.Group("/extend/history/assets")
	extendHistoryAssets.Use(extendAccess...)
	{
		extendHistoryAssets.GET("", extendHistoryHandlers.GetAssetSlots)
		extendHistoryAssets.POST("/restore", extendHistoryHandlers.RestoreAsset)
	}
	extendHistoryCSS := api.Group("/extend/history/custom-css")
	extendHistoryCSS.Use(extendAccess...)
	{
		extendHistoryCSS.GET("", extendHistoryHandlers.GetCustomCSSSlots)
		extendHistoryCSS.POST("/restore", extendHistoryHandlers.RestoreCustomCSS)
	}
	extendHistorySource := api.Group("/extend/history/source")
	extendHistorySource.Use(extendAccess...)
	{
		extendHistorySource.GET("", extendHistoryHandlers.GetSourceSlots)
		extendHistorySource.POST("/restore", extendHistoryHandlers.RestoreSource)
	}
	extendHistorySite := api.Group("/extend/history/site")
	extendHistorySite.Use(extendAccess...)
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
	api.POST("/contact", visitHandlers.PostContactMessage)
	api.POST("/list/join", leadListHandlers.Join)
	api.POST("/list/leave", leadListHandlers.Leave)

	auth := api.Group("/auth")
	{
		auth.POST("/visit", visitHandlers.PostVisit)
		auth.GET("/sse", middleware.StreamMiddleware(streamCtx, container.Logger), visitHandlers.GetSSE)
		auth.GET("/profile/decode", authHandlers.GetDecodeProfile)
		auth.POST("/profile", visitHandlers.PostProfile)
		auth.POST("/login", authHandlers.PostLogin)
		auth.POST("/logout", authHandlers.PostLogout)
		auth.GET("/status", authHandlers.GetAuthStatus)
		auth.POST("/refresh", authHandlers.PostRefreshToken)
		auth.POST("/password/forgot", authHandlers.PostForgotPassword)
		auth.POST("/password/reset", authHandlers.PostResetPassword)
		auth.GET("/password/token", authHandlers.GetPasswordTokenStatus)
		auth.POST("/codeword/forgot", visitHandlers.PostCodewordForgot)
		auth.GET("/codeword/token", visitHandlers.GetCodewordTokenStatus)
		auth.POST("/codeword/reset", visitHandlers.PostCodewordReset)
		auth.GET("/me", authHandlers.AuthMiddleware(), authHandlers.GetMe)
		auth.PUT("/me", authHandlers.AuthMiddleware(), authHandlers.PutMe)
		auth.DELETE("/me", authHandlers.AuthMiddleware(), authHandlers.DeleteMe)
		auth.POST("/password", authHandlers.AuthMiddleware(), authHandlers.PostChangePassword)
	}

	// SysOp: the tenant's own observability panel, for that tenant's admins. The two
	// streams take the tenant from ?tenantId= (a websocket and an EventSource cannot send
	// headers); the login is the StoryKeep cookie.
	sysop := api.Group("/sysop")
	sysop.Use(authHandlers.AdminOnlyMiddleware())
	{
		sysop.GET("/activity", sysopHandlers.GetActivityMetrics)
		sysop.GET("/graph", sysopHandlers.GetActivityGraph)
		sysop.GET("/ws/session-map", sysopHandlers.HandleSessionMapStream)
		sysop.GET("/logs/stream", middleware.StreamMiddleware(streamCtx, container.Logger), sysopHandlers.StreamLogs)
		sysop.GET("/logs/levels", sysopHandlers.LogLevelsAccess(), sysopHandlers.GetLogLevels)
		sysop.POST("/logs/levels", sysopHandlers.LogLevelsAccess(), sysopHandlers.SetLogLevel)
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
	} else {
		// Anyone may read them; campaign names are only for the people who edit the site.
		analytics.Use(authHandlers.OptionalPrincipalMiddleware())
	}
	{
		analytics.GET("/dashboard", analyticsHandlers.HandleDashboardAnalytics)
		analytics.GET("/content-summary", analyticsHandlers.HandleContentSummary)
		analytics.GET("/epinet/:id", analyticsHandlers.HandleEpinetSankey)
		analytics.GET("/all", analyticsHandlers.HandleAllAnalytics)
		// Names drafts, so it is for the people who edit the site even when charts are public.
		analytics.GET("/pages", authHandlers.AuthMiddleware(), analyticsHandlers.HandlePages)
	}

	// Content endpoints
	// What names pages or panes shows a draft to a signed-in admin or editor only: each
	// such public route runs visitorView (a test asks every public route for a draft).
	visitorView := handlers.VisitorView(authHandlers, container.ContentMapService)
	api.GET("/content/full-map", visitorView, contentMapHandlers.GetContentMap)
	// Where an old page slug moved to: the site asks after a page miss.
	api.GET("/redirects/:slug", redirectHandlers.Resolve)

	// Admin endpoints
	admin := api.Group("/admin")
	admin.Use(authHandlers.AuthMiddleware())
	{
		admin.GET("/orphan-analysis", orphanHandlers.GetOrphanAnalysis)
		admin.GET("/db/stats", dbHandlers.GetConnectionStats)
		admin.GET("/pulse", analyticsHandlers.HandlePulse)
		// Redirects for moved pages: whoever can rename a page can manage them.
		admin.GET("/redirects", redirectHandlers.List)
		admin.POST("/redirects", redirectHandlers.Add)
		admin.DELETE("/redirects/:slug", redirectHandlers.Delete)

		// Campaigns: the links an author shares, seen in the journey chart.
		admin.GET("/campaigns", campaignHandlers.List)
		admin.POST("/campaigns", campaignHandlers.Create)
		admin.PUT("/campaigns/:id", campaignHandlers.Update)
		// Every lead's name and email, as a list and as a file: for admins.
		admin.GET("/leads", authHandlers.AdminOnlyMiddleware(), analyticsHandlers.HandleLeadsList)
		admin.GET("/leads/download", authHandlers.AdminOnlyMiddleware(), analyticsHandlers.HandleLeadsDownload)
		admin.POST("/leads/:id/remove", authHandlers.AdminOnlyMiddleware(), leadListHandlers.Remove)
		api.POST("/llm/generate", authHandlers.LLMAuthMiddleware(), noWriteDeadline, llmHandlers.PostGenerate)
	}

	// First drafts: for an admin or editor, or for a visitor of the sandbox, who comes
	// through its relay. Each sees only their own.
	builds := api.Group("/builds", authHandlers.PressAuthMiddleware())
	{
		builds.POST("", pressHandlers.Begin)
		builds.GET("/current", pressHandlers.Current)
		builds.GET("/:id", pressHandlers.View)
		builds.DELETE("/:id", pressHandlers.Remove)
		builds.PUT("/:id/understanding", pressHandlers.Understanding)
		builds.PUT("/:id/cards", pressHandlers.Cards)
		builds.POST("/:id/retry", pressHandlers.Retry)
		builds.POST("/:id/saved", pressHandlers.Saved)
		builds.POST("/:id/panes/:pane/draft", pressHandlers.Draft)
		builds.PUT("/:id/panes/:pane", pressHandlers.KeepPane)
		builds.PUT("/:id/pages/:page", pressHandlers.KeepPage)
		builds.POST("/:id/change", noWriteDeadline, pressHandlers.Change)
		builds.POST("/:id/paths", noWriteDeadline, pressHandlers.Paths)
		builds.GET("/:id/pictures/:picture", pressHandlers.Picture)
		builds.POST("/:id/pictures/full", noWriteDeadline, pressHandlers.FullPictures)
		builds.GET("/:id/suitcase", pressHandlers.Pack)
	}
	api.POST("/suitcases", authHandlers.AuthMiddleware(), pressHandlers.Bring)
	api.POST("/sandbox/said", authHandlers.PressAuthMiddleware(), pressHandlers.Said)
	api.GET("/sandbox/days", authHandlers.AuthMiddleware(), pressHandlers.Days)

	// Fragment rendering endpoints
	fragments := api.Group("/fragments")
	{
		fragments.GET("/panes/:id", visitorView, fragmentHandlers.GetPaneFragment)
		fragments.GET("/panes/:id/static", visitorView, fragmentHandlers.GetPaneFragmentStatic)
		fragments.POST("/panes", visitorView, fragmentHandlers.GetPaneFragmentBatch)
		// Editor previews: a StoryKeep session, or the /sandbox proxy's shared secret.
		fragments.POST("/preview", authHandlers.LLMAuthMiddleware(), fragmentHandlers.GeneratePreviewFromPayload)
		fragments.POST("/ast-preview", authHandlers.LLMAuthMiddleware(), fragmentHandlers.GenerateASTPreview)
		fragments.POST("/ast-check", authHandlers.LLMAuthMiddleware(), fragmentHandlers.CheckAST)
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
		nodes.GET("/panes", visitorView, paneHandlers.GetAllPaneIDs)
		nodes.POST("/panes", visitorView, paneHandlers.GetPanesByIDs)
		nodes.GET("/panes/:id", visitorView, paneHandlers.GetPaneByID)
		nodes.GET("/panes/:id/template", visitorView, paneHandlers.GetPaneTemplate)
		nodes.GET("/panes/slug/:slug", visitorView, paneHandlers.GetPaneBySlug)
		nodes.GET("/panes/context", visitorView, paneHandlers.GetContextPanes)
		// A pane's private meta (what made it) goes only to a signed-in admin or
		// editor, and only in the two payloads the editor loads: this one and the
		// page's below. The route is public, so it notes who is asking.
		nodes.GET("/panes/slug/:slug/full-payload", visitorView, paneHandlers.GetContextPaneFullPayload)

		// Resource endpoints - Read
		nodes.GET("/resources", visitorView, resourceHandlers.GetAllResourceIDs)
		nodes.POST("/resources", visitorView, resourceHandlers.GetResourcesByIDs)
		nodes.GET("/resources/:id", visitorView, resourceHandlers.GetResourceByID)
		nodes.GET("/resources/slug/:slug", visitorView, resourceHandlers.GetResourceBySlug)

		// Story fragment endpoints - Read
		nodes.GET("/storyfragments", visitorView, storyFragmentHandlers.GetAllStoryFragmentIDs)
		// A page's private meta (its story record) goes only to a signed-in admin
		// or editor: these routes are public, so each notes who is asking.
		nodes.GET("/storyfragments/slug/:slug/full-payload", visitorView, storyFragmentHandlers.GetStoryFragmentFullPayloadBySlug)
		nodes.GET("/storyfragments/slug/:slug/personalized-payload", visitorView, storyFragmentHandlers.GetStoryFragmentPersonalizedPayloadBySlug)
		nodes.GET("/storyfragments/home/personalized-payload", visitorView, storyFragmentHandlers.GetStoryFragmentPersonalizedPayloadBySlug)
		nodes.POST("/storyfragments", visitorView, storyFragmentHandlers.GetStoryFragmentsByIDs)
		nodes.GET("/storyfragments/:id", visitorView, storyFragmentHandlers.GetStoryFragmentByID)
		nodes.GET("/storyfragments/slug/:slug", visitorView, storyFragmentHandlers.GetStoryFragmentBySlug)
		nodes.GET("/storyfragments/home", visitorView, storyFragmentHandlers.GetHomeStoryFragment)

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
			protectedNodes.DELETE("/panes/bulk", paneHandlers.BulkDeletePanes)
			protectedNodes.POST("/panes/files/bulk", paneHandlers.BulkUpdateFilePaneRelationships)

			// Resource - Write
			protectedNodes.POST("/resources/create", resourceHandlers.CreateResource)
			protectedNodes.PUT("/resources/:id", resourceHandlers.UpdateResource)
			protectedNodes.DELETE("/resources/:id", resourceHandlers.DeleteResource)

			// Story fragment - Write
			protectedNodes.POST("/storyfragments/create", storyFragmentHandlers.CreateStoryFragment)
			protectedNodes.DELETE("/storyfragments/:id", storyFragmentHandlers.DeleteStoryFragment)
			protectedNodes.PUT("/storyfragments/:id/complete", storyFragmentHandlers.UpdateStoryFragmentComplete)
			// The narrow saves of search and share details: a page's description, topics
			// and social image, and a context page's description and social image.
			protectedNodes.PUT("/storyfragments/:id/seo", storyFragmentHandlers.UpdateStoryFragmentSEO)
			protectedNodes.PUT("/storyfragments/:id/published", storyFragmentHandlers.SetStoryFragmentPublished)
			protectedNodes.PUT("/panes/:id/seo", paneHandlers.UpdatePaneSEO)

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
			protectedNodes.DELETE("/files/:id", imageFileHandlers.DeleteFile)

			// OG Images - Write
			protectedNodes.POST("/images/og", imageFileHandlers.UploadOGImage)

			// Epinet - Write
			protectedNodes.POST("/epinets/create", epinetHandlers.CreateEpinet)
			protectedNodes.PUT("/epinets/:id", epinetHandlers.UpdateEpinet)
			protectedNodes.DELETE("/epinets/:id", epinetHandlers.DeleteEpinet)
		}
	}
}
