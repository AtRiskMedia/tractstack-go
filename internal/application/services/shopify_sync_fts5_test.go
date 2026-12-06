//go:build fts5

package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/shopifywebhook"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/media"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// syncTestToken is the Storefront token of the test tenant; no error may carry it.
const syncTestToken = "shpat-sync-test-token"

// stubStorefront answers the Storefront API as documented: nodes returns one entry per
// id, in order, null for an id the storefront cannot access; products(first: 1) returns
// the channel's first product edge. Each answer can be replaced by a raw status and body.
type stubStorefront struct {
	t      *testing.T
	server *httptest.Server

	mu           sync.Mutex
	products     map[string]map[string]any // gid → node; a gid not here is null
	canaryEdges  int
	nodesStatus  int // non-zero: answer nodes with this status and nodesBody
	nodesBody    string
	canaryStatus int
	canaryBody   string
	nodesExtra   int // add (or with a negative value drop) entries
	requested    [][]string
	canaryCalls  int
}

func newStubStorefront(t *testing.T) *stubStorefront {
	st := &stubStorefront{t: t, products: map[string]map[string]any{}, canaryEdges: 1}
	st.server = httptest.NewServer(http.HandlerFunc(st.serve))
	t.Cleanup(st.server.Close)
	return st
}

func (st *stubStorefront) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Shopify-Storefront-Private-Token") != syncTestToken {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var req struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")

	switch {
	case strings.Contains(req.Query, "nodes("):
		var ids []string
		for _, id := range req.Variables["ids"].([]any) {
			ids = append(ids, id.(string))
		}
		st.requested = append(st.requested, ids)
		if st.nodesStatus != 0 {
			w.WriteHeader(st.nodesStatus)
			_, _ = w.Write([]byte(st.nodesBody))
			return
		}
		nodes := make([]any, 0, len(ids))
		for _, id := range ids {
			if node, ok := st.products[id]; ok {
				nodes = append(nodes, node)
			} else {
				nodes = append(nodes, nil)
			}
		}
		switch {
		case st.nodesExtra > 0:
			for range st.nodesExtra {
				nodes = append(nodes, nil)
			}
		case st.nodesExtra < 0:
			nodes = nodes[:len(nodes)+st.nodesExtra]
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"nodes": nodes}})

	case strings.Contains(req.Query, "products(first: 1)"):
		st.canaryCalls++
		if st.canaryStatus != 0 {
			w.WriteHeader(st.canaryStatus)
			_, _ = w.Write([]byte(st.canaryBody))
			return
		}
		edges := []any{}
		for i := range st.canaryEdges {
			edges = append(edges, map[string]any{"node": map[string]any{"id": fmt.Sprintf("gid://shopify/Product/9%d", i)}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"products": map[string]any{"edges": edges}}})

	default:
		st.t.Errorf("unexpected query: %s", req.Query)
		w.WriteHeader(http.StatusBadRequest)
	}
}

// productNode is a Storefront Product node as the nodes query selects it: a main image
// and variants without their own image (image null).
func productNode(id, handle, title string, variants int) map[string]any {
	variantEdges := []any{}
	for i := range variants {
		variantEdges = append(variantEdges, map[string]any{"node": map[string]any{
			"id":               fmt.Sprintf("gid://shopify/ProductVariant/%s%d", strings.TrimPrefix(id, "gid://shopify/Product/"), i),
			"title":            fmt.Sprintf("Option %d", i),
			"price":            map[string]any{"amount": "10.0", "currencyCode": "CAD"},
			"image":            nil,
			"compareAtPrice":   nil,
			"sku":              "",
			"availableForSale": true,
			"requiresShipping": false,
			"selectedOptions":  []any{map[string]any{"name": "Title", "value": fmt.Sprintf("Option %d", i)}},
		}})
	}
	return map[string]any{
		"id":          id,
		"title":       title,
		"handle":      handle,
		"description": "From Shopify",
		"vendor":      "Shop",
		"tags":        []any{},
		"options":     []any{map[string]any{"name": "Title", "values": []any{"Default Title"}}},
		"images": map[string]any{"edges": []any{map[string]any{"node": map[string]any{
			"url": "https://cdn.shopify.com/s/files/1/" + handle + ".png", "altText": nil,
		}}}},
		"variants": map[string]any{"edges": variantEdges},
	}
}

