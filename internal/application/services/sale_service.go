// Package services provides business logic and orchestration for the application.
package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/booking"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/emailoutbox"
	saleEntity "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/sale"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// ShopifyPaidOrder captures the fields used from Shopify's orders/paid REST webhook.
// Ids are decoded into int64: Shopify ids pass 2^53, so never through float64.
type ShopifyPaidOrder struct {
	ID             int64                  `json:"id"`
	TotalPrice     string                 `json:"total_price"`
	Currency       string                 `json:"currency"`
	NoteAttributes []ShopifyNoteAttribute `json:"note_attributes"`
	LineItems      []ShopifyPaidOrderLine `json:"line_items"`
}

// ShopifyNoteAttribute is a cart/order attribute projected into a paid order.
type ShopifyNoteAttribute struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// ShopifyPaidOrderLine captures immutable checkout line data from Shopify.
type ShopifyPaidOrderLine struct {
	VariantID int64  `json:"variant_id"`
	Quantity  int    `json:"quantity"`
	Title     string `json:"title"`
	Price     string `json:"price"`
	PriceSet  struct {
		ShopMoney struct {
			CurrencyCode string `json:"currency_code"`
		} `json:"shop_money"`
	} `json:"price_set"`
}

// ShopifyRefund captures the fields used from Shopify's refunds/create webhook (the Refund
// resource).
type ShopifyRefund struct {
	ID           int64                      `json:"id"`
	OrderID      int64                      `json:"order_id"`
	Transactions []ShopifyRefundTransaction `json:"transactions"`
}

// ShopifyRefundTransaction is one transaction of a refund; Amount is a decimal string.
type ShopifyRefundTransaction struct {
	Kind   string `json:"kind"`
	Status string `json:"status"`
	Amount string `json:"amount"`
}

// ShopifyCancelledOrder captures the fields used from Shopify's orders/cancelled webhook
// (the Order resource).
type ShopifyCancelledOrder struct {
	ID              int64  `json:"id"`
	FinancialStatus string `json:"financial_status"`
}

// ErrSaleNotRecorded means a refund or cancellation arrived for an order whose sale is
// not recorded yet: its orders/paid may still be queued or retrying, so it is retried.
var ErrSaleNotRecorded = errors.New("no sale recorded for the order yet")

// SaleService orchestrates Shopify paid-order receipt persistence and listing.
type SaleService struct {
	resourceService *ResourceService
	bookingService  *BookingService
	emailWorker     *EmailWorker
	logger          *logging.ChanneledLogger
}

// NewSaleService creates a SaleService instance.
func NewSaleService(resourceService *ResourceService, bookingService *BookingService, emailWorker *EmailWorker, logger *logging.ChanneledLogger) *SaleService {
	return &SaleService{
		resourceService: resourceService,
		bookingService:  bookingService,
		emailWorker:     emailWorker,
		logger:          logger,
	}
}

