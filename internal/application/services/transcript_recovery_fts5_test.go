//go:build fts5

package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/videopipeline"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// recoveryVendors stands in for AssemblyAI and Bunny: the transcripts and videos of
// transcript_recovery_match_test.go, and a count of what was asked of each.
type recoveryVendors struct {
	mu        sync.Mutex
	submits   int
	lists     int
	gets      map[string]int
	listFails bool
	server    *httptest.Server
}

func (v *recoveryVendors) count(id string) int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.gets[id]
}

func newRecoveryVendors(t *testing.T) *recoveryVendors {
	t.Helper()
	v := &recoveryVendors{gets: map[string]int{}}
	summaries := recoveryTestSummaries()
	videos := recoveryTestVideos()
	words := `[{"text":"one","start":0,"end":100,"confidence":0.9},{"text":"two","start":100,"end":200,"confidence":0.9},{"text":"three","start":200,"end":300,"confidence":0.9},{"text":"four","start":300,"end":400,"confidence":0.9},{"text":"five","start":400,"end":500,"confidence":0.9},{"text":"six.","start":500,"end":600,"confidence":0.9}]`
	segment := `[{"start":0,"end":600,"words":[{},{},{},{},{},{}]}]`

	mux := http.NewServeMux()
	mux.HandleFunc("/transcript", func(w http.ResponseWriter, r *http.Request) {
		v.mu.Lock()
		defer v.mu.Unlock()
		if r.Method == http.MethodPost {
			v.submits++
			_, _ = w.Write([]byte(`{"id":"t-fresh","status":"queued"}`))
			return
		}
		v.lists++
		if v.listFails {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"down"}`))
			return
		}
		if r.URL.Query().Get("status") != "completed" || r.URL.Query().Get("limit") != "200" {
			t.Errorf("list query %q", r.URL.RawQuery)
		}
		items := []map[string]any{}
		for _, s := range summaries {
			items = append(items, map[string]any{"id": s.ID, "status": "completed", "created": s.Created, "audio_url": s.AudioURL})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"transcripts": items})
	})
	mux.HandleFunc("/transcript/", func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/transcript/")
		id, kind, _ := strings.Cut(rest, "/")
		var found *AAITranscriptSummary
		for i := range summaries {
			if summaries[i].ID == id {
				found = &summaries[i]
			}
		}
		if found == nil {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
			return
		}
		switch kind {
		case "sentences":
			_, _ = fmt.Fprintf(w, `{"sentences":%s}`, segment)
		case "paragraphs":
			_, _ = fmt.Fprintf(w, `{"paragraphs":%s}`, segment)
		default:
			v.mu.Lock()
			v.gets[id]++
			v.mu.Unlock()
			_, _ = fmt.Fprintf(w, `{"id":%q,"status":"completed","language_code":"en","speech_model_used":"best","audio_duration":%v,"words":%s}`, id, found.AudioDuration, words)
		}
	})
	mux.HandleFunc("/library/123/videos", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("AccessKey") != "lib-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		items := []map[string]any{}
		for _, video := range videos {
			items = append(items, map[string]any{"guid": video.GUID, "videoLibraryId": 123, "title": video.Title, "length": video.Length, "status": video.Status, "dateUploaded": video.DateUploaded})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"totalItems": len(items), "items": items})
	})
	mux.HandleFunc("/library/123/videos/", func(w http.ResponseWriter, r *http.Request) {
		guid := strings.TrimPrefix(r.URL.Path, "/library/123/videos/")
		for _, video := range videos {
			if video.GUID == guid {
				_ = json.NewEncoder(w).Encode(map[string]any{"guid": video.GUID, "videoLibraryId": 123, "title": video.Title, "length": video.Length, "status": video.Status, "dateUploaded": video.DateUploaded})
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	})
	v.server = httptest.NewServer(mux)
	t.Cleanup(v.server.Close)

	originalAAI, originalBunny := aaiTranscriptAPIBase, bunnyStreamAPIBase
	aaiTranscriptAPIBase = v.server.URL + "/transcript"
	bunnyStreamAPIBase = v.server.URL
	t.Cleanup(func() { aaiTranscriptAPIBase, bunnyStreamAPIBase = originalAAI, originalBunny })
	return v
}

func setupRecoveryTest(t *testing.T) (*VideoPipelineService, *BunnyService, *tenant.Context, *recoveryVendors) {
	t.Helper()
	resources, tenantCtx := setupBunnyResourceTest(t)
	if err := database.NewTableCreator().CreateSchema(t.Context(), tenantCtx.Database.Conn); err != nil {
		t.Fatalf("schema creation failed: %v", err)
	}
	tenantCtx.Config.AAIAPIKey = "aai-key"
	tenantCtx.Config.BunnyLibraryID = "123"
	tenantCtx.Config.BunnyLibraryAPIKey = "lib-key"
	tenantCtx.Config.BunnyCDNHostname = "vz.example.net"

	vendors := newRecoveryVendors(t)
	bunny := NewBunnyService(tenantCtx.Logger, nil, resources)
	pipeline := NewVideoPipelineService(tenantCtx.Logger, bunny, resources, NewAssemblyAITranscriptService(tenantCtx.Logger))
	return pipeline, bunny, tenantCtx, vendors
}

func refused(t *testing.T, err error, status int) {
	t.Helper()
	var requestErr *PipelineRequestError
	if !errors.As(err, &requestErr) || requestErr.Status != status {
		t.Fatalf("got %v, want a refusal with status %d", err, status)
	}
}

// The transcripts AssemblyAI holds are listed with the videos they match, and one can be
// given to its video: the video is imported, its job fetches and stores the transcript,
// and nothing is submitted for transcription.
func TestRecoverTranscript(t *testing.T) {
	pipeline, _, tenantCtx, vendors := setupRecoveryTest(t)

	listed, err := pipeline.RecoverableTranscripts(tenantCtx)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 7 || listed[2].AAITranscriptID != "t-sermon" || len(listed[2].Candidates) != 1 || listed[2].Candidates[0].GUID != recoverGUIDSermon {
		t.Fatalf("the list: %+v", listed)
	}
	if listed[2].Opening != "one two three four five six." || listed[2].WordCount != 6 || listed[2].AudioDurationSeconds != 9733 {
		t.Errorf("what was read from the transcript: %+v", listed[2])
	}

	// A second listing reads no transcript again.
	if _, err := pipeline.RecoverableTranscripts(tenantCtx); err != nil {
		t.Fatal(err)
	}
	if got := vendors.count("t-sermon"); got != 1 {
		t.Errorf("the transcript was read %d times for two listings, want 1", got)
	}

	// Refusals write nothing.
	_, err = pipeline.RecoverTranscript(tenantCtx, "t-sermon", recoverGUIDTest)
	refused(t, err, http.StatusBadRequest)
	_, err = pipeline.RecoverTranscript(tenantCtx, "t-unknown", recoverGUIDSermon)
	refused(t, err, http.StatusNotFound)
	_, err = pipeline.RecoverTranscript(tenantCtx, "t-nothing", recoverGUIDSermon)
	refused(t, err, http.StatusBadRequest)
	_, err = pipeline.RecoverTranscript(tenantCtx, "", recoverGUIDSermon)
	refused(t, err, http.StatusBadRequest)
	var jobs int
	if err := tenantCtx.Database.Conn.QueryRow(`SELECT COUNT(*) FROM video_pipeline_jobs`).Scan(&jobs); err != nil || jobs != 0 {
		t.Fatalf("refused recoveries left %d jobs (%v)", jobs, err)
	}

	resourceID, err := pipeline.RecoverTranscript(tenantCtx, "t-sermon", recoverGUIDSermon)
	if err != nil {
		t.Fatal(err)
	}
	job, err := tenantCtx.VideoPipelineRepo().FindByResourceID(tenantCtx.TenantID, resourceID)
	if err != nil || job == nil {
		t.Fatalf("job: %v, %v", job, err)
	}
	if job.AAITranscriptID != "t-sermon" || job.BunnyGUID != recoverGUIDSermon {
		t.Fatalf("the job: %+v", job)
	}
	resource, _ := tenantCtx.ResourceRepo().FindByID(tenantCtx.TenantID, resourceID)
	if resource == nil || resource.Title != "TT-Mon28Apr2025.mp4" {
		t.Fatalf("the imported video: %+v", resource)
	}

	// The transcript is stored by the recovery itself: no worker pass is needed.
	stored, err := tenantCtx.TranscriptRepo().FindByResourceID(tenantCtx.TenantID, resourceID)
	if err != nil || stored == nil {
		t.Fatalf("the transcript was not stored: %v, %v", stored, err)
	}
	if stored.WordCount != 6 || stored.AAITranscriptID != "t-sermon" || stored.BunnyGUID != recoverGUIDSermon {
		t.Errorf("the stored transcript: %+v", stored)
	}
	job, _ = tenantCtx.VideoPipelineRepo().FindByResourceID(tenantCtx.TenantID, resourceID)
	resource, _ = tenantCtx.ResourceRepo().FindByID(tenantCtx.TenantID, resourceID)
	if job.Stage != videopipeline.StageDone || resource.OptionsPayload["transcriptId"] != stored.ID || resource.OptionsPayload["pipelineStatus"] != BunnyPipelineStatusReady {
		t.Errorf("after the worker: job %+v, resource %+v", job, resource.OptionsPayload)
	}
	if vendors.submits != 0 {
		t.Fatalf("%d transcriptions were submitted, want none", vendors.submits)
	}

	// The video has its transcript: the list says so, and it cannot be recovered again.
	listed, err = pipeline.RecoverableTranscripts(tenantCtx)
	if err != nil {
		t.Fatal(err)
	}
	if !listed[2].Candidates[0].HasTranscript || listed[2].Candidates[0].ResourceID != resourceID {
		t.Errorf("the list after recovery: %+v", listed[2].Candidates[0])
	}
	_, err = pipeline.RecoverTranscript(tenantCtx, "t-sermon-older", recoverGUIDSermon)
	refused(t, err, http.StatusConflict)

	// An ambiguous transcript is recovered for the video a person picks.
	twinID, err := pipeline.RecoverTranscript(tenantCtx, "t-twins", recoverGUIDTwinB)
	if err != nil {
		t.Fatal(err)
	}
	twinJob, _ := tenantCtx.VideoPipelineRepo().FindByResourceID(tenantCtx.TenantID, twinID)
	if twinJob == nil || twinJob.BunnyGUID != recoverGUIDTwinB || twinJob.AAITranscriptID != "t-twins" {
		t.Errorf("the picked video's job: %+v", twinJob)
	}
}

// Transcribe uses the transcript AssemblyAI already holds when one matches the video and
// no other. A video with none, or with only an ambiguous match, is transcribed afresh; so
// is a video whose job failed on a transcript. A look that fails sends nothing.
func TestTranscribeUsesAnExistingTranscript(t *testing.T) {
	pipeline, bunny, tenantCtx, vendors := setupRecoveryTest(t)
	importVideo := func(guid string) string {
		t.Helper()
		resource, err := bunny.ImportVideo(tenantCtx, guid)
		if err != nil {
			t.Fatal(err)
		}
		return resource.ID
	}
	jobOf := func(resourceID string) *videopipeline.Job {
		t.Helper()
		job, err := tenantCtx.VideoPipelineRepo().FindByResourceID(tenantCtx.TenantID, resourceID)
		if err != nil || job == nil {
			t.Fatalf("job of %s: %v, %v", resourceID, job, err)
		}
		return job
	}

	// Made from the video's own file: the newest of its two transcripts is used.
	testID := importVideo(recoverGUIDTest)
	if err := pipeline.RequestTranscribe(tenantCtx, testID, ""); err != nil {
		t.Fatal(err)
	}
	if job := jobOf(testID); job.Stage != videopipeline.StageDone || job.AAITranscriptID != "t-test-new" {
		t.Fatalf("the job: %+v", job)
	}
	if stored, _ := tenantCtx.TranscriptRepo().FindByResourceID(tenantCtx.TenantID, testID); stored == nil || stored.AAITranscriptID != "t-test-new" {
		t.Fatalf("the stored transcript: %+v", stored)
	}
	err := pipeline.RequestTranscribe(tenantCtx, testID, "")
	refused(t, err, http.StatusConflict) // it has its transcript

	// No transcript at AssemblyAI: the usual path, from a fresh look at Bunny.
	lonelyID := importVideo(recoverGUIDLonely)
	if err := pipeline.RequestTranscribe(tenantCtx, lonelyID, ""); err != nil {
		t.Fatal(err)
	}
	if job := jobOf(lonelyID); job.Stage != videopipeline.StageProbing || job.AAITranscriptID != "" {
		t.Fatalf("a video with no transcript anywhere: %+v", job)
	}

	// Only an ambiguous match: nothing is guessed.
	twinID := importVideo(recoverGUIDTwinA)
	if err := pipeline.RequestTranscribe(tenantCtx, twinID, ""); err != nil {
		t.Fatal(err)
	}
	if job := jobOf(twinID); job.Stage != videopipeline.StageProbing || job.AAITranscriptID != "" {
		t.Fatalf("a video with an ambiguous match: %+v", job)
	}

	// A job that failed on a transcript is not handed the same one again.
	sermonID := importVideo(recoverGUIDSermon)
	now := time.Now().UTC()
	failed := &videopipeline.Job{ID: "job-failed", ResourceID: sermonID, BunnyGUID: recoverGUIDSermon, Stage: videopipeline.StageError,
		AAITranscriptID: "t-sermon", LastError: pipelineMsgMisaligned, NextRunAt: now, CreatedAt: now, UpdatedAt: now}
	if err := tenantCtx.VideoPipelineRepo().Create(tenantCtx.TenantID, failed); err != nil {
		t.Fatal(err)
	}
	if err := pipeline.RequestTranscribe(tenantCtx, sermonID, ""); err != nil {
		t.Fatal(err)
	}
	if job := jobOf(sermonID); job.Stage != videopipeline.StageEncoding || job.AAITranscriptID != "" {
		t.Fatalf("a job that failed on a transcript: %+v", job)
	}

	// A job that failed before any transcript was tried does use the one that exists.
	if _, err := tenantCtx.Database.Conn.Exec(`UPDATE video_pipeline_jobs SET stage = 'error', aai_transcript_id = '' WHERE id = 'job-failed'`); err != nil {
		t.Fatal(err)
	}
	if err := pipeline.RequestTranscribe(tenantCtx, sermonID, ""); err != nil {
		t.Fatal(err)
	}
	if job := jobOf(sermonID); job.Stage != videopipeline.StageDone || job.AAITranscriptID != "t-sermon" {
		t.Fatalf("a job that failed before any transcript: %+v", job)
	}

	if vendors.submits != 0 {
		t.Fatalf("%d transcriptions were submitted by the requests themselves, want none", vendors.submits)
	}

	// The look fails: the request is refused and no job is made, so nothing is paid for.
	twinBID := importVideo(recoverGUIDTwinB)
	vendors.mu.Lock()
	vendors.listFails = true
	vendors.mu.Unlock()
	tenantCtx.CacheManager.DeleteGeneric(tenantCtx.TenantID, "aai_transcript_list")
	err = pipeline.RequestTranscribe(tenantCtx, twinBID, "")
	refused(t, err, http.StatusBadGateway)
	if job, _ := tenantCtx.VideoPipelineRepo().FindByResourceID(tenantCtx.TenantID, twinBID); job != nil {
		t.Fatalf("a refused request made a job: %+v", job)
	}
}

// The list is read page by page until a page comes back short.
func TestListCompletedPages(t *testing.T) {
	_, tenantCtx := setupBunnyResourceTest(t)
	tenantCtx.Config.AAIAPIKey = "aai-key"
	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.Query().Get("before_id"))
		count := 200
		first := 0
		if r.URL.Query().Get("before_id") == "t-199" {
			count, first = 3, 200
		}
		items := make([]map[string]any, 0, count)
		for i := first; i < first+count; i++ {
			items = append(items, map[string]any{"id": fmt.Sprintf("t-%d", i), "status": "completed", "created": "2026-01-01T00:00:00Z", "audio_url": "https://x/y"})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"transcripts": items})
	}))
	defer server.Close()
	original := aaiTranscriptAPIBase
	aaiTranscriptAPIBase = server.URL
	defer func() { aaiTranscriptAPIBase = original }()

	items, err := NewAssemblyAITranscriptService(tenantCtx.Logger).ListCompleted(tenantCtx)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 203 || items[0].ID != "t-0" || items[202].ID != "t-202" {
		t.Fatalf("%d items, first %q", len(items), items[0].ID)
	}
	if len(queries) != 2 || queries[0] != "" || queries[1] != "t-199" {
		t.Fatalf("the pages asked for: %q", queries)
	}
}

// Two requests for the list that arrive together read each transcript once.
func TestRecoverableTranscriptsShareOneListing(t *testing.T) {
	pipeline, _, tenantCtx, vendors := setupRecoveryTest(t)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := pipeline.RecoverableTranscripts(tenantCtx); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	for _, summary := range recoveryTestSummaries() {
		if got := vendors.count(summary.ID); got != 1 {
			t.Errorf("%s was read %d times, want 1", summary.ID, got)
		}
	}
}
