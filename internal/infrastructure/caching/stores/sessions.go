// Package stores provides concrete cache store implementations
package stores

// Lock order for TenantUserStateCache: a method that holds more than one of
// these locks takes them in this order, and never the reverse:
// FingerprintsMu, SessionsMu, VisitsMu, BeliefRegistriesMu, BeliefContextsMu,
// with MetadataMu always last. The cleanup worker's full clear nests them in
// the same order; other code uses the single-lock getters.

import (
	"maps"
	"sync"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
)

// SessionsStore implements user state caching operations with tenant isolation
type SessionsStore struct {
	tenantCaches map[string]*types.TenantUserStateCache
	mu           sync.RWMutex
	logger       *logging.ChanneledLogger
}

// NewSessionsStore creates a new sessions cache store
func NewSessionsStore(logger *logging.ChanneledLogger) *SessionsStore {
	if logger != nil {
		logger.Cache().Info("Initializing sessions cache store")
	}
	return &SessionsStore{
		tenantCaches: make(map[string]*types.TenantUserStateCache),
		logger:       logger,
	}
}

// InitializeTenant creates cache structures for a tenant
func (ss *SessionsStore) InitializeTenant(tenantID string) {
	start := time.Now()
	ss.mu.Lock()
	defer ss.mu.Unlock()

	if ss.logger != nil {
		ss.logger.Cache().Debug("Initializing tenant user state cache", "tenantId", tenantID)
	}

	if ss.tenantCaches[tenantID] == nil {
		ss.tenantCaches[tenantID] = &types.TenantUserStateCache{
			FingerprintStates:             make(map[string]*types.FingerprintState),
			VisitStates:                   make(map[string]*types.VisitState),
			KnownFingerprints:             make(map[string]bool),
			SessionStates:                 make(map[string]*types.SessionData),
			StoryfragmentBeliefRegistries: make(map[string]*types.StoryfragmentBeliefRegistry),
			SessionBeliefContexts:         make(map[string]*types.SessionBeliefContext),
			FingerprintToSessions:         make(map[string][]string),
			LastLoaded:                    time.Now().UTC(),
		}

		if ss.logger != nil {
			ss.logger.Cache().Info("Tenant user state cache initialized", "tenantId", tenantID, "duration", time.Since(start))
		}
	}
}

// GetTenantCache safely retrieves a tenant's user state cache
func (ss *SessionsStore) GetTenantCache(tenantID string) (*types.TenantUserStateCache, bool) {
	ss.mu.RLock()
	defer ss.mu.RUnlock()
	cache, exists := ss.tenantCaches[tenantID]
	return cache, exists
}

// =============================================================================
// Fingerprint Known State Operations
// =============================================================================

// IsKnownFingerprint checks if a fingerprint is marked as known
func (ss *SessionsStore) IsKnownFingerprint(tenantID, fingerprintID string) bool {
	start := time.Now()
	cache, exists := ss.GetTenantCache(tenantID)
	if !exists {
		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "is_known", "type", "fingerprint", "tenantId", tenantID, "fingerprintId", fingerprintID, "hit", false, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return false
	}

	cache.FingerprintsMu.RLock()
	defer cache.FingerprintsMu.RUnlock()

	cache.MetadataMu.RLock()
	expired := time.Since(cache.LastLoaded) > 24*time.Hour
	cache.MetadataMu.RUnlock()

	if expired {
		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "is_known", "type", "fingerprint", "tenantId", tenantID, "fingerprintId", fingerprintID, "hit", false, "reason", "expired", "duration", time.Since(start))
		}
		return false
	}

	isKnown, found := cache.KnownFingerprints[fingerprintID]
	if ss.logger != nil {
		ss.logger.Cache().Debug("Cache operation", "operation", "is_known", "type", "fingerprint", "tenantId", tenantID, "fingerprintId", fingerprintID, "hit", found, "isKnown", isKnown, "duration", time.Since(start))
	}
	return found && isKnown
}

// SetKnownFingerprint marks a fingerprint as known or unknown
func (ss *SessionsStore) SetKnownFingerprint(tenantID, fingerprintID string, isKnown bool) {
	start := time.Now()
	cache, exists := ss.GetTenantCache(tenantID)
	if !exists {
		ss.InitializeTenant(tenantID)
		cache, _ = ss.GetTenantCache(tenantID)
	}

	cache.FingerprintsMu.Lock()
	cache.KnownFingerprints[fingerprintID] = isKnown
	cache.FingerprintsMu.Unlock()

	cache.MetadataMu.Lock()
	cache.LastLoaded = time.Now().UTC()
	cache.MetadataMu.Unlock()

	if ss.logger != nil {
		ss.logger.Cache().Debug("Cache operation", "operation", "set_known", "type", "fingerprint", "tenantId", tenantID, "fingerprintId", fingerprintID, "isKnown", isKnown, "duration", time.Since(start))
	}
}