// ProcessOrdersPaid records the paid order as a sale and confirms the booking its trace
// id attribute names, when the order's lines cover that booking. Every order is
// recorded, also one with no trace id, an unknown trace id or untracked lines; what
// cannot confirm a booking is reported to the admin, once per order. A nil error means
// the delivery is done; an error means it should be retried.
func (s *SaleService) ProcessOrdersPaid(tenantCtx *tenant.Context, order ShopifyPaidOrder) error {
	if order.ID <= 0 {
		return fmt.Errorf("%w: orders/paid without an order id", ErrWebhookPayload)
	}
	attrs := make(map[string]string, len(order.NoteAttributes))
	for _, attr := range order.NoteAttributes {
		attrs[attr.Name] = attr.Value
	}

	traceID := strings.TrimSpace(attrs["bookingId"])
	if traceID == "" {
		traceID = strings.TrimSpace(attrs["Trace ID"])
	}
	hasAppointmentIntent := attrs["Appointment Date"] != "" ||
		attrs["Appointment Time"] != "" ||
		attrs["Appointment Mode"] != ""
	orderID := strconv.FormatInt(order.ID, 10)

	var b *booking.Booking
	if traceID != "" {
		var err error
		b, err = tenantCtx.BookingRepo().FindByID(tenantCtx.TenantID, traceID)
		if err != nil {
			return fmt.Errorf("failed to retrieve booking for paid order: %w", err)
		}
	}

	leadID := strings.TrimSpace(attrs["leadId"])
	if leadID == "" && b != nil {
		leadID = b.LeadID
	}

	products, err := s.resourceService.GetByCategory(tenantCtx, "product")
	if err != nil {
		return fmt.Errorf("failed to load products for the paid order: %w", err)
	}
	lines := s.buildSaleProductLines(tenantCtx, products, order)

	var bookingID *string
	if b != nil {
		bookingID = &traceID
	}
	sale := &saleEntity.Sale{
		ID:                orderID,
		TraceID:           traceID,
		LeadID:            leadID,
		BookingID:         bookingID,
		ShopifyOrderID:    orderID,
		TotalAmount:       order.TotalPrice,
		Status:            saleEntity.SaleStatusPaid,
		Products:          lines,
		AppointmentIntent: hasAppointmentIntent,
	}
	// What the admin must know about the order is queued with its sale: both land or
	// neither does. The email's id is the order's, so a redelivery, a retry or the same
	// event through a second subscription adds none.
	var notice *emailoutbox.Message
	handled := b != nil && b.ShopifyOrderID != nil && *b.ShopifyOrderID == orderID // confirmed by this order before
	switch {
	case handled:
	case b == nil:
		if hasAppointmentIntent {
			notice = s.orphanedPaymentEmail(tenantCtx, traceID, orderID)
		}
	default:
		covered, err := s.bookingService.bookingPaidBy(tenantCtx, b.ResourceIDs, products, lines)
		if err != nil {
			return err
		}
		if !covered {
			s.logger.System().Warn("Paid order does not cover its booking; the booking was not confirmed", "tenantId", tenantCtx.TenantID, "traceId", traceID, "shopifyOrderId", orderID)
			notice = s.paymentReviewEmail(tenantCtx, traceID, orderID, "The order's items do not cover the booked services, so the booking was not confirmed. The hold will expire unless you confirm or rebook the customer.")
			handled = true
		} else if b.Status != booking.StatusPending && b.Status != booking.StatusInCheckout {
			s.logger.System().Warn("Paid order for a booking it cannot confirm", "tenantId", tenantCtx.TenantID, "traceId", traceID, "shopifyOrderId", orderID, "bookingStatus", b.Status)
			notice = s.paymentReviewEmail(tenantCtx, traceID, orderID, notConfirmableReason(b))
			handled = true
		}
	}

	var emails []*emailoutbox.Message
	if notice != nil {
		emails = append(emails, notice)
	}
	if err := tenantCtx.SaleRepo().UpsertByShopifyOrderID(tenantCtx.TenantID, sale, emails...); err != nil {
		return fmt.Errorf("failed to upsert paid sale: %w", err)
	}
	if notice != nil {
		s.emailWorker.Wake(tenantCtx.TenantID)
	}
	if b == nil || handled {
		return nil
	}

	err = s.bookingService.ConfirmPaidBooking(tenantCtx, traceID, orderID)
	switch {
	case errors.Is(err, ErrBookingNotConfirmable):
		// It changed after it was read.
		s.logger.System().Warn("Paid order for a booking it cannot confirm", "tenantId", tenantCtx.TenantID, "traceId", traceID, "shopifyOrderId", orderID)
		return s.queueNotice(tenantCtx, s.paymentReviewEmail(tenantCtx, traceID, orderID, "The booking is no longer waiting for payment, so this payment did not confirm it."))
	case errors.Is(err, ErrBookingNotFound):
		// The hold was removed after it was read: the same as an expired hold.
		return s.queueNotice(tenantCtx, s.orphanedPaymentEmail(tenantCtx, traceID, orderID))
	case err != nil:
		return fmt.Errorf("failed to confirm booking from paid order: %w", err)
	}
	return nil
}

