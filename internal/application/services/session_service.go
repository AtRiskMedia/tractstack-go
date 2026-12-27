// Package services provides application-level orchestration services
package services

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/user"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// SessionService manages user sessions, fingerprints, and visits.
type SessionService struct {
	beliefBroadcaster *BeliefBroadcastService
	logger            *logging.ChanneledLogger
}

// NewSessionService creates a new instance of SessionService.
func NewSessionService(beliefBroadcaster *BeliefBroadcastService, logger *logging.ChanneledLogger) *SessionService {
	return &SessionService{
		beliefBroadcaster: beliefBroadcaster,
		logger:            logger,
	}
}

// SessionResult represents the outcome of a session processing operation.
// It never carries a profile or a profile token: a session id is not a credential.
type SessionResult struct {
	FingerprintID string `json:"fingerprint"`
	// FingerprintToken is what the tractstack_fingerprint cookie stores: the id signed
	// for this tenant (security.SignFingerprint). Only a signed cookie restores a session.
	FingerprintToken string   `json:"fingerprintToken"`
	VisitID          string   `json:"visitId"`
	SessionID        string   `json:"sessionId"`
	Consent          string   `json:"consent"`
	Restored         bool     `json:"restored"`
	AffectedPanes    []string `json:"affectedPanes"`
	Success          bool     `json:"success"`
	Error            string   `json:"error,omitempty"`
}

// VisitRequest contains data for recording a new visit.
// Unknown keys (an old client's encryptedEmail, encryptedCode, tractstack_session_id or
// fingerprintId) are ignored: such a request gets an ordinary visit.
type VisitRequest struct {
	SessionID *string `json:"sessionId,omitempty"`
	// FingerprintToken is the visitor's signed fingerprint cookie. The browser sends it
	// in the body because the cookie itself does not reach Go on another hostname.
	FingerprintToken string  `json:"fingerprintToken,omitempty"`
	StoryfragmentID  *string `json:"storyfragmentId,omitempty"`
	Consent          *string `json:"consent,omitempty"`
	// Arrival is where the visitor came from, sent with the first page of a visit.
	Arrival *Arrival `json:"arrival,omitempty"`
}

// SessionResponse represents the data returned to the client after session processing.
type SessionResponse struct {
	Fingerprint string `json:"fingerprint"`
	VisitID     string `json:"visitId"`
}

// VisitRowData represents a single row of visit data.
type VisitRowData struct {
	ID            string
	FingerprintID string
	CampaignID    *string
	CreatedAt     time.Time
}

// ProcessVisitRequest handles an incoming visit request and updates session state.
func (s *SessionService) ProcessVisitRequest(req *VisitRequest, storyfragmentID string, tenantCtx *tenant.Context) *SessionResult {
	if req.SessionID == nil {
		return &SessionResult{Success: false, Error: "session ID required"}
	}
	sessionID := *req.SessionID

	var consentValue string
	if req.Consent != nil {
		consentValue = *req.Consent
	} else {
		consentValue = "unknown"
	}

	// An existing session: same-session restoration
	if existingSession, exists := tenantCtx.CacheManager.GetSession(tenantCtx.TenantID, sessionID); exists {
		return s.processExistingSession(s.arriveAgain(tenantCtx, existingSession, req.Arrival), sessionID, storyfragmentID, consentValue, tenantCtx)
	}

	// A session this server lost (a restart): the same visitor, with their answers
	if req.FingerprintToken != "" {
		found, err := RestoreVisitorSession(tenantCtx, s.logger, sessionID, req.FingerprintToken)
		if err != nil {
			// Not knowing is not a new visitor: the browser asks again and keeps its token.
			return &SessionResult{Success: false, Error: "failed to look up the visitor"}
		}
		if found {
			if restored, exists := tenantCtx.CacheManager.GetSession(tenantCtx.TenantID, sessionID); exists {
				return s.processExistingSession(s.arriveAgain(tenantCtx, restored, req.Arrival), sessionID, storyfragmentID, consentValue, tenantCtx)
			}
		}
	}

	// A visitor whose browser had done nothing when the server lost them has no row to be
	// found by. Their signed id says who they are all the same.
	if tenantCtx.Config != nil {
		if fingerprintID, signed := security.VerifyFingerprintToken(tenantCtx.TenantID, req.FingerprintToken, tenantCtx.Config.JWTSecret); signed {
			return s.newVisitor(sessionID, consentValue, fingerprintID, req.Arrival, tenantCtx)
		}
	}

	// A new session: warming
	return s.processSessionWarming(sessionID, consentValue, req.Arrival, tenantCtx)
}