// syncTestSite is a tenant with the full schema, Store on and its Storefront at the
// stub, with ResourceService writing real image file rows and image downloads stubbed.
type syncTestSite struct {
	tenantCtx *tenant.Context
	shopify   *ShopifyService
	resources *ResourceService
	store     *stubStorefront
	fetches   *atomic.Int32
	webhooks  *ShopifyWebhookWorker
	worker    *ShopifyReconciliationWorker
}

func newSyncTestSite(t *testing.T) *syncTestSite {
	t.Helper()
	o := newOutboxTestSite(t)
	logger := workerTestLogger(t)
	contentMap := NewContentMapService(logger)
	resources := NewResourceService(logger, contentMap, NewImageFileService(logger, contentMap))
	shopify := NewShopifyService(logger, o.site.manager, resources)
	store := newStubStorefront(t)
	o.tenantCtx.Config.ShopifyStoreDomain = store.server.URL
	o.tenantCtx.Config.ShopifyStorefrontToken = syncTestToken

	// Downloads write the files ProcessURL would, under the tenant's media, and count.
	fetches := &atomic.Int32{}
	previous := shopifyImageFetch
	shopifyImageFetch = func(_ *media.ImageProcessor, _ string, fileID string, _ []string) (string, *string, error) {
		fetches.Add(1)
		dir := filepath.Join(tenant.MediaPath(workerTestTenant), "images", "resources")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", nil, err
		}
		for _, size := range []string{"1920", "600"} {
			if err := os.WriteFile(filepath.Join(dir, fileID+"_"+size+"px.webp"), []byte("webp"), 0o644); err != nil {
				return "", nil, err
			}
		}
		src := "/media/images/resources/" + fileID + "_1920px.webp"
		srcSet := src + " 1920w, /media/images/resources/" + fileID + "_600px.webp 600w"
		return src, &srcSet, nil
	}
	t.Cleanup(func() { shopifyImageFetch = previous })

	emailWorker := NewEmailWorker(nil, nil, nil, logger)
	bookings := NewBookingService(logger, resources, emailWorker, NewGoogleCalendarService(logger, nil, nil))
	webhooks := NewShopifyWebhookWorker(o.site.manager, NewSaleService(resources, bookings, emailWorker, logger), shopify, resources, emailWorker, logger)
	return &syncTestSite{
		tenantCtx: o.tenantCtx, shopify: shopify, resources: resources, store: store, fetches: fetches,
		webhooks: webhooks, worker: NewShopifyReconciliationWorker(shopify, o.site.manager, logger),
	}
}