// ProcessRefund records a refunds/create once, by refund id: the successful refund
// transactions are added to the sale's refunded total, the sale becomes
// PARTIALLY_REFUNDED or REFUNDED, and a full refund cancels the booking this order
// confirmed. A refund for an order with no sale yet returns ErrSaleNotRecorded, so the
// delivery is retried.
func (s *SaleService) ProcessRefund(tenantCtx *tenant.Context, refund ShopifyRefund) error {
	if refund.ID <= 0 || refund.OrderID <= 0 {
		return fmt.Errorf("%w: refunds/create without a refund or order id", ErrWebhookPayload)
	}
	var amounts []string
	for _, tx := range refund.Transactions {
		if tx.Kind == "refund" && tx.Status == "success" {
			amounts = append(amounts, tx.Amount)
		}
	}
	orderID := strconv.FormatInt(refund.OrderID, 10)
	sale, err := tenantCtx.SaleRepo().ApplyRefund(tenantCtx.TenantID, orderID, strconv.FormatInt(refund.ID, 10), amounts, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("failed to record refund: %w", err)
	}
	if sale == nil {
		return fmt.Errorf("%w: order %s", ErrSaleNotRecorded, orderID)
	}
	s.logger.System().Info("Shopify refund recorded", "tenantId", tenantCtx.TenantID, "shopifyOrderId", orderID, "status", sale.Status, "refunded", sale.RefundedAmount)
	if sale.Status == saleEntity.SaleStatusRefunded {
		return s.cancelOrderBooking(tenantCtx, sale)
	}
	return nil
}

// ProcessOrderCancelled marks the order's sale CANCELLED and cancels the booking this
// order confirmed. An order with no sale yet is retried only when its financial status
// says it was paid; an order that was never paid (voided, pending, authorized) has
// nothing to record.
func (s *SaleService) ProcessOrderCancelled(tenantCtx *tenant.Context, order ShopifyCancelledOrder) error {
	if order.ID <= 0 {
		return fmt.Errorf("%w: orders/cancelled without an order id", ErrWebhookPayload)
	}
	orderID := strconv.FormatInt(order.ID, 10)
	found, err := tenantCtx.SaleRepo().MarkCancelled(tenantCtx.TenantID, orderID)
	if err != nil {
		return err
	}
	if !found {
		switch order.FinancialStatus {
		case "paid", "partially_refunded", "refunded":
			return fmt.Errorf("%w: order %s", ErrSaleNotRecorded, orderID)
		}
		s.logger.System().Debug("Cancelled Shopify order was never paid; nothing to record", "tenantId", tenantCtx.TenantID, "shopifyOrderId", orderID, "financialStatus", order.FinancialStatus)
		return nil
	}
	s.logger.System().Info("Shopify order cancelled", "tenantId", tenantCtx.TenantID, "shopifyOrderId", orderID)
	sale, err := tenantCtx.SaleRepo().FindByShopifyOrderID(tenantCtx.TenantID, orderID)
	if err != nil {
		return err
	}
	if sale == nil {
		return nil
	}
	return s.cancelOrderBooking(tenantCtx, sale)
}

// cancelOrderBooking cancels the sale's booking when this order confirmed it.
func (s *SaleService) cancelOrderBooking(tenantCtx *tenant.Context, sale *saleEntity.Sale) error {
	if sale.BookingID == nil || *sale.BookingID == "" {
		return nil
	}
	if _, err := s.bookingService.CancelOrderBooking(tenantCtx, *sale.BookingID, sale.ShopifyOrderID); err != nil {
		return fmt.Errorf("failed to cancel the order's booking: %w", err)
	}
	return nil
}

// notConfirmableReason says why a paid order left its booking as it was.
func notConfirmableReason(b *booking.Booking) string {
	if b.Status == booking.StatusConfirmed && b.ShopifyOrderID != nil {
		return fmt.Sprintf("The booking is already confirmed by order %s, so this payment did not confirm it.", *b.ShopifyOrderID)
	}
	if b.Status == booking.StatusCancelled {
		return "The booking was cancelled before this payment was processed, so it was not confirmed again."
	}
	return "The booking is no longer waiting for payment, so this payment did not confirm it."
}