func (s *SessionService) processExistingSession(session *types.SessionData, sessionID, storyfragmentID, consent string, tenantCtx *tenant.Context) *SessionResult {
	// For existing sessions, check if user has beliefs that affect this storyfragment
	beforeBeliefs := make(map[string][]string) // Page always renders empty initially
	afterBeliefs := make(map[string][]string)  // User's actual beliefs

	if fpState, exists := tenantCtx.CacheManager.GetFingerprintState(tenantCtx.TenantID, session.FingerprintID); exists {
		afterBeliefs = fpState.HeldBeliefs
	}

	affectedPanes := s.beliefBroadcaster.CalculateBeliefDiff(tenantCtx.TenantID, storyfragmentID, beforeBeliefs, afterBeliefs)
	restored := len(affectedPanes) > 0

	s.logger.Auth().Debug("Restoration calculation result",
		"sessionId", sessionID,
		"storyfragmentId", storyfragmentID,
		"affectedPanes", affectedPanes,
		"restored", restored)

	return &SessionResult{
		Success:          true,
		SessionID:        sessionID,
		FingerprintID:    session.FingerprintID,
		FingerprintToken: signFingerprint(tenantCtx, session.FingerprintID),
		VisitID:          session.VisitID,
		Consent:          consent,
		Restored:         restored,
		AffectedPanes:    affectedPanes,
	}
}

// signFingerprint signs a fingerprint id for the tenant's cookie.
func signFingerprint(tenantCtx *tenant.Context, fingerprintID string) string {
	if tenantCtx.Config == nil {
		return ""
	}
	return security.SignFingerprint(tenantCtx.TenantID, fingerprintID, tenantCtx.Config.JWTSecret)
}

func (s *SessionService) processSessionWarming(sessionID, consent string, arrival *Arrival, tenantCtx *tenant.Context) *SessionResult {
	return s.newVisitor(sessionID, consent, security.GenerateULID(), arrival, tenantCtx)
}

// newVisitor starts a session for a visitor with no rows. None are written: most requests
// that make one are a crawler's, and never do anything.
func (s *SessionService) newVisitor(sessionID, consent, fingerprintID string, arrival *Arrival, tenantCtx *tenant.Context) *SessionResult {
	visitID := security.GenerateULID()
	unwritten := &types.UnwrittenVisit{ArrivedAt: time.Now().UTC()}
	by := s.arrivedByLink(tenantCtx, arrival)
	if by != nil {
		unwritten.CampaignID = by.campaignID
	} else if arrival != nil {
		unwritten.ReferrerHost = arrival.ReferrerHost
	}

	// A fingerprint made just now holds nothing, so there is nothing to load for it.
	tenantCtx.CacheManager.SetFingerprintState(tenantCtx.TenantID, &types.FingerprintState{
		FingerprintID: fingerprintID,
		HeldBeliefs:   make(map[string][]string),
		HeldBadges:    make(map[string]string),
		LastActivity:  time.Now().UTC(),
	})
	if err := s.updateCacheStates(tenantCtx, sessionID, fingerprintID, visitID, nil); err != nil {
		return &SessionResult{Success: false, Error: "failed to create session"}
	}
	if session, ok := tenantCtx.CacheManager.GetSession(tenantCtx.TenantID, sessionID); ok {
		next := *session
		next.Unwritten = unwritten
		tenantCtx.CacheManager.SetSession(tenantCtx.TenantID, &next)
	}
	if by != nil {
		openPath(tenantCtx, fingerprintID, by.beliefSlug, by.answer)
	}

	return &SessionResult{
		Success:          true,
		SessionID:        sessionID,
		FingerprintID:    fingerprintID,
		FingerprintToken: signFingerprint(tenantCtx, fingerprintID),
		VisitID:          visitID,
		Consent:          consent,
		Restored:         false,
	}
}

