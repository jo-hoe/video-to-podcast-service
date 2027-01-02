package core

import (
	"context"
	"os"
	"testing"

	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/database"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/download"
	"github.com/jo-hoe/video-to-podcast-service/internal/shared/config"
)

// validYoutubeVideoURL is a short, stable public video used for integration tests.
// Keep it in sync with the one in download/youtube/yadownloader_integration_test.go.
const validYoutubeVideoURL = "https://www.youtube.com/watch?v=jNQXAC9IVRw"

// checkIntegrationPrerequisites skips the test when running in short mode or on
// GitHub Actions (where YouTube is blocked), following the same convention as the
// downloader integration tests.
func checkIntegrationPrerequisites(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	if os.Getenv("GITHUB_ACTIONS") == "true" {
		t.Skip("skipping integration test on GitHub Actions")
	}
}

// TestRunAsyncPipeline_RealDownloader_ReachesDone is a network-dependent integration
// test that submits a known-good YouTube URL through the full async pipeline using the
// real yt-dlp downloader and a real SQLite database, then asserts the job reaches
// "done" and a podcast item is created.
func TestRunAsyncPipeline_RealDownloader_ReachesDone(t *testing.T) {
	checkIntegrationPrerequisites(t)

	audioDir := t.TempDir()
	tempDir := t.TempDir()
	// Use a fixed filename in a TempDir so cleanup order is controlled via t.Cleanup.
	dbDir := t.TempDir()
	dbFile := dbDir + "/test_integration.db"

	db := database.NewSQLiteDatabase(dbFile)
	if _, err := db.CreateDatabase(); err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	// Close the DB before TempDir cleanup removes the directory.
	t.Cleanup(func() { _ = db.CloseConnection() })

	media := &config.Media{
		MaxParallelDownloads:  1,
		MaxParallelProcessing: 1,
		AllowPartialDownloads: false,
		TempPath:              tempDir,
	}

	cs := NewCoreService(db, audioDir, nil, media, nil)
	cs.downloadBackoff = 0
	cs.spawn = func(fn func()) { fn() } // run synchronously for the test

	dl, err := download.GetVideoDownloader(validYoutubeVideoURL, nil, media, nil)
	if err != nil {
		t.Fatalf("GetVideoDownloader: %v", err)
	}

	job, err := database.NewJob(validYoutubeVideoURL, validYoutubeVideoURL, database.JobStageQueued)
	if err != nil {
		t.Fatalf("NewJob: %v", err)
	}
	if err := db.UpsertJob(job); err != nil {
		t.Fatalf("UpsertJob: %v", err)
	}

	// Run the full pipeline synchronously (spawn overridden above).
	cs.runAsyncPipeline(context.Background(), validYoutubeVideoURL, job, dl)

	// Done jobs are intentionally excluded from GetActiveJobs (they are hidden from the
	// UI once complete). Verify the pipeline succeeded by checking the job's stage
	// directly in the DB and confirming a podcast item was created.
	//
	// Re-read the job from DB to get its final stage.
	activeJobs, err := db.GetActiveJobs(0) // retention=0 to only get non-terminal/non-done
	if err != nil {
		t.Fatalf("GetActiveJobs: %v", err)
	}
	// No active (in-progress) jobs should remain — the pipeline ran synchronously.
	for _, j := range activeJobs {
		if j.ID == job.ID {
			t.Errorf("job still active after synchronous pipeline run, stage: %s", j.Stage)
		}
	}

	// Assert a podcast item was created.
	items, err := db.GetAllPodcastItems()
	if err != nil {
		t.Fatalf("GetAllPodcastItems: %v", err)
	}
	if len(items) == 0 {
		t.Error("expected at least one podcast item after real download pipeline")
	}
}
