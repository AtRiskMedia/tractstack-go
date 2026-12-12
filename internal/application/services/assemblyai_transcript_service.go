// Package services provides application-level services that orchestrate
// business logic and coordinate between repositories and domain entities.
package services

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/transcript"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// aaiTranscriptAPIBase is the AssemblyAI transcript endpoint. Tests point it at a local server.
var aaiTranscriptAPIBase = "https://api.assemblyai.com/v2/transcript"

const (
	// AAIWebhookTokenHeader is the header AssemblyAI sends the tenant's webhook secret in.
	AAIWebhookTokenHeader = "X-TractStack-Webhook-Token"

	// AssemblyAI transcript statuses.
	AAIStatusQueued     = "queued"
	AAIStatusProcessing = "processing"
	AAIStatusCompleted  = "completed"
	AAIStatusError      = "error"
)

// aaiSpeechModels is the model priority list sent with every submit.
var aaiSpeechModels = []string{"assemblyai-stt-3-7", "universal-2"}

// ErrTranscriptMisaligned means AssemblyAI's sentences or paragraphs do not cover its
// words exactly once, so word indices could not be trusted. Nothing is stored.
var ErrTranscriptMisaligned = errors.New("transcript sentences or paragraphs do not line up with its words")

// ErrTranscriptEmpty means AssemblyAI found no words in the media.
var ErrTranscriptEmpty = errors.New("transcript has no words")

// AAIWord is one word of an AssemblyAI transcript. Times are in milliseconds.
type AAIWord struct {
	Text       string  `json:"text"`
	Start      int64   `json:"start"`
	End        int64   `json:"end"`
	Confidence float64 `json:"confidence"`
}

// AAITranscript is the part of AssemblyAI's transcript object the pipeline reads.
// AudioDuration is in seconds; word times are in milliseconds.
type AAITranscript struct {
	ID              string    `json:"id"`
	Status          string    `json:"status"`
	Error           string    `json:"error"`
	LanguageCode    string    `json:"language_code"`
	SpeechModelUsed string    `json:"speech_model_used"`
	AudioDuration   float64   `json:"audio_duration"`
	Words           []AAIWord `json:"words"`
}

// AAISegment is one sentence or paragraph. Only the number of its words is used:
// segments are mapped to word indices by walking the words in order.
type AAISegment struct {
	Start int64      `json:"start"`
	End   int64      `json:"end"`
	Words []struct{} `json:"words"`
}

type aaiSegmentsResponse struct {
	Sentences  []AAISegment `json:"sentences"`
	Paragraphs []AAISegment `json:"paragraphs"`
}

type aaiSubmitRequest struct {
	AudioURL               string   `json:"audio_url"`
	SpeechModels           []string `json:"speech_models"`
	WebhookURL             string   `json:"webhook_url,omitempty"`
	WebhookAuthHeaderName  string   `json:"webhook_auth_header_name,omitempty"`
	WebhookAuthHeaderValue string   `json:"webhook_auth_header_value,omitempty"`
}

// NormalizedTranscript is a transcript ready to store: the row and its word chunks.
type NormalizedTranscript struct {
	Transcript *transcript.Transcript
	Chunks     []transcript.WordChunk
}

// AssemblyAITranscriptService talks to AssemblyAI's speech-to-text API. It is separate
// from AAIService, which calls the LLM gateway.
type AssemblyAITranscriptService struct {
	logger *logging.ChanneledLogger
}

// NewAssemblyAITranscriptService creates a new AssemblyAI transcript service instance.
func NewAssemblyAITranscriptService(logger *logging.ChanneledLogger) *AssemblyAITranscriptService {
	return &AssemblyAITranscriptService{
		logger: logger,
	}
}

// AAIWebhookURL is the URL AssemblyAI calls for a tenant when a transcript finishes.
func AAIWebhookURL(webhookBase, tenantID string) string {
	return fmt.Sprintf("%s/api/v1/hooks/aai?tenantId=%s", webhookBase, url.QueryEscape(tenantID))
}

