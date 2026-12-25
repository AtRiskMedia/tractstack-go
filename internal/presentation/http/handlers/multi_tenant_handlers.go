package handlers

import (
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

// SetupRequest defines the payload required to initialize a new tenant environment.
type SetupRequest struct {
	TenantID          string `json:"tenantId"`
	AdminEmail        string `json:"adminEmail" binding:"required"`
	AdminPassword     string `json:"adminPassword"`
	AdminPasswordHash string `json:"adminPasswordHash"`
	HydrationToken    string `json:"hydrationToken"`
	TursoDatabaseURL  string `json:"tursoDatabaseURL,omitempty"`
	TursoAuthToken    string `json:"tursoAuthToken,omitempty"`
	Domain            string `json:"domain"`
	AAIAPIKey         string `json:"aaiApiKey"`
	// WantedDomain is the domain the customer named when they ordered, if any. The site
	// is not set up under it: it is kept as a note and offered to the admin afterwards.
	WantedDomain string `json:"wantedDomain"`
	// SetupCode is the one-time code the installer printed, for the browser first run.
	SetupCode string `json:"setupCode"`
}

// MultiTenantHandlers contains the logic for managing multi-tenant lifecycle and routing.
type MultiTenantHandlers struct {
	service *services.MultiTenantService
	logger  *logging.ChanneledLogger
}

// NewMultiTenantHandlers creates a new instance of MultiTenantHandlers with required dependencies.
func NewMultiTenantHandlers(
	service *services.MultiTenantService,
	logger *logging.ChanneledLogger,
) *MultiTenantHandlers {
	return &MultiTenantHandlers{
		service: service,
		logger:  logger,
	}
}

// HandleGetCapacity returns the current system load and tenant capacity metrics.
func (h *MultiTenantHandlers) HandleGetCapacity(c *gin.Context) {

	capacity, err := h.service.GetCapacity()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get capacity", "details": err.Error()})
		return
	}

	c.JSON(http.StatusOK, capacity)
}

// HandleSetupInitialize sets up a tenant: the browser first-run form for "default", which
// proves ownership with the installer's one-time setup code when the install has one, or
// the SaaS node, which proves itself with X-Provisioning-Secret. A refusal answers its
// own status and reason; a failure (rolled back) answers 500 with no detail.
func (h *MultiTenantHandlers) HandleSetupInitialize(c *gin.Context) {
	var req SetupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		h.logger.System().Warn("Failed to bind JSON for setup initialize", "error", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}

	targetID := req.TenantID
	if targetID == "" {
		targetID = "default"
	}

	h.logger.System().Info("Starting tenant initialization", "tenantId", targetID)

	err := h.service.InitializeTenant(services.ProvisionRequest{
		TenantID:          targetID,
		AdminEmail:        req.AdminEmail,
		AdminPassword:     req.AdminPassword,
		AdminPasswordHash: req.AdminPasswordHash,
		Domain:            req.Domain,
		TursoDatabaseURL:  req.TursoDatabaseURL,
		TursoAuthToken:    req.TursoAuthToken,
		HydrationToken:    req.HydrationToken,
		AAIAPIKey:         req.AAIAPIKey,
		SetupCode:         req.SetupCode,
		WantedDomain:      req.WantedDomain,
	}, c.GetHeader("X-Provisioning-Secret"))

	var refusal *services.SetupRefusal
	switch {
	case errors.As(err, &refusal):
		h.logger.System().Warn("Setup refused", "tenantId", targetID, "reason", refusal.Message)
		c.JSON(setupRefusalStatus(refusal.Kind), gin.H{"error": refusal.Message})
		return
	case err != nil:
		h.logger.System().Error("Setup failed and was rolled back", "tenantId", targetID, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Setup failed"})
		return
	}

	h.logger.System().Info("Tenant initialization completed successfully", "tenantId", targetID)

	c.JSON(http.StatusOK, gin.H{
		"status":  "ok",
		"message": "Setup completed successfully",
	})
}

func setupRefusalStatus(kind services.SetupRefusalKind) int {
	switch kind {
	case services.SetupForbidden:
		return http.StatusForbidden
	case services.SetupConflict:
		return http.StatusConflict
	default:
		return http.StatusBadRequest
	}
}

// HandleResolveDomain identifies a tenant based on the incoming request's host or domain.
func (h *MultiTenantHandlers) HandleResolveDomain(c *gin.Context) {
	host := c.Query("host")
	if host == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "host query parameter is required"})
		return
	}

	tenantManager := h.getTenantManager()
	tenantID, err := tenantManager.GetDetector().ResolveTenantByDomain(host)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "domain not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"tenantId": tenantID})
}

