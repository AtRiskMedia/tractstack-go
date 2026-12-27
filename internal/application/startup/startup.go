// Package startup prepares the application server
package startup

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/container"
	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/cleanup"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/server"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

// Initialize performs the complete multi-tenant startup sequence
func Initialize() error {
	if err := config.Err(); err != nil {
		return fmt.Errorf("invalid configuration (.env or environment):\n%w", err)
	}
	// Bind the port before any tenant work: a second instance, a bad address or a bad
	// certificate stops here, before migrations, warming or the background workers run.
	// Requests wait in the kernel backlog until step 8 starts serving.
	listener, err := server.Listen(config.BindAddress + ":" + config.Port)
	if err != nil {
		return err
	}
	defer func() { _ = listener.Close() }()
	setupLogging()
	tursoretry.LimitHTTP()

	// --- One Dark ANSI Color Codes ---
	const (
		brandGreen = "\033[38;2;200;223;140m" // c8df8c
		darkGrey   = "\033[90m"
		purple     = "\033[38;2;198;120;221m" // One Dark Purple
		blue       = "\033[38;2;97;175;239m"  // One Dark Blue
		cyan       = "\033[38;2;86;182;194m"  // One Dark Cyan/Teal
		green      = "\033[38;2;152;195;121m" // One Dark Green
		yellow     = "\033[38;2;229;192;123m" // One Dark Yellow
		white      = "\033[97m"
		reset      = "\033[0m"
	)

	totalStart := time.Now()
	ctx, cancelBackgroundTasks := context.WithCancel(context.Background())
	defer cancelBackgroundTasks()

	log.Println(brandGreen + `

 ▄██▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄██▄▄▄▄▄▄▄██▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄ ▄▄▄
  ██  ██ ██ ▀▀ ██ ██ ▀▀ ██ ██ ▀▀ ██ ▀▀ ██ ██ ▀▀ ██ ██
  ██  ██▀█▄ ██▀██ ██ ▄▄ ██ ▀▀▀██ ██ ██▀██ ██ ▄▄ ██▀█▄
  ██  ██ ██ ██▄██ ██▄██ ██ ██▄██ ██ ██▄██ ██▄██ ██ ██
   ▀▀                   ▀▀       ▀▀             ▀▀ ▀▀▀
` + darkGrey + `
  made by At Risk Media
` + reset)

	// --- Step 1: Load Tenant Registry ---
	// The registry is read (and, on a fresh install only, seeded) before the tenant
	// manager is built, so the detector starts with it. A missing or unreadable
	// registry is the only startup error a tenant problem can cause.
	stepStart := time.Now()
	registry, err := tenant.EnsureTenantRegistry()
	if err != nil {
		return fmt.Errorf("failed to load tenant registry: %w", err)
	}
	log.Printf("%s✓ Tenant Registry Loaded   %s(%d tenants in %s)%s", cyan, darkGrey, len(registry.Tenants), time.Since(stepStart), reset)

	// --- Step 2: Initialize Core Systems ---
	stepStart = time.Now()
	tenantManager, err := tenant.NewManager(nil)
	if err != nil {
		return fmt.Errorf("failed to initialize tenant manager: %w", err)
	}
	cacheManager := tenantManager.GetCacheManager()
	log.Printf("%s✓ Core Systems Initialized %s(%s)%s", cyan, darkGrey, time.Since(stepStart), reset)

	// --- Step 3: Create Dependency Injection Container ---
	stepStart = time.Now()
	appContainer := container.NewContainer(tenantManager, cacheManager)
	logger := appContainer.Logger
	tenantManager.SetLogger(logger)
	tenantManager.SetService(appContainer.Service)
	log.Printf("%s✓ DI Container Built       %s(%s)%s", cyan, darkGrey, time.Since(stepStart), reset)

	// --- Step 3b: Regenerate extend.json for all non-inactive tenants ---
	stepStart = time.Now()
	extendTenantIDs := make([]string, 0, len(registry.Tenants))
	for tenantID, tenantInfo := range registry.Tenants {
		if tenantInfo.Status == "inactive" {
			continue
		}
		extendTenantIDs = append(extendTenantIDs, tenantID)
	}
	// A site restore that a crash cut short is completed first, so the registry is
	// regenerated from the restored source.
	restoredTenantIDs := recoverPendingRestores(appContainer.ExtendHistoryService, extendTenantIDs)
	if err := appContainer.ExtendRegistryService.RegenerateAll(extendTenantIDs); err != nil {
		log.Printf("%s✗ Extend registry regenerate failed: %v%s", yellow, err, reset)
	} else {
		log.Printf("%s✓ Extend Registries Synced %s(%d tenants in %s)%s", cyan, darkGrey, len(extendTenantIDs), time.Since(stepStart), reset)
	}

	// --- Step 4: Run Startup Migrations for ALL Tenants ---
	stepStart = time.Now()
	log.Printf("\n%s✓ RUNNING STARTUP MIGRATIONS FOR ALL TENANTS%s", purple, reset)
	tenantManager.RunStartupMigrations()
	log.Printf("%s✓ Migrations Complete      %s(%s)%s", cyan, darkGrey, time.Since(stepStart), reset)

	// --- Step 5: Activate Reserved Tenants ---
	stepStart = time.Now()
	log.Printf("\n%s✓ ACTIVATING RESERVED TENANTS%s", purple, reset)
	if err := tenantManager.PreActivateAllTenants(); err != nil {
		return fmt.Errorf("tenant pre-activation failed: %w", err)
	}
	activeCount, err := tenantManager.GetActiveTenantCount()
	if err != nil {
		log.Printf("%s✗ Active tenant count failed: %v%s", yellow, err, reset)
	}
	log.Printf("%s✓ Activation Complete      %s(%d active in %s)%s", cyan, darkGrey, activeCount, time.Since(stepStart), reset)
	if unavailable := tenantManager.UnavailableTenants(); len(unavailable) > 0 {
		log.Printf("%s✗ Tenants unavailable (retried on request): %v%s", yellow, unavailable, reset)
	}

	// A recovered restore ends here, now that the tenant's context can be built.
	finishPendingRestores(appContainer.ExtendHistoryService, tenantManager, restoredTenantIDs)

	// --- Step 6: Initialize and Warm Tenant Caches ---
	stepStart = time.Now()
	log.Printf("\n%s✓ WARMING CACHE FOR %d TENANTS%s", purple, activeCount, reset)
	reporter := cleanup.NewReporter(cacheManager)
	if err := appContainer.WarmingService.WarmAllTenants(tenantManager, cacheManager, appContainer.ContentMapService, appContainer.BeliefRegistryService, reporter); err != nil {
		log.Printf("%s✗ Cache warming failed: %v%s", yellow, err, reset)
	} else {
		log.Printf("%s✓ Caches Warmed          %s(%s)%s", cyan, darkGrey, time.Since(stepStart), reset)
	}

	// --- Step 7: Start Background Services ---
	stepStart = time.Now()
	cleanupConfig := cleanup.NewConfig()
	cleanupWorker := cleanup.NewWorker(cacheManager, tenantManager.GetDetector(), cleanupConfig, logger)
	// Every worker returns when ctx is cancelled; the shutdown waits for them (bounded)
	// before the database pools are closed.
	var workers sync.WaitGroup
	workers.Go(func() { cleanupWorker.Start(ctx) })
	if appContainer.ShopifyReconciliationWorker != nil {
		workers.Go(func() { appContainer.ShopifyReconciliationWorker.Start(ctx) })
	}
	if appContainer.ShopifyWebhookWorker != nil {
		workers.Go(func() { appContainer.ShopifyWebhookWorker.Start(ctx) })
	}
	if appContainer.BookingReconciliationWorker != nil {
		workers.Go(func() { appContainer.BookingReconciliationWorker.Start(ctx) })
	}
	if appContainer.VideoPipelineWorker != nil {
		workers.Go(func() { appContainer.VideoPipelineWorker.Start(ctx) })
	}
	if appContainer.YouTubeWorker != nil {
		workers.Go(func() { appContainer.YouTubeWorker.Start(ctx) })
	}
	if appContainer.EmailWorker != nil {
		workers.Go(func() { appContainer.EmailWorker.Start(ctx) })
	}
	workers.Go(func() { appContainer.Press.Start(ctx, tenantManager) })
	workers.Go(func() { appContainer.HostedService.Start(ctx) })
	log.Printf("%s✓ Background Services Up   %s(%s)%s", cyan, darkGrey, time.Since(stepStart), reset)

	// --- Step 8: Start HTTP Server ---
	stepStart = time.Now()
	httpServer := server.New(listener, appContainer)
	serveErr := make(chan error, 1)
	go func() {
		// A panic in the accept loop takes the serve-error path: graceful shutdown and a
		// non-zero exit, never a process that is up but no longer serving.
		defer utilities.Recover("http serve", logger.System(), func(v any) {
			serveErr <- fmt.Errorf("panic in http serve: %v", v)
		})
		serveErr <- httpServer.Serve()
	}()
	log.Printf("%s✓ HTTP Server Listening    %s(port: %s, started in %s)%s", cyan, darkGrey, config.Port, time.Since(stepStart), reset)

	// --- Startup Complete ---
	log.Printf("\n%sApplication startup complete %s(%s total)%s", blue, darkGrey, time.Since(totalStart), reset)
	log.Printf("%sServer is now accepting connections at %shttp://localhost:%s%s", white, green, config.Port, reset)

	// --- Graceful Shutdown Sequence ---
	// A signal or a server that stops serving both run the same shutdown; a serve
	// failure is then returned, so the process exits non-zero.
	gracefulShutdown := make(chan os.Signal, 1)
	signal.Notify(gracefulShutdown, syscall.SIGINT, syscall.SIGTERM)
	var serveFailure error
	select {
	case <-gracefulShutdown:
		log.Printf("\n%s[Shutdown]%s Signal received, starting graceful shutdown...", yellow, reset)
	case err := <-serveErr:
		if err == nil {
			err = errors.New("stopped serving")
		}
		serveFailure = fmt.Errorf("HTTP server failed: %w", err)
		logger.System().Error("HTTP server failed", "error", err.Error())
		log.Printf("\n%s[Shutdown]%s HTTP server failed, starting shutdown...", yellow, reset)
	}

	shutdownStart := time.Now()
	cancelBackgroundTasks()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := httpServer.Stop(shutdownCtx); err != nil {
		logger.Shutdown().Error("Error during server shutdown", "error", err.Error())
	} else {
		log.Printf("%s[Shutdown]%s HTTP server stopped.", yellow, reset)
	}

	// A Shopify pass or a Resend send does not take the context, so the wait is bounded;
	// 30 s for the server plus 10 s here stays inside systemd's 90 s stop timeout.
	if waitTimeout(&workers, workerShutdownWait) {
		log.Printf("%s[Shutdown]%s Background workers stopped.", yellow, reset)
	} else {
		log.Printf("%s[Shutdown]%s Background workers still running after %s; exiting.", yellow, reset, workerShutdownWait)
		logger.Shutdown().Warn("Background workers still running at shutdown", "waited", workerShutdownWait.String())
	}

	if err := tenantManager.Close(); err != nil {
		logger.Shutdown().Error("Error closing tenant manager", "error", err.Error())
	} else {
		log.Printf("%s[Shutdown]%s Tenant manager closed.", yellow, reset)
	}

	log.Printf("%s[Shutdown]%s Complete. Total uptime: %s, shutdown duration: %s.", yellow, reset,
		time.Since(totalStart).Round(time.Second), time.Since(shutdownStart))

	return serveFailure
}

