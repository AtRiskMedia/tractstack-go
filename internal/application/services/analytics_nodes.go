package services

import (
	"fmt"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// The two journey nodes the sankey adds itself; they are never stored in a bin.
const (
	previouslyEnteredNodeID = "commitmentAction-Previously-Entered"
	anonymousTrafficNodeID  = "identifyAs-Anonymous-Traffic"
	// anonymousTrafficValue is the filter value that selects the visitors of the
	// Anonymous Traffic node of a belief step.
	anonymousTrafficValue = "Anonymous Traffic"
)

// sqlTimeLayout is how event timestamps are stored (actions.created_at,
// heldbeliefs.updated_at). Range bounds are bound in the same form, so a text
// comparison puts an event stamped exactly on the hour in exactly one window.
const sqlTimeLayout = "2006-01-02 15:04:05"

func sqlTime(t time.Time) string {
	return t.UTC().Format(sqlTimeLayout)
}

// timeNow returns the service's clock reading: now() when a test set one, else the
// wall clock.
func timeNow(now func() time.Time) time.Time {
	if now != nil {
		return now()
	}
	return time.Now()
}

// stepNodeID builds the id of a journey node. Action steps give
// gate_objectType_verb_contentId; belief and identifyAs steps give gate_slug_value,
// with spaces in the value written as "-".
func stepNodeID(step types.EpinetStep, contextID string, matchedValue string) string {
	parts := []string{step.GateType}
	switch step.GateType {
	case "belief", "identifyAs":
		parts = append(parts, contextID, strings.ReplaceAll(matchedValue, " ", "-"))
	case "commitmentAction", "conversionAction":
		parts = append(parts, step.ObjectType, matchedValue, contextID)
	}
	return strings.Join(parts, "_")
}

// analyticsNode is a parsed journey node id.
type analyticsNode struct {
	Gate string
	// Action nodes (commitmentAction, conversionAction).
	ObjectType string
	Verb       string
	ContentID  string
	// Belief and identifyAs nodes. Value is the id's value part: the verb for a
	// belief (BELIEVES_YES), the chosen value with "-" for spaces for identifyAs.
	BeliefSlug string
	Value      string
}

func (n analyticsNode) isAction() bool {
	return n.Gate == "commitmentAction" || n.Gate == "conversionAction"
}

// activityVerb is the verb the node counts under in the activity chart and the
// hourly table: the action verb, the belief verb, or IDENTIFY_AS.
func (n analyticsNode) activityVerb() string {
	switch n.Gate {
	case "belief":
		return n.Value
	case "identifyAs":
		return "IDENTIFY_AS"
	default:
		return n.Verb
	}
}

// filterValue is the node's value as the belief filter sends it back: the stored
// matched value (the verb for a belief, the chosen value for identifyAs).
func (n analyticsNode) filterValue() string {
	if n.Gate == "identifyAs" {
		return strings.ReplaceAll(n.Value, "-", " ")
	}
	return n.Value
}

// filterLabel is how the belief filter shows the node's value.
func (n analyticsNode) filterLabel() string {
	if n.Gate == "belief" {
		return strings.ReplaceAll(n.Value, "_", " ")
	}
	return n.filterValue()
}

// parseNodeID parses a stored journey node id by its structure, the reverse of
// stepNodeID. Verbs of belief nodes contain "_" (NEITHER_AGREES_NOR_DISAGREES), so
// positions are counted from the front. The two synthetic sankey nodes do not parse.
func parseNodeID(nodeID string) (analyticsNode, bool) {
	gate, rest, found := strings.Cut(nodeID, "_")
	if !found {
		return analyticsNode{}, false
	}
	switch gate {
	case "belief", "identifyAs":
		slug, value, ok := strings.Cut(rest, "_")
		if !ok || slug == "" || value == "" {
			return analyticsNode{}, false
		}
		return analyticsNode{Gate: gate, BeliefSlug: slug, Value: value}, true
	case "commitmentAction", "conversionAction":
		parts := strings.SplitN(rest, "_", 3)
		if len(parts) != 3 || parts[1] == "" || parts[2] == "" {
			return analyticsNode{}, false
		}
		return analyticsNode{Gate: gate, ObjectType: parts[0], Verb: parts[1], ContentID: parts[2]}, true
	}
	return analyticsNode{}, false
}

// knownVisitorsQuery reads the fingerprints linked to a lead, and those that joined the
// mailing list, which are tied to their lead for counting only. The first are read through
// idx_fingerprints_lead_id. SQLite scans the whole table for lead_id IS NOT NULL; a
// comparison is never true for NULL, so this finds the same rows.
const knownVisitorsQuery = `SELECT id FROM fingerprints WHERE lead_id > '' UNION ALL SELECT visitor_id FROM lead_consents WHERE visitor_id > ''`

// knownVisitors returns the set of fingerprint ids that are known leads now.
// It is the one source of known status for every analytics answer. The set is read
// from the database at most once per tenant per current-hour TTL and kept in the
// tenant's analytics cache, so a new lead shows as known within that time.
func knownVisitors(tenantCtx *tenant.Context, now time.Time) (map[string]struct{}, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	if known, readAt, ok := tenantCtx.CacheManager.GetKnownVisitors(tenantCtx.TenantID); ok {
		if age := now.Sub(readAt); age >= 0 && age <= config.CurrentHourTTL {
			return known, nil
		}
	}

	rows, err := tenantCtx.Database.Conn.QueryContext(ctx, knownVisitorsQuery)
	if err != nil {
		return nil, fmt.Errorf("failed to read known visitors: %w", err)
	}
	defer func() { _ = rows.Close() }()

	known := make(map[string]struct{})
	for rows.Next() {
		var fingerprintID string
		if err := rows.Scan(&fingerprintID); err != nil {
			return nil, fmt.Errorf("failed to read known visitors: %w", err)
		}
		known[fingerprintID] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read known visitors: %w", err)
	}

	tenantCtx.CacheManager.SetKnownVisitors(tenantCtx.TenantID, known, now)
	return known, nil
}

// visitorTypeIncludes applies the "known" and "anonymous" visitor filters; any other
// value includes everyone.
func visitorTypeIncludes(visitorType string, isKnown bool) bool {
	switch visitorType {
	case "known":
		return isKnown
	case "anonymous":
		return !isKnown
	default:
		return true
	}
}