// HandleVisitCreation ensures a visit record exists for the given fingerprint.
func (s *SessionService) HandleVisitCreation(fingerprintID string, _ bool, tenantCtx *tenant.Context) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if latestVisit, err := s.GetLatestVisitByFingerprint(fingerprintID, tenantCtx); err == nil && latestVisit != nil {
		if time.Since(latestVisit.CreatedAt) < 2*time.Hour {
			return latestVisit.ID, nil
		}
	}

	return s.createVisit(ctx, tenantCtx, fingerprintID, nil)
}

// createVisit records a visit, with the campaign it came by when that is known.
func (s *SessionService) createVisit(ctx context.Context, tenantCtx *tenant.Context, fingerprintID string, by *arrivedBy) (string, error) {
	visitID := security.GenerateULID()
	var campaignID *string
	if by != nil {
		campaignID = &by.campaignID
	}
	const query = `INSERT INTO visits (id, fingerprint_id, campaign_id, created_at) VALUES (?, ?, ?, ?)`
	if _, err := tenantCtx.Database.Conn.ExecContext(ctx, query, visitID, fingerprintID, campaignID, time.Now().UTC()); err != nil {
		return "", fmt.Errorf("failed to create visit: %w", err)
	}
	return visitID, nil
}

// GetLatestVisitByFingerprint retrieves the most recent visit for a fingerprint.
func (s *SessionService) GetLatestVisitByFingerprint(fingerprintID string, tenantCtx *tenant.Context) (*VisitRowData, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	query := `SELECT id, fingerprint_id, campaign_id, created_at
              FROM visits
              WHERE fingerprint_id = ?
              ORDER BY created_at DESC
              LIMIT 1`

	row := tenantCtx.Database.Conn.QueryRowContext(ctx, query, fingerprintID)

	var visit VisitRowData
	var campaignID sql.NullString

	err := row.Scan(&visit.ID, &visit.FingerprintID, &campaignID, &visit.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to scan visit: %w", err)
	}

	if campaignID.Valid {
		visit.CampaignID = &campaignID.String
	}

	return &visit, nil
}

// CreateFingerprint creates a new fingerprint record.
func (s *SessionService) CreateFingerprint(fingerprintID string, leadID *string, tenantCtx *tenant.Context) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	query := `INSERT INTO fingerprints (id, lead_id, created_at) VALUES (?, ?, ?)`
	_, err := tenantCtx.Database.Conn.ExecContext(ctx, query, fingerprintID, leadID, time.Now().UTC())
	return err
}

// FindFingerprintByLeadID looks up a fingerprint ID associated with a lead.
func (s *SessionService) FindFingerprintByLeadID(leadID string, tenantCtx *tenant.Context) (*string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var fingerprintID string
	query := `SELECT id FROM fingerprints WHERE lead_id = ? LIMIT 1`
	err := tenantCtx.Database.Conn.QueryRowContext(ctx, query, leadID).Scan(&fingerprintID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to find the lead's fingerprint: %w", err)
	}
	return &fingerprintID, nil
}

// GetLeadByFingerprint retrieves the lead associated with a fingerprint.
func (s *SessionService) GetLeadByFingerprint(fingerprintID string, tenantCtx *tenant.Context) (*user.Lead, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	query := `
		SELECT l.id, l.first_name, l.email, l.password_hash, l.contact_persona, l.short_bio, l.encrypted_email, l.created_at, l.changed
		FROM leads l
		JOIN fingerprints f ON l.id = f.lead_id
		WHERE f.id = ?
		LIMIT 1
	`

	var lead user.Lead
	var shortBio, encryptedEmail sql.NullString
	var changed sql.NullTime

	err := tenantCtx.Database.Conn.QueryRowContext(ctx, query, fingerprintID).Scan(
		&lead.ID,
		&lead.FirstName,
		&lead.Email,
		&lead.PasswordHash,
		&lead.ContactPersona,
		&shortBio,
		&encryptedEmail,
		&lead.CreatedAt,
		&changed,
	)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get lead by fingerprint: %w", err)
	}

	if shortBio.Valid {
		lead.ShortBio = shortBio.String
	}
	if encryptedEmail.Valid {
		lead.EncryptedEmail = encryptedEmail.String
	}
	if changed.Valid {
		lead.Changed = changed.Time
	}

	return &lead, nil
}

