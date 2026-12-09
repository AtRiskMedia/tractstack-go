package services

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/user"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/sale"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry/tursotest"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
)

func TestOrphanScansReturnACutRead(t *testing.T) {
	bt := setupBeliefTest(t)
	service := NewOrphanAnalysisService(bt.logger)
	files := func() error { _, err := service.scanFileDependenciesOptimized(bt.tenantCtx); return err }
	beliefs := func() error { _, err := service.scanBeliefDependenciesFromCache(bt.tenantCtx, bt.cm); return err }
	for query, scan := range map[string]func() error{
		"SELECT id FROM files": files, "FROM file_panes": files, "FROM file_resources": files,
		"SELECT id FROM beliefs": beliefs, "SELECT id, slug FROM beliefs": beliefs,
	} {
		bt.tenantCtx.Database.Conn = tursotest.OpenCut(t, query)
		if err := scan(); !errors.Is(err, tursotest.ErrCut) {
			t.Errorf("%q cut: err = %v, want the cut", query, err)
		}
	}
}

// A refund whose earlier refunds were not all read must not set the refunded amount.
func TestRefundReturnsACutRead(t *testing.T) {
	bt := setupBeliefTest(t)
	repo := sale.NewSaleRepository(tursotest.OpenCut(t, "FROM sale_refunds"), bt.logger)
	if _, err := repo.ApplyRefund("default", "1", "1", []string{"1"}, time.Now()); !errors.Is(err, tursotest.ErrCut) {
		t.Errorf("err = %v, want the cut", err)
	}
}

const (
	knownVisitor = "01M9000000000000000000000A"
	visitSecret  = "failed-read-secret"
)

