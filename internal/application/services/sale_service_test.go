package services

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/booking"
	saleEntity "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/sale"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// testSalesDDL is the sales table for tests that build their schema by hand (the full
// schema needs FTS5); TestShopifyTablesCreated checks it matches table_creator.go.
const testSaleRefundsDDL = `CREATE TABLE IF NOT EXISTS sale_refunds (refund_id TEXT PRIMARY KEY, shopify_order_id TEXT NOT NULL, amount TEXT NOT NULL, created_at TIMESTAMP NOT NULL)`

const testSalesDDL = `CREATE TABLE IF NOT EXISTS sales (id TEXT PRIMARY KEY, lead_id TEXT, booking_id TEXT, shopify_order_id TEXT NOT NULL UNIQUE, total_amount TEXT NOT NULL, status TEXT NOT NULL, products TEXT NOT NULL, appointment_intent INTEGER NOT NULL DEFAULT 0, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, trace_id TEXT, refunded_amount TEXT NOT NULL DEFAULT '0')`

// saleTest is a booking test tenant with the sales table, an admin email and a sale
// service over the booking service.
type saleTest struct {
	sales     *SaleService
	bookings  *BookingService
	tenantCtx *tenant.Context
	google    *bookingTestGoogle
	mail      *testOutbox
}

func setupSaleTest(t *testing.T) *saleTest {
	t.Helper()
	service, tenantCtx, google, mail := setupBookingServiceTest(t)
	for _, ddl := range []string{testSalesDDL, testSaleRefundsDDL} {
		if _, err := tenantCtx.Database.Conn.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}
	tenantCtx.Config.BrandConfig.AdminEmail = "owner@example.com"
	return &saleTest{
		sales:     NewSaleService(service.resourceService, service, service.emailWorker, tenantCtx.Logger),
		bookings:  service,
		tenantCtx: tenantCtx,
		google:    google,
		mail:      mail,
	}
}

// product stores an imported Shopify product with the given gid and variant ids; a
// variant id ending in "!" is a local pickup variant.
func (s *saleTest) product(t *testing.T, id, gid string, extra map[string]any, variantIDs ...string) {
	t.Helper()
	variants := make([]map[string]any, 0, len(variantIDs))
	for _, v := range variantIDs {
		variant := map[string]any{"id": strings.TrimSuffix(v, "!")}
		if strings.HasSuffix(v, "!") {
			variant["selectedOptions"] = []map[string]any{{"name": "Mode", "value": "Pickup"}}
		}
		variants = append(variants, variant)
	}
	data, err := json.Marshal(map[string]any{"variants": variants})
	if err != nil {
		t.Fatal(err)
	}
	payload := map[string]any{"gid": gid, "shopifyData": string(data)}
	for k, v := range extra {
		payload[k] = v
	}
	insertBunnyTestResource(t, s.tenantCtx, id, id, "product", payload)
}

// service stores a bookable service with the given gid ("" for none).
func (s *saleTest) service(t *testing.T, id, gid string) {
	t.Helper()
	insertBunnyTestResource(t, s.tenantCtx, id, id, "service", map[string]any{"gid": gid, "bookingLengthMinutes": 30})
}

// booking stores a booking of the given resources.
func (s *saleTest) booking(t *testing.T, id string, status booking.BookingStatus, resourceIDs ...string) {
	t.Helper()
	ids, err := json.Marshal(resourceIDs)
	if err != nil {
		t.Fatal(err)
	}
	start := bookingTestSlot()
	insertTestBooking(t, s.tenantCtx, id, string(ids), status, booking.AppointmentModeInPerson, start, start.Add(30*time.Minute))
}

// paidOrder is an orders/paid payload naming traceID (none when empty) with one line
// per variant id, each 25.00 USD.
func paidOrder(orderID int64, traceID string, variantIDs ...int64) ShopifyPaidOrder {
	order := ShopifyPaidOrder{ID: orderID, TotalPrice: "25.00", Currency: "USD"}
	if traceID != "" {
		order.NoteAttributes = []ShopifyNoteAttribute{
			{Name: "bookingId", Value: traceID},
			{Name: "Appointment Date", Value: "12/9/2026"},
		}
	}
	for _, v := range variantIDs {
		line := ShopifyPaidOrderLine{VariantID: v, Quantity: 1, Title: "Line", Price: "25.00"}
		line.PriceSet.ShopMoney.CurrencyCode = "USD"
		order.LineItems = append(order.LineItems, line)
	}
	return order
}

