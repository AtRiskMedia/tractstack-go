// Package sale provides the SQLite implementation for Shopify sales persistence.
package sale

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	bookingEntity "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/booking"
	outbox "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/emailoutbox"
	saleEntity "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/sale"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/emailoutbox"
)

// SQLSaleRepository implements the sale repository interface using SQLite.
type SQLSaleRepository struct {
	db     *sql.DB
	logger *logging.ChanneledLogger
}

// NewSaleRepository creates a new SQLite-backed sale repository.
func NewSaleRepository(db *sql.DB, logger *logging.ChanneledLogger) *SQLSaleRepository {
	return &SQLSaleRepository{
		db:     db,
		logger: logger,
	}
}

// UpsertByShopifyOrderID creates or refreshes a receipt row for a Shopify order. The id
// is written only by the insert: an older row (id = trace id) redelivered under the
// order-id scheme keeps its id and is updated in place. A refunded or cancelled sale
// keeps its status. The emails are queued in the same transaction.
func (r *SQLSaleRepository) UpsertByShopifyOrderID(tenantID string, s *saleEntity.Sale, emails ...*outbox.Message) error {
	ctx, cancel := database.QueryContext()
	defer cancel()

	productsJSON, err := json.Marshal(s.Products)
	if err != nil {
		return fmt.Errorf("failed to marshal sale products: %w", err)
	}

	var bookingID any
	if s.BookingID != nil && *s.BookingID != "" {
		bookingID = *s.BookingID
	}
	var traceID any
	if s.TraceID != "" {
		traceID = s.TraceID
	}

	query := `
		INSERT INTO sales (id, trace_id, lead_id, booking_id, shopify_order_id, total_amount, status, products, appointment_intent, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(shopify_order_id) DO UPDATE SET
			trace_id = excluded.trace_id,
			lead_id = excluded.lead_id,
			booking_id = excluded.booking_id,
			total_amount = excluded.total_amount,
			status = CASE WHEN sales.status IN (` + finalStatusList() + `) THEN sales.status ELSE excluded.status END,
			products = excluded.products,
			appointment_intent = excluded.appointment_intent`

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction for sale: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		query,
		s.ID,
		traceID,
		s.LeadID,
		bookingID,
		s.ShopifyOrderID,
		s.TotalAmount,
		string(s.Status),
		string(productsJSON),
		boolToSQLiteInt(s.AppointmentIntent),
	); err != nil {
		return fmt.Errorf("failed to upsert sale: %w", err)
	}
	for _, message := range emails {
		if err := emailoutbox.Insert(ctx, tx, message); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit sale: %w", err)
	}
	return nil
}

// finalStatusList is FinalSaleStatuses as an SQL list of string literals.
func finalStatusList() string {
	quoted := make([]string, 0, len(saleEntity.FinalSaleStatuses))
	for _, status := range saleEntity.FinalSaleStatuses {
		quoted = append(quoted, "'"+string(status)+"'")
	}
	return strings.Join(quoted, ",")
}

const saleColumns = `id, trace_id, lead_id, booking_id, shopify_order_id, total_amount, refunded_amount, status, products, appointment_intent, created_at`

// FindByBookingID returns the newest sale linked to the booking, for the confirmation
// email's pickup lines; older and newer rows alike carry booking_id.
func (r *SQLSaleRepository) FindByBookingID(tenantID, bookingID string) (*saleEntity.Sale, error) {
	return r.findOne(`SELECT `+saleColumns+` FROM sales WHERE booking_id = ? ORDER BY created_at DESC LIMIT 1`, bookingID)
}

// FindByShopifyOrderID returns the sale of a Shopify order.
func (r *SQLSaleRepository) FindByShopifyOrderID(tenantID, orderID string) (*saleEntity.Sale, error) {
	return r.findOne(`SELECT `+saleColumns+` FROM sales WHERE shopify_order_id = ?`, orderID)
}

