package services

import (
	"database/sql"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	domainEvents "github.com/AtRiskMedia/tractstack-go/internal/domain/events"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	_ "github.com/mattn/go-sqlite3"
)

const (
	beliefTestTenant   = "test-tenant"
	beliefTestSession  = "session1"
	beliefTestFP       = "fp1"
	beliefTestSlug     = "likes"
	beliefTestStory    = "sf1"
	beliefTestGated    = "pane-gated"
	beliefTestBeliefID = "belief-1"
)

type beliefTest struct {
	db        *sql.DB
	cm        *manager.Manager
	tenantCtx *tenant.Context
	events    *EventProcessingService
	broadcast *BeliefBroadcastService
	sessions  *SessionBeliefService
	logger    *logging.ChanneledLogger
}

// setupBeliefTest follows setupBunnyResourceTest: an in-memory SQLite database
// with the beliefs and heldbeliefs tables, a cache manager and a tenant context.
// It seeds one belief, one session with its fingerprint state, and a belief
// registry with one pane that is visible only for BELIEVES_YES.
func setupBeliefTest(t *testing.T) *beliefTest {
	t.Helper()

	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	// One connection, so every query sees the same in-memory database.
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS beliefs (id TEXT PRIMARY KEY, title TEXT NOT NULL, slug TEXT NOT NULL UNIQUE, scale TEXT NOT NULL, custom_values TEXT)`,
		`CREATE TABLE IF NOT EXISTS heldbeliefs (id TEXT PRIMARY KEY, belief_id TEXT NOT NULL REFERENCES beliefs(id), fingerprint_id TEXT NOT NULL REFERENCES fingerprints(id), verb TEXT NOT NULL, object TEXT, updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
		`INSERT INTO beliefs (id, title, slug, scale) VALUES ('` + beliefTestBeliefID + `', 'Likes', '` + beliefTestSlug + `', 'yn')`,
	} {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}

	logger, err := logging.NewChanneledLogger(&logging.LoggerConfig{
		OutputToFile:    false,
		OutputToConsole: false,
		DefaultLevel:    slog.LevelError,
		ChannelLevels:   make(map[logging.Channel]slog.Level),
		TimestampFormat: time.RFC3339,
	})
	if err != nil {
		t.Fatal(err)
	}
	cm := manager.NewManager(logger)
	cm.InitializeTenant(beliefTestTenant)

	tenantCtx := &tenant.Context{
		TenantID:     beliefTestTenant,
		Config:       &tenant.Config{TenantID: beliefTestTenant},
		Database:     &tenant.Database{Conn: db, TenantID: beliefTestTenant},
		CacheManager: cm,
		Logger:       logger,
	}

	cm.SetSession(beliefTestTenant, &types.SessionData{
		SessionID:     beliefTestSession,
		FingerprintID: beliefTestFP,
		LastActivity:  time.Now().UTC(),
	})
	cm.SetFingerprintState(beliefTestTenant, &types.FingerprintState{
		FingerprintID: beliefTestFP,
		HeldBeliefs:   map[string][]string{},
		HeldBadges:    map[string]string{},
		LastActivity:  time.Now().UTC(),
	})
	cm.SetStoryfragmentBeliefRegistry(beliefTestTenant, &types.StoryfragmentBeliefRegistry{
		StoryfragmentID: beliefTestStory,
		PaneBeliefPayloads: map[string]types.PaneBeliefData{
			beliefTestGated: {HeldBeliefs: map[string][]string{beliefTestSlug: {"BELIEVES_YES"}}},
		},
		RequiredBeliefs: map[string]bool{beliefTestSlug: true},
	})

	broadcast := NewBeliefBroadcastService(cm, NewBeliefRegistryService(logger), nil)
	return &beliefTest{
		db:        db,
		cm:        cm,
		tenantCtx: tenantCtx,
		events:    NewEventProcessingService(broadcast, NewBeliefEvaluationService(), logger),
		broadcast: broadcast,
		sessions:  NewSessionBeliefService(),
		logger:    logger,
	}
}

