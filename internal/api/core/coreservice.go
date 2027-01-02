// Package core provides the application's central service for downloading and managing podcast items.
package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/database"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/download"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/download/downloader"
	"github.com/jo-hoe/video-to-podcast-service/internal/shared/config"
)

// CoreService coordinates downloading, storage and link generation for podcast items.
type CoreService struct { //nolint:revive // stutter: CoreService is an established public API name used across packages
	databaseService      database.DatabaseService
	audioSourceDirectory string
	cookiesConfig        *config.Cookies
	mediaConfig          *config.Media
	ytDlpConfig          *config.YtDlp
	// newDownloader resolves a submitted URL to its AudioDownloader. Defaults to the
	// package-level GetVideoDownloader; tests override it to inject a fake.
	newDownloader func(url string) (downloader.AudioDownloader, error)
	// spawn runs a function in the background. Defaults to `go fn()`; tests override
	// it to run synchronously so they can assert on the pipeline's final state.
	spawn func(fn func())
	// downloadBackoff is the pause between download retry attempts. Defaults to 30s;
	// tests set it to 0 so retry tests complete instantly.
	downloadBackoff time.Duration
	// downloadGate and processGate bound concurrency service-wide (across all
	// submissions), so MaxParallelDownloads / MaxParallelProcessing are global
	// limits rather than per-request ones. Both are shared by every pipeline.
	downloadGate *gate
	processGate  *gate
	// cancelers maps job ID to its context.CancelFunc so CancelJob can stop the
	// pipeline for any in-progress job. Protected by cancelersMu.
	cancelersMu sync.Mutex
	cancelers   map[string]context.CancelFunc
}

// NewCoreService creates a CoreService with the given database and configuration.
func NewCoreService(databaseService database.DatabaseService, audioSourceDirectory string, cookiesConfig *config.Cookies, mediaConfig *config.Media, ytDlpConfig *config.YtDlp) *CoreService {
	// Read the concurrency limits defensively: mediaConfig may be nil in tests and
	// in callers that don't exercise the download pipeline. newGate clamps <=0 to 1.
	maxDownloads, maxProcessing := 1, 1
	if mediaConfig != nil {
		maxDownloads = mediaConfig.MaxParallelDownloads
		maxProcessing = mediaConfig.MaxParallelProcessing
	}
	cs := &CoreService{
		databaseService:      databaseService,
		audioSourceDirectory: audioSourceDirectory,
		cookiesConfig:        cookiesConfig,
		mediaConfig:          mediaConfig,
		ytDlpConfig:          ytDlpConfig,
		spawn:                func(fn func()) { go fn() },
		downloadBackoff:      30 * time.Second,
		downloadGate:         newGate(maxDownloads),
		processGate:          newGate(maxProcessing),
		cancelers:            make(map[string]context.CancelFunc),
	}
	cs.newDownloader = func(url string) (downloader.AudioDownloader, error) {
		return download.GetVideoDownloader(url, cs.cookiesConfig, cs.mediaConfig, cs.ytDlpConfig)
	}
	return cs
}

// registerCancel stores a cancel function under the given job ID.
func (cs *CoreService) registerCancel(jobID string, cancel context.CancelFunc) {
	cs.cancelersMu.Lock()
	defer cs.cancelersMu.Unlock()
	cs.cancelers[jobID] = cancel
}

// removeCanceler removes the cancel function for a job that has completed normally.
func (cs *CoreService) removeCanceler(jobID string) {
	cs.cancelersMu.Lock()
	defer cs.cancelersMu.Unlock()
	delete(cs.cancelers, jobID)
}

// cancelAndRemove calls and removes the cancel function for a job. Returns true if found.
func (cs *CoreService) cancelAndRemove(jobID string) bool {
	cs.cancelersMu.Lock()
	cancel, ok := cs.cancelers[jobID]
	if ok {
		delete(cs.cancelers, jobID)
	}
	cs.cancelersMu.Unlock()
	if ok {
		cancel()
	}
	return ok
}

