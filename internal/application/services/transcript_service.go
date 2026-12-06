// Package services provides application-level services that orchestrate
// business logic and coordinate between repositories and domain entities.
package services

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/transcript"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// TranscriptMaxChunksPerRead is the most word chunks one read returns, so no database
// response comes near the libSQL response-size caps.
const TranscriptMaxChunksPerRead = 10

// TranscriptService reads stored video transcripts, and keeps their corrections
// and moments.
type TranscriptService struct {
	logger *logging.ChanneledLogger
}

// NewTranscriptService creates a new transcript service instance.
func NewTranscriptService(logger *logging.ChanneledLogger) *TranscriptService {
	return &TranscriptService{
		logger: logger,
	}
}

// GetTranscript returns a transcript's row (no words), or nil when the id is unknown.
func (s *TranscriptService) GetTranscript(tenantCtx *tenant.Context, id string) (*transcript.Transcript, error) {
	return tenantCtx.TranscriptRepo().FindByID(tenantCtx.TenantID, id)
}

// GetWordChunks returns the word chunks fromChunk..toChunk (inclusive) of a transcript.
// The caller validates the span against TranscriptMaxChunksPerRead.
func (s *TranscriptService) GetWordChunks(tenantCtx *tenant.Context, transcriptID string, fromChunk, toChunk int) ([]transcript.WordChunk, error) {
	return tenantCtx.TranscriptRepo().FindChunks(tenantCtx.TenantID, transcriptID, fromChunk, toChunk)
}

// Corrected-text formats.
const (
	// TranscriptTextPlain joins the words with single spaces.
	TranscriptTextPlain = "plain"
	// TranscriptTextPrompt keeps one paragraph per transcript paragraph,
	// separated by blank lines.
	TranscriptTextPrompt = "prompt"
)

// TranscriptRequestError is a refused transcript request, with the HTTP status
// the handler should answer.
type TranscriptRequestError struct {
	Status  int
	Message string
}

func (e *TranscriptRequestError) Error() string { return e.Message }

func transcriptBadRequest(format string, args ...any) *TranscriptRequestError {
	return &TranscriptRequestError{Status: 400, Message: fmt.Sprintf(format, args...)}
}

func transcriptNotFound(what string) *TranscriptRequestError {
	return &TranscriptRequestError{Status: 404, Message: what + " not found"}
}

// MomentInput is what a caller may set on a moment. Its times, resource and
// position are filled here, never accepted.
type MomentInput struct {
	Label     string
	StartWord int
	EndWord   int
	Spans     []transcript.Span
}

// ResolvedSpan is a moment's selection with its times and corrected text
// (TranscriptTextPlain).
type ResolvedSpan struct {
	Type      string `json:"type"`
	StartWord int    `json:"startWord"`
	EndWord   int    `json:"endWord"`
	StartMs   int64  `json:"startMs"`
	EndMs     int64  `json:"endMs"`
	Text      string `json:"text"`
}

// ResolvedMoment is a moment as its consumers read it: times, the corrected
// text from its start to its stop (TranscriptTextPrompt) and its selections in
// word order. MissingSpanTypes lists the required span types it lacks.
type ResolvedMoment struct {
	ID               string         `json:"id"`
	Label            string         `json:"label"`
	StartMs          int64          `json:"startMs"`
	EndMs            int64          `json:"endMs"`
	StartWord        int            `json:"startWord"`
	EndWord          int            `json:"endWord"`
	Position         int            `json:"position"`
	Version          int            `json:"version"`
	MissingSpanTypes []string       `json:"missingSpanTypes"`
	Spans            []ResolvedSpan `json:"spans"`
	Text             string         `json:"text"`
}

// transcriptWord is one stored word. Times are in milliseconds.
type transcriptWord struct {
	Text    string
	StartMs int64
	EndMs   int64
}

// transcriptWords reads the words of one transcript chunk by chunk and keeps
// them for the length of one request, so no word is fetched twice.
type transcriptWords struct {
	tenantCtx *tenant.Context
	stored    *transcript.Transcript
	chunks    map[int][]transcriptWord
}

func newTranscriptWords(tenantCtx *tenant.Context, stored *transcript.Transcript) *transcriptWords {
	return &transcriptWords{tenantCtx: tenantCtx, stored: stored, chunks: make(map[int][]transcriptWord)}
}

