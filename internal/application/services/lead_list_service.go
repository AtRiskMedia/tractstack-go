package services

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/user"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// The four things a lead can say about being written to (leads.contact_persona).
const (
	PreferenceMajor = "major"
	PreferenceAll   = "all"
	PreferenceOpen  = "open"
	PreferenceNone  = "none"
)

// Where a lead's preference came from (lead_consents.source).
const (
	ConsentList     = "list"
	ConsentProfile  = "profile"
	ConsentCheckout = "checkout"
	ConsentSandbox  = "sandbox"
	ConsentLeft     = "left"
	ConsentRemoved  = "removed"
)

const (
	maxConsentPage = 200
	maxConsentNote = 300
)

// ErrLeaveLink is a leave link that is not one this site made, or whose lead is gone.
var ErrLeaveLink = errors.New("this link does not work; ask us to take you off the list")

// ValidPreference reports whether a preference is one of the four.
func ValidPreference(preference string) bool {
	return slices.Contains([]string{PreferenceMajor, PreferenceAll, PreferenceOpen, PreferenceNone}, preference)
}

// NormaliseLeadEmail is how a new lead's email is stored.
func NormaliseLeadEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// Consent is one thing a lead said, or an admin did, about being written to. Rows are only
// ever added.
type Consent struct {
	LeadID     string
	Preference string
	Source     string
	Page       string
	// Note is what a sandbox visitor's draft was made from; empty for the rest.
	Note string
	// VisitorID ties the lead to a visitor for counting only. It never signs anyone in.
	VisitorID string
}

func clip(text string, most int) string {
	if runes := []rune(text); len(runes) > most {
		return string(runes[:most])
	}
	return text
}