func (s *saleTest) process(t *testing.T, order ShopifyPaidOrder) {
	t.Helper()
	if err := s.sales.ProcessOrdersPaid(s.tenantCtx, order); err != nil {
		t.Fatalf("ProcessOrdersPaid(%d): %v", order.ID, err)
	}
}

func (s *saleTest) bookingStatus(t *testing.T, id string) booking.BookingStatus {
	t.Helper()
	b, err := s.tenantCtx.BookingRepo().FindByID(s.tenantCtx.TenantID, id)
	if err != nil || b == nil {
		t.Fatalf("booking %s: %v", id, err)
	}
	return b.Status
}

func (s *saleTest) sale(t *testing.T, orderID string) *saleEntity.Sale {
	t.Helper()
	sale, err := s.tenantCtx.SaleRepo().FindByShopifyOrderID(s.tenantCtx.TenantID, orderID)
	if err != nil {
		t.Fatal(err)
	}
	return sale
}

func (s *saleTest) saleCount(t *testing.T) int {
	t.Helper()
	var n int
	if err := s.tenantCtx.Database.Conn.QueryRow(`SELECT COUNT(*) FROM sales`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (s *saleTest) eventCreates() int {
	creates := 0
	for _, call := range s.google.calls() {
		if strings.HasPrefix(call, "POST /calendars/") {
			creates++
		}
	}
	return creates
}

// mailTemplates lists the template names of the given emails.
func mailTemplates(emails []queuedEmail) []string {
	names := make([]string, 0, len(emails))
	for _, e := range emails {
		names = append(names, e.TemplateName)
	}
	return names
}

// Each way a booking is paid for confirms it: the service's own gid, a shared fee
// product named by gid for several services, and a product whose serviceBound names a
// service without a gid.
func TestOrdersPaidConfirmsCoveredBooking(t *testing.T) {
	t.Run("service gid", func(t *testing.T) {
		s := setupSaleTest(t)
		s.product(t, "product-session", "gid://shopify/Product/10", nil, "gid://shopify/ProductVariant/100")
		s.service(t, "service-session", "gid://shopify/Product/10")
		s.booking(t, "B1", booking.StatusPending, "service-session")

		s.process(t, paidOrder(9001, "B1", 100))
		if got := s.bookingStatus(t, "B1"); got != booking.StatusConfirmed {
			t.Errorf("booking = %s, want CONFIRMED", got)
		}
		waitForGoogleSync(t, s.tenantCtx, "B1", booking.GoogleSyncSynced)
	})
	t.Run("shared fee", func(t *testing.T) {
		s := setupSaleTest(t)
		s.product(t, "product-fee", "gid://shopify/Product/30", nil, "gid://shopify/ProductVariant/300")
		s.service(t, "service-a", "gid://shopify/Product/30")
		s.service(t, "service-b", "gid://shopify/Product/30")
		s.booking(t, "B2", booking.StatusPending, "service-a", "service-b")

		s.process(t, paidOrder(9002, "B2", 300))
		if got := s.bookingStatus(t, "B2"); got != booking.StatusConfirmed {
			t.Errorf("booking = %s, want CONFIRMED", got)
		}
		waitForGoogleSync(t, s.tenantCtx, "B2", booking.GoogleSyncSynced)
	})
	t.Run("serviceBound", func(t *testing.T) {
		s := setupSaleTest(t)
		s.service(t, "service-bound", "")
		s.product(t, "product-bound", "gid://shopify/Product/40", map[string]any{"serviceBound": "service-bound"}, "gid://shopify/ProductVariant/400")
		s.booking(t, "B3", booking.StatusPending, "service-bound")

		s.process(t, paidOrder(9003, "B3", 400))
		if got := s.bookingStatus(t, "B3"); got != booking.StatusConfirmed {
			t.Errorf("booking = %s, want CONFIRMED", got)
		}
		waitForGoogleSync(t, s.tenantCtx, "B3", booking.GoogleSyncSynced)
	})
}

// An order whose lines do not pay for the booked service records the sale, leaves the
// booking pending and tells the admin once.
func TestOrdersPaidMismatchedLinesDoesNotConfirm(t *testing.T) {
	s := setupSaleTest(t)
	s.product(t, "product-session", "gid://shopify/Product/10", nil, "gid://shopify/ProductVariant/100")
	s.product(t, "product-poster", "gid://shopify/Product/20", nil, "gid://shopify/ProductVariant/200")
	s.service(t, "service-session", "gid://shopify/Product/10")
	s.booking(t, "B1", booking.StatusPending, "service-session")

	s.process(t, paidOrder(9001, "B1", 200))
	s.process(t, paidOrder(9001, "B1", 200))

	if got := s.bookingStatus(t, "B1"); got != booking.StatusPending {
		t.Errorf("booking = %s, want PENDING", got)
	}
	if sale := s.sale(t, "9001"); sale == nil || sale.BookingID == nil || *sale.BookingID != "B1" {
		t.Errorf("sale = %+v, want one linked to B1", sale)
	}
	time.Sleep(50 * time.Millisecond)
	if mail := queuedMail(t, s.mail, 1); len(mail) != 1 || mail[0].TemplateName != "payment-review" || mail[0].To[0] != "owner@example.com" {
		t.Errorf("mail = %v, want one payment-review to the admin", mailTemplates(mail))
	}
}

// The same order processed again (a redelivery, or a second subscription's copy) adds no
// sale, email or calendar event.
func TestOrdersPaidRedeliveryIsNoop(t *testing.T) {
	s := setupSaleTest(t)
	s.product(t, "product-session", "gid://shopify/Product/10", nil, "gid://shopify/ProductVariant/100")
	s.service(t, "service-session", "gid://shopify/Product/10")
	s.booking(t, "B1", booking.StatusPending, "service-session")

	s.process(t, paidOrder(9001, "B1", 100))
	waitForGoogleSync(t, s.tenantCtx, "B1", booking.GoogleSyncSynced)
	if mail := queuedMail(t, s.mail, 1); len(mail) != 1 || mail[0].TemplateName != "booking-confirmed" {
		t.Fatalf("first mail = %v", mailTemplates(mail))
	}

	s.process(t, paidOrder(9001, "B1", 100))
	time.Sleep(50 * time.Millisecond)
	if more := queuedMail(t, s.mail, 0); len(more) != 0 {
		t.Errorf("redelivery mail = %v", mailTemplates(more))
	}
	if n := s.saleCount(t); n != 1 {
		t.Errorf("%d sales, want 1", n)
	}
	if n := s.eventCreates(); n != 1 {
		t.Errorf("%d events created, want 1", n)
	}
}

// An order with no trace id (another sales channel) is stored, with no booking and no
// email.
func TestOrdersPaidWithoutTraceIDStoresSale(t *testing.T) {
	s := setupSaleTest(t)
	s.product(t, "product-poster", "gid://shopify/Product/20", nil, "gid://shopify/ProductVariant/200")

	s.process(t, paidOrder(9002, "", 200))

	sale := s.sale(t, "9002")
	if sale == nil || sale.ID != "9002" || sale.BookingID != nil || sale.TraceID != "" || sale.Status != saleEntity.SaleStatusPaid {
		t.Fatalf("sale = %+v", sale)
	}
	if len(sale.Products) != 1 || sale.Products[0].ResourceID != "product-poster" {
		t.Errorf("lines = %+v", sale.Products)
	}
	time.Sleep(50 * time.Millisecond)
	if mail := queuedMail(t, s.mail, 0); len(mail) != 0 {
		t.Errorf("mail = %v", mailTemplates(mail))
	}
}

// A paid booking whose hold is gone is an orphan: the sale keeps the trace id and the
// admin is told once.
func TestOrdersPaidOrphanMailsOnce(t *testing.T) {
	s := setupSaleTest(t)
	s.process(t, paidOrder(9004, "01JGONE0000000000000000000", 1))
	s.process(t, paidOrder(9004, "01JGONE0000000000000000000", 1))

	if sale := s.sale(t, "9004"); sale == nil || sale.TraceID != "01JGONE0000000000000000000" || sale.BookingID != nil {
		t.Errorf("sale = %+v", sale)
	}
	time.Sleep(50 * time.Millisecond)
	if mail := queuedMail(t, s.mail, 1); len(mail) != 1 || mail[0].TemplateName != "orphaned-payment" {
		t.Errorf("mail = %v, want one orphaned-payment", mailTemplates(mail))
	}
}

// A line whose variant is not an imported product is kept with an empty resourceId.
func TestOrdersPaidUntrackedVariantStoresSale(t *testing.T) {
	s := setupSaleTest(t)
	s.process(t, paidOrder(9003, "", 1))

	sale := s.sale(t, "9003")
	if sale == nil || len(sale.Products) != 1 {
		t.Fatalf("sale = %+v", sale)
	}
	line := sale.Products[0]
	if line.ResourceID != "" || line.VariantID != "gid://shopify/ProductVariant/1" || line.CurrencyCode != "USD" {
		t.Errorf("line = %+v", line)
	}
}

// A product resource without readable shopifyData is skipped; the others still map.
func TestOrdersPaidSkipsProductWithoutShopifyData(t *testing.T) {
	s := setupSaleTest(t)
	insertBunnyTestResource(t, s.tenantCtx, "product-hand-made", "product-hand-made", "product", map[string]any{"gid": "gid://shopify/Product/5"})
	insertBunnyTestResource(t, s.tenantCtx, "product-broken", "product-broken", "product", map[string]any{"shopifyData": "{not json"})
	s.product(t, "product-poster", "gid://shopify/Product/20", nil, "gid://shopify/ProductVariant/200")

	s.process(t, paidOrder(9005, "", 200))

	if sale := s.sale(t, "9005"); sale == nil || len(sale.Products) != 1 || sale.Products[0].ResourceID != "product-poster" {
		t.Errorf("sale = %+v", sale)
	}
}

// Variant 123 is not variant 9123: the match is the whole id or its last path segment.
func TestOrdersPaidVariantMatchIsExact(t *testing.T) {
	s := setupSaleTest(t)
	s.product(t, "product-other", "gid://shopify/Product/91", nil, "gid://shopify/ProductVariant/9123")
	s.product(t, "product-plain", "gid://shopify/Product/92", nil, "456")

	s.process(t, paidOrder(9006, "", 123, 456))

	sale := s.sale(t, "9006")
	if sale == nil || len(sale.Products) != 2 {
		t.Fatalf("sale = %+v", sale)
	}
	if got := sale.Products[0].ResourceID; got != "" {
		t.Errorf("variant 123 mapped to %q, want no product", got)
	}
	if got := sale.Products[1].ResourceID; got != "product-plain" {
		t.Errorf("variant 456 mapped to %q, want product-plain", got)
	}
}

// A paid order for a cancelled booking records the sale, leaves the booking cancelled and
// tells the admin once; it is not an error, so the delivery is not retried.
func TestOrdersPaidCancelledBookingNotReconfirmed(t *testing.T) {
	s := setupSaleTest(t)
	s.product(t, "product-session", "gid://shopify/Product/10", nil, "gid://shopify/ProductVariant/100")
	s.service(t, "service-session", "gid://shopify/Product/10")
	s.booking(t, "B1", booking.StatusCancelled, "service-session")

	s.process(t, paidOrder(9001, "B1", 100))
	s.process(t, paidOrder(9001, "B1", 100))

	if got := s.bookingStatus(t, "B1"); got != booking.StatusCancelled {
		t.Errorf("booking = %s, want CANCELLED", got)
	}
	if s.sale(t, "9001") == nil {
		t.Error("sale not recorded")
	}
	time.Sleep(50 * time.Millisecond)
	mail := queuedMail(t, s.mail, 1)
	if len(mail) != 1 || mail[0].TemplateName != "payment-review" || !strings.Contains(mail[0].Data["Reason"].(string), "cancelled") {
		t.Errorf("mail = %+v, want one payment-review saying cancelled", mail)
	}
	if n := s.eventCreates(); n != 0 {
		t.Errorf("%d events created, want 0", n)
	}
}

// A second order carrying the same trace id is stored as its own sale (the key is the
// order id), and does not touch the booking the first order confirmed.
func TestOrdersPaidSecondOrderSameTraceID(t *testing.T) {
	s := setupSaleTest(t)
	s.product(t, "product-session", "gid://shopify/Product/10", nil, "gid://shopify/ProductVariant/100")
	s.service(t, "service-session", "gid://shopify/Product/10")
	s.booking(t, "B1", booking.StatusPending, "service-session")

	s.process(t, paidOrder(9001, "B1", 100))
	queuedMail(t, s.mail, 1)
	s.process(t, paidOrder(9002, "B1", 100))

	if n := s.saleCount(t); n != 2 {
		t.Errorf("%d sales, want 2", n)
	}
	waitForGoogleSync(t, s.tenantCtx, "B1", booking.GoogleSyncSynced)
	b, err := s.tenantCtx.BookingRepo().FindByID(s.tenantCtx.TenantID, "B1")
	if err != nil || b == nil || b.Status != booking.StatusConfirmed || b.ShopifyOrderID == nil || *b.ShopifyOrderID != "9001" {
		t.Errorf("booking = %+v, want confirmed by 9001", b)
	}
	time.Sleep(50 * time.Millisecond)
	if mail := queuedMail(t, s.mail, 1); len(mail) != 1 || mail[0].TemplateName != "payment-review" {
		t.Errorf("mail = %v, want one payment-review", mailTemplates(mail))
	}
}

// The confirmation email lists the sale's local pickup lines: the sale is found by its
// booking, now that its id is the order id.
func TestBookingEmailFindsSaleByBookingID(t *testing.T) {
	s := setupSaleTest(t)
	s.product(t, "product-session", "gid://shopify/Product/10", nil, "gid://shopify/ProductVariant/100")
	s.product(t, "product-jar", "gid://shopify/Product/50", nil, "gid://shopify/ProductVariant/500!")
	s.service(t, "service-session", "gid://shopify/Product/10")
	s.booking(t, "B1", booking.StatusPending, "service-session")

	order := paidOrder(9001, "B1", 100, 500)
	order.LineItems[1].Title = "Honey jar"
	s.process(t, order)

	mail := queuedMail(t, s.mail, 1)
	if len(mail) != 1 || mail[0].TemplateName != "booking-confirmed" {
		t.Fatalf("mail = %v", mailTemplates(mail))
	}
	if got, _ := mail[0].Data["PickupProductsDisplay"].(string); !strings.Contains(got, "Honey jar") {
		t.Errorf("PickupProductsDisplay = %q, want the pickup line", got)
	}
	waitForGoogleSync(t, s.tenantCtx, "B1", booking.GoogleSyncSynced)
}

func TestVariantMatches(t *testing.T) {
	for _, c := range []struct {
		id   string
		want bool
	}{
		{"gid://shopify/ProductVariant/123", true},
		{"123", true},
		{"gid://shopify/ProductVariant/9123", false},
		{"9123", false},
		{"gid://shopify/ProductVariant/1234", false},
		{"", false},
	} {
		if got := variantMatches(c.id, "gid://shopify/ProductVariant/123", "123"); got != c.want {
			t.Errorf("variantMatches(%q) = %v, want %v", c.id, got, c.want)
		}
	}
}

// confirmedSale is a booking B1 of the T8K session service, confirmed and paid by order
// 9001 (25.00), with the confirmation email and calendar event done.
func confirmedSale(t *testing.T) *saleTest {
	t.Helper()
	s := setupSaleTest(t)
	s.product(t, "product-session", "gid://shopify/Product/10", nil, "gid://shopify/ProductVariant/100")
	s.service(t, "service-session", "gid://shopify/Product/10")
	s.booking(t, "B1", booking.StatusPending, "service-session")
	s.process(t, paidOrder(9001, "B1", 100))
	waitForGoogleSync(t, s.tenantCtx, "B1", booking.GoogleSyncSynced)
	queuedMail(t, s.mail, 1)
	return s
}

func refundOf(refundID, orderID int64, amounts ...string) ShopifyRefund {
	refund := ShopifyRefund{ID: refundID, OrderID: orderID}
	for _, a := range amounts {
		refund.Transactions = append(refund.Transactions, ShopifyRefundTransaction{Kind: "refund", Status: "success", Amount: a})
	}
	return refund
}

// A refund reaching the order total marks the sale REFUNDED and cancels its booking: the
// lead's cancellation email names the order, not the trace id, and the event is deleted.
func TestRefundFullMarksRefundedAndCancelsBooking(t *testing.T) {
	s := confirmedSale(t)
	refund := refundOf(7001, 9001, "15.00", "10.00")
	refund.Transactions = append(refund.Transactions, ShopifyRefundTransaction{Kind: "refund", Status: "failure", Amount: "99.00"})
	if err := s.sales.ProcessRefund(s.tenantCtx, refund); err != nil {
		t.Fatal(err)
	}
	if sale := s.sale(t, "9001"); sale.Status != saleEntity.SaleStatusRefunded || sale.RefundedAmount != "25.00" {
		t.Errorf("sale = %s %s, want REFUNDED 25.00", sale.Status, sale.RefundedAmount)
	}
	if got := s.bookingStatus(t, "B1"); got != booking.StatusCancelled {
		t.Errorf("booking = %s, want CANCELLED", got)
	}
	mail := queuedMail(t, s.mail, 1)
	if len(mail) != 1 || mail[0].TemplateName != "booking-cancelled" || mail[0].Data["ShopifyOrderID"] != "9001" {
		t.Errorf("mail = %+v, want one cancellation naming order 9001", mail)
	}
	waitForGoogleSync(t, s.tenantCtx, "B1", booking.GoogleSyncDeleteSynced)
}

// A partial refund keeps the booking.
func TestRefundPartialKeepsBooking(t *testing.T) {
	s := confirmedSale(t)
	if err := s.sales.ProcessRefund(s.tenantCtx, refundOf(7001, 9001, "10.00")); err != nil {
		t.Fatal(err)
	}
	if sale := s.sale(t, "9001"); sale.Status != saleEntity.SaleStatusPartiallyRefunded || sale.RefundedAmount != "10.00" {
		t.Errorf("sale = %s %s, want PARTIALLY_REFUNDED 10.00", sale.Status, sale.RefundedAmount)
	}
	if got := s.bookingStatus(t, "B1"); got != booking.StatusConfirmed {
		t.Errorf("booking = %s, want CONFIRMED", got)
	}
	time.Sleep(50 * time.Millisecond)
	if mail := queuedMail(t, s.mail, 0); len(mail) != 0 {
		t.Errorf("mail = %v", mailTemplates(mail))
	}
}

// The same refund delivered three times (two subscriptions, a retry) counts once, and
// two different partial refunds add up to a full refund.
func TestRefundTwiceCountsOnce(t *testing.T) {
	s := confirmedSale(t)
	for range 3 {
		if err := s.sales.ProcessRefund(s.tenantCtx, refundOf(7001, 9001, "10.00")); err != nil {
			t.Fatal(err)
		}
	}
	if sale := s.sale(t, "9001"); sale.Status != saleEntity.SaleStatusPartiallyRefunded || sale.RefundedAmount != "10.00" {
		t.Errorf("after one refund three times: %s %s, want PARTIALLY_REFUNDED 10.00", sale.Status, sale.RefundedAmount)
	}
	if got := s.bookingStatus(t, "B1"); got != booking.StatusConfirmed {
		t.Errorf("booking = %s, want CONFIRMED", got)
	}
	if err := s.sales.ProcessRefund(s.tenantCtx, refundOf(7002, 9001, "15.00")); err != nil {
		t.Fatal(err)
	}
	if sale := s.sale(t, "9001"); sale.Status != saleEntity.SaleStatusRefunded || sale.RefundedAmount != "25.00" {
		t.Errorf("after the second refund: %s %s, want REFUNDED 25.00", sale.Status, sale.RefundedAmount)
	}
	waitForGoogleSync(t, s.tenantCtx, "B1", booking.GoogleSyncDeleteSynced)
}

// A refund with no successful refund transaction (a restock only) changes no status.
func TestRefundOfNothingKeepsStatus(t *testing.T) {
	s := confirmedSale(t)
	refund := refundOf(7001, 9001)
	refund.Transactions = []ShopifyRefundTransaction{{Kind: "refund", Status: "failure", Amount: "25.00"}}
	if err := s.sales.ProcessRefund(s.tenantCtx, refund); err != nil {
		t.Fatal(err)
	}
	if sale := s.sale(t, "9001"); sale.Status != saleEntity.SaleStatusPaid {
		t.Errorf("sale = %s, want PAID", sale.Status)
	}
}

// A refund that arrives before its order's payment is retried; the payment, processed
// after a full refund, leaves the sale REFUNDED and the booking cancelled.
func TestRefundBeforePaidRetries(t *testing.T) {
	s := setupSaleTest(t)
	if err := s.sales.ProcessRefund(s.tenantCtx, refundOf(7001, 9001, "25.00")); !errors.Is(err, ErrSaleNotRecorded) {
		t.Errorf("refund before paid: %v, want ErrSaleNotRecorded", err)
	}
	if errors.Is(ErrSaleNotRecorded, ErrWebhookPayload) {
		t.Error("ErrSaleNotRecorded must be retried, not failed at once")
	}
}

func TestOrdersPaidAfterRefundKeepsRefunded(t *testing.T) {
	s := confirmedSale(t)
	if err := s.sales.ProcessRefund(s.tenantCtx, refundOf(7001, 9001, "25.00")); err != nil {
		t.Fatal(err)
	}
	queuedMail(t, s.mail, 1)
	waitForGoogleSync(t, s.tenantCtx, "B1", booking.GoogleSyncDeleteSynced)

	s.process(t, paidOrder(9001, "B1", 100))
	if sale := s.sale(t, "9001"); sale.Status != saleEntity.SaleStatusRefunded {
		t.Errorf("sale = %s, want REFUNDED", sale.Status)
	}
	if got := s.bookingStatus(t, "B1"); got != booking.StatusCancelled {
		t.Errorf("booking = %s, want CANCELLED", got)
	}
	time.Sleep(50 * time.Millisecond)
	if mail := queuedMail(t, s.mail, 0); len(mail) != 0 {
		t.Errorf("mail = %v", mailTemplates(mail))
	}
}

// An order cancellation marks the sale CANCELLED and cancels the booking, once.
func TestOrdersCancelledCancelsBooking(t *testing.T) {
	s := confirmedSale(t)
	for range 2 {
		if err := s.sales.ProcessOrderCancelled(s.tenantCtx, ShopifyCancelledOrder{ID: 9001, FinancialStatus: "refunded"}); err != nil {
			t.Fatal(err)
		}
	}
	if sale := s.sale(t, "9001"); sale.Status != saleEntity.SaleStatusCancelled {
		t.Errorf("sale = %s, want CANCELLED", sale.Status)
	}
	if got := s.bookingStatus(t, "B1"); got != booking.StatusCancelled {
		t.Errorf("booking = %s, want CANCELLED", got)
	}
	waitForGoogleSync(t, s.tenantCtx, "B1", booking.GoogleSyncDeleteSynced)
	time.Sleep(50 * time.Millisecond)
	if mail := queuedMail(t, s.mail, 1); len(mail) != 1 || mail[0].TemplateName != "booking-cancelled" {
		t.Errorf("mail = %v, want one cancellation", mailTemplates(mail))
	}
	// A refund after the cancellation is recorded, and the sale stays CANCELLED.
	if err := s.sales.ProcessRefund(s.tenantCtx, refundOf(7001, 9001, "25.00")); err != nil {
		t.Fatal(err)
	}
	if sale := s.sale(t, "9001"); sale.Status != saleEntity.SaleStatusCancelled || sale.RefundedAmount != "25.00" {
		t.Errorf("sale = %s %s, want CANCELLED with 25.00 refunded", sale.Status, sale.RefundedAmount)
	}
}

// A cancelled order that was never paid has nothing to record; one that was paid but has
// no sale yet is retried.
func TestOrdersCancelledWithoutSale(t *testing.T) {
	s := setupSaleTest(t)
	for _, status := range []string{"voided", "pending", "authorized", ""} {
		if err := s.sales.ProcessOrderCancelled(s.tenantCtx, ShopifyCancelledOrder{ID: 9009, FinancialStatus: status}); err != nil {
			t.Errorf("%q: %v, want done", status, err)
		}
	}
	for _, status := range []string{"paid", "partially_refunded", "refunded"} {
		if err := s.sales.ProcessOrderCancelled(s.tenantCtx, ShopifyCancelledOrder{ID: 9009, FinancialStatus: status}); !errors.Is(err, ErrSaleNotRecorded) {
			t.Errorf("%q: %v, want a retry", status, err)
		}
	}
}

// A refund of a second order that reused a trace id does not cancel the booking the
// first order confirmed.
func TestRefundOfOtherOrderKeepsBooking(t *testing.T) {
	s := confirmedSale(t)
	s.process(t, paidOrder(9002, "B1", 100))
	queuedMail(t, s.mail, 1) // payment-review for 9002
	if err := s.sales.ProcessRefund(s.tenantCtx, refundOf(7002, 9002, "25.00")); err != nil {
		t.Fatal(err)
	}
	if got := s.bookingStatus(t, "B1"); got != booking.StatusConfirmed {
		t.Errorf("booking = %s, want CONFIRMED by 9001", got)
	}
}

// The admin's cancellation email names the booking's order, or none for a free booking;
// never the trace id.
func TestCancelBookingEmailOrderID(t *testing.T) {
	s := confirmedSale(t)
	if err := s.bookings.CancelBooking(s.tenantCtx, "B1"); err != nil {
		t.Fatal(err)
	}
	s.service(t, "service-free", "")
	s.booking(t, "B2", booking.StatusConfirmed, "service-free")
	if err := s.bookings.CancelBooking(s.tenantCtx, "B2"); err != nil {
		t.Fatal(err)
	}
	mail := queuedMail(t, s.mail, 2)
	if len(mail) != 2 || mail[0].Data["ShopifyOrderID"] != "9001" || mail[1].Data["ShopifyOrderID"] != "" {
		t.Errorf("mail = %+v, want order 9001 then none", mail)
	}
	for _, m := range mail {
		if _, ok := m.Data["BookingForDisplayString"].(string); !ok {
			t.Errorf("mail %+v has no booking time", m.Data)
		}
	}
	waitForGoogleSync(t, s.tenantCtx, "B1", booking.GoogleSyncDeleteSynced)
	waitForGoogleSync(t, s.tenantCtx, "B2", booking.GoogleSyncDeleteSynced, booking.GoogleSyncFailed)
}

// A paid order confirms a hold that went to Shopify checkout.
func TestOrdersPaidConfirmsInCheckoutHold(t *testing.T) {
	s := setupSaleTest(t)
	s.product(t, "product-session", "gid://shopify/Product/10", nil, "gid://shopify/ProductVariant/100")
	s.service(t, "service-session", "gid://shopify/Product/10")
	s.booking(t, "B1", booking.StatusPending, "service-session")
	if moved, err := s.bookings.MoveHoldToCheckout(s.tenantCtx, "B1"); err != nil || !moved {
		t.Fatal(moved, err)
	}
	s.process(t, paidOrder(9001, "B1", 100))
	if got := s.bookingStatus(t, "B1"); got != booking.StatusConfirmed {
		t.Errorf("booking = %s, want CONFIRMED", got)
	}
	waitForGoogleSync(t, s.tenantCtx, "B1", booking.GoogleSyncSynced)
}
