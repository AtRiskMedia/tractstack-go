// Package services provides business logic and orchestration for the application.
package services

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/microcosm-cc/bluemonday"
	"golang.org/x/sync/singleflight"
)

// CartLineInput handles a single product action
type CartLineInput struct {
	MerchandiseID string           `json:"merchandiseId"`
	Quantity      int              `json:"quantity"`
	Attributes    []AttributeInput `json:"attributes,omitempty"`
}

// AttributeInput represents a custom key-value pair attached to the cart.
type AttributeInput struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// ShopifyService handles communication with Shopify APIs and webhook verification.
type ShopifyService struct {
	logger          *logging.ChanneledLogger
	tenantManager   *tenant.Manager
	resourceService *ResourceService
	requestGroup    singleflight.Group
	// productLocks holds one *sync.Mutex per "tenantID|gid": the webhook worker and the
	// reconcile worker never sync the same product at the same time.
	productLocks sync.Map
}

// shopifyErrorBodyLimit caps how much of a failed Storefront response an error carries.
const shopifyErrorBodyLimit = 512

// shopifyNodesBatch is the most ids one Storefront nodes query takes.
const shopifyNodesBatch = 250

// ErrShopifySyncHeld means Shopify returned no product for tracked products in a way
// that looks like a misconfiguration (the channel carries no products, or most tracked
// products vanished at once), so none of them was marked.
var ErrShopifySyncHeld = errors.New("shopify sync held")

// shopifyProductNodesQuery reads tracked products by gid. The answer has one entry per
// id, in order, null for an id the storefront cannot access.
const shopifyProductNodesQuery = `
        query ($ids: [ID!]!) {
          nodes(ids: $ids) {
            ... on Product {
              id
              title
              handle
              description
              vendor
              tags
              options {
                name
                values
              }
              images(first: 20) {
                edges {
                  node {
                    url
                    altText
                  }
                }
              }
              variants(first: 250) {
                edges {
                  node {
                    id
                    title
                    price {
                      amount
                      currencyCode
                    }
                    image {
                      url
                    }
                    compareAtPrice {
                      amount
                      currencyCode
                    }
                    sku
                    availableForSale
                    requiresShipping
                    selectedOptions {
                      name
                      value
                    }
                  }
                }
              }
            }
          }
        }
    `

// shopifyChannelCanaryQuery asks whether the token's channel carries any product at all.
const shopifyChannelCanaryQuery = `query { products(first: 1) { edges { node { id } } } }`

type shopifyVariantImagePayload struct {
	FileID    string `json:"fileId,omitempty"`
	SourceURL string `json:"sourceUrl,omitempty"`
}

// NewShopifyService creates a new Shopify service instance.
func NewShopifyService(logger *logging.ChanneledLogger, tenantManager *tenant.Manager, resourceService *ResourceService) *ShopifyService {
	return &ShopifyService{
		logger:          logger,
		tenantManager:   tenantManager,
		resourceService: resourceService,
	}
}

// VerifySignature validates the Shopify webhook HMAC signature.
func (s *ShopifyService) VerifySignature(tenantCtx *tenant.Context, body []byte, signature string) bool {
	secret := tenantCtx.Config.ShopifyAPISecret
	if secret == "" {
		s.logger.System().Warn("Shopify API Secret not configured for tenant", "tenantId", tenantCtx.TenantID)
		return false
	}

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	expectedMAC := mac.Sum(nil)
	expectedSignature := base64.StdEncoding.EncodeToString(expectedMAC)

	return hmac.Equal([]byte(signature), []byte(expectedSignature))
}

// ParseWebhook extracts the Shopify Global ID (GID) from a raw webhook payload. Numbers
// are read as written: Shopify ids may pass 2^53, so never through float64.
func (s *ShopifyService) ParseWebhook(body []byte) (string, error) {
	var rawData map[string]any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&rawData); err != nil {
		return "", fmt.Errorf("failed to unmarshal webhook body: %w", err)
	}

	var idStr string
	if v, ok := rawData["id"].(json.Number); ok {
		idStr = v.String()
	} else if v, ok := rawData["id"].(string); ok {
		idStr = v
	}

	if idStr == "" {
		return "", fmt.Errorf("missing 'id' in webhook payload")
	}

	gid := idStr
	if !strings.HasPrefix(idStr, "gid://") {
		gid = fmt.Sprintf("gid://shopify/Product/%s", idStr)
	}

	return gid, nil
}