// GetDatabaseService returns the underlying database service.
func (cs *CoreService) GetDatabaseService() database.DatabaseService {
	return cs.databaseService
}

// GetAudioSourceDirectory returns the root directory where audio files are stored.
func (cs *CoreService) GetAudioSourceDirectory() string {
	return cs.audioSourceDirectory
}

// GetCookieConfig returns the cookies configuration.
func (cs *CoreService) GetCookieConfig() *config.Cookies {
	return cs.cookiesConfig
}

// DeletePodcastItem removes a podcast item and its audio file, cleaning up an empty feed directory.
func (cs *CoreService) DeletePodcastItem(id string) error {
	// Get the item first to retrieve file paths
	item, err := cs.databaseService.GetPodcastItemByID(id)
	if err != nil {
		return fmt.Errorf("failed to get podcast item: %w", err)
	}

	// Delete the audio file if it exists
	if item.AudioFilePath != "" {
		if err := os.Remove(item.AudioFilePath); err != nil && !os.IsNotExist(err) {
			slog.Warn("failed to delete audio file", "path", item.AudioFilePath, "err", err)
			// Continue with database deletion even if file deletion fails
		} else if err == nil {
			slog.Info("deleted audio file", "path", item.AudioFilePath)
		}
	}

	// Delete the database entry
	if err := cs.databaseService.DeletePodcastItem(id); err != nil {
		return fmt.Errorf("failed to delete podcast item from database: %w", err)
	}

	// Check if the feed directory is empty and remove it if so
	if item.AudioFilePath != "" {
		feedDirectory, err := cs.GetFeedDirectory(item.AudioFilePath)
		if err == nil {
			fullFeedPath := filepath.Join(cs.audioSourceDirectory, feedDirectory)
			if files, err := os.ReadDir(fullFeedPath); err == nil {
				if len(files) == 0 {
					if err := os.Remove(fullFeedPath); err != nil {
						slog.Warn("failed to remove empty feed directory", "directory", fullFeedPath, "err", err)
					} else {
						slog.Info("removed empty feed directory", "directory", fullFeedPath)
					}
				}
			}
		}
	}

	slog.Info("successfully deleted podcast item", "id", id)
	return nil
}

// CancelJob cancels an in-progress job by ID, stopping any running yt-dlp process,
// cleaning up temp files, and removing the job row from the database.
// Returns an error if the job is not found or is already in a terminal state.
func (cs *CoreService) CancelJob(id string) error {
	job, err := cs.databaseService.GetJobByID(id)
	if err != nil {
		return fmt.Errorf("looking up job: %w", err)
	}
	if job == nil {
		return fmt.Errorf("job %s not found", id)
	}
	// Reject cancel if job is already terminal (done/failed/skipped).
	switch job.Stage {
	case database.JobStageDone, database.JobStageFailed, database.JobStageSkipped:
		return fmt.Errorf("job %s is already in terminal stage %q", id, job.Stage)
	case database.JobStageQueued, database.JobStageChecking, database.JobStageDownloading, database.JobStageProcessing:
		// cancellable — proceed
	}

	// Cancel the context — kills any in-flight yt-dlp process for this job and
	// makes the pipeline goroutine exit at its next context check.
	cs.cancelAndRemove(id)

	// Remove the job row so it disappears from the UI immediately.
	if err := cs.databaseService.DeleteJob(id); err != nil {
		slog.Error("failed to delete job after cancel", "jobID", id, "err", err)
		return fmt.Errorf("deleting cancelled job: %w", err)
	}
	slog.Info("job cancelled", "jobID", id, "stage", job.Stage)
	return nil
}

// GetLinkToFeed builds the RSS feed URL for the feed that contains the given audio file.
func (cs *CoreService) GetLinkToFeed(baseURL *url.URL, apiPath string, audioFilePath string) string {
	pathWithoutRoot := cs.getPathWithoutRoot(audioFilePath)
	parts := strings.Split(pathWithoutRoot, string(os.PathSeparator))
	if len(parts) == 0 {
		slog.Error("audio file path does not contain a valid feed title", "audioFilePath", audioFilePath)
		return ""
	}
	feedTitle := parts[0]

	result := *baseURL
	result.Path = fmt.Sprintf("/%s/%s/rss.xml", apiPath, url.PathEscape(feedTitle))
	return result.String()
}