func decodeTranscriptWords(wordsJSON json.RawMessage) ([]transcriptWord, error) {
	var raw [][]json.RawMessage
	if err := json.Unmarshal(wordsJSON, &raw); err != nil {
		return nil, err
	}
	words := make([]transcriptWord, len(raw))
	for i, entry := range raw {
		if len(entry) < 3 {
			return nil, fmt.Errorf("word %d has %d fields", i, len(entry))
		}
		var startMs, endMs float64
		if err := json.Unmarshal(entry[0], &words[i].Text); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(entry[1], &startMs); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(entry[2], &endMs); err != nil {
			return nil, err
		}
		words[i].StartMs = int64(startMs)
		words[i].EndMs = int64(endMs)
	}
	return words, nil
}

// ensure loads the chunks holding startWord..endWord that are not in memory
// yet, at most TranscriptMaxChunksPerRead per query, so no database response
// comes near the libSQL response-size caps.
func (w *transcriptWords) ensure(startWord, endWord int) error {
	if w.stored.ChunkSize <= 0 {
		return fmt.Errorf("transcript %s has no chunk size", w.stored.ID)
	}
	firstChunk := startWord / w.stored.ChunkSize
	lastChunk := endWord / w.stored.ChunkSize

	for chunk := firstChunk; chunk <= lastChunk; chunk++ {
		if _, loaded := w.chunks[chunk]; loaded {
			continue
		}
		toChunk := chunk + TranscriptMaxChunksPerRead - 1
		if toChunk > lastChunk {
			toChunk = lastChunk
		}
		rows, err := w.tenantCtx.TranscriptRepo().FindChunks(w.tenantCtx.TenantID, w.stored.ID, chunk, toChunk)
		if err != nil {
			return err
		}
		for _, row := range rows {
			words, err := decodeTranscriptWords(row.WordsJSON)
			if err != nil {
				return fmt.Errorf("failed to read word chunk %d of transcript %s: %w", row.ChunkIndex, w.stored.ID, err)
			}
			w.chunks[row.ChunkIndex] = words
		}
		if _, loaded := w.chunks[chunk]; !loaded {
			return fmt.Errorf("word chunk %d of transcript %s is missing", chunk, w.stored.ID)
		}
	}
	return nil
}

// at returns a word by its global index. The caller has called ensure for it.
func (w *transcriptWords) at(index int) (transcriptWord, bool) {
	chunk := index / w.stored.ChunkSize
	words, loaded := w.chunks[chunk]
	offset := index - chunk*w.stored.ChunkSize
	if !loaded || offset < 0 || offset >= len(words) {
		return transcriptWord{}, false
	}
	return words[offset], true
}

// appliedEdits answers per-word questions about a transcript's corrections.
type appliedEdits struct {
	overrides map[int]string
	// excluded is sorted and holds no overlapping ranges.
	excluded []transcript.WordRange
}

func newAppliedEdits(data transcript.EditsData) *appliedEdits {
	applied := &appliedEdits{
		overrides: make(map[int]string, len(data.WordOverrides)),
		excluded:  mergeWordRanges(data.Excluded),
	}
	for key, text := range data.WordOverrides {
		if index, err := strconv.Atoi(key); err == nil {
			applied.overrides[index] = text
		}
	}
	return applied
}

func (e *appliedEdits) isExcluded(index int) bool {
	i := sort.Search(len(e.excluded), func(i int) bool { return e.excluded[i].EndWord >= index })
	return i < len(e.excluded) && e.excluded[i].StartWord <= index
}

func (e *appliedEdits) text(index int, original string) string {
	if override, ok := e.overrides[index]; ok {
		return override
	}
	return original
}

// mergeWordRanges sorts ranges by start and merges the ones that overlap.
// Ranges that only touch stay separate.
func mergeWordRanges(ranges []transcript.WordRange) []transcript.WordRange {
	sorted := append([]transcript.WordRange{}, ranges...)
	sort.SliceStable(sorted, func(a, b int) bool {
		if sorted[a].StartWord != sorted[b].StartWord {
			return sorted[a].StartWord < sorted[b].StartWord
		}
		return sorted[a].EndWord < sorted[b].EndWord
	})

	merged := make([]transcript.WordRange, 0, len(sorted))
	for _, current := range sorted {
		if last := len(merged) - 1; last >= 0 && current.StartWord <= merged[last].EndWord {
			if current.EndWord > merged[last].EndWord {
				merged[last].EndWord = current.EndWord
			}
			continue
		}
		merged = append(merged, current)
	}
	return merged
}

