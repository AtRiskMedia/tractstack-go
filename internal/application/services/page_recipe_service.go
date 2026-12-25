// Package services provides business logic and orchestration for the application.
package services

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/shapes"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/transcript"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
)

// PageRecipe is the root schema of a page recipe (v1): everything needed to
// generate one type of page from a resource.
// Every top-level field is declared here, because fields the struct doesn't
// declare are dropped on a read-then-save round trip. The nested parts use
// json.RawMessage so that every field inside them is kept as written.
type PageRecipe struct {
	ID      string          `json:"id"`
	Title   string          `json:"title"`
	Version int             `json:"version"`
	Source  json.RawMessage `json:"source,omitempty"`
	LLM     json.RawMessage `json:"llm,omitempty"`
	Page    json.RawMessage `json:"page,omitempty"`
	// Striping is the two colours the page's panes take in turn:
	// {"colours": [first, second]}. A page made from the recipe is striped
	// with them; without it the page is not striped.
	Striping json.RawMessage   `json:"striping,omitempty"`
	Sections []json.RawMessage `json:"sections"`
}

// RecipeStriping is the typed view of a recipe's "striping".
type RecipeStriping struct {
	Colours []string `json:"colours"`
}

// RecipeSource is the typed view of a recipe's "source".
type RecipeSource struct {
	ResourceCategory string `json:"resourceCategory"`
}

// RecipeLLM is the typed view of an "llm" block, at recipe or section level.
// A section's block overrides the recipe's field by field.
type RecipeLLM struct {
	// Model is the model to call. Empty uses the default of the vendor that
	// answers for the tenant.
	Model     string `json:"model,omitempty"`
	MaxTokens int    `json:"maxTokens,omitempty"`
	// Temperature is read so a stored recipe that holds it still loads. It is
	// never sent: current models refuse it. Validate warns about it.
	Temperature    *float64 `json:"temperature,omitempty"`
	TimeoutSeconds int      `json:"timeoutSeconds,omitempty"`
}

// RecipeDesignRef names one design-library entry.
type RecipeDesignRef struct {
	Category string `json:"category"`
	Title    string `json:"title"`
}

// RecipeSectionInput is the typed view of a section's "input".
type RecipeSectionInput struct {
	Source            string   `json:"source"`
	AllowedSpanTypes  []string `json:"allowedSpanTypes,omitempty"`
	RequiredSpanTypes []string `json:"requiredSpanTypes,omitempty"`
}

// RecipePrompt is a section's default prompt.
type RecipePrompt struct {
	System       string `json:"system"`
	UserTemplate string `json:"user_template"`
}

// RecipeSeekButton is the typed view of a moments section's "seekButton": the
// button the wizard adds to each moment pane. It is never generated copy.
type RecipeSeekButton struct {
	Label              string              `json:"label"`
	ButtonClasses      map[string][]string `json:"buttonClasses"`
	ButtonHoverClasses map[string][]string `json:"buttonHoverClasses"`
}

// RecipeBreaks is the typed view of a moments section's "breaks": one visual
// break in front of each moment pane, cycling through Variants in order.
type RecipeBreaks struct {
	Enabled    bool     `json:"enabled"`
	Variants   []string `json:"variants"`
	Collection string   `json:"collection"`
}

// RecipeSection is the typed view of one section (one building block).
//
// A design is the styled container the copy goes into, never the copy itself.
// Every section has one Design. A moments section also has an AlternateDesign:
// its panes start with Design and flip between the two.
//
// Video names the player section a text or moments section draws from.
type RecipeSection struct {
	ID                string              `json:"id"`
	Label             string              `json:"label"`
	Kind              string              `json:"kind"`
	Video             string              `json:"video,omitempty"`
	Input             *RecipeSectionInput `json:"input,omitempty"`
	Prompt            *RecipePrompt       `json:"prompt,omitempty"`
	Design            *RecipeDesignRef    `json:"design,omitempty"`
	AlternateDesign   *RecipeDesignRef    `json:"alternateDesign,omitempty"`
	LLM               *RecipeLLM          `json:"llm,omitempty"`
	VerbatimSpanTypes []string            `json:"verbatimSpanTypes,omitempty"`
	SeekButton        *RecipeSeekButton   `json:"seekButton,omitempty"`
	Breaks            *RecipeBreaks       `json:"breaks,omitempty"`
}

// Section kinds.
const (
	RecipeSectionKindText    = "text"
	RecipeSectionKindMoments = "moments"
	RecipeSectionKindPlayer  = "player"
)

// Input sources.
const (
	RecipeInputFullTranscript = "fullTranscript"
	RecipeInputMoments        = "moments"
)

// RecipeInputSources is the registry of input sources. Add an entry to extend
// the set.
var RecipeInputSources = []string{
	RecipeInputFullTranscript,
	RecipeInputMoments,
}

// RecipeSectionKinds is the registry of section kinds: each kind maps to the
// input sources it accepts. A kind with no sources takes no input and no
// prompt, and makes no LLM call. Add an entry to extend the set.
var RecipeSectionKinds = map[string][]string{
	RecipeSectionKindText:    {RecipeInputFullTranscript},
	RecipeSectionKindMoments: {RecipeInputMoments},
	RecipeSectionKindPlayer:  {},
}

// RecipeMaxVideos caps the player sections of a recipe. Sections already name
// their player (RecipeSection.Video), so raising the cap doesn't reshape recipes.
const RecipeMaxVideos = 1

