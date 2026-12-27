// Package core provides the application's central service for downloading and managing podcast items.
package core

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jo-hoe/video-to-podcast-service/internal/shared/config"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/database"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/download"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/download/downloader"
)

// CoreService coordinates downloading, storage and link generation for podcast items.
type CoreService struct { //nolint:revive // stutter: CoreService is an established public API name used across packages
	databaseService      database.DatabaseService
	audioSourceDirectory string
	cookiesConfig        *config.Cookies
	mediaConfig          *config.Media
	ytDlpConfig          *config.YtDlp
}

// NewCoreService creates a CoreService with the given database and configuration.
func NewCoreService(databaseService database.DatabaseService, audioSourceDirectory string, cookiesConfig *config.Cookies, mediaConfig *config.Media, ytDlpConfig *config.YtDlp) *CoreService {
	return &CoreService{
		databaseService:      databaseService,
		audioSourceDirectory: audioSourceDirectory,
		cookiesConfig:        cookiesConfig,
		mediaConfig:          mediaConfig,
		ytDlpConfig:          ytDlpConfig,
	}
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

// DownloadItemsHandler resolves the URL to individual videos and schedules their downloads in the background.
func (cs *CoreService) DownloadItemsHandler(url string) (err error) {
	downloaderInstance, err := download.GetVideoDownloader(url, cs.cookiesConfig, cs.mediaConfig, cs.ytDlpConfig)
	if err != nil {
		return fmt.Errorf("url %s not supported", url)
	}

	// Get individual urls (playlist expands to multiple URLs; single video returns itself)
	urls, err := downloaderInstance.ListIndividualVideoURLs(url)
	if err != nil {
		slog.Error("failed to list video urls", "url", url, "err", err)
		return fmt.Errorf("failed to list urls for %s", url)
	}
	if len(urls) == 0 {
		return fmt.Errorf("no downloadable urls for %s", url)
	}

	slog.Info("starting downloads", "requestedUrl", url, "entryCount", len(urls))

	// Bound concurrent availability checks by the configured max parallel downloads (default 1).
	maxParallel := cs.mediaConfig.MaxParallelDownloads
	if maxParallel <= 0 {
		maxParallel = 1
	}

	// Run availability checks concurrently, bounded by maxParallel
	availableUrls := make([]string, 0, len(urls))
	var mu sync.Mutex
	var wg sync.WaitGroup
	availSem := make(chan struct{}, maxParallel)

	var liveErr error
	for _, entryURL := range urls {
		wg.Add(1)
		go func(u string) {
			defer wg.Done()
			availSem <- struct{}{}
			defer func() { <-availSem }()
			if err := downloaderInstance.CheckVideoAvailability(u); err != nil {
				if errors.Is(err, downloader.ErrVideoLive) {
					mu.Lock()
					liveErr = fmt.Errorf("%w: %s", downloader.ErrVideoLive, u)
					mu.Unlock()
				}
				slog.Error("video is not available, skipping download for", "url", u, "err", err)
				return
			}
			mu.Lock()
			availableUrls = append(availableUrls, u)
			mu.Unlock()
		}(entryURL)
	}
	wg.Wait()

	// Enforce partial download policy
	if len(availableUrls) == 0 {
		if liveErr != nil {
			return liveErr
		}
		return fmt.Errorf("no available videos for %s", url)
	}
	if len(availableUrls) != len(urls) {
		slog.Warn("some videos are not available and will be skipped", "requestedUrl", url, "availableCount", len(availableUrls), "requestedCount", len(urls))
		if !cs.mediaConfig.AllowPartialDownloads {
			return fmt.Errorf("partial downloads not allowed: %d of %d available for %s", len(availableUrls), len(urls), url)
		}
	}

	// Schedule the staged pipeline in the background to avoid blocking the API response.
	go cs.runDownloadPipeline(availableUrls, downloaderInstance)

	return nil
}

// runDownloadPipeline processes the given URLs through a two-stage pipeline so that
// the network-bound download of one video overlaps the CPU/disk-bound processing of
// another. Stage 1 (download) is bounded by MaxParallelDownloads; stage 2 (process:
// metadata + move + DB insert) is bounded by MaxParallelProcessing. Raw downloads
// flow from stage 1 to stage 2 over a channel.
func (cs *CoreService) runDownloadPipeline(urls []string, downloaderInstance downloader.AudioDownloader) {
	maxDownloads := cs.mediaConfig.MaxParallelDownloads
	if maxDownloads <= 0 {
		maxDownloads = 1
	}
	maxProcessing := cs.mediaConfig.MaxParallelProcessing
	if maxProcessing <= 0 {
		maxProcessing = 1
	}

	// Buffer the hand-off channel so a finished download need not block on a busy
	// processor before the next download can start.
	rawCh := make(chan *downloader.RawDownload, len(urls))

	// Stage 2: processing workers consume raw downloads concurrently.
	var processWG sync.WaitGroup
	for range maxProcessing {
		processWG.Go(func() {
			for raw := range rawCh {
				cs.processRawDownload(raw, downloaderInstance)
			}
		})
	}

	// Stage 1: download workers produce raw downloads concurrently.
	var downloadWG sync.WaitGroup
	downloadSem := make(chan struct{}, maxDownloads)
	for _, entryURL := range urls {
		downloadWG.Go(func() {
			downloadSem <- struct{}{}
			defer func() { <-downloadSem }()
			if raw := cs.downloadRawWithRetry(entryURL, downloaderInstance); raw != nil {
				rawCh <- raw
			}
		})
	}

	// Close the hand-off channel once all downloads finish, then wait for processing.
	downloadWG.Wait()
	close(rawCh)
	processWG.Wait()
}

// downloadRawWithRetry performs the network-bound download stage with bounded
// retry-and-backoff. It returns nil if the download ultimately fails.
func (cs *CoreService) downloadRawWithRetry(url string, dl downloader.AudioDownloader) *downloader.RawDownload {
	const maxDownloadAttempts = 4
	const downloadBackoff = 30 * time.Second

	for attempt := 1; attempt <= maxDownloadAttempts; attempt++ {
		raw, err := dl.DownloadRaw(url)
		if err == nil {
			return raw
		}
		slog.Error("failed to download", "url", url, "attempt", attempt, "err", err)
		if attempt < maxDownloadAttempts {
			slog.Info("retrying download", "url", url, "backoff", downloadBackoff, "nextAttempt", attempt+1)
			time.Sleep(downloadBackoff)
		}
	}
	slog.Warn("giving up on download after max attempts", "url", url, "attempts", maxDownloadAttempts)
	return nil
}

// processRawDownload performs the processing stage for a single raw download:
// set metadata, move to target, and create the podcast item (with bounded retry).
func (cs *CoreService) processRawDownload(raw *downloader.RawDownload, dl downloader.AudioDownloader) {
	filePath, err := dl.ProcessAndFinalize(raw, cs.audioSourceDirectory)
	if err != nil {
		slog.Error("failed to process downloaded file", "url", raw.SourceURL, "err", err)
		return
	}

	const maxErrorCount = 4
	for retries := 0; retries < maxErrorCount; retries++ {
		podcastItem, err := database.NewPodcastItem(filePath)
		if err != nil {
			slog.Error("failed to create podcast item", "filePath", filePath, "err", err)
			continue
		}

		if err := cs.databaseService.InsertReplacePodcastItem(podcastItem); err != nil {
			slog.Error("failed to create podcast item", "filePath", filePath, "err", err)
			continue
		}

		slog.Info("successfully created podcast item", "filePath", filePath)
		return
	}
	slog.Warn("giving up on file after max attempts", "filePath", filePath, "attempts", maxErrorCount)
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