// FetchProducts queries the Shopify Storefront API via GraphQL.
// It uses ephemeral caching and singleflight to prevent cross-search data leakage and memory exhaustion.
func (s *ShopifyService) FetchProducts(tenantCtx *tenant.Context, queryStr string, cursor *string) (map[string]any, error) {
	cursorStr := ""
	if cursor != nil {
		cursorStr = *cursor
	}
	cacheKey := fmt.Sprintf("shopify_fetch_%s_q:%s_c:%s", tenantCtx.TenantID, queryStr, cursorStr)

	if cached, found := tenantCtx.CacheManager.GetGeneric(tenantCtx.TenantID, cacheKey); found {
		if result, ok := cached.(map[string]any); ok {
			return result, nil
		}
	}

	v, err, _ := s.requestGroup.Do(cacheKey, func() (any, error) {
		queryTemplate := `
        query ($cursor: String, $query: String) {
          products(first: 25, after: $cursor, query: $query) {
            pageInfo {
              hasNextPage
              endCursor
            }
            edges {
              node {
                id
                title
                handle
                description
                vendor
                tags
                options {
                  name
                  values
                }
                images(first: 20) {
                  edges {
                    node {
                      url
                      altText
                    }
                  }
                }
                variants(first: 250) {
                  edges {
                    node {
                      id
                      title
                      price {
                        amount
                        currencyCode
                      }
                      image {
                        url
                      }
                      compareAtPrice {
                        amount
                        currencyCode
                      }
                      sku
                      availableForSale
                      requiresShipping
                      selectedOptions {
                        name
                        value
                      }
                    }
                  }
                }
              }
            }
          }
        }
    `

		variables := map[string]any{}
		if queryStr != "" {
			variables["query"] = "title:" + queryStr + "*"
		}
		if cursor != nil {
			variables["cursor"] = *cursor
		}

		var result struct {
			Data struct {
				Products struct {
					PageInfo map[string]any `json:"pageInfo"`
					Edges    []any          `json:"edges"`
				} `json:"products"`
			} `json:"data"`
		}
		// The shared fetch serves every waiting caller, so no one caller's request cancels it.
		if err := s.shopifyStorefrontQuery(context.Background(), tenantCtx, queryTemplate, variables, &result.Data); err != nil {
			return nil, err
		}

		finalProducts := make([]map[string]any, 0, len(result.Data.Products.Edges))
		for _, e := range result.Data.Products.Edges {
			edge, ok := e.(map[string]any)
			if !ok {
				continue
			}
			node, ok := edge["node"].(map[string]any)
			if !ok {
				continue
			}

			if imgs, ok := node["images"].(map[string]any); ok {
				if iEdges, ok := imgs["edges"].([]any); ok {
					flatImages := make([]map[string]any, 0)
					for _, ie := range iEdges {
						if iEdge, ok := ie.(map[string]any); ok {
							if iNode, ok := iEdge["node"].(map[string]any); ok {
								flatImages = append(flatImages, iNode)
							}
						}
					}
					node["images"] = flatImages
				}
			}

			if vars, ok := node["variants"].(map[string]any); ok {
				if vEdges, ok := vars["edges"].([]any); ok {
					flatVariants := make([]map[string]any, 0)
					for _, ve := range vEdges {
						if vEdge, ok := ve.(map[string]any); ok {
							if vNode, ok := vEdge["node"].(map[string]any); ok {
								flatVariants = append(flatVariants, vNode)
							}
						}
					}
					node["variants"] = flatVariants
				}
			}

			finalProducts = append(finalProducts, node)
		}

		responseEnvelope := map[string]any{
			"products": finalProducts,
			"pageInfo": result.Data.Products.PageInfo,
		}

		tenantCtx.CacheManager.SetGenericWithTTL(tenantCtx.TenantID, cacheKey, responseEnvelope, 60*time.Second)
		return responseEnvelope, nil
	})

	if err != nil {
		return nil, err
	}

	return v.(map[string]any), nil
}

