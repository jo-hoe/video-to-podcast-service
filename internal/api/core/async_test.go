package core

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/database"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/download/downloader"
	"github.com/jo-hoe/video-to-podcast-service/internal/shared/config"
)

// newSyncCS builds a CoreService suitable for unit testing the async pipeline:
//   - MockDatabase for asserting on job rows
//   - zero downloadBackoff so retry tests finish instantly
//   - spawn runs synchronously so the caller can assert final state right after the call
func newSyncCS(t *testing.T, media *config.Media) (*CoreService, *database.MockDatabase) {
	t.Helper()
	if media == nil {
		media = newTestMedia(true)
	}
	db := database.NewMockDatabase()
	cs := NewCoreService(db, t.TempDir(), nil, media, nil)
	cs.downloadBackoff = 0
	cs.spawn = func(fn func()) { fn() } // run inline — no goroutine
	return cs, db
}

func newTestMedia(allowPartial bool) *config.Media {
	return &config.Media{
		MaxParallelDownloads:  1,
		MaxParallelProcessing: 1,
		AllowPartialDownloads: allowPartial,
	}
}

// makeJob creates a queued placeholder job and upserts it into db.
func makeJob(t *testing.T, db *database.MockDatabase, url string) *database.Job {
	t.Helper()
	j, err := database.NewJob(url, url, database.JobStageQueued)
	if err != nil {
		t.Fatalf("NewJob: %v", err)
	}
	if err := db.UpsertJob(j); err != nil {
		t.Fatalf("UpsertJob: %v", err)
	}
	return j
}

// assertSingleJobStage asserts the DB contains exactly one job with the given stage
// and returns it.
func assertSingleJobStage(t *testing.T, db *database.MockDatabase, want database.JobStage) *database.Job {
	t.Helper()
	jobs, err := db.GetActiveJobs(time.Hour)
	if err != nil {
		t.Fatalf("GetActiveJobs: %v", err)
	}
	if len(jobs) != 1 {
		t.Fatalf("expected 1 job, got %d (stages: %v)", len(jobs), jobStages(jobs))
	}
	if jobs[0].Stage != want {
		t.Errorf("expected stage %q, got %q (error: %q)", want, jobs[0].Stage, jobs[0].ErrorMessage)
	}
	return jobs[0]
}

// assertAllJobStages asserts every job in db has one of the given stages.
func assertAllJobStages(t *testing.T, db *database.MockDatabase, want ...database.JobStage) []*database.Job {
	t.Helper()
	jobs, err := db.GetActiveJobs(time.Hour)
	if err != nil {
		t.Fatalf("GetActiveJobs: %v", err)
	}
	for _, j := range jobs {
		if !slices.Contains(want, j.Stage) {
			t.Errorf("unexpected stage %q (id=%s url=%s err=%q)", j.Stage, j.ID, j.VideoURL, j.ErrorMessage)
		}
	}
	return jobs
}

func jobStages(jobs []*database.Job) []database.JobStage {
	out := make([]database.JobStage, len(jobs))
	for i, j := range jobs {
		out[i] = j.Stage
	}
	return out
}

// --- runAsyncPipeline scenarios ---

func TestAsyncPipeline_SingleVideo_ReachesTerminalStage(t *testing.T) {
	// processRawDownload will fail at database.NewPodcastItem (fake file path has no
	// metadata), so the job ends up "failed" rather than "done". That is acceptable
	// for a unit test; the integration test covers the "done" path end-to-end.
	cs, db := newSyncCS(t, nil)
	fake := &fakeDownloader{}
	url := "https://example.com/v1"
	job := makeJob(t, db, url)

	cs.runAsyncPipeline(url, job, fake)

	j := assertSingleJobStage(t, db, database.JobStageFailed)
	if j.ID != job.ID {
		t.Errorf("expected same job ID, got %s", j.ID)
	}
}

