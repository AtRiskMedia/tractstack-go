// Package services provides business logic and orchestration for the application.
package services

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/emailoutbox"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/repositories"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/email"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
)

// EmailJob defines the payload required to securely dispatch a templated email.
// The Data map should be populated with the exact variables needed for the template.
// Data is stored as JSON in the outbox, so it must hold JSON values: numbers come back
// as float64.
type EmailJob struct {
	To           []string
	Category     string
	TemplateName string
	Data         map[string]any
	// ReplyTo is the address a reply goes to, when it is not the From address.
	ReplyTo string
}

const (
	// emailOutboxSweepInterval is how often every active tenant's outbox is checked, for
	// retries and for rows left by a restart. New rows are sent at once through the wake.
	emailOutboxSweepInterval = 60 * time.Second
	// emailOutboxBatch is the most rows one tenant sends per pass, so one tenant cannot
	// starve the others.
	emailOutboxBatch       = 10
	emailOutboxMaxAttempts = 5
	// emailOutboxStaleSending is how long a row may stay in sending before it is taken
	// as interrupted (a crash mid-send) and retried; the idempotency key covers a send
	// that did go out.
	emailOutboxStaleSending = 10 * time.Minute
	// emailOutboxRetention is how long sent and failed rows are kept.
	emailOutboxRetention = 14 * 24 * time.Hour
	// emailWakeBuffer bounds the pending wakes; when it is full the sweep sends the row.
	emailWakeBuffer = 256
)

// emailOutboxBackoff is the wait before attempts 2 to 5.
var emailOutboxBackoff = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour}

// permanentEmailErrors are failures a retry cannot change (strings.Contains match).
var permanentEmailErrors = []string{
	"template not found",
	"failed to parse",
	"failed to compile",
	"resend is not connected for tenant",
}

// EmailWorker sends the email outbox: every tenant's email_outbox table, which Enqueue
// fills. Rows survive a restart, failures are retried with backoff, and each row is
// claimed by one worker before it is sent.
type EmailWorker struct {
	emailService         email.Service
	emailTemplateService *EmailTemplateService
	tenantManager        *tenant.Manager
	logger               *logging.ChanneledLogger
	wake                 chan string
	now                  func() time.Time
	lastPurgeDay         string
}

// NewEmailWorker builds the outbox worker; Start runs it.
func NewEmailWorker(
	emailService email.Service,
	emailTemplateService *EmailTemplateService,
	tenantManager *tenant.Manager,
	logger *logging.ChanneledLogger,
) *EmailWorker {
	return &EmailWorker{
		emailService:         emailService,
		emailTemplateService: emailTemplateService,
		tenantManager:        tenantManager,
		logger:               logger,
		wake:                 make(chan string, emailWakeBuffer),
		now:                  func() time.Time { return time.Now().UTC() },
	}
}

