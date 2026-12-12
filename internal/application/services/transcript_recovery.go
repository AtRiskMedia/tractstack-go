// Package services provides application-level services.
package services

import (
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/videopipeline"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// Recovering transcripts.
//
// AssemblyAI keeps the transcripts an account has made. A site whose database no longer
// holds a video's transcript (a new database, a new site on the same Bunny library) can
// take it from there again, with nothing sent for transcription: the pipeline's last
// stage stores a transcript from its AssemblyAI id alone.
//
// AssemblyAI knows nothing of our videos, so a transcript is matched to a Bunny video by
// what the two sides do share:
//   - the file it was made from, when that is one of the video's own files (its address
//     then holds the video's guid). This match is certain;
//   - otherwise its audio length, which is the video's length to within a second or two.
//
// What a match restores is the transcript as AssemblyAI made it. Corrections and
// moments were only ever in our tables.

const (
	// RecoveryLengthToleranceSeconds is how far a transcript's audio length may be from
	// a video's length and still match it. Bunny gives whole seconds and the two sides
	// round differently; the lengths seen differ by one second.
	RecoveryLengthToleranceSeconds = 2

	// RecoveryMatchVideo: the transcript was made from one of the video's own files.
	RecoveryMatchVideo = "video"
	// RecoveryMatchLength: the transcript's audio is as long as the video.
	RecoveryMatchLength = "length"

	// recoveryOpeningWords is how many of a transcript's first words are shown, so a
	// person can see that a match is right.
	recoveryOpeningWords = 14
	// recoverySummaryFetches bounds how many transcripts are read from AssemblyAI at once.
	recoverySummaryFetches = 4
	// A finished transcript never changes, so what was read from it is kept for a day;
	// the list of transcripts is kept for a minute.
	recoverySummaryTTL = 24 * time.Hour
	recoveryListTTL    = 60 * time.Second
)

// AAITranscriptSummary is what is read from one AssemblyAI transcript to match it and
// to show it.
type AAITranscriptSummary struct {
	ID            string
	Created       string
	AudioURL      string
	AudioDuration float64
	WordCount     int
	Opening       string
}

// RecoveryCandidate is a Bunny video a transcript matches.
type RecoveryCandidate struct {
	GUID          string `json:"guid"`
	Title         string `json:"title"`
	LengthSeconds int    `json:"lengthSeconds"`
	DateUploaded  string `json:"dateUploaded"`
	ThumbnailURL  string `json:"thumbnailUrl,omitempty"`
	// ResourceID is set when the video is imported on this site.
	ResourceID string `json:"resourceId,omitempty"`
	// HasTranscript is true when the video already has a transcript on this site: a
	// video has one transcript, so there is nothing to recover for it.
	HasTranscript bool `json:"hasTranscript"`
}

// RecoverableTranscript is one transcript AssemblyAI holds, with the videos it matches.
type RecoverableTranscript struct {
	AAITranscriptID      string `json:"aaiTranscriptId"`
	Created              string `json:"created"`
	AudioDurationSeconds int    `json:"audioDurationSeconds"`
	WordCount            int    `json:"wordCount"`
	Opening              string `json:"opening"`
	// Match is how the candidates were found: RecoveryMatchVideo, RecoveryMatchLength,
	// or "" when no video matches.
	Match      string              `json:"match"`
	Candidates []RecoveryCandidate `json:"candidates"`
	// Superseded is true when a newer transcript matches the same one video: the
	// newer one is the one to use.
	Superseded bool `json:"superseded"`
}

// MatchRecoverableTranscripts pairs transcripts (newest first) with the videos of the
// library. resources holds the site's imported videos by guid.
//
// A transcript made from one of a video's own files matches that video only. Any other
// transcript matches every video whose length is within the tolerance of its audio
// length. Of several transcripts that match the same single video, all but the newest
// are marked superseded.
func MatchRecoverableTranscripts(summaries []AAITranscriptSummary, videos []BunnyVideo, resources map[string]*content.ResourceNode) []RecoverableTranscript {
	candidateOf := func(video BunnyVideo) RecoveryCandidate {
		candidate := RecoveryCandidate{
			GUID:          video.GUID,
			Title:         video.Title,
			LengthSeconds: video.Length,
			DateUploaded:  video.DateUploaded,
			ThumbnailURL:  video.ThumbnailURL,
		}
		if resource := resources[strings.ToLower(video.GUID)]; resource != nil {
			candidate.ResourceID = resource.ID
			if transcriptID, _ := resource.OptionsPayload["transcriptId"].(string); transcriptID != "" {
				candidate.HasTranscript = true
			}
		}
		return candidate
	}

	result := make([]RecoverableTranscript, 0, len(summaries))
	// The single video a transcript matches, already claimed by a newer transcript.
	claimed := map[string]bool{}
	for _, summary := range summaries {
		entry := RecoverableTranscript{
			AAITranscriptID:      summary.ID,
			Created:              summary.Created,
			AudioDurationSeconds: int(math.Round(summary.AudioDuration)),
			WordCount:            summary.WordCount,
			Opening:              summary.Opening,
			Candidates:           []RecoveryCandidate{},
		}

		audioURL := strings.ToLower(summary.AudioURL)
		for _, video := range videos {
			if video.GUID != "" && strings.Contains(audioURL, strings.ToLower(video.GUID)) {
				entry.Match = RecoveryMatchVideo
				entry.Candidates = []RecoveryCandidate{candidateOf(video)}
				break
			}
		}
		if entry.Match == "" && summary.AudioDuration > 0 {
			for _, video := range videos {
				if video.Length > 0 && math.Abs(float64(video.Length)-summary.AudioDuration) <= RecoveryLengthToleranceSeconds {
					entry.Candidates = append(entry.Candidates, candidateOf(video))
				}
			}
			if len(entry.Candidates) > 0 {
				entry.Match = RecoveryMatchLength
			}
		}

		if len(entry.Candidates) == 1 {
			guid := strings.ToLower(entry.Candidates[0].GUID)
			entry.Superseded = claimed[guid]
			claimed[guid] = true
		}
		result = append(result, entry)
	}
	return result
}

// transcriptSummary reads one transcript from AssemblyAI for the recovery list. A
// finished transcript never changes, so the answer is kept.
func (s *VideoPipelineService) transcriptSummary(tenantCtx *tenant.Context, item AAITranscriptListItem) (AAITranscriptSummary, error) {
	cacheKey := "aai_transcript_summary_" + item.ID
	if cached, found := tenantCtx.CacheManager.GetGeneric(tenantCtx.TenantID, cacheKey); found {
		if summary, ok := cached.(AAITranscriptSummary); ok {
			return summary, nil
		}
	}

	full, err := s.transcriptService.Get(tenantCtx, item.ID)
	if err != nil {
		return AAITranscriptSummary{}, err
	}
	opening := make([]string, 0, recoveryOpeningWords)
	for _, word := range full.Words {
		if len(opening) == recoveryOpeningWords {
			break
		}
		opening = append(opening, word.Text)
	}
	summary := AAITranscriptSummary{
		ID:            item.ID,
		Created:       item.Created,
		AudioURL:      item.AudioURL,
		AudioDuration: full.AudioDuration,
		WordCount:     len(full.Words),
		Opening:       strings.Join(opening, " "),
	}
	tenantCtx.CacheManager.SetGenericWithTTL(tenantCtx.TenantID, cacheKey, summary, recoverySummaryTTL)
	return summary, nil
}

// RecoverableTranscripts lists the transcripts AssemblyAI holds for the tenant's key,
// newest first, each with the Bunny videos it matches. It sends nothing for
// transcription and changes nothing anywhere.
func (s *VideoPipelineService) RecoverableTranscripts(tenantCtx *tenant.Context) ([]RecoverableTranscript, error) {
	if !tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleAAI) {
		return nil, pipelineRequestError(http.StatusBadRequest, "AssemblyAI required")
	}
	// Requests that arrive together share one listing.
	v, err, _ := s.recoveryGroup.Do(tenantCtx.TenantID, func() (any, error) {
		return s.listRecoverableTranscripts(tenantCtx)
	})
	if err != nil {
		return nil, err
	}
	return v.([]RecoverableTranscript), nil
}

