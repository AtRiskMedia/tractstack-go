// Package email provides the email client for sending transactional emails.
package email

import (
	"context"
	"fmt"
	"net/mail"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/resend/resend-go/v2"
)

// Service defines the generic interface for dispatching compiled HTML emails.
type Service interface {
	// SendDynamicHTML sends one email. replyTo, when not "", is where a reply goes.
	// idempotencyKey (the outbox row id) makes Resend send a repeated request once within
	// its 24-hour window.
	SendDynamicHTML(tenantID string, to []string, replyTo string, subject string, htmlBody string, idempotencyKey string) error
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
func (c *ResendClient) SendDynamicHTML(tenantID string, to []string, replyTo string, subject string, htmlBody string, idempotencyKey string) error {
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
	// Only a bare address is used, so a stored value cannot add a name or more addresses.
	if replyTo != "" {
		if parsed, err := mail.ParseAddress(replyTo); err == nil && parsed.Address == replyTo {
			params.ReplyTo = replyTo
		}
	}

	// No caller context: the send is bounded by the client's own timeout, and a send cut
	// off at shutdown would only be retried later.
	_, err = client.Emails.SendWithOptions(context.Background(), params, &resend.SendEmailOptions{IdempotencyKey: idempotencyKey})
	if err != nil {
		return fmt.Errorf("failed to send dynamic html email via Resend: %w", err)
	}

	return nil
}