// NormalizeSpans sorts spans by their first word and merges overlapping spans
// of the same type. Spans of different types may overlap, and spans that only
// touch stay separate.
func NormalizeSpans(spans []transcript.Span) []transcript.Span {
	byType := make(map[string][]transcript.WordRange)
	for _, span := range spans {
		byType[span.Type] = append(byType[span.Type], transcript.WordRange{StartWord: span.StartWord, EndWord: span.EndWord})
	}

	normalized := make([]transcript.Span, 0, len(spans))
	for _, spanType := range transcript.SpanTypes {
		for _, merged := range mergeWordRanges(byType[spanType.ID]) {
			normalized = append(normalized, transcript.Span{Type: spanType.ID, StartWord: merged.StartWord, EndWord: merged.EndWord})
		}
	}
	// Stable, so spans starting on the same word keep the registry's type order.
	sort.SliceStable(normalized, func(a, b int) bool {
		return normalized[a].StartWord < normalized[b].StartWord
	})
	return normalized
}

// paragraphEnds returns the last word index of every stored paragraph.
func paragraphEnds(stored *transcript.Transcript) (map[int]bool, error) {
	var paragraphs [][]int64
	if len(stored.ParagraphsJSON) > 0 {
		if err := json.Unmarshal(stored.ParagraphsJSON, &paragraphs); err != nil {
			return nil, fmt.Errorf("failed to read the paragraphs of transcript %s: %w", stored.ID, err)
		}
	}
	ends := make(map[int]bool, len(paragraphs))
	for _, paragraph := range paragraphs {
		if len(paragraph) >= 2 {
			ends[int(paragraph[1])] = true
		}
	}
	return ends, nil
}

// correctedText builds the corrected text of startWord..endWord: overrides
// applied, excluded words dropped. In TranscriptTextPrompt a paragraph ends
// where a stored paragraph ends, a paragraph the range only partly covers gives
// the part it covers, and a paragraph left with no words is omitted.
func correctedText(words *transcriptWords, edits *appliedEdits, ends map[int]bool, format string, startWord, endWord int) string {
	var paragraphs []string
	var current []string

	for index := startWord; index <= endWord; index++ {
		if word, ok := words.at(index); ok && !edits.isExcluded(index) {
			current = append(current, edits.text(index, word.Text))
		}
		if format == TranscriptTextPrompt && ends[index] && len(current) > 0 {
			paragraphs = append(paragraphs, strings.Join(current, " "))
			current = nil
		}
	}
	if len(current) > 0 {
		paragraphs = append(paragraphs, strings.Join(current, " "))
	}

	if format == TranscriptTextPrompt {
		return strings.Join(paragraphs, "\n\n")
	}
	return strings.Join(paragraphs, " ")
}

func (s *TranscriptService) requireTranscript(tenantCtx *tenant.Context, transcriptID string) (*transcript.Transcript, error) {
	stored, err := tenantCtx.TranscriptRepo().FindByID(tenantCtx.TenantID, transcriptID)
	if err != nil {
		return nil, err
	}
	if stored == nil {
		return nil, transcriptNotFound("transcript")
	}
	return stored, nil
}

// TranscriptIDForResource returns the id of a bunny-video resource's transcript.
func (s *TranscriptService) TranscriptIDForResource(tenantCtx *tenant.Context, resourceID string) (string, error) {
	stored, err := tenantCtx.TranscriptRepo().FindByResourceID(tenantCtx.TenantID, resourceID)
	if err != nil {
		return "", err
	}
	if stored == nil {
		return "", transcriptNotFound("transcript")
	}
	return stored.ID, nil
}

// GetEdits returns a transcript's corrections. A transcript nobody has
// corrected has empty edits at version 0.
func (s *TranscriptService) GetEdits(tenantCtx *tenant.Context, transcriptID string) (*transcript.Edits, error) {
	edits, err := tenantCtx.TranscriptEditsRepo().Find(tenantCtx.TenantID, transcriptID)
	if err != nil {
		return nil, err
	}
	if edits == nil {
		return &transcript.Edits{TranscriptID: transcriptID, Data: transcript.NewEditsData(), Version: 0}, nil
	}
	return edits, nil
}

