// Package videopipeline defines the durable job that carries one Bunny video through
// upload, encoding and transcription.
package videopipeline

import "time"

// Job stages. A job is "due" for the worker in every stage except encoded, done and error.
const (
	StageUploading    = "uploading"
	StageEncoding     = "encoding"
	StageEncoded      = "encoded"
	StageProbing      = "probing"
	StageSubmitting   = "submitting"
	StageTranscribing = "transcribing"
	StageFetching     = "fetching"
	StageDone         = "done"
	StageError        = "error"
)

// Job is one row of video_pipeline_jobs: the pipeline state of one bunny-video resource.
type Job struct {
	ID              string
	ResourceID      string
	BunnyGUID       string
	Stage           string
	AutoTranscribe  bool
	Attempts        int
	NextRunAt       time.Time
	AAITranscriptID string
	MediaURL        string
	// WebhookBase is the PUBLIC_GO_BACKEND sent by StoryKeep; empty means no AssemblyAI webhook.
	WebhookBase string
	LastError   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// IsRunning reports whether the job is in a transcription stage the worker is driving.
func (j *Job) IsRunning() bool {
	switch j.Stage {
	case StageProbing, StageSubmitting, StageTranscribing, StageFetching:
		return true
	}
	return false
}
