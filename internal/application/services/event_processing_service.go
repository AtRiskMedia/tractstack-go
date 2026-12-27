// Package services provides event processing orchestration
package services

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/analytics"
	domainEvents "github.com/AtRiskMedia/tractstack-go/internal/domain/events"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/messaging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// EventProcessingService contains the business logic for handling events.
type EventProcessingService struct {
	beliefBroadcaster *BeliefBroadcastService
	beliefEvaluator   *BeliefEvaluationService
	logger            *logging.ChanneledLogger
}

// NewEventProcessingService creates a new event processing service with its dependencies.
func NewEventProcessingService(
	broadcaster *BeliefBroadcastService,
	evaluator *BeliefEvaluationService,
	logger *logging.ChanneledLogger,
) *EventProcessingService {
	return &EventProcessingService{
		beliefBroadcaster: broadcaster,
		beliefEvaluator:   evaluator,
		logger:            logger,
	}
}

// ProcessEventsWithSSE is the main entry point for processing events with SSE broadcasting.
func (s *EventProcessingService) ProcessEventsWithSSE(
	tenantCtx *tenant.Context,
	sessionID string,
	storyfragmentID string,
	events []domainEvents.Event,
	currentPaneID string,
	gotoPaneID string,
	broadcaster messaging.Broadcaster,
) error {
	s.logger.System().Debug("BROADCAST DEBUG: ProcessEventsWithSSE called",
		"sessionId", sessionID,
		"storyfragmentId", storyfragmentID,
		"eventCount", len(events))
	// The browser has done something, so this is a visitor.
	if len(events) > 0 {
		if err := WriteVisitor(tenantCtx, sessionID); err != nil {
			s.logger.Database().Warn("Visitor not written; it is tried again at the next event", "tenantId", tenantCtx.TenantID, "error", err)
		}
	}

	var changedBeliefs []string
	visibilitySnapshot := s.captureVisibilitySnapshot(tenantCtx, sessionID, events)

	for _, event := range events {
		switch event.Type {
		case "Belief":
			changed, err := s.processBelief(tenantCtx, sessionID, event)
			if err != nil {
				s.logger.Content().Debug("Error processing belief event",
					"error", err.Error(), "tenantId", tenantCtx.TenantID, "sessionId", sessionID, "event", event)
				continue
			}
			if changed {
				changedBeliefs = append(changedBeliefs, event.ID)
			}

		case "Pane":
			s.logger.Analytics().Debug("✅ Pane Event Received",
				"paneId", event.ID,
				"verb", event.Verb,
				"durationMs", event.Object,
				"sessionId", sessionID,
				"tenantId", tenantCtx.TenantID,
			)

			sessionData, exists := tenantCtx.CacheManager.GetSession(tenantCtx.TenantID, sessionID)
			if !exists {
				s.logger.Analytics().Warn("Could not find session to process Pane event", "sessionId", sessionID)
				continue
			}

			durationMs, _ := strconv.Atoi(event.Object)

			actionEvent := &analytics.ActionEvent{
				ObjectID:      event.ID,
				ObjectType:    event.Type,
				Verb:          event.Verb,
				FingerprintID: sessionData.FingerprintID,
				VisitID:       sessionData.VisitID,
				Duration:      durationMs,
				CreatedAt:     time.Now().UTC(),
			}

			eventRepo := tenantCtx.EventRepo()
			if err := eventRepo.StoreActionEvent(actionEvent); err != nil {
				s.logEventDropped(tenantCtx.TenantID, event.Verb, event.Type, event.ID, err)
			}

		case "Impression":
			s.logger.Analytics().Debug("✅ Impression Event Received",
				"impressionId", event.ID,
				"verb", event.Verb,
				"sessionId", sessionID,
				"tenantId", tenantCtx.TenantID,
			)

			sessionData, exists := tenantCtx.CacheManager.GetSession(tenantCtx.TenantID, sessionID)
			if !exists {
				s.logger.Analytics().Warn("Could not find session to process Impression event", "sessionId", sessionID)
				continue
			}

			actionEvent := &analytics.ActionEvent{
				ObjectID:      event.ID,
				ObjectType:    event.Type,
				Verb:          event.Verb,
				FingerprintID: sessionData.FingerprintID,
				VisitID:       sessionData.VisitID,
				Duration:      0, // Impressions don't have duration
				CreatedAt:     time.Now().UTC(),
			}

			eventRepo := tenantCtx.EventRepo()
			if err := eventRepo.StoreActionEvent(actionEvent); err != nil {
				s.logEventDropped(tenantCtx.TenantID, event.Verb, event.Type, event.ID, err)
			}

		case "StoryFragment":
			// CLEANED UP: PAGEVIEWED is now PURE ANALYTICS ONLY - no synchronization logic
			if event.Verb == "PAGEVIEWED" || event.Verb == "ENTERED" {
				s.logger.Analytics().Debug("✅ StoryFragment Event Received (Pure Analytics)",
					"storyFragmentId", event.ID,
					"verb", event.Verb,
					"sessionId", sessionID,
					"tenantId", tenantCtx.TenantID,
				)

				sessionData, exists := tenantCtx.CacheManager.GetSession(tenantCtx.TenantID, sessionID)
				if !exists {
					s.logger.Analytics().Warn("Could not find session to process StoryFragment event", "sessionId", sessionID)
					continue
				}

				actionEvent := &analytics.ActionEvent{
					ObjectID:      event.ID,
					ObjectType:    event.Type,
					Verb:          event.Verb,
					FingerprintID: sessionData.FingerprintID,
					VisitID:       sessionData.VisitID,
					Duration:      0, // Duration is not applicable for this event type
					CreatedAt:     time.Now().UTC(),
				}

				eventRepo := tenantCtx.EventRepo()
				if err := eventRepo.StoreActionEvent(actionEvent); err != nil {
					s.logEventDropped(tenantCtx.TenantID, event.Verb, event.Type, event.ID, err)
				}
			}
		}
	}

	s.logger.System().Debug("BROADCAST DEBUG: Events processed",
		"changedBeliefs", changedBeliefs,
		"willBroadcast", len(changedBeliefs) > 0)

	if len(changedBeliefs) > 0 {
		s.beliefBroadcaster.BroadcastBeliefChange(tenantCtx.TenantID, sessionID, storyfragmentID, changedBeliefs, visibilitySnapshot, currentPaneID, gotoPaneID, broadcaster)
		s.logger.System().Debug("BROADCAST DEBUG: Calling BroadcastBeliefChange",
			"tenantId", tenantCtx.TenantID,
			"sessionId", sessionID,
			"storyfragmentId", storyfragmentID,
			"changedBeliefs", changedBeliefs)
	}

	return nil
}