// Message makes the outbox row of an email that a repository stores in the transaction of
// the write it reports. Call Wake once that write has landed.
func (w *EmailWorker) Message(job EmailJob) *emailoutbox.Message {
	now := w.now()
	data := job.Data
	if job.ReplyTo != "" {
		data = make(map[string]any, len(job.Data)+1)
		for k, v := range job.Data {
			data[k] = v
		}
		data[emailoutbox.ReplyToKey] = job.ReplyTo
	}
	return &emailoutbox.Message{
		ID:           security.GenerateULID(),
		Category:     job.Category,
		TemplateName: job.TemplateName,
		Recipients:   job.To,
		Data:         data,
		Status:       emailoutbox.StatusPending,
		NextRunAt:    now,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
}

// Wake sends a tenant's new rows at once; without it the sweep sends them within
// emailOutboxSweepInterval.
func (w *EmailWorker) Wake(tenantID string) {
	select {
	case w.wake <- tenantID:
	default:
		// Wakes are pending already; the sweep sends this row.
	}
}

// Enqueue stores the email in the tenant's outbox and wakes the worker for that tenant.
// A nil error means the email is durably queued.
func (w *EmailWorker) Enqueue(tenantCtx *tenant.Context, job EmailJob) error {
	message := w.Message(job)
	if err := tenantCtx.EmailOutboxRepo().Create(tenantCtx.TenantID, message); err != nil {
		return fmt.Errorf("failed to queue %s email: %w", job.TemplateName, err)
	}
	w.logger.System().Debug("Email queued", "tenantId", tenantCtx.TenantID, "template", job.TemplateName, "emailId", message.ID)
	w.Wake(tenantCtx.TenantID)
	return nil
}

// Start sends due rows until ctx is done: every active tenant at once and then every
// emailOutboxSweepInterval, and a woken tenant as soon as it has a new row.
func (w *EmailWorker) Start(ctx context.Context) {
	ticker := time.NewTicker(emailOutboxSweepInterval)
	defer ticker.Stop()

	w.logger.System().Info("Email worker active", "sweepSeconds", emailOutboxSweepInterval.Seconds())

	w.runPass(ctx)

	for {
		select {
		case <-ctx.Done():
			w.logger.System().Info("Email worker stopping...")
			return
		case <-ticker.C:
			w.runPass(ctx)
		case tenantID := <-w.wake:
			w.processTenant(ctx, tenantID, false)
		}
	}
}

// runPass sends the due rows of every active tenant. The first pass of each day also
// purges old rows.
func (w *EmailWorker) runPass(ctx context.Context) {
	activeTenants, err := w.getActiveTenantIDs()
	if err != nil {
		w.logger.System().Error("Email worker failed to get active tenants", "error", err)
		return
	}

	day := w.now().Format(time.DateOnly)
	purge := day != w.lastPurgeDay
	w.lastPurgeDay = day

	for _, tenantID := range activeTenants {
		select {
		case <-ctx.Done():
			return
		default:
			w.processTenant(ctx, tenantID, purge)
		}
	}
}

// processTenant sends one tenant's due rows. A tenant whose context cannot be had is
// skipped for this pass.
func (w *EmailWorker) processTenant(ctx context.Context, tenantID string, purge bool) {
	defer utilities.Recover("email outbox "+tenantID, w.logger.System(), nil)

	tenantCtx, err := w.tenantManager.NewContextFromID(tenantID)
	if err != nil {
		w.logger.System().Warn("Email worker skipped a tenant: no context", "tenantId", tenantID, "error", err)
		return
	}
	repo := tenantCtx.EmailOutboxRepo()
	now := w.now()

	if reset, err := repo.ResetStaleSending(tenantID, now.Add(-emailOutboxStaleSending), emailOutboxMaxAttempts, now); err != nil {
		w.logger.System().Error("Failed to reset interrupted emails", "tenantId", tenantID, "error", err)
	} else if reset > 0 {
		w.logger.System().Warn("Interrupted emails returned to the outbox", "tenantId", tenantID, "count", reset)
	}

	if purge {
		if purged, err := repo.PurgeBefore(tenantID, now.Add(-emailOutboxRetention)); err != nil {
			w.logger.System().Error("Failed to purge old outbox emails", "tenantId", tenantID, "error", err)
		} else if purged > 0 {
			w.logger.System().Info("Purged old outbox emails", "tenantId", tenantID, "count", purged)
		}
	}

	due, err := repo.FindDue(tenantID, now, emailOutboxBatch)
	if err != nil {
		w.logger.System().Error("Failed to read due outbox emails", "tenantId", tenantID, "error", err)
		return
	}
	for _, message := range due {
		select {
		case <-ctx.Done():
			return
		default:
			w.sendMessage(tenantCtx, repo, message)
		}
	}
}

// sendMessage claims, compiles and sends one row. A panic counts as a failed attempt,
// and the next row is still sent.
func (w *EmailWorker) sendMessage(tenantCtx *tenant.Context, repo repositories.EmailOutboxRepository, message *emailoutbox.Message) {
	tenantID := tenantCtx.TenantID
	claimed, err := repo.Claim(tenantID, message.ID, w.now())
	if err != nil {
		w.logger.System().Error("Failed to claim outbox email", "tenantId", tenantID, "emailId", message.ID, "error", err)
		return
	}
	if !claimed {
		return // another worker has it
	}
	attempt := message.Attempts + 1

	defer utilities.Recover("email send "+tenantID, w.logger.System(), func(v any) {
		w.recordFailure(repo, tenantID, message, attempt, fmt.Errorf("panic while sending: %v", v))
	})

	if err := w.send(tenantCtx, message); err != nil {
		w.recordFailure(repo, tenantID, message, attempt, err)
		return
	}
	if err := repo.MarkSent(tenantID, message.ID, w.now()); err != nil {
		w.logger.System().Error("Failed to mark outbox email sent", "tenantId", tenantID, "emailId", message.ID, "error", err)
	}
	w.logger.System().Info("Email successfully dispatched", "tenantId", tenantID, "template", message.TemplateName, "emailId", message.ID, "attempt", attempt)
}

func (w *EmailWorker) send(tenantCtx *tenant.Context, message *emailoutbox.Message) error {
	templateConfig, err := w.emailTemplateService.GetTemplate(tenantCtx.TenantID, message.Category, message.TemplateName)
	if err != nil {
		return fmt.Errorf("failed to retrieve template schema: %w", err)
	}

	compiledSubject, finalHTML, err := w.emailTemplateService.Compile(templateConfig, message.Data, tenantCtx.Config.BrandConfig, TenantSiteBase(tenantCtx))
	if err != nil {
		return fmt.Errorf("failed to compile email: %w", err)
	}

	if err := w.emailService.SendDynamicHTML(tenantCtx.TenantID, message.Recipients, message.ReplyTo(), compiledSubject, finalHTML, message.ID); err != nil {
		return fmt.Errorf("dispatch failed: %w", err)
	}
	return nil
}

// recordFailure fails the row when the error is permanent or the attempts are used up,
// and otherwise schedules the next attempt.
func (w *EmailWorker) recordFailure(repo repositories.EmailOutboxRepository, tenantID string, message *emailoutbox.Message, attempt int, sendErr error) {
	now := w.now()
	if isPermanentEmailError(sendErr) || attempt >= emailOutboxMaxAttempts {
		if err := repo.MarkFailed(tenantID, message.ID, sendErr.Error(), now); err != nil {
			w.logger.System().Error("Failed to mark outbox email failed", "tenantId", tenantID, "emailId", message.ID, "error", err)
		}
		w.logger.System().Error("Email permanently failed", "tenantId", tenantID, "template", message.TemplateName, "emailId", message.ID, "attempt", attempt, "error", sendErr)
		return
	}

	next := now.Add(emailOutboxBackoff[attempt-1])
	if err := repo.MarkRetry(tenantID, message.ID, next, sendErr.Error(), now); err != nil {
		w.logger.System().Error("Failed to schedule outbox email retry", "tenantId", tenantID, "emailId", message.ID, "error", err)
	}
	w.logger.System().Warn("Email send failed; will retry", "tenantId", tenantID, "template", message.TemplateName, "emailId", message.ID, "attempt", attempt, "nextAttempt", next, "error", sendErr)
}

func isPermanentEmailError(err error) bool {
	msg := err.Error()
	for _, permanent := range permanentEmailErrors {
		if strings.Contains(msg, permanent) {
			return true
		}
	}
	return false
}

// getActiveTenantIDs retrieves the list of tenants with 'active' status.
func (w *EmailWorker) getActiveTenantIDs() ([]string, error) {
	registry, err := tenant.LoadTenantRegistry()
	if err != nil {
		return nil, err
	}

	active := make([]string, 0)
	for id, info := range registry.Tenants {
		if info.Status == "active" {
			active = append(active, id)
		}
	}
	return active, nil
}
