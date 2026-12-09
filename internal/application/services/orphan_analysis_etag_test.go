package services

import (
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
)

// A browser revalidates with the ETag of the answer it holds. The "loading" answer and
// the finished analysis must have different ETags, or the browser keeps "loading".
func TestOrphanAnalysisETagFollowsPayload(t *testing.T) {
	s := NewOrphanAnalysisService(nil)
	loading := &types.OrphanAnalysisPayload{Panes: map[string][]string{}, Status: "loading"}
	complete := &types.OrphanAnalysisPayload{Panes: map[string][]string{}, Status: "complete"}
	changed := &types.OrphanAnalysisPayload{Panes: map[string][]string{"p1": {}}, Status: "complete"}

	if s.payloadETag("default", loading) == s.payloadETag("default", complete) {
		t.Fatal("loading and complete answers share an ETag")
	}
	if s.payloadETag("default", complete) == s.payloadETag("default", changed) {
		t.Fatal("a changed analysis keeps its ETag")
	}
	if s.payloadETag("default", complete) != s.payloadETag("default", &types.OrphanAnalysisPayload{Panes: map[string][]string{}, Status: "complete"}) {
		t.Fatal("the same analysis gets two ETags")
	}
	if s.payloadETag("default", complete) == s.payloadETag("other", complete) {
		t.Fatal("two tenants' analyses share an ETag")
	}
}
