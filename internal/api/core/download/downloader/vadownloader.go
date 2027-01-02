// Package downloader defines the AudioDownloader interface and shared yt-dlp helpers.
package downloader

import (
	"context"
	"errors"
)

// ErrVideoLive is returned by CheckVideoAvailability when the content is
// currently streaming live. Callers should not retry immediately.
var ErrVideoLive = errors.New("video is currently live")

// RawDownload is the result of the network-bound download phase: the audio file
// in a temporary location, plus the temporary directory that must be removed once
// the file has been processed and moved to its target. Splitting download from
// processing lets a caller overlap the next video's network download with the
// current video's CPU/disk-bound processing.
type RawDownload struct {
	// FilePath is the downloaded audio file inside TempDir.
	FilePath string
	// TempDir is the temporary directory to remove after processing completes.
	TempDir string
	// SourceURL is the original video URL, retained for logging during processing.
	SourceURL string
}

// AudioDownloader downloads audio for a video URL and reports whether a URL is supported.
type AudioDownloader interface {
	// Download downloads the audio from a single video URL and saves it to the specified path.
	// It returns the full file path to the downloaded audio file.
	// The downloader decides if subpaths are created or not.
	// It is a convenience wrapper around DownloadRaw followed by ProcessAndFinalize.
	Download(ctx context.Context, url string, path string) (string, error)
	// DownloadRaw performs only the network-bound download into a temporary
	// directory and returns the raw file plus the temp dir to clean up later.
	// It does NOT set metadata or move the file; call ProcessAndFinalize for that.
	// Cancelling ctx kills the underlying yt-dlp process and cleans up the temp dir.
	DownloadRaw(ctx context.Context, url string) (*RawDownload, error)
	// ProcessAndFinalize performs the CPU/disk-bound work on a RawDownload: it sets
	// metadata on the audio file, moves it under targetPath, and removes raw.TempDir.
	// The temp directory is removed even if processing fails.
	ProcessAndFinalize(ctx context.Context, raw *RawDownload, targetPath string) (string, error)
	IsVideoSupported(url string) bool
	// CheckVideoAvailability returns nil if the video is available for download,
	// ErrVideoLive if it is currently live, or another error if unavailable.
	// Cancelling ctx kills the underlying yt-dlp process.
	CheckVideoAvailability(ctx context.Context, url string) error
	// ListIndividualVideoURLs returns individual video URLs for a given input URL.
	// For playlist URLs, it returns all video URLs in the playlist.
	// For single video URLs, it returns a slice containing the original URL.
	// Cancelling ctx kills the underlying yt-dlp process.
	ListIndividualVideoURLs(ctx context.Context, url string) ([]string, error)
}

const (
	ThumbnailUrlTag       = "WXXX" //nolint:revive // var-naming: ID3 tag identifier used across packages; renaming would break external usages. See https://www.exiftool.org/TagNames/ID3.html
	PodcastDescriptionTag = "TDES"
	DateTag               = "TDA"
	Title                 = "title"
	Artist                = "artist"

	// VideoDownloadLink is the custom tag storing the original video URL.
	VideoDownloadLink = "videolink"
)
