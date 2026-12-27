package services

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

const (
	maxEpinetSteps     = 8
	maxEpinetStepTitle = 60
)

// EpinetRuleError is a journey that cannot be saved, in words for the person saving it.
type EpinetRuleError struct{ Message string }

func (e *EpinetRuleError) Error() string { return e.Message }

// IsEpinetRuleError returns the refusal in err, if it is one.
func IsEpinetRuleError(err error) (*EpinetRuleError, bool) {
	var refused *EpinetRuleError
	ok := errors.As(err, &refused)
	return refused, ok
}

func refuseEpinet(format string, args ...any) error {
	return &EpinetRuleError{Message: fmt.Sprintf(format, args...)}
}

var epinetVerbs = map[string][]string{
	"StoryFragment": {"ENTERED", "PAGEVIEWED"},
	"Pane":          {"READ", "GLOSSED", "CLICKED", "WATCHED"},
}

func isQuestionStep(step *content.EpinetStep) bool {
	return step.GateType == "identifyAs" || step.GateType == "belief"
}

func stepObject(step *content.EpinetStep) string {
	if step.ObjectType == nil {
		return ""
	}
	return *step.ObjectType
}

func stepQuestion(step *content.EpinetStep) string {
	if step.BeliefSlug == nil {
		return ""
	}
	return *step.BeliefSlug
}

// checkEpinet refuses a journey the charts could not be drawn from. before is the stored
// one: content that is gone since then is kept as it was, so an old step can stand while
// another is changed.
func checkEpinet(tenantCtx *tenant.Context, before, epinet *content.EpinetNode) error {
	if len(epinet.Steps) == 0 || len(epinet.Steps) > maxEpinetSteps {
		return refuseEpinet("A journey has 1 to %d steps", maxEpinetSteps)
	}
	everyPageView, goals := false, 0
	questions, events := map[string]bool{}, map[string][]*content.EpinetStep{}
	for _, step := range epinet.Steps {
		if step == nil {
			return refuseEpinet("A step is empty")
		}
		step.Title = strings.Join(strings.Fields(step.Title), " ")
		if step.Title == "" || utf8.RuneCountInString(step.Title) > maxEpinetStepTitle {
			return refuseEpinet("Give every step a name of %d characters or fewer", maxEpinetStepTitle)
		}
		if len(step.Values) == 0 {
			return refuseEpinet("%s: choose what counts", step.Title)
		}
		switch step.GateType {
		case "identifyAs", "belief":
			slug := stepQuestion(step)
			if questions[slug] {
				return refuseEpinet("%s: another step already asks this question", step.Title)
			}
			questions[slug] = true
			belief, err := tenantCtx.BeliefRepo().FindBySlug(tenantCtx.TenantID, slug)
			if err != nil {
				return fmt.Errorf("failed to look up the question: %w", err)
			}
			if belief == nil {
				if !stepStood(before, step) {
					return refuseEpinet("%s: this visitor question does not exist", step.Title)
				}
			} else if (belief.Scale == "custom") != (step.GateType == "identifyAs") {
				return refuseEpinet("%s: this question is of another kind", step.Title)
			}
		case "commitmentAction", "conversionAction":
			object := stepObject(step)
			for _, verb := range step.Values {
				if !slices.Contains(epinetVerbs[object], verb) {
					return refuseEpinet("%s: this cannot be counted", step.Title)
				}
				key := step.GateType + " " + object + " " + verb
				for _, other := range events[key] {
					if len(step.ObjectIDs) == 0 || len(other.ObjectIDs) == 0 || slices.ContainsFunc(step.ObjectIDs, func(id string) bool { return slices.Contains(other.ObjectIDs, id) }) {
						return refuseEpinet("%s and %s count the same thing, and would be drawn as one", other.Title, step.Title)
					}
				}
				events[key] = append(events[key], step)
			}
			if step.GateType == "conversionAction" {
				goals++
			} else if object == "StoryFragment" && slices.Contains(step.Values, "PAGEVIEWED") && len(step.ObjectIDs) == 0 {
				everyPageView = true
			}
			if err := checkStepObjects(tenantCtx, before, step, object); err != nil {
				return err
			}
		default:
			return refuseEpinet("%s: this kind of step does not exist", step.Title)
		}
	}
	if goals > 1 {
		return refuseEpinet("A journey has one goal")
	}
	if !everyPageView {
		return refuseEpinet("One step has to count every page opened: the Dashboard's totals are made from it")
	}
	return nil
}