func (s *EventProcessingService) captureVisibilitySnapshot(tenantCtx *tenant.Context, sessionID string, events []domainEvents.Event) map[string]map[string]bool {
	snapshot := make(map[string]map[string]bool)
	cacheManager := tenantCtx.CacheManager

	var changedBeliefs []string
	for _, event := range events {
		if event.Type == "Belief" {
			changedBeliefs = append(changedBeliefs, event.ID)
		}
	}

	affectedStoryfragmentMap := s.beliefBroadcaster.FindAffectedStoryfragments(tenantCtx.TenantID, changedBeliefs)

	for storyfragmentID := range affectedStoryfragmentMap {
		registry, exists := cacheManager.GetStoryfragmentBeliefRegistry(tenantCtx.TenantID, storyfragmentID)
		if !exists {
			continue
		}

		sessionData, sessionExists := cacheManager.GetSession(tenantCtx.TenantID, sessionID)
		var userBeliefs map[string][]string
		if sessionExists {
			if fpState, fpExists := cacheManager.GetFingerprintState(tenantCtx.TenantID, sessionData.FingerprintID); fpExists {
				userBeliefs = fpState.HeldBeliefs
			}
		}
		if userBeliefs == nil {
			userBeliefs = make(map[string][]string)
		}

		snapshot[storyfragmentID] = make(map[string]bool)
		for paneID, paneBeliefs := range registry.PaneBeliefPayloads {
			visibilityResult := s.beliefEvaluator.EvaluatePaneVisibility(paneBeliefs, userBeliefs)
			snapshot[storyfragmentID][paneID] = (visibilityResult == "visible")
		}
	}

	return snapshot
}