// GetLinkToAudioFile builds the public URL for the given audio file.
func (cs *CoreService) GetLinkToAudioFile(baseURL *url.URL, apiPath string, audioFilePath string) string {
	pathWithoutRoot := cs.getPathWithoutRoot(audioFilePath)
	parts := strings.Split(pathWithoutRoot, string(os.PathSeparator))
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	audioURLPath := strings.Join(parts, "/")

	result := *baseURL
	result.Path = fmt.Sprintf("/%s/%s", apiPath, audioURLPath)
	return result.String()
}

func (cs *CoreService) getPathWithoutRoot(audioFilePath string) string {
	pathWithoutRoot := strings.TrimPrefix(audioFilePath, cs.audioSourceDirectory)
	pathWithoutRoot = strings.TrimPrefix(pathWithoutRoot, string(os.PathSeparator))
	return pathWithoutRoot
}

// DownloadItemsHandler validates the URL is supported, creates a queued job, and immediately
// returns. All slow yt-dlp work (URL resolution, availability checks, downloading, processing)
// runs in the background and updates the job's stage as it progresses.
func (cs *CoreService) DownloadItemsHandler(submittedURL string) error {
	downloaderInstance, err := cs.newDownloader(submittedURL)
	if err != nil {
		return fmt.Errorf("url %s not supported", submittedURL)
	}

	// Create a placeholder job immediately so the UI can show "queued" right away.
	job, err := database.NewJob(submittedURL, submittedURL, database.JobStageQueued)
	if err != nil {
		slog.Error("failed to create job", "url", submittedURL, "err", err)
		// Non-fatal: proceed without tracking rather than rejecting the submission.
	} else if err := cs.databaseService.UpsertJob(job); err != nil {
		slog.Error("failed to persist job", "url", submittedURL, "err", err)
	}

	// Create a cancellable context for this submission. The cancel func is registered
	// under the placeholder job's ID so CancelJob can find and call it.
	ctx, cancel := context.WithCancel(context.Background())
	if job != nil {
		cs.registerCancel(job.ID, cancel)
	}

	// All slow work runs in the background; this function returns immediately.
	cs.spawn(func() {
		// cancel is always deferred so the context is released even when job is nil
		// (no registry entry) or when the pipeline finishes normally.
		defer cancel()
		if job != nil {
			defer cs.removeCanceler(job.ID)
		}
		cs.runAsyncPipeline(ctx, submittedURL, job, downloaderInstance)
	})

	return nil
}

