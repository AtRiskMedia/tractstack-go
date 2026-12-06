package handlers

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/gin-gonic/gin"
)

// checkoutHoldSite is a Shopify test site with bookings, a stand-in Storefront that
// records each cart's attributes, and the checkout and release routes.
type checkoutHoldSite struct {
	*shopifyTestSite
	mu         sync.Mutex
	attributes [][]map[string]string
}

const checkoutHoldSecret = "checkout-hold-secret"

func newCheckoutHoldSite(t *testing.T) *checkoutHoldSite {
	t.Helper()
	base := newShopifyTestSite(t)
	site := &checkoutHoldSite{shopifyTestSite: base}
	db := base.tenantCtx.Database.Conn
	for _, ddl := range []string{
		`CREATE TABLE resources (id TEXT PRIMARY KEY, title TEXT NOT NULL, slug TEXT NOT NULL UNIQUE, category_slug TEXT, oneliner TEXT NOT NULL, options_payload TEXT NOT NULL, action_lisp TEXT)`,
		`CREATE TABLE bookings (id TEXT PRIMARY KEY, resource_ids TEXT NOT NULL, lead_id TEXT, start_time TIMESTAMP NOT NULL, end_time TIMESTAMP NOT NULL, status TEXT NOT NULL, shopify_order_id TEXT, appointment_mode TEXT NOT NULL DEFAULT 'IN_PERSON', google_event_id TEXT, google_meet_url TEXT, google_sync_status TEXT NOT NULL DEFAULT 'NOT_SYNCED', google_last_error TEXT, confirmation_email_sent INTEGER NOT NULL DEFAULT 0, link_added_email_sent INTEGER NOT NULL DEFAULT 0, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE TABLE booking_holds (booking_id TEXT PRIMARY KEY, secret_hash TEXT NOT NULL, created_at TIMESTAMP NOT NULL)`,
	} {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}
	base.tenantCtx.Config.JWTSecret = "checkout-test-jwt-secret"

	shopify := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Variables struct {
				Input struct {
					Attributes []map[string]string `json:"attributes"`
				} `json:"input"`
			} `json:"variables"`
		}
		_ = json.Unmarshal(body, &req)
		site.mu.Lock()
		site.attributes = append(site.attributes, req.Variables.Input.Attributes)
		site.mu.Unlock()
		_, _ = w.Write([]byte(`{"data":{"cartCreate":{"cart":{"id":"gid://shopify/Cart/c1","checkoutUrl":"https://shop.example/cart/c/key"},"userErrors":[]}}}`))
	}))
	t.Cleanup(shopify.Close)
	base.tenantCtx.Config.ShopifyStorefrontToken = "token"
	base.tenantCtx.Config.ShopifyStoreDomain = shopify.URL
	base.tenantCtx.Config.ShopifyAPIVersion = "2026-10"

	logger := base.tenantCtx.Logger
	bookingService := services.NewBookingService(logger, services.NewResourceService(logger, nil, nil), nil, services.NewGoogleCalendarService(logger, nil, nil))
	h := NewShopifyHandlers(services.NewShopifyService(logger, nil, nil), nil, bookingService, nil, logger)
	bh := NewBookingHandlers(bookingService, logger)
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("tenant", base.tenantCtx); c.Next() })
	router.POST("/api/v1/shopify/checkout", h.HandleCreateCheckout)
	router.DELETE("/api/v1/bookings/hold/:traceId", bh.HandleReleaseHold)
	base.router = router
	return site
}

// hold stores a pending hold made createdAgo ago, with checkoutHoldSecret.
func (s *checkoutHoldSite) hold(t *testing.T, createdAgo time.Duration) string {
	t.Helper()
	id := security.GenerateULID()
	db := s.tenantCtx.Database.Conn
	start := time.Now().UTC().Add(48 * time.Hour)
	created := time.Now().UTC().Add(-createdAgo)
	if _, err := db.Exec(`INSERT INTO bookings (id, resource_ids, lead_id, start_time, end_time, status, created_at) VALUES (?, '[]', 'lead-a', ?, ?, 'PENDING', ?)`,
		id, start, start.Add(30*time.Minute), created); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(checkoutHoldSecret))
	if _, err := db.Exec(`INSERT INTO booking_holds (booking_id, secret_hash, created_at) VALUES (?, ?, ?)`, id, hex.EncodeToString(sum[:]), created); err != nil {
		t.Fatal(err)
	}
	return id
}

func (s *checkoutHoldSite) status(t *testing.T, id string) string {
	t.Helper()
	var status string
	if err := s.tenantCtx.Database.Conn.QueryRow(`SELECT status FROM bookings WHERE id = ?`, id).Scan(&status); err != nil {
		t.Fatal(err)
	}
	return status
}