func (r *SQLSaleRepository) findOne(query string, arg string) (*saleEntity.Sale, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	var s saleEntity.Sale
	var traceID sql.NullString
	var leadID sql.NullString
	var bookingID sql.NullString
	var status string
	var productsJSON string
	var appointmentIntent int

	err := r.db.QueryRowContext(ctx, query, arg).Scan(
		&s.ID,
		&traceID,
		&leadID,
		&bookingID,
		&s.ShopifyOrderID,
		&s.TotalAmount,
		&s.RefundedAmount,
		&status,
		&productsJSON,
		&appointmentIntent,
		&s.CreatedAt,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to find sale: %w", err)
	}

	s.TraceID = traceID.String
	if leadID.Valid {
		s.LeadID = leadID.String
	}
	if bookingID.Valid {
		s.BookingID = &bookingID.String
	}
	s.Status = saleEntity.SaleStatus(status)
	s.AppointmentIntent = appointmentIntent == 1
	if err := json.Unmarshal([]byte(productsJSON), &s.Products); err != nil {
		return nil, fmt.Errorf("failed to unmarshal sale products: %w", err)
	}

	return &s, nil
}

// ApplyRefund records the refund once in sale_refunds, then recomputes the order's
// refunded total and status from every refund recorded for it, in one transaction, so a
// refund delivered twice is counted once.
func (r *SQLSaleRepository) ApplyRefund(tenantID, orderID, refundID string, amounts []string, now time.Time) (*saleEntity.Sale, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	refund := zeroAmount()
	for _, raw := range amounts {
		amount, err := parseMinorAmount(raw)
		if err != nil {
			return nil, fmt.Errorf("refund %s: %w", refundID, err)
		}
		refund = refund.plus(amount)
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to begin refund transaction: %w", err)
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && rbErr != sql.ErrTxDone {
			r.logger.System().Warn("Failed to rollback transaction", "error", rbErr)
		}
	}()

	var totalRaw, status string
	err = tx.QueryRowContext(ctx, `SELECT total_amount, status FROM sales WHERE shopify_order_id = ?`, orderID).Scan(&totalRaw, &status)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read sale for refund: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO sale_refunds (refund_id, shopify_order_id, amount, created_at) VALUES (?, ?, ?, ?) ON CONFLICT(refund_id) DO NOTHING`,
		refundID, orderID, refund.format(refund.scale), now.UTC()); err != nil {
		return nil, fmt.Errorf("failed to record refund: %w", err)
	}

	rows, err := tx.QueryContext(ctx, `SELECT amount FROM sale_refunds WHERE shopify_order_id = ?`, orderID)
	if err != nil {
		return nil, fmt.Errorf("failed to read refunds: %w", err)
	}
	refunded := zeroAmount()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("failed to scan refund: %w", err)
		}
		amount, err := parseMinorAmount(raw)
		if err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("stored refund of order %s: %w", orderID, err)
		}
		refunded = refunded.plus(amount)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read refunds: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("failed to read refunds: %w", err)
	}

	total, err := parseMinorAmount(totalRaw)
	if err != nil {
		return nil, fmt.Errorf("sale total of order %s: %w", orderID, err)
	}
	newStatus := refundStatus(saleEntity.SaleStatus(status), refunded, total)
	if _, err := tx.ExecContext(ctx, `UPDATE sales SET refunded_amount = ?, status = ? WHERE shopify_order_id = ?`,
		refunded.format(max(refunded.scale, total.scale)), string(newStatus), orderID); err != nil {
		return nil, fmt.Errorf("failed to update refunded sale: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to commit refund: %w", err)
	}
	return r.FindByShopifyOrderID(tenantID, orderID)
}

// refundStatus is the sale status once refunded of total is refunded: a cancelled sale
// stays cancelled, nothing refunded changes nothing, all of it is REFUNDED, part of it is
// PARTIALLY_REFUNDED.
func refundStatus(current saleEntity.SaleStatus, refunded, total minorAmount) saleEntity.SaleStatus {
	if current == saleEntity.SaleStatusCancelled || refunded.isZero() {
		return current
	}
	if refunded.cmp(total) >= 0 {
		return saleEntity.SaleStatusRefunded
	}
	return saleEntity.SaleStatusPartiallyRefunded
}

// MarkCancelled sets the order's sale to CANCELLED.
func (r *SQLSaleRepository) MarkCancelled(tenantID, orderID string) (bool, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	res, err := r.db.ExecContext(ctx, `UPDATE sales SET status = ? WHERE shopify_order_id = ?`, string(saleEntity.SaleStatusCancelled), orderID)
	if err != nil {
		return false, fmt.Errorf("failed to cancel sale: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to get rows affected: %w", err)
	}
	return n > 0, nil
}

// FindAllPaginatedWithBooking lists sales with sale-level lead and nested booking data.
func (r *SQLSaleRepository) FindAllPaginatedWithBooking(tenantID string, limit, offset int) ([]*saleEntity.SaleListItem, int, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	var count int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sales`).Scan(&count); err != nil {
		return nil, 0, fmt.Errorf("failed to count sales: %w", err)
	}

	query := `
		SELECT s.id, s.lead_id, s.booking_id, s.shopify_order_id, s.total_amount, s.status, s.products, s.appointment_intent, s.created_at,
		       sl.email AS sale_lead_email, sl.first_name AS sale_lead_first_name,
		       b.id AS b_id, b.resource_ids, b.lead_id AS b_lead_id, l.email, l.first_name,
		       b.start_time, b.end_time, b.status AS b_status, b.shopify_order_id AS b_shopify_order_id,
		       b.appointment_mode, b.google_event_id, b.google_meet_url, b.google_sync_status,
		       b.google_last_error, b.confirmation_email_sent, b.link_added_email_sent, b.created_at AS b_created_at
		FROM sales s
		LEFT JOIN leads sl ON s.lead_id = sl.id
		LEFT JOIN bookings b ON s.booking_id = b.id
		LEFT JOIN leads l ON b.lead_id = l.id
		ORDER BY s.created_at DESC
		LIMIT ? OFFSET ?`

	rows, err := r.db.QueryContext(ctx, query, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to query paginated sales: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			r.logger.System().Warn("Failed to close rows", "error", closeErr)
		}
	}()

	var sales []*saleEntity.SaleListItem
	for rows.Next() {
		item, err := scanSaleListItem(rows)
		if err != nil {
			return nil, 0, err
		}
		sales = append(sales, item)
	}

	if err = rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("row iteration error in paginated sales: %w", err)
	}

	return sales, count, nil
}