// listRecoverableTranscripts does the listing for RecoverableTranscripts.
func (s *VideoPipelineService) listRecoverableTranscripts(tenantCtx *tenant.Context) ([]RecoverableTranscript, error) {

	listKey := "aai_transcript_list"
	var items []AAITranscriptListItem
	if cached, found := tenantCtx.CacheManager.GetGeneric(tenantCtx.TenantID, listKey); found {
		items, _ = cached.([]AAITranscriptListItem)
	}
	if items == nil {
		listed, err := s.transcriptService.ListCompleted(tenantCtx)
		if err != nil {
			return nil, fmt.Errorf("could not list the transcripts at AssemblyAI: %w", err)
		}
		if listed == nil {
			listed = []AAITranscriptListItem{}
		}
		items = listed
		tenantCtx.CacheManager.SetGenericWithTTL(tenantCtx.TenantID, listKey, items, recoveryListTTL)
	}

	// Each transcript is read once for its length and first words, a few at a time.
	summaries := make([]AAITranscriptSummary, len(items))
	errs := make([]error, len(items))
	var wg sync.WaitGroup
	slots := make(chan struct{}, recoverySummaryFetches)
	for i, item := range items {
		wg.Add(1)
		go func(i int, item AAITranscriptListItem) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			summaries[i], errs[i] = s.transcriptSummary(tenantCtx, item)
		}(i, item)
	}
	wg.Wait()
	readable := make([]AAITranscriptSummary, 0, len(items))
	for i, err := range errs {
		if err != nil {
			// A transcript deleted since it was listed is simply not there to recover.
			if IsVendorNotFound(err) {
				continue
			}
			return nil, fmt.Errorf("could not read a transcript at AssemblyAI: %w", err)
		}
		readable = append(readable, summaries[i])
	}

	videos, err := s.bunnyService.ListAllVideos(tenantCtx)
	if err != nil {
		return nil, fmt.Errorf("could not list the videos in Bunny: %w", err)
	}
	imported, err := s.resourceService.GetByCategory(tenantCtx, BunnyVideoCategory)
	if err != nil {
		return nil, err
	}
	resources := make(map[string]*content.ResourceNode, len(imported))
	for _, resource := range imported {
		if guid, _ := resource.OptionsPayload["guid"].(string); guid != "" {
			resources[strings.ToLower(guid)] = resource
		}
	}
	return MatchRecoverableTranscripts(readable, videos, resources), nil
}

