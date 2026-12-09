package stores

import (
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

func TestGetHTMLChunkUsesConfiguredTTL(t *testing.T) {
	previous := config.HTMLChunkTTL
	t.Cleanup(func() { config.HTMLChunkTTL = previous })

	const tenantID = "ttl-tenant"
	variant := types.PaneVariant{BeliefMode: "default"}
	fs := NewFragmentsStore(nil)
	fs.SetHTMLChunk(tenantID, "pane1", variant, "<p>x</p>", nil, 0)
	cache, _ := fs.GetTenantCache(tenantID)
	cache.Chunks[fs.BuildChunkKey("pane1", variant)].LastUpdated = time.Now().UTC().Add(-90 * time.Minute)

	config.HTMLChunkTTL = 2 * time.Hour
	if _, ok := fs.GetHTMLChunk(tenantID, "pane1", variant); !ok {
		t.Fatal("a 90-minute-old chunk must be served with a 2 h TTL")
	}
	if got := len(fs.GetChunksByPaneID(tenantID, "pane1")); got != 1 {
		t.Fatalf("GetChunksByPaneID with a 2 h TTL: got %d chunks, want 1", got)
	}
	if got := fs.GetHTMLChunkSummary(tenantID)["activeChunks"]; got != 1 {
		t.Fatalf("summary with a 2 h TTL: activeChunks %v, want 1", got)
	}
	if purged := fs.PurgeExpiredChunks(tenantID); purged != 0 {
		t.Fatalf("PurgeExpiredChunks with a 2 h TTL purged %d, want 0", purged)
	}

	config.HTMLChunkTTL = time.Hour
	if _, ok := fs.GetHTMLChunk(tenantID, "pane1", variant); ok {
		t.Fatal("a 90-minute-old chunk must not be served with a 1 h TTL")
	}
	if got := len(fs.GetChunksByPaneID(tenantID, "pane1")); got != 0 {
		t.Fatalf("GetChunksByPaneID with a 1 h TTL: got %d chunks, want 0", got)
	}
	if got := fs.GetHTMLChunkSummary(tenantID)["expiredChunks"]; got != 1 {
		t.Fatalf("summary with a 1 h TTL: expiredChunks %v, want 1", got)
	}
	if purged := fs.PurgeExpiredChunks(tenantID); purged != 1 {
		t.Fatalf("PurgeExpiredChunks with a 1 h TTL purged %d, want 1", purged)
	}
}
