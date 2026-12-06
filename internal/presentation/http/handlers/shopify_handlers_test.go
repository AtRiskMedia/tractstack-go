package handlers

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/gin-gonic/gin"
	_ "github.com/mattn/go-sqlite3"
)

const shopifyTestSecret = "shopify-test-secret"

// shopifyTestSite is a tenant with the shopify_webhooks table, a Shopify signing secret,
// and a logger that writes its files to logDir.
type shopifyTestSite struct {
	tenantCtx *tenant.Context
	router    *gin.Engine
	logDir    string
}

func newShopifyTestSite(t *testing.T) *shopifyTestSite {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	// Matches table_creator.go (the services test TestShopifyTablesCreated pins the columns).
	if _, err := db.Exec(`CREATE TABLE shopify_webhooks (webhook_id TEXT PRIMARY KEY, topic TEXT NOT NULL, event_id TEXT, shop_domain TEXT, triggered_at TEXT, body TEXT NOT NULL, status TEXT NOT NULL, attempts INTEGER NOT NULL DEFAULT 0, next_run_at TIMESTAMP NOT NULL, claimed_at TIMESTAMP, processed_at TIMESTAMP, last_error TEXT, received_at TIMESTAMP NOT NULL, updated_at TIMESTAMP NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	logDir := t.TempDir()
	logger, err := logging.NewChanneledLogger(&logging.LoggerConfig{
		OutputToFile:    true,
		LogDirectory:    logDir,
		DefaultLevel:    slog.LevelDebug,
		ChannelLevels:   make(map[logging.Channel]slog.Level),
		TimestampFormat: time.RFC3339,
	})
	if err != nil {
		t.Fatal(err)
	}
	tenantCtx := &tenant.Context{
		TenantID: "default",
		Config:   &tenant.Config{TenantID: "default", ShopifyAPISecret: shopifyTestSecret},
		Database: &tenant.Database{Conn: db, TenantID: "default"},
		Logger:   logger,
	}
	worker := services.NewShopifyWebhookWorker(nil, nil, nil, nil, nil, logger)
	shopifyService := services.NewShopifyService(logger, nil, nil)
	h := NewShopifyHandlers(shopifyService, nil, nil, worker, logger)
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("tenant", tenantCtx); c.Next() })
	router.POST("/api/v1/hooks/shopify", h.HandleWebhook)
	router.POST("/api/v1/shopify/checkout", h.HandleCreateCheckout)
	return &shopifyTestSite{tenantCtx: tenantCtx, router: router, logDir: logDir}
}

func shopifySign(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// deliver posts a webhook with Shopify's headers; an empty webhookID sends none.
func (s *shopifyTestSite) deliver(topic, webhookID, body, signature string) int {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/hooks/shopify?tenantId=default", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Shopify-Topic", topic)
	req.Header.Set("X-Shopify-Hmac-Sha256", signature)
	req.Header.Set("X-Shopify-Event-Id", "event-1")
	req.Header.Set("X-Shopify-Shop-Domain", "t8k.myshopify.com")
	req.Header.Set("X-Shopify-Triggered-At", "2026-12-05T12:00:00Z")
	if webhookID != "" {
		req.Header.Set("X-Shopify-Webhook-Id", webhookID)
	}
	w := httptest.NewRecorder()
	s.router.ServeHTTP(w, req)
	return w.Code
}

type recordedWebhook struct {
	id, topic, eventID, shopDomain, body, status string
}

func (s *shopifyTestSite) rows(t *testing.T) []recordedWebhook {
	t.Helper()
	rows, err := s.tenantCtx.Database.Conn.Query(`SELECT webhook_id, topic, COALESCE(event_id, ''), COALESCE(shop_domain, ''), body, status FROM shopify_webhooks ORDER BY received_at`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []recordedWebhook
	for rows.Next() {
		var r recordedWebhook
		if err := rows.Scan(&r.id, &r.topic, &r.eventID, &r.shopDomain, &r.body, &r.status); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func (s *shopifyTestSite) logs(t *testing.T) string {
	t.Helper()
	var all strings.Builder
	err := filepath.Walk(s.logDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		all.Write(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return all.String()
}

// A signed delivery is recorded as received, with Shopify's headers, and answered 200.
func TestShopifyWebhookRecordsAndAcks(t *testing.T) {
	s := newShopifyTestSite(t)
	body := `{"id":9900000000001,"total_price":"25.00"}`
	if code := s.deliver("orders/paid", "wh-1", body, shopifySign(shopifyTestSecret, body)); code != http.StatusOK {
		t.Fatalf("status %d, want 200", code)
	}
	rows := s.rows(t)
	if len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	r := rows[0]
	if r.id != "wh-1" || r.topic != "orders/paid" || r.eventID != "event-1" || r.shopDomain != "t8k.myshopify.com" || r.body != body || r.status != "pending" {
		t.Errorf("row = %+v", r)
	}
}

// A wrong or missing signature is refused with 401, and nothing is stored.
func TestShopifyWebhookBadSignatureNoRow(t *testing.T) {
	s := newShopifyTestSite(t)
	body := `{"id":1}`
	for name, signature := range map[string]string{
		"wrong secret": shopifySign("another-secret", body),
		"none":         "",
		"other body":   shopifySign(shopifyTestSecret, `{"id":2}`),
	} {
		if code := s.deliver("orders/paid", "wh-"+name, body, signature); code != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", name, code)
		}
	}
	if rows := s.rows(t); len(rows) != 0 {
		t.Errorf("rows = %+v, want none", rows)
	}
}

// A signed body the worker cannot read is still answered 200 and recorded: the handler
// never parses it (the worker then fails it, TestShopifyWebhookWorkerUnreadableBodyFails).
func TestShopifyWebhookUnparsableSignedBodyAcks(t *testing.T) {
	s := newShopifyTestSite(t)
	for i, body := range []string{"not json", `{"no":"id"}`} {
		topic := []string{"orders/paid", "products/update"}[i]
		if code := s.deliver(topic, "wh-"+topic, body, shopifySign(shopifyTestSecret, body)); code != http.StatusOK {
			t.Errorf("%s: status %d, want 200", topic, code)
		}
	}
	if rows := s.rows(t); len(rows) != 2 {
		t.Errorf("rows = %+v, want 2", rows)
	}
}

// A redelivery under the same webhook id is answered 200 and not stored again.
func TestShopifyWebhookDuplicateIDIgnored(t *testing.T) {
	s := newShopifyTestSite(t)
	body := `{"id":1}`
	signature := shopifySign(shopifyTestSecret, body)
	for range 2 {
		if code := s.deliver("orders/paid", "wh-1", body, signature); code != http.StatusOK {
			t.Fatalf("status %d, want 200", code)
		}
	}
	if rows := s.rows(t); len(rows) != 1 {
		t.Errorf("rows = %+v, want 1", rows)
	}
}

// Without X-Shopify-Webhook-Id the key is sha256: and the hex SHA-256 of topic and body,
// so the same delivery is still stored once.
func TestShopifyWebhookMissingIDUsesBodyHash(t *testing.T) {
	s := newShopifyTestSite(t)
	body := `{"id":1}`
	signature := shopifySign(shopifyTestSecret, body)
	for range 2 {
		if code := s.deliver("orders/paid", "", body, signature); code != http.StatusOK {
			t.Fatalf("status %d, want 200", code)
		}
	}
	rows := s.rows(t)
	if len(rows) != 1 || rows[0].id != webhookBodyKey("orders/paid", []byte(body)) || !strings.HasPrefix(rows[0].id, "sha256:") || len(rows[0].id) != len("sha256:")+64 {
		t.Errorf("rows = %+v", rows)
	}
	// The same body under another topic is another delivery.
	if code := s.deliver("orders/cancelled", "", body, signature); code != http.StatusOK {
		t.Fatal(code)
	}
	if rows := s.rows(t); len(rows) != 2 {
		t.Errorf("rows = %+v, want 2", rows)
	}
}

// A failed cartCreate answers 502 with a generic message, its detail only in the log;
// a created checkout's URL (it carries the cart key) is never logged.
func TestCreateCheckoutGenericError(t *testing.T) {
	s := newShopifyTestSite(t)
	fail := true
	shopify := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("storefront detail: merchandise gid://shopify/ProductVariant/1 does not exist"))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"cartCreate":{"cart":{"id":"gid://shopify/Cart/c1","checkoutUrl":"https://shop.example/cart/c/secret-cart-key"},"userErrors":[]}}}`))
	}))
	t.Cleanup(shopify.Close)
	s.tenantCtx.Config.ShopifyStorefrontToken = "token"
	s.tenantCtx.Config.ShopifyStoreDomain = shopify.URL
	s.tenantCtx.Config.ShopifyAPIVersion = "2026-10"

	checkout := func() (int, string) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/shopify/checkout", strings.NewReader(`{"lines":[{"merchandiseId":"gid://shopify/ProductVariant/1","quantity":1}]}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.router.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}

	code, body := checkout()
	if code != http.StatusBadGateway || strings.TrimSpace(body) != `{"error":"checkout unavailable"}` {
		t.Errorf("failure = %d %s, want 502 and the generic message", code, body)
	}
	fail = false
	code, body = checkout()
	if code != http.StatusOK || !strings.Contains(body, "secret-cart-key") {
		t.Errorf("success = %d %s", code, body)
	}
	logs := s.logs(t)
	if !strings.Contains(logs, "storefront detail") {
		t.Errorf("the failure detail is not logged: %s", logs)
	}
	if strings.Contains(logs, "secret-cart-key") {
		t.Errorf("the checkout URL is logged: %s", logs)
	}
}

// Admin list pages are capped at 200 rows and never negative.
func TestListLimitsCapped(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for query, want := range map[string][2]int{
		"":                        {50, 0},
		"limit=10&offset=20":      {10, 20},
		"limit=1000":              {200, 0},
		"limit=-1&offset=-5":      {0, 0},
		"limit=abc&offset=xyz":    {50, 0},
		"limit=200&offset=100000": {200, 100000},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "/list?"+query, nil)
		limit, offset := listPage(c)
		if limit != want[0] || offset != want[1] {
			t.Errorf("%q: limit %d offset %d, want %v", query, limit, offset, want)
		}
	}
}
