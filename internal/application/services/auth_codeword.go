package services

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	domainUser "github.com/AtRiskMedia/tractstack-go/internal/domain/user"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"golang.org/x/crypto/bcrypt"
)

// codewordResetTTL is how long an emailed codeword-reset link works (as the admin
// password reset).
const codewordResetTTL = 60 * time.Minute

// ErrCodewordResetInvalid is a reset token that is unknown, used or expired.
var ErrCodewordResetInvalid = errors.New("invalid or expired link")

// ErrCodewordRequired is a reset without a new codeword.
var ErrCodewordRequired = errors.New("codeword required")

func codewordTokenHash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// RequestCodewordReset emails a one-time codeword-reset link to the lead with this
// email. Nothing tells the caller whether that lead exists: an unknown email, no
// Resend or no link base all end quietly.
func (a *AuthService) RequestCodewordReset(email string, tenantCtx *tenant.Context, hasResend bool) {
	email = strings.TrimSpace(email)
	if email == "" || !hasResend || a.emailWorker == nil {
		return
	}
	lead, err := tenantCtx.LeadRepo().FindByEmail(email)
	if err != nil || lead == nil {
		return
	}
	base := TenantSiteBase(tenantCtx)
	if base == "" {
		return
	}
	raw, err := security.GenerateSecureToken(32)
	if err != nil {
		return
	}
	tokens := tenantCtx.LeadTokenRepo()
	_ = tokens.InvalidateFor(lead.ID, "reset")
	_ = tokens.PruneExpired()
	now := time.Now().UTC()
	if err := tokens.Store(&domainUser.LeadToken{
		ID:        security.GenerateULID(),
		LeadID:    lead.ID,
		Purpose:   "reset",
		TokenHash: codewordTokenHash(raw),
		ExpiresAt: now.Add(codewordResetTTL),
		CreatedAt: now,
	}); err != nil {
		a.logger.Auth().Error("Failed to store codeword reset token", "tenantId", tenantCtx.TenantID, "leadId", lead.ID, "error", err)
		return
	}
	if err := a.emailWorker.Enqueue(tenantCtx, EmailJob{
		To:           []string{lead.Email},
		Category:     "system",
		TemplateName: "lead-codeword-reset",
		Data: map[string]any{
			"FirstName":      lead.FirstName,
			"ResetURL":       fmt.Sprintf("%s/storykeep/profile?reset=%s", base, raw),
			"ExpiresMinutes": int(codewordResetTTL.Minutes()),
		},
	}); err != nil {
		a.logger.Auth().Error("Failed to queue codeword reset email", "tenantId", tenantCtx.TenantID, "leadId", lead.ID, "error", err)
	}
}

// CodewordTokenStatus reports whether a raw reset token is unused and unexpired.
func (a *AuthService) CodewordTokenStatus(raw string, tenantCtx *tenant.Context) bool {
	tok, err := tenantCtx.LeadTokenRepo().FindValidByHash(codewordTokenHash(raw))
	return err == nil && tok != nil
}

// ConsumeCodewordReset sets a new codeword from a reset token and returns the lead. The
// token is claimed first and only once, and the lead's other reset tokens are
// invalidated. The caller signs the lead in.
func (a *AuthService) ConsumeCodewordReset(raw, codeword string, tenantCtx *tenant.Context) (*domainUser.Lead, error) {
	if codeword == "" {
		return nil, ErrCodewordRequired
	}
	tokens := tenantCtx.LeadTokenRepo()
	tok, err := tokens.FindValidByHash(codewordTokenHash(raw))
	if err != nil || tok == nil {
		return nil, ErrCodewordResetInvalid
	}
	lead, err := tenantCtx.LeadRepo().FindByID(tok.LeadID)
	if err != nil || lead == nil {
		return nil, ErrCodewordResetInvalid
	}
	claimed, err := tokens.MarkUsed(tok.ID)
	if err != nil || !claimed {
		return nil, ErrCodewordResetInvalid
	}
	hashed, err := bcrypt.GenerateFromPassword([]byte(codeword), bcrypt.DefaultCost)
	if err != nil {
		return nil, fmt.Errorf("codeword hashing failed")
	}
	lead.PasswordHash = string(hashed)
	lead.Changed = time.Now().UTC()
	if err := tenantCtx.LeadRepo().Update(lead); err != nil {
		a.logger.Auth().Error("Failed to save the new codeword", "tenantId", tenantCtx.TenantID, "leadId", lead.ID, "error", err)
		return nil, fmt.Errorf("codeword could not be saved")
	}
	_ = tokens.InvalidateFor(lead.ID, "reset")
	return lead, nil
}