func TestAsyncPipeline_ListURLsError_JobFailed(t *testing.T) {
	cs, db := newSyncCS(t, nil)
	fake := &fakeDownloader{
		listURLsFunc: func(_ string) ([]string, error) {
			return nil, errors.New("resolution failed")
		},
	}
	url := "https://example.com/v1"
	job := makeJob(t, db, url)

	cs.runAsyncPipeline(url, job, fake)

	j := assertSingleJobStage(t, db, database.JobStageFailed)
	if j.ErrorMessage == "" {
		t.Error("expected non-empty error message")
	}
}

func TestAsyncPipeline_EmptyURLList_JobFailed(t *testing.T) {
	cs, db := newSyncCS(t, nil)
	fake := &fakeDownloader{
		listURLsFunc: func(_ string) ([]string, error) { return nil, nil },
	}
	url := "https://example.com/v1"
	job := makeJob(t, db, url)

	cs.runAsyncPipeline(url, job, fake)

	assertSingleJobStage(t, db, database.JobStageFailed)
}

func TestAsyncPipeline_LiveVideo_JobSkipped(t *testing.T) {
	cs, db := newSyncCS(t, nil)
	fake := &fakeDownloader{
		checkAvailabilityFunc: func(_ string) error { return downloader.ErrVideoLive },
	}
	url := "https://example.com/live"
	job := makeJob(t, db, url)

	cs.runAsyncPipeline(url, job, fake)

	j := assertSingleJobStage(t, db, database.JobStageSkipped)
	if j.ErrorMessage != "video is currently live" {
		t.Errorf("expected live message, got %q", j.ErrorMessage)
	}
}

func TestAsyncPipeline_UnavailableVideo_JobSkipped(t *testing.T) {
	cs, db := newSyncCS(t, nil)
	fake := &fakeDownloader{
		checkAvailabilityFunc: func(_ string) error { return errors.New("video unavailable") },
	}
	url := "https://example.com/v1"
	job := makeJob(t, db, url)

	cs.runAsyncPipeline(url, job, fake)

	j := assertSingleJobStage(t, db, database.JobStageSkipped)
	if j.ErrorMessage == "" {
		t.Error("expected non-empty skip message")
	}
}

func TestAsyncPipeline_Playlist_CreatesPerVideoJobs(t *testing.T) {
	cs, db := newSyncCS(t, nil)
	const n = 3
	fake := &fakeDownloader{
		listURLsFunc: func(u string) ([]string, error) {
			urls := make([]string, n)
			for i := range urls {
				urls[i] = fmt.Sprintf("%s/video%d", u, i)
			}
			return urls, nil
		},
	}
	parentURL := "https://example.com/playlist"
	placeholder := makeJob(t, db, parentURL)

	cs.runAsyncPipeline(parentURL, placeholder, fake)

	// Placeholder should be retired (stage=done) — done jobs are excluded from GetActiveJobs.
	if placeholder.Stage != database.JobStageDone {
		t.Errorf("expected placeholder stage done, got %q", placeholder.Stage)
	}

	// GetActiveJobs excludes done, so we see only the n per-video jobs (failed — no real file).
	jobs, err := db.GetActiveJobs(time.Hour)
	if err != nil {
		t.Fatalf("GetActiveJobs: %v", err)
	}
	if len(jobs) != n {
		t.Errorf("expected %d per-video jobs, got %d (stages: %v)", n, len(jobs), jobStages(jobs))
	}
	assertAllJobStages(t, db, database.JobStageDone, database.JobStageFailed)
}

func TestAsyncPipeline_PartialUnavailable_AllowPartial_ContinuesPipeline(t *testing.T) {
	cs, db := newSyncCS(t, newTestMedia(true))
	callCount := 0
	fake := &fakeDownloader{
		listURLsFunc: func(u string) ([]string, error) {
			return []string{u + "/a", u + "/b"}, nil
		},
		checkAvailabilityFunc: func(_ string) error {
			callCount++
			if callCount == 1 {
				return errors.New("first video unavailable")
			}
			return nil
		},
	}
	url := "https://example.com/v1"
	job := makeJob(t, db, url)

	cs.runAsyncPipeline(url, job, fake)

	jobs, err := db.GetActiveJobs(time.Hour)
	if err != nil {
		t.Fatalf("GetActiveJobs: %v", err)
	}
	skipped := 0
	for _, j := range jobs {
		if j.Stage == database.JobStageSkipped {
			skipped++
		}
	}
	if skipped != 1 {
		t.Errorf("expected 1 skipped job, got %d (stages: %v)", skipped, jobStages(jobs))
	}
}