// LoadKnownFingerprints bulk loads known fingerprints
func (ss *SessionsStore) LoadKnownFingerprints(tenantID string, fingerprints map[string]bool) {
	start := time.Now()
	cache, exists := ss.GetTenantCache(tenantID)
	if !exists {
		ss.InitializeTenant(tenantID)
		cache, _ = ss.GetTenantCache(tenantID)
	}

	cache.FingerprintsMu.Lock()
	for fpID, isKnown := range fingerprints {
		cache.KnownFingerprints[fpID] = isKnown
	}
	cache.FingerprintsMu.Unlock()

	cache.MetadataMu.Lock()
	cache.LastLoaded = time.Now().UTC()
	cache.MetadataMu.Unlock()

	if ss.logger != nil {
		ss.logger.Cache().Debug("Cache operation", "operation", "bulk_load", "type", "fingerprints", "tenantId", tenantID, "count", len(fingerprints), "duration", time.Since(start))
	}
}

// =============================================================================
// Session Operations
// =============================================================================

// GetSession retrieves session data by session ID
func (ss *SessionsStore) GetSession(tenantID, sessionID string) (*types.SessionData, bool) {
	start := time.Now()
	cache, exists := ss.GetTenantCache(tenantID)
	if !exists {
		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "get", "type", "session", "tenantId", tenantID, "sessionId", sessionID, "hit", false, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return nil, false
	}

	cache.SessionsMu.RLock()
	defer cache.SessionsMu.RUnlock()

	cache.MetadataMu.RLock()
	expired := time.Since(cache.LastLoaded) > 24*time.Hour
	cache.MetadataMu.RUnlock()

	if expired {
		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "get", "type", "session", "tenantId", tenantID, "sessionId", sessionID, "hit", false, "reason", "expired", "duration", time.Since(start))
		}
		return nil, false
	}

	session, found := cache.SessionStates[sessionID]
	if ss.logger != nil {
		ss.logger.Cache().Debug("Cache operation", "operation", "get", "type", "session", "tenantId", tenantID, "sessionId", sessionID, "hit", found, "duration", time.Since(start))
	}
	return session, found
}

// SetSession stores session data and maintains the inverted index
func (ss *SessionsStore) SetSession(tenantID string, sessionData *types.SessionData) {
	start := time.Now()
	cache, exists := ss.GetTenantCache(tenantID)
	if !exists {
		ss.InitializeTenant(tenantID)
		cache, _ = ss.GetTenantCache(tenantID)
	}

	cache.SessionsMu.Lock()
	defer cache.SessionsMu.Unlock()

	// Check if this session already exists
	if existingSession, exists := cache.SessionStates[sessionData.SessionID]; exists {
		// If fingerprint changed, remove from old fingerprint's list
		if existingSession.FingerprintID != sessionData.FingerprintID {
			ss.removeSessionFromFingerprintIndex(cache, existingSession.FingerprintID, sessionData.SessionID)
		}
	}

	// Store the session
	cache.SessionStates[sessionData.SessionID] = sessionData

	// Update the inverted index
	ss.addSessionToFingerprintIndex(cache, sessionData.FingerprintID, sessionData.SessionID)

	cache.MetadataMu.Lock()
	cache.LastLoaded = time.Now().UTC()
	cache.MetadataMu.Unlock()

	if ss.logger != nil {
		ss.logger.Cache().Debug("Cache operation", "operation", "set", "type", "session", "tenantId", tenantID, "sessionId", sessionData.SessionID, "fingerprintId", sessionData.FingerprintID, "duration", time.Since(start))
	}
}