// GetLeadByID retrieves a lead by their ID.
func (s *SessionService) GetLeadByID(leadID string, tenantCtx *tenant.Context) (*user.Lead, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	query := `
		SELECT id, first_name, email, password_hash, contact_persona, short_bio, encrypted_email, created_at, changed
		FROM leads
		WHERE id = ?
		LIMIT 1
	`

	var lead user.Lead
	var shortBio, encryptedEmail sql.NullString
	var changed sql.NullTime

	err := tenantCtx.Database.Conn.QueryRowContext(ctx, query, leadID).Scan(
		&lead.ID,
		&lead.FirstName,
		&lead.Email,
		&lead.PasswordHash,
		&lead.ContactPersona,
		&shortBio,
		&encryptedEmail,
		&lead.CreatedAt,
		&changed,
	)

	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("lead not found")
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get lead by ID: %w", err)
	}

	if shortBio.Valid {
		lead.ShortBio = shortBio.String
	}
	if encryptedEmail.Valid {
		lead.EncryptedEmail = encryptedEmail.String
	}
	if changed.Valid {
		lead.Changed = changed.Time
	}

	return &lead, nil
}

// ValidateLeadCredentials checks an email and codeword. A wrong codeword and an unknown
// email both run one bcrypt (a fixed dummy hash for the unknown email) and both return
// ErrInvalidLeadCredentials; ErrLeadBusy means the bcrypt gate was full.
func (s *SessionService) ValidateLeadCredentials(email, password string, tenantCtx *tenant.Context) (*user.Lead, error) {
	s.logger.Auth().Info("Validating lead credentials")

	lead, err := s.GetLeadByEmail(email, tenantCtx)
	if err != nil {
		s.logger.Auth().Error("Lead lookup failed", "error", err)
		return nil, err
	}

	hash := leadDummyHash()
	if lead != nil {
		hash = lead.PasswordHash
	}
	ok, err := leadBcrypt.matches(hash, password)
	if err != nil {
		s.logger.Auth().Warn("Lead codeword check refused: bcrypt slots busy")
		return nil, err
	}
	if lead == nil {
		s.logger.Auth().Error("Lead lookup failed", "error", "lead not found")
		return nil, ErrInvalidLeadCredentials
	}
	if !ok {
		s.logger.Auth().Error("Password validation failed", "leadId", lead.ID)
		return nil, ErrInvalidLeadCredentials
	}

	s.logger.Auth().Info("Lead credentials validated successfully", "leadId", lead.ID)
	return lead, nil
}

// GetLeadByEmail retrieves a lead by email, by the rule of LeadRepo().FindByEmail.
func (s *SessionService) GetLeadByEmail(email string, tenantCtx *tenant.Context) (*user.Lead, error) {
	lead, err := tenantCtx.LeadRepo().FindByEmail(email)
	if err != nil {
		return nil, fmt.Errorf("failed to get lead by email: %w", err)
	}
	return lead, nil
}

// linkLead puts a lead on a visitor row that names none. A row that names a lead keeps it.
func linkLead(tenantCtx *tenant.Context, fingerprintID, leadID string) error {
	ctx, cancel := database.QueryContext()
	defer cancel()
	if _, err := tenantCtx.Database.Conn.ExecContext(ctx, `UPDATE fingerprints SET lead_id = ? WHERE id = ? AND COALESCE(lead_id, '') = ''`, leadID, fingerprintID); err != nil {
		return fmt.Errorf("failed to link the lead to the visitor: %w", err)
	}
	return nil
}