// validateEdits checks the corrections against the transcript and returns them
// ready to store, with overlapping exclusions merged.
func validateEdits(stored *transcript.Transcript, data transcript.EditsData) (transcript.EditsData, error) {
	clean := transcript.NewEditsData()

	for key, text := range data.WordOverrides {
		index, err := strconv.Atoi(key)
		if err != nil || index < 0 || index >= stored.WordCount {
			return clean, transcriptBadRequest("The corrected word %q is outside the transcript.", key)
		}
		if strings.TrimSpace(text) == "" {
			return clean, transcriptBadRequest("A corrected word can't be empty. Exclude the word instead.")
		}
		clean.WordOverrides[strconv.Itoa(index)] = strings.TrimSpace(text)
	}

	for _, excluded := range data.Excluded {
		if excluded.StartWord > excluded.EndWord {
			return clean, transcriptBadRequest("An excluded stretch must start before it ends.")
		}
		if excluded.StartWord < 0 || excluded.EndWord >= stored.WordCount {
			return clean, transcriptBadRequest("An excluded stretch is outside the transcript.")
		}
	}
	clean.Excluded = mergeWordRanges(data.Excluded)
	return clean, nil
}

// SaveEdits stores a transcript's corrections when version is still the stored
// one, and returns the new version. When it is stale nothing is written, and
// the current edits come back as the conflict.
func (s *TranscriptService) SaveEdits(tenantCtx *tenant.Context, transcriptID string, data transcript.EditsData, version int) (int, *transcript.Edits, error) {
	stored, err := s.requireTranscript(tenantCtx, transcriptID)
	if err != nil {
		return 0, nil, err
	}
	clean, err := validateEdits(stored, data)
	if err != nil {
		return 0, nil, err
	}

	repo := tenantCtx.TranscriptEditsRepo()
	var saved bool
	if version == 0 {
		saved, err = repo.Insert(tenantCtx.TenantID, transcriptID, clean)
	} else {
		saved, err = repo.Update(tenantCtx.TenantID, transcriptID, clean, version)
	}
	if err != nil {
		return 0, nil, err
	}
	if saved {
		return version + 1, nil, nil
	}

	current, err := s.GetEdits(tenantCtx, transcriptID)
	if err != nil {
		return 0, nil, err
	}
	return 0, current, nil
}

// CorrectedText returns the corrected text of a transcript in the given format
// (TranscriptTextPlain or TranscriptTextPrompt): the whole transcript when
// startWord and endWord are both negative, otherwise that range of words.
func (s *TranscriptService) CorrectedText(tenantCtx *tenant.Context, transcriptID, format string, startWord, endWord int) (string, error) {
	if format != TranscriptTextPlain && format != TranscriptTextPrompt {
		return "", transcriptBadRequest("The format must be %q or %q.", TranscriptTextPlain, TranscriptTextPrompt)
	}
	stored, err := s.requireTranscript(tenantCtx, transcriptID)
	if err != nil {
		return "", err
	}
	if stored.WordCount == 0 {
		return "", nil
	}

	if startWord < 0 && endWord < 0 {
		startWord, endWord = 0, stored.WordCount-1
	} else if startWord < 0 || endWord >= stored.WordCount || startWord > endWord {
		return "", transcriptBadRequest("startWord and endWord must be given together, in order and inside the transcript.")
	}

	edits, err := s.GetEdits(tenantCtx, transcriptID)
	if err != nil {
		return "", err
	}
	ends, err := paragraphEnds(stored)
	if err != nil {
		return "", err
	}
	words := newTranscriptWords(tenantCtx, stored)
	if err := words.ensure(startWord, endWord); err != nil {
		return "", err
	}
	return correctedText(words, newAppliedEdits(edits.Data), ends, format, startWord, endWord), nil
}

// checkSpanTypes refuses a list holding a span type that is not registered.
func checkSpanTypes(spanTypes []string) error {
	for _, spanType := range spanTypes {
		if !transcript.IsSpanType(spanType) {
			return transcriptBadRequest("The selection type %q is not known.", spanType)
		}
	}
	return nil
}

func spanTypeLabel(id string) string {
	if spanType, ok := transcript.FindSpanType(id); ok {
		return strings.ToLower(spanType.Label)
	}
	return id
}

