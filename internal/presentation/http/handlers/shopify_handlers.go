// Package handlers provides HTTP handlers for the presentation layer.
package handlers

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/shopifywebhook"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// CreateCheckoutRequest handles cart lines, attributes, and user identity.
type CreateCheckoutRequest struct {
	Lines      []services.CartLineInput  `json:"lines"`
	Attributes []services.AttributeInput `json:"attributes"`
	Email      string                    `json:"email"`
}

// ShopifyHandlers provides endpoints for Shopify integration.
type ShopifyHandlers struct {
	shopifyService *services.ShopifyService
	saleService    *services.SaleService
	webhookWorker  *services.ShopifyWebhookWorker
	logger         *logging.ChanneledLogger
}

// NewShopifyHandlers creates a new instance of ShopifyHandlers.
func NewShopifyHandlers(
	shopifyService *services.ShopifyService,
	saleService *services.SaleService,
	webhookWorker *services.ShopifyWebhookWorker,
	logger *logging.ChanneledLogger,
) *ShopifyHandlers {
	return &ShopifyHandlers{
		shopifyService: shopifyService,
		saleService:    saleService,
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

	checkoutURL, err := h.shopifyService.CreateCart(tenantCtx, req.Lines, req.Attributes, req.Email)
	if err != nil {
		// The detail (Shopify's own error body) stays in the log; the buyer gets a
		// generic answer.
		h.logger.System().Warn("Failed to create shopify checkout", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusBadGateway, gin.H{"error": "checkout unavailable"})
		return
	}

	// The checkout URL carries the cart key, so it is not logged.
	h.logger.System().Info("Shopify checkout created", "tenantId", tenantCtx.TenantID)
	c.JSON(http.StatusOK, gin.H{"checkoutUrl": checkoutURL})
}