func (bt *beliefTest) held(t *testing.T) map[string][]string {
	t.Helper()
	fp, ok := bt.cm.GetFingerprintState(beliefTestTenant, beliefTestFP)
	if !ok {
		t.Fatal("fingerprint state missing")
	}
	return fp.HeldBeliefs
}

func (bt *beliefTest) heldbeliefRows(t *testing.T) int {
	t.Helper()
	var n int
	if err := bt.db.QueryRow(`SELECT COUNT(*) FROM heldbeliefs`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func beliefEvent(slug, verb, object string) domainEvents.Event {
	return domainEvents.Event{ID: slug, Type: "Belief", Verb: verb, Object: object}
}

func TestProcessBeliefConcurrentWithReaders(t *testing.T) {
	bt := setupBeliefTest(t)
	deadline := time.Now().Add(time.Second)
	events := []domainEvents.Event{beliefEvent(beliefTestSlug, "BELIEVES_YES", beliefTestSlug)}

	var wg sync.WaitGroup
	wg.Add(16)
	for i := range 8 {
		go func() {
			defer wg.Done()
			verbs := []string{"BELIEVES_YES", "BELIEVES_NO"}
			for j := 0; time.Now().Before(deadline); j++ {
				ev := beliefEvent(beliefTestSlug, verbs[(i+j)%2], beliefTestSlug)
				if _, err := bt.events.processBelief(bt.tenantCtx, beliefTestSession, ev); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	for i := range 8 {
		go func() {
			defer wg.Done()
			for time.Now().Before(deadline) {
				switch i % 3 {
				case 0:
					beliefs, _ := bt.sessions.GetUserBeliefs(bt.tenantCtx, beliefTestSession)
					for k, v := range beliefs {
						_, _ = k, len(v)
					}
				case 1:
					if _, err := bt.sessions.CreateSessionBeliefContext(bt.tenantCtx, beliefTestSession, beliefTestStory); err != nil {
						t.Error(err)
						return
					}
				default:
					bt.events.captureVisibilitySnapshot(bt.tenantCtx, beliefTestSession, events)
				}
			}
		}()
	}
	wg.Wait()

	if got := bt.held(t)[beliefTestSlug]; len(got) != 1 {
		t.Fatalf("likes = %v, want one value", got)
	}
}

func TestProcessBeliefUnknownSlugLeavesStateUnchanged(t *testing.T) {
	bt := setupBeliefTest(t)
	before, _ := bt.cm.GetFingerprintState(beliefTestTenant, beliefTestFP)

	for _, ev := range []domainEvents.Event{
		beliefEvent("nosuchbelief", "BELIEVES_YES", "nosuchbelief"),
		beliefEvent("nosuchbelief", "IDENTIFY_AS", "Developer"),
	} {
		changed, err := bt.events.processBelief(bt.tenantCtx, beliefTestSession, ev)
		if err != nil || changed {
			t.Fatalf("processBelief(%s) = %v, %v; want false, nil", ev.Verb, changed, err)
		}
	}

	after, _ := bt.cm.GetFingerprintState(beliefTestTenant, beliefTestFP)
	if after != before {
		t.Error("fingerprint state replaced for an unknown slug")
	}
	if _, found := after.HeldBeliefs["nosuchbelief"]; found {
		t.Error("unknown slug written to held beliefs")
	}
	if n := bt.heldbeliefRows(t); n != 0 {
		t.Errorf("heldbeliefs has %d rows, want 0", n)
	}
}

func TestProcessBeliefUnsetSkipsValidation(t *testing.T) {
	bt := setupBeliefTest(t)

	// UNSET of an absent key: no change.
	changed, err := bt.events.processBelief(bt.tenantCtx, beliefTestSession, beliefEvent("gonebelief", "UNSET", "gonebelief"))
	if err != nil || changed {
		t.Fatalf("UNSET of absent key = %v, %v; want false, nil", changed, err)
	}

	// UNSET of a stale key (its belief no longer exists): removed, no row.
	bt.cm.UpdateFingerprintState(beliefTestTenant, beliefTestFP, func(next *types.FingerprintState) bool {
		next.HeldBeliefs["gonebelief"] = []string{"BELIEVES_YES"}
		return true
	})
	changed, err = bt.events.processBelief(bt.tenantCtx, beliefTestSession, beliefEvent("gonebelief", "UNSET", "gonebelief"))
	if err != nil || !changed {
		t.Fatalf("UNSET of stale key = %v, %v; want true, nil", changed, err)
	}
	if _, found := bt.held(t)["gonebelief"]; found {
		t.Error("stale key not removed")
	}
	if n := bt.heldbeliefRows(t); n != 0 {
		t.Errorf("heldbeliefs has %d rows after stale UNSET, want 0", n)
	}

	// UNSET of a known key still writes its analytics row (decision 5).
	if _, err := bt.events.processBelief(bt.tenantCtx, beliefTestSession, beliefEvent(beliefTestSlug, "BELIEVES_YES", beliefTestSlug)); err != nil {
		t.Fatal(err)
	}
	changed, err = bt.events.processBelief(bt.tenantCtx, beliefTestSession, beliefEvent(beliefTestSlug, "UNSET", beliefTestSlug))
	if err != nil || !changed {
		t.Fatalf("UNSET of known key = %v, %v; want true, nil", changed, err)
	}
	var verb, beliefID string
	if err := bt.db.QueryRow(`SELECT verb, belief_id FROM heldbeliefs ORDER BY rowid DESC LIMIT 1`).Scan(&verb, &beliefID); err != nil {
		t.Fatal(err)
	}
	if verb != "UNSET" || beliefID != beliefTestBeliefID {
		t.Errorf("last row = %s/%s, want UNSET/%s", verb, beliefID, beliefTestBeliefID)
	}
}

func TestProcessBeliefRejectsOversizedValue(t *testing.T) {
	bt := setupBeliefTest(t)
	long := strings.Repeat("a", MaxBeliefValueLength+1)

	for _, ev := range []domainEvents.Event{
		beliefEvent(beliefTestSlug, long, beliefTestSlug),
		beliefEvent(beliefTestSlug, "IDENTIFY_AS", long),
	} {
		changed, err := bt.events.processBelief(bt.tenantCtx, beliefTestSession, ev)
		if err != nil || changed {
			t.Fatalf("oversized %s = %v, %v; want false, nil", ev.Verb, changed, err)
		}
	}
	if len(bt.held(t)) != 0 {
		t.Errorf("held beliefs = %v, want empty", bt.held(t))
	}
	if n := bt.heldbeliefRows(t); n != 0 {
		t.Errorf("heldbeliefs has %d rows, want 0", n)
	}

	// A value of exactly the cap is accepted.
	atCap := strings.Repeat("a", MaxBeliefValueLength)
	changed, err := bt.events.processBelief(bt.tenantCtx, beliefTestSession, beliefEvent(beliefTestSlug, "IDENTIFY_AS", atCap))
	if err != nil || !changed {
		t.Fatalf("IDENTIFY_AS at the cap = %v, %v; want true, nil", changed, err)
	}
}

func TestValidateBeliefRejectsLongCustomValue(t *testing.T) {
	s := &BeliefService{}
	belief := &content.BeliefNode{
		ID: "b1", Title: "Role", Slug: "role", Scale: "custom",
		CustomValues: []string{strings.Repeat("a", MaxBeliefValueLength)},
	}
	if err := s.validateBelief(belief); err != nil {
		t.Fatalf("value at the cap rejected: %v", err)
	}
	belief.CustomValues = []string{strings.Repeat("a", MaxBeliefValueLength+1)}
	if err := s.validateBelief(belief); err == nil {
		t.Fatal("value over the cap accepted")
	}
}