// validateMoment checks a moment's bounds and selections against the transcript
// and against the transcript's other moments, which it must not overlap.
func validateMoment(stored *transcript.Transcript, moment *transcript.Moment, others []transcript.Moment) error {
	if moment.StartWord > moment.EndWord {
		return transcriptBadRequest("A moment must start before it stops.")
	}
	if moment.StartWord < 0 || moment.EndWord >= stored.WordCount {
		return transcriptBadRequest("The moment's start and stop must be inside the transcript.")
	}
	for _, other := range others {
		if other.ID == moment.ID {
			continue
		}
		if moment.StartWord <= other.EndWord && other.StartWord <= moment.EndWord {
			return transcriptBadRequest("The moment would overlap %q. Two moments can't share words.", other.Label)
		}
	}
	for _, span := range moment.Spans {
		if !transcript.IsSpanType(span.Type) {
			return transcriptBadRequest("The selection type %q is not known.", span.Type)
		}
		if span.StartWord > span.EndWord {
			return transcriptBadRequest("A selection must start before it ends.")
		}
		if span.StartWord < moment.StartWord || span.EndWord > moment.EndWord {
			return transcriptBadRequest("A %s selection lies outside the moment's start and stop.", spanTypeLabel(span.Type))
		}
	}
	return nil
}

// resolveMoment builds the resolved form of a moment. Spans of a type outside
// allowedSpanTypes are left out (an empty list allows every type), and the
// required types the moment then lacks are listed.
func resolveMoment(words *transcriptWords, edits *appliedEdits, ends map[int]bool, moment *transcript.Moment, allowedSpanTypes, requiredSpanTypes []string) (*ResolvedMoment, error) {
	if err := words.ensure(moment.StartWord, moment.EndWord); err != nil {
		return nil, err
	}

	resolved := &ResolvedMoment{
		ID:               moment.ID,
		Label:            moment.Label,
		StartMs:          moment.StartMs,
		EndMs:            moment.EndMs,
		StartWord:        moment.StartWord,
		EndWord:          moment.EndWord,
		Position:         moment.Position,
		Version:          moment.Version,
		MissingSpanTypes: []string{},
		Spans:            []ResolvedSpan{},
		Text:             correctedText(words, edits, ends, TranscriptTextPrompt, moment.StartWord, moment.EndWord),
	}

	allowed := make(map[string]bool, len(allowedSpanTypes))
	for _, spanType := range allowedSpanTypes {
		allowed[spanType] = true
	}
	present := make(map[string]bool)

	for _, span := range NormalizeSpans(moment.Spans) {
		if len(allowed) > 0 && !allowed[span.Type] {
			continue
		}
		first, firstOK := words.at(span.StartWord)
		last, lastOK := words.at(span.EndWord)
		if !firstOK || !lastOK {
			return nil, fmt.Errorf("moment %s has a selection outside the stored words", moment.ID)
		}
		present[span.Type] = true
		resolved.Spans = append(resolved.Spans, ResolvedSpan{
			Type:      span.Type,
			StartWord: span.StartWord,
			EndWord:   span.EndWord,
			StartMs:   first.StartMs,
			EndMs:     last.EndMs,
			Text:      correctedText(words, edits, ends, TranscriptTextPlain, span.StartWord, span.EndWord),
		})
	}

	for _, spanType := range requiredSpanTypes {
		if !present[spanType] {
			resolved.MissingSpanTypes = append(resolved.MissingSpanTypes, spanType)
		}
	}
	return resolved, nil
}

// momentResolver holds what resolving the moments of one transcript shares.
type momentResolver struct {
	words *transcriptWords
	edits *appliedEdits
	ends  map[int]bool
}

func (s *TranscriptService) newMomentResolver(tenantCtx *tenant.Context, stored *transcript.Transcript) (*momentResolver, error) {
	edits, err := s.GetEdits(tenantCtx, stored.ID)
	if err != nil {
		return nil, err
	}
	ends, err := paragraphEnds(stored)
	if err != nil {
		return nil, err
	}
	return &momentResolver{
		words: newTranscriptWords(tenantCtx, stored),
		edits: newAppliedEdits(edits.Data),
		ends:  ends,
	}, nil
}

