// Package handlers provides HTTP handlers for the presentation layer.
package handlers

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/booking"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/shopifywebhook"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// CreateCheckoutRequest handles cart lines, attributes, and user identity. TraceID and
// HoldSecret name and prove the booking hold a cart with bookable items pays for.
type CreateCheckoutRequest struct {
	Lines      []services.CartLineInput  `json:"lines"`
	Attributes []services.AttributeInput `json:"attributes"`
	Email      string                    `json:"email"`
	TraceID    string                    `json:"traceId"`
	HoldSecret string                    `json:"holdSecret"`
}

// serverCartAttributes are the cart attributes only the server writes: the booking the
// order pays for and the buyer's lead, each from verified proof.
var serverCartAttributes = map[string]bool{"bookingId": true, "Trace ID": true, "leadId": true}

// ShopifyHandlers provides endpoints for Shopify integration.
type ShopifyHandlers struct {
	shopifyService *services.ShopifyService
	saleService    *services.SaleService
	bookingService *services.BookingService
	webhookWorker  *services.ShopifyWebhookWorker
	logger         *logging.ChanneledLogger
}

// NewShopifyHandlers creates a new instance of ShopifyHandlers.
func NewShopifyHandlers(
	shopifyService *services.ShopifyService,
	saleService *services.SaleService,
	bookingService *services.BookingService,
	webhookWorker *services.ShopifyWebhookWorker,
	logger *logging.ChanneledLogger,
) *ShopifyHandlers {
	return &ShopifyHandlers{
		shopifyService: shopifyService,
		saleService:    saleService,
		bookingService: bookingService,
		webhookWorker:  webhookWorker,
		logger:         logger,
	}
}