func (h *MultiTenantHandlers) getTenantManager() *tenant.Manager {
	return h.service.GetTenantManager()
}

// suitcaseAgentBase is the SaaS node's local agent, which serves suitcases by token;
// tests point it at an httptest server.
var suitcaseAgentBase = "http://127.0.0.1:8081"

// suitcaseClient fetches from the local agent; the timeout ends a hung agent's request.
var suitcaseClient = &http.Client{Timeout: 10 * time.Second}

// HandleFetchSuitcase returns the tenant's suitcase, the content its hydrate wizard
// loads, from the local agent. The route is for the tenant's signed-in admin.
func (h *MultiTenantHandlers) HandleFetchSuitcase(c *gin.Context) {
	// Context is now provided by TenantMiddleware
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Tenant context not found"})
		return
	}
	tenantID := tenantCtx.TenantID

	// 1. Security Guard: Only allow access if the site is NOT yet initialized.
	if tenantCtx.Config.BrandConfig.SiteInit {
		c.JSON(http.StatusForbidden, gin.H{"error": "Site is already initialized."})
		return
	}

	// 2. Retrieve the token directly from the already-loaded tenant configuration
	token := tenantCtx.Config.HydrationToken

	if token == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "No suitcase available"})
		return
	}
	// A token stored before initialize checked its form is never sent to the agent.
	if !services.ValidHydrationToken(token) {
		h.logger.System().Warn("Stored hydration token is not a UUID; no suitcase fetched", "tenantId", tenantID)
		c.JSON(http.StatusNotFound, gin.H{"error": "No suitcase available"})
		return
	}

	// 3. Fetch the suitcase using the resolved token from the local agent. The agent
	// answers only a caller that proves itself with the node's provisioning secret:
	// anything on the host can reach it, a site's own code included.
	agentRequest, err := http.NewRequest(http.MethodGet, suitcaseAgentBase+"/api/local/suitcase/"+url.PathEscape(token), nil)
	if err != nil {
		h.logger.System().Error("Failed to build the suitcase request", "error", err, "tenantId", tenantID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch suitcase"})
		return
	}
	if config.ProvisioningSecret != "" {
		agentRequest.Header.Set("X-Provisioning-Secret", config.ProvisioningSecret)
	}
	resp, err := suitcaseClient.Do(agentRequest)
	if err != nil {
		h.logger.System().Error("Failed to fetch suitcase from agent", "error", err, "tenantId", tenantID)
		c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to connect to local agent"})
		return
	}

	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			h.logger.System().Warn("Failed to close suitcase response body", "error", closeErr, "tenantId", tenantID)
		}
	}()

	// 4. Stream the data back to the original request.
	c.DataFromReader(resp.StatusCode, resp.ContentLength, resp.Header.Get("Content-Type"), resp.Body, nil)
}

// HandleSetupComplete ends the tenant's hydration window. The route is for the tenant's
// signed-in admin.
func (h *MultiTenantHandlers) HandleSetupComplete(c *gin.Context) {
	// Context is now provided by TenantMiddleware
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Tenant context not found"})
		return
	}
	tenantID := tenantCtx.TenantID

	// 1. Security Guard: Only allow completion if site is NOT initialized
	if tenantCtx.Config.BrandConfig.SiteInit {
		c.JSON(http.StatusForbidden, gin.H{"error": "Site is already initialized"})
		return
	}

	// 2. The caller is the tenant's signed-in admin (route middleware): clear the token
	// on disk and in the published config.
	if err := h.service.CompleteSetup(tenantCtx); err != nil {
		h.logger.System().Error("Failed to complete setup", "error", err, "tenantId", tenantID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to complete setup", "details": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true})
}