func TestAsyncPipeline_PartialUnavailable_DisallowPartial_AllFailed(t *testing.T) {
	cs, db := newSyncCS(t, newTestMedia(false))
	firstCall := true
	fake := &fakeDownloader{
		listURLsFunc: func(u string) ([]string, error) {
			return []string{u + "/a", u + "/b"}, nil
		},
		checkAvailabilityFunc: func(_ string) error {
			if firstCall {
				firstCall = false
				return errors.New("first unavailable")
			}
			return nil
		},
	}
	url := "https://example.com/v1"
	job := makeJob(t, db, url)

	cs.runAsyncPipeline(url, job, fake)

	// When partial downloads are disallowed, the available video is marked failed.
	// The skipped video stays skipped, and the playlist placeholder is retired (done).
	assertAllJobStages(t, db,
		database.JobStageSkipped,  // unavailable video
		database.JobStageFailed,   // available video denied by partial-download policy
		database.JobStageDone,     // placeholder retired when playlist expanded
	)
	// At least one job must be failed (the available one that was denied).
	jobs, _ := db.GetActiveJobs(time.Hour)
	failedCount := 0
	for _, j := range jobs {
		if j.Stage == database.JobStageFailed {
			failedCount++
		}
	}
	if failedCount == 0 {
		t.Error("expected at least one failed job when partial downloads are disallowed")
	}
}

func TestAsyncPipeline_DownloadRetryExhaustion_JobFailed(t *testing.T) {
	cs, db := newSyncCS(t, nil)
	attempts := 0
	fake := &fakeDownloader{
		downloadRawFunc: func(_ string) (*downloader.RawDownload, error) {
			attempts++
			return nil, errors.New("network error")
		},
	}
	url := "https://example.com/v1"
	job := makeJob(t, db, url)

	cs.runAsyncPipeline(url, job, fake)

	j := assertSingleJobStage(t, db, database.JobStageFailed)
	if j.ErrorMessage == "" {
		t.Error("expected failure message after retry exhaustion")
	}
	const maxAttempts = 4
	if attempts != maxAttempts {
		t.Errorf("expected %d download attempts, got %d", maxAttempts, attempts)
	}
}

// --- expandJobs ---

func TestExpandJobs_SingleURL_ReusesPlaceholder(t *testing.T) {
	cs, db := newSyncCS(t, nil)
	url := "https://example.com/v1"
	placeholder := makeJob(t, db, url)
	originalID := placeholder.ID

	jobs := cs.expandJobs(url, placeholder, []string{url})

	if len(jobs) != 1 {
		t.Fatalf("expected 1 job, got %d", len(jobs))
	}
	if jobs[0].ID != originalID {
		t.Error("expected placeholder job to be reused for single URL")
	}
	if jobs[0].VideoURL != url {
		t.Errorf("expected VideoURL=%q, got %q", url, jobs[0].VideoURL)
	}
}

func TestExpandJobs_MultiURL_CreatesPerVideoJobs(t *testing.T) {
	cs, db := newSyncCS(t, nil)
	parentURL := "https://example.com/playlist"
	placeholder := makeJob(t, db, parentURL)
	videoURLs := []string{
		"https://example.com/playlist/v1",
		"https://example.com/playlist/v2",
		"https://example.com/playlist/v3",
	}

	jobs := cs.expandJobs(parentURL, placeholder, videoURLs)

	if len(jobs) != len(videoURLs) {
		t.Fatalf("expected %d jobs, got %d", len(videoURLs), len(jobs))
	}
	// Placeholder should be retired (stage=done).
	if placeholder.Stage != database.JobStageDone {
		t.Errorf("expected placeholder stage done, got %q", placeholder.Stage)
	}
	// Each job should have the correct VideoURL and a unique ID.
	seen := map[string]bool{}
	for i, j := range jobs {
		if j == nil {
			t.Fatalf("jobs[%d] is nil", i)
		}
		if j.VideoURL != videoURLs[i] {
			t.Errorf("jobs[%d].VideoURL = %q, want %q", i, j.VideoURL, videoURLs[i])
		}
		if seen[j.ID] {
			t.Errorf("duplicate job ID: %s", j.ID)
		}
		seen[j.ID] = true
	}
}

