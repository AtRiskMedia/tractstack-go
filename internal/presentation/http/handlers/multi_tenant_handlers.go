package handlers

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/press"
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
	ClaudeAPIKey      string `json:"claudeApiKey"`
	// HostedPlan is taken only from tractstack-saas, which proves itself with the secret.
	HostedPlan string `json:"hostedPlan"`
	// WantedDomain is the domain the customer named when they ordered, if any. The site
	// is not set up under it: it is kept as a note and offered to the admin afterwards.
	WantedDomain string `json:"wantedDomain"`
	// SetupCode is the one-time code the installer printed, for the browser first run.
	SetupCode string `json:"setupCode"`
}

// MultiTenantHandlers contains the logic for managing multi-tenant lifecycle and routing.
type MultiTenantHandlers struct {
	service *services.MultiTenantService
	press   *press.Service
	logger  *logging.ChanneledLogger
	// forget clears the token of a suitcase that was taken in; tests set another.
	forget func(*tenant.Context) error
}

// NewMultiTenantHandlers creates a new instance of MultiTenantHandlers with required dependencies.
func NewMultiTenantHandlers(
	service *services.MultiTenantService,
	press *press.Service,
	logger *logging.ChanneledLogger,
) *MultiTenantHandlers {
	return &MultiTenantHandlers{
		service: service,
		press:   press,
		logger:  logger,
		forget:  service.CompleteSetup,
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
		ClaudeAPIKey:      req.ClaudeAPIKey,
		HostedPlan:        req.HostedPlan,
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
var suitcaseClient = &http.Client{Timeout: 60 * time.Second}

// suitcaseOnce lets one request at a time take a suitcase in, however many tabs ask.
var suitcaseOnce sync.Mutex

// HandleFetchSuitcase takes in the draft a hosted site was ordered with: it is fetched
// from the node's agent once, checked like any other, and kept as the main admin's build.
// Then the agent is told to delete its copy and the site forgets the token.
func (h *MultiTenantHandlers) HandleFetchSuitcase(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Tenant context not found"})
		return
	}
	p := getPrincipal(c)
	if p == nil || !p.IsMain {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only the main site admin can take the draft in"})
		return
	}
	suitcaseOnce.Lock()
	defer suitcaseOnce.Unlock()
	tenantID, token := tenantCtx.TenantID, tenantCtx.CurrentConfig().HydrationToken
	// A token stored before initialize checked its form is never sent to the agent.
	if token == "" || !services.ValidHydrationToken(token) {
		c.JSON(http.StatusNotFound, gin.H{"error": "No draft is waiting"})
		return
	}
	resp, err := askSuitcaseAgent(http.MethodGet, token)
	if err != nil {
		h.logger.System().Error("Failed to fetch the suitcase from the agent", "error", err, "tenantId", tenantID)
		c.JSON(http.StatusBadGateway, gin.H{"error": "The draft could not be fetched. Reload the page to try again."})
		return
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, press.MaxSuitcaseIn+1))
	_ = resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound {
		h.logger.System().Error("The agent did not give the suitcase", "error", err, "status", resp.StatusCode, "tenantId", tenantID)
		c.JSON(http.StatusBadGateway, gin.H{"error": "The draft could not be fetched. Reload the page to try again."})
		return
	}
	id := ""
	// An order from a price list has no draft in it.
	if words := strings.TrimSpace(string(raw)); resp.StatusCode == http.StatusOK && words != "" && words != "{}" {
		if id, err = h.press.Bring(tenantCtx, press.Owner{ID: p.Sub}, raw); err != nil {
			h.logger.System().Error("The suitcase was not taken in", "error", err, "tenantId", tenantID)
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
	}
	// The draft is on the site now. A copy left at the node is only a waste of its disk.
	if gone, err := askSuitcaseAgent(http.MethodDelete, token); err != nil {
		h.logger.System().Warn("The agent was not told to delete the suitcase", "error", err, "tenantId", tenantID)
	} else {
		_ = gone.Body.Close()
	}
	if err := h.forget(tenantCtx); err != nil {
		h.logger.System().Error("Failed to forget the suitcase's token", "error", err, "tenantId", tenantID)
	}
	if id == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "No draft is waiting"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id})
}

// askSuitcaseAgent asks the node's agent, which answers only a caller that proves itself
// with the provisioning secret: anything on the host can reach it.
func askSuitcaseAgent(method, token string) (*http.Response, error) {
	request, err := http.NewRequest(method, suitcaseAgentBase+"/api/local/suitcase/"+url.PathEscape(token), nil)
	if err != nil {
		return nil, err
	}
	if config.ProvisioningSecret != "" {
		request.Header.Set("X-Provisioning-Secret", config.ProvisioningSecret)
	}
	return suitcaseClient.Do(request)
}