// HandleProfileSession manages the synchronization of a user profile with an active web session.
func (s *SessionService) HandleProfileSession(tenantCtx *tenant.Context, profile *user.Profile, sessionID string) (*SessionResponse, error) {
	s.logger.Auth().Debug("HandleProfileSession ENTRY",
		"sessionId", sessionID,
		"leadId", profile.LeadID,
		"tenantId", tenantCtx.TenantID)

	if err := WriteVisitor(tenantCtx, sessionID); err != nil {
		return nil, err
	}
	var fingerprintID string

	existingFpID, err := s.FindFingerprintByLeadID(profile.LeadID, tenantCtx)
	if err != nil {
		return nil, err
	}
	if existingFpID != nil {
		fingerprintID = *existingFpID
		s.logger.Auth().Debug("HandleProfileSession EXISTING_FINGERPRINT_FOUND",
			"sessionId", sessionID,
			"leadId", profile.LeadID,
			"existingFingerprintId", fingerprintID)
	} else {
		if existingSession, exists := tenantCtx.CacheManager.GetSession(tenantCtx.TenantID, sessionID); exists {
			fingerprintID = existingSession.FingerprintID
			s.logger.Auth().Debug("HandleProfileSession USING_SESSION_FINGERPRINT",
				"sessionId", sessionID,
				"leadId", profile.LeadID,
				"sessionFingerprintId", fingerprintID)
		} else {
			fingerprintID = security.GenerateULID()
			s.logger.Auth().Debug("HandleProfileSession GENERATED_NEW_FINGERPRINT",
				"sessionId", sessionID,
				"leadId", profile.LeadID,
				"newFingerprintId", fingerprintID)
		}
	}

	isNew := true
	if err := s.CreateFingerprint(fingerprintID, &profile.LeadID, tenantCtx); err != nil {
		isNew = false
		if !strings.Contains(err.Error(), "UNIQUE constraint failed") {
			s.logger.Auth().Debug("HandleProfileSession CREATE_FINGERPRINT_FAILED",
				"sessionId", sessionID,
				"leadId", profile.LeadID,
				"fingerprintId", fingerprintID,
				"error", err.Error())
			return nil, fmt.Errorf("failed to create fingerprint: %w", err)
		}
		s.logger.Auth().Debug("HandleProfileSession FINGERPRINT_ALREADY_EXISTS",
			"sessionId", sessionID,
			"leadId", profile.LeadID,
			"fingerprintId", fingerprintID)
		// They browsed before they made a profile, so their row is there and names no lead.
		// Those visits are theirs: without this the lead is never a known visitor.
		if err := linkLead(tenantCtx, fingerprintID, profile.LeadID); err != nil {
			return nil, err
		}
	}

	var visitID string
	if existingSession, exists := tenantCtx.CacheManager.GetSession(tenantCtx.TenantID, sessionID); exists {
		visitID = existingSession.VisitID
		s.logger.Auth().Debug("HandleProfileSession USING_EXISTING_VISIT",
			"sessionId", sessionID,
			"leadId", profile.LeadID,
			"fingerprintId", fingerprintID,
			"existingVisitId", visitID)
	} else {
		var err error
		visitID, err = s.HandleVisitCreation(fingerprintID, true, tenantCtx)
		if err != nil {
			s.logger.Auth().Debug("HandleProfileSession VISIT_CREATION_FAILED",
				"sessionId", sessionID,
				"leadId", profile.LeadID,
				"fingerprintId", fingerprintID,
				"error", err.Error())
			return nil, fmt.Errorf("failed to create visit: %w", err)
		}
		s.logger.Auth().Debug("HandleProfileSession CREATED_NEW_VISIT",
			"sessionId", sessionID,
			"leadId", profile.LeadID,
			"fingerprintId", fingerprintID,
			"newVisitId", visitID)
	}

	heldBeliefsCount := 0
	touched := tenantCtx.CacheManager.UpdateFingerprintState(tenantCtx.TenantID, fingerprintID, func(next *types.FingerprintState) bool {
		next.LastActivity = time.Now().UTC()
		heldBeliefsCount = len(next.HeldBeliefs)
		return true
	})
	if touched {
		s.logger.Auth().Debug("HandleProfileSession PRESERVED_EXISTING_BELIEFS",
			"fingerprintId", fingerprintID,
			"existingBeliefCount", heldBeliefsCount)
	} else {
		// Cache miss - load the stored beliefs; a fingerprint made just now holds none.
		beliefs := make(map[string][]string)
		if !isNew {
			loadedBeliefs, err := tenantCtx.EventRepo().LoadFingerprintBeliefs(fingerprintID)
			if err != nil {
				return nil, fmt.Errorf("failed to load the visitor's stored answers: %w", err)
			}
			beliefs = loadedBeliefs
			s.logger.Auth().Debug("HandleProfileSession LOADED_DB_BELIEFS",
				"fingerprintId", fingerprintID,
				"beliefCount", len(beliefs))
		}

		tenantCtx.CacheManager.SetFingerprintState(tenantCtx.TenantID, &types.FingerprintState{
			FingerprintID: fingerprintID,
			LeadID:        &profile.LeadID,
			HeldBeliefs:   beliefs,
			HeldBadges:    make(map[string]string),
			LastActivity:  time.Now().UTC(),
		})
		heldBeliefsCount = len(beliefs)
	}

	sessionData := &types.SessionData{
		SessionID:     sessionID,
		FingerprintID: fingerprintID,
		VisitID:       visitID,
		LeadID:        &profile.LeadID,
		LastActivity:  time.Now().UTC(),
		CreatedAt:     time.Now().UTC(),
		ExpiresAt:     time.Now().UTC().Add(24 * time.Hour),
		IsExpired:     false,
	}

	tenantCtx.CacheManager.SetSession(tenantCtx.TenantID, sessionData)
	s.logger.Auth().Debug("HandleProfileSession SESSION_CACHE_UPDATED",
		"sessionId", sessionID,
		"leadId", profile.LeadID,
		"fingerprintId", fingerprintID,
		"visitId", visitID)

	s.logger.Auth().Debug("HandleProfileSession FINGERPRINT_CACHE_UPDATED",
		"sessionId", sessionID,
		"leadId", profile.LeadID,
		"fingerprintId", fingerprintID,
		"heldBeliefsCount", heldBeliefsCount)

	visitState := &types.VisitState{
		VisitID:       visitID,
		FingerprintID: fingerprintID,
		StartTime:     time.Now().UTC(),
		CreatedAt:     time.Now().UTC(),
		LastActivity:  time.Now().UTC(),
	}
	tenantCtx.CacheManager.SetVisitState(tenantCtx.TenantID, visitState)
	s.logger.Auth().Debug("HandleProfileSession VISIT_CACHE_UPDATED",
		"sessionId", sessionID,
		"leadId", profile.LeadID,
		"fingerprintId", fingerprintID,
		"visitId", visitID)

	s.logger.Auth().Debug("HandleProfileSession COMPLETE_SUCCESS",
		"sessionId", sessionID,
		"leadId", profile.LeadID,
		"fingerprintId", fingerprintID,
		"visitId", visitID)

	return &SessionResponse{
		Fingerprint: fingerprintID,
		VisitID:     visitID,
	}, nil
}