// RecipeDefaultBreakCollection is the shape collection breaks use when a
// recipe doesn't name one.
const RecipeDefaultBreakCollection = "kCz"

// RecipeDefaultSeekButtonLabel is the label a moments section's seek button
// gets when the recipe doesn't set one.
const RecipeDefaultSeekButtonLabel = "Watch this Moment"

// bunnyCodeHookPrefix starts the copy of a Bunny player code node.
const bunnyCodeHookPrefix = "bunny("

// IsValidRecipePathParam reports whether a recipe category or name is safe to
// use as a path element (utilities.IsValidPathParam).
func IsValidRecipePathParam(value string) bool {
	return utilities.IsValidPathParam(value)
}

// RecipeValidationItem is one validation finding. Field is the JSON path into
// the recipe; Message is shown to the user as is.
type RecipeValidationItem struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// RecipeValidation is the result of validating a recipe. Both lists are always
// present. Errors block a save and a run; warnings never block.
type RecipeValidation struct {
	Errors   []RecipeValidationItem `json:"errors"`
	Warnings []RecipeValidationItem `json:"warnings"`
}

// HasErrors reports whether the validation found any error.
func (v *RecipeValidation) HasErrors() bool {
	return len(v.Errors) > 0
}

func (v *RecipeValidation) addError(field, format string, args ...any) {
	v.Errors = append(v.Errors, RecipeValidationItem{Field: field, Message: fmt.Sprintf(format, args...)})
}

func (v *RecipeValidation) addWarning(field, format string, args ...any) {
	v.Warnings = append(v.Warnings, RecipeValidationItem{Field: field, Message: fmt.Sprintf(format, args...)})
}

// RecipeRequestError is a refused recipe request, with the HTTP status the
// handler should answer.
type RecipeRequestError struct {
	Status  int
	Message string
}

func (e *RecipeRequestError) Error() string { return e.Message }

// PageRecipeService manages the storage, retrieval and validation of page recipes.
type PageRecipeService struct {
	loader            tenant.RecipeConfigLoader
	llmService        *LLMService
	transcriptService *TranscriptService
	logger            *logging.ChanneledLogger
}

// NewPageRecipeService creates a new instance of the page recipe service.
func NewPageRecipeService(loader tenant.RecipeConfigLoader, llmService *LLMService, transcriptService *TranscriptService, logger *logging.ChanneledLogger) *PageRecipeService {
	return &PageRecipeService{
		loader:            loader,
		llmService:        llmService,
		transcriptService: transcriptService,
		logger:            logger,
	}
}

// GetRecipe fetches the requested recipe: the tenant's file, or the system
// default when the tenant has none.
func (s *PageRecipeService) GetRecipe(tenantID, category, name string) (*PageRecipe, error) {

	filename := fmt.Sprintf("%s.json", name)

	data, err := s.loader.ReadRecipe(tenantID, category, filename)
	if err != nil {
		return nil, fmt.Errorf("failed to read recipe data: %w", err)
	}

	var recipe PageRecipe
	if err := json.Unmarshal(data, &recipe); err != nil {
		return nil, fmt.Errorf("failed to parse recipe JSON: %w", err)
	}

	return &recipe, nil
}

// SaveRecipe persists a recipe to the tenant's configuration directory and
// lists it in the tenant manifest under its title. The caller validates first.
func (s *PageRecipeService) SaveRecipe(tenantID, category, name string, recipe *PageRecipe) error {

	data, err := json.MarshalIndent(recipe, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal recipe: %w", err)
	}

	filename := fmt.Sprintf("%s.json", name)
	if err := s.loader.WriteRecipe(tenantID, category, filename, data); err != nil {
		return fmt.Errorf("failed to write recipe file: %w", err)
	}

	if err := s.loader.UpsertManifestEntry(tenantID, category, name, recipe.Title); err != nil {
		return fmt.Errorf("failed to update recipe manifest: %w", err)
	}

	return nil
}

// DeleteRecipe removes a tenant recipe and its manifest entry. A system default
// can't be deleted; deleting a tenant override of one restores the default.
func (s *PageRecipeService) DeleteRecipe(tenantID, category, name string) error {

	if err := s.loader.DeleteRecipe(tenantID, category, name); err != nil {
		return err
	}

	return nil
}

// ListRecipes returns the merged system and tenant recipe manifests (titles and names).
func (s *PageRecipeService) ListRecipes(tenantID string) (map[string][]tenant.RecipeListEntry, error) {

	recipes, err := s.loader.ListRecipes(tenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to list recipes via loader: %w", err)
	}

	return recipes, nil
}

// ParseRecipeSection decodes one raw section into its typed view.
func ParseRecipeSection(raw json.RawMessage) (*RecipeSection, error) {
	var section RecipeSection
	if err := json.Unmarshal(raw, &section); err != nil {
		return nil, err
	}
	return &section, nil
}

// ParseRecipeLLM decodes a raw "llm" block. An absent block is empty.
func ParseRecipeLLM(raw json.RawMessage) (RecipeLLM, error) {
	var llm RecipeLLM
	if len(raw) == 0 || string(raw) == "null" {
		return llm, nil
	}
	if err := json.Unmarshal(raw, &llm); err != nil {
		return llm, err
	}
	return llm, nil
}

