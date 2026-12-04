// Package email provides the email client for sending transactional emails.
package email

import (
	"fmt"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/resend/resend-go/v2"
)

// Service defines the generic interface for dispatching compiled HTML emails.
type Service interface {
	SendDynamicHTML(tenantID string, to []string, subject string, htmlBody string) error
}

// ResendClient is the concrete implementation of the email Service using the Resend API.
type ResendClient struct {
	loadConfig func(tenantID string) (*tenant.Config, error)
}

// NewService creates a new email service client. Tenant key and From address are
// resolved per send through loadConfig, which returns the tenant's published config.
func NewService(loadConfig func(tenantID string) (*tenant.Config, error)) Service {
	return &ResendClient{loadConfig: loadConfig}
}

// SendDynamicHTML dispatches a pre-compiled HTML payload via Resend.
// It resolves the tenant-specific API key and From address at runtime.
func (c *ResendClient) SendDynamicHTML(tenantID string, to []string, subject string, htmlBody string) error {
	config, err := c.loadConfig(tenantID)
	if err != nil {
		return fmt.Errorf("failed to load tenant config for email sending: %w", err)
	}

	if !tenant.ModuleConnected(config, tenant.ModuleResend) {
		return fmt.Errorf("resend is not connected for tenant %s: it needs an API key, a From email and a From name", tenantID)
	}

	client := resend.NewClient(config.ResendAPIKey)

	params := &resend.SendEmailRequest{
		From:    fmt.Sprintf("%s <%s>", config.BrandConfig.AdminEmailName, config.BrandConfig.AdminEmail),
		To:      to,
		Subject: subject,
		Html:    htmlBody,
	}

	_, err = client.Emails.Send(params)
	if err != nil {
		return fmt.Errorf("failed to send dynamic html email via Resend: %w", err)
	}

	return nil
}