// RemoveSession removes a session and updates the inverted index
func (ss *SessionsStore) RemoveSession(tenantID, sessionID string) {
	start := time.Now()
	cache, exists := ss.GetTenantCache(tenantID)
	if !exists {
		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "remove", "type", "session", "tenantId", tenantID, "sessionId", sessionID, "hit", false, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return
	}

	cache.SessionsMu.Lock()
	defer cache.SessionsMu.Unlock()

	// Get the session to find its fingerprint
	if sessionData, exists := cache.SessionStates[sessionID]; exists {
		// Remove from inverted index
		ss.removeSessionFromFingerprintIndex(cache, sessionData.FingerprintID, sessionID)

		// Remove from session states
		delete(cache.SessionStates, sessionID)

		cache.MetadataMu.Lock()
		cache.LastLoaded = time.Now().UTC()
		cache.MetadataMu.Unlock()

		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "remove", "type", "session", "tenantId", tenantID, "sessionId", sessionID, "fingerprintId", sessionData.FingerprintID, "duration", time.Since(start))
		}
	} else if ss.logger != nil {
		ss.logger.Cache().Debug("Cache operation", "operation", "remove", "type", "session", "tenantId", tenantID, "sessionId", sessionID, "hit", false, "reason", "not_found", "duration", time.Since(start))
	}
}

// GetSessionsByFingerprint returns all session IDs for a given fingerprint - NOW O(1)!
func (ss *SessionsStore) GetSessionsByFingerprint(tenantID, fingerprintID string) []string {
	start := time.Now()
	cache, exists := ss.GetTenantCache(tenantID)
	if !exists {
		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "get_sessions_by_fingerprint", "type", "session", "tenantId", tenantID, "fingerprintId", fingerprintID, "hit", false, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return []string{}
	}

	cache.SessionsMu.RLock()
	defer cache.SessionsMu.RUnlock()

	cache.MetadataMu.RLock()
	expired := time.Since(cache.LastLoaded) > 24*time.Hour
	cache.MetadataMu.RUnlock()

	if expired {
		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "get_sessions_by_fingerprint", "type", "session", "tenantId", tenantID, "fingerprintId", fingerprintID, "hit", false, "reason", "expired", "duration", time.Since(start))
		}
		return []string{}
	}

	sessionIDs, found := cache.FingerprintToSessions[fingerprintID]
	if !found {
		sessionIDs = []string{}
	}

	// Make a copy to avoid slice modification issues
	result := make([]string, len(sessionIDs))
	copy(result, sessionIDs)

	if ss.logger != nil {
		ss.logger.Cache().Debug("Cache operation", "operation", "get_sessions_by_fingerprint", "type", "session", "tenantId", tenantID, "fingerprintId", fingerprintID, "hit", true, "sessionCount", len(result), "duration", time.Since(start))
	}

	return result
}

// addSessionToFingerprintIndex adds a session to the fingerprint's session list
// MUST be called with cache.SessionsMu.Lock() held
func (ss *SessionsStore) addSessionToFingerprintIndex(cache *types.TenantUserStateCache, fingerprintID, sessionID string) {
	sessions := cache.FingerprintToSessions[fingerprintID]

	// Check if session is already in the list
	for _, existingSessionID := range sessions {
		if existingSessionID == sessionID {
			return // Already exists, no need to add
		}
	}

	// Add to the list
	cache.FingerprintToSessions[fingerprintID] = append(sessions, sessionID)
}

// removeSessionFromFingerprintIndex removes a session from the fingerprint's session list
// MUST be called with cache.SessionsMu.Lock() held
func (ss *SessionsStore) removeSessionFromFingerprintIndex(cache *types.TenantUserStateCache, fingerprintID, sessionID string) {
	sessions := cache.FingerprintToSessions[fingerprintID]

	// Find and remove the session
	for i, existingSessionID := range sessions {
		if existingSessionID == sessionID {
			// Remove by swapping with last element and truncating
			sessions[i] = sessions[len(sessions)-1]
			cache.FingerprintToSessions[fingerprintID] = sessions[:len(sessions)-1]

			// If no sessions left for this fingerprint, remove the key
			if len(cache.FingerprintToSessions[fingerprintID]) == 0 {
				delete(cache.FingerprintToSessions, fingerprintID)
			}
			break
		}
	}
}

// =============================================================================
// Belief Registry Operations
// =============================================================================

// GetStoryfragmentBeliefRegistry retrieves belief registry for a storyfragment
func (ss *SessionsStore) GetStoryfragmentBeliefRegistry(tenantID, storyfragmentID string) (*types.StoryfragmentBeliefRegistry, bool) {
	start := time.Now()
	cache, exists := ss.GetTenantCache(tenantID)
	if !exists {
		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "get", "type", "belief_registry", "tenantId", tenantID, "storyfragmentId", storyfragmentID, "hit", false, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return nil, false
	}

	cache.BeliefRegistriesMu.RLock()
	defer cache.BeliefRegistriesMu.RUnlock()

	cache.MetadataMu.RLock()
	expired := time.Since(cache.LastLoaded) > 24*time.Hour
	cache.MetadataMu.RUnlock()

	if expired {
		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "get", "type", "belief_registry", "tenantId", tenantID, "storyfragmentId", storyfragmentID, "hit", false, "reason", "expired", "duration", time.Since(start))
		}
		return nil, false
	}

	registry, found := cache.StoryfragmentBeliefRegistries[storyfragmentID]
	if ss.logger != nil {
		ss.logger.Cache().Debug("Cache operation", "operation", "get", "type", "belief_registry", "tenantId", tenantID, "storyfragmentId", storyfragmentID, "hit", found, "duration", time.Since(start))
	}
	return registry, found
}