// shopifyStorefrontQuery posts one GraphQL query to the tenant's Storefront API and
// decodes its data into out. An HTTP status other than 200 (with at most
// shopifyErrorBodyLimit bytes of the body), a body that is not JSON, GraphQL errors
// (throttling included) and an answer without data are errors. The token is never in
// an error.
func (s *ShopifyService) shopifyStorefrontQuery(ctx context.Context, tenantCtx *tenant.Context, query string, variables map[string]any, out any) error {
	token := tenantCtx.Config.ShopifyStorefrontToken
	domain := tenantCtx.Config.ShopifyStoreDomain
	apiVersion := tenantCtx.Config.ShopifyAPIVersion
	if token == "" || domain == "" || apiVersion == "" {
		return fmt.Errorf("shopify credentials or api version missing for tenant %s", tenantCtx.TenantID)
	}

	cleanDomain := strings.TrimSuffix(domain, "/")
	if !strings.HasPrefix(cleanDomain, "http") {
		cleanDomain = "https://" + cleanDomain
	}
	url := fmt.Sprintf("%s/api/%s/graphql.json", cleanDomain, apiVersion)

	if variables == nil {
		variables = map[string]any{}
	}
	body, err := json.Marshal(map[string]any{"query": query, "variables": variables})
	if err != nil {
		return fmt.Errorf("failed to encode shopify request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("failed to create shopify request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Shopify-Storefront-Private-Token", token)

	client := &http.Client{Timeout: config.ShopifyRequestTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("shopify request failed: %w", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			s.logger.System().Warn("Failed to close Shopify response body", "error", closeErr)
		}
	}()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, shopifyErrorBodyLimit))
		return fmt.Errorf("shopify api error: %s %s", resp.Status, string(b))
	}

	var envelope struct {
		Data   json.RawMessage `json:"data"`
		Errors []any           `json:"errors"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		return fmt.Errorf("failed to decode shopify response: %w", err)
	}
	if len(envelope.Errors) > 0 {
		return fmt.Errorf("graphql errors: %v", envelope.Errors)
	}
	if len(envelope.Data) == 0 || string(envelope.Data) == "null" {
		return fmt.Errorf("shopify response has no data")
	}
	if err := json.Unmarshal(envelope.Data, out); err != nil {
		return fmt.Errorf("failed to decode shopify data: %w", err)
	}
	return nil
}

// fetchProductNodes reads the products for ids, one entry per id in order (nil for an
// id Shopify returned null for). An answer whose length differs from the ids is an error.
func (s *ShopifyService) fetchProductNodes(ctx context.Context, tenantCtx *tenant.Context, ids []string) ([]any, error) {
	var data struct {
		Nodes []any `json:"nodes"`
	}
	if err := s.shopifyStorefrontQuery(ctx, tenantCtx, shopifyProductNodesQuery, map[string]any{"ids": ids}, &data); err != nil {
		return nil, err
	}
	if len(data.Nodes) != len(ids) {
		return nil, fmt.Errorf("shopify returned %d nodes for %d ids", len(data.Nodes), len(ids))
	}
	return data.Nodes, nil
}

// channelHasProducts reports whether the token's channel carries any product. Zero
// means the channel, not the products, is wrong: a missing product is then not marked.
// Its own failure is an error, never "empty".
func (s *ShopifyService) channelHasProducts(ctx context.Context, tenantCtx *tenant.Context) (bool, error) {
	var data struct {
		Products struct {
			Edges []any `json:"edges"`
		} `json:"products"`
	}
	if err := s.shopifyStorefrontQuery(ctx, tenantCtx, shopifyChannelCanaryQuery, nil, &data); err != nil {
		return false, fmt.Errorf("shopify channel check failed: %w", err)
	}
	return len(data.Products.Edges) > 0, nil
}

// lockProduct serialises work on one tenant's product. It returns the unlock.
func (s *ShopifyService) lockProduct(tenantID, gid string) func() {
	lock, _ := s.productLocks.LoadOrStore(tenantID+"|"+gid, &sync.Mutex{})
	mu := lock.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// ReconcileAll syncs every tracked product (a product row with a gid, except those
// Shopify deleted, which never come back) in two phases. It first fetches every chunk;
// then, when any product is missing, it holds the marks if the channel carries no
// product at all or more than half of the tracked products (and more than 2) are
// missing; then it applies the updates, and the unavailable marks unless held. It
// returns the tracked, updated and marked counts. A failed query, a failed product, a
// failed channel check and a held pass are errors.
func (s *ShopifyService) ReconcileAll(ctx context.Context, tenantCtx *tenant.Context) (int, int, int, error) {
	localProducts, err := s.resourceService.GetByCategory(tenantCtx, "product")
	if err != nil {
		return 0, 0, 0, fmt.Errorf("failed to load tracked products: %w", err)
	}

	var allGIDs []string
	seen := make(map[string]bool)
	for _, local := range localProducts {
		gid, _ := local.OptionsPayload["gid"].(string)
		if gid == "" || seen[gid] {
			continue
		}
		if status, _ := local.OptionsPayload[shopifyStatusField].(string); status == shopifyStatusDeleted {
			continue
		}
		seen[gid] = true
		allGIDs = append(allGIDs, gid)
	}
	tracked := len(allGIDs)
	if tracked == 0 {
		return 0, 0, 0, nil
	}

	// 1. Fetch: nothing is written until every chunk is in.
	nodes := make(map[string]map[string]any, tracked)
	var missing []string
	for i := 0; i < tracked; i += shopifyNodesBatch {
		end := min(i+shopifyNodesBatch, tracked)
		chunkIDs := allGIDs[i:end]
		chunk, err := s.fetchProductNodes(ctx, tenantCtx, chunkIDs)
		if err != nil {
			return tracked, 0, 0, fmt.Errorf("failed to fetch tracked products: %w", err)
		}
		for idx, raw := range chunk {
			if raw == nil {
				missing = append(missing, chunkIDs[idx])
				continue
			}
			node, ok := raw.(map[string]any)
			if !ok {
				return tracked, 0, 0, fmt.Errorf("unexpected node for %s", chunkIDs[idx])
			}
			nodes[chunkIDs[idx]] = node
		}
	}

	// 2. Decide whether the missing products may be marked.
	var holdErr error
	if len(missing) > 0 {
		hasProducts, err := s.channelHasProducts(ctx, tenantCtx)
		switch {
		case err != nil:
			holdErr = err
		case !hasProducts:
			holdErr = fmt.Errorf("%w: the channel returns no products; %d of %d tracked products missing", ErrShopifySyncHeld, len(missing), tracked)
		case len(missing) > 2 && len(missing)*2 > tracked:
			holdErr = fmt.Errorf("%w: %d of %d tracked products missing", ErrShopifySyncHeld, len(missing), tracked)
		}
	}

	// 3. Apply: the updates always, the marks only when not held.
	reconciled, marked, failed := 0, 0, 0
	for _, gid := range allGIDs {
		node, ok := nodes[gid]
		if !ok {
			continue
		}
		if err := ctx.Err(); err != nil {
			return tracked, reconciled, marked, err
		}
		unlock := s.lockProduct(tenantCtx.TenantID, gid)
		op, err := s.resourceService.UpsertShopifyResource(tenantCtx, s.transformGraphQLNode(node, "product"))
		unlock()
		if err != nil {
			failed++
			s.logger.System().Error("Failed to reconcile product", "error", err, "gid", gid, "tenantId", tenantCtx.TenantID)
			continue
		}
		if op != "none" {
			reconciled++
		}
	}
	if holdErr != nil {
		return tracked, reconciled, marked, holdErr
	}
	for _, gid := range missing {
		if err := ctx.Err(); err != nil {
			return tracked, reconciled, marked, err
		}
		unlock := s.lockProduct(tenantCtx.TenantID, gid)
		op, err := s.resourceService.SetShopifyProductStatus(tenantCtx, gid, shopifyStatusUnavailable)
		unlock()
		if err != nil {
			failed++
			s.logger.System().Error("Failed to mark a missing product unavailable", "error", err, "gid", gid, "tenantId", tenantCtx.TenantID)
			continue
		}
		if op == "marked" {
			marked++
		}
	}
	if failed > 0 {
		return tracked, reconciled, marked, fmt.Errorf("%d of %d tracked products failed to sync", failed, tracked)
	}
	return tracked, reconciled, marked, nil
}

// CreateCart creates a new cart via the Shopify Storefront API with optional attributes and identity.
func (s *ShopifyService) CreateCart(tenantCtx *tenant.Context, lines []CartLineInput, attributes []AttributeInput, email string) (string, error) {
	token := tenantCtx.Config.ShopifyStorefrontToken
	domain := tenantCtx.Config.ShopifyStoreDomain
	apiVersion := tenantCtx.Config.ShopifyAPIVersion

	if token == "" || domain == "" {
		return "", fmt.Errorf("shopify credentials (token/domain) missing for tenant %s", tenantCtx.TenantID)
	}
	if apiVersion == "" {
		return "", fmt.Errorf("shopify api version not configured for tenant %s", tenantCtx.TenantID)
	}

	cleanDomain := strings.TrimSuffix(domain, "/")
	if !strings.HasPrefix(cleanDomain, "http") {
		cleanDomain = "https://" + cleanDomain
	}
	url := fmt.Sprintf("%s/api/%s/graphql.json", cleanDomain, apiVersion)

	query := `mutation cartCreate($input: CartInput!) {
		cartCreate(input: $input) {
			cart {
				id
				checkoutUrl
			}
			userErrors {
				field
				message
			}
		}
	}`

	cartInput := map[string]any{
		"lines": lines,
	}

	if len(attributes) > 0 {
		cartInput["attributes"] = attributes
	}

	if email != "" {
		cartInput["buyerIdentity"] = map[string]any{
			"email": email,
		}
	}

	variables := map[string]any{
		"input": cartInput,
	}

	body, err := json.Marshal(map[string]any{
		"query":     query,
		"variables": variables,
	})
	if err != nil {
		return "", fmt.Errorf("failed to marshal cart request: %w", err)
	}

	req, err := http.NewRequest("POST", url, bytes.NewBuffer(body))
	if err != nil {
		return "", fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Shopify-Storefront-Private-Token", token)

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("shopify cart request failed: %w", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			s.logger.System().Warn("Failed to close Shopify cart response body", "error", closeErr)
		}
	}()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("shopify api error: %s %s", resp.Status, string(b))
	}

	var response struct {
		Data struct {
			CartCreate struct {
				Cart struct {
					ID          string `json:"id"`
					CheckoutURL string `json:"checkoutUrl"`
				} `json:"cart"`
				UserErrors []struct {
					Field   []string `json:"field"`
					Message string   `json:"message"`
				} `json:"userErrors"`
			} `json:"cartCreate"`
		} `json:"data"`
		Errors []any `json:"errors"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&response); err != nil {
		return "", fmt.Errorf("failed to decode response: %w", err)
	}

	if len(response.Errors) > 0 {
		return "", fmt.Errorf("graphql errors: %v", response.Errors)
	}

	if len(response.Data.CartCreate.UserErrors) > 0 {
		return "", fmt.Errorf("shopify user error: %s", response.Data.CartCreate.UserErrors[0].Message)
	}

	return response.Data.CartCreate.Cart.CheckoutURL, nil
}