// --- DownloadItemsHandler (factory seam + spawn) ---

func TestDownloadItemsHandler_UnsupportedURL_ReturnsError(t *testing.T) {
	cs, db := newSyncCS(t, nil)
	cs.newDownloader = func(_ string) (downloader.AudioDownloader, error) {
		return nil, errors.New("not supported")
	}

	err := cs.DownloadItemsHandler("https://unsupported.example.com/v1")
	if err == nil {
		t.Fatal("expected error for unsupported URL")
	}
	// No job should have been created.
	jobs, _ := db.GetActiveJobs(time.Hour)
	if len(jobs) != 0 {
		t.Errorf("expected no jobs, got %d", len(jobs))
	}
}

func TestDownloadItemsHandler_SupportedURL_QueuedJobPersistedImmediately(t *testing.T) {
	// spawn is synchronous, so by the time DownloadItemsHandler returns the
	// pipeline has also completed. We assert a job exists and is in a terminal stage.
	cs, db := newSyncCS(t, nil)
	fake := &fakeDownloader{}
	cs.newDownloader = func(_ string) (downloader.AudioDownloader, error) { return fake, nil }

	if err := cs.DownloadItemsHandler("https://example.com/v1"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	jobs, _ := db.GetActiveJobs(time.Hour)
	if len(jobs) == 0 {
		t.Fatal("expected at least one job after DownloadItemsHandler")
	}
	// All jobs should be in a terminal stage (spawn ran inline).
	assertAllJobStages(t, db, database.JobStageDone, database.JobStageFailed, database.JobStageSkipped)
}

// --- synctest: exercise the real goroutine spawn deterministically ---

func TestDownloadItemsHandler_GoroutineCompletesCleanly(t *testing.T) {
	// Use synctest.Test to run the real `go` spawn under a fake clock.
	// synctest.Wait() drains all goroutines before we assert.
	// The fakeDownloader must NOT call time.Sleep (that would stall the bubble);
	// we override downloadRawFunc to return immediately without sleeping.
	synctest.Test(t, func(t *testing.T) {
		db := database.NewMockDatabase()
		cs := NewCoreService(db, t.TempDir(), nil, newTestMedia(true), nil)
		cs.downloadBackoff = 0
		fake := &fakeDownloader{
			// No sleep — the default DownloadRaw sleeps 20ms which would stall the
			// synctest fake clock. Return immediately with a fake raw download.
			downloadRawFunc: func(url string) (*downloader.RawDownload, error) {
				return &downloader.RawDownload{
					FilePath:  "fake-" + url + ".mp3",
					TempDir:   "fake-tmp-" + url,
					SourceURL: url,
				}, nil
			},
		}
		cs.newDownloader = func(_ string) (downloader.AudioDownloader, error) { return fake, nil }

		if err := cs.DownloadItemsHandler("https://example.com/synctest"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		// Wait for all goroutines in the bubble to settle.
		synctest.Wait()

		jobs, _ := db.GetActiveJobs(time.Hour)
		if len(jobs) == 0 {
			t.Fatal("expected at least one job after pipeline completes")
		}
		for _, j := range jobs {
			if j.Stage == database.JobStageQueued || j.Stage == database.JobStageChecking ||
				j.Stage == database.JobStageDownloading || j.Stage == database.JobStageProcessing {
				t.Errorf("job %s still in non-terminal stage %q after synctest.Wait()", j.ID, j.Stage)
			}
		}
	})
}