// availableTranscript returns the id of the transcript to use for a video without
// asking anyone: the newest transcript at AssemblyAI that matches this video and no
// other. It returns "" when there is none, or when the only matches are ambiguous.
func availableTranscript(transcripts []RecoverableTranscript, guid string) string {
	for _, entry := range transcripts {
		if entry.Superseded || len(entry.Candidates) != 1 {
			continue
		}
		if strings.EqualFold(entry.Candidates[0].GUID, guid) {
			return entry.AAITranscriptID
		}
	}
	return ""
}

// RecoverTranscript gives a video the transcript AssemblyAI already holds for it. The
// pair must be one the recovery list offers. The video is imported when it is not yet,
// and its job starts at the stage that fetches and stores a finished transcript:
// nothing is submitted to AssemblyAI. It returns the video's resource id.
func (s *VideoPipelineService) RecoverTranscript(tenantCtx *tenant.Context, aaiTranscriptID, guid string) (string, error) {
	aaiTranscriptID = strings.TrimSpace(aaiTranscriptID)
	guid = strings.TrimSpace(guid)
	if aaiTranscriptID == "" || guid == "" {
		return "", pipelineRequestError(http.StatusBadRequest, "aaiTranscriptId and guid are required.")
	}

	transcripts, err := s.RecoverableTranscripts(tenantCtx)
	if err != nil {
		return "", err
	}
	var candidate *RecoveryCandidate
	known := false
	for i := range transcripts {
		if transcripts[i].AAITranscriptID != aaiTranscriptID {
			continue
		}
		known = true
		for j := range transcripts[i].Candidates {
			if strings.EqualFold(transcripts[i].Candidates[j].GUID, guid) {
				candidate = &transcripts[i].Candidates[j]
			}
		}
	}
	if !known {
		return "", pipelineRequestError(http.StatusNotFound, "AssemblyAI has no finished transcript with that id.")
	}
	if candidate == nil {
		return "", pipelineRequestError(http.StatusBadRequest, "That transcript does not match that video: it was not made from the video's file, and its audio is not the video's length.")
	}
	if candidate.HasTranscript {
		return "", pipelineRequestError(http.StatusConflict, "This video already has a transcript.")
	}

	resource, err := s.bunnyService.ImportVideo(tenantCtx, candidate.GUID)
	if err != nil {
		if IsVendorNotFound(err) {
			return "", pipelineRequestError(http.StatusConflict, pipelineMsgDeleted)
		}
		return "", fmt.Errorf("could not import this video from Bunny: %w", err)
	}
	if err := s.startRecoveredJob(tenantCtx, resource.ID, candidate.GUID, aaiTranscriptID, time.Now().UTC()); err != nil {
		return "", err
	}
	s.logger.System().Info("Transcript recovery started", "tenantId", tenantCtx.TenantID, "resourceId", resource.ID, "guid", candidate.GUID, "aaiTranscriptId", aaiTranscriptID)
	return resource.ID, nil
}