// SetStoryfragmentBeliefRegistry stores belief registry for a storyfragment
func (ss *SessionsStore) SetStoryfragmentBeliefRegistry(tenantID string, registry *types.StoryfragmentBeliefRegistry) {
	start := time.Now()
	cache, exists := ss.GetTenantCache(tenantID)
	if !exists {
		ss.InitializeTenant(tenantID)
		cache, _ = ss.GetTenantCache(tenantID)
	}

	cache.BeliefRegistriesMu.Lock()
	if old := cache.StoryfragmentBeliefRegistries[registry.StoryfragmentID]; old == nil || old.Ticket <= registry.Ticket {
		cache.StoryfragmentBeliefRegistries[registry.StoryfragmentID] = registry // a build that began later is kept
	}
	cache.BeliefRegistriesMu.Unlock()

	cache.MetadataMu.Lock()
	cache.LastLoaded = time.Now().UTC()
	cache.MetadataMu.Unlock()

	if ss.logger != nil {
		ss.logger.Cache().Debug("Cache operation", "operation", "set", "type", "belief_registry", "tenantId", tenantID, "storyfragmentId", registry.StoryfragmentID, "duration", time.Since(start))
	}
}

// InvalidateStoryfragmentBeliefRegistry removes belief registry for a storyfragment
func (ss *SessionsStore) InvalidateStoryfragmentBeliefRegistry(tenantID, storyfragmentID string) {
	start := time.Now()
	cache, exists := ss.GetTenantCache(tenantID)
	if !exists {
		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "invalidate", "type", "belief_registry", "tenantId", tenantID, "storyfragmentId", storyfragmentID, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return
	}

	cache.BeliefRegistriesMu.Lock()
	delete(cache.StoryfragmentBeliefRegistries, storyfragmentID)
	cache.BeliefRegistriesMu.Unlock()

	cache.MetadataMu.Lock()
	cache.LastLoaded = time.Now().UTC()
	cache.MetadataMu.Unlock()

	if ss.logger != nil {
		ss.logger.Cache().Debug("Cache operation", "operation", "invalidate", "type", "belief_registry", "tenantId", tenantID, "storyfragmentId", storyfragmentID, "duration", time.Since(start))
	}
}

// GetAllStoryfragmentBeliefRegistryIDs returns all storyfragment IDs that have cached belief registries
func (ss *SessionsStore) GetAllStoryfragmentBeliefRegistryIDs(tenantID string) []string {
	start := time.Now()
	cache, exists := ss.GetTenantCache(tenantID)
	if !exists {
		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "get_all_belief_registry_ids", "tenantId", tenantID, "hit", false, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return []string{}
	}

	cache.BeliefRegistriesMu.RLock()
	defer cache.BeliefRegistriesMu.RUnlock()

	if cache.StoryfragmentBeliefRegistries == nil {
		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "get_all_belief_registry_ids", "tenantId", tenantID, "hit", false, "reason", "nil", "duration", time.Since(start))
		}
		return []string{}
	}

	ids := make([]string, 0, len(cache.StoryfragmentBeliefRegistries))
	for id := range cache.StoryfragmentBeliefRegistries {
		ids = append(ids, id)
	}

	if ss.logger != nil {
		ss.logger.Cache().Debug("Cache operation", "operation", "get_all_belief_registry_ids", "tenantId", tenantID, "hit", true, "count", len(ids), "duration", time.Since(start))
	}

	return ids
}

// =============================================================================
// Session Belief Context Operations
// =============================================================================