// setupKnownVisitor is setupBeliefTest with one visitor on record who answered yes.
func setupKnownVisitor(t *testing.T) (*beliefTest, *SessionService) {
	t.Helper()
	bt := setupBeliefTest(t)
	for _, statement := range []string{
		`CREATE TABLE fingerprints (id TEXT PRIMARY KEY, lead_id TEXT, created_at TIMESTAMP)`,
		`CREATE TABLE visits (id TEXT PRIMARY KEY, fingerprint_id TEXT, campaign_id TEXT, created_at TIMESTAMP)`,
		`INSERT INTO fingerprints VALUES ('` + knownVisitor + `', 'lead-1', '2026-12-01 10:00:00')`,
		`INSERT INTO visits VALUES ('visit-1', '` + knownVisitor + `', NULL, '2026-12-01 10:00:00')`,
		`INSERT INTO heldbeliefs (id, belief_id, fingerprint_id, verb, updated_at) VALUES ('h1', '` + beliefTestBeliefID + `', '` + knownVisitor + `', 'BELIEVES_YES', '2026-12-01 10:00:00')`,
	} {
		if _, err := bt.db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	bt.tenantCtx.Config.JWTSecret = visitSecret
	return bt, NewSessionService(bt.broadcast, bt.logger)
}

// breakTable makes every read of a table fail until the returned function is called.
func breakTable(t *testing.T, db *sql.DB, table string) func() {
	t.Helper()
	rename := func(from, to string) {
		// The old name stays in the foreign keys of other tables.
		for _, statement := range []string{`PRAGMA legacy_alter_table = ON`, `ALTER TABLE ` + from + ` RENAME TO ` + to} {
			if _, err := db.Exec(statement); err != nil {
				t.Fatal(err)
			}
		}
	}
	rename(table, "away_"+table)
	return func() { rename("away_"+table, table) }
}

// A visitor whose record or answers cannot be read is neither a new visitor nor one
// without answers: the visit fails, nothing is cached or stored, and the next visit finds
// them.
func TestVisitDoesNotReplaceAVisitorItCannotRead(t *testing.T) {
	for _, table := range []string{"fingerprints", "heldbeliefs"} {
		t.Run(table, func(t *testing.T) {
			bt, sessions := setupKnownVisitor(t)
			sessionID := "open-page"
			visit := func() *SessionResult {
				return sessions.ProcessVisitRequest(&VisitRequest{
					SessionID:        &sessionID,
					FingerprintToken: security.SignFingerprint(beliefTestTenant, knownVisitor, visitSecret),
				}, beliefTestStory, bt.tenantCtx)
			}

			repair := breakTable(t, bt.db, table)
			if result := visit(); result.Success {
				t.Fatalf("visit while %s cannot be read = %+v, want a failure", table, result)
			}
			if _, cached := bt.cm.GetSession(beliefTestTenant, sessionID); cached {
				t.Error("the failed visit left a session in the cache")
			}
			if _, cached := bt.cm.GetFingerprintState(beliefTestTenant, knownVisitor); cached {
				t.Error("the failed visit left the visitor without answers in the cache")
			}

			repair()
			if result := visit(); !result.Success || result.FingerprintID != knownVisitor {
				t.Fatalf("visit once %s can be read = %+v, want the same visitor", table, result)
			}
			state, _ := bt.cm.GetFingerprintState(beliefTestTenant, knownVisitor)
			if state == nil || len(state.HeldBeliefs[beliefTestSlug]) != 1 {
				t.Errorf("answers = %+v, want the stored one", state)
			}
			var visitors int
			if err := bt.db.QueryRow(`SELECT COUNT(*) FROM fingerprints`).Scan(&visitors); err != nil || visitors != 1 {
				t.Errorf("%d visitors on record, %v; want 1", visitors, err)
			}
		})
	}
}

// Signing in follows the same rule, for the lead's record and for their answers.
func TestProfileSessionDoesNotReplaceALeadItCannotRead(t *testing.T) {
	for _, table := range []string{"fingerprints", "heldbeliefs"} {
		t.Run(table, func(t *testing.T) {
			bt, sessions := setupKnownVisitor(t)
			profile := &user.Profile{LeadID: "lead-1"}

			repair := breakTable(t, bt.db, table)
			if response, err := sessions.HandleProfileSession(bt.tenantCtx, profile, "signed-in"); err == nil {
				t.Fatalf("sign-in while %s cannot be read = %+v, want an error", table, response)
			}
			if _, cached := bt.cm.GetSession(beliefTestTenant, "signed-in"); cached {
				t.Error("the failed sign-in left a session in the cache")
			}

			repair()
			response, err := sessions.HandleProfileSession(bt.tenantCtx, profile, "signed-in")
			if err != nil || response.Fingerprint != knownVisitor {
				t.Fatalf("sign-in once %s can be read = %+v, %v; want the same visitor", table, response, err)
			}
			state, _ := bt.cm.GetFingerprintState(beliefTestTenant, knownVisitor)
			if state == nil || len(state.HeldBeliefs[beliefTestSlug]) != 1 {
				t.Errorf("answers = %+v, want the stored one", state)
			}
		})
	}
}

// The lookup alone fails, and everything after it would work: a new visitor could be made,
// and must not be.
func TestFailedLookupMakesNoNewVisitor(t *testing.T) {
	for name, call := range map[string]func(*beliefTest, *SessionService) error{
		"visit": func(bt *beliefTest, sessions *SessionService) error {
			sessionID := "open-page"
			result := sessions.ProcessVisitRequest(&VisitRequest{
				SessionID:        &sessionID,
				FingerprintToken: security.SignFingerprint(beliefTestTenant, knownVisitor, visitSecret),
			}, beliefTestStory, bt.tenantCtx)
			if !result.Success {
				return errors.New(result.Error)
			}
			return nil
		},
		"sign-in": func(bt *beliefTest, sessions *SessionService) error {
			_, err := sessions.HandleProfileSession(bt.tenantCtx, &user.Profile{LeadID: "lead-1"}, "signed-in")
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			bt, sessions := setupKnownVisitor(t)
			path := filepath.Join(t.TempDir(), "tractstack.db")
			if _, err := bt.db.Exec(`VACUUM INTO ?`, path); err != nil {
				t.Fatal(err)
			}
			local, err := sql.Open("sqlite3", database.SQLiteDSN(path))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = local.Close() })
			srv := tursotest.NewOver(t, local)
			connector, err := tursoretry.NewConnector(srv.URL, "test-token")
			if err != nil {
				t.Fatal(err)
			}
			bt.tenantCtx.Database.Conn = sql.OpenDB(connector)
			t.Cleanup(func() { _ = bt.tenantCtx.Database.Conn.Close() })

			srv.Drop(3) // database/sql sends a query three times before it gives up
			if err := call(bt, sessions); err == nil {
				t.Error("the call succeeded without knowing the visitor")
			}
			var visitors int
			if err := local.QueryRow(`SELECT COUNT(*) FROM fingerprints`).Scan(&visitors); err != nil || visitors != 1 {
				t.Errorf("%d visitors on record, %v; want 1", visitors, err)
			}
		})
	}
}
