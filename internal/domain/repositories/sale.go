// Package repositories defines repository interfaces for domain entities.
package repositories

import (
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/emailoutbox"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/sale"
)

// SaleRepository defines persistence operations for Shopify receipt logs.
type SaleRepository interface {
	// UpsertByShopifyOrderID creates or refreshes the order's sale and queues the emails in
	// the same transaction.
	UpsertByShopifyOrderID(tenantID string, s *sale.Sale, emails ...*emailoutbox.Message) error
	// FindByBookingID returns the newest sale linked to the booking, or nil.
	FindByBookingID(tenantID, bookingID string) (*sale.Sale, error)
	// FindByShopifyOrderID returns the sale of the order, or nil.
	FindByShopifyOrderID(tenantID, orderID string) (*sale.Sale, error)
	// ApplyRefund records a Shopify refund of the order once, by refund id (its amount is
	// the sum of amounts), recomputes the
	// sale's refunded total from its recorded refunds and sets its status: REFUNDED once
	// the refunds reach the total, PARTIALLY_REFUNDED before that, unchanged while
	// nothing is refunded or once CANCELLED. It returns the sale as stored, or nil when
	// the order has no sale.
	ApplyRefund(tenantID, orderID, refundID string, amounts []string, now time.Time) (*sale.Sale, error)
	// MarkCancelled sets the order's sale to CANCELLED, reporting false when the order
	// has no sale.
	MarkCancelled(tenantID, orderID string) (bool, error)
	FindAllPaginatedWithBooking(tenantID string, limit, offset int) ([]*sale.SaleListItem, int, error)
	GetMetrics(tenantID string, now time.Time) (*sale.SaleMetrics, error)
}
