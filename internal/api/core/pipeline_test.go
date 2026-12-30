package core

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/database"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/download/downloader"
	"github.com/jo-hoe/video-to-podcast-service/internal/shared/config"
)

// fakeDownloader is a test double for downloader.AudioDownloader that records how
// its download and process stages are driven, without touching the network or disk.
// All injectable func fields are optional — zero values produce safe no-op defaults.
type fakeDownloader struct {
	mu                sync.Mutex
	downloadedURLs    []string
	processedTempDirs []string

	downloadsInFlight atomic.Int32
	maxDownloadsSeen  atomic.Int32

	// overlapProbe, if non-nil, is called at the start of ProcessAndFinalize so a
	// test can observe how many downloads are concurrently in flight while
	// processing runs (used to assert the stages overlap).
	overlapProbe func()

	// Injectable behaviour — nil means use the default (happy-path) implementation.

	// listURLsFunc, if set, overrides ListIndividualVideoURLs. Use it to simulate
	// playlists (return N URLs) or resolution errors.
	listURLsFunc func(url string) ([]string, error)
	// checkAvailabilityFunc, if set, overrides CheckVideoAvailability. Use it to
	// simulate live-stream or unavailable-video errors.
	checkAvailabilityFunc func(url string) error
	// downloadRawFunc, if set, overrides DownloadRaw. Use it to simulate download
	// failures (return a non-nil error on every call to exhaust retries instantly).
	downloadRawFunc func(url string) (*downloader.RawDownload, error)
}

func (f *fakeDownloader) Download(url string, path string) (string, error) {
	raw, err := f.DownloadRaw(url)
	if err != nil {
		return "", err
	}
	return f.ProcessAndFinalize(raw, path)
}

func (f *fakeDownloader) DownloadRaw(url string) (*downloader.RawDownload, error) {
	if f.downloadRawFunc != nil {
		return f.downloadRawFunc(url)
	}

	cur := f.downloadsInFlight.Add(1)
	for {
		prev := f.maxDownloadsSeen.Load()
		if cur <= prev || f.maxDownloadsSeen.CompareAndSwap(prev, cur) {
			break
		}
	}
	// Simulate network latency so overlap with processing is observable.
	time.Sleep(20 * time.Millisecond)
	f.downloadsInFlight.Add(-1)

	f.mu.Lock()
	f.downloadedURLs = append(f.downloadedURLs, url)
	f.mu.Unlock()
	return &downloader.RawDownload{FilePath: "fake-" + url + ".mp3", TempDir: "fake-tmp-" + url, SourceURL: url}, nil
}

func (f *fakeDownloader) ProcessAndFinalize(raw *downloader.RawDownload, _ string) (string, error) {
	if f.overlapProbe != nil {
		f.overlapProbe()
	}
	f.mu.Lock()
	f.processedTempDirs = append(f.processedTempDirs, raw.TempDir)
	f.mu.Unlock()
	// Return a path that intentionally does not exist on disk; the subsequent
	// database.NewPodcastItem call fails and is logged, which is fine — this test
	// exercises the pipeline orchestration, not podcast-item creation.
	return raw.FilePath, nil
}

func (f *fakeDownloader) IsVideoSupported(string) bool { return true }

func (f *fakeDownloader) CheckVideoAvailability(url string) error {
	if f.checkAvailabilityFunc != nil {
		return f.checkAvailabilityFunc(url)
	}
	return nil
}

func (f *fakeDownloader) ListIndividualVideoURLs(u string) ([]string, error) {
	if f.listURLsFunc != nil {
		return f.listURLsFunc(u)
	}
	return []string{u}, nil
}

func newPipelineTestService(maxDownloads, maxProcessing int) *CoreService {
	media := &config.Media{
		MaxParallelDownloads:  maxDownloads,
		MaxParallelProcessing: maxProcessing,
	}
	cs := NewCoreService(database.NewMockDatabase(), "/media", nil, media, nil)
	cs.downloadBackoff = 0 // no delays in tests
	return cs
}

func nilJobs(n int) []*database.Job {
	jobs := make([]*database.Job, n)
	// all nil — pipeline treats nil jobs as "no tracking"
	return jobs
}

func TestRunDownloadPipeline_ProcessesEveryURL(t *testing.T) {
	cs := newPipelineTestService(2, 1)
	fake := &fakeDownloader{}

	urls := make([]string, 5)
	for i := range urls {
		urls[i] = fmt.Sprintf("https://example.com/v%d", i)
	}

	cs.runDownloadPipeline(urls, nilJobs(len(urls)), fake)

	if len(fake.downloadedURLs) != len(urls) {
		t.Errorf("expected %d downloads, got %d", len(urls), len(fake.downloadedURLs))
	}
	if len(fake.processedTempDirs) != len(urls) {
		t.Errorf("expected %d processed, got %d", len(urls), len(fake.processedTempDirs))
	}
}

func TestRunDownloadPipeline_RespectsMaxParallelDownloads(t *testing.T) {
	cs := newPipelineTestService(2, 1)
	fake := &fakeDownloader{}

	urls := make([]string, 6)
	for i := range urls {
		urls[i] = fmt.Sprintf("https://example.com/v%d", i)
	}

	cs.runDownloadPipeline(urls, nilJobs(len(urls)), fake)

	if got := fake.maxDownloadsSeen.Load(); got > 2 {
		t.Errorf("max concurrent downloads = %d, want <= 2", got)
	}
}

func TestRunDownloadPipeline_DefaultsToSerialWhenUnset(t *testing.T) {
	// Zero/invalid config values must default to 1, not deadlock or panic.
	cs := newPipelineTestService(0, 0)
	fake := &fakeDownloader{}

	cs.runDownloadPipeline([]string{"https://example.com/only"}, nilJobs(1), fake)

	if len(fake.processedTempDirs) != 1 {
		t.Errorf("expected 1 processed item, got %d", len(fake.processedTempDirs))
	}
	if got := fake.maxDownloadsSeen.Load(); got > 1 {
		t.Errorf("max concurrent downloads = %d, want <= 1 when unset", got)
	}
}