// List returns the paginated sales list with computed dashboard tags.
func (s *SaleService) List(tenantCtx *tenant.Context, limit, offset int) ([]*saleEntity.SaleListItem, int, error) {
	items, totalCount, err := tenantCtx.SaleRepo().FindAllPaginatedWithBooking(tenantCtx.TenantID, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list sales: %w", err)
	}

	for _, item := range items {
		item.Tags = buildSaleTags(item)
	}

	return items, totalCount, nil
}

// GetMetrics calculates paid Shopify receipt aggregates for the dashboard.
func (s *SaleService) GetMetrics(tenantCtx *tenant.Context) (*saleEntity.SaleMetrics, error) {
	repo := tenantCtx.SaleRepo()
	now := time.Now().UTC()

	metrics, err := repo.GetMetrics(tenantCtx.TenantID, now)
	if err != nil {
		return nil, fmt.Errorf("failed to calculate sale metrics: %w", err)
	}

	return metrics, nil
}

// buildSaleProductLines maps each paid line to the imported product that has its variant.
// The products are read once per order by the caller. A product whose shopifyData cannot
// be read is skipped with one Warn; a line no product has is kept with an empty
// resourceId, so the sale is recorded either way.
func (s *SaleService) buildSaleProductLines(tenantCtx *tenant.Context, products []*content.ResourceNode, order ShopifyPaidOrder) []saleEntity.SaleProductLine {
	type parsedProduct struct {
		node *content.ResourceNode
		data map[string]any
	}
	parsed := make([]parsedProduct, 0, len(products))
	for _, product := range products {
		if product == nil {
			continue
		}
		data, err := parseShopifyData(product)
		if err != nil {
			s.logger.System().Warn("Skipped a product whose Shopify data cannot be read", "tenantId", tenantCtx.TenantID, "resourceId", product.ID, "error", err)
			continue
		}
		parsed = append(parsed, parsedProduct{node: product, data: data})
	}

	lines := make([]saleEntity.SaleProductLine, 0, len(order.LineItems))
	for _, item := range order.LineItems {
		variantGID := fmt.Sprintf("gid://shopify/ProductVariant/%d", item.VariantID)
		currencyCode := strings.TrimSpace(item.PriceSet.ShopMoney.CurrencyCode)
		if currencyCode == "" {
			currencyCode = strings.TrimSpace(order.Currency)
		}
		line := saleEntity.SaleProductLine{
			VariantID:    variantGID,
			Quantity:     item.Quantity,
			Title:        item.Title,
			Price:        item.Price,
			CurrencyCode: currencyCode,
		}
		numericID := strconv.FormatInt(item.VariantID, 10)
		for _, product := range parsed {
			if !shopifyDataHasVariant(product.data, variantGID, numericID) {
				continue
			}
			line.ResourceID = product.node.ID
			line.GID, _ = product.node.OptionsPayload["gid"].(string)
			line.IsLocalPickup = isPickupVariant(product.data, variantGID, numericID)
			break
		}
		lines = append(lines, line)
	}
	return lines
}

func parseShopifyData(product *content.ResourceNode) (map[string]any, error) {
	raw, ok := product.OptionsPayload["shopifyData"].(string)
	if !ok || strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("product resource %s missing shopifyData", product.ID)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, fmt.Errorf("failed to parse shopifyData for resource %s: %w", product.ID, err)
	}
	return parsed, nil
}

// variantMatches reports whether a stored variant id is the paid variant: the same GID,
// or a last path segment equal to the numeric id. A suffix is not enough (variant 123 is
// not …/9123).
func variantMatches(id, variantGID, numericID string) bool {
	if id == variantGID {
		return true
	}
	if i := strings.LastIndex(id, "/"); i >= 0 {
		return id[i+1:] == numericID
	}
	return id == numericID
}

func shopifyDataHasVariant(parsed map[string]any, variantGID, numericID string) bool {
	for _, variant := range toMapSlice(parsed["variants"]) {
		id, _ := variant["id"].(string)
		if variantMatches(id, variantGID, numericID) {
			return true
		}
	}
	return false
}

