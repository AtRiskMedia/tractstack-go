package handlers

import (
	"errors"
	"net"
	"net/http"
	"net/mail"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

const (
	contactNameMax    = 100
	contactEmailMax   = 254
	contactMessageMax = 5000
)

// contactLimiter caps the contact messages one address can send: every request counts,
// 5 an hour per tenant and address. The form posts from the browser straight to Go, so
// the address is the visitor's. An IPv6 address counts as its /64, which one host
// usually holds whole.
var contactLimiter = newAttemptLimiter(5, time.Hour, 10000)

// contactSiteLimiter caps the messages one site sends, whatever the addresses: 20 an
// hour per tenant, so a flood from many addresses cannot fill the admin inbox or use up
// the site's email quota. Only messages that are sent count.
var contactSiteLimiter = newAttemptLimiter(20, time.Hour, 10000)

// contactAddress is the key for an address: an IPv6 address becomes its /64.
func contactAddress(clientIP string) string {
	ip := net.ParseIP(clientIP)
	if ip == nil || ip.To4() != nil {
		return clientIP
	}
	return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
}

// contactMessage is the contact form's body. Website is the hidden trap field: people
// never see it, so a filled one marks a bot.
type contactMessage struct {
	Name    string `json:"name"`
	Email   string `json:"email"`
	Message string `json:"message"`
	Website string `json:"website"`
}

var errContactInvalid = errors.New("please give your name, a valid email and a message")

// validContactMessage trims and checks every field against its bound. The error never
// carries the input.
func validContactMessage(m contactMessage) (contactMessage, error) {
	m.Name = strings.TrimSpace(m.Name)
	m.Email = strings.TrimSpace(m.Email)
	m.Message = strings.TrimSpace(m.Message)
	if m.Name == "" || utf8.RuneCountInString(m.Name) > contactNameMax || strings.IndexFunc(m.Name, unicode.IsControl) >= 0 {
		return m, errContactInvalid
	}
	if len(m.Email) > contactEmailMax {
		return m, errContactInvalid
	}
	if parsed, err := mail.ParseAddress(m.Email); err != nil || parsed.Address != m.Email {
		return m, errContactInvalid
	}
	if m.Message == "" || utf8.RuneCountInString(m.Message) > contactMessageMax || !utf8.ValidString(m.Message) {
		return m, errContactInvalid
	}
	return m, nil
}

// PostContactMessage handles POST /api/v1/contact: a visitor's message, emailed to the
// site's ADMIN_EMAIL through the outbox. It answers 404 while Resend is not connected.
// A filled trap field answers as a sent message and sends nothing.
func (h *VisitHandlers) PostContactMessage(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	if !tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleResend) {
		c.JSON(http.StatusNotFound, gin.H{"error": "contact form not available"})
		return
	}
	address := contactAddress(c.ClientIP())
	if ok, retryAfter := contactLimiter.Check(tenantCtx.TenantID, address, ""); !ok {
		tooManyAttempts(c, retryAfter, gin.H{"error": "Too many messages, please try again later"})
		return
	}
	if ok, retryAfter := contactSiteLimiter.Check(tenantCtx.TenantID, "", ""); !ok {
		tooManyAttempts(c, retryAfter, gin.H{"error": "Too many messages, please try again later"})
		return
	}
	contactLimiter.Fail(tenantCtx.TenantID, address, "")
	var body contactMessage
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": errContactInvalid.Error()})
		return
	}
	if body.Website != "" {
		c.JSON(http.StatusOK, gin.H{"success": true})
		return
	}
	message, err := validContactMessage(body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	contactSiteLimiter.Fail(tenantCtx.TenantID, "", "")
	if err := h.authService.SendContactMessage(tenantCtx, message.Name, message.Email, message.Message); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "message not sent, please try again later"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