// doRequest performs one AssemblyAI API call and returns the response body.
// The key is sent as the raw Authorization header.
func (s *AssemblyAITranscriptService) doRequest(tenantCtx *tenant.Context, method, requestURL string, body any) ([]byte, error) {
	if !tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleAAI) {
		return nil, fmt.Errorf("assembly AI API key not configured")
	}
	apiKey := tenantCtx.Config.AAIAPIKey

	var reader io.Reader
	if body != nil {
		jsonBody, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("failed to encode assembly AI request: %w", err)
		}
		reader = bytes.NewBuffer(jsonBody)
	}

	req, err := http.NewRequest(method, requestURL, reader)
	if err != nil {
		return nil, fmt.Errorf("failed to create assembly AI request: %w", err)
	}
	req.Header.Set("Authorization", apiKey)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	client := &http.Client{Timeout: config.AAITranscriptRequestTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("assembly AI request failed: %w", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			s.logger.System().Warn("Failed to close AssemblyAI response body", "error", closeErr)
		}
	}()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read assembly AI response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		vendorErr := &VendorError{Vendor: VendorAssemblyAI, Status: resp.StatusCode}
		// AssemblyAI explains a rejection as {"error": "..."}.
		var errorBody struct {
			Error string `json:"error"`
		}
		if jsonErr := json.Unmarshal(respBody, &errorBody); jsonErr == nil && errorBody.Error != "" {
			vendorErr.Detail = truncateVendorDetail(errorBody.Error)
		} else {
			vendorErr.Detail = truncateVendorDetail(string(respBody))
		}
		vendorErr.Message = fmt.Sprintf("assembly AI api error: %s %s", resp.Status, vendorErr.Detail)
		return nil, vendorErr
	}

	return respBody, nil
}

// Submit sends a media URL to AssemblyAI and returns the new transcript's id.
// The webhook fields are sent only when both the webhook URL and the secret are set;
// otherwise polling finishes the job. A 200 here does not prove the file was fetched:
// the later status does.
//
// AssemblyAI refuses a submit whose webhook URL it cannot call ("webhook_url is invalid
// or points to a disallowed address": localhost and other private addresses, as on a
// development machine). The webhook only makes a job finish sooner, so a refused submit
// that carried one is sent once more without it, and polling finishes the job.
func (s *AssemblyAITranscriptService) Submit(tenantCtx *tenant.Context, mediaURL, webhookURL, webhookSecret string) (string, error) {
	if mediaURL == "" {
		return "", fmt.Errorf("media URL is required")
	}

	payload := aaiSubmitRequest{
		AudioURL:     mediaURL,
		SpeechModels: aaiSpeechModels,
	}
	withWebhook := webhookURL != "" && webhookSecret != ""
	if withWebhook {
		payload.WebhookURL = webhookURL
		payload.WebhookAuthHeaderName = AAIWebhookTokenHeader
		payload.WebhookAuthHeaderValue = webhookSecret
	}

	body, err := s.doRequest(tenantCtx, http.MethodPost, aaiTranscriptAPIBase, payload)
	if err != nil && withWebhook && IsPermanentVendorError(err) && !IsVendorKeyRejected(err) {
		s.logger.System().Warn("AssemblyAI refused the submit with a webhook; sending it again without one", "tenantId", tenantCtx.TenantID, "error", err)
		payload.WebhookURL = ""
		payload.WebhookAuthHeaderName = ""
		payload.WebhookAuthHeaderValue = ""
		body, err = s.doRequest(tenantCtx, http.MethodPost, aaiTranscriptAPIBase, payload)
	}
	if err != nil {
		return "", err
	}

	var submitted AAITranscript
	if err := json.Unmarshal(body, &submitted); err != nil {
		return "", fmt.Errorf("failed to decode assembly AI submit response: %w", err)
	}
	if submitted.ID == "" {
		return "", fmt.Errorf("assembly AI returned no transcript id")
	}

	s.logger.System().Info("Submitted video to AssemblyAI", "tenantId", tenantCtx.TenantID, "aaiTranscriptId", submitted.ID, "webhook", payload.WebhookURL != "")
	return submitted.ID, nil
}