// MergeRecipeLLM returns the recipe-level settings with the section's laid
// over them field by field.
func MergeRecipeLLM(recipeLLM RecipeLLM, sectionLLM *RecipeLLM) RecipeLLM {
	merged := recipeLLM
	if sectionLLM == nil {
		return merged
	}
	if sectionLLM.Model != "" {
		merged.Model = sectionLLM.Model
	}
	if sectionLLM.MaxTokens != 0 {
		merged.MaxTokens = sectionLLM.MaxTokens
	}
	if sectionLLM.Temperature != nil {
		merged.Temperature = sectionLLM.Temperature
	}
	if sectionLLM.TimeoutSeconds != 0 {
		merged.TimeoutSeconds = sectionLLM.TimeoutSeconds
	}
	return merged
}

// Validate checks a recipe against the path it is stored at, the registries,
// the tenant's design library and the LLM Gateway's model list.
func (s *PageRecipeService) Validate(tenantCtx *tenant.Context, category, name string, recipe *PageRecipe) *RecipeValidation {
	result := &RecipeValidation{
		Errors:   []RecipeValidationItem{},
		Warnings: []RecipeValidationItem{},
	}

	if !IsValidRecipePathParam(recipe.ID) {
		result.addError("id", "The id %q may only contain lowercase letters, digits and hyphens", recipe.ID)
	} else if recipe.ID != name {
		result.addError("id", "The id %q must equal the recipe's name %q", recipe.ID, name)
	}

	if strings.TrimSpace(recipe.Title) == "" {
		result.addError("title", "A title is required")
	}

	var source RecipeSource
	if len(recipe.Source) > 0 {
		if err := json.Unmarshal(recipe.Source, &source); err != nil {
			result.addError("source", "The source can't be read: %s", err.Error())
		}
	}
	if source.ResourceCategory != category {
		result.addError("source.resourceCategory", "The resource category %q must equal the recipe's category %q", source.ResourceCategory, category)
	}

	recipeLLM, err := ParseRecipeLLM(recipe.LLM)
	if err != nil {
		result.addError("llm", "The llm settings can't be read: %s", err.Error())
	}
	modelFields := map[string]string{}
	if recipeLLM.Model != "" {
		modelFields["llm.model"] = recipeLLM.Model
	}
	if recipeLLM.Temperature != nil {
		result.addWarning("llm.temperature", "temperature is no longer sent to the model; remove it")
	}

	// The stripe pair, when the recipe has one: exactly two colours.
	var striping *RecipeStriping
	if len(recipe.Striping) > 0 && string(recipe.Striping) != "null" {
		var parsed RecipeStriping
		if err := json.Unmarshal(recipe.Striping, &parsed); err != nil {
			result.addError("striping", "The striping can't be read: %s", err.Error())
		} else if len(parsed.Colours) != 2 || strings.TrimSpace(parsed.Colours[0]) == "" || strings.TrimSpace(parsed.Colours[1]) == "" {
			result.addError("striping", "Striping needs exactly two colours")
		} else {
			striping = &parsed
		}
	}

	// First pass: decode the sections, so cross-references can be resolved.
	sections := make([]*RecipeSection, len(recipe.Sections))
	for i, raw := range recipe.Sections {
		section, err := ParseRecipeSection(raw)
		if err != nil {
			result.addError(fmt.Sprintf("sections[%d]", i), "The section can't be read: %s", err.Error())
			continue
		}
		sections[i] = section
	}

	playerSectionIDs := map[string]bool{}
	for _, section := range sections {
		if section != nil && section.Kind == RecipeSectionKindPlayer {
			playerSectionIDs[section.ID] = true
		}
	}

	seenIDs := map[string]bool{}
	momentsByVideo := map[string]bool{}
	playerCount := 0
	for i, section := range sections {
		if section == nil {
			continue
		}
		field := fmt.Sprintf("sections[%d]", i)

		if section.ID == "" {
			result.addError(field+".id", "A section id is required")
		} else if seenIDs[section.ID] {
			result.addError(field+".id", "The section id %q is used more than once", section.ID)
		}
		seenIDs[section.ID] = true

		allowedSources, kindKnown := RecipeSectionKinds[section.Kind]
		if !kindKnown {
			result.addError(field+".kind", "The section kind %q is not known", section.Kind)
		}

		if kindKnown {
			if len(allowedSources) == 0 {
				if section.Input != nil {
					result.addError(field+".input", "A %q section takes no input", section.Kind)
				}
				if section.Prompt != nil {
					result.addError(field+".prompt", "A %q section takes no prompt", section.Kind)
				}
			} else {
				if section.Input == nil {
					result.addError(field+".input", "A %q section needs an input source", section.Kind)
				} else if !slices.Contains(RecipeInputSources, section.Input.Source) {
					result.addError(field+".input.source", "The input source %q is not known", section.Input.Source)
				} else if !slices.Contains(allowedSources, section.Input.Source) {
					result.addError(field+".input.source", "A %q section can't use the input source %q", section.Kind, section.Input.Source)
				}
				if section.Prompt == nil || strings.TrimSpace(section.Prompt.UserTemplate) == "" {
					result.addError(field+".prompt.user_template", "A %q section needs a prompt", section.Kind)
				}
			}
		} else if section.Input != nil && !slices.Contains(RecipeInputSources, section.Input.Source) {
			result.addError(field+".input.source", "The input source %q is not known", section.Input.Source)
		}

		if section.Input != nil {
			validateRecipeSpanTypes(result, field+".input.allowedSpanTypes", section.Input.AllowedSpanTypes)
			validateRecipeSpanTypes(result, field+".input.requiredSpanTypes", section.Input.RequiredSpanTypes)
		}
		validateRecipeSpanTypes(result, field+".verbatimSpanTypes", section.VerbatimSpanTypes)

		switch section.Kind {
		case RecipeSectionKindPlayer:
			playerCount++
			if playerCount > RecipeMaxVideos {
				result.addError(field+".kind", "A recipe can have only one video for now")
			}
			if section.Video != "" {
				result.addError(field+".video", "A %q section is a video itself and names no other", section.Kind)
			}
		case RecipeSectionKindText, RecipeSectionKindMoments:
			// One moments block per video: it holds everything for all of
			// that video's moment panes, however many there are.
			if section.Kind == RecipeSectionKindMoments {
				if momentsByVideo[section.Video] {
					result.addError(field+".kind", "A video has only one %q section; it covers every moment", RecipeSectionKindMoments)
				}
				momentsByVideo[section.Video] = true
			}
			if section.Video == "" {
				result.addError(field+".video", "A %q section must name the video it draws from", section.Kind)
			} else if !playerSectionIDs[section.Video] {
				result.addError(field+".video", "%q is not a %q section of this recipe", section.Video, RecipeSectionKindPlayer)
			}
		}

		s.validateRecipeDesign(result, tenantCtx, field+".design", section.Kind, section.Design, true)

		// A moments section used to alternate between two designs. The page's
		// striping gives the second colour now, so an alternate design is read
		// by nothing; a recipe that still has one keeps working.
		if section.AlternateDesign != nil {
			result.addWarning(field+".alternateDesign", "The alternate design is no longer used: the recipe's two stripe colours give each section its background")
		}

		if section.Breaks != nil && section.Kind != RecipeSectionKindMoments {
			result.addError(field+".breaks", "Only a %q section has breaks", RecipeSectionKindMoments)
		}
		if section.Kind == RecipeSectionKindMoments && section.Breaks != nil && section.Breaks.Enabled {
			collection := section.Breaks.Collection
			if collection == "" {
				collection = RecipeDefaultBreakCollection
			}
			if len(section.Breaks.Variants) == 0 {
				result.addError(field+".breaks.variants", "Breaks are on, so at least one break shape is needed")
			}
			for v, variant := range section.Breaks.Variants {
				if !shapes.HasShape(collection + variant) {
					result.addError(fmt.Sprintf("%s.breaks.variants[%d]", field, v), "The break shape %q is not known", variant)
				}
			}
			// A break takes its two colours from the panes above and below it,
			// and the moment panes take theirs from the stripes.
			switch {
			case striping == nil:
				result.addError("striping", "Breaks are on, so the recipe needs its two stripe colours")
			case sameRecipeColour(striping.Colours[0], striping.Colours[1]):
				result.addError("striping", "Breaks are on, so the two stripe colours must differ; both are %s", recipeColourName(striping.Colours[0]))
			case i > 0 && sections[i-1] != nil && sections[i-1].Kind != RecipeSectionKindMoments:
				// The first moment pane's stripe follows its place on the page:
				// one pane for each section above it.
				first := striping.Colours[i%2]
				if above := findDesignLibraryEntry(tenantCtx, sections[i-1].Design); above != nil && sameRecipeColour(above.Template.BgColour, first) {
					result.addWarning("striping", "The first break will not show: the section above (%q) and the first moment share the background colour %s", sections[i-1].ID, recipeColourName(first))
				}
			}
		}
		if section.LLM != nil && section.LLM.Model != "" {
			modelFields[field+".llm.model"] = section.LLM.Model
		}
		if section.LLM != nil && section.LLM.Temperature != nil {
			result.addWarning(field+".llm.temperature", "temperature is no longer sent to the model; remove it")
		}
	}

	s.validateRecipeModels(result, tenantCtx, modelFields)

	return result
}

