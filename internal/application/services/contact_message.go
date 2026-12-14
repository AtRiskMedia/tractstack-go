package services

import (
	"errors"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// SendContactMessage queues a visitor's contact form message to the site's ADMIN_EMAIL.
// The caller has validated the fields; the template escapes them.
func (a *AuthService) SendContactMessage(tenantCtx *tenant.Context, name, email, message string) error {
	if a.emailWorker == nil || tenantCtx.Config.BrandConfig == nil || tenantCtx.Config.BrandConfig.AdminEmail == "" {
		return errors.New("contact email not available")
	}
	if err := a.emailWorker.Enqueue(tenantCtx, EmailJob{
		To:           []string{tenantCtx.Config.BrandConfig.AdminEmail},
		Category:     "system",
		TemplateName: "contact-message",
		Data: map[string]any{
			"ContactName":    name,
			"ContactEmail":   email,
			"ContactMessage": message,
		},
		// Replying in the inbox answers the visitor.
		ReplyTo: email,
	}); err != nil {
		a.logger.Auth().Error("Failed to queue contact message email", "tenantId", tenantCtx.TenantID, "error", err)
		return err
	}
	return nil
}
