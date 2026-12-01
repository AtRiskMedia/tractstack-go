// Package transcript defines the stored AssemblyAI transcript of one bunny-video resource.
package transcript

import (
	"encoding/json"
	"time"
)

// ChunkSize is the number of words stored per transcript_word_chunks row.
const ChunkSize = 2000

// Transcript is one row of transcripts. Times are in milliseconds.
//
// SentencesJSON and ParagraphsJSON hold [[firstWord,lastWord,startMs,endMs], ...], where
// the word numbers are global word indices (inclusive).
type Transcript struct {
	ID              string
	ResourceID      string
	BunnyGUID       string
	AAITranscriptID string
	LanguageCode    string
	SpeechModel     string
	AudioDurationMs int64
	WordCount       int
	ChunkSize       int
	SentencesJSON   json.RawMessage
	ParagraphsJSON  json.RawMessage
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// ChunkCount is the number of word chunks the transcript has.
func (t *Transcript) ChunkCount() int {
	if t.ChunkSize <= 0 || t.WordCount <= 0 {
		return 0
	}
	return (t.WordCount + t.ChunkSize - 1) / t.ChunkSize
}

// WordChunk is one row of transcript_word_chunks. WordsJSON holds
// [[text,startMs,endMs,confidence], ...]; a word's global index is FirstWord + its offset.
type WordChunk struct {
	ChunkIndex int
	FirstWord  int
	WordsJSON  json.RawMessage
}
