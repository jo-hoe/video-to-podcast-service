package database

import (
	"crypto/rand"
	"fmt"
	"time"
)

// JobStage represents the lifecycle stage of a single download job.
type JobStage string

const (
	// JobStageQueued means the URL has been accepted but resolution has not started.
	JobStageQueued JobStage = "queued"
	// JobStageChecking means the URL is being resolved and its availability verified.
	JobStageChecking JobStage = "checking"
	// JobStageDownloading means yt-dlp is downloading the audio.
	JobStageDownloading JobStage = "downloading"
	// JobStageProcessing means the raw download is being finalized and inserted into the DB.
	JobStageProcessing JobStage = "processing"
	// JobStageDone means the podcast item has been created successfully.
	JobStageDone JobStage = "done"
	// JobStageFailed means the job encountered an unrecoverable error.
	JobStageFailed JobStage = "failed"
	// JobStageSkipped means the video was live or otherwise unavailable and will not be downloaded.
	JobStageSkipped JobStage = "skipped"
)

// terminalJobStages holds all stages that represent a finished (non-retryable) job.
var terminalJobStages = []JobStage{JobStageDone, JobStageFailed, JobStageSkipped}

// activeJobStages holds all stages that represent an in-progress job.
var activeJobStages = []JobStage{JobStageQueued, JobStageChecking, JobStageDownloading, JobStageProcessing}

// Job tracks the progress of a single video URL through the download pipeline.
type Job struct {
	// ID is a randomly generated UUID for this job.
	ID string
	// ParentURL is the originally submitted URL (may be a playlist).
	ParentURL string
	// VideoURL is the resolved individual video URL.
	VideoURL string
	// Title is filled in once the metadata is known (best-effort).
	Title string
	// Stage is the current lifecycle stage.
	Stage JobStage
	// ErrorMessage holds the failure reason for failed or skipped jobs.
	ErrorMessage string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// NewJob creates a Job with a random UUID and the given initial values.
func NewJob(parentURL, videoURL string, stage JobStage) (*Job, error) {
	id, err := randomUUID()
	if err != nil {
		return nil, fmt.Errorf("generating job id: %w", err)
	}
	now := time.Now().UTC()
	return &Job{
		ID:        id,
		ParentURL: parentURL,
		VideoURL:  videoURL,
		Stage:     stage,
		CreatedAt: now,
		UpdatedAt: now,
	}, nil
}

// randomUUID generates a random UUID (v4) using crypto/rand.
func randomUUID() (string, error) {
	var uuid [16]byte
	if _, err := rand.Read(uuid[:]); err != nil {
		return "", fmt.Errorf("reading random bytes: %w", err)
	}
	uuid[6] = (uuid[6] & 0x0f) | 0x40 // version 4
	uuid[8] = (uuid[8] & 0x3f) | 0x80 // variant bits
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		uuid[0:4],
		uuid[4:6],
		uuid[6:8],
		uuid[8:10],
		uuid[10:16],
	), nil
}