// ListResolved returns every moment of a transcript in position order,
// resolved. Each moment's MissingSpanTypes is set from requiredSpanTypes.
func (s *TranscriptService) ListResolved(tenantCtx *tenant.Context, transcriptID string, allowedSpanTypes, requiredSpanTypes []string) ([]ResolvedMoment, error) {
	if err := checkSpanTypes(allowedSpanTypes); err != nil {
		return nil, err
	}
	if err := checkSpanTypes(requiredSpanTypes); err != nil {
		return nil, err
	}
	stored, err := s.requireTranscript(tenantCtx, transcriptID)
	if err != nil {
		return nil, err
	}
	moments, err := tenantCtx.TranscriptMomentRepo().ListByTranscriptID(tenantCtx.TenantID, transcriptID)
	if err != nil {
		return nil, err
	}
	resolver, err := s.newMomentResolver(tenantCtx, stored)
	if err != nil {
		return nil, err
	}

	resolved := make([]ResolvedMoment, 0, len(moments))
	for i := range moments {
		one, err := resolveMoment(resolver.words, resolver.edits, resolver.ends, &moments[i], allowedSpanTypes, requiredSpanTypes)
		if err != nil {
			return nil, err
		}
		resolved = append(resolved, *one)
	}
	return resolved, nil
}

func (s *TranscriptService) resolveStored(tenantCtx *tenant.Context, stored *transcript.Transcript, moment *transcript.Moment, allowedSpanTypes, requiredSpanTypes []string) (*ResolvedMoment, error) {
	resolver, err := s.newMomentResolver(tenantCtx, stored)
	if err != nil {
		return nil, err
	}
	return resolveMoment(resolver.words, resolver.edits, resolver.ends, moment, allowedSpanTypes, requiredSpanTypes)
}

// ResolveMoment returns one moment, resolved for generation. A moment that
// lacks a required span type is an error.
func (s *TranscriptService) ResolveMoment(tenantCtx *tenant.Context, momentID string, allowedSpanTypes, requiredSpanTypes []string) (*ResolvedMoment, error) {
	if err := checkSpanTypes(allowedSpanTypes); err != nil {
		return nil, err
	}
	if err := checkSpanTypes(requiredSpanTypes); err != nil {
		return nil, err
	}
	moment, err := tenantCtx.TranscriptMomentRepo().FindByID(tenantCtx.TenantID, momentID)
	if err != nil {
		return nil, err
	}
	if moment == nil {
		return nil, transcriptNotFound("moment")
	}
	stored, err := s.requireTranscript(tenantCtx, moment.TranscriptID)
	if err != nil {
		return nil, err
	}
	resolved, err := s.resolveStored(tenantCtx, stored, moment, allowedSpanTypes, requiredSpanTypes)
	if err != nil {
		return nil, err
	}
	if len(resolved.MissingSpanTypes) > 0 {
		labels := make([]string, len(resolved.MissingSpanTypes))
		for i, spanType := range resolved.MissingSpanTypes {
			labels[i] = spanTypeLabel(spanType)
		}
		return nil, transcriptBadRequest("The moment %q has no %s selection.", resolved.Label, strings.Join(labels, " or "))
	}
	return resolved, nil
}

// applyMomentInput sets a moment's bounds, selections and times from the input,
// after checking them.
func (s *TranscriptService) applyMomentInput(tenantCtx *tenant.Context, stored *transcript.Transcript, moment *transcript.Moment, input MomentInput) error {
	moment.StartWord = input.StartWord
	moment.EndWord = input.EndWord
	moment.Spans = append([]transcript.Span{}, input.Spans...)

	others, err := tenantCtx.TranscriptMomentRepo().ListByTranscriptID(tenantCtx.TenantID, stored.ID)
	if err != nil {
		return err
	}
	if err := validateMoment(stored, moment, others); err != nil {
		return err
	}
	moment.Spans = NormalizeSpans(moment.Spans)

	words := newTranscriptWords(tenantCtx, stored)
	if err := words.ensure(moment.StartWord, moment.StartWord); err != nil {
		return err
	}
	if err := words.ensure(moment.EndWord, moment.EndWord); err != nil {
		return err
	}
	first, firstOK := words.at(moment.StartWord)
	last, lastOK := words.at(moment.EndWord)
	if !firstOK || !lastOK {
		return fmt.Errorf("transcript %s has no stored word at the moment's start or stop", stored.ID)
	}
	moment.StartMs = first.StartMs
	moment.EndMs = last.EndMs
	return nil
}