func (s *syncTestSite) insert(t *testing.T, id, slug, category, title, oneliner, action string, payload map[string]any) {
	t.Helper()
	optionsJSON, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.tenantCtx.Database.Conn.Exec(
		`INSERT INTO resources (id, title, slug, category_slug, oneliner, action_lisp, options_payload) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, title, slug, category, oneliner, action, string(optionsJSON)); err != nil {
		t.Fatal(err)
	}
}

// product inserts a tracked product row with a gid and an image file id.
func (s *syncTestSite) product(t *testing.T, n int, extra map[string]any) string {
	t.Helper()
	gid := fmt.Sprintf("gid://shopify/Product/%d", n)
	payload := map[string]any{"gid": gid, "shopifyData": "{}", "image": fmt.Sprintf("file-%d", n), "group": "local"}
	for k, v := range extra {
		payload[k] = v
	}
	s.insert(t, fmt.Sprintf("prod-%d", n), fmt.Sprintf("product-%d", n), "product", "Product", "", "", payload)
	return gid
}

func (s *syncTestSite) payload(t *testing.T, id string) map[string]any {
	t.Helper()
	return loadBunnyTestPayload(t, s.tenantCtx, id)
}

func (s *syncTestSite) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := s.tenantCtx.Database.Conn.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (s *syncTestSite) lastSuccess(t *testing.T) bool {
	t.Helper()
	_, found, err := readShopifyLastSuccess(s.tenantCtx.Database.Conn)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// A product Shopify returns null for is marked unavailable and keeps its row, data,
// image and local fields; its service keeps the gid. The returned product is available.
func TestReconcileMarksNullProductUnavailable(t *testing.T) {
	s := newSyncTestSite(t)
	gid1 := s.product(t, 1, nil)
	gid2 := s.product(t, 2, map[string]any{"serviceBound": "svc"})
	s.insert(t, "svc", "svc", "service", "Session", "", "", map[string]any{"gid": gid2, "bookingLengthMinutes": 30})
	s.store.products[gid1] = productNode(gid1, "one", "One", 0)

	s.worker.reconcileContext(context.Background(), s.tenantCtx)

	p2 := s.payload(t, "prod-2")
	if p2["shopifyStatus"] != "unavailable" {
		t.Errorf("null product status = %v, want unavailable", p2["shopifyStatus"])
	}
	for _, key := range []string{"gid", "shopifyData", "image", "group", "serviceBound"} {
		if _, ok := p2[key]; !ok {
			t.Errorf("null product lost %s: %v", key, p2)
		}
	}
	if svc := s.payload(t, "svc"); svc["gid"] != gid2 {
		t.Errorf("service gid = %v, want kept", svc["gid"])
	}
	if p1 := s.payload(t, "prod-1"); p1["shopifyStatus"] != "available" || p1["group"] != "local" {
		t.Errorf("returned product = %v, want available with its group", p1)
	}
	if n := s.count(t, `SELECT COUNT(*) FROM resources`); n != 3 {
		t.Errorf("resources = %d, want 3 (nothing deleted)", n)
	}
	if !s.lastSuccess(t) {
		t.Error("a successful pass was not recorded")
	}
}

// Products Shopify deleted are not queried again and stay deleted.
func TestReconcileSkipsDeletedProducts(t *testing.T) {
	s := newSyncTestSite(t)
	gid1 := s.product(t, 1, nil)
	gid3 := s.product(t, 3, map[string]any{"shopifyStatus": "deleted"})
	s.store.products[gid1] = productNode(gid1, "one", "One", 0)

	if _, _, _, err := s.shopify.ReconcileAll(context.Background(), s.tenantCtx); err != nil {
		t.Fatal(err)
	}
	for _, ids := range s.store.requested {
		for _, id := range ids {
			if id == gid3 {
				t.Errorf("deleted product %s was queried", gid3)
			}
		}
	}
	if p3 := s.payload(t, "prod-3"); p3["shopifyStatus"] != "deleted" {
		t.Errorf("deleted product status = %v", p3["shopifyStatus"])
	}
}

// Every tracked product null and a channel with no products: nothing is marked, the
// pass fails as held, and no success is recorded.
func TestReconcileHoldsWhenChannelEmpty(t *testing.T) {
	s := newSyncTestSite(t)
	s.product(t, 1, nil)
	s.product(t, 2, nil)
	s.store.canaryEdges = 0

	_, _, marked, err := s.shopify.ReconcileAll(context.Background(), s.tenantCtx)
	if !errors.Is(err, ErrShopifySyncHeld) || marked != 0 {
		t.Fatalf("err = %v, marked = %d; want held and 0", err, marked)
	}
	for _, id := range []string{"prod-1", "prod-2"} {
		if status, found := s.payload(t, id)["shopifyStatus"]; found {
			t.Errorf("%s marked %v during a held pass", id, status)
		}
	}
	s.worker.reconcileContext(context.Background(), s.tenantCtx)
	if s.lastSuccess(t) {
		t.Error("a held pass was recorded as a success")
	}
}

// A channel check that fails (HTTP or GraphQL) fails the pass; it never counts as empty
// or as fine, so nothing is marked.
func TestReconcileCanaryErrorFailsPass(t *testing.T) {
	for name, answer := range map[string]struct {
		status int
		body   string
	}{
		"http 500":       {http.StatusInternalServerError, "oops"},
		"graphql errors": {http.StatusOK, `{"errors":[{"message":"Throttled","extensions":{"code":"THROTTLED"}}]}`},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSyncTestSite(t)
			s.product(t, 1, nil)
			s.store.canaryStatus, s.store.canaryBody = answer.status, answer.body

			_, _, marked, err := s.shopify.ReconcileAll(context.Background(), s.tenantCtx)
			if err == nil || errors.Is(err, ErrShopifySyncHeld) || marked != 0 {
				t.Fatalf("err = %v, marked = %d; want a failure that is not a hold, 0 marked", err, marked)
			}
			if _, found := s.payload(t, "prod-1")["shopifyStatus"]; found {
				t.Error("marked after a failed channel check")
			}
		})
	}
}

// More than half of the tracked products missing (and more than 2) holds the marks even
// though the channel has products; the products Shopify returned are still updated.
func TestReconcileHoldsMassNull(t *testing.T) {
	s := newSyncTestSite(t)
	for n := 1; n <= 5; n++ {
		gid := s.product(t, n, nil)
		if n <= 2 {
			s.store.products[gid] = productNode(gid, fmt.Sprintf("p%d", n), "P", 0)
		}
	}

	_, reconciled, marked, err := s.shopify.ReconcileAll(context.Background(), s.tenantCtx)
	if !errors.Is(err, ErrShopifySyncHeld) || marked != 0 || reconciled != 2 {
		t.Fatalf("err = %v, reconciled = %d, marked = %d; want held, 2, 0", err, reconciled, marked)
	}
	if !strings.Contains(err.Error(), "3 of 5") {
		t.Errorf("error %q does not give the counts", err)
	}
	for n := 3; n <= 5; n++ {
		if _, found := s.payload(t, fmt.Sprintf("prod-%d", n))["shopifyStatus"]; found {
			t.Errorf("prod-%d marked during a held pass", n)
		}
	}
	if s.payload(t, "prod-1")["shopifyStatus"] != "available" {
		t.Error("a returned product was not updated during the held pass")
	}
}

// A store with one tracked product that Shopify no longer returns, on a channel that has
// products, gets it marked.
func TestReconcileSmallStoreMarksSingleNull(t *testing.T) {
	s := newSyncTestSite(t)
	s.product(t, 1, nil)

	_, _, marked, err := s.shopify.ReconcileAll(context.Background(), s.tenantCtx)
	if err != nil || marked != 1 {
		t.Fatalf("err = %v, marked = %d; want nil and 1", err, marked)
	}
	if s.payload(t, "prod-1")["shopifyStatus"] != "unavailable" {
		t.Error("single missing product not marked")
	}
}

// An HTTP error or an HTML page fails the pass with the status and at most 512 bytes of
// the body, never the token; nothing is marked and no success is recorded.
func TestReconcileHTTPErrorFailsPass(t *testing.T) {
	for name, answer := range map[string]struct {
		status int
		body   string
	}{
		"500":      {http.StatusInternalServerError, strings.Repeat("x", 2000)},
		"404 html": {http.StatusNotFound, "<!DOCTYPE html><html><body>Not found</body></html>"},
		"200 html": {http.StatusOK, "<html>login</html>"},
		// A JSON body is no answer when the status is not 200.
		"503 json": {http.StatusServiceUnavailable, `{"data":{"nodes":[null]}}`},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSyncTestSite(t)
			s.product(t, 1, nil)
			s.store.nodesStatus, s.store.nodesBody = answer.status, answer.body

			s.worker.reconcileContext(context.Background(), s.tenantCtx)
			_, _, _, err := s.shopify.ReconcileAll(context.Background(), s.tenantCtx)
			if err == nil {
				t.Fatal("want an error")
			}
			if strings.Contains(err.Error(), syncTestToken) {
				t.Error("the error carries the token")
			}
			if strings.Count(err.Error(), "x") > shopifyErrorBodyLimit {
				t.Errorf("the error carries more than %d bytes of the body", shopifyErrorBodyLimit)
			}
			if _, found := s.payload(t, "prod-1")["shopifyStatus"]; found {
				t.Error("marked after a failed fetch")
			}
			if s.lastSuccess(t) {
				t.Error("a failed pass was recorded as a success")
			}
		})
	}
}

// GraphQL errors, throttling included, fail the pass.
func TestReconcileGraphQLErrorsFailPass(t *testing.T) {
	s := newSyncTestSite(t)
	s.product(t, 1, nil)
	s.store.nodesStatus = http.StatusOK
	s.store.nodesBody = `{"errors":[{"message":"Throttled","extensions":{"code":"THROTTLED"}}]}`

	if _, _, _, err := s.shopify.ReconcileAll(context.Background(), s.tenantCtx); err == nil || !strings.Contains(err.Error(), "THROTTLED") {
		t.Fatalf("err = %v, want the THROTTLED error", err)
	}
	if _, found := s.payload(t, "prod-1")["shopifyStatus"]; found {
		t.Error("marked after GraphQL errors")
	}
}

// An answer with more or fewer nodes than ids fails the pass: no panic, nothing skipped.
func TestReconcileNodesLengthMismatchFails(t *testing.T) {
	for _, extra := range []int{1, -1} {
		s := newSyncTestSite(t)
		gid := s.product(t, 1, nil)
		s.product(t, 2, nil)
		s.store.products[gid] = productNode(gid, "one", "One", 0)
		s.store.nodesExtra = extra

		if _, _, _, err := s.shopify.ReconcileAll(context.Background(), s.tenantCtx); err == nil {
			t.Errorf("extra %d: want an error", extra)
		}
		if _, found := s.payload(t, "prod-1")["shopifyStatus"]; found {
			t.Errorf("extra %d: written after a malformed answer", extra)
		}
	}
}

// A product marked unavailable whose Shopify data has not changed is restored: the
// upsert writes and the status is available again. A null answer marks it, unless the
// channel carries no products.
func TestSyncProductByGIDRestoresAvailable(t *testing.T) {
	s := newSyncTestSite(t)
	gid := s.product(t, 1, nil)
	s.store.products[gid] = productNode(gid, "one", "One", 0)
	ctx := context.Background()

	if _, err := s.shopify.SyncProductByGID(ctx, s.tenantCtx, gid); err != nil {
		t.Fatal(err)
	}
	if err := s.tenantCtx.ResourceRepo().MergeOptionsPayloadFields(s.tenantCtx.TenantID, "prod-1", map[string]any{"shopifyStatus": "unavailable"}); err != nil {
		t.Fatal(err)
	}
	op, err := s.shopify.SyncProductByGID(ctx, s.tenantCtx, gid)
	if err != nil || op != "updated" {
		t.Fatalf("restore: op = %q, err = %v; want updated", op, err)
	}
	if s.payload(t, "prod-1")["shopifyStatus"] != "available" {
		t.Error("not restored to available")
	}

	delete(s.store.products, gid)
	s.store.canaryEdges = 0
	if _, err := s.shopify.SyncProductByGID(ctx, s.tenantCtx, gid); !errors.Is(err, ErrShopifySyncHeld) {
		t.Errorf("empty channel: err = %v, want held", err)
	}
	if s.payload(t, "prod-1")["shopifyStatus"] != "available" {
		t.Error("marked although the channel is empty")
	}
	s.store.canaryEdges = 1
	if op, err := s.shopify.SyncProductByGID(ctx, s.tenantCtx, gid); err != nil || op != "marked" {
		t.Errorf("null: op = %q, err = %v; want marked", op, err)
	}
	if s.payload(t, "prod-1")["shopifyStatus"] != "unavailable" {
		t.Error("null product not marked unavailable")
	}
}

// products/delete marks the product deleted and keeps the row and its service's gid.
func TestProductsDeleteMarksDeleted(t *testing.T) {
	s := newSyncTestSite(t)
	gid := s.product(t, 7, nil)
	s.insert(t, "svc", "svc", "service", "Session", "", "", map[string]any{"gid": gid})

	delivery := &shopifywebhook.Delivery{WebhookID: "d1", Topic: "products/delete", Body: `{"id": 7}`}
	if err := s.webhooks.dispatch(context.Background(), s.tenantCtx, delivery); err != nil {
		t.Fatal(err)
	}
	if p := s.payload(t, "prod-7"); p["shopifyStatus"] != "deleted" || p["image"] != "file-7" {
		t.Errorf("product = %v, want deleted with its image", p)
	}
	if svc := s.payload(t, "svc"); svc["gid"] != gid {
		t.Errorf("service gid = %v, want kept", svc["gid"])
	}
	if n := s.count(t, `SELECT COUNT(*) FROM resources`); n != 2 {
		t.Errorf("resources = %d, want 2", n)
	}
}

// On update the slug, the action and the oneliner are StoryKeep's; the title is Shopify's.
func TestUpsertKeepsSlugAndActionLisp(t *testing.T) {
	s := newSyncTestSite(t)
	gid := "gid://shopify/Product/1"
	s.insert(t, "prod-1", "my-own-slug", "product", "Old title", "My own line", "(goto (storyFragment x))",
		map[string]any{"gid": gid, "shopifyData": "{}"})
	s.store.products[gid] = productNode(gid, "renamed-handle", "New title", 0)

	if op, err := s.shopify.SyncProductByGID(context.Background(), s.tenantCtx, gid); err != nil || op != "updated" {
		t.Fatalf("op = %q, err = %v", op, err)
	}
	var title, slug, oneliner, action string
	if err := s.tenantCtx.Database.Conn.QueryRow(`SELECT title, slug, oneliner, action_lisp FROM resources WHERE id = 'prod-1'`).Scan(&title, &slug, &oneliner, &action); err != nil {
		t.Fatal(err)
	}
	if slug != "my-own-slug" || action != "(goto (storyFragment x))" || oneliner != "My own line" || title != "New title" {
		t.Errorf("title %q slug %q oneliner %q action %q", title, slug, oneliner, action)
	}
}

// A new product whose slug is taken gets the first free suffix.
func TestUpsertCreateSlugCollisionSuffix(t *testing.T) {
	s := newSyncTestSite(t)
	s.insert(t, "other", "product-mug", "service", "Other", "", "", map[string]any{})
	s.insert(t, "other2", "product-mug-2", "service", "Other", "", "", map[string]any{})
	gid := "gid://shopify/Product/5"
	s.store.products[gid] = productNode(gid, "mug", "Mug", 0)
	s.insert(t, "svc", "svc", "service", "Session", "", "", map[string]any{"gid": gid})

	if op, err := s.shopify.SyncProductByGID(context.Background(), s.tenantCtx, gid); err != nil || op != "created" {
		t.Fatalf("op = %q, err = %v; want created", op, err)
	}
	if n := s.count(t, `SELECT COUNT(*) FROM resources WHERE slug = 'product-mug-3' AND category_slug = 'product'`); n != 1 {
		t.Error("new product not created as product-mug-3")
	}
}

// Three variants without an image share the main image: one download, one file, and a
// sync with nothing new downloads nothing.
func TestUpsertDownloadsSharedImageOnce(t *testing.T) {
	s := newSyncTestSite(t)
	gid := "gid://shopify/Product/8"
	s.store.products[gid] = productNode(gid, "poster", "Poster", 3)
	s.insert(t, "svc", "svc", "service", "Session", "", "", map[string]any{"gid": gid})

	if _, err := s.shopify.SyncProductByGID(context.Background(), s.tenantCtx, gid); err != nil {
		t.Fatal(err)
	}
	if got := s.fetches.Load(); got != 1 {
		t.Errorf("downloads = %d, want 1", got)
	}
	if n := s.count(t, `SELECT COUNT(*) FROM files`); n != 1 {
		t.Errorf("file rows = %d, want 1", n)
	}
	var productID string
	if err := s.tenantCtx.Database.Conn.QueryRow(`SELECT id FROM resources WHERE category_slug = 'product'`).Scan(&productID); err != nil {
		t.Fatal(err)
	}
	payload := s.payload(t, productID)
	var variants map[string]struct {
		FileID string `json:"fileId"`
	}
	if err := json.Unmarshal([]byte(payload["shopifyImage"].(string)), &variants); err != nil || len(variants) != 3 {
		t.Fatalf("variant map %v: %v", payload["shopifyImage"], err)
	}
	for vid, v := range variants {
		if v.FileID != payload["image"] {
			t.Errorf("variant %s file %q, want the main image's %v", vid, v.FileID, payload["image"])
		}
	}

	if op, err := s.shopify.SyncProductByGID(context.Background(), s.tenantCtx, gid); err != nil || op != "none" {
		t.Errorf("second sync: op = %q, err = %v; want none", op, err)
	}
	if got := s.fetches.Load(); got != 1 {
		t.Errorf("downloads after an unchanged sync = %d, want 1", got)
	}
}

// When the product cannot be stored, the image files this sync created are removed:
// their rows and their files on disk. When an image row cannot be written, the files
// the download wrote are removed.
func TestUpsertCleansFilesOnStoreFailure(t *testing.T) {
	imagesDir := func() []string {
		entries, _ := os.ReadDir(filepath.Join(tenant.MediaPath(workerTestTenant), "images", "resources"))
		names := []string{}
		for _, e := range entries {
			names = append(names, e.Name())
		}
		return names
	}
	for name, trigger := range map[string]string{
		"store fails":  `CREATE TRIGGER fail_store BEFORE INSERT ON resources WHEN NEW.category_slug = 'product' BEGIN SELECT RAISE(ABORT, 'store refused'); END`,
		"create fails": `CREATE TRIGGER fail_file BEFORE INSERT ON files BEGIN SELECT RAISE(ABORT, 'file refused'); END`,
	} {
		t.Run(name, func(t *testing.T) {
			s := newSyncTestSite(t)
			gid := "gid://shopify/Product/9"
			s.store.products[gid] = productNode(gid, "cup", "Cup", 2)
			s.insert(t, "svc", "svc", "service", "Session", "", "", map[string]any{"gid": gid})
			if _, err := s.tenantCtx.Database.Conn.Exec(trigger); err != nil {
				t.Fatal(err)
			}

			_, err := s.shopify.SyncProductByGID(context.Background(), s.tenantCtx, gid)
			if name == "store fails" && err == nil {
				t.Fatal("want the store error")
			}
			if s.fetches.Load() != 1 {
				t.Errorf("downloads = %d, want 1", s.fetches.Load())
			}
			if n := s.count(t, `SELECT COUNT(*) FROM files`); n != 0 {
				t.Errorf("file rows left = %d", n)
			}
			if left := imagesDir(); len(left) != 0 {
				t.Errorf("files left on disk: %v", left)
			}
		})
	}
}