// GetSessionBeliefContext retrieves session belief context
func (ss *SessionsStore) GetSessionBeliefContext(tenantID, sessionID, storyfragmentID string) (*types.SessionBeliefContext, bool) {
	start := time.Now()
	cache, exists := ss.GetTenantCache(tenantID)
	if !exists {
		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "get", "type", "session_belief_context", "tenantId", tenantID, "sessionId", sessionID, "storyfragmentId", storyfragmentID, "hit", false, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return nil, false
	}

	cache.BeliefContextsMu.RLock()
	defer cache.BeliefContextsMu.RUnlock()

	cache.MetadataMu.RLock()
	expired := time.Since(cache.LastLoaded) > 24*time.Hour
	cache.MetadataMu.RUnlock()

	if expired {
		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "get", "type", "session_belief_context", "tenantId", tenantID, "sessionId", sessionID, "storyfragmentId", storyfragmentID, "hit", false, "reason", "expired", "duration", time.Since(start))
		}
		return nil, false
	}

	contextKey := sessionID + ":" + storyfragmentID
	context, found := cache.SessionBeliefContexts[contextKey]
	if ss.logger != nil {
		ss.logger.Cache().Debug("Cache operation", "operation", "get", "type", "session_belief_context", "tenantId", tenantID, "sessionId", sessionID, "storyfragmentId", storyfragmentID, "hit", found, "duration", time.Since(start))
	}
	return context, found
}

// SetSessionBeliefContext stores session belief context
func (ss *SessionsStore) SetSessionBeliefContext(tenantID string, context *types.SessionBeliefContext) {
	start := time.Now()
	cache, exists := ss.GetTenantCache(tenantID)
	if !exists {
		ss.InitializeTenant(tenantID)
		cache, _ = ss.GetTenantCache(tenantID)
	}

	cache.BeliefContextsMu.Lock()
	contextKey := context.SessionID + ":" + context.StoryfragmentID
	cache.SessionBeliefContexts[contextKey] = context
	cache.BeliefContextsMu.Unlock()

	cache.MetadataMu.Lock()
	cache.LastLoaded = time.Now().UTC()
	cache.MetadataMu.Unlock()

	if ss.logger != nil {
		ss.logger.Cache().Debug("Cache operation", "operation", "set", "type", "session_belief_context", "tenantId", tenantID, "sessionId", context.SessionID, "storyfragmentId", context.StoryfragmentID, "duration", time.Since(start))
	}
}

// InvalidateSessionBeliefContext removes session belief context
func (ss *SessionsStore) InvalidateSessionBeliefContext(tenantID, sessionID, storyfragmentID string) {
	start := time.Now()
	cache, exists := ss.GetTenantCache(tenantID)
	if !exists {
		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "invalidate", "type", "session_belief_context", "tenantId", tenantID, "sessionId", sessionID, "storyfragmentId", storyfragmentID, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return
	}

	cache.BeliefContextsMu.Lock()
	contextKey := sessionID + ":" + storyfragmentID
	delete(cache.SessionBeliefContexts, contextKey)
	cache.BeliefContextsMu.Unlock()

	cache.MetadataMu.Lock()
	cache.LastLoaded = time.Now().UTC()
	cache.MetadataMu.Unlock()

	if ss.logger != nil {
		ss.logger.Cache().Warn("Cache operation", "operation", "invalidate", "type", "session_belief_context", "tenantId", tenantID, "sessionId", sessionID, "storyfragmentId", storyfragmentID, "duration", time.Since(start))
	}
}

// =============================================================================
// Visit State Operations
// =============================================================================

// GetVisitState retrieves a visit state by visit ID
func (ss *SessionsStore) GetVisitState(tenantID, visitID string) (*types.VisitState, bool) {
	start := time.Now()
	cache, exists := ss.GetTenantCache(tenantID)
	if !exists {
		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "get", "type", "visit_state", "tenantId", tenantID, "visitId", visitID, "hit", false, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return nil, false
	}

	cache.VisitsMu.RLock()
	defer cache.VisitsMu.RUnlock()

	cache.MetadataMu.RLock()
	expired := time.Since(cache.LastLoaded) > 24*time.Hour
	cache.MetadataMu.RUnlock()

	if expired {
		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "get", "type", "visit_state", "tenantId", tenantID, "visitId", visitID, "hit", false, "reason", "expired", "duration", time.Since(start))
		}
		return nil, false
	}

	state, found := cache.VisitStates[visitID]
	if ss.logger != nil {
		ss.logger.Cache().Debug("Cache operation", "operation", "get", "type", "visit_state", "tenantId", tenantID, "visitId", visitID, "hit", found, "duration", time.Since(start))
	}
	return state, found
}