func (s *SessionService) updateCacheStates(tenantCtx *tenant.Context, sessionID, fingerprintID, visitID string, leadID *string) error {
	return CacheVisitorSession(tenantCtx, s.logger, sessionID, fingerprintID, visitID, leadID)
}

// RestoreVisitorSession brings back a session that is not in memory from the visitor's
// signed fingerprint token: the same fingerprint, its latest visit and its stored
// beliefs. An unsigned or tampered token is ignored without a query. It reports whether
// the session was restored. An error means the database did not answer: the visitor may
// be known, and nothing is cached.
func RestoreVisitorSession(tenantCtx *tenant.Context, logger *logging.ChanneledLogger, sessionID, fingerprintToken string) (bool, error) {
	if tenantCtx.Database == nil || tenantCtx.Config == nil {
		return false, nil
	}
	fingerprintID, signed := security.VerifyFingerprintToken(tenantCtx.TenantID, fingerprintToken, tenantCtx.Config.JWTSecret)
	if !signed {
		return false, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var dbLeadID, campaignID sql.NullString
	var latestVisitID string
	query := `
		SELECT f.lead_id, v.id, v.campaign_id
		FROM fingerprints f
		JOIN visits v ON f.id = v.fingerprint_id
		WHERE f.id = ?
		ORDER BY v.created_at DESC
		LIMIT 1`
	err := tenantCtx.Database.Conn.QueryRowContext(ctx, query, fingerprintID).Scan(&dbLeadID, &latestVisitID, &campaignID)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		logger.Auth().Error("Failed to look up a returning visitor", "error", err, "fingerprintId", fingerprintID, "tenantId", tenantCtx.TenantID)
		return false, fmt.Errorf("failed to look up the visitor: %w", err)
	}

	var leadID *string
	if dbLeadID.Valid && dbLeadID.String != "" {
		leadID = &dbLeadID.String
	}
	if err := CacheVisitorSession(tenantCtx, logger, sessionID, fingerprintID, latestVisitID, leadID); err != nil {
		return false, err
	}

	if campaignID.String != "" {
		if err := reopenPath(ctx, tenantCtx, fingerprintID, latestVisitID); err != nil {
			logger.Analytics().Warn("The path of a campaign link was not opened again", "tenantId", tenantCtx.TenantID, "error", err)
		}
	}

	logger.Tenant().Info("Restored session from fingerprint token",
		"sessionId", sessionID,
		"fingerprintId", fingerprintID,
		"visitId", latestVisitID,
		"tenantId", tenantCtx.TenantID)
	return true, nil
}