func validateRecipeSpanTypes(result *RecipeValidation, field string, spanTypes []string) {
	for i, id := range spanTypes {
		if !transcript.IsSpanType(id) {
			result.addError(fmt.Sprintf("%s[%d]", field, i), "The span type %q is not known", id)
		}
	}
}

// validateRecipeModels checks every llm.model against the model list of the
// vendor that answers for the tenant.
func (s *PageRecipeService) validateRecipeModels(result *RecipeValidation, tenantCtx *tenant.Context, modelFields map[string]string) {
	if len(modelFields) == 0 {
		return
	}

	fields := make([]string, 0, len(modelFields))
	for field := range modelFields {
		fields = append(fields, field)
	}
	slices.Sort(fields)

	models, vendor, err := s.llmService.Models(tenantCtx)
	if err != nil {
		for _, field := range fields {
			if vendor == "" {
				result.addWarning(field, "No Claude or AssemblyAI key is set, so the model %q was not checked", modelFields[field])
			} else {
				result.addWarning(field, "%s can't be reached, so the model %q was not checked", VendorName(vendor), modelFields[field])
			}
		}
		return
	}

	for _, field := range fields {
		modelID := modelFields[field]
		retires, ok := models[modelID]
		if !ok {
			result.addError(field, "The model %q is not offered by %s", modelID, VendorName(vendor))
			continue
		}
		if !retires.IsZero() {
			result.addWarning(field, "The model %q is due to be retired on %s", modelID, retires.UTC().Format("2006-01-02"))
		}
	}
}