func (s *checkoutHoldSite) checkout(traceID, holdSecret, bearer string) (int, string) {
	body, _ := json.Marshal(map[string]any{
		"lines": []map[string]any{{"merchandiseId": "gid://shopify/ProductVariant/1", "quantity": 1}},
		"attributes": []map[string]string{
			{"key": "bookingId", "value": "01JFORGED00000000000000000"},
			{"key": "Trace ID", "value": "01JFORGED00000000000000000"},
			{"key": "leadId", "value": "lead-forged"},
			{"key": "Appointment Date", "value": "12/9/2026"},
		},
		"traceId":    traceID,
		"holdSecret": holdSecret,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/shopify/checkout", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	s.router.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func (s *checkoutHoldSite) lastAttributes() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]string{}
	if len(s.attributes) == 0 {
		return nil
	}
	for _, a := range s.attributes[len(s.attributes)-1] {
		out[a["key"]] = a["value"]
	}
	return out
}

// With the hold's secret the cart is created with the server's own bookingId and the
// token's leadId (the buyer's are dropped), and the hold moves to IN_CHECKOUT; a release
// then answers 409 and keeps it.
func TestCheckoutHoldMovesToInCheckout(t *testing.T) {
	s := newCheckoutHoldSite(t)
	id := s.hold(t, time.Minute)
	aesKey, err := security.GenerateSecureKey(64)
	if err != nil {
		t.Fatal(err)
	}
	token, err := security.GenerateProfileToken(profileFor("lead-a"), s.tenantCtx.Config.JWTSecret, aesKey)
	if err != nil {
		t.Fatal(err)
	}

	if code, body := s.checkout(id, checkoutHoldSecret, token); code != http.StatusOK {
		t.Fatalf("checkout: %d %s", code, body)
	}
	attrs := s.lastAttributes()
	if attrs["bookingId"] != id || attrs["leadId"] != "lead-a" || attrs["Appointment Date"] != "12/9/2026" {
		t.Errorf("cart attributes = %v", attrs)
	}
	if _, forged := attrs["Trace ID"]; forged {
		t.Errorf("client Trace ID kept: %v", attrs)
	}
	if got := s.status(t, id); got != "IN_CHECKOUT" {
		t.Errorf("status = %s, want IN_CHECKOUT", got)
	}

	// A second checkout for the same hold (a retried request) is accepted.
	if code, body := s.checkout(id, checkoutHoldSecret, token); code != http.StatusOK {
		t.Errorf("repeat checkout: %d %s", code, body)
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/bookings/hold/"+id, strings.NewReader(`{"holdSecret":"`+checkoutHoldSecret+`"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.router.ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Errorf("release: %d, want 409", w.Code)
	}
	if got := s.status(t, id); got != "IN_CHECKOUT" {
		t.Errorf("after release: status = %s, want IN_CHECKOUT", got)
	}
}

// Without the hold's secret, for an expired hold or a malformed trace id, no cart is made
// and the hold stays as it was; a cart with no hold carries no bookingId; no token, no
// leadId.
func TestCheckoutHoldWithoutSecretRefused(t *testing.T) {
	s := newCheckoutHoldSite(t)
	id := s.hold(t, time.Minute)
	expired := s.hold(t, 2*time.Hour)

	for _, c := range []struct {
		name, traceID, secret string
		want                  int
	}{
		{"no secret", id, "", http.StatusForbidden},
		{"wrong secret", id, "wrong", http.StatusForbidden},
		{"expired", expired, checkoutHoldSecret, http.StatusConflict},
		{"unknown", security.GenerateULID(), checkoutHoldSecret, http.StatusConflict},
		{"malformed", "not-a-ulid", checkoutHoldSecret, http.StatusBadRequest},
	} {
		if code, body := s.checkout(c.traceID, c.secret, ""); code != c.want {
			t.Errorf("%s: %d %s, want %d", c.name, code, body, c.want)
		}
	}
	if attrs := s.lastAttributes(); attrs != nil {
		t.Errorf("a cart was created: %v", attrs)
	}
	if got := s.status(t, id); got != "PENDING" {
		t.Errorf("status = %s, want PENDING", got)
	}

	if code, body := s.checkout("", "", "not-a-token"); code != http.StatusOK {
		t.Fatalf("product-only checkout: %d %s", code, body)
	}
	attrs := s.lastAttributes()
	if _, ok := attrs["bookingId"]; ok {
		t.Errorf("product-only cart has a bookingId: %v", attrs)
	}
	if _, ok := attrs["leadId"]; ok {
		t.Errorf("cart without a valid token has a leadId: %v", attrs)
	}
}