// transformGraphQLNode maps a raw Shopify GraphQL Product node into a high-fidelity ResourceNode.
func (s *ShopifyService) transformGraphQLNode(node map[string]any, category string) *content.ResourceNode {
	// 1. Flatten Images
	if imgs, ok := node["images"].(map[string]any); ok {
		if iEdges, ok := imgs["edges"].([]any); ok {
			flatImages := make([]map[string]any, 0)
			for _, ie := range iEdges {
				if iEdge, ok := ie.(map[string]any); ok {
					if iNode, ok := iEdge["node"].(map[string]any); ok {
						flatImages = append(flatImages, iNode)
					}
				}
			}
			node["images"] = flatImages
		}
	}

	// 2. Flatten Variants
	if vars, ok := node["variants"].(map[string]any); ok {
		if vEdges, ok := vars["edges"].([]any); ok {
			flatVariants := make([]map[string]any, 0)
			for _, ve := range vEdges {
				if vEdge, ok := ve.(map[string]any); ok {
					if vNode, ok := vEdge["node"].(map[string]any); ok {
						flatVariants = append(flatVariants, vNode)
					}
				}
			}
			node["variants"] = flatVariants
		}
	}

	// 3. Extract Metadata
	id, _ := node["id"].(string)
	handle, _ := node["handle"].(string)
	title, _ := node["title"].(string)
	description, _ := node["description"].(string)

	pCleaner := bluemonday.StrictPolicy()
	oneLiner := pCleaner.Sanitize(description)
	if len(oneLiner) > 255 {
		oneLiner = oneLiner[:252] + "..."
	}

	optionsPayload := make(map[string]any)
	optionsPayload["gid"] = id
	jsonData, _ := json.Marshal(node)
	optionsPayload["shopifyData"] = string(jsonData)
	mainImageURL, shopifyImageJSON := buildShopifyImageWarmFieldsFromNode(node)
	if shopifyImageJSON != "" {
		optionsPayload["shopifyImage"] = shopifyImageJSON
	}
	if mainImageURL != "" {
		optionsPayload["shopifyImageSourceUrl"] = mainImageURL
	}

	return &content.ResourceNode{
		Title:          title,
		Slug:           fmt.Sprintf("%s-%s", category, handle),
		CategorySlug:   &category,
		OneLiner:       oneLiner,
		NodeType:       "Resource",
		OptionsPayload: optionsPayload,
	}
}

