package services

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/transcript"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/videopipeline"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

func signBunnyTestBody(key string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func TestVerifyBunnyWebhookSignature(t *testing.T) {
	const key = "read-only-key"
	body := []byte(`{"VideoLibraryId":133,"VideoGuid":"abc","Status":3,"EventId":"e1"}`)
	good := signBunnyTestBody(key, body)

	if !verifyBunnyWebhookSignature(key, body, "v1", "hmac-sha256", good) {
		t.Fatal("a correct lowercase-hex HMAC-SHA256 of the raw body must be accepted")
	}

	rejected := []struct {
		name                          string
		key, version, algo, signature string
		body                          []byte
	}{
		{"wrong signature", key, "v1", "hmac-sha256", strings.Repeat("0", 64), body},
		{"signature of another body", key, "v1", "hmac-sha256", signBunnyTestBody(key, []byte(`{}`)), body},
		{"signed with another key", key, "v1", "hmac-sha256", signBunnyTestBody("other-key", body), body},
		{"uppercase hex", key, "v1", "hmac-sha256", strings.ToUpper(good), body},
		{"wrong version", key, "v2", "hmac-sha256", good, body},
		{"missing version", key, "", "hmac-sha256", good, body},
		{"wrong algorithm", key, "v1", "hmac-sha512", good, body},
		{"empty signature", key, "v1", "hmac-sha256", "", body},
		{"empty key", "", "v1", "hmac-sha256", signBunnyTestBody("", body), body},
	}
	for _, tc := range rejected {
		if verifyBunnyWebhookSignature(tc.key, tc.body, tc.version, tc.algo, tc.signature) {
			t.Errorf("%s must be rejected", tc.name)
		}
	}
}

func TestSignTusUploadFormula(t *testing.T) {
	_, tenantCtx := setupBunnyResourceTest(t)
	tenantCtx.Config.BunnyLibraryID = "133"
	tenantCtx.Config.BunnyLibraryAPIKey = "library-key"
	service := &BunnyService{}

	const guid = "11111111-2222-3333-4444-555555555555"
	expire := time.Unix(1900000000, 0)
	signed, err := service.SignTusUpload(tenantCtx, guid, expire)
	if err != nil {
		t.Fatal(err)
	}

	sum := sha256.Sum256([]byte("133" + "library-key" + "1900000000" + guid))
	if signed.Signature != hex.EncodeToString(sum[:]) {
		t.Fatalf("unexpected signature %s", signed.Signature)
	}
	if signed.Expire != 1900000000 || signed.LibraryID != "133" || signed.TusEndpoint != "https://video.bunnycdn.com/tusupload" {
		t.Fatalf("unexpected upload ticket: %+v", signed)
	}
}

func TestMediaURLCandidates(t *testing.T) {
	const guid = "11111111-2222-3333-4444-555555555555"
	const host = "vz-1.b-cdn.net"
	base := "https://" + host + "/" + guid
	wellKnown := []string{
		base + "/play_240p.mp4", base + "/play_360p.mp4", base + "/play_480p.mp4",
		base + "/play_720p.mp4", base + "/play_1080p.mp4", base + "/original",
	}
	equal := func(got, want []string) bool {
		if len(got) != len(want) {
			return false
		}
		for i := range got {
			if got[i] != want[i] {
				return false
			}
		}
		return true
	}

	// A prefix, with or without a trailing slash, on the library's own CDN host:
	// smallest rendition first, the original last, nothing repeated.
	for _, fallbackURL := range []string{base, base + "/"} {
		got := mediaURLCandidates(&BunnyPlayData{FallbackURL: fallbackURL, OriginalURL: base + "/original"}, host, guid)
		if !equal(got, wellKnown) {
			t.Fatalf("prefix %q: unexpected candidates %v", fallbackURL, got)
		}
	}

	// fallbackUrl naming one rendition's file: its folder is the prefix, so the
	// smaller renditions are still tried first and no path is doubled.
	got := mediaURLCandidates(&BunnyPlayData{FallbackURL: base + "/play_720p.mp4"}, host, guid)
	if !equal(got, wellKnown) {
		t.Fatalf("file fallbackUrl: unexpected candidates %v", got)
	}
	for _, candidate := range got {
		if strings.Contains(candidate, ".mp4/") {
			t.Fatalf("a rendition was appended to a file URL: %s", candidate)
		}
	}

	// Play data on another host: its files first, then the CDN host's well-known paths.
	other := "https://other.example.com/" + guid
	got = mediaURLCandidates(&BunnyPlayData{FallbackURL: other, OriginalURL: other + "/original"}, host, guid)
	if len(got) != 12 || got[0] != other+"/play_240p.mp4" || got[5] != base+"/play_240p.mp4" || got[10] != other+"/original" || got[11] != base+"/original" {
		t.Fatalf("other host: unexpected candidates %v", got)
	}

	// No play data, or empty play data: the well-known paths on the CDN host.
	for _, playData := range []*BunnyPlayData{nil, {}} {
		if got := mediaURLCandidates(playData, host, guid); !equal(got, wellKnown) {
			t.Fatalf("no play data: unexpected candidates %v", got)
		}
	}

	// The bare prefix itself is never a candidate.
	for _, candidate := range mediaURLCandidates(&BunnyPlayData{FallbackURL: base}, host, guid) {
		if candidate == base || candidate == base+"/" {
			t.Fatal("the fallback prefix itself must never be a candidate")
		}
	}
}

func TestParseWebhookBase(t *testing.T) {
	accepted := map[string]string{
		"":                         "",
		"http://localhost:8080":    "http://localhost:8080",
		"https://example.com/":     "https://example.com",
		"  https://example.com  ":  "https://example.com",
		"https://api.example.com":  "https://api.example.com",
		"https://example.com:8443": "https://example.com:8443",
	}
	for raw, want := range accepted {
		got, err := ParseWebhookBase(raw)
		if err != nil || got != want {
			t.Errorf("ParseWebhookBase(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}

	for _, raw := range []string{
		"example.com",
		"ftp://example.com",
		"javascript:alert(1)",
		"https://example.com/path",
		"https://example.com?x=1",
		"https://user:pass@example.com",
		"https://",
	} {
		if got, err := ParseWebhookBase(raw); err == nil {
			t.Errorf("ParseWebhookBase(%q) = %q; want an error", raw, got)
		}
	}
}

func aaiTestWords(count int) []AAIWord {
	words := make([]AAIWord, count)
	for i := range words {
		// Deliberately repeated and zero-length times: indices must not depend on them.
		words[i] = AAIWord{Text: fmt.Sprintf("w%d", i), Start: int64(i / 3 * 100), End: int64(i / 3 * 100), Confidence: 0.9}
	}
	return words
}

func aaiTestSegments(lengths ...int) []AAISegment {
	segments := make([]AAISegment, len(lengths))
	for i, length := range lengths {
		segments[i] = AAISegment{Start: int64(i * 1000), End: int64(i*1000 + 999), Words: make([]struct{}, length)}
	}
	return segments
}

// Word indices line up across chunks, sentences and paragraphs.
func TestNormalizeWordIndexAlignment(t *testing.T) {
	const wordCount = 4500
	service := &AssemblyAITranscriptService{}
	source := &AAITranscript{
		ID:              "aai-1",
		Status:          AAIStatusCompleted,
		LanguageCode:    "en_us",
		SpeechModelUsed: "universal-2",
		AudioDuration:   7200,
		Words:           aaiTestWords(wordCount),
	}
	sentences := aaiTestSegments(1000, 0, 1500, 1999, 1)
	paragraphs := aaiTestSegments(2500, 2000)

	normalized, err := service.Normalize(source, sentences, paragraphs)
	if err != nil {
		t.Fatal(err)
	}

	row := normalized.Transcript
	if row.WordCount != wordCount || row.ChunkSize != transcript.ChunkSize || row.ChunkCount() != 3 {
		t.Fatalf("unexpected counts: words=%d chunkSize=%d chunks=%d", row.WordCount, row.ChunkSize, row.ChunkCount())
	}
	// audio_duration is in seconds; the stored duration is in milliseconds.
	if row.AudioDurationMs != 7200000 {
		t.Fatalf("expected 7200000 ms, got %d", row.AudioDurationMs)
	}
	if row.AAITranscriptID != "aai-1" || row.LanguageCode != "en_us" || row.SpeechModel != "universal-2" {
		t.Fatalf("unexpected transcript row: %+v", row)
	}

	// first_word + offset equals the position in words[].
	if len(normalized.Chunks) != 3 {
		t.Fatalf("expected 3 chunks, got %d", len(normalized.Chunks))
	}
	position := 0
	for index, chunk := range normalized.Chunks {
		if chunk.ChunkIndex != index || chunk.FirstWord != position {
			t.Fatalf("chunk %d: index=%d firstWord=%d, expected firstWord %d", index, chunk.ChunkIndex, chunk.FirstWord, position)
		}
		var words [][]any
		if err := json.Unmarshal(chunk.WordsJSON, &words); err != nil {
			t.Fatal(err)
		}
		for offset, word := range words {
			if len(word) != 4 {
				t.Fatalf("a word must be [text,startMs,endMs,confidence], got %v", word)
			}
			if word[0] != source.Words[chunk.FirstWord+offset].Text {
				t.Fatalf("word at global index %d is %v", chunk.FirstWord+offset, word[0])
			}
		}
		position += len(words)
	}
	if position != wordCount {
		t.Fatalf("chunks hold %d words, expected %d", position, wordCount)
	}

	// Sentence and paragraph ranges cover every word exactly once, in order.
	for name, raw := range map[string]json.RawMessage{"sentences": row.SentencesJSON, "paragraphs": row.ParagraphsJSON} {
		var ranges [][]int64
		if err := json.Unmarshal(raw, &ranges); err != nil {
			t.Fatal(err)
		}
		next := int64(0)
		for _, r := range ranges {
			if len(r) != 4 {
				t.Fatalf("%s: a range must be [firstWord,lastWord,startMs,endMs], got %v", name, r)
			}
			if r[0] != next || r[1] < r[0] {
				t.Fatalf("%s: range %v does not continue from word %d", name, r, next)
			}
			next = r[1] + 1
		}
		if next != wordCount {
			t.Fatalf("%s cover %d words, expected %d", name, next, wordCount)
		}
	}

	var sentenceRanges [][]int64
	_ = json.Unmarshal(row.SentencesJSON, &sentenceRanges)
	if len(sentenceRanges) != 4 {
		t.Fatalf("an empty sentence must be dropped: got %d ranges", len(sentenceRanges))
	}
	if sentenceRanges[1][0] != 1000 || sentenceRanges[1][1] != 2499 || sentenceRanges[1][2] != 2000 || sentenceRanges[1][3] != 2999 {
		t.Fatalf("unexpected second sentence range: %v", sentenceRanges[1])
	}
}

// Normalize fails, and builds nothing, when the lengths don't add up to the word count.
func TestNormalizeRejectsMisalignedSegments(t *testing.T) {
	service := &AssemblyAITranscriptService{}
	source := &AAITranscript{ID: "aai-1", Words: aaiTestWords(10)}

	if _, err := service.Normalize(source, aaiTestSegments(4, 5), aaiTestSegments(10)); !errors.Is(err, ErrTranscriptMisaligned) {
		t.Fatalf("short sentences must fail with ErrTranscriptMisaligned, got %v", err)
	}
	if _, err := service.Normalize(source, aaiTestSegments(10), aaiTestSegments(6, 5)); !errors.Is(err, ErrTranscriptMisaligned) {
		t.Fatalf("long paragraphs must fail with ErrTranscriptMisaligned, got %v", err)
	}
	if _, err := service.Normalize(&AAITranscript{ID: "aai-1"}, nil, nil); !errors.Is(err, ErrTranscriptEmpty) {
		t.Fatalf("a transcript with no words must fail with ErrTranscriptEmpty, got %v", err)
	}
}

// A waiting poll never uses up an attempt.
func TestWaitingPollLeavesAttemptsAlone(t *testing.T) {
	now := time.Now().UTC()
	job := &videopipeline.Job{Stage: videopipeline.StageTranscribing, Attempts: 3}

	for i := 0; i < 500; i++ {
		applyWaiting(job, now)
	}
	if job.Attempts != 3 {
		t.Fatalf("waiting changed attempts to %d", job.Attempts)
	}
	if !job.NextRunAt.Equal(now.Add(config.VideoPipelineTick)) {
		t.Fatalf("expected the next poll one tick away, got %s", job.NextRunAt.Sub(now))
	}
	if job.Stage != videopipeline.StageTranscribing {
		t.Fatalf("waiting changed the stage to %s", job.Stage)
	}
}

// Temporary failures back off 1, 2, 4, 8, 16, 30, 30 minutes, and the 8th ends the job.
func TestTemporaryFailureBackoff(t *testing.T) {
	now := time.Now().UTC()
	job := &videopipeline.Job{Stage: videopipeline.StageProbing}
	failure := errors.New("network is down")

	expected := []time.Duration{
		1 * time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute,
		16 * time.Minute, 30 * time.Minute, 30 * time.Minute,
	}
	for i, delay := range expected {
		if applyTemporaryFailure(job, now, failure) {
			t.Fatalf("attempt %d must not exhaust the job", i+1)
		}
		if job.Attempts != i+1 {
			t.Fatalf("expected %d attempts, got %d", i+1, job.Attempts)
		}
		if got := job.NextRunAt.Sub(now); got != delay {
			t.Fatalf("attempt %d: expected a %s delay, got %s", i+1, delay, got)
		}
	}
	if !applyTemporaryFailure(job, now, failure) {
		t.Fatal("the 8th failure must exhaust the job")
	}
	if job.Attempts != config.VideoPipelineMaxAttempts || job.LastError != "network is down" {
		t.Fatalf("unexpected job after exhaustion: %+v", job)
	}
}

// A rejected key or request is permanent; timeouts, rate limits, server errors and
// network errors are retried.
func TestPermanentFailureClassification(t *testing.T) {
	permanent := []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusUnprocessableEntity}
	for _, status := range permanent {
		if !isPermanentPipelineFailure(&VendorError{Vendor: VendorAssemblyAI, Status: status, Message: "x"}) {
			t.Errorf("status %d must be permanent", status)
		}
	}

	temporary := []int{http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable}
	for _, status := range temporary {
		if isPermanentPipelineFailure(&VendorError{Vendor: VendorBunny, Status: status, Message: "x"}) {
			t.Errorf("status %d must be retried", status)
		}
	}

	for _, err := range []error{errors.New("dial tcp: timeout"), ErrNoFetchableMedia} {
		if isPermanentPipelineFailure(err) {
			t.Errorf("%v must be retried", err)
		}
	}

	wrapped := fmt.Errorf("submit failed: %w", &VendorError{Vendor: VendorAssemblyAI, Status: http.StatusBadRequest, Message: "x"})
	if !isPermanentPipelineFailure(wrapped) {
		t.Error("a wrapped rejection must still be permanent")
	}
}

// Every failure message tells the editor what to do next.
func TestPipelineFailureMessages(t *testing.T) {
	noMedia := pipelineFailureMessage(ErrNoFetchableMedia, "find a file to transcribe", true)
	for _, label := range []string{"MP4 fallback", "Keep original files", "Serve original files"} {
		if !strings.Contains(noMedia, label) {
			t.Errorf("the no-media message must name Bunny's %q setting", label)
		}
	}

	withAnswer := pipelineFailureMessage(fmt.Errorf("%w (Bunny answered 403)", ErrNoFetchableMedia), "find a file to transcribe", true)
	if !strings.Contains(withAnswer, "Serve original files") || !strings.HasSuffix(withAnswer, "(Bunny answered 403).") {
		t.Errorf("the no-media message must end with what Bunny answered: %s", withAnswer)
	}

	retrying := pipelineRetryMessage(fmt.Errorf("%w (Bunny answered 403)", ErrNoFetchableMedia), "find a file to transcribe", 3, time.Unix(0, 0), time.Unix(240, 0))
	if !strings.Contains(retrying, "try 3 of 8") || !strings.Contains(retrying, "Bunny answered 403") || !strings.Contains(retrying, "about 4 min") {
		t.Errorf("unexpected retry message: %s", retrying)
	}

	badKey := pipelineFailureMessage(&VendorError{Vendor: VendorAssemblyAI, Status: http.StatusUnauthorized, Message: "x"}, "submit this video for transcription", false)
	if !strings.Contains(badKey, "AssemblyAI rejected the API key") || !strings.Contains(badKey, "Advanced settings") {
		t.Errorf("unexpected rejected-key message: %s", badKey)
	}

	rejected := pipelineFailureMessage(&VendorError{Vendor: VendorAssemblyAI, Status: http.StatusBadRequest, Message: "x", Detail: "webhook_url is not valid"}, "submit this video for transcription", false)
	if !strings.Contains(rejected, "webhook_url is not valid") || !strings.Contains(rejected, "Click Transcribe") {
		t.Errorf("unexpected rejection message: %s", rejected)
	}

	exhausted := pipelineFailureMessage(errors.New("connection reset"), "check on this video in Bunny", true)
	if !strings.Contains(exhausted, "after several tries") || !strings.Contains(exhausted, "connection reset") {
		t.Errorf("unexpected exhausted message: %s", exhausted)
	}
}

func TestPipelineStatusForStage(t *testing.T) {
	expected := map[string]string{
		videopipeline.StageUploading:    "uploading",
		videopipeline.StageEncoding:     "encoding",
		videopipeline.StageEncoded:      "encoded",
		videopipeline.StageProbing:      "transcribing",
		videopipeline.StageSubmitting:   "transcribing",
		videopipeline.StageTranscribing: "transcribing",
		videopipeline.StageFetching:     "transcribing",
		videopipeline.StageDone:         "ready",
		videopipeline.StageError:        "error",
	}
	for stage, want := range expected {
		if got := pipelineStatusForStage(stage); got != want {
			t.Errorf("stage %s shows %q, want %q", stage, got, want)
		}
	}
}

// AssemblyAI refuses a webhook URL it cannot call (localhost on a development machine).
// The submit is then sent once more without the webhook, and that id is used.
func TestSubmitFallsBackWithoutWebhook(t *testing.T) {
	_, tenantCtx := setupBunnyResourceTest(t)
	tenantCtx.Config.AAIAPIKey = "aai-key"
	service := NewAssemblyAITranscriptService(tenantCtx.Logger)

	var bodies []map[string]any
	rejectAll := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		bodies = append(bodies, body)
		if r.Header.Get("Authorization") != "aai-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if _, hasWebhook := body["webhook_url"]; hasWebhook || rejectAll {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"webhook_url is invalid or points to a disallowed address"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"aai-123","status":"queued"}`))
	}))
	defer server.Close()
	original := aaiTranscriptAPIBase
	aaiTranscriptAPIBase = server.URL
	defer func() { aaiTranscriptAPIBase = original }()

	id, err := service.Submit(tenantCtx, "https://cdn.example.com/x/play_240p.mp4", "http://localhost:8080/api/v1/hooks/aai?tenantId=default", "secret")
	if err != nil || id != "aai-123" {
		t.Fatalf("expected the fallback submit to succeed, got id=%q err=%v", id, err)
	}
	if len(bodies) != 2 {
		t.Fatalf("expected two submits, got %d", len(bodies))
	}
	if bodies[0]["webhook_url"] == nil || bodies[0]["webhook_auth_header_name"] != AAIWebhookTokenHeader || bodies[0]["webhook_auth_header_value"] != "secret" {
		t.Fatalf("the first submit must carry the webhook fields: %v", bodies[0])
	}
	for _, field := range []string{"webhook_url", "webhook_auth_header_name", "webhook_auth_header_value", "speaker_labels"} {
		if _, found := bodies[1][field]; found {
			t.Fatalf("the second submit must not carry %s: %v", field, bodies[1])
		}
	}
	if bodies[1]["audio_url"] != "https://cdn.example.com/x/play_240p.mp4" {
		t.Fatalf("unexpected audio_url: %v", bodies[1])
	}

	// With no webhook to drop, a refusal is reported as it is, after one request.
	bodies = nil
	rejectAll = true
	_, err = service.Submit(tenantCtx, "https://cdn.example.com/x/play_240p.mp4", "", "")
	if err == nil || !IsPermanentVendorError(err) || VendorErrorDetail(err) != "webhook_url is invalid or points to a disallowed address" {
		t.Fatalf("expected the vendor's refusal, got %v", err)
	}
	if len(bodies) != 1 {
		t.Fatalf("expected one submit, got %d", len(bodies))
	}

	// A rejected key is never retried.
	bodies = nil
	tenantCtx.Config.AAIAPIKey = "wrong-key"
	_, err = service.Submit(tenantCtx, "https://cdn.example.com/x/play_240p.mp4", "https://example.com/api/v1/hooks/aai?tenantId=default", "secret")
	if !IsVendorKeyRejected(err) || len(bodies) != 1 {
		t.Fatalf("a rejected key must fail after one submit: err=%v submits=%d", err, len(bodies))
	}
}
