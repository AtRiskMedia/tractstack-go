package services

import (
	"encoding/json"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
)

const (
	recoverGUIDTest   = "833876df-0491-47e3-8a27-79b48b695e78"
	recoverGUIDSermon = "0f8fad5b-d9cb-469f-a165-70867728950e"
	recoverGUIDTwinA  = "11111111-1111-4111-8111-111111111111"
	recoverGUIDTwinB  = "22222222-2222-4222-8222-222222222222"
	recoverGUIDLonely = "33333333-3333-4333-8333-333333333333"
)

func recoveryTestVideos() []BunnyVideo {
	return []BunnyVideo{
		{GUID: recoverGUIDTest, Title: "Test transcription", Length: 206, Status: 4, DateUploaded: "2026-11-28T15:00:00"},
		{GUID: recoverGUIDSermon, Title: "TT-Mon28Apr2025.mp4", Length: 9732, Status: 4, DateUploaded: "2025-05-05T00:00:00"},
		{GUID: recoverGUIDTwinA, Title: "Twin A", Length: 500, Status: 4},
		{GUID: recoverGUIDTwinB, Title: "Twin B", Length: 501, Status: 4},
		{GUID: recoverGUIDLonely, Title: "Never transcribed", Length: 42, Status: 4},
	}
}

func recoveryTestSummaries() []AAITranscriptSummary {
	return []AAITranscriptSummary{
		{ID: "t-test-new", Created: "2026-11-28T20:27:06Z", AudioURL: "https://vz.example.net/" + recoverGUIDTest + "/play_240p.mp4", AudioDuration: 207, WordCount: 6, Opening: "one two"},
		{ID: "t-test-old", Created: "2026-11-28T15:43:11Z", AudioURL: "https://vz.example.net/" + recoverGUIDTest + "/play_240p.mp4", AudioDuration: 207, WordCount: 6},
		{ID: "t-sermon", Created: "2025-05-05T00:59:31Z", AudioURL: "https://cdn.assemblyai.com/upload/abc", AudioDuration: 9733, WordCount: 6},
		{ID: "t-twins", Created: "2025-01-01T00:00:00Z", AudioURL: "https://cdn.assemblyai.com/upload/def", AudioDuration: 500.6, WordCount: 6},
		{ID: "t-nothing", Created: "2025-02-28T20:44:15Z", AudioURL: "https://cdn.assemblyai.com/upload/ghi", AudioDuration: 121, WordCount: 6},
		{ID: "t-sermon-older", Created: "2025-04-28T00:00:00Z", AudioURL: "https://cdn.assemblyai.com/upload/jkl", AudioDuration: 9731, WordCount: 6},
		{ID: "t-no-length", Created: "2024-01-01T00:00:00Z", AudioURL: "https://cdn.assemblyai.com/upload/mno", AudioDuration: 0},
	}
}

// A transcript made from a video's own file matches that video alone; any other matches
// every video of its length, to within two seconds. Of several transcripts of one video
// only the newest is offered for use, and what the site already has is marked.
func TestMatchRecoverableTranscripts(t *testing.T) {
	resources := map[string]*content.ResourceNode{
		recoverGUIDSermon: {ID: "res-sermon", OptionsPayload: map[string]any{"guid": recoverGUIDSermon, "transcriptId": "tr-1"}},
		recoverGUIDTwinA:  {ID: "res-twin-a", OptionsPayload: map[string]any{"guid": recoverGUIDTwinA}},
	}
	got := MatchRecoverableTranscripts(recoveryTestSummaries(), recoveryTestVideos(), resources)

	type row struct {
		Match      string
		GUIDs      []string
		Superseded bool
	}
	want := map[string]row{
		"t-test-new":     {RecoveryMatchVideo, []string{recoverGUIDTest}, false},
		"t-test-old":     {RecoveryMatchVideo, []string{recoverGUIDTest}, true},
		"t-sermon":       {RecoveryMatchLength, []string{recoverGUIDSermon}, false},
		"t-twins":        {RecoveryMatchLength, []string{recoverGUIDTwinA, recoverGUIDTwinB}, false},
		"t-nothing":      {"", []string{}, false},
		"t-sermon-older": {RecoveryMatchLength, []string{recoverGUIDSermon}, true},
		"t-no-length":    {"", []string{}, false},
	}
	if len(got) != len(want) {
		t.Fatalf("%d transcripts, want %d", len(got), len(want))
	}
	for i, entry := range got {
		if entry.AAITranscriptID != recoveryTestSummaries()[i].ID {
			t.Errorf("row %d is %s: the order changed", i, entry.AAITranscriptID)
		}
		guids := []string{}
		for _, candidate := range entry.Candidates {
			guids = append(guids, candidate.GUID)
		}
		have, _ := json.Marshal(row{entry.Match, guids, entry.Superseded})
		expect, _ := json.Marshal(want[entry.AAITranscriptID])
		if string(have) != string(expect) {
			t.Errorf("%s: %s, want %s", entry.AAITranscriptID, have, expect)
		}
	}

	if got[0].AudioDurationSeconds != 207 || got[0].Opening != "one two" || got[0].WordCount != 6 {
		t.Errorf("the transcript's own fields: %+v", got[0])
	}
	sermon := got[2].Candidates[0]
	if sermon.ResourceID != "res-sermon" || !sermon.HasTranscript || sermon.Title != "TT-Mon28Apr2025.mp4" || sermon.LengthSeconds != 9732 {
		t.Errorf("an imported video with a transcript: %+v", sermon)
	}
	if twin := got[3].Candidates[0]; twin.ResourceID != "res-twin-a" || twin.HasTranscript {
		t.Errorf("an imported video with no transcript: %+v", twin)
	}
	if test := got[0].Candidates[0]; test.ResourceID != "" || test.HasTranscript {
		t.Errorf("a video that is not imported: %+v", test)
	}

	// What Transcribe may use without asking: the newest transcript that matches this
	// video and no other.
	for guid, wantID := range map[string]string{
		recoverGUIDTest:   "t-test-new",
		recoverGUIDSermon: "t-sermon",
		recoverGUIDTwinA:  "", // its only match is ambiguous
		recoverGUIDTwinB:  "",
		recoverGUIDLonely: "",
	} {
		if id := availableTranscript(got, guid); id != wantID {
			t.Errorf("availableTranscript(%s) = %q, want %q", guid, id, wantID)
		}
	}
	if id := availableTranscript(got, "833876DF-0491-47E3-8A27-79B48B695E78"); id != "t-test-new" {
		t.Errorf("a guid in capitals: %q", id)
	}
}
