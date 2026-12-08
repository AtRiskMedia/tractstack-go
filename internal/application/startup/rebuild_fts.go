package startup

import (
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/fts"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// RebuildFTS rebuilds the search tables of every active tenant and prints what it stored.
// It starts no server, so it can run next to one. A tenant that fails keeps its tables, and
// the others carry on.
func RebuildFTS() error {
	if err := config.Err(); err != nil {
		return fmt.Errorf("invalid configuration (.env or environment):\n%w", err)
	}
	tursoretry.LimitHTTP()
	loggerConfig := logging.DefaultLoggerConfig()
	loggerConfig.OutputToFile = false // the log files belong to the server
	loggerConfig.DefaultLevel = slog.LevelWarn
	logger, err := logging.NewChanneledLogger(loggerConfig)
	if err != nil {
		return fmt.Errorf("failed to initialize logger: %w", err)
	}
	manager, err := tenant.NewManager(logger)
	if err != nil {
		return err
	}
	defer func() { _ = manager.Close() }()

	var failed error
	registry := manager.GetDetector().GetRegistry()
	for _, tenantID := range slices.Sorted(maps.Keys(registry.Tenants)) {
		if registry.Tenants[tenantID].Status != "active" {
			continue
		}
		start := time.Now()
		counts, err := rebuildTenantFTS(manager, tenantID)
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("tenant %s: %w", tenantID, err))
			continue
		}
		fmt.Printf("Search rebuilt for %s: %d panes, %d pages, %d resources in %s\n", tenantID, counts.Panes, counts.Pages, counts.Resources, time.Since(start).Round(time.Millisecond))
	}
	return failed
}

func rebuildTenantFTS(manager *tenant.Manager, tenantID string) (fts.Counts, error) {
	dbCtx, cancel := database.StartupContext()
	defer cancel()

	ctx, err := manager.NewContextFromID(tenantID)
	if err != nil {
		return fts.Counts{}, err
	}
	return fts.Rebuild(dbCtx, ctx.Database.Conn)
}