func buildShopifyImageWarmFieldsFromNode(node map[string]any) (string, string) {
	mainImageURL := extractPrimaryShopifyImageURL(node["images"])
	variantMap := make(map[string]shopifyVariantImagePayload)

	for _, vMap := range toMapSlice(node["variants"]) {
		vID, _ := vMap["id"].(string)
		if vID == "" {
			continue
		}

		vImgURL := ""
		if vImg, ok := vMap["image"].(map[string]any); ok {
			vImgURL, _ = vImg["url"].(string)
		}
		if vImgURL == "" {
			vImgURL = mainImageURL
		}
		if vImgURL == "" {
			continue
		}

		variantMap[vID] = shopifyVariantImagePayload{
			SourceURL: vImgURL,
		}
	}

	if len(variantMap) == 0 {
		return mainImageURL, ""
	}

	mapData, err := json.Marshal(variantMap)
	if err != nil {
		return mainImageURL, ""
	}
	return mainImageURL, string(mapData)
}

func extractPrimaryShopifyImageURL(imagesRaw any) string {
	images := toMapSlice(imagesRaw)
	if len(images) == 0 {
		return ""
	}
	url, _ := images[0]["url"].(string)
	return url
}

func toMapSlice(raw any) []map[string]any {
	switch typed := raw.(type) {
	case []map[string]any:
		return typed
	case []any:
		result := make([]map[string]any, 0, len(typed))
		for _, item := range typed {
			if m, ok := item.(map[string]any); ok {
				result = append(result, m)
			}
		}
		return result
	default:
		return nil
	}
}