// SetVisitState stores a visit state
func (ss *SessionsStore) SetVisitState(tenantID string, state *types.VisitState) {
	start := time.Now()
	cache, exists := ss.GetTenantCache(tenantID)
	if !exists {
		ss.InitializeTenant(tenantID)
		cache, _ = ss.GetTenantCache(tenantID)
	}

	cache.VisitsMu.Lock()
	cache.VisitStates[state.VisitID] = state
	cache.VisitsMu.Unlock()

	cache.MetadataMu.Lock()
	cache.LastLoaded = time.Now().UTC()
	cache.MetadataMu.Unlock()

	if ss.logger != nil {
		ss.logger.Cache().Debug("Cache operation", "operation", "set", "type", "visit_state", "tenantId", tenantID, "visitId", state.VisitID, "duration", time.Since(start))
	}
}

// =============================================================================
// Fingerprint State Operations
// =============================================================================

// GetFingerprintState retrieves a fingerprint state by fingerprint ID.
// The returned state is shared and read-only: never edit it or its maps.
// Use UpdateFingerprintState to change a cached state.
func (ss *SessionsStore) GetFingerprintState(tenantID, fingerprintID string) (*types.FingerprintState, bool) {
	start := time.Now()
	cache, exists := ss.GetTenantCache(tenantID)
	if !exists {
		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "get", "type", "fingerprint_state", "tenantId", tenantID, "fingerprintId", fingerprintID, "hit", false, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return nil, false
	}

	cache.FingerprintsMu.RLock()
	defer cache.FingerprintsMu.RUnlock()

	cache.MetadataMu.RLock()
	expired := time.Since(cache.LastLoaded) > 24*time.Hour
	cache.MetadataMu.RUnlock()

	if expired {
		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "get", "type", "fingerprint_state", "tenantId", tenantID, "fingerprintId", fingerprintID, "hit", false, "reason", "expired", "duration", time.Since(start))
		}
		return nil, false
	}

	state, found := cache.FingerprintStates[fingerprintID]
	if ss.logger != nil {
		ss.logger.Cache().Debug("Cache operation", "operation", "get", "type", "fingerprint_state", "tenantId", tenantID, "fingerprintId", fingerprintID, "hit", found, "duration", time.Since(start))
	}
	return state, found
}

// SetFingerprintState stores a fingerprint state
func (ss *SessionsStore) SetFingerprintState(tenantID string, state *types.FingerprintState) {
	start := time.Now()
	cache, exists := ss.GetTenantCache(tenantID)
	if !exists {
		ss.InitializeTenant(tenantID)
		cache, _ = ss.GetTenantCache(tenantID)
	}

	cache.FingerprintsMu.Lock()
	cache.FingerprintStates[state.FingerprintID] = state
	cache.FingerprintsMu.Unlock()

	cache.MetadataMu.Lock()
	cache.LastLoaded = time.Now().UTC()
	cache.MetadataMu.Unlock()

	if ss.logger != nil {
		ss.logger.Cache().Debug("Cache operation", "operation", "set", "type", "fingerprint_state", "tenantId", tenantID, "fingerprintId", state.FingerprintID, "duration", time.Since(start))
	}
}

// UpdateFingerprintState changes a cached fingerprint state by copy and swap.
// Under FingerprintsMu it copies the current state, with a fresh copy of
// HeldBeliefs, and passes the copy to fn. If fn returns true the copy replaces
// the cached state; the old state is never modified, so readers holding it
// stay safe. It returns false, without calling fn, when the state is missing
// or the tenant cache has expired (as GetFingerprintState reports it).
//
// The HeldBeliefs copy is shallow: writers always assign a fresh []string and
// never append in place. HeldBadges is never written after creation, so the
// copy shares it.
//
// fn runs under the store lock: it must not call the cache manager, the
// database or anything else that takes store locks.
func (ss *SessionsStore) UpdateFingerprintState(tenantID, fingerprintID string, fn func(next *types.FingerprintState) bool) bool {
	start := time.Now()
	cache, exists := ss.GetTenantCache(tenantID)
	if !exists {
		return false
	}

	cache.FingerprintsMu.Lock()
	cache.MetadataMu.RLock()
	expired := time.Since(cache.LastLoaded) > 24*time.Hour
	cache.MetadataMu.RUnlock()

	cur, found := cache.FingerprintStates[fingerprintID]
	if expired || !found {
		cache.FingerprintsMu.Unlock()
		return false
	}

	next := *cur
	next.HeldBeliefs = maps.Clone(cur.HeldBeliefs)
	if next.HeldBeliefs == nil {
		next.HeldBeliefs = make(map[string][]string)
	}

	stored := fn(&next)
	if stored {
		cache.FingerprintStates[fingerprintID] = &next
	}
	cache.FingerprintsMu.Unlock()

	if !stored {
		return false
	}

	cache.MetadataMu.Lock()
	cache.LastLoaded = time.Now().UTC()
	cache.MetadataMu.Unlock()

	if ss.logger != nil {
		ss.logger.Cache().Debug("Cache operation", "operation", "update", "type", "fingerprint_state", "tenantId", tenantID, "fingerprintId", fingerprintID, "duration", time.Since(start))
	}
	return true
}

