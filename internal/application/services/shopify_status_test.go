package services

import (
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
)

// An editor save from a stale copy keeps the sync's shopifyStatus and Shopify's title on
// a product with a gid; every other field is the editor's. Other resources are untouched.
func TestGuardShopifyProductUpdateKeepsStatus(t *testing.T) {
	product := "product"
	existing := &content.ResourceNode{
		Title:        "Shopify title",
		CategorySlug: &product,
		OptionsPayload: map[string]any{
			"gid":           "gid://shopify/Product/1",
			"shopifyStatus": "unavailable",
		},
	}
	incoming := &content.ResourceNode{
		Title:          "Edited title",
		CategorySlug:   &product,
		OptionsPayload: map[string]any{"gid": "gid://shopify/Product/1", "shopifyStatus": "available", "group": "new"},
	}
	if !GuardShopifyProductUpdate(existing, incoming) {
		t.Fatal("guard did not apply to a product with a gid")
	}
	if got := incoming.OptionsPayload["shopifyStatus"]; got != "unavailable" {
		t.Errorf("shopifyStatus = %v, want the stored unavailable", got)
	}
	if incoming.Title != "Shopify title" {
		t.Errorf("title = %q, want Shopify's", incoming.Title)
	}
	if incoming.OptionsPayload["group"] != "new" {
		t.Errorf("group = %v, want the editor's", incoming.OptionsPayload["group"])
	}

	// No stored status: an incoming one is dropped, so a missing key still reads available.
	unmarked := &content.ResourceNode{Title: "T", CategorySlug: &product, OptionsPayload: map[string]any{"gid": "gid://shopify/Product/2"}}
	forged := &content.ResourceNode{Title: "T", OptionsPayload: map[string]any{"shopifyStatus": "deleted"}}
	GuardShopifyProductUpdate(unmarked, forged)
	if _, found := forged.OptionsPayload["shopifyStatus"]; found {
		t.Errorf("an editor-written shopifyStatus survived: %v", forged.OptionsPayload)
	}

	service := "service"
	for name, other := range map[string]*content.ResourceNode{
		"product without gid": {Title: "T", CategorySlug: &product, OptionsPayload: map[string]any{"shopifyStatus": "unavailable"}},
		"service with gid":    {Title: "T", CategorySlug: &service, OptionsPayload: map[string]any{"gid": "gid://shopify/Product/1"}},
	} {
		edit := &content.ResourceNode{Title: "Edited", OptionsPayload: map[string]any{"shopifyStatus": "available"}}
		if GuardShopifyProductUpdate(other, edit) {
			t.Errorf("%s: guard applied", name)
		}
		if edit.Title != "Edited" || edit.OptionsPayload["shopifyStatus"] != "available" {
			t.Errorf("%s: incoming changed: %+v", name, edit)
		}
	}
}

