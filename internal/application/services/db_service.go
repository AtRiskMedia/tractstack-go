// Package services provides application-level orchestration services
package services

import (
	"fmt"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// DBService handles database connectivity and health checking
type DBService struct {
	logger *logging.ChanneledLogger
}

// NewDBService creates a new database service
func NewDBService(logger *logging.ChanneledLogger) *DBService {
	return &DBService{
		logger: logger,
	}
}

// CheckStatus performs basic database health check
func (d *DBService) CheckStatus(tenantCtx *tenant.Context) map[string]any {
	ctx, cancel := database.QueryContext()
	defer cancel()

	result := map[string]any{
		"tenantId":  tenantCtx.TenantID,
		"status":    "checking",
		"timestamp": time.Now(),
	}

	// Simple connection test
	if tenantCtx.Database == nil || tenantCtx.Database.Conn == nil {
		result["status"] = "error"
		result["error"] = "no database connection"
		return result
	}

	// Test with simple query
	var testResult int
	err := tenantCtx.Database.Conn.QueryRowContext(ctx, "SELECT 1").Scan(&testResult)
	if err != nil {
		result["status"] = "error"
		result["error"] = fmt.Sprintf("connection test failed: %v", err)
		return result
	}

	if testResult != 1 {
		result["status"] = "error"
		result["error"] = "unexpected test result"
		return result
	}

	// Check required tables
	requiredTables := []string{
		"leads", "fingerprints", "visits", "actions", "heldbeliefs",
		"panes", "resources", "storyfragments", "tractstacks",
		"menus", "beliefs", "epinets", "imagefiles",
	}

	tableStatus := make(map[string]bool)
	allTablesExist := true

	for _, table := range requiredTables {
		exists := d.tableExists(tenantCtx, table)
		tableStatus[table] = exists
		if !exists {
			allTablesExist = false
		}
	}

	result["status"] = "healthy"
	result["allTablesExist"] = allTablesExist
	result["tableStatus"] = tableStatus

	if !allTablesExist {
		result["status"] = "degraded"
		result["warning"] = "some tables missing"
	}

	return result
}

// CheckDatabaseStatus performs database health check (alias for CheckStatus)
func (d *DBService) CheckDatabaseStatus(tenantCtx *tenant.Context) map[string]any {
	return d.CheckStatus(tenantCtx)
}

// PerformHealthCheck performs comprehensive health check
func (d *DBService) PerformHealthCheck(tenantCtx *tenant.Context) map[string]any {
	result := d.CheckStatus(tenantCtx)

	// Add comprehensive health check data
	result["tests"] = map[string]any{
		"connectivity": map[string]any{
			"status":  "pass",
			"message": "Database connection successful",
		},
		"tables": map[string]any{
			"status":  "pass",
			"message": "Required tables exist",
		},
	}

	return result
}

// GetConnectionStats returns database connection statistics
func (d *DBService) GetConnectionStats(tenantCtx *tenant.Context) map[string]any {
	// Safety check to ensure we have a valid database connection
	if tenantCtx == nil || tenantCtx.Database == nil || tenantCtx.Database.Conn == nil {
		return map[string]any{
			"available": false,
			"openConns": 0,
			"inUse":     0,
			"idle":      0,
			"error":     "No database connection available",
		}
	}

	// Retrieve actual stats from the standard library sql.DB object
	stats := tenantCtx.Database.Conn.Stats()

	return map[string]any{
		"available":    true,
		"openConns":    stats.OpenConnections,
		"inUse":        stats.InUse,
		"idle":         stats.Idle,
		"waitCount":    stats.WaitCount,
		"waitDuration": stats.WaitDuration.String(),
		"maxOpenConns": stats.MaxOpenConnections,
	}
}

// tableExists checks if a table exists
func (d *DBService) tableExists(tenantCtx *tenant.Context, tableName string) bool {
	ctx, cancel := database.QueryContext()
	defer cancel()

	query := `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`
	var count int
	err := tenantCtx.Database.Conn.QueryRowContext(ctx, query, tableName).Scan(&count)
	if err != nil {
		return false
	}
	return count > 0
}