// validateRecipeDesign checks one design slot of a section and returns its
// design-library entry, or nil when the slot can't be resolved.
func (s *PageRecipeService) validateRecipeDesign(result *RecipeValidation, tenantCtx *tenant.Context, field, kind string, ref *RecipeDesignRef, required bool) *types.DesignLibraryEntry {
	if ref == nil || (ref.Category == "" && ref.Title == "") {
		if required {
			result.addError(field, "A design is required")
		}
		return nil
	}

	entry := findDesignLibraryEntry(tenantCtx, ref)
	if entry == nil {
		// Reported, never crashed on; the remaining checks need the entry.
		result.addError(field, "Design \"%s / %s\" is not in the design library", ref.Category, ref.Title)
		return nil
	}

	switch kind {
	case RecipeSectionKindText, RecipeSectionKindMoments:
		// Single-column only (v1). markdownCount doesn't indicate a grid.
		if entry.Template.GridLayout != nil {
			result.addError(field, "Design \"%s / %s\" is a two-column layout; only single-column designs can be used here", ref.Category, ref.Title)
		} else if len(entry.Template.Markdowns) == 0 {
			result.addError(field, "Design \"%s / %s\" has no text area to write copy into", ref.Category, ref.Title)
		}
	case RecipeSectionKindPlayer:
		if !designHasBunnyNode(entry) {
			result.addError(field, "Design \"%s / %s\" has no Bunny video player", ref.Category, ref.Title)
		}
	}
	return entry
}

// normaliseRecipeColour reads a pane background the way the editor does when it
// colours a break: no background counts as white.
func normaliseRecipeColour(colour string) string {
	colour = strings.ToLower(strings.TrimSpace(colour))
	switch colour {
	case "", "white", "#fff":
		return "#ffffff"
	}
	return colour
}

func sameRecipeColour(a, b string) bool {
	return normaliseRecipeColour(a) == normaliseRecipeColour(b)
}

func recipeColourName(colour string) string {
	return normaliseRecipeColour(colour)
}

func findDesignLibraryEntry(tenantCtx *tenant.Context, ref *RecipeDesignRef) *types.DesignLibraryEntry {
	if ref == nil || tenantCtx == nil || tenantCtx.Config == nil || tenantCtx.Config.BrandConfig == nil || tenantCtx.Config.BrandConfig.DesignLibrary == nil {
		return nil
	}
	library := *tenantCtx.Config.BrandConfig.DesignLibrary
	for i := range library {
		if library[i].Category == ref.Category && library[i].Title == ref.Title {
			return &library[i]
		}
	}
	return nil
}

// designHasBunnyNode reports whether a design entry holds a code node whose
// copy is a bunny(...) player.
func designHasBunnyNode(entry *types.DesignLibraryEntry) bool {
	for _, markdown := range entry.Template.Markdowns {
		if markdown != nil && storageNodesHaveBunny(markdown.Nodes) {
			return true
		}
	}
	if entry.Template.GridLayout != nil {
		for _, markdown := range entry.Template.GridLayout.Nodes {
			if storageNodesHaveBunny(markdown.Nodes) {
				return true
			}
		}
	}
	return false
}

func storageNodesHaveBunny(nodes []*types.StorageNode) bool {
	for _, node := range nodes {
		if node == nil {
			continue
		}
		if node.TagName == "code" && strings.HasPrefix(node.Copy, bunnyCodeHookPrefix) {
			return true
		}
		if storageNodesHaveBunny(node.Nodes) {
			return true
		}
	}
	return false
}

// RecipeRunner turns a recipe section into the prompt sent to the LLM.
type RecipeRunner struct{}

// NewRecipeRunner creates a RecipeRunner.
func NewRecipeRunner() *RecipeRunner {
	return &RecipeRunner{}
}

var recipePlaceholderPattern = regexp.MustCompile(`\{\{([A-Z0-9_]+)\}\}`)

// FillPrompt fills the {{PLACEHOLDER}} names of a section's prompt from values
// and returns the system and user messages. A placeholder with no value becomes
// empty. Values are inserted as they are and never expanded again.
func (r *RecipeRunner) FillPrompt(section *RecipeSection, values map[string]string) (string, string) {
	if section == nil || section.Prompt == nil {
		return "", ""
	}
	fill := func(text string) string {
		return recipePlaceholderPattern.ReplaceAllStringFunc(text, func(match string) string {
			return values[match[2:len(match)-2]]
		})
	}
	return fill(section.Prompt.System), fill(section.Prompt.UserTemplate)
}

// RecipePreviewRequest is the body of POST /recipes/preview: one section, as
// edited (saved or not), test-run against sample values.
type RecipePreviewRequest struct {
	Section   json.RawMessage   `json:"section"`
	LLM       json.RawMessage   `json:"llm"`
	Values    map[string]string `json:"values"`
	ShellJSON string            `json:"shellJson"`
}

// RecipePreviewResult is the result of a test-run. HTML has been through
// the service's fence stripping.
type RecipePreviewResult struct {
	HTML      string `json:"html"`
	RequestID string `json:"requestId"`
}