// AAITranscriptListItem is one entry of AssemblyAI's transcript list. AudioURL is the
// file the transcript was made from: for a video sent from Bunny it names the video's
// guid; for a file uploaded to AssemblyAI directly it names nothing we know.
type AAITranscriptListItem struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Created  string `json:"created"`
	AudioURL string `json:"audio_url"`
}

// aaiListPageSize is the most AssemblyAI returns per list page; aaiListMaxPages bounds a
// listing, so an account with a very long history cannot hold a request for ever.
const (
	aaiListPageSize = 200
	aaiListMaxPages = 50
)

// ListCompleted returns every completed transcript the account holds, newest first. It
// pages towards older transcripts with before_id until a page comes back short.
func (s *AssemblyAITranscriptService) ListCompleted(tenantCtx *tenant.Context) ([]AAITranscriptListItem, error) {
	var all []AAITranscriptListItem
	beforeID := ""
	for page := 0; page < aaiListMaxPages; page++ {
		params := url.Values{}
		params.Set("limit", fmt.Sprintf("%d", aaiListPageSize))
		params.Set("status", AAIStatusCompleted)
		if beforeID != "" {
			params.Set("before_id", beforeID)
		}
		body, err := s.doRequest(tenantCtx, http.MethodGet, aaiTranscriptAPIBase+"?"+params.Encode(), nil)
		if err != nil {
			return nil, err
		}
		var result struct {
			Transcripts []AAITranscriptListItem `json:"transcripts"`
		}
		if err := json.Unmarshal(body, &result); err != nil {
			return nil, fmt.Errorf("failed to decode assembly AI transcript list: %w", err)
		}
		all = append(all, result.Transcripts...)
		if len(result.Transcripts) < aaiListPageSize {
			break
		}
		beforeID = result.Transcripts[len(result.Transcripts)-1].ID
	}
	return all, nil
}

// Get fetches a transcript: its status and, once completed, its words.
func (s *AssemblyAITranscriptService) Get(tenantCtx *tenant.Context, aaiTranscriptID string) (*AAITranscript, error) {
	if aaiTranscriptID == "" {
		return nil, fmt.Errorf("assembly AI transcript id is required")
	}

	requestURL := fmt.Sprintf("%s/%s", aaiTranscriptAPIBase, url.PathEscape(aaiTranscriptID))
	body, err := s.doRequest(tenantCtx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, err
	}

	var result AAITranscript
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("failed to decode assembly AI transcript: %w", err)
	}
	return &result, nil
}

func (s *AssemblyAITranscriptService) getSegments(tenantCtx *tenant.Context, aaiTranscriptID, kind string) (*aaiSegmentsResponse, error) {
	if aaiTranscriptID == "" {
		return nil, fmt.Errorf("assembly AI transcript id is required")
	}

	requestURL := fmt.Sprintf("%s/%s/%s", aaiTranscriptAPIBase, url.PathEscape(aaiTranscriptID), kind)
	body, err := s.doRequest(tenantCtx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, err
	}

	var result aaiSegmentsResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("failed to decode assembly AI %s: %w", kind, err)
	}
	return &result, nil
}

// GetSentences fetches a completed transcript's sentences.
func (s *AssemblyAITranscriptService) GetSentences(tenantCtx *tenant.Context, aaiTranscriptID string) ([]AAISegment, error) {
	result, err := s.getSegments(tenantCtx, aaiTranscriptID, "sentences")
	if err != nil {
		return nil, err
	}
	return result.Sentences, nil
}

// GetParagraphs fetches a completed transcript's paragraphs.
func (s *AssemblyAITranscriptService) GetParagraphs(tenantCtx *tenant.Context, aaiTranscriptID string) ([]AAISegment, error) {
	result, err := s.getSegments(tenantCtx, aaiTranscriptID, "paragraphs")
	if err != nil {
		return nil, err
	}
	return result.Paragraphs, nil
}

