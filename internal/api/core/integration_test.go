package core

import (
	"os"
	"testing"
	"time"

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
	cs.runAsyncPipeline(validYoutubeVideoURL, job, dl)

	// Assert the job reached "done".
	jobs, err := db.GetActiveJobs(time.Hour)
	if err != nil {
		t.Fatalf("GetActiveJobs: %v", err)
	}
	if len(jobs) == 0 {
		t.Fatal("no jobs found after pipeline")
	}
	done := false
	for _, j := range jobs {
		if j.Stage == database.JobStageDone {
			done = true
			if j.Title == "" {
				t.Error("expected job title to be populated after done")
			}
		}
	}
	if !done {
		stages := jobStages(jobs)
		t.Errorf("expected at least one job in 'done' stage, got: %v", stages)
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
