package handlers

import (
	"errors"
	"net/http"
	"net/mail"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// The mailing list's limits: 5 joins an hour from one address, 100 an hour to one site,
// and one welcome email a day to any one email. The form posts from the browser straight
// to Go, so the address is the visitor's.
var (
	listLimiter        = newAttemptLimiter(5, time.Hour, 10000)
	listSiteLimiter    = newAttemptLimiter(100, time.Hour, 10000)
	listWelcomeLimiter = newAttemptLimiter(1, 24*time.Hour, 10000)
)

var errJoinInvalid = errors.New("please give your first name and a valid email")

// LeadListHandlers contains the mailing list's HTTP handlers.
type LeadListHandlers struct {
	list   *services.LeadListService
	auth   *services.AuthService
	logger *logging.ChanneledLogger
}

// NewLeadListHandlers creates the mailing list's handlers with injected dependencies.
func NewLeadListHandlers(list *services.LeadListService, auth *services.AuthService, logger *logging.ChanneledLogger) *LeadListHandlers {
	return &LeadListHandlers{list: list, auth: auth, logger: logger}
}

type joinBody struct {
	FirstName string `json:"firstName"`
	Email     string `json:"email"`
	Source    string `json:"source"`
	Page      string `json:"page"`
	Note      string `json:"note"`
	SessionID string `json:"sessionId"`
	// Website is the trap field: people never see it, so a filled one marks a bot.
	Website string `json:"website"`
}

func oneLine(text string) bool {
	return utf8.ValidString(text) && strings.IndexFunc(text, unicode.IsControl) < 0
}

// listAvailable reports whether the site may offer the list. With Shop on, checkout asks a
// known email for its codeword, and only an email could give a subscriber one.
func listAvailable(cfg *tenant.Config) bool {
	return !tenant.FeatureEnabled(cfg, tenant.FeatureStore) || tenant.ModuleConnected(cfg, tenant.ModuleResend)
}

// Join handles POST /api/v1/list/join. Every accepted request gets the same answer.
func (h *LeadListHandlers) Join(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	if !listAvailable(tenantCtx.Config) {
		c.JSON(http.StatusNotFound, gin.H{"error": "the mailing list is not available"})
		return
	}
	address := contactAddress(c.ClientIP())
	ok, retryAfter := listLimiter.Check(tenantCtx.TenantID, address, "")
	if ok {
		ok, retryAfter = listSiteLimiter.Check(tenantCtx.TenantID, "", "")
	}
	if !ok {
		tooManyAttempts(c, retryAfter, gin.H{"error": "Too many requests, please try again later"})
		return
	}
	listLimiter.Fail(tenantCtx.TenantID, address, "")

	var body joinBody
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": errJoinInvalid.Error()})
		return
	}
	if body.Website != "" {
		c.JSON(http.StatusOK, gin.H{"success": true})
		return
	}
	body.FirstName, body.Email = strings.TrimSpace(body.FirstName), strings.TrimSpace(body.Email)
	parsed, err := mail.ParseAddress(body.Email)
	if err != nil || parsed.Address != body.Email || len(body.Email) > contactEmailMax ||
		body.FirstName == "" || utf8.RuneCountInString(body.FirstName) > contactNameMax || !oneLine(body.FirstName) ||
		!oneLine(body.Page) || !oneLine(body.Note) || !slices.Contains([]string{services.ConsentList, services.ConsentSandbox}, body.Source) {
		c.JSON(http.StatusBadRequest, gin.H{"error": errJoinInvalid.Error()})
		return
	}
	listSiteLimiter.Fail(tenantCtx.TenantID, "", "")

	request := services.JoinRequest{FirstName: body.FirstName, Email: body.Email, Source: body.Source, Page: body.Page}
	if body.Source == services.ConsentSandbox {
		request.Note = body.Note
	}
	if session, known := tenantCtx.CacheManager.GetSession(tenantCtx.TenantID, body.SessionID); known {
		request.VisitorID = session.FingerprintID
		if err := services.WriteVisitor(tenantCtx, body.SessionID); err != nil {
			h.logger.Auth().Warn("The subscriber's visit was not written", "tenantId", tenantCtx.TenantID, "error", err)
		}
	}
	result, err := h.list.Join(tenantCtx, request)
	if errors.Is(err, services.ErrLeadBusy) {
		tooManyAttempts(c, time.Second, gin.H{"error": "Too many requests, please try again later"})
		return
	}
	if err != nil {
		h.logger.Auth().Error("Joining the list failed", "tenantId", tenantCtx.TenantID, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "that did not work, please try again later"})
		return
	}
	h.email(tenantCtx, body, result)
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// email sends what a join calls for. A failure is logged: the person is on the list.
func (h *LeadListHandlers) email(tenantCtx *tenant.Context, body joinBody, result *services.JoinResult) {
	if !tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleResend) {
		return
	}
	if body.Source == services.ConsentSandbox {
		message := "Asked for a hand with a draft from the sandbox."
		if body.Note != "" {
			message += "\nIt was made from " + body.Note + "."
		}
		if err := h.auth.SendContactMessage(tenantCtx, body.FirstName, body.Email, message); err != nil {
			h.logger.Auth().Error("The request for a hand was not emailed", "tenantId", tenantCtx.TenantID, "error", err)
		}
		return
	}
	if !result.Welcome {
		return
	}
	identity := normaliseIdentity(result.Lead.Email)
	if due, _ := listWelcomeLimiter.Check(tenantCtx.TenantID, "", identity); !due && !result.Again {
		return
	}
	listWelcomeLimiter.Fail(tenantCtx.TenantID, "", identity)
	if err := h.auth.SendListWelcome(tenantCtx, result.Lead); err != nil {
		h.logger.Auth().Error("The welcome email was not queued", "tenantId", tenantCtx.TenantID, "error", err)
	}
}

// Leave handles POST /api/v1/list/leave: the button on the page a leave link opens. The
// link itself changes nothing, because mail scanners open links.
func (h *LeadListHandlers) Leave(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": services.ErrLeaveLink.Error()})
		return
	}
	switch err := h.list.Leave(tenantCtx, body.Token); {
	case errors.Is(err, services.ErrLeaveLink):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case err != nil:
		h.logger.Auth().Error("Leaving the list failed", "tenantId", tenantCtx.TenantID, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "that did not work, please try again later"})
	default:
		c.JSON(http.StatusOK, gin.H{"success": true})
	}
}

// Remove handles POST /api/v1/admin/leads/:id/remove: an admin takes a lead off the list.
func (h *LeadListHandlers) Remove(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	found, err := h.list.Stop(tenantCtx, c.Param("id"), services.ConsentRemoved)
	switch {
	case err != nil:
		h.logger.Auth().Error("Removing a lead from the list failed", "tenantId", tenantCtx.TenantID, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "the lead could not be removed from the list"})
	case !found:
		c.JSON(http.StatusNotFound, gin.H{"error": "lead not found"})
	default:
		c.JSON(http.StatusOK, gin.H{"success": true})
	}
}