// PreviewSection test-runs one text or moments section. Nothing is saved.
// A refused request comes back as a *RecipeRequestError.
func (s *PageRecipeService) PreviewSection(tenantCtx *tenant.Context, request *RecipePreviewRequest) (*RecipePreviewResult, error) {

	if _, ok := tenant.TextVendor(tenantCtx.Config); !ok {
		return nil, &RecipeRequestError{Status: 400, Message: "A Claude or AssemblyAI key is required"}
	}

	if len(request.Section) == 0 {
		return nil, &RecipeRequestError{Status: 400, Message: "a section is required"}
	}
	section, err := ParseRecipeSection(request.Section)
	if err != nil {
		return nil, &RecipeRequestError{Status: 400, Message: "the section can't be read: " + err.Error()}
	}

	allowedSources, kindKnown := RecipeSectionKinds[section.Kind]
	if !kindKnown {
		return nil, &RecipeRequestError{Status: 400, Message: fmt.Sprintf("the section kind %q is not known", section.Kind)}
	}
	if len(allowedSources) == 0 {
		return nil, &RecipeRequestError{Status: 400, Message: fmt.Sprintf("a %q section has no prompt to run", section.Kind)}
	}
	if section.Prompt == nil || strings.TrimSpace(section.Prompt.UserTemplate) == "" {
		return nil, &RecipeRequestError{Status: 400, Message: "the section has no prompt to run"}
	}

	recipeLLM, err := ParseRecipeLLM(request.LLM)
	if err != nil {
		return nil, &RecipeRequestError{Status: 400, Message: "the llm settings can't be read: " + err.Error()}
	}
	llm := MergeRecipeLLM(recipeLLM, section.LLM)

	values := make(map[string]string, len(request.Values)+1)
	for name, value := range request.Values {
		values[name] = value
	}
	values["SHELL_JSON"] = request.ShellJSON

	system, user := NewRecipeRunner().FillPrompt(section, values)

	completion, err := s.llmService.Complete(tenantCtx, RecipeLLMCall(llm, system, user))
	if err != nil {
		return nil, err
	}

	return &RecipePreviewResult{
		HTML:      completion.Content,
		RequestID: completion.RequestID,
	}, nil
}

// RecipeRunRequest is the body of POST /recipes/run-section: one instance of
// one section of a stored recipe, run against a real video. The browser sends
// ids and the design shell only; every transcript text is read here.
type RecipeRunRequest struct {
	ResourceID string `json:"resourceId"`
	// Recipe is "<category>/<name>".
	Recipe    string `json:"recipe"`
	SectionID string `json:"sectionId"`
	// MomentID, MomentIndex and MomentCount belong to a moments section.
	MomentID    string `json:"momentId,omitempty"`
	MomentIndex int    `json:"momentIndex,omitempty"`
	MomentCount int    `json:"momentCount,omitempty"`
	ShellJSON   string `json:"shellJson"`
	// UserTemplateOverride replaces the section's user template for this run.
	UserTemplateOverride string `json:"userTemplateOverride,omitempty"`
}

// RecipeRunResult is the result of a run. HTML has been through
// the service's fence stripping. Warnings never block; both fields are always present.
type RecipeRunResult struct {
	HTML      string                 `json:"html"`
	Warnings  []RecipeValidationItem `json:"warnings"`
	RequestID string                 `json:"requestId"`
	// InputHash is the hash of what the transcript gave this instance.
	InputHash string `json:"inputHash"`
	// Vendor and Model name what wrote the copy, as /llm/generate names them.
	// The editor keeps them in the pane's record of what made it.
	Vendor string `json:"vendor"`
	Model  string `json:"model"`
}

// recipeRunError turns a refused transcript request into a refused recipe
// request, so the handler answers it with its own status. Any other error is
// returned as it is.
func recipeRunError(err error) error {
	var transcriptErr *TranscriptRequestError
	if errors.As(err, &transcriptErr) {
		return &RecipeRequestError{Status: transcriptErr.Status, Message: transcriptErr.Message}
	}
	return err
}