// CacheVisitorSession puts a visitor's session in the cache together with everything a
// session needs: the fingerprint's belief state (kept when it is already cached; else
// created, with the visitor's stored beliefs loaded from the database) and the visit
// state. Every path that makes or restores a session goes through it, so a session
// never exists without its belief state. When the stored beliefs cannot be read it caches
// nothing: the visitor would go on without their answers.
func CacheVisitorSession(tenantCtx *tenant.Context, logger *logging.ChanneledLogger, sessionID, fingerprintID, visitID string, leadID *string) error {
	cacheManager := tenantCtx.CacheManager

	sessionData := &types.SessionData{
		SessionID:     sessionID,
		FingerprintID: fingerprintID,
		VisitID:       visitID,
		LeadID:        leadID,
		LastActivity:  time.Now().UTC(),
		CreatedAt:     time.Now().UTC(),
		ExpiresAt:     time.Now().UTC().Add(24 * time.Hour),
		IsExpired:     false,
	}

	touched := cacheManager.UpdateFingerprintState(tenantCtx.TenantID, fingerprintID, func(next *types.FingerprintState) bool {
		next.LastActivity = time.Now().UTC()
		return true
	})
	if !touched {
		// Cache miss - load the beliefs stored for this fingerprint
		beliefs, err := tenantCtx.EventRepo().LoadFingerprintBeliefs(fingerprintID)
		if err != nil {
			logger.Auth().Error("Failed to load fingerprint beliefs from database",
				"error", err.Error(),
				"fingerprintId", fingerprintID)
			return fmt.Errorf("failed to load the visitor's stored answers: %w", err)
		}
		logger.Auth().Debug("Loaded fingerprint beliefs from database",
			"fingerprintId", fingerprintID,
			"beliefCount", len(beliefs))

		cacheManager.SetFingerprintState(tenantCtx.TenantID, &types.FingerprintState{
			FingerprintID: fingerprintID,
			LeadID:        leadID,
			HeldBeliefs:   beliefs,
			HeldBadges:    make(map[string]string),
			LastActivity:  time.Now().UTC(),
		})
	}

	cacheManager.SetSession(tenantCtx.TenantID, sessionData)

	visitState := &types.VisitState{
		VisitID:       visitID,
		FingerprintID: fingerprintID,
		StartTime:     time.Now().UTC(),
		CreatedAt:     time.Now().UTC(),
		LastActivity:  time.Now().UTC(),
	}
	cacheManager.SetVisitState(tenantCtx.TenantID, visitState)
	return nil
}
