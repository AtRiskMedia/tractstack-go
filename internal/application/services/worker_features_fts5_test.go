//go:build fts5

package services

import (
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
)

// The booking worker queries its repository directly, not through a service, so its
// case runs on a real schema: an expired pending booking is deleted with the feature on
// and kept with the switch off or a module disconnected. CreateSchema needs FTS5.
func TestBookingCleanupSkipsATenantWhoseFeatureIsOff(t *testing.T) {
	logger := testsupport.QuietLogger(t)
	site := newWorkerTestSite(t, nil)
	worker := NewBookingReconciliationWorker(site.manager, NewBookingService(logger, nil, nil, nil), logger)

	tenantCtx, err := site.manager.NewContextFromID(workerTestTenant)
	if err != nil {
		t.Fatal(err)
	}
	conn := tenantCtx.Database.Conn
	if err := database.NewTableCreator().CreateSchema(t.Context(), conn); err != nil {
		t.Fatal(err)
	}

	seed := func() {
		t.Helper()
		created := time.Now().UTC().Add(-24 * time.Hour)
		if _, err := conn.Exec(`INSERT OR REPLACE INTO bookings (id, resource_ids, start_time, end_time, status, created_at) VALUES ('expired', '[]', ?, ?, 'PENDING', ?)`,
			created, created.Add(time.Hour), created); err != nil {
			t.Fatal(err)
		}
	}
	kept := func() bool {
		t.Helper()
		var n int
		if err := conn.QueryRow(`SELECT COUNT(*) FROM bookings WHERE id = 'expired'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n == 1
	}

	cases := []struct {
		name     string
		changes  map[string]any
		wantKept bool
	}{
		{"feature on", nil, false},
		{"switch off", map[string]any{"ENABLE_BOOKINGS": false}, true},
		{"module disconnected", map[string]any{"RESEND_API_KEY": ""}, true},
	}
	for _, tc := range cases {
		site.rewrite(tc.changes)
		seed()
		worker.performCleanup(workerTestTenant)
		if got := kept(); got != tc.wantKept {
			t.Errorf("%s: expired pending booking kept = %v, want %v", tc.name, got, tc.wantKept)
		}
	}
}