// RunSection generates the copy of one instance of a recipe section for a
// video: the whole of a text section, or one moment of a moments section.
// A refused request comes back as a *RecipeRequestError.
func (s *PageRecipeService) RunSection(tenantCtx *tenant.Context, request *RecipeRunRequest) (*RecipeRunResult, error) {

	if _, ok := tenant.TextVendor(tenantCtx.Config); !ok {
		return nil, &RecipeRequestError{Status: 400, Message: "A Claude or AssemblyAI key is required"}
	}
	if request.ResourceID == "" || request.SectionID == "" {
		return nil, &RecipeRequestError{Status: 400, Message: "resourceId and sectionId are required"}
	}

	run, err := s.loadRecipeRun(tenantCtx, request.Recipe, request.ResourceID)
	if err != nil {
		return nil, err
	}
	section, err := run.section(request.SectionID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(request.UserTemplateOverride) != "" {
		prompt := *section.Prompt
		prompt.UserTemplate = request.UserTemplateOverride
		section.Prompt = &prompt
	}

	values, verbatim, err := s.sectionSource(tenantCtx, run, section, request.MomentID)
	if err != nil {
		return nil, err
	}
	inputHash := RecipeInputHash(values)
	values["SHELL_JSON"] = request.ShellJSON
	values["VIDEO_TITLE"] = run.resource.Title
	if section.Input.Source == RecipeInputMoments {
		values["MOMENT_INDEX"] = fmt.Sprintf("%d", request.MomentIndex)
		values["MOMENT_COUNT"] = fmt.Sprintf("%d", request.MomentCount)
	}

	recipeLLM, err := ParseRecipeLLM(run.recipe.LLM)
	if err != nil {
		return nil, &RecipeRequestError{Status: 400, Message: "the llm settings can't be read: " + err.Error()}
	}
	system, user := NewRecipeRunner().FillPrompt(section, values)

	completion, err := s.llmService.Complete(tenantCtx, RecipeLLMCall(MergeRecipeLLM(recipeLLM, section.LLM), system, user))
	if err != nil {
		return nil, err
	}

	result := &RecipeRunResult{
		HTML:      completion.Content,
		Warnings:  VerbatimWarnings(completion.Content, verbatim),
		RequestID: completion.RequestID,
		InputHash: inputHash,
		Vendor:    string(completion.Vendor),
		Model:     completion.Model,
	}
	return result, nil
}

// recipeRun is a stored recipe ready to run against one video.
type recipeRun struct {
	recipe       *PageRecipe
	resource     *content.ResourceNode
	transcriptID string
}

// loadRecipeRun loads a stored recipe ("<category>/<name>") and the video it
// is run against, and refuses a recipe with validation errors, a resource that
// is not a video, and a video with no transcript.
func (s *PageRecipeService) loadRecipeRun(tenantCtx *tenant.Context, recipeRef, resourceID string) (*recipeRun, error) {
	category, name, ok := strings.Cut(recipeRef, "/")
	if !ok || !IsValidRecipePathParam(category) || !IsValidRecipePathParam(name) {
		return nil, &RecipeRequestError{Status: 400, Message: "invalid recipe category or name"}
	}

	recipe, err := s.GetRecipe(tenantCtx.TenantID, category, name)
	if err != nil {
		if IsRecipeNotFound(err) {
			return nil, &RecipeRequestError{Status: 404, Message: "recipe not found"}
		}
		return nil, err
	}
	if validation := s.Validate(tenantCtx, category, name, recipe); validation.HasErrors() {
		first := validation.Errors[0]
		return nil, &RecipeRequestError{Status: 400, Message: fmt.Sprintf("The recipe has errors and can't be run: %s", first.Message)}
	}

	resource, err := tenantCtx.ResourceRepo().FindByID(tenantCtx.TenantID, resourceID)
	if err != nil {
		return nil, err
	}
	if resource == nil || !IsBunnyVideoResource(resource) {
		return nil, &RecipeRequestError{Status: 404, Message: "Video not found."}
	}
	transcriptID, err := s.transcriptService.TranscriptIDForResource(tenantCtx, resourceID)
	if err != nil {
		return nil, recipeRunError(err)
	}
	return &recipeRun{recipe: recipe, resource: resource, transcriptID: transcriptID}, nil
}

// section returns the recipe's section with the given id, when it has a prompt
// to run.
func (r *recipeRun) section(sectionID string) (*RecipeSection, error) {
	var section *RecipeSection
	for _, raw := range r.recipe.Sections {
		parsed, err := ParseRecipeSection(raw)
		if err == nil && parsed.ID == sectionID {
			section = parsed
			break
		}
	}
	if section == nil {
		return nil, &RecipeRequestError{Status: 404, Message: fmt.Sprintf("the recipe has no section %q", sectionID)}
	}
	if len(RecipeSectionKinds[section.Kind]) == 0 || section.Prompt == nil || section.Input == nil {
		return nil, &RecipeRequestError{Status: 400, Message: fmt.Sprintf("a %q section has no prompt to run", section.Kind)}
	}
	return section, nil
}

// sectionSource reads what the transcript gives one instance of a section:
// the placeholder values that come from what was said and marked, and the
// spans the copy must reproduce word for word. It holds nothing else: the
// shell, the title and a moment's index and count are added by the run.
func (s *PageRecipeService) sectionSource(tenantCtx *tenant.Context, run *recipeRun, section *RecipeSection, momentID string) (map[string]string, []ResolvedSpan, error) {
	values := map[string]string{}
	var verbatim []ResolvedSpan

	switch section.Input.Source {
	case RecipeInputFullTranscript:
		text, err := s.transcriptService.CorrectedText(tenantCtx, run.transcriptID, TranscriptTextPrompt, -1, -1)
		if err != nil {
			return nil, nil, recipeRunError(err)
		}
		values["TRANSCRIPT"] = text

	case RecipeInputMoments:
		if momentID == "" {
			return nil, nil, &RecipeRequestError{Status: 400, Message: "momentId is required for a moments section"}
		}
		stored, err := tenantCtx.TranscriptMomentRepo().FindByID(tenantCtx.TenantID, momentID)
		if err != nil {
			return nil, nil, err
		}
		if stored == nil {
			return nil, nil, &RecipeRequestError{Status: 404, Message: "The moment was not found."}
		}
		if stored.TranscriptID != run.transcriptID {
			return nil, nil, &RecipeRequestError{Status: 400, Message: "The moment does not belong to this video."}
		}
		moment, err := s.transcriptService.ResolveMoment(tenantCtx, momentID, section.Input.AllowedSpanTypes, section.Input.RequiredSpanTypes)
		if err != nil {
			return nil, nil, recipeRunError(err)
		}
		values["RANGE_TEXT"] = moment.Text
		for _, spanType := range transcript.SpanTypes {
			var lines []string
			for _, span := range moment.Spans {
				if span.Type == spanType.ID {
					lines = append(lines, span.Text)
				}
			}
			values[spanType.Placeholder] = strings.Join(lines, "\n")
		}
		for _, span := range moment.Spans {
			if slices.Contains(section.VerbatimSpanTypes, span.Type) {
				verbatim = append(verbatim, span)
			}
		}
	}
	return values, verbatim, nil
}

// RecipeInputHash is the SHA-256, in hex, of the transcript-derived values of
// one instance (see sectionSource). The same words and selections give the
// same hash; a correction inside the moment, or a moved selection, gives
// another. Writing another moment, renaming the video or changing the design
// does not change it.
func RecipeInputHash(values map[string]string) string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	hash := sha256.New()
	for _, key := range keys {
		hash.Write([]byte(key))
		hash.Write([]byte{0})
		hash.Write([]byte(values[key]))
		hash.Write([]byte{0})
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// RecipeInputHashesRequest is the body of POST /recipes/input-hashes.
type RecipeInputHashesRequest struct {
	ResourceID string `json:"resourceId"`
	// Recipe is "<category>/<name>".
	Recipe string                `json:"recipe"`
	Items  []RecipeInputHashItem `json:"items"`
}

// RecipeInputHashItem names one instance: a text section, or one moment of a
// moments section. In an answer it carries the instance's current hash, or
// why it has none.
type RecipeInputHashItem struct {
	SectionID string `json:"sectionId"`
	MomentID  string `json:"momentId,omitempty"`
	InputHash string `json:"inputHash,omitempty"`
	Error     string `json:"error,omitempty"`
}

// RecipeInputHashesMax caps the instances of one request.
const RecipeInputHashesMax = 500

// InputHashes returns the current input hash of each instance, in the order
// asked, without calling a model and without writing anything. An instance
// that cannot be resolved (a deleted moment, a section the recipe no longer
// has) answers with its error; the others still answer.
func (s *PageRecipeService) InputHashes(tenantCtx *tenant.Context, request *RecipeInputHashesRequest) ([]RecipeInputHashItem, error) {
	if request.ResourceID == "" {
		return nil, &RecipeRequestError{Status: 400, Message: "resourceId is required"}
	}
	if len(request.Items) > RecipeInputHashesMax {
		return nil, &RecipeRequestError{Status: 400, Message: fmt.Sprintf("at most %d items", RecipeInputHashesMax)}
	}
	run, err := s.loadRecipeRun(tenantCtx, request.Recipe, request.ResourceID)
	if err != nil {
		return nil, err
	}

	answers := make([]RecipeInputHashItem, len(request.Items))
	// The whole transcript is read once, however many text sections ask.
	textHashes := map[string]string{}
	for i, item := range request.Items {
		answers[i] = RecipeInputHashItem{SectionID: item.SectionID, MomentID: item.MomentID}
		section, err := run.section(item.SectionID)
		if err != nil {
			answers[i].Error = err.Error()
			continue
		}
		if section.Input.Source == RecipeInputFullTranscript {
			if hash, done := textHashes[string(section.Input.Source)]; done {
				answers[i].InputHash = hash
				continue
			}
		}
		values, _, err := s.sectionSource(tenantCtx, run, section, item.MomentID)
		if err != nil {
			var refused *RecipeRequestError
			if !errors.As(err, &refused) {
				return nil, err
			}
			answers[i].Error = refused.Message
			continue
		}
		answers[i].InputHash = RecipeInputHash(values)
		if section.Input.Source == RecipeInputFullTranscript {
			textHashes[string(section.Input.Source)] = answers[i].InputHash
		}
	}
	return answers, nil
}

var (
	verbatimTagPattern   = regexp.MustCompile(`<[^>]*>`)
	verbatimSpacePattern = regexp.MustCompile(`\s+`)
	verbatimQuotes       = strings.NewReplacer(
		"‘", "'", "’", "'", "‚", "'", "‛", "'", "`", "'",
		"“", `"`, "”", `"`, "„", `"`, "‟", `"`, "«", `"`, "»", `"`,
		" ", " ",
	)
)

// normaliseVerbatim prepares text for the verbatim comparison: quote
// characters are made plain and every run of whitespace becomes one space.
func normaliseVerbatim(text string) string {
	return strings.TrimSpace(verbatimSpacePattern.ReplaceAllString(verbatimQuotes.Replace(text), " "))
}

// VerbatimWarnings checks that the text of every given span appears word for
// word in generated HTML. The HTML is compared with its tags stripped and its
// entities unescaped. Each span that is missing gives one warning, whose Field
// is the span type.
func VerbatimWarnings(generatedHTML string, spans []ResolvedSpan) []RecipeValidationItem {
	warnings := []RecipeValidationItem{}
	output := normaliseVerbatim(html.UnescapeString(verbatimTagPattern.ReplaceAllString(generatedHTML, "")))
	for _, span := range spans {
		want := normaliseVerbatim(span.Text)
		if want == "" || strings.Contains(output, want) {
			continue
		}
		label := span.Type
		if spanType, ok := transcript.FindSpanType(span.Type); ok {
			label = strings.ToLower(spanType.Label)
		}
		warnings = append(warnings, RecipeValidationItem{
			Field:   span.Type,
			Message: fmt.Sprintf("A %s is not in the copy word for word: %q", label, span.Text),
		})
	}
	return warnings
}

// RecipeLLMCall builds the Complete call for a filled prompt from merged llm
// settings. Unset settings fall back to Complete's defaults.
func RecipeLLMCall(llm RecipeLLM, system, user string) LLMCall {
	call := LLMCall{
		System:    system,
		User:      user,
		Model:     llm.Model,
		MaxTokens: llm.MaxTokens,
	}
	// timeoutSeconds only raises the default timeout, never lowers it.
	if timeout := time.Duration(llm.TimeoutSeconds) * time.Second; timeout > llmDefaultTimeout {
		call.Timeout = timeout
	}
	return call
}

// IsRecipeNotFound reports whether err is a missing recipe.
func IsRecipeNotFound(err error) bool {
	return errors.Is(err, tenant.ErrRecipeNotFound)
}

// IsDefaultRecipe reports whether err is a refused delete of a system default.
func IsDefaultRecipe(err error) bool {
	return errors.Is(err, tenant.ErrDefaultRecipe)
}
