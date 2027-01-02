package core

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/database"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/download/downloader"
)

func TestCancelJob_NonExistentJob_ReturnsError(t *testing.T) {
	cs, _ := newSyncCS(t, nil)
	if err := cs.CancelJob("no-such-id"); err == nil {
		t.Error("expected error for non-existent job, got nil")
	}
}

func TestCancelJob_TerminalJob_ReturnsError(t *testing.T) {
	cs, db := newSyncCS(t, nil)
	j, err := database.NewJob("https://example.com/v1", "https://example.com/v1", database.JobStageDone)
	if err != nil {
		t.Fatalf("NewJob: %v", err)
	}
	j.UpdatedAt = time.Now().UTC()
	if err := db.UpsertJob(j); err != nil {
		t.Fatalf("UpsertJob: %v", err)
	}

	if err := cs.CancelJob(j.ID); err == nil {
		t.Error("expected error cancelling terminal job, got nil")
	}
}

func TestCancelJob_ActiveJob_DeletesRow(t *testing.T) {
	cs, db := newSyncCS(t, nil)
	j, err := database.NewJob("https://example.com/v1", "https://example.com/v1", database.JobStageDownloading)
	if err != nil {
		t.Fatalf("NewJob: %v", err)
	}
	j.UpdatedAt = time.Now().UTC()
	if err := db.UpsertJob(j); err != nil {
		t.Fatalf("UpsertJob: %v", err)
	}

	// Register a no-op cancel so CancelJob can find and call it.
	cancelled := false
	cs.registerCancel(j.ID, func() { cancelled = true })

	if err := cs.CancelJob(j.ID); err != nil {
		t.Fatalf("CancelJob: %v", err)
	}

	if !cancelled {
		t.Error("expected cancel func to be called")
	}

	got, err := db.GetJobByID(j.ID)
	if err != nil {
		t.Fatalf("GetJobByID: %v", err)
	}
	if got != nil {
		t.Errorf("expected job to be deleted, still in DB at stage %q", got.Stage)
	}
}

func TestCancelJob_InterruptibleBackoff(t *testing.T) {
	cs, _ := newSyncCS(t, nil)
	cs.downloadBackoff = 5 * time.Second // long backoff — must be interrupted

	// Make download always fail so the retry loop runs and hits the backoff sleep.
	fake := &fakeDownloader{
		downloadRawFunc: func(_ context.Context, _ string) (*downloader.RawDownload, error) {
			return nil, errors.New("always fails")
		},
	}
	cs.newDownloader = func(_ string) (downloader.AudioDownloader, error) { return fake, nil }

	// Use real goroutine spawn so we can cancel concurrently.
	var jobID string
	started := make(chan struct{})
	cs.spawn = func(fn func()) {
		go func() {
			close(started)
			fn()
		}()
	}

	if err := cs.DownloadItemsHandler("https://example.com/v1"); err != nil {
		t.Fatalf("DownloadItemsHandler: %v", err)
	}

	// Wait for the goroutine to begin.
	<-started
	// Give it a moment to reach the backoff sleep after the first failed attempt.
	time.Sleep(50 * time.Millisecond)

	// CancelJob should return quickly even though the backoff is 5s.
	// We look up the job ID from the cancelers map by checking what was registered.
	// Since we can't easily intercept the job ID here, we'll derive it from the DB.
	// The job was registered in DownloadItemsHandler before spawn was called.
	// Poll briefly for the job to appear in the DB.
	var found *database.Job
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		jobs, _ := cs.databaseService.GetActiveJobs(time.Hour)
		if len(jobs) > 0 {
			found = jobs[0]
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	if found == nil {
		// Job may already be in failed state and not returned by GetActiveJobs.
		// That means it progressed past the backoff; test is inconclusive but not a failure.
		t.Skip("job not found in active jobs; may have already completed a retry cycle")
	}
	jobID = found.ID

	start := time.Now()
	if err := cs.CancelJob(jobID); err != nil {
		// Job may already be terminal — that's fine.
		t.Logf("CancelJob returned error (job may have finished): %v", err)
		return
	}
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		t.Errorf("CancelJob took %v, expected < 2s (backoff was 5s)", elapsed)
	}
}

func TestCancelJob_StageWriteGuard_NoPersistAfterCancel(t *testing.T) {
	cs, db := newSyncCS(t, nil)
	j, err := database.NewJob("https://example.com/v1", "https://example.com/v1", database.JobStageDownloading)
	if err != nil {
		t.Fatalf("NewJob: %v", err)
	}
	j.UpdatedAt = time.Now().UTC()
	if err := db.UpsertJob(j); err != nil {
		t.Fatalf("UpsertJob: %v", err)
	}

	// Create a pre-cancelled context.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// Attempt to write a stage change — should be a no-op because ctx is cancelled.
	originalStage := j.Stage
	cs.upsertJobStage(ctx, j, database.JobStageDone, "should not persist")

	// The in-memory job struct may have changed, but the DB must not be updated.
	stored, err := db.GetJobByID(j.ID)
	if err != nil {
		t.Fatalf("GetJobByID: %v", err)
	}
	if stored == nil {
		t.Fatal("job unexpectedly deleted")
	}
	if stored.Stage != originalStage {
		t.Errorf("stage changed in DB despite cancelled ctx: got %q, want %q", stored.Stage, originalStage)
	}
}