// RecordConsent adds a row to a lead's consent history.
func RecordConsent(tenantCtx *tenant.Context, c Consent) error {
	ctx, cancel := database.QueryContext()
	defer cancel()
	_, err := tenantCtx.Database.Conn.ExecContext(ctx, `
		INSERT INTO lead_consents (id, lead_id, preference, source, page, note, visitor_id, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		security.GenerateULID(), c.LeadID, c.Preference, c.Source, clip(c.Page, maxConsentPage), clip(c.Note, maxConsentNote), c.VisitorID, sqlTime(time.Now()))
	if err != nil {
		return fmt.Errorf("failed to record consent: %w", err)
	}
	return nil
}

// JoinRequest is someone asking to be on the list, or, from the sandbox, to be written to.
type JoinRequest struct {
	FirstName string
	Email     string
	Source    string
	Page      string
	Note      string
	VisitorID string
}

// JoinResult says what the caller sends. The visitor is told the same whatever it holds.
type JoinResult struct {
	Lead *user.Lead
	// Welcome says a welcome email is due; Again that it is due however lately one was sent.
	Welcome, Again bool
}

// LeadListService keeps the mailing list. There is no second list: a subscriber is a lead.
type LeadListService struct {
	logger *logging.ChanneledLogger
}

// NewLeadListService creates the mailing-list service.
func NewLeadListService(logger *logging.ChanneledLogger) *LeadListService {
	return &LeadListService{logger: logger}
}

// Join puts someone on the list. A new lead gets a codeword nobody knows; they can choose
// one by "Forgot your codeword?". Someone already known keeps what they chose, unless it
// was None. Someone an admin removed stays removed. The same work is done for every email,
// so the time taken does not tell whether it was known.
func (s *LeadListService) Join(tenantCtx *tenant.Context, request JoinRequest) (*JoinResult, error) {
	codeword, err := security.GenerateSecureToken(32)
	if err != nil {
		return nil, err
	}
	hash, err := leadBcrypt.hash(codeword)
	if err != nil {
		return nil, err
	}
	email := NormaliseLeadEmail(request.Email)
	wanted := PreferenceMajor
	if request.Source == ConsentSandbox {
		wanted = PreferenceOpen
	}

	lead, err := tenantCtx.LeadRepo().FindByEmail(email)
	if err != nil {
		return nil, fmt.Errorf("lead lookup failed: %w", err)
	}
	result := &JoinResult{Lead: lead}
	if lead == nil {
		encryptedEmail, err := security.Encrypt(email, tenantCtx.Config.AESKey)
		if err != nil {
			return nil, fmt.Errorf("email encryption failed: %w", err)
		}
		now := time.Now().UTC()
		lead = &user.Lead{
			ID: security.GenerateULID(), FirstName: request.FirstName, Email: email, PasswordHash: hash,
			ContactPersona: wanted, EncryptedEmail: encryptedEmail, CreatedAt: now, Changed: now,
		}
		err = tenantCtx.LeadRepo().Store(lead)
		if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
			// Two joins with one email at once: this one is of a lead that now exists.
			if lead, err = tenantCtx.LeadRepo().FindByEmail(email); err == nil && lead == nil {
				err = errors.New("lead not found after a duplicate")
			}
		} else {
			result.Welcome = true
		}
		if err != nil {
			return nil, fmt.Errorf("failed to store the lead: %w", err)
		}
		result.Lead = lead
	} else if lead.ContactPersona == PreferenceNone {
		removed, err := s.removedByAdmin(tenantCtx, lead.ID)
		if err != nil {
			return nil, err
		}
		if !removed {
			if err := s.setPreference(tenantCtx, lead.ID, wanted); err != nil {
				return nil, err
			}
			lead.ContactPersona = wanted
			result.Welcome, result.Again = true, true
		}
	} else {
		result.Welcome = true
	}

	return result, RecordConsent(tenantCtx, Consent{
		LeadID: lead.ID, Preference: lead.ContactPersona, Source: request.Source, Page: request.Page, Note: request.Note, VisitorID: request.VisitorID,
	})
}

// removedByAdmin reports whether an admin took the lead off the list and the lead has not
// chosen for themselves, signed in, since.
func (s *LeadListService) removedByAdmin(tenantCtx *tenant.Context, leadID string) (bool, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()
	var source string
	err := tenantCtx.Database.Conn.QueryRowContext(ctx, `
		SELECT source FROM lead_consents WHERE lead_id = ? AND source IN ('removed', 'profile') ORDER BY id DESC LIMIT 1`, leadID).Scan(&source)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to read consent: %w", err)
	}
	return source == ConsentRemoved, nil
}

func (s *LeadListService) setPreference(tenantCtx *tenant.Context, leadID, preference string) error {
	ctx, cancel := database.QueryContext()
	defer cancel()
	if _, err := tenantCtx.Database.Conn.ExecContext(ctx, `UPDATE leads SET contact_persona = ?, changed = ? WHERE id = ?`, preference, time.Now().UTC(), leadID); err != nil {
		return fmt.Errorf("failed to save the preference: %w", err)
	}
	return nil
}

// Stop sets a lead's preference to None: they left by their link, or an admin removed them.
// It reports whether the lead exists.
func (s *LeadListService) Stop(tenantCtx *tenant.Context, leadID, source string) (bool, error) {
	lead, err := tenantCtx.LeadRepo().FindByID(leadID)
	if err != nil || lead == nil {
		return false, err
	}
	if err := s.setPreference(tenantCtx, leadID, PreferenceNone); err != nil {
		return true, err
	}
	return true, RecordConsent(tenantCtx, Consent{LeadID: leadID, Preference: PreferenceNone, Source: source})
}

// Leave takes the lead of a leave link off the list.
func (s *LeadListService) Leave(tenantCtx *tenant.Context, token string) error {
	leadID, mac, _ := strings.Cut(token, ".")
	want := leaveToken(tenantCtx, leadID)
	if want == "" || mac == "" || !hmac.Equal([]byte(token), []byte(want)) {
		return ErrLeaveLink
	}
	found, err := s.Stop(tenantCtx, leadID, ConsentLeft)
	if err == nil && !found {
		return ErrLeaveLink
	}
	return err
}

// leaveToken signs a lead's id for leaving the list and nothing else. It is no sign-in: no
// other route takes it.
func leaveToken(tenantCtx *tenant.Context, leadID string) string {
	if leadID == "" || tenantCtx.Config == nil || tenantCtx.Config.JWTSecret == "" {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(tenantCtx.Config.JWTSecret))
	mac.Write([]byte("tractstack-list-leave|" + tenantCtx.TenantID + "|" + leadID))
	return leadID + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:16])
}

// LeaveURL is the link in every email of the list; "" when the site has no address yet.
func LeaveURL(tenantCtx *tenant.Context, leadID string) string {
	base, token := TenantSiteBase(tenantCtx), leaveToken(tenantCtx, leadID)
	if base == "" || token == "" {
		return ""
	}
	return base + "/storykeep/profile?leave=" + token
}

// siteName is what a site calls itself in an email.
func siteName(tenantCtx *tenant.Context) string {
	if brand := tenantCtx.Config.BrandConfig; brand != nil {
		for _, name := range []string{brand.OGAuthor, brand.OGTitle, brand.AdminEmailName} {
			if name = strings.TrimSpace(name); name != "" {
				return name
			}
		}
	}
	return strings.TrimPrefix(strings.TrimPrefix(TenantSiteBase(tenantCtx), "https://"), "http://")
}

// SendListWelcome queues the welcome email. It never repeats the name that was typed: the
// form is open to anyone, and could otherwise send a stranger any words.
func (a *AuthService) SendListWelcome(tenantCtx *tenant.Context, lead *user.Lead) error {
	leave := LeaveURL(tenantCtx, lead.ID)
	if a.emailWorker == nil || leave == "" {
		return nil
	}
	return a.emailWorker.Enqueue(tenantCtx, EmailJob{
		To: []string{lead.Email}, Category: "system", TemplateName: "list-welcome",
		Data: map[string]any{"SiteName": siteName(tenantCtx), "LeaveURL": leave},
	})
}

// SaveProfile stores a signed-in lead's own changes to their name, bio and preference.
func (a *AuthService) SaveProfile(tenantCtx *tenant.Context, lead *user.Lead, firstName, bio, preference string) error {
	changed := preference != lead.ContactPersona
	lead.FirstName, lead.ShortBio, lead.ContactPersona, lead.Changed = firstName, bio, preference, time.Now().UTC()
	if err := tenantCtx.LeadRepo().Update(lead); err != nil {
		return fmt.Errorf("the profile could not be saved: %w", err)
	}
	if !changed {
		return nil
	}
	return RecordConsent(tenantCtx, Consent{LeadID: lead.ID, Preference: preference, Source: ConsentProfile})
}