// =============================================================================
// Cache Management Operations
// =============================================================================

// InvalidateUserStateCache clears all user state cache for a tenant
func (ss *SessionsStore) InvalidateUserStateCache(tenantID string) {
	start := time.Now()
	cache, exists := ss.GetTenantCache(tenantID)
	if !exists {
		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "invalidate_all", "type", "user_state", "tenantId", tenantID, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return
	}

	if ss.logger != nil {
		ss.logger.Cache().Debug("Invalidating all user state cache", "tenantId", tenantID)
	}

	cache.FingerprintsMu.Lock()
	cache.SessionsMu.Lock()
	cache.VisitsMu.Lock()
	cache.BeliefRegistriesMu.Lock()
	cache.BeliefContextsMu.Lock()
	cache.MetadataMu.Lock()

	cache.FingerprintStates = make(map[string]*types.FingerprintState)
	cache.KnownFingerprints = make(map[string]bool)
	cache.SessionStates = make(map[string]*types.SessionData)
	cache.FingerprintToSessions = make(map[string][]string)
	cache.VisitStates = make(map[string]*types.VisitState)
	cache.SessionBeliefContexts = make(map[string]*types.SessionBeliefContext)
	cache.StoryfragmentBeliefRegistries = make(map[string]*types.StoryfragmentBeliefRegistry)
	cache.LastLoaded = time.Now().UTC()

	cache.MetadataMu.Unlock()
	cache.BeliefContextsMu.Unlock()
	cache.BeliefRegistriesMu.Unlock()
	cache.VisitsMu.Unlock()
	cache.SessionsMu.Unlock()
	cache.FingerprintsMu.Unlock()

	if ss.logger != nil {
		ss.logger.Cache().Info("All user state cache invalidated", "tenantId", tenantID, "duration", time.Since(start))
	}
}

// GetUserStateSummary returns cache status summary for debugging
func (ss *SessionsStore) GetUserStateSummary(tenantID string) map[string]any {
	start := time.Now()
	cache, exists := ss.GetTenantCache(tenantID)
	if !exists {
		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "get_summary", "type", "user_state", "tenantId", tenantID, "hit", false, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return map[string]any{
			"exists": false,
		}
	}

	cache.FingerprintsMu.RLock()
	cache.SessionsMu.RLock()
	cache.VisitsMu.RLock()
	cache.BeliefRegistriesMu.RLock()
	cache.BeliefContextsMu.RLock()
	cache.MetadataMu.RLock()

	summary := map[string]any{
		"exists":                        true,
		"fingerprintStates":             len(cache.FingerprintStates),
		"visitStates":                   len(cache.VisitStates),
		"knownFingerprints":             len(cache.KnownFingerprints),
		"sessionStates":                 len(cache.SessionStates),
		"sessionBeliefContexts":         len(cache.SessionBeliefContexts),
		"storyfragmentBeliefRegistries": len(cache.StoryfragmentBeliefRegistries),
		"fingerprintToSessions":         len(cache.FingerprintToSessions),
		"lastLoaded":                    cache.LastLoaded,
	}

	cache.MetadataMu.RUnlock()
	cache.BeliefContextsMu.RUnlock()
	cache.BeliefRegistriesMu.RUnlock()
	cache.VisitsMu.RUnlock()
	cache.SessionsMu.RUnlock()
	cache.FingerprintsMu.RUnlock()

	if ss.logger != nil {
		ss.logger.Cache().Debug("Cache operation", "operation", "get_summary", "type", "user_state", "tenantId", tenantID, "hit", true, "fingerprintStates", len(cache.FingerprintStates), "visitStates", len(cache.VisitStates), "sessionStates", len(cache.SessionStates), "fingerprintToSessions", len(cache.FingerprintToSessions), "duration", time.Since(start))
	}

	return summary
}

// =============================================================================
// Index Maintenance and Debugging Operations
// =============================================================================

