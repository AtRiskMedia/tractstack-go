package services

import (
	"testing"

	domainEvents "github.com/AtRiskMedia/tractstack-go/internal/domain/events"
)

const (
	restoredSession = "restored-session"
	restoredFP      = "restored-fingerprint"
)

// A session restored after a server restart has its belief state, so the visit
// handshake keeps it and a belief the visitor then sets is applied and stored. Before,
// the restore cached only the session row and every belief click was dropped.
func TestRestoredSessionAcceptsBeliefs(t *testing.T) {
	bt := setupBeliefTest(t)
	sessions := NewSessionService(bt.broadcast, bt.logger)

	CacheVisitorSession(bt.tenantCtx, bt.logger, restoredSession, restoredFP, "visit-1", nil)

	state, ok := bt.cm.GetFingerprintState(beliefTestTenant, restoredFP)
	if !ok {
		t.Fatal("the restored session has no fingerprint state")
	}
	if len(state.HeldBeliefs) != 0 {
		t.Fatalf("an anonymous visitor's restored beliefs = %v, want none", state.HeldBeliefs)
	}
	if session, ok := bt.cm.GetSession(beliefTestTenant, restoredSession); !ok || session.FingerprintID != restoredFP || session.VisitID != "visit-1" {
		t.Fatalf("restored session = %+v, %v", session, ok)
	}

	sessionID := restoredSession
	if result := sessions.ProcessVisitRequest(&VisitRequest{SessionID: &sessionID}, beliefTestStory, bt.tenantCtx); !result.Success || result.FingerprintID != restoredFP {
		t.Fatalf("visit handshake on the restored session = %+v", result)
	}
	if _, ok := bt.cm.GetFingerprintState(beliefTestTenant, restoredFP); !ok {
		t.Fatal("the fingerprint state is gone after the visit handshake")
	}

	changed, err := bt.events.processBelief(bt.tenantCtx, restoredSession, domainEvents.Event{ID: beliefTestSlug, Type: "Belief", Verb: "BELIEVES_YES", Object: beliefTestSlug})
	if err != nil || !changed {
		t.Fatalf("belief on the restored session: changed = %v, err = %v; want it applied", changed, err)
	}
	state, _ = bt.cm.GetFingerprintState(beliefTestTenant, restoredFP)
	if got := state.HeldBeliefs[beliefTestSlug]; len(got) != 1 || got[0] != "BELIEVES_YES" {
		t.Fatalf("held beliefs after the click = %v", state.HeldBeliefs)
	}
	var stored int
	if err := bt.db.QueryRow(`SELECT COUNT(*) FROM heldbeliefs WHERE fingerprint_id = ? AND verb = 'BELIEVES_YES'`, restoredFP).Scan(&stored); err != nil || stored != 1 {
		t.Fatalf("stored belief rows = %d, %v; want 1", stored, err)
	}
}

// A known lead's stored beliefs come back with the restored session; an anonymous
// visitor's do not; and a state already in the cache is kept as it is.
func TestRestoredSessionLoadsLeadBeliefs(t *testing.T) {
	bt := setupBeliefTest(t)
	if _, err := bt.db.Exec(`INSERT INTO heldbeliefs (id, belief_id, fingerprint_id, verb, updated_at) VALUES ('h1', ?, ?, 'BELIEVES_YES', '2026-12-01 10:00:00'), ('h2', ?, 'anonymous-fp', 'BELIEVES_YES', '2026-12-01 10:00:00')`,
		beliefTestBeliefID, restoredFP, beliefTestBeliefID); err != nil {
		t.Fatal(err)
	}

	leadID := "lead-1"
	CacheVisitorSession(bt.tenantCtx, bt.logger, restoredSession, restoredFP, "visit-1", &leadID)
	state, ok := bt.cm.GetFingerprintState(beliefTestTenant, restoredFP)
	if !ok || len(state.HeldBeliefs[beliefTestSlug]) != 1 || state.HeldBeliefs[beliefTestSlug][0] != "BELIEVES_YES" {
		t.Fatalf("a lead's restored beliefs = %+v, %v; want the stored belief", state, ok)
	}
	if state.LeadID == nil || *state.LeadID != leadID {
		t.Fatalf("restored state lead = %v, want %s", state.LeadID, leadID)
	}
	if session, _ := bt.cm.GetSession(beliefTestTenant, restoredSession); session == nil || session.LeadID == nil || *session.LeadID != leadID {
		t.Fatalf("restored session lead = %+v", session)
	}

	CacheVisitorSession(bt.tenantCtx, bt.logger, "anonymous-session", "anonymous-fp", "visit-2", nil)
	if state, ok := bt.cm.GetFingerprintState(beliefTestTenant, "anonymous-fp"); !ok || len(state.HeldBeliefs) != 0 {
		t.Fatalf("an anonymous visitor's restored beliefs = %+v, %v; want a state with none", state, ok)
	}

	// A second session of an anonymous visitor keeps the beliefs already in memory
	// (they are not reloaded from the database, so a fresh state would lose them).
	if _, err := bt.events.processBelief(bt.tenantCtx, "anonymous-session", domainEvents.Event{ID: beliefTestSlug, Type: "Belief", Verb: "BELIEVES_NO", Object: beliefTestSlug}); err != nil {
		t.Fatal(err)
	}
	CacheVisitorSession(bt.tenantCtx, bt.logger, "anonymous-second-session", "anonymous-fp", "visit-2", nil)
	if state, _ := bt.cm.GetFingerprintState(beliefTestTenant, "anonymous-fp"); len(state.HeldBeliefs[beliefTestSlug]) != 1 || state.HeldBeliefs[beliefTestSlug][0] != "BELIEVES_NO" {
		t.Fatalf("an anonymous visitor's beliefs after a second session = %v, want them kept", state.HeldBeliefs)
	}

	// The same for a lead.
	if _, err := bt.events.processBelief(bt.tenantCtx, restoredSession, domainEvents.Event{ID: beliefTestSlug, Type: "Belief", Verb: "BELIEVES_NO", Object: beliefTestSlug}); err != nil {
		t.Fatal(err)
	}
	CacheVisitorSession(bt.tenantCtx, bt.logger, "second-session", restoredFP, "visit-1", &leadID)
	state, _ = bt.cm.GetFingerprintState(beliefTestTenant, restoredFP)
	if got := state.HeldBeliefs[beliefTestSlug]; len(got) != 1 || got[0] != "BELIEVES_NO" {
		t.Fatalf("beliefs in memory after a second session = %v, want them kept", state.HeldBeliefs)
	}
}