// CreateMoment adds a moment at the end of a transcript's order and returns it
// resolved. An empty label is named "Moment <position>".
func (s *TranscriptService) CreateMoment(tenantCtx *tenant.Context, transcriptID string, input MomentInput) (*ResolvedMoment, error) {
	stored, err := s.requireTranscript(tenantCtx, transcriptID)
	if err != nil {
		return nil, err
	}

	moment := &transcript.Moment{
		TranscriptID: stored.ID,
		ResourceID:   stored.ResourceID,
		Label:        strings.TrimSpace(input.Label),
	}
	if err := s.applyMomentInput(tenantCtx, stored, moment, input); err != nil {
		return nil, err
	}
	if err := tenantCtx.TranscriptMomentRepo().Create(tenantCtx.TenantID, moment); err != nil {
		return nil, err
	}
	return s.resolveStored(tenantCtx, stored, moment, nil, nil)
}

// UpdateMoment rewrites a moment's label, bounds and selections when version
// is still the stored one, and returns it resolved. An empty label keeps the
// current one. When version is stale nothing is written, and the current
// moment comes back as the conflict (the second value). The version is checked
// before the input: a stale input that no longer fits the transcript's moments
// is a conflict, not a refused request, so the caller can build it again.
func (s *TranscriptService) UpdateMoment(tenantCtx *tenant.Context, momentID string, input MomentInput, version int) (*ResolvedMoment, *ResolvedMoment, error) {
	if version < 1 {
		return nil, nil, transcriptBadRequest("version must be one or more")
	}
	moment, err := tenantCtx.TranscriptMomentRepo().FindByID(tenantCtx.TenantID, momentID)
	if err != nil {
		return nil, nil, err
	}
	if moment == nil {
		return nil, nil, transcriptNotFound("moment")
	}
	stored, err := s.requireTranscript(tenantCtx, moment.TranscriptID)
	if err != nil {
		return nil, nil, err
	}
	if moment.Version != version {
		current, err := s.resolveStored(tenantCtx, stored, moment, nil, nil)
		return nil, current, err
	}

	if label := strings.TrimSpace(input.Label); label != "" {
		moment.Label = label
	}
	if err := s.applyMomentInput(tenantCtx, stored, moment, input); err != nil {
		return nil, nil, err
	}
	saved, err := tenantCtx.TranscriptMomentRepo().Update(tenantCtx.TenantID, moment, version)
	if err != nil {
		return nil, nil, err
	}
	if !saved {
		// Another update landed between the check and the write.
		current, err := tenantCtx.TranscriptMomentRepo().FindByID(tenantCtx.TenantID, momentID)
		if err != nil {
			return nil, nil, err
		}
		if current == nil {
			return nil, nil, transcriptNotFound("moment")
		}
		resolved, err := s.resolveStored(tenantCtx, stored, current, nil, nil)
		return nil, resolved, err
	}
	resolved, err := s.resolveStored(tenantCtx, stored, moment, nil, nil)
	return resolved, nil, err
}

// DeleteMoment removes a moment with its selections.
func (s *TranscriptService) DeleteMoment(tenantCtx *tenant.Context, momentID string) error {
	moment, err := tenantCtx.TranscriptMomentRepo().FindByID(tenantCtx.TenantID, momentID)
	if err != nil {
		return err
	}
	if moment == nil {
		return transcriptNotFound("moment")
	}
	return tenantCtx.TranscriptMomentRepo().Delete(tenantCtx.TenantID, momentID)
}

// ReorderMoments rewrites the positions of a transcript's moments to 1..n in
// the order given. ids must list every moment of the transcript exactly once.
func (s *TranscriptService) ReorderMoments(tenantCtx *tenant.Context, transcriptID string, ids []string) error {
	if _, err := s.requireTranscript(tenantCtx, transcriptID); err != nil {
		return err
	}
	moments, err := tenantCtx.TranscriptMomentRepo().ListByTranscriptID(tenantCtx.TenantID, transcriptID)
	if err != nil {
		return err
	}

	known := make(map[string]bool, len(moments))
	for _, moment := range moments {
		known[moment.ID] = true
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !known[id] || seen[id] {
			return transcriptBadRequest("The order must list every moment of the transcript exactly once.")
		}
		seen[id] = true
	}
	if len(ids) != len(moments) {
		return transcriptBadRequest("The order must list every moment of the transcript exactly once.")
	}

	return tenantCtx.TranscriptMomentRepo().Reorder(tenantCtx.TenantID, transcriptID, ids)
}