// SyncProductByGID syncs one product from the Storefront API. A product Shopify returns
// is upserted (and is available); one it returns null for is marked unavailable, unless
// the channel carries no product at all, which is an error and marks nothing.
func (s *ShopifyService) SyncProductByGID(ctx context.Context, tenantCtx *tenant.Context, gid string) (string, error) {
	unlock := s.lockProduct(tenantCtx.TenantID, gid)
	defer unlock()

	var data struct {
		Nodes []any `json:"nodes"`
	}
	if err := s.shopifyStorefrontQuery(ctx, tenantCtx, shopifyProductNodesQuery, map[string]any{"ids": []string{gid}}, &data); err != nil {
		return "", fmt.Errorf("targeted shopify sync failed: %w", err)
	}
	if len(data.Nodes) > 1 {
		return "", fmt.Errorf("shopify returned %d nodes for 1 id", len(data.Nodes))
	}

	if len(data.Nodes) == 0 || data.Nodes[0] == nil {
		hasProducts, err := s.channelHasProducts(ctx, tenantCtx)
		if err != nil {
			return "", err
		}
		if !hasProducts {
			return "", fmt.Errorf("%w: the channel returns no products; %s not marked", ErrShopifySyncHeld, gid)
		}
		return s.resourceService.SetShopifyProductStatus(tenantCtx, gid, shopifyStatusUnavailable)
	}

	node, ok := data.Nodes[0].(map[string]any)
	if !ok {
		return "", fmt.Errorf("invalid node data structure for gid %s", gid)
	}
	return s.resourceService.UpsertShopifyResource(tenantCtx, s.transformGraphQLNode(node, "product"))
}

// MarkProductDeleted marks the product rows with the gid deleted after a products/delete
// webhook. Nothing is removed: the admin deletes the product in StoryKeep, services first.
func (s *ShopifyService) MarkProductDeleted(tenantCtx *tenant.Context, gid string) (string, error) {
	unlock := s.lockProduct(tenantCtx.TenantID, gid)
	defer unlock()
	return s.resourceService.SetShopifyProductStatus(tenantCtx, gid, shopifyStatusDeleted)
}
