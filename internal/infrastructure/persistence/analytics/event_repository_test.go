package analytics

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	domain "github.com/AtRiskMedia/tractstack-go/internal/domain/analytics"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
)

// failingDriver refuses every statement with a busy error and counts the attempts.
type failingDriver struct{ execs *atomic.Int64 }

func (d failingDriver) Open(string) (driver.Conn, error) { return failingConn(d), nil }

type failingConn struct{ execs *atomic.Int64 }

func (c failingConn) Prepare(string) (driver.Stmt, error) { return failingStmt(c), nil }
func (c failingConn) Close() error                        { return nil }
func (c failingConn) Begin() (driver.Tx, error)           { return nil, errors.New("no transactions") }

type failingStmt struct{ execs *atomic.Int64 }

func (s failingStmt) Close() error  { return nil }
func (s failingStmt) NumInput() int { return -1 }
func (s failingStmt) Exec([]driver.Value) (driver.Result, error) {
	s.execs.Add(1)
	return nil, errors.New("database is locked (5) (SQLITE_BUSY)")
}
func (s failingStmt) Query([]driver.Value) (driver.Rows, error) {
	return nil, errors.New("no queries")
}

// failingExecs counts the statements the failing driver was asked to run. The driver
// is registered once for the package: database/sql refuses a second registration.
var failingExecs = &atomic.Int64{}

func init() {
	sql.Register("plan30-failing", failingDriver{failingExecs})
}

// An event insert that fails for a busy database is tried once and its error is
// returned: the visitor's request has already waited out the busy timeout, and the
// caller logs the drop.
func TestStoreActionEventFailureIsNotRetried(t *testing.T) {
	execs := failingExecs
	execs.Store(0)
	db, err := sql.Open("plan30-failing", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	loggerConfig := logging.DefaultLoggerConfig()
	loggerConfig.OutputToFile = false
	loggerConfig.OutputToConsole = false
	logger, err := logging.NewChanneledLogger(loggerConfig)
	if err != nil {
		t.Fatal(err)
	}
	repo := NewSQLEventRepository(&database.DB{DB: db}, logger)

	err = repo.StoreActionEvent(&domain.ActionEvent{ObjectID: "page", ObjectType: "StoryFragment", Verb: "PAGEVIEWED", FingerprintID: "f", VisitID: "v", CreatedAt: time.Now()})
	if err == nil {
		t.Fatal("a failed action insert returned no error")
	}
	if got := execs.Load(); got != 1 {
		t.Errorf("the action insert was tried %d times; want 1", got)
	}

	execs.Store(0)
	err = repo.StoreBeliefEvent(&domain.BeliefEvent{BeliefID: "b", FingerprintID: "f", Verb: "BELIEVES_YES", UpdatedAt: time.Now()})
	if err == nil {
		t.Fatal("a failed belief insert returned no error")
	}
	if got := execs.Load(); got != 1 {
		t.Errorf("the belief insert was tried %d times; want 1", got)
	}
}