// startRecoveredJob puts a video's job at "fetching" with a transcript AssemblyAI
// already holds, and runs that stage at once: the transcript is stored before this
// returns, and nothing is submitted. A video that has a transcript, or is being
// transcribed, is refused.
func (s *VideoPipelineService) startRecoveredJob(tenantCtx *tenant.Context, resourceID, guid, aaiTranscriptID string, now time.Time) error {
	existing, err := tenantCtx.TranscriptRepo().FindByResourceID(tenantCtx.TenantID, resourceID)
	if err != nil {
		return err
	}
	if existing != nil {
		return pipelineRequestError(http.StatusConflict, "This video already has a transcript.")
	}

	repo := tenantCtx.VideoPipelineRepo()
	job, err := repo.FindByResourceID(tenantCtx.TenantID, resourceID)
	if err != nil {
		return err
	}
	if job != nil && job.IsRunning() {
		return pipelineRequestError(http.StatusConflict, "This video is already being transcribed.")
	}
	if job != nil && (job.Stage == videopipeline.StageUploading || job.Stage == videopipeline.StageEncoding) {
		return pipelineRequestError(http.StatusConflict, "This video is still being processed by Bunny. Try again when it has finished.")
	}

	if job == nil {
		job = &videopipeline.Job{
			ID:              security.GenerateULID(),
			ResourceID:      resourceID,
			BunnyGUID:       guid,
			Stage:           videopipeline.StageFetching,
			AutoTranscribe:  true,
			NextRunAt:       now,
			AAITranscriptID: aaiTranscriptID,
			CreatedAt:       now,
			UpdatedAt:       now,
		}
		if err := repo.Create(tenantCtx.TenantID, job); err != nil {
			return err
		}
	} else {
		job.Stage = videopipeline.StageFetching
		job.AutoTranscribe = true
		job.Attempts = 0
		job.LastError = ""
		job.MediaURL = ""
		job.AAITranscriptID = aaiTranscriptID
		job.NextRunAt = now
		if err := repo.Update(tenantCtx.TenantID, job); err != nil {
			return err
		}
	}
	if err := s.resourceService.MergeSystemFields(tenantCtx, resourceID, map[string]any{
		"pipelineStatus": pipelineStatusForStage(videopipeline.StageFetching),
		"pipelineError":  nil,
	}); err != nil {
		return err
	}

	// The transcript is fetched and stored now, in this request, so the video does not
	// sit as "transcribing" until the worker's next pass. If this try fails the job is
	// still due, and the worker carries on with it as with any other job.
	s.processJob(tenantCtx, job, now)
	return nil
}