// HandleGetProducts proxies the request to Shopify GraphQL via the backend service.
// This endpoint supports search and cursor pagination for dynamic discovery.
func (h *ShopifyHandlers) HandleGetProducts(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		h.logger.System().Error("PRODUCTS ABORT: No tenant context found", "path", c.Request.URL.Path)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()

	queryStr := c.Query("q")
	var cursor *string
	if cVal := c.Query("cursor"); cVal != "" {
		cursor = &cVal
	}

	h.logger.System().Debug("Handling Shopify get products request", "tenantId", tenantCtx.TenantID, "query", queryStr)

	result, err := h.shopifyService.FetchProducts(tenantCtx, queryStr, cursor)
	if err != nil {
		h.logger.System().Error("Failed to fetch Shopify products", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, result)

	h.logger.System().Info("Shopify products fetched successfully", "duration", time.Since(start))
}

// HandleWebhook records a Shopify delivery for the Shopify webhook worker and answers at
// once. The body is verified before anything is read from it or stored, and is never
// parsed here: a signed delivery is always answered 200, also a duplicate or one the
// worker cannot process. Only a failure to record it answers 500, the one case where
// Shopify's retry helps.
func (h *ShopifyHandlers) HandleWebhook(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		h.logger.System().Error("Failed to read webhook body", "error", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to read request body"})
		return
	}

	signature := c.GetHeader("X-Shopify-Hmac-Sha256")
	if !h.shopifyService.VerifySignature(tenantCtx, body, signature) {
		h.logger.System().Warn("Invalid Shopify webhook signature", "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid signature"})
		return
	}

	topic := c.GetHeader("X-Shopify-Topic")
	webhookID := c.GetHeader("X-Shopify-Webhook-Id")
	if webhookID == "" {
		webhookID = webhookBodyKey(topic, body)
	}
	now := time.Now().UTC()
	delivery := &shopifywebhook.Delivery{
		WebhookID:   webhookID,
		Topic:       topic,
		EventID:     c.GetHeader("X-Shopify-Event-Id"),
		ShopDomain:  c.GetHeader("X-Shopify-Shop-Domain"),
		TriggeredAt: c.GetHeader("X-Shopify-Triggered-At"),
		Body:        string(body),
		Status:      shopifywebhook.StatusPending,
		NextRunAt:   now,
		ReceivedAt:  now,
		UpdatedAt:   now,
	}

	inserted, err := h.webhookWorker.Record(tenantCtx, delivery)
	if err != nil {
		h.logger.System().Error("Failed to record Shopify webhook", "tenantId", tenantCtx.TenantID, "topic", topic, "webhookId", webhookID, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to record webhook"})
		return
	}
	if inserted {
		h.logger.System().Info("Shopify webhook recorded", "tenantId", tenantCtx.TenantID, "topic", topic, "webhookId", webhookID)
	} else {
		h.logger.System().Info("Duplicate Shopify webhook ignored", "tenantId", tenantCtx.TenantID, "topic", topic, "webhookId", webhookID)
	}
	c.Status(http.StatusOK)
}

// webhookBodyKey is the key of a delivery without X-Shopify-Webhook-Id: "sha256:" and the
// hex SHA-256 of its topic and body.
func webhookBodyKey(topic string, body []byte) string {
	sum := sha256.New()
	sum.Write([]byte(topic))
	sum.Write([]byte{0})
	sum.Write(body)
	return "sha256:" + hex.EncodeToString(sum.Sum(nil))
}

// HandleCreateCheckout creates a new Shopify cart/checkout via the service.
func (h *ShopifyHandlers) HandleCreateCheckout(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		h.logger.System().Error("CHECKOUT ABORT: No tenant context found", "path", c.Request.URL.Path)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	var req CreateCheckoutRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		h.logger.System().Warn("Invalid checkout request body", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}

	if len(req.Lines) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "cart is empty"})
		return
	}

	// The buyer's own bookingId, Trace ID and leadId attributes are dropped; the server
	// writes them from the proven hold and the lead's profile token.
	attributes := make([]services.AttributeInput, 0, len(req.Attributes)+2)
	for _, attr := range req.Attributes {
		if !serverCartAttributes[attr.Key] {
			attributes = append(attributes, attr)
		}
	}

	if req.TraceID != "" {
		if !booking.ValidTraceID(req.TraceID) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid traceId"})
			return
		}
		if err := h.bookingService.CheckCheckoutHold(tenantCtx, req.TraceID, req.HoldSecret, time.Now().UTC()); err != nil {
			switch {
			case errors.Is(err, services.ErrHoldSecretMismatch):
				c.JSON(http.StatusForbidden, gin.H{"error": "This booking could not be checked out. Please choose a time again."})
			case errors.Is(err, services.ErrBookingNotFound), errors.Is(err, services.ErrHoldExpired), errors.Is(err, services.ErrBookingNotPending):
				c.JSON(http.StatusConflict, gin.H{"error": "This time is no longer held. Please choose a time again."})
			default:
				h.logger.System().Error("Failed to check the checkout hold", "error", err, "traceId", req.TraceID, "tenantId", tenantCtx.TenantID)
				c.JSON(http.StatusInternalServerError, gin.H{"error": "checkout unavailable"})
			}
			return
		}
		attributes = append(attributes, services.AttributeInput{Key: "bookingId", Value: req.TraceID})
	}

	// A missing or expired token leaves the lead off; the buyer can still pay.
	if bearer := c.GetHeader("Authorization"); strings.HasPrefix(bearer, "Bearer ") {
		if leadID, err := security.LeadIDFromProfileToken(strings.TrimSpace(strings.TrimPrefix(bearer, "Bearer ")), tenantCtx.Config.JWTSecret); err == nil && leadID != "" {
			attributes = append(attributes, services.AttributeInput{Key: "leadId", Value: leadID})
		}
	}

	checkoutURL, err := h.shopifyService.CreateCart(tenantCtx, req.Lines, attributes, req.Email)
	if err != nil {
		// The detail (Shopify's own error body) stays in the log; the buyer gets a
		// generic answer.
		h.logger.System().Warn("Failed to create shopify checkout", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusBadGateway, gin.H{"error": "checkout unavailable"})
		return
	}

	if req.TraceID != "" {
		// The hold now belongs to the checkout: the buyer cannot release it, and it is
		// kept until the payment confirms it or CheckoutHoldTimeout passes.
		moved, err := h.bookingService.MoveHoldToCheckout(tenantCtx, req.TraceID)
		if err != nil {
			h.logger.System().Error("Failed to move the hold to checkout", "error", err, "traceId", req.TraceID, "tenantId", tenantCtx.TenantID)
		} else if moved {
			h.logger.System().Info("Booking hold moved to checkout", "traceId", req.TraceID, "tenantId", tenantCtx.TenantID)
		}
	}

	// The checkout URL carries the cart key, so it is not logged.
	h.logger.System().Info("Shopify checkout created", "tenantId", tenantCtx.TenantID)
	c.JSON(http.StatusOK, gin.H{"checkoutUrl": checkoutURL})
}
