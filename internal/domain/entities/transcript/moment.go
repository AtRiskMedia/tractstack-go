package transcript

import "time"

// WordRange is an inclusive range of global word indices.
type WordRange struct {
	StartWord int `json:"startWord"`
	EndWord   int `json:"endWord"`
}

// EditsData is the corrections laid over a transcript: word overrides keyed by
// global word index (as a string, since it is stored as JSON), and the ranges
// excluded from the corrected text.
type EditsData struct {
	WordOverrides map[string]string `json:"wordOverrides"`
	Excluded      []WordRange       `json:"excluded"`
}

// NewEditsData returns the edits of a transcript nobody has corrected yet.
func NewEditsData() EditsData {
	return EditsData{WordOverrides: map[string]string{}, Excluded: []WordRange{}}
}

// Edits is the one row of transcript_edits a transcript has. Version counts
// its saves; a transcript without a row is at version 0.
type Edits struct {
	TranscriptID string
	Data         EditsData
	Version      int
	UpdatedAt    time.Time
}

// Span is one typed selection inside a moment: a headline, an anecdote or a
// quote (see SpanTypes). Its words lie inside the moment's start and stop.
type Span struct {
	Type      string `json:"type"`
	StartWord int    `json:"startWord"`
	EndWord   int    `json:"endWord"`
}

// Moment is one row of transcript_moments: a stretch of a transcript from a
// start word to a stop word (inclusive, global word indices) with the
// selections made inside it. StartMs and EndMs are derived from those two
// words. The moments of one transcript never overlap.
type Moment struct {
	ID           string
	TranscriptID string
	ResourceID   string
	Label        string
	StartWord    int
	EndWord      int
	StartMs      int64
	EndMs        int64
	Spans        []Span
	// Position is the only ordering of a transcript's moments.
	Position int
	// Version counts the moment's updates, starting at 1. A reorder does not
	// change it.
	Version   int
	CreatedAt time.Time
	UpdatedAt time.Time
}