// A hold is refused when a Shopify product behind it is unavailable or deleted: the
// product booked itself, the product with a service's gid, or a product binding the
// service by serviceBound. The check comes before the schedule checks.
func TestHoldSlotRefusesUnavailableProduct(t *testing.T) {
	service, tenantCtx, _, _ := setupHoldTest(t)
	insertBunnyTestResource(t, tenantCtx, "svc-gid", "svc-gid", "service", map[string]any{"gid": "gid://shopify/Product/10", "bookingLengthMinutes": 30})
	insertBunnyTestResource(t, tenantCtx, "prod-10", "prod-10", "product", map[string]any{"gid": "gid://shopify/Product/10", "shopifyStatus": "unavailable"})
	insertBunnyTestResource(t, tenantCtx, "svc-bound", "svc-bound", "service", map[string]any{"bookingLengthMinutes": 30})
	insertBunnyTestResource(t, tenantCtx, "prod-20", "prod-20", "product", map[string]any{"gid": "gid://shopify/Product/20", "serviceBound": "svc-bound", "shopifyStatus": "deleted"})
	insertBunnyTestResource(t, tenantCtx, "prod-30", "prod-30", "product", map[string]any{"gid": "gid://shopify/Product/30", "shopifyStatus": "unavailable"})
	insertBunnyTestResource(t, tenantCtx, "svc-ok", "svc-ok", "service", map[string]any{"gid": "gid://shopify/Product/40", "bookingLengthMinutes": 30})
	insertBunnyTestResource(t, tenantCtx, "prod-40", "prod-40", "product", map[string]any{"gid": "gid://shopify/Product/40"})
	insertBunnyTestResource(t, tenantCtx, "svc-ok2", "svc-ok2", "service", map[string]any{"gid": "gid://shopify/Product/50", "bookingLengthMinutes": 30})
	insertBunnyTestResource(t, tenantCtx, "prod-50", "prod-50", "product", map[string]any{"gid": "gid://shopify/Product/50", "shopifyStatus": "available"})

	day := holdTestDay()
	for name, ids := range map[string][]string{
		"by gid":           {"svc-gid"},
		"by serviceBound":  {"svc-bound"},
		"booked product":   {"svc-30", "prod-30"},
		"one of two items": {"svc-30", "svc-gid"},
	} {
		if err := holdAt(service, tenantCtx, day.Add(10*time.Hour), ids...); !errors.Is(err, ErrServiceUnavailable) {
			t.Errorf("%s: %v, want ErrServiceUnavailable", name, err)
		}
	}
	// 03:00 is outside business hours: the availability answer comes first.
	if err := holdAt(service, tenantCtx, day.Add(3*time.Hour), "svc-gid"); !errors.Is(err, ErrServiceUnavailable) {
		t.Errorf("outside business hours: %v, want ErrServiceUnavailable", err)
	}

	if err := holdAt(service, tenantCtx, day.Add(10*time.Hour), "svc-ok"); err != nil {
		t.Errorf("product without a status: %v", err)
	}
	if err := holdAt(service, tenantCtx, day.Add(12*time.Hour), "svc-ok2"); err != nil {
		t.Errorf("product available: %v", err)
	}
}

// When the last pass succeeded is read from the tenant's database: before the first
// success a pass is due; after one it is due once the interval has passed; interval 0
// makes every tick due. Nothing is held in memory, so a restart changes nothing.
func TestShopifyWorkerIsDueUsesPersistedSuccess(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`CREATE TABLE shopify_sync_state (id INTEGER PRIMARY KEY CHECK (id = 1), last_success_at TEXT)`); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	last, found, err := readShopifyLastSuccess(db)
	if err != nil || found {
		t.Fatalf("empty state: found=%v err=%v", found, err)
	}
	if !shopifyReconcileDue(last, found, now, 48*time.Hour) {
		t.Error("never succeeded: want due")
	}

	if err := recordShopifySuccess(db, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := recordShopifySuccess(db, now.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	last, found, err = readShopifyLastSuccess(db)
	if err != nil || !found || !last.Equal(now.Add(-2*time.Hour)) {
		t.Fatalf("after two records: last=%v found=%v err=%v", last, found, err)
	}
	if shopifyReconcileDue(last, found, now, 48*time.Hour) {
		t.Error("succeeded 2 h ago, interval 48 h: want not due")
	}
	if !shopifyReconcileDue(last, found, now, 0) {
		t.Error("interval 0: want due")
	}
	if !shopifyReconcileDue(last, found, now.Add(47*time.Hour), 48*time.Hour) {
		t.Error("48 h after the success: want due")
	}
}

// One product is synced by one caller at a time: the webhook worker and the reconcile
// worker never run the same tenant and gid at once. Run with -race.
func TestShopifyGIDLockSerialises(t *testing.T) {
	s := &ShopifyService{}
	var mu sync.Mutex
	active, maxActive, done := 0, 0, 0
	var wg sync.WaitGroup
	for range 40 {
		wg.Go(func() {
			unlock := s.lockProduct("tenant", "gid://shopify/Product/1")
			mu.Lock()
			active++
			maxActive = max(maxActive, active)
			mu.Unlock()
			time.Sleep(time.Millisecond)
			mu.Lock()
			active--
			done++
			mu.Unlock()
			unlock()
		})
	}
	wg.Wait()
	if maxActive != 1 || done != 40 {
		t.Errorf("max at once = %d, done = %d; want 1 and 40", maxActive, done)
	}

	// Another gid or tenant is not blocked by a held lock.
	unlock := s.lockProduct("tenant", "gid://shopify/Product/1")
	defer unlock()
	finished := make(chan struct{})
	go func() {
		s.lockProduct("tenant", "gid://shopify/Product/2")()
		s.lockProduct("other", "gid://shopify/Product/1")()
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Error("a different gid or tenant waited on the held lock")
	}
}