func checkStepObjects(tenantCtx *tenant.Context, before *content.EpinetNode, step *content.EpinetStep, object string) error {
	for _, id := range step.ObjectIDs {
		found := false
		if object == "Pane" {
			pane, err := tenantCtx.PaneRepo().FindByID(tenantCtx.TenantID, id)
			if err != nil {
				return fmt.Errorf("failed to look up the section: %w", err)
			}
			found = pane != nil
		} else {
			page, err := tenantCtx.StoryFragmentRepo().FindByID(tenantCtx.TenantID, id)
			if err != nil {
				return fmt.Errorf("failed to look up the page: %w", err)
			}
			found = page != nil
		}
		if !found && !stepStood(before, step) {
			return refuseEpinet("%s: a page or section it names does not exist", step.Title)
		}
	}
	return nil
}

// stepStood reports whether the stored journey already has a step that counts the same.
func stepStood(before *content.EpinetNode, step *content.EpinetStep) bool {
	return before != nil && slices.ContainsFunc(before.Steps, func(old *content.EpinetStep) bool {
		return old != nil && old.GateType == step.GateType && stepQuestion(old) == stepQuestion(step) && slices.Equal(old.ObjectIDs, step.ObjectIDs)
	})
}

// followAnswers adds a question's new answers to the journeys that have a step for it. Old
// answers stay, so past visitors keep their place. Without it a new answer would be drawn
// as no answer at all.
func (s *EpinetService) followAnswers(tenantCtx *tenant.Context, belief *content.BeliefNode) error {
	if belief.Scale != "custom" {
		return nil
	}
	epinets, err := tenantCtx.EpinetRepo().FindAll(tenantCtx.TenantID)
	if err != nil {
		return err
	}
	for _, epinet := range epinets {
		if epinet == nil {
			continue
		}
		next := *epinet
		next.Steps = slices.Clone(epinet.Steps)
		changed := false
		for i, step := range next.Steps {
			if step == nil || step.GateType != "identifyAs" || stepQuestion(step) != belief.Slug {
				continue
			}
			grown := *step
			grown.Values = slices.Clone(step.Values)
			for _, answer := range belief.CustomValues {
				if !slices.Contains(grown.Values, answer) {
					grown.Values = append(grown.Values, answer)
					changed = true
				}
			}
			next.Steps[i] = &grown
		}
		if changed {
			if err := s.store(tenantCtx, &next); err != nil {
				return err
			}
		}
	}
	return nil
}

// AskFirst puts a question at the front of the site's journey, unless the journey already
// has a step that asks who someone is. It is what magic paths add when they are saved.
func (s *EpinetService) AskFirst(tenantCtx *tenant.Context, belief *content.BeliefNode) error {
	epinets, err := tenantCtx.EpinetRepo().FindAll(tenantCtx.TenantID)
	if err != nil {
		return err
	}
	epinet := PrimaryEpinet(epinets)
	if epinet == nil || belief.Scale != "custom" || slices.ContainsFunc(epinet.Steps, func(step *content.EpinetStep) bool { return step != nil && step.GateType == "identifyAs" }) {
		return nil
	}
	object, slug := "Belief", belief.Slug
	next := *epinet
	next.Steps = append([]*content.EpinetStep{{
		GateType: "identifyAs", Title: "Who they are", Values: slices.Clone(belief.CustomValues), ObjectType: &object, BeliefSlug: &slug,
	}}, epinet.Steps...)
	return s.store(tenantCtx, &next)
}

// PrimaryEpinet is the one journey the Dashboard and the public chart show: the promoted
// one (the lowest id if several are), else the lowest id.
func PrimaryEpinet(epinets []*content.EpinetNode) *content.EpinetNode {
	var primary *content.EpinetNode
	for _, epinet := range epinets {
		if epinet != nil && (primary == nil || epinet.Promoted && !primary.Promoted || epinet.Promoted == primary.Promoted && epinet.ID < primary.ID) {
			primary = epinet
		}
	}
	return primary
}