// recoverPendingRestores completes the file part of every interrupted site restore and
// returns the tenants that had one.
func recoverPendingRestores(history *services.ExtendHistoryService, tenantIDs []string) []string {
	var restored []string
	for _, tenantID := range tenantIDs {
		pending, err := history.RecoverPendingRestore(tenantID)
		if err != nil {
			log.Printf("✗ Interrupted site restore not completed for %s: %v", tenantID, err)
			continue
		}
		if pending {
			log.Printf("✓ Interrupted site restore completed (%s)", tenantID)
			restored = append(restored, tenantID)
		}
	}
	return restored
}

// finishPendingRestores bumps STYLES_VER and clears the marker for each recovered
// restore. A failure leaves the marker, so the next start tries again.
func finishPendingRestores(history *services.ExtendHistoryService, tenantManager *tenant.Manager, tenantIDs []string) {
	for _, tenantID := range tenantIDs {
		tenantCtx, err := tenantManager.NewContextFromID(tenantID)
		if err == nil {
			err = history.FinishPendingRestore(tenantCtx)
		}
		if err != nil {
			log.Printf("✗ Interrupted site restore not finished for %s: %v", tenantID, err)
		}
	}
}

// workerShutdownWait bounds how long the shutdown waits for the background workers.
const workerShutdownWait = 10 * time.Second

// waitTimeout waits for wg for at most d and reports whether it finished.
func waitTimeout(wg *sync.WaitGroup, d time.Duration) bool {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}

// setupLogging configures application logging
func setupLogging() {
	if os.Getenv("GIN_MODE") == "release" {
		gin.SetMode(gin.ReleaseMode)
	}
	log.SetFlags(0) // Remove flags to allow for custom formatting
}