// GetMetrics calculates paid receipt aggregates for the Shopify dashboard.
func (r *SQLSaleRepository) GetMetrics(tenantID string, now time.Time) (*saleEntity.SaleMetrics, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	yearStart := time.Date(now.Year(), 1, 1, 0, 0, 0, 0, now.Location())
	metrics := &saleEntity.SaleMetrics{
		PaidOrderTotalMonth:       "0.00",
		PaidOrderTotalYear:        "0.00",
		PaidOrderTotalAllTime:     "0.00",
		AveragePaidOrderMonth:     "0.00",
		LocalPickupLineTotalMonth: "0.00",
		CurrencyCode:              "USD",
		ByCurrency:                []saleEntity.CurrencyTotals{},
	}

	countQuery := `
		SELECT
			COALESCE(SUM(CASE WHEN status IN ('PAID', 'PARTIALLY_REFUNDED') AND created_at >= ? THEN 1 ELSE 0 END), 0) AS paid_orders_month,
			COALESCE(SUM(CASE WHEN status IN ('PAID', 'PARTIALLY_REFUNDED') AND created_at >= ? THEN 1 ELSE 0 END), 0) AS paid_orders_year,
			COALESCE(SUM(CASE WHEN status IN ('PAID', 'PARTIALLY_REFUNDED') THEN 1 ELSE 0 END), 0) AS paid_orders_all_time,
			COALESCE(COUNT(DISTINCT CASE WHEN status IN ('PAID', 'PARTIALLY_REFUNDED') AND lead_id IS NOT NULL AND lead_id != '' THEN lead_id END), 0) AS unique_paying_customers,
			COALESCE(SUM(CASE WHEN status IN ('PAID', 'PARTIALLY_REFUNDED') AND created_at >= ? AND booking_id IS NOT NULL THEN 1 ELSE 0 END), 0) AS appointment_orders_month,
			COALESCE(SUM(CASE WHEN status IN ('PAID', 'PARTIALLY_REFUNDED') AND created_at >= ? AND booking_id IS NULL AND appointment_intent = 0 THEN 1 ELSE 0 END), 0) AS product_only_orders_month,
			COALESCE(SUM(CASE WHEN status IN ('PAID', 'PARTIALLY_REFUNDED') AND created_at >= ? AND booking_id IS NULL AND appointment_intent = 1 THEN 1 ELSE 0 END), 0) AS orphan_orders_month
		FROM sales`

	if err := r.db.QueryRowContext(ctx, countQuery, monthStart, yearStart, monthStart, monthStart, monthStart).Scan(
		&metrics.PaidOrdersMonth,
		&metrics.PaidOrdersYear,
		&metrics.PaidOrdersAllTime,
		&metrics.UniquePayingCustomers,
		&metrics.AppointmentOrdersMonth,
		&metrics.ProductOnlyOrdersMonth,
		&metrics.OrphanOrdersMonth,
	); err != nil {
		return nil, fmt.Errorf("failed to fetch sales count metrics: %w", err)
	}

	rows, err := r.db.QueryContext(ctx, `
		SELECT id, total_amount, refunded_amount, status, products, created_at
		FROM sales
		WHERE status IN ('PAID', 'PARTIALLY_REFUNDED')`)
	if err != nil {
		return nil, fmt.Errorf("failed to query sales totals for metrics: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			r.logger.System().Warn("Failed to close rows", "error", closeErr)
		}
	}()

	// Money is summed per currency in minor units; a sale with no currency on its lines
	// counts in the shop currency, chosen once every row is read.
	byCurrency := map[string]*currencySums{}
	var noCurrency []saleSums
	for rows.Next() {
		var id, totalAmount, refundedAmount, status, productsJSON string
		var createdAt time.Time
		if err := rows.Scan(&id, &totalAmount, &refundedAmount, &status, &productsJSON, &createdAt); err != nil {
			return nil, fmt.Errorf("failed to scan sale metrics row: %w", err)
		}
		// A partly refunded sale counts net of its refunds.
		if status != string(saleEntity.SaleStatusPartiallyRefunded) {
			refundedAmount = "0"
		}

		row, currency, err := saleRowSums(totalAmount, refundedAmount, productsJSON, createdAt, monthStart, yearStart)
		if err != nil {
			r.logger.System().Warn("Skipped a sale the metrics cannot read", "tenantId", tenantID, "saleId", id, "error", err)
			continue
		}
		if row.localPickup && row.month {
			metrics.LocalPickupOrdersMonth++
		}
		if currency == "" {
			noCurrency = append(noCurrency, row)
			continue
		}
		sums := byCurrency[currency]
		if sums == nil {
			sums = &currencySums{}
			byCurrency[currency] = sums
		}
		sums.add(row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("row iteration error in sale metrics: %w", err)
	}

	shop := shopCurrency(byCurrency)
	if shop == "" {
		if len(noCurrency) == 0 {
			return metrics, nil
		}
		shop = metrics.CurrencyCode
		byCurrency[shop] = &currencySums{}
	}
	for _, row := range noCurrency {
		byCurrency[shop].add(row)
	}

	main := byCurrency[shop]
	metrics.CurrencyCode = shop
	metrics.PaidOrderTotalMonth = main.month.format(main.scale)
	metrics.PaidOrderTotalYear = main.year.format(main.scale)
	metrics.PaidOrderTotalAllTime = main.allTime.format(main.scale)
	metrics.LocalPickupLineTotalMonth = main.pickupMonth.format(main.scale)
	metrics.AveragePaidOrderMonth = main.month.average(main.monthCount).format(main.scale)

	others := make([]string, 0, len(byCurrency))
	for currency := range byCurrency {
		if currency != shop {
			others = append(others, currency)
		}
	}
	sort.Strings(others)
	for _, currency := range others {
		sums := byCurrency[currency]
		metrics.ByCurrency = append(metrics.ByCurrency, saleEntity.CurrencyTotals{
			CurrencyCode:          currency,
			PaidOrderTotalMonth:   sums.month.format(sums.scale),
			PaidOrderTotalYear:    sums.year.format(sums.scale),
			PaidOrderTotalAllTime: sums.allTime.format(sums.scale),
		})
	}

	return metrics, nil
}

func scanSaleListItem(rows *sql.Rows) (*saleEntity.SaleListItem, error) {
	var item saleEntity.SaleListItem
	var saleLeadID sql.NullString
	var saleBookingID sql.NullString
	var saleStatus string
	var productsJSON string
	var appointmentIntent int
	var saleLeadEmail sql.NullString
	var saleLeadName sql.NullString

	var bID sql.NullString
	var bResourceIDs sql.NullString
	var bLeadID sql.NullString
	var bLeadEmail sql.NullString
	var bLeadName sql.NullString
	var bStartTime sql.NullTime
	var bEndTime sql.NullTime
	var bStatus sql.NullString
	var bShopifyOrderID sql.NullString
	var bAppointmentMode sql.NullString
	var bGoogleEventID sql.NullString
	var bGoogleMeetURL sql.NullString
	var bGoogleSyncStatus sql.NullString
	var bGoogleLastError sql.NullString
	var bConfirmationEmailSent sql.NullInt64
	var bLinkAddedEmailSent sql.NullInt64
	var bCreatedAt sql.NullTime

	if err := rows.Scan(
		&item.ID,
		&saleLeadID,
		&saleBookingID,
		&item.ShopifyOrderID,
		&item.TotalAmount,
		&saleStatus,
		&productsJSON,
		&appointmentIntent,
		&item.CreatedAt,
		&saleLeadEmail,
		&saleLeadName,
		&bID,
		&bResourceIDs,
		&bLeadID,
		&bLeadEmail,
		&bLeadName,
		&bStartTime,
		&bEndTime,
		&bStatus,
		&bShopifyOrderID,
		&bAppointmentMode,
		&bGoogleEventID,
		&bGoogleMeetURL,
		&bGoogleSyncStatus,
		&bGoogleLastError,
		&bConfirmationEmailSent,
		&bLinkAddedEmailSent,
		&bCreatedAt,
	); err != nil {
		return nil, fmt.Errorf("failed to scan paginated sale: %w", err)
	}

	if saleLeadID.Valid {
		item.LeadID = saleLeadID.String
	}
	if saleBookingID.Valid {
		item.BookingID = &saleBookingID.String
	}
	item.Status = saleEntity.SaleStatus(saleStatus)
	item.AppointmentIntent = appointmentIntent == 1
	if saleLeadEmail.Valid {
		item.LeadEmail = saleLeadEmail.String
	}
	if saleLeadName.Valid {
		item.LeadName = saleLeadName.String
	}
	if err := json.Unmarshal([]byte(productsJSON), &item.Products); err != nil {
		return nil, fmt.Errorf("failed to unmarshal sale products: %w", err)
	}

	if bID.Valid {
		b := &bookingEntity.Booking{
			ID: bID.String,
		}
		if bResourceIDs.Valid {
			if err := json.Unmarshal([]byte(bResourceIDs.String), &b.ResourceIDs); err != nil {
				return nil, fmt.Errorf("failed to unmarshal booking resource ids: %w", err)
			}
		}
		if bLeadID.Valid {
			b.LeadID = bLeadID.String
		}
		if bLeadEmail.Valid {
			b.LeadEmail = bLeadEmail.String
		}
		if bLeadName.Valid {
			b.LeadName = bLeadName.String
		}
		if bStartTime.Valid {
			b.StartTime = bStartTime.Time
		}
		if bEndTime.Valid {
			b.EndTime = bEndTime.Time
		}
		if bStatus.Valid {
			b.Status = bookingEntity.BookingStatus(bStatus.String)
		}
		if bShopifyOrderID.Valid {
			b.ShopifyOrderID = &bShopifyOrderID.String
		}
		if bAppointmentMode.Valid {
			b.AppointmentMode = bookingEntity.AppointmentMode(bAppointmentMode.String)
		}
		if bGoogleEventID.Valid {
			b.GoogleEventID = &bGoogleEventID.String
		}
		if bGoogleMeetURL.Valid {
			b.GoogleMeetURL = &bGoogleMeetURL.String
		}
		if bGoogleSyncStatus.Valid {
			b.GoogleSyncStatus = bookingEntity.GoogleSyncStatus(bGoogleSyncStatus.String)
		}
		if bGoogleLastError.Valid {
			b.GoogleLastError = &bGoogleLastError.String
		}
		if bConfirmationEmailSent.Valid {
			b.ConfirmationEmailSent = bConfirmationEmailSent.Int64 == 1
		}
		if bLinkAddedEmailSent.Valid {
			b.LinkAddedEmailSent = bLinkAddedEmailSent.Int64 == 1
		}
		if bCreatedAt.Valid {
			b.CreatedAt = bCreatedAt.Time
		}
		item.Booking = b
	}

	return &item, nil
}

func boolToSQLiteInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