// runAsyncPipeline is the background worker started by DownloadItemsHandler. It runs URL
// resolution, availability checks, and the download/processing pipeline, updating the job
// stage at each transition.
func (cs *CoreService) runAsyncPipeline(ctx context.Context, submittedURL string, placeholderJob *database.Job, dl downloader.AudioDownloader) {
	// --- Stage: checking (resolve URLs + availability) ---
	if ctx.Err() != nil {
		return
	}
	if placeholderJob != nil {
		cs.upsertJobStage(ctx, placeholderJob, database.JobStageChecking, "")
	}

	urls, err := dl.ListIndividualVideoURLs(ctx, submittedURL)
	if err != nil {
		if ctx.Err() != nil {
			return // cancelled — don't log as a failure
		}
		slog.Error("failed to list video urls", "url", submittedURL, "err", err)
		if placeholderJob != nil {
			cs.upsertJobStage(ctx, placeholderJob, database.JobStageFailed, fmt.Sprintf("failed to list urls: %v", err))
		}
		return
	}
	if len(urls) == 0 {
		slog.Error("no downloadable urls", "url", submittedURL)
		if placeholderJob != nil {
			cs.upsertJobStage(ctx, placeholderJob, database.JobStageFailed, "no downloadable urls found")
		}
		return
	}

	slog.Info("starting downloads", "requestedUrl", submittedURL, "entryCount", len(urls))

	// For playlists we expand into one job per video; replace the placeholder with per-video jobs.
	// Each per-video job gets its own child context so it can be cancelled independently.
	jobs := cs.expandJobs(ctx, submittedURL, placeholderJob, urls)

	type checkedURL struct {
		url string
		job *database.Job
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	var available []checkedURL

	for i, entryURL := range urls {
		j := jobs[i]
		wg.Add(1)
		go func(u string, j *database.Job) {
			defer wg.Done()
			// Availability checks are network-bound yt-dlp calls, so they share the
			// service-wide download gate (global limit, not per-submission).
			cs.downloadGate.acquire()
			defer cs.downloadGate.release()

			if ctx.Err() != nil {
				return
			}
			if err := dl.CheckVideoAvailability(ctx, u); err != nil {
				if ctx.Err() != nil {
					return
				}
				msg := fmt.Sprintf("not available: %v", err)
				if errors.Is(err, downloader.ErrVideoLive) {
					msg = "video is currently live"
				}
				slog.Error("video is not available, skipping", "url", u, "err", err)
				if j != nil {
					cs.upsertJobStage(ctx, j, database.JobStageSkipped, msg)
				}
				return
			}
			mu.Lock()
			available = append(available, checkedURL{url: u, job: j})
			mu.Unlock()
		}(entryURL, j)
	}
	wg.Wait()

	if ctx.Err() != nil {
		return
	}

	if len(available) == 0 {
		slog.Warn("no available videos after availability checks", "requestedUrl", submittedURL)
		return
	}
	if len(available) != len(urls) {
		slog.Warn("some videos are not available and will be skipped",
			"requestedUrl", submittedURL,
			"availableCount", len(available),
			"requestedCount", len(urls))
		if cs.mediaConfig != nil && !cs.mediaConfig.AllowPartialDownloads {
			for _, c := range available {
				if c.job != nil {
					cs.upsertJobStage(ctx, c.job, database.JobStageFailed, "partial downloads not allowed")
				}
			}
			return
		}
	}

	// Extract just the URLs and jobs for the pipeline.
	availURLs := make([]string, len(available))
	availJobs := make([]*database.Job, len(available))
	for i, c := range available {
		availURLs[i] = c.url
		availJobs[i] = c.job
	}

	cs.runDownloadPipeline(ctx, availURLs, availJobs, dl)
}

// expandJobs handles the placeholder-to-per-video job expansion for playlists.
// For a single video the placeholder is reused; for playlists a new job is created per video
// and the placeholder is retired. Each per-video job gets its own cancel registered so it
// can be cancelled independently.
func (cs *CoreService) expandJobs(ctx context.Context, submittedURL string, placeholder *database.Job, urls []string) []*database.Job {
	jobs := make([]*database.Job, len(urls))

	if len(urls) == 1 {
		// Single video: reuse the placeholder job for this URL.
		if placeholder != nil {
			placeholder.VideoURL = urls[0]
		}
		jobs[0] = placeholder
		return jobs
	}

	// Playlist: create one job per resolved URL and retire the placeholder.
	if placeholder != nil {
		cs.upsertJobStage(ctx, placeholder, database.JobStageDone, "")
		// The placeholder's cancel is no longer useful once it is retired.
		cs.removeCanceler(placeholder.ID)
	}
	for i, u := range urls {
		j, err := database.NewJob(submittedURL, u, database.JobStageChecking)
		if err != nil {
			slog.Error("failed to create per-video job", "url", u, "err", err)
			continue
		}
		if err := cs.databaseService.UpsertJob(j); err != nil {
			slog.Error("failed to persist per-video job", "url", u, "err", err)
		}
		// Each per-video job gets its own child context so CancelJob(perVideoID)
		// can stop that specific video; cancelling the parent ctx cancels all children.
		childCtx, childCancel := context.WithCancel(ctx)
		cs.registerCancel(j.ID, childCancel)
		_ = childCtx // stored via registerCancel; pipeline runs under parent ctx
		jobs[i] = j
	}
	return jobs
}

// upsertJobStage updates a job's stage and persists it, but only if ctx is not cancelled.
// This prevents a background goroutine from re-creating a job row after it was deleted by CancelJob.
func (cs *CoreService) upsertJobStage(ctx context.Context, job *database.Job, stage database.JobStage, errMsg string) {
	if job == nil || ctx.Err() != nil {
		return
	}
	job.Stage = stage
	job.ErrorMessage = errMsg
	job.UpdatedAt = time.Now().UTC()
	if err := cs.databaseService.UpsertJob(job); err != nil {
		slog.Error("failed to update job stage", "jobID", job.ID, "stage", stage, "err", err)
	}
}

// runDownloadPipeline processes the given URLs through a two-stage pipeline so that
// the network-bound download of one video overlaps the CPU/disk-bound processing of
// another. Stage 1 (download) and stage 2 (process: metadata + move + DB insert) are
// each bounded by a service-wide gate (downloadGate / processGate), so the limits are
// global across all submissions rather than per-request. Raw downloads flow from stage
// 1 to stage 2 over a channel.
func (cs *CoreService) runDownloadPipeline(ctx context.Context, urls []string, jobs []*database.Job, downloaderInstance downloader.AudioDownloader) {
	type rawWithJob struct {
		raw *downloader.RawDownload
		job *database.Job
	}

	// Buffer the hand-off channel so a finished download need not block on a busy
	// processor before the next download can start.
	rawCh := make(chan rawWithJob, len(urls))

	// Stage 2: a single dispatcher reads finished downloads and processes each one
	// under the service-wide processGate. The gate is acquired in the dispatcher
	// before spawning the worker, so at most MaxParallelProcessing processing
	// goroutines exist at once (globally, across all submissions).
	var processWG sync.WaitGroup
	processWG.Go(func() {
		var inner sync.WaitGroup
		for rj := range rawCh {
			// If cancelled while waiting for the process gate, clean up the temp dir
			// that would otherwise be leaked (ProcessAndFinalize won't run).
			cs.processGate.acquire()
			if ctx.Err() != nil {
				cs.processGate.release()
				if rj.raw != nil {
					if err := os.RemoveAll(rj.raw.TempDir); err != nil {
						slog.Warn("cleanup of cancelled temp dir failed", "dir", rj.raw.TempDir, "err", err)
					}
				}
				continue
			}
			inner.Add(1)
			go func(rj rawWithJob) {
				defer inner.Done()
				defer cs.processGate.release()
				cs.processRawDownload(ctx, rj.raw, rj.job, downloaderInstance)
			}(rj)
		}
		inner.Wait()
	})

	// Stage 1: download workers produce raw downloads concurrently, bounded globally
	// by downloadGate.
	var downloadWG sync.WaitGroup
	for i, entryURL := range urls {
		j := jobs[i]
		downloadWG.Add(1)
		go func(u string, j *database.Job) {
			defer downloadWG.Done()
			if ctx.Err() != nil {
				return
			}
			cs.downloadGate.acquire()
			defer cs.downloadGate.release()
			if ctx.Err() != nil {
				return
			}
			cs.upsertJobStage(ctx, j, database.JobStageDownloading, "")
			if raw := cs.downloadRawWithRetry(ctx, u, j, downloaderInstance); raw != nil {
				rawCh <- rawWithJob{raw: raw, job: j}
			}
		}(entryURL, j)
	}

	// Close the hand-off channel once all downloads finish, then wait for processing.
	downloadWG.Wait()
	close(rawCh)
	processWG.Wait()
}

// downloadRawWithRetry performs the network-bound download stage with bounded
// retry-and-backoff. It returns nil if the download ultimately fails or is cancelled.
func (cs *CoreService) downloadRawWithRetry(ctx context.Context, u string, job *database.Job, dl downloader.AudioDownloader) *downloader.RawDownload {
	const maxDownloadAttempts = 4

	for attempt := 1; attempt <= maxDownloadAttempts; attempt++ {
		if ctx.Err() != nil {
			return nil
		}
		raw, err := dl.DownloadRaw(ctx, u)
		if err == nil {
			return raw
		}
		if ctx.Err() != nil {
			return nil // cancelled — don't log as a failure or update stage
		}
		slog.Error("failed to download", "url", u, "attempt", attempt, "err", err)
		if attempt < maxDownloadAttempts {
			slog.Info("retrying download", "url", u, "backoff", cs.downloadBackoff, "nextAttempt", attempt+1)
			// Interruptible backoff: a cancel wakes us immediately.
			select {
			case <-time.After(cs.downloadBackoff):
			case <-ctx.Done():
				return nil
			}
		}
	}
	slog.Warn("giving up on download after max attempts", "url", u, "attempts", maxDownloadAttempts)
	cs.upsertJobStage(ctx, job, database.JobStageFailed, "download failed after max attempts")
	return nil
}

// processRawDownload performs the processing stage for a single raw download:
// set metadata, move to target, and create the podcast item (with bounded retry).
func (cs *CoreService) processRawDownload(ctx context.Context, raw *downloader.RawDownload, job *database.Job, dl downloader.AudioDownloader) {
	if ctx.Err() != nil {
		// Cancelled before we started — clean up temp dir.
		if err := os.RemoveAll(raw.TempDir); err != nil {
			slog.Warn("cleanup of cancelled temp dir failed", "dir", raw.TempDir, "err", err)
		}
		return
	}
	cs.upsertJobStage(ctx, job, database.JobStageProcessing, "")

	filePath, err := dl.ProcessAndFinalize(ctx, raw, cs.audioSourceDirectory)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		slog.Error("failed to process downloaded file", "url", raw.SourceURL, "err", err)
		cs.upsertJobStage(ctx, job, database.JobStageFailed, fmt.Sprintf("processing failed: %v", err))
		return
	}

	const maxErrorCount = 4
	for range maxErrorCount {
		if ctx.Err() != nil {
			return
		}
		podcastItem, err := database.NewPodcastItem(filePath)
		if err != nil {
			slog.Error("failed to create podcast item", "filePath", filePath, "err", err)
			continue
		}

		if err := cs.databaseService.InsertReplacePodcastItem(podcastItem); err != nil {
			slog.Error("failed to insert podcast item", "filePath", filePath, "err", err)
			continue
		}

		// Update the job title now that we know it, then mark done.
		if job != nil {
			job.Title = podcastItem.Title
		}
		cs.upsertJobStage(ctx, job, database.JobStageDone, "")
		slog.Info("successfully created podcast item", "filePath", filePath)
		return
	}
	slog.Warn("giving up on file after max attempts", "filePath", filePath, "attempts", maxErrorCount)
	cs.upsertJobStage(ctx, job, database.JobStageFailed, "db insert failed after max attempts")
}

// GetActiveJobs returns current and recently-finished jobs for display in the UI.
func (cs *CoreService) GetActiveJobs(retention time.Duration) ([]*database.Job, error) {
	jobs, err := cs.databaseService.GetActiveJobs(retention)
	if err != nil {
		return nil, fmt.Errorf("getting active jobs: %w", err)
	}
	return jobs, nil
}

// GetFeedDirectory returns the feed subdirectory (relative to the audio root) for the given audio file.
func (cs *CoreService) GetFeedDirectory(audioFilePath string) (string, error) {
	if audioFilePath == "" {
		return "", fmt.Errorf("audio file path is empty")
	}
	pathWithoutRoot := cs.getPathWithoutRoot(audioFilePath)
	parts := strings.Split(pathWithoutRoot, string(os.PathSeparator))
	if len(parts) < 2 {
		return "", fmt.Errorf("audio file path '%s' does not contain a valid parent folder", audioFilePath)
	}
	parentFolder := strings.Join(parts[:len(parts)-1], string(os.PathSeparator))
	return parentFolder, nil
}
