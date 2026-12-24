// Package testsupport holds the setup the tests of many packages share. It imports only
// the logging and schema packages, so the tests of every other package can use it.
package testsupport

import (
	"database/sql"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
)

// QuietLogger is a logger that writes nowhere.
func QuietLogger(t testing.TB) *logging.ChanneledLogger {
	t.Helper()
	cfg := logging.DefaultLoggerConfig()
	cfg.OutputToFile = false
	cfg.OutputToConsole = false
	logger, err := logging.NewChanneledLogger(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return logger
}

// SchemaDB is an in-memory SQLite database with the real schema, on one connection,
// closed when the test ends. The test's file needs the fts5 build tag.
func SchemaDB(t testing.TB) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if err := database.NewTableCreator().CreateSchema(t.Context(), db); err != nil {
		t.Fatalf("schema creation failed: %v", err)
	}
	return db
}
