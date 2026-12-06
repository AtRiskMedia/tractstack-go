// Package tenant provides database abstraction for multi-tenant support.
package tenant

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	_ "github.com/mattn/go-sqlite3" // we got Turso
)

var (
	connectionPools = make(map[string]*sql.DB)
	poolMutex       = &sync.RWMutex{}

	// sqliteCreateMutex is held while a local SQLite pool is opened and first pinged.
	// The first connection to a new file switches it to write-ahead logging, and SQLite
	// refuses that switch while another connection is opening the same file, so
	// creators of local pools take turns. Turso pools are opened without it.
	sqliteCreateMutex = &sync.Mutex{}

	// poolCloseGrace is how long a pool retired by ReloadTenant stays open, so requests
	// still holding the old context can finish.
	poolCloseGrace = 2 * time.Minute

	// validateTursoURL checks a stored Turso URL before it is opened; tests that open
	// tursotest's local stand-in replace it.
	validateTursoURL = ValidateTursoURL
)

// Database represents a tenant-specific database connection and configuration.
type Database struct {
	Conn     *sql.DB
	TenantID string
	UseTurso bool
	isPooled bool
	poolKey  string
	logger   *logging.ChanneledLogger
}

// NewDatabase returns the tenant's pooled database connection, opening it on first use.
// A pooled connection is never closed here: a failed ping on it is logged and the pool
// is returned anyway, since database/sql already discards broken driver connections.
func NewDatabase(cfg *Config, logger *logging.ChanneledLogger) (*Database, error) {
	start := time.Now()
	logger.Database().Debug("Creating new database connection", "tenantID", cfg.TenantID, "tursoEnabled", cfg.TursoEnabled)

	// A tenant marked as Turso never falls back to an empty local file.
	if cfg.TursoEnabled && (cfg.TursoDatabase == "" || cfg.TursoToken == "") {
		logger.Database().Error("Tenant is marked as Turso but its database URL or token is missing", "tenantID", cfg.TenantID)
		return nil, fmt.Errorf("tenant %s is marked as Turso but its database URL or token is missing", cfg.TenantID)
	}
	wantTurso := wantsTurso(cfg)
	if wantTurso {
		if err := validateTursoURL(cfg.TursoDatabase); err != nil {
			logger.Database().Error("Stored Turso database URL refused", "tenantID", cfg.TenantID, "error", err)
			return nil, fmt.Errorf("tenant %s: %w", cfg.TenantID, err)
		}
	}

	poolKey := getPoolKey(cfg)

	poolMutex.RLock()
	pooledConn, exists := connectionPools[poolKey]
	poolMutex.RUnlock()
	if exists {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()

		if err := pooledConn.PingContext(ctx); err != nil {
			logger.Database().Warn("Pooled connection failed ping; keeping the pool", "poolKey", poolKey, "tenantID", cfg.TenantID, "error", err)
		} else {
			logger.Database().Info("Reusing existing pooled database connection",
				"tenantID", cfg.TenantID,
				"poolKey", poolKey,
				"useTurso", wantTurso,
				"duration", time.Since(start))
		}

		duration := time.Since(start)
		if duration > config.SlowQueryThreshold {
			logger.LogSlowQuery("DATABASE_CONNECTION_REUSE", duration, cfg.TenantID)
		}

		return &Database{
			Conn:     pooledConn,
			TenantID: cfg.TenantID,
			UseTurso: wantTurso,
			isPooled: true,
			poolKey:  poolKey,
			logger:   logger,
		}, nil
	}

	var conn *sql.DB
	var err error
	var useTurso bool

	if wantTurso {
		logger.Database().Debug("Attempting Turso connection", "tenantID", cfg.TenantID, "database", cfg.TursoDatabase)

		conn, err = openTurso(cfg.TursoDatabase, cfg.TursoToken)
		if err != nil {
			logger.Database().Error("Turso connection failed", "error", err.Error(), "tenantID", cfg.TenantID)
			return nil, fmt.Errorf("turso connection failed for tenant %s: %w", cfg.TenantID, err)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		if err := pingNewTursoConnection(ctx, conn, cfg.TenantID, logger); err != nil {
			if closeErr := conn.Close(); closeErr != nil {
				logger.Database().Error("Failed to close Turso connection after ping failure", "error", closeErr)
			}
			return nil, fmt.Errorf("turso ping failed for tenant %s: %w", cfg.TenantID, err)
		}
		logger.Database().Info("Turso connection established", "tenantID", cfg.TenantID, "database", cfg.TursoDatabase)
		useTurso = true
	} else {
		sqliteCreateMutex.Lock()
		defer sqliteCreateMutex.Unlock()

		// A creator that waited for the lock finds the pool the first one made.
		poolMutex.RLock()
		existing, created := connectionPools[poolKey]
		poolMutex.RUnlock()
		if created {
			return &Database{
				Conn:     existing,
				TenantID: cfg.TenantID,
				UseTurso: false,
				isPooled: true,
				poolKey:  poolKey,
				logger:   logger,
			}, nil
		}

		logger.Database().Debug("Using SQLite fallback", "tenantID", cfg.TenantID, "path", cfg.SQLitePath)

		dbDir := filepath.Dir(cfg.SQLitePath)
		if err := os.MkdirAll(dbDir, 0o755); err != nil {
			logger.Database().Error("Failed to create database directory", "error", err.Error(), "dir", dbDir, "tenantID", cfg.TenantID)
			return nil, fmt.Errorf("failed to create database directory for tenant %s: %w", cfg.TenantID, err)
		}

		conn, err = sql.Open("sqlite3", database.SQLiteDSN(cfg.SQLitePath))
		if err != nil {
			logger.Database().Error("SQLite fallback connection failed", "error", err.Error(), "tenantID", cfg.TenantID, "path", cfg.SQLitePath)
			return nil, fmt.Errorf("sqlite connection failed for tenant %s: %w", cfg.TenantID, err)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		if err := conn.PingContext(ctx); err != nil {
			logger.Database().Error("SQLite fallback ping failed", "error", err.Error(), "tenantID", cfg.TenantID)
			if closeErr := conn.Close(); closeErr != nil {
				logger.Database().Error("Failed to close SQLite connection after ping failure", "error", closeErr)
			}
			return nil, fmt.Errorf("sqlite ping failed for tenant %s: %w", cfg.TenantID, err)
		}
		logger.Database().Info("SQLite fallback connection established", "tenantID", cfg.TenantID, "path", cfg.SQLitePath)
		useTurso = false
	}

	logger.Database().Debug("Configuring database connection pool",
		"tenantID", cfg.TenantID,
		"maxOpenConns", config.DBMaxOpenConns,
		"maxIdleConns", config.DBMaxIdleConns,
		"connMaxLifetime", config.DBConnMaxLifetimeMinutes,
		"connMaxIdleTime", config.DBConnMaxIdleMinutes)

	conn.SetMaxOpenConns(config.DBMaxOpenConns)
	conn.SetMaxIdleConns(config.DBMaxIdleConns)
	conn.SetConnMaxLifetime(time.Duration(config.DBConnMaxLifetimeMinutes) * time.Minute)
	conn.SetConnMaxIdleTime(time.Duration(config.DBConnMaxIdleMinutes) * time.Minute)

	// The open and ping ran without the lock: re-check, so a concurrent creator's pool
	// wins and this handle is closed instead of orphaned.
	poolMutex.Lock()
	if existing, raced := connectionPools[poolKey]; raced {
		poolMutex.Unlock()
		if err := conn.Close(); err != nil {
			logger.Database().Error("Failed to close a duplicate database connection", "error", err, "tenantID", cfg.TenantID)
		}
		return &Database{
			Conn:     existing,
			TenantID: cfg.TenantID,
			UseTurso: useTurso,
			isPooled: true,
			poolKey:  poolKey,
			logger:   logger,
		}, nil
	}
	connectionPools[poolKey] = conn
	poolMutex.Unlock()

	logger.Database().Info("Database connection added to pool", "poolKey", poolKey, "tenantID", cfg.TenantID)

	logger.Database().Info("Database connection created successfully",
		"tenantID", cfg.TenantID,
		"useTurso", useTurso,
		"pooled", true,
		"duration", time.Since(start))

	duration := time.Since(start)
	if duration > config.SlowQueryThreshold {
		logger.LogSlowQuery("DATABASE_CONNECTION_CREATE", duration, cfg.TenantID)
	}

	return &Database{
		Conn:     conn,
		TenantID: cfg.TenantID,
		UseTurso: useTurso,
		isPooled: true,
		poolKey:  poolKey,
		logger:   logger,
	}, nil
}

// retirePool takes a database's pool out of the pool map, if it is still there, and
// closes it after poolCloseGrace. sql.DB.Close waits for queries already running.
func retirePool(db *Database, logger *logging.ChanneledLogger) {
	poolMutex.Lock()
	if current, exists := connectionPools[db.poolKey]; exists && current == db.Conn {
		delete(connectionPools, db.poolKey)
	}
	poolMutex.Unlock()

	conn := db.Conn
	key := db.poolKey
	logger.Database().Info("Database pool retired; closing after the grace period", "poolKey", key, "tenantID", db.TenantID, "grace", poolCloseGrace)
	time.AfterFunc(poolCloseGrace, func() {
		// Close runs driver code; the pool has already left the map, so a recovered
		// panic leaves nothing inconsistent.
		defer utilities.Recover("retire database pool", logger.Database(), nil)
		if err := conn.Close(); err != nil {
			logger.Database().Error("Failed to close a retired database pool", "poolKey", key, "error", err)
		}
	})
}

// closePool takes a database's pool out of the pool map, if it is still there, and
// closes it at once. It is for a tenant whose files are being removed, where no request
// may go on using the handle (EvictTenant).
func closePool(db *Database, logger *logging.ChanneledLogger) {
	poolMutex.Lock()
	if current, exists := connectionPools[db.poolKey]; exists && current == db.Conn {
		delete(connectionPools, db.poolKey)
	}
	poolMutex.Unlock()

	if err := db.Conn.Close(); err != nil {
		logger.Database().Error("Failed to close an evicted database pool", "poolKey", db.poolKey, "tenantID", db.TenantID, "error", err)
		return
	}
	logger.Database().Info("Database pool evicted", "poolKey", db.poolKey, "tenantID", db.TenantID)
}

// pingNewTursoConnection pings a new Turso connection, and once more when the first
// ping fails. A second ping that succeeds carries on with the connection.
func pingNewTursoConnection(ctx context.Context, conn *sql.DB, tenantID string, logger *logging.ChanneledLogger) error {
	err := conn.PingContext(ctx)
	if err == nil {
		return nil
	}
	logger.Database().Error("Turso ping failed", "error", err.Error(), "tenantID", tenantID)
	err = conn.PingContext(ctx)
	if err == nil {
		return nil
	}
	logger.Database().Error("Turso ping failed", "error", err.Error(), "tenantID", tenantID)
	return err
}

// openTurso opens a Turso pool through the retrying driver's connector, with the token
// passed as an option: no error from the driver can contain it.
func openTurso(databaseURL, token string) (*sql.DB, error) {
	connector, err := tursoretry.NewConnector(databaseURL, token)
	if err != nil {
		return nil, err
	}
	return sql.OpenDB(connector), nil
}

// wantsTurso reports whether the tenant's database is opened on Turso: the switch, the
// URL and the token are all set. Anything else is the tenant's local SQLite file.
func wantsTurso(cfg *Config) bool {
	return cfg.TursoEnabled && cfg.TursoDatabase != "" && cfg.TursoToken != ""
}

// getPoolKey names the pool a config opens. A Turso key carries a hash of the URL and
// token, so other credentials never reuse an old handle; the key never carries either.
func getPoolKey(cfg *Config) string {
	if wantsTurso(cfg) {
		sum := sha256.Sum256([]byte(cfg.TursoDatabase + "\x00" + cfg.TursoToken))
		return fmt.Sprintf("turso:%s:%s", cfg.TenantID, hex.EncodeToString(sum[:])[:16])
	}
	return fmt.Sprintf("sqlite:%s", cfg.SQLitePath)
}

// Close terminates the underlying database connection.
func (db *Database) Close() error {
	if db.isPooled {
		db.logger.Database().Debug("Skipping close for pooled connection", "tenantID", db.TenantID)
		return nil
	}
	if db.Conn != nil {
		db.logger.Database().Info("Closing non-pooled database connection", "tenantID", db.TenantID)
		return db.Conn.Close()
	}
	return nil
}

// GetConnectionInfo returns a string describing the current database connection status.
func (db *Database) GetConnectionInfo() string {
	poolStatus := ""
	if db.isPooled {
		poolStatus = " (pooled)"
	}
	if db.UseTurso {
		return fmt.Sprintf("Turso (tenant: %s)%s", db.TenantID, poolStatus)
	}
	return fmt.Sprintf("SQLite (tenant: %s)%s", db.TenantID, poolStatus)
}

// GetPoolStats returns a map of current connection pool metrics.
func GetPoolStats() map[string]int {
	poolMutex.RLock()
	defer poolMutex.RUnlock()

	stats := make(map[string]int)
	stats["totalPools"] = len(connectionPools)

	for poolKey := range connectionPools {
		if conn := connectionPools[poolKey]; conn != nil {
			dbStats := conn.Stats()
			stats[poolKey+"_openConnections"] = dbStats.OpenConnections
			stats[poolKey+"_inUse"] = dbStats.InUse
			stats[poolKey+"_idle"] = dbStats.Idle
		}
	}

	return stats
}
