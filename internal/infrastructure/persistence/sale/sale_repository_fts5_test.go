//go:build fts5

package sale

import (
	"database/sql"
	"log/slog"
	"testing"
	"time"

	saleEntity "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/sale"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	_ "github.com/mattn/go-sqlite3"
)

const testTenant = "test-tenant"

func setupSaleRepo(t *testing.T) (*SQLSaleRepository, *sql.DB) {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if err := database.NewTableCreator().CreateSchema(t.Context(), db); err != nil {
		t.Fatalf("schema creation failed: %v", err)
	}
	logger, err := logging.NewChanneledLogger(&logging.LoggerConfig{
		DefaultLevel:    slog.LevelError,
		ChannelLevels:   make(map[logging.Channel]slog.Level),
		TimestampFormat: time.RFC3339,
	})
	if err != nil {
		t.Fatal(err)
	}
	return NewSaleRepository(db, logger), db
}

func insertSale(t *testing.T, db *sql.DB, id, orderID, total, status, products string, createdAt time.Time) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO sales (id, shopify_order_id, total_amount, status, products, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		id, orderID, total, status, products, createdAt); err != nil {
		t.Fatal(err)
	}
}

// A sale stored before plan 20 (id = trace id) is updated in place when its order is
// delivered again under the order-id scheme: same row, same id, trace id now recorded.
func TestSaleUpsertLegacyRowKeepsID(t *testing.T) {
	repo, db := setupSaleRepo(t)
	const legacyID = "01JLEGACY00000000000000000"
	insertSale(t, db, legacyID, "9001", "25.00", "PAID", "[]", time.Now().UTC())

	booking := legacyID
	if err := repo.UpsertByShopifyOrderID(testTenant, &saleEntity.Sale{
		ID: "9001", TraceID: legacyID, BookingID: &booking, ShopifyOrderID: "9001", TotalAmount: "25.00",
		Status: saleEntity.SaleStatusPaid, Products: []saleEntity.SaleProductLine{{Title: "Session"}},
	}); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sales`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d rows (%v), want 1", n, err)
	}
	got, err := repo.FindByShopifyOrderID(testTenant, "9001")
	if err != nil || got == nil {
		t.Fatal(err)
	}
	if got.ID != legacyID || got.TraceID != legacyID || len(got.Products) != 1 {
		t.Errorf("sale = %+v, want the legacy id kept and the row updated", got)
	}
	if byBooking, err := repo.FindByBookingID(testTenant, legacyID); err != nil || byBooking == nil || byBooking.ID != legacyID {
		t.Errorf("FindByBookingID = %+v, %v", byBooking, err)
	}
}

// A redelivered orders/paid never moves a refunded or cancelled sale back to PAID.
func TestSaleUpsertKeepsFinalStatus(t *testing.T) {
	repo, db := setupSaleRepo(t)
	for _, status := range saleEntity.FinalSaleStatuses {
		orderID := "order-" + string(status)
		insertSale(t, db, orderID, orderID, "25.00", string(status), "[]", time.Now().UTC())
		if err := repo.UpsertByShopifyOrderID(testTenant, &saleEntity.Sale{
			ID: orderID, ShopifyOrderID: orderID, TotalAmount: "25.00", Status: saleEntity.SaleStatusPaid,
		}); err != nil {
			t.Fatal(err)
		}
		if got, _ := repo.FindByShopifyOrderID(testTenant, orderID); got == nil || got.Status != status {
			t.Errorf("%s: status = %+v, want it kept", status, got)
		}
	}
}

// Totals are summed exactly in each currency's own decimal places and grouped by
// currency; the currency with the most sales fills the top-level fields.
func TestSaleMetricsMinorUnitsByCurrency(t *testing.T) {
	repo, db := setupSaleRepo(t)
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	thisMonth := now.Add(-24 * time.Hour)
	lastYear := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	usd := `[{"currencyCode":"USD","price":"0.10","quantity":3,"isLocalPickup":true}]`
	insertSale(t, db, "u1", "u1", "0.10", "PAID", usd, thisMonth)
	insertSale(t, db, "u2", "u2", "0.20", "PAID", `[{"currencyCode":"USD"}]`, thisMonth)
	insertSale(t, db, "u3", "u3", "10.00", "PAID", `[{"currencyCode":"USD"}]`, lastYear)
	insertSale(t, db, "u4", "u4", "5.00", "PAID", `[]`, thisMonth) // no currency: the shop's
	insertSale(t, db, "j1", "j1", "5000", "PAID", `[{"currencyCode":"JPY"}]`, thisMonth)
	insertSale(t, db, "k1", "k1", "1.250", "PAID", `[{"currencyCode":"KWD"}]`, thisMonth)
	insertSale(t, db, "k2", "k2", "0.005", "PAID", `[{"currencyCode":"KWD"}]`, thisMonth)
	insertSale(t, db, "r1", "r1", "99.00", "REFUNDED", `[{"currencyCode":"USD"}]`, thisMonth)

	m, err := repo.GetMetrics(testTenant, now)
	if err != nil {
		t.Fatal(err)
	}
	if m.CurrencyCode != "USD" || m.PaidOrderTotalMonth != "5.30" || m.PaidOrderTotalYear != "5.30" || m.PaidOrderTotalAllTime != "15.30" {
		t.Errorf("USD totals = %s %s %s %s", m.CurrencyCode, m.PaidOrderTotalMonth, m.PaidOrderTotalYear, m.PaidOrderTotalAllTime)
	}
	if m.AveragePaidOrderMonth != "1.77" || m.LocalPickupLineTotalMonth != "0.30" || m.LocalPickupOrdersMonth != 1 {
		t.Errorf("average %s, pickup %s over %d", m.AveragePaidOrderMonth, m.LocalPickupLineTotalMonth, m.LocalPickupOrdersMonth)
	}
	if len(m.ByCurrency) != 2 {
		t.Fatalf("byCurrency = %+v", m.ByCurrency)
	}
	if c := m.ByCurrency[0]; c.CurrencyCode != "JPY" || c.PaidOrderTotalMonth != "5000" || c.PaidOrderTotalAllTime != "5000" {
		t.Errorf("JPY = %+v", c)
	}
	if c := m.ByCurrency[1]; c.CurrencyCode != "KWD" || c.PaidOrderTotalMonth != "1.255" {
		t.Errorf("KWD = %+v", c)
	}
}

// A row the metrics cannot read is skipped; the rest are still counted.
func TestSaleMetricsSkipsBadRow(t *testing.T) {
	repo, db := setupSaleRepo(t)
	now := time.Now().UTC()
	insertSale(t, db, "good", "good", "12.00", "PAID", `[{"currencyCode":"USD"}]`, now)
	insertSale(t, db, "bad-total", "bad-total", "12,00", "PAID", `[{"currencyCode":"USD"}]`, now)
	insertSale(t, db, "bad-json", "bad-json", "3.00", "PAID", `{not json`, now)

	m, err := repo.GetMetrics(testTenant, now)
	if err != nil {
		t.Fatal(err)
	}
	if m.PaidOrderTotalAllTime != "12.00" {
		t.Errorf("all time = %s, want 12.00", m.PaidOrderTotalAllTime)
	}
}

// No sales: the dashboard gets zeros in USD and an empty byCurrency.
func TestSaleMetricsEmpty(t *testing.T) {
	repo, _ := setupSaleRepo(t)
	m, err := repo.GetMetrics(testTenant, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if m.PaidOrderTotalMonth != "0.00" || m.CurrencyCode != "USD" || m.ByCurrency == nil || len(m.ByCurrency) != 0 {
		t.Errorf("metrics = %+v", m)
	}
}

// A partly refunded sale counts net of its refunds; refunded and cancelled sales do not
// count.
func TestSaleMetricsNetOfPartialRefunds(t *testing.T) {
	repo, db := setupSaleRepo(t)
	now := time.Now().UTC()
	insertSale(t, db, "paid", "paid", "25.00", "PAID", `[{"currencyCode":"USD"}]`, now)
	insertSale(t, db, "part", "part", "25.00", "PARTIALLY_REFUNDED", `[{"currencyCode":"USD"}]`, now)
	insertSale(t, db, "full", "full", "25.00", "REFUNDED", `[{"currencyCode":"USD"}]`, now)
	insertSale(t, db, "gone", "gone", "25.00", "CANCELLED", `[{"currencyCode":"USD"}]`, now)
	for id, refunded := range map[string]string{"part": "10.00", "full": "25.00"} {
		if _, err := db.Exec(`UPDATE sales SET refunded_amount = ? WHERE id = ?`, refunded, id); err != nil {
			t.Fatal(err)
		}
	}
	m, err := repo.GetMetrics(testTenant, now)
	if err != nil {
		t.Fatal(err)
	}
	if m.PaidOrderTotalAllTime != "40.00" || m.PaidOrdersAllTime != 2 {
		t.Errorf("all time = %s over %d, want 40.00 over 2", m.PaidOrderTotalAllTime, m.PaidOrdersAllTime)
	}
}

// ApplyRefund records each refund id once and sets the status from the recorded total.
func TestSaleApplyRefund(t *testing.T) {
	repo, db := setupSaleRepo(t)
	insertSale(t, db, "9001", "9001", "1.250", "PAID", "[]", time.Now().UTC())
	now := time.Now().UTC()
	if sale, err := repo.ApplyRefund(testTenant, "404", "r0", []string{"1.00"}, now); err != nil || sale != nil {
		t.Errorf("unknown order: %+v %v, want nil", sale, err)
	}
	steps := []struct {
		refundID string
		amounts  []string
		status   saleEntity.SaleStatus
		refunded string
	}{
		{"r1", []string{"0.250"}, saleEntity.SaleStatusPartiallyRefunded, "0.250"},
		{"r1", []string{"0.250"}, saleEntity.SaleStatusPartiallyRefunded, "0.250"},
		{"r2", nil, saleEntity.SaleStatusPartiallyRefunded, "0.250"},
		{"r3", []string{"0.5", "0.5"}, saleEntity.SaleStatusRefunded, "1.250"},
	}
	for i, step := range steps {
		sale, err := repo.ApplyRefund(testTenant, "9001", step.refundID, step.amounts, now)
		if err != nil || sale == nil {
			t.Fatalf("step %d: %v", i, err)
		}
		if sale.Status != step.status || sale.RefundedAmount != step.refunded {
			t.Errorf("step %d: %s %s, want %s %s", i, sale.Status, sale.RefundedAmount, step.status, step.refunded)
		}
	}
	if _, err := repo.ApplyRefund(testTenant, "9001", "bad", []string{"1,00"}, now); err == nil {
		t.Error("an unreadable amount was accepted")
	}
}