func isPickupVariant(parsed map[string]any, variantGID, numericID string) bool {
	for _, variant := range toMapSlice(parsed["variants"]) {
		id, _ := variant["id"].(string)
		if !variantMatches(id, variantGID, numericID) {
			continue
		}
		for _, option := range toMapSlice(variant["selectedOptions"]) {
			name, _ := option["name"].(string)
			value, _ := option["value"].(string)
			if name == "Mode" && value == "Pickup" {
				return true
			}
		}
	}
	return false
}

func buildSaleTags(item *saleEntity.SaleListItem) []string {
	tags := make([]string, 0, 3)
	for _, product := range item.Products {
		if product.IsLocalPickup {
			tags = append(tags, "local-pickup")
			break
		}
	}
	if item.AppointmentIntent && item.BookingID == nil {
		tags = append(tags, "orphan")
	}
	if item.Booking != nil {
		mode := strings.ToLower(string(item.Booking.AppointmentMode))
		mode = strings.ReplaceAll(mode, "_", "-")
		if mode != "" {
			tags = append(tags, mode)
		}
	}
	return tags
}

// orderNotice is the one email that tells the admin about a paid order; nil when the tenant
// has no admin email.
func (s *SaleService) orderNotice(tenantCtx *tenant.Context, orderID, templateName string, data map[string]any) *emailoutbox.Message {
	if s.emailWorker == nil || tenantCtx.Config.BrandConfig == nil || tenantCtx.Config.BrandConfig.AdminEmail == "" {
		return nil
	}
	message := s.emailWorker.Message(EmailJob{
		To:           []string{tenantCtx.Config.BrandConfig.AdminEmail},
		Category:     "shopify",
		TemplateName: templateName,
		Data:         data,
	})
	message.ID = "paid-order-" + orderID
	return message
}

// paymentReviewEmail tells the admin a paid order did not confirm its booking, and why.
func (s *SaleService) paymentReviewEmail(tenantCtx *tenant.Context, traceID, orderID, reason string) *emailoutbox.Message {
	return s.orderNotice(tenantCtx, orderID, "payment-review", map[string]any{
		"TraceID":        traceID,
		"ShopifyOrderID": orderID,
		"Reason":         reason,
	})
}

func (s *SaleService) orphanedPaymentEmail(tenantCtx *tenant.Context, traceID, orderID string) *emailoutbox.Message {
	s.logger.System().Error("ORPHANED PAYMENT: User paid for an expired booking hold", "traceId", traceID, "shopifyOrderId", orderID)
	return s.orderNotice(tenantCtx, orderID, "orphaned-payment", map[string]any{
		"TraceID":        traceID,
		"ShopifyOrderID": orderID,
	})
}

// queueNotice queues a notice on its own. Its error makes the webhook worker try again.
func (s *SaleService) queueNotice(tenantCtx *tenant.Context, notice *emailoutbox.Message) error {
	if notice == nil {
		return nil
	}
	if err := tenantCtx.EmailOutboxRepo().Create(tenantCtx.TenantID, notice); err != nil {
		return fmt.Errorf("failed to queue the notice of the paid order: %w", err)
	}
	s.emailWorker.Wake(tenantCtx.TenantID)
	return nil
}

// enqueueAdminEmail queues a shopify-category email to the tenant's admin, when there is
// one, and logs a failure to queue it.
func (s *SaleService) enqueueAdminEmail(tenantCtx *tenant.Context, templateName string, data map[string]any) {
	if s.emailWorker == nil || tenantCtx.Config.BrandConfig == nil || tenantCtx.Config.BrandConfig.AdminEmail == "" {
		return
	}
	if err := s.emailWorker.Enqueue(tenantCtx, EmailJob{
		To:           []string{tenantCtx.Config.BrandConfig.AdminEmail},
		Category:     "shopify",
		TemplateName: templateName,
		Data:         data,
	}); err != nil {
		s.logger.System().Error("Failed to queue admin email", "tenantId", tenantCtx.TenantID, "template", templateName, "error", err)
	}
}
