package handlers

import (
	"errors"
	"net/http"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// DomainsHandlers serves /api/v1/domains*: the site's domain and redirect domains, for
// the wizard in StoryKeep.
type DomainsHandlers struct {
	domainsService *services.DomainsService
	// hosted asks which plan a hosted site has. Nil asks nobody.
	hosted *services.HostedService
	logger *logging.ChanneledLogger
}

// NewDomainsHandlers constructs the domains handlers.
func NewDomainsHandlers(domainsService *services.DomainsService, hosted *services.HostedService, logger *logging.ChanneledLogger) *DomainsHandlers {
	if domainsService == nil {
		domainsService = services.NewDomainsService(logger)
	}
	return &DomainsHandlers{domainsService: domainsService, hosted: hosted, logger: logger}
}

// DomainsAccess guards the domains routes, which lead to root ordering a certificate and
// changing nginx. It runs after AdminOnlyMiddleware. Only a tenant's main admin passes.
// What they act on is their own tenant, never anything a request says: the main admin
// of the default tenant acts on the site itself; on a multi-tenant install the main
// admin of any other tenant acts on that tenant's own names, and sees nothing of the
// site's or of another tenant's.
func (h *DomainsHandlers) DomainsAccess() gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantCtx, exists := middleware.GetTenantContext(c)
		p := getPrincipal(c)
		if !exists || tenantCtx.TenantID == "" || p == nil || !p.IsMain {
			c.JSON(http.StatusForbidden, gin.H{"error": "Main admin access required"})
			c.Abort()
			return
		}
		c.Next()
	}
}

// tenantOf is the tenant the request acts on: the signed-in admin's own.
func tenantOf(c *gin.Context) string {
	if tenantCtx, exists := middleware.GetTenantContext(c); exists {
		return tenantCtx.TenantID
	}
	return ""
}

func (h *DomainsHandlers) writeError(c *gin.Context, err error) {
	var busy *services.ErrDomainsBusy
	var invalid *services.ErrDomainsInvalid
	switch {
	case errors.As(err, &busy):
		c.JSON(http.StatusConflict, gin.H{"jobId": busy.JobID})
	case errors.As(err, &invalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": invalid.Message})
	case errors.Is(err, services.ErrDomainsUnavailable), errors.Is(err, services.ErrDomainsNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	default:
		h.logger.System().Error("domains error", "error", err.Error(), "path", c.Request.URL.Path)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
	}
}

// onFree says that a site is hosted on the free plan. The plan is asked for anew, so one
// that began or ended within the hour is known; without an answer it is the one kept.
func (h *DomainsHandlers) onFree(c *gin.Context) bool {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists || !tenant.ModuleConnected(tenantCtx.CurrentConfig(), tenant.ModuleIncluded) {
		return false
	}
	if h.hosted != nil {
		if state, err := h.hosted.Ask(tenantCtx); err == nil {
			return state.Plan == "free"
		}
	}
	return tenantCtx.CurrentConfig().HostedPlan == "free"
}

// GetState handles GET /api/v1/domains
func (h *DomainsHandlers) GetState(c *gin.Context) {
	state, err := h.domainsService.StateFor(tenantOf(c))
	if err != nil {
		h.writeError(c, err)
		return
	}
	state.NeedsStarter = h.onFree(c)
	c.JSON(http.StatusOK, state)
}

type domainsNamesRequest struct {
	Action string   `json:"action"`
	Names  []string `json:"names"`
}

// PostLookup handles POST /api/v1/domains/lookup
func (h *DomainsHandlers) PostLookup(c *gin.Context) {
	var request domainsNamesRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}
	lookups, err := h.domainsService.LookupFor(tenantOf(c), request.Names)
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"names": lookups})
}

// PostJob handles POST /api/v1/domains/jobs
func (h *DomainsHandlers) PostJob(c *gin.Context) {
	var request domainsNamesRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}
	if h.onFree(c) {
		// The one thing left is the way back to the address the site began at.
		first := h.domainsService.FirstAddress(tenantOf(c))
		if request.Action != "promote" || len(request.Names) != 1 || first == "" || request.Names[0] != first {
			c.JSON(http.StatusForbidden, gin.H{"error": "Your own domain comes with Starter, US$10 a month."})
			return
		}
	}
	jobID, err := h.domainsService.QueueFor(tenantOf(c), request.Action, request.Names)
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"jobId": jobID})
}

// DeleteWanted handles DELETE /api/v1/domains/wanted: the admin does not want the
// domain they named when they ordered.
func (h *DomainsHandlers) DeleteWanted(c *gin.Context) {
	if err := h.domainsService.ForgetWanted(tenantOf(c)); err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// GetJob handles GET /api/v1/domains/jobs/:jobId
func (h *DomainsHandlers) GetJob(c *gin.Context) {
	job, err := h.domainsService.JobFor(tenantOf(c), c.Param("jobId"))
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, job)
}