// RebuildFingerprintIndex rebuilds the inverted index from existing session data
// This can be used for recovery or during migrations
func (ss *SessionsStore) RebuildFingerprintIndex(tenantID string) {
	start := time.Now()
	cache, exists := ss.GetTenantCache(tenantID)
	if !exists {
		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "rebuild_index", "tenantId", tenantID, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return
	}

	cache.SessionsMu.Lock()
	defer cache.SessionsMu.Unlock()

	cache.FingerprintToSessions = make(map[string][]string)

	for sessionID, sessionData := range cache.SessionStates {
		ss.addSessionToFingerprintIndex(cache, sessionData.FingerprintID, sessionID)
	}

	cache.MetadataMu.Lock()
	cache.LastLoaded = time.Now().UTC()
	cache.MetadataMu.Unlock()

	if ss.logger != nil {
		ss.logger.Cache().Info("Fingerprint index rebuilt", "tenantId", tenantID, "sessionCount", len(cache.SessionStates), "fingerprintCount", len(cache.FingerprintToSessions), "duration", time.Since(start))
	}
}

// ValidateFingerprintIndex checks the consistency of the inverted index
// Returns true if consistent, false if inconsistencies found
func (ss *SessionsStore) ValidateFingerprintIndex(tenantID string) bool {
	start := time.Now()
	cache, exists := ss.GetTenantCache(tenantID)
	if !exists {
		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "validate_index", "tenantId", tenantID, "valid", false, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return false
	}

	cache.SessionsMu.RLock()
	defer cache.SessionsMu.RUnlock()

	isValid := true
	inconsistencies := 0

	// Check that every session in the index actually exists
	for fingerprintID, sessionIDs := range cache.FingerprintToSessions {
		for _, sessionID := range sessionIDs {
			if sessionData, exists := cache.SessionStates[sessionID]; !exists {
				isValid = false
				inconsistencies++
				if ss.logger != nil {
					ss.logger.Cache().Warn("Index inconsistency: session in index but not in states", "tenantId", tenantID, "fingerprintId", fingerprintID, "sessionId", sessionID)
				}
			} else if sessionData.FingerprintID != fingerprintID {
				isValid = false
				inconsistencies++
				if ss.logger != nil {
					ss.logger.Cache().Warn("Index inconsistency: session fingerprint mismatch", "tenantId", tenantID, "indexFingerprintId", fingerprintID, "sessionFingerprintId", sessionData.FingerprintID, "sessionId", sessionID)
				}
			}
		}
	}

	// Check that every session is in the index
	for sessionID, sessionData := range cache.SessionStates {
		found := false
		if sessionIDs, exists := cache.FingerprintToSessions[sessionData.FingerprintID]; exists {
			for _, indexedSessionID := range sessionIDs {
				if indexedSessionID == sessionID {
					found = true
					break
				}
			}
		}
		if !found {
			isValid = false
			inconsistencies++
			if ss.logger != nil {
				ss.logger.Cache().Warn("Index inconsistency: session exists but not in index", "tenantId", tenantID, "fingerprintId", sessionData.FingerprintID, "sessionId", sessionID)
			}
		}
	}

	if ss.logger != nil {
		ss.logger.Cache().Debug("Cache operation", "operation", "validate_index", "tenantId", tenantID, "valid", isValid, "inconsistencies", inconsistencies, "duration", time.Since(start))
	}

	return isValid
}

// BatchInvalidateSessionBeliefContexts invalidates multiple session belief contexts efficiently.
func (ss *SessionsStore) BatchInvalidateSessionBeliefContexts(tenantID string, targets []types.SessionBeliefTarget) {
	start := time.Now()
	cache, exists := ss.GetTenantCache(tenantID)
	if !exists {
		if ss.logger != nil {
			ss.logger.Cache().Debug("Cache operation", "operation", "batch_invalidate", "type", "session_belief_context", "tenantId", tenantID, "reason", "tenant_not_initialized", "duration", time.Since(start))
		}
		return
	}

	cache.BeliefContextsMu.Lock()
	defer cache.BeliefContextsMu.Unlock()

	invalidatedCount := 0
	for _, target := range targets {
		contextKey := target.SessionID + ":" + target.StoryfragmentID
		if _, exists := cache.SessionBeliefContexts[contextKey]; exists {
			delete(cache.SessionBeliefContexts, contextKey)
			invalidatedCount++
		}
	}

	cache.MetadataMu.Lock()
	cache.LastLoaded = time.Now().UTC()
	cache.MetadataMu.Unlock()

	if ss.logger != nil {
		ss.logger.Cache().Info("Batch cache invalidation", "operation", "batch_invalidate", "type", "session_belief_context", "tenantId", tenantID, "targetCount", len(targets), "invalidatedCount", invalidatedCount, "duration", time.Since(start))
	}
}