// Normalize turns AssemblyAI's transcript, sentences and paragraphs into the stored form.
//
// A word's global index is its position in words[]. Words are cut into chunks of
// transcript.ChunkSize. Sentences and paragraphs become [firstWord,lastWord,startMs,endMs]
// by walking words[] in order, using each segment's word count; timestamps are never
// matched, because duplicate or zero-length times make that ambiguous. If either set of
// segments does not cover every word exactly once, it fails and nothing is built.
func (s *AssemblyAITranscriptService) Normalize(source *AAITranscript, sentences, paragraphs []AAISegment) (*NormalizedTranscript, error) {
	if source == nil {
		return nil, fmt.Errorf("transcript is required")
	}
	wordCount := len(source.Words)
	if wordCount == 0 {
		return nil, ErrTranscriptEmpty
	}

	sentenceRanges, err := segmentWordRanges(sentences, wordCount)
	if err != nil {
		return nil, fmt.Errorf("sentences: %w", err)
	}
	paragraphRanges, err := segmentWordRanges(paragraphs, wordCount)
	if err != nil {
		return nil, fmt.Errorf("paragraphs: %w", err)
	}

	sentencesJSON, err := json.Marshal(sentenceRanges)
	if err != nil {
		return nil, fmt.Errorf("failed to encode sentences: %w", err)
	}
	paragraphsJSON, err := json.Marshal(paragraphRanges)
	if err != nil {
		return nil, fmt.Errorf("failed to encode paragraphs: %w", err)
	}

	chunks := make([]transcript.WordChunk, 0, (wordCount+transcript.ChunkSize-1)/transcript.ChunkSize)
	for firstWord := 0; firstWord < wordCount; firstWord += transcript.ChunkSize {
		lastWord := firstWord + transcript.ChunkSize
		if lastWord > wordCount {
			lastWord = wordCount
		}
		words := make([][4]any, 0, lastWord-firstWord)
		for _, word := range source.Words[firstWord:lastWord] {
			words = append(words, [4]any{word.Text, word.Start, word.End, word.Confidence})
		}
		wordsJSON, err := json.Marshal(words)
		if err != nil {
			return nil, fmt.Errorf("failed to encode words: %w", err)
		}
		chunks = append(chunks, transcript.WordChunk{
			ChunkIndex: len(chunks),
			FirstWord:  firstWord,
			WordsJSON:  wordsJSON,
		})
	}

	return &NormalizedTranscript{
		Transcript: &transcript.Transcript{
			AAITranscriptID: source.ID,
			LanguageCode:    source.LanguageCode,
			SpeechModel:     source.SpeechModelUsed,
			// audio_duration is in seconds; everything stored is in milliseconds.
			AudioDurationMs: int64(source.AudioDuration * 1000),
			WordCount:       wordCount,
			ChunkSize:       transcript.ChunkSize,
			SentencesJSON:   sentencesJSON,
			ParagraphsJSON:  paragraphsJSON,
		},
		Chunks: chunks,
	}, nil
}

// segmentWordRanges maps segments to [firstWord,lastWord,startMs,endMs] by walking the
// words in order. The segments' word counts must add up to wordCount.
func segmentWordRanges(segments []AAISegment, wordCount int) ([][4]int64, error) {
	ranges := make([][4]int64, 0, len(segments))
	cursor := 0
	for _, segment := range segments {
		length := len(segment.Words)
		if length == 0 {
			continue
		}
		ranges = append(ranges, [4]int64{int64(cursor), int64(cursor + length - 1), segment.Start, segment.End})
		cursor += length
	}
	if cursor != wordCount {
		return nil, fmt.Errorf("%w: segments hold %d words, the transcript has %d", ErrTranscriptMisaligned, cursor, wordCount)
	}
	return ranges, nil
}
