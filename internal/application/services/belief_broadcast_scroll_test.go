package services

import (
	"sync"
	"testing"

	domainEvents "github.com/AtRiskMedia/tractstack-go/internal/domain/events"
)

// recordingBroadcaster captures BroadcastToSpecificSession calls.
type recordingBroadcaster struct {
	mu    sync.Mutex
	sends []recordedSend
}

type recordedSend struct {
	sessionID       string
	storyfragmentID string
	paneIDs         []string
	scrollTarget    *string
}

func (r *recordingBroadcaster) AddClientWithSession(tenantID, sessionID string) chan string {
	return nil
}
func (r *recordingBroadcaster) RemoveClientWithSession(ch chan string, tenantID, sessionID string) {}
func (r *recordingBroadcaster) GetSessionConnectionCount(tenantID, sessionID string) int {
	return 0
}
func (r *recordingBroadcaster) HasViewingSessions(tenantID, storyfragmentID string) bool {
	return false
}
func (r *recordingBroadcaster) GetActiveSessionCount(tenantID string) int { return 0 }
func (r *recordingBroadcaster) BroadcastToSpecificSession(tenantID, sessionID, storyfragmentID string, paneIDs []string, scrollTarget *string, codeHookVisibility map[string]any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sends = append(r.sends, recordedSend{sessionID, storyfragmentID, paneIDs, scrollTarget})
}

// clickYes caches the session's belief context (as a page render does), takes
// the before-snapshot, and applies a BELIEVES_YES click.
func clickYes(t *testing.T, bt *beliefTest) map[string]map[string]bool {
	t.Helper()
	if _, err := bt.sessions.CreateSessionBeliefContext(bt.tenantCtx, beliefTestSession, beliefTestStory); err != nil {
		t.Fatal(err)
	}
	ev := beliefEvent(beliefTestSlug, "BELIEVES_YES", beliefTestSlug)
	snapshot := bt.events.captureVisibilitySnapshot(bt.tenantCtx, beliefTestSession, []domainEvents.Event{ev})
	if snapshot[beliefTestStory][beliefTestGated] {
		t.Fatal("gated pane visible before the click")
	}
	changed, err := bt.events.processBelief(bt.tenantCtx, beliefTestSession, ev)
	if err != nil || !changed {
		t.Fatalf("processBelief = %v, %v; want true, nil", changed, err)
	}
	return snapshot
}

func TestComputeScrollTargetSeesNewBelief(t *testing.T) {
	bt := setupBeliefTest(t)
	snapshot := clickYes(t, bt)

	target := bt.broadcast.computeScrollTarget(beliefTestTenant, beliefTestSession, beliefTestStory, snapshot[beliefTestStory], []string{beliefTestGated})
	if target == nil || *target != beliefTestGated {
		t.Fatalf("scroll target = %v, want %s", target, beliefTestGated)
	}
}

// BroadcastBeliefChange invalidates the contexts before it sends, but the
// clicking session's scroll target must still reach its SSE (decision 6).
func TestBroadcastBeliefChangeSendsScrollTarget(t *testing.T) {
	bt := setupBeliefTest(t)
	snapshot := clickYes(t, bt)

	rec := &recordingBroadcaster{}
	bt.broadcast.BroadcastBeliefChange(beliefTestTenant, beliefTestSession, beliefTestStory, []string{beliefTestSlug}, snapshot, beliefTestGated, "", rec)

	if len(rec.sends) != 1 {
		t.Fatalf("got %d sends, want 1", len(rec.sends))
	}
	if st := rec.sends[0].scrollTarget; st == nil || *st != beliefTestGated {
		t.Errorf("scroll target = %v, want %s", st, beliefTestGated)
	}
	if _, exists := bt.cm.GetSessionBeliefContext(beliefTestTenant, beliefTestSession, beliefTestStory); exists {
		t.Error("session belief context not invalidated")
	}
}

func TestGetSessionBeliefContextReturnsLiveBeliefs(t *testing.T) {
	bt := setupBeliefTest(t)
	// Context cached before the click, as a page render leaves it.
	clickYes(t, bt)

	ctx, err := bt.sessions.GetSessionBeliefContext(bt.tenantCtx, beliefTestSession, beliefTestStory)
	if err != nil || ctx == nil {
		t.Fatalf("GetSessionBeliefContext = %v, %v", ctx, err)
	}
	if got := ctx.UserBeliefs[beliefTestSlug]; len(got) != 1 || got[0] != "BELIEVES_YES" {
		t.Errorf("context beliefs likes = %v, want [BELIEVES_YES]", got)
	}
}