func (s *EventProcessingService) processBelief(tenantCtx *tenant.Context, sessionID string, event domainEvents.Event) (bool, error) {
	cacheManager := tenantCtx.CacheManager
	beliefSlug := event.ID

	// --- 1. Find the session's fingerprint ---
	sessionData, exists := cacheManager.GetSession(tenantCtx.TenantID, sessionID)
	if !exists {
		// If we can't get the session, we can't get the fingerprint. This is a hard error.
		return false, fmt.Errorf("session not found: %s", sessionID)
	}

	// --- 2. Validate set verbs before anything touches memory ---
	// UNSET is not validated: removing an absent key does nothing, and removing
	// a stale key is cleanup.
	beliefID := ""
	if event.Verb != "UNSET" {
		if len(event.Verb) > MaxBeliefValueLength ||
			(event.Verb == "IDENTIFY_AS" && len(event.Object) > MaxBeliefValueLength) {
			s.logger.Content().Debug("Belief value over the length cap; state unchanged",
				"slug", beliefSlug, "tenantId", tenantCtx.TenantID, "maxBytes", MaxBeliefValueLength)
			return false, nil
		}
		id, err := tenantCtx.BeliefRepo().FindIDBySlug(tenantCtx.TenantID, beliefSlug)
		if err != nil || id == "" {
			s.logger.Content().Debug("Unknown belief slug; state unchanged",
				"slug", beliefSlug, "tenantId", tenantCtx.TenantID, "error", err)
			return false, nil
		}
		beliefID = id
	}

	// --- 3. Apply the change by copy and swap in the store ---
	// The closure runs under the store lock: no cache, DB or logging calls in it.
	found := false
	changed := false
	var oldValues []string
	cacheManager.UpdateFingerprintState(tenantCtx.TenantID, sessionData.FingerprintID, func(next *types.FingerprintState) bool {
		found = true
		oldValues = next.HeldBeliefs[beliefSlug]
		switch event.Verb {
		case "UNSET":
			if _, held := next.HeldBeliefs[beliefSlug]; held {
				delete(next.HeldBeliefs, beliefSlug)
				changed = true
			}
		case "IDENTIFY_AS":
			// For IDENTIFY_AS beliefs, replace the entire array with the new single value
			if event.Object != "" && (len(oldValues) == 0 || oldValues[0] != event.Object) {
				next.HeldBeliefs[beliefSlug] = []string{event.Object}
				changed = true
			}
		default:
			if !slices.Contains(oldValues, event.Verb) {
				next.HeldBeliefs[beliefSlug] = []string{event.Verb}
				changed = true
			}
		}
		return changed
	})
	if !found {
		// If we can't get the fingerprint state, we can't update it. Hard error.
		return false, fmt.Errorf("fingerprint state not found: %s", sessionData.FingerprintID)
	}
	if !changed {
		return false, nil
	}
	if event.Verb == "IDENTIFY_AS" {
		s.logger.Content().Debug("processBelief IDENTIFY_AS updated cache",
			"beliefSlug", beliefSlug,
			"oldValues", oldValues,
			"newValue", event.Object)
	}

	// --- 4. Attempt to Store Analytics (Eventual Consistency) ---
	// From this point on, failure is logged but does not block the user's state.
	if beliefID == "" {
		// UNSET was not validated: resolve the id for its analytics row now.
		id, err := tenantCtx.BeliefRepo().FindIDBySlug(tenantCtx.TenantID, beliefSlug)
		if err != nil || id == "" {
			s.logger.Content().Debug("Belief not found for UNSET analytics; state change kept",
				"slug", beliefSlug, "tenantId", tenantCtx.TenantID, "error", err)
			return true, nil
		}
		beliefID = id
	}

	eventRepo := tenantCtx.EventRepo()
	beliefEventForStorage := &analytics.BeliefEvent{
		BeliefID:      beliefID,
		FingerprintID: sessionData.FingerprintID,
		Verb:          event.Verb,
		Object:        &event.Object,
		UpdatedAt:     time.Now().UTC(),
	}

	if err := eventRepo.StoreBeliefEvent(beliefEventForStorage); err != nil {
		s.logEventDropped(tenantCtx.TenantID, event.Verb, "Belief", beliefID, err)
	}

	// Return success.
	return true, nil
}

// logEventDropped records a visitor event that could not be stored and is lost to
// analytics. The insert is not tried again: with the 5 s busy timeout a busy error
// already means 5 s of write contention on the visitor's own request, and a retry
// would double that wait. The line carries the tenant, the verb and the object, and
// says whether the database was busy or failed another way.
func (s *EventProcessingService) logEventDropped(tenantID, verb, objectType, objectID string, err error) {
	s.logger.Database().Warn("Visitor event not stored; it is lost to analytics",
		"tenantId", tenantID, "verb", verb, "objectType", objectType, "objectId", objectID,
		"cause", eventStoreFailureCause(err), "error", err.Error())
}

// eventStoreFailureCause classes a failed event insert: "busy" when the database
// was locked or busy for the whole busy timeout, "other" for anything else.
func eventStoreFailureCause(err error) string {
	text := strings.ToLower(err.Error())
	if strings.Contains(text, "database is locked") || strings.Contains(text, "database table is locked") || strings.Contains(text, "sqlite_busy") || strings.Contains(text, "busy") {
		return "busy"
	}
	return "other"
}
