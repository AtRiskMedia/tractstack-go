// Package types defines user state and session data structures.
package types //nolint:revive

import (
	"sync"
	"time"
)

// SessionBeliefTarget identifies a specific session and story fragment pair for belief operations.
type SessionBeliefTarget struct {
	SessionID       string
	StoryfragmentID string
}

// TenantUserStateCache holds user state data for a single tenant
type TenantUserStateCache struct {
	// Fingerprint-related data with dedicated mutex
	FingerprintStates map[string]*FingerprintState
	KnownFingerprints map[string]bool
	FingerprintsMu    sync.RWMutex

	// Visit data with dedicated mutex
	VisitStates map[string]*VisitState
	VisitsMu    sync.RWMutex

	// Session-related data with dedicated mutex
	SessionStates         map[string]*SessionData
	FingerprintToSessions map[string][]string
	SessionsMu            sync.RWMutex

	// Belief context data with dedicated mutex
	SessionBeliefContexts map[string]*SessionBeliefContext
	BeliefContextsMu      sync.RWMutex

	// Belief registry data with dedicated mutex
	StoryfragmentBeliefRegistries map[string]*StoryfragmentBeliefRegistry
	BeliefRegistriesMu            sync.RWMutex

	// Cache metadata with dedicated mutex
	LastLoaded time.Time
	MetadataMu sync.RWMutex
}

// FingerprintState represents a user fingerprint's persistent state
type FingerprintState struct {
	FingerprintID string              `json:"fingerprintId"`
	LeadID        *string             `json:"leadId,omitempty"`
	HeldBeliefs   map[string][]string `json:"heldBeliefs"`
	HeldBadges    map[string]string   `json:"badges"`
	LastActivity  time.Time           `json:"lastActivity"`
}

// VisitState represents the state of a single visit session.
// Each visit tracks analytics and user journey data for a specific fingerprint.
type VisitState struct {
	VisitID       string    `json:"visitId"`
	FingerprintID string    `json:"fingerprintId"`
	CampaignID    *string   `json:"campaignId,omitempty"`
	Referrer      *Referrer `json:"referrer,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
	LastActivity  time.Time `json:"lastActivity"`
	StartTime     time.Time `json:"startTime"`
}

// SessionData represents ephemeral session state and serves as the coordination hub.
// Sessions link frontend/backend interactions and own references to both fingerprint and visit.
type SessionData struct {
	SessionID     string    `json:"sessionId"`
	FingerprintID string    `json:"fingerprintId"`
	VisitID       string    `json:"visitId"`
	LeadID        *string   `json:"leadId,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
	LastActivity  time.Time `json:"lastActivity"`
	ExpiresAt     time.Time `json:"expiresAt"`
	IsExpired     bool      `json:"isExpired"`
	// Unwritten holds what the visitor's rows will say while they have none. It is nil once
	// they are written, which is when the browser first does something.
	Unwritten *UnwrittenVisit `json:"-"`
}

// UnwrittenVisit is a visit nobody has yet shown to be a person's: a crawler never does.
type UnwrittenVisit struct {
	ArrivedAt time.Time
	// CampaignID is the campaign of the link they came by; ReferrerHost, without one, the
	// site that linked here.
	CampaignID   string
	ReferrerHost string
}

// SessionBeliefContext represents belief evaluation context for a session+storyfragment.
// This enables personalized content filtering based on user's held beliefs.
type SessionBeliefContext struct {
	TenantID        string    `json:"tenantId"`
	SessionID       string    `json:"sessionId"`
	StoryfragmentID string    `json:"storyfragmentId"`
	LastEvaluation  time.Time `json:"lastEvaluation"`
}

// Referrer contains tracking information for visit attribution
type Referrer struct {
	HTTPReferrer *string `json:"httpReferrer,omitempty"`
	UTMSource    *string `json:"utmSource,omitempty"`
	UTMMedium    *string `json:"utmMedium,omitempty"`
	UTMCampaign  *string `json:"utmCampaign,omitempty"`
	UTMTerm      *string `json:"utmTerm,omitempty"`
	UTMContent   *string `json:"utmContent,omitempty"`
}

// SessionMetrics holds aggregated real-time statistics about active user sessions.
type SessionMetrics struct {
	Total         int `json:"total"`
	Authenticated int `json:"authenticated"`
	Anonymous     int `json:"anonymous"`
}
