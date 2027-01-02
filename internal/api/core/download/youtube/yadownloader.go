// Package youtube provides a YouTube audio downloader backed by yt-dlp.
package youtube

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	mp3joiner "github.com/jo-hoe/mp3-joiner"
	"github.com/jo-hoe/video-to-podcast-service/internal/shared/config"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/download/downloader"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/filemanagement"
)

const (
	playlistRegex        = `https://(?:.+)?youtube.com/(?:.+)?list=([A-Za-z0-9_-]*)`
	youtubeVideoRegex    = `https://(?:.+)?youtube.com/(?:.+)?watch\?v=([A-Za-z0-9_-]*)`
	youtubeTinyLinkRegex = `https://youtu\.be/([A-Za-z0-9_-]*)`
	// types taken from API description
	// https://wiki.sponsor.ajay.app/w/Types
	sponsorBlockCategories = "sponsor,selfpromo,interaction,intro,outro,preview,music_offtopic,filler,hook"
)

var (
	playlistPattern     = regexp.MustCompile(playlistRegex)
	youtubeVideoPattern = regexp.MustCompile(youtubeVideoRegex)
	youtubeTinyPattern  = regexp.MustCompile(youtubeTinyLinkRegex)
)

// YoutubeAudioDownloader downloads audio from YouTube videos and playlists via yt-dlp.
type YoutubeAudioDownloader struct { //nolint:revive // stutter: YoutubeAudioDownloader is an established public API name used across packages
	cookiesConfig *config.Cookies
	mediaConfig   *config.Media
	ytDlpConfig   *config.YtDlp
}

// NewYoutubeAudioDownloader creates a YoutubeAudioDownloader with the given configuration.
func NewYoutubeAudioDownloader(cookiesConfig *config.Cookies, mediaConfig *config.Media, ytDlpConfig *config.YtDlp) *YoutubeAudioDownloader {
	return &YoutubeAudioDownloader{
		cookiesConfig: cookiesConfig,
		mediaConfig:   mediaConfig,
		ytDlpConfig:   ytDlpConfig,
	}
}

// Download downloads the audio for a single YouTube video URL into targetPath and returns the resulting file path.
// It is a convenience wrapper around DownloadRaw followed by ProcessAndFinalize.
func (y *YoutubeAudioDownloader) Download(ctx context.Context, url string, targetPath string) (string, error) {
	raw, err := y.DownloadRaw(ctx, url)
	if err != nil {
		return "", err
	}
	return y.ProcessAndFinalize(ctx, raw, targetPath)
}

// DownloadRaw performs only the network-bound download into a temporary directory.
func (y *YoutubeAudioDownloader) DownloadRaw(ctx context.Context, url string) (*downloader.RawDownload, error) {
	// Create a unique subdirectory within the configured temp path for download processing
	tempPath, err := os.MkdirTemp(y.mediaConfig.TempPath, "youtube-download-")
	if err != nil {
		return nil, fmt.Errorf("creating temp download directory: %w", err)
	}

	slog.Info("downloading", "url", url, "tempPath", tempPath)
	tempResults, err := y.download(ctx, tempPath, url)
	if err != nil {
		// Clean up the temp dir on failure since there is no RawDownload to carry it.
		if rmErr := os.RemoveAll(tempPath); rmErr != nil {
			slog.Warn("error removing temp directory", "err", rmErr)
		}
		return nil, err
	}
	if len(tempResults) == 0 {
		if rmErr := os.RemoveAll(tempPath); rmErr != nil {
			slog.Warn("error removing temp directory", "err", rmErr)
		}
		return nil, fmt.Errorf("no audio files downloaded for url %s", url)
	}
	// Expect single file for a single video URL, but pick the first if multiple are found
	filePath := tempResults[0]
	slog.Info("done downloading file", "filePath", filePath)

	return &downloader.RawDownload{FilePath: filePath, TempDir: tempPath, SourceURL: url}, nil
}

// ProcessAndFinalize sets metadata on the downloaded file, moves it under targetPath,
// and removes the temp directory (even if processing fails).
func (y *YoutubeAudioDownloader) ProcessAndFinalize(_ context.Context, raw *downloader.RawDownload, targetPath string) (string, error) {
	defer func() {
		if err := os.RemoveAll(raw.TempDir); err != nil {
			slog.Warn("error removing temp directory", "err", err)
		}
	}()

	slog.Info("setting metadata", "filePath", raw.FilePath)
	if err := y.setMetadata(raw.FilePath); err != nil {
		return "", err
	}
	slog.Info("set metadata", "filePath", raw.FilePath)

	slog.Info("moving file to target folder")
	result, err := filemanagement.MoveToTarget(raw.FilePath, targetPath)
	if err != nil {
		return "", fmt.Errorf("moving file to target: %w", err)
	}
	slog.Info("completed moving file", "targetPath", result)

	return result, nil
}

func (y *YoutubeAudioDownloader) setMetadata(fullFilePath string) error {
	metadata, err := mp3joiner.GetFFmpegMetadataTag(fullFilePath)
	if err != nil {
		return fmt.Errorf("reading metadata: %w", err)
	}
	chapters, err := mp3joiner.GetChapterMetadata(fullFilePath)
	if err != nil {
		return fmt.Errorf("reading chapter metadata: %w", err)
	}

	metadata[downloader.PodcastDescriptionTag] = strings.ReplaceAll(metadata["synopsis"], "\n", "<br>")
	metadata[downloader.DateTag] = metadata["date"]
	metadata[downloader.VideoDownloadLink] = metadata[downloader.VideoURLID3Key]

	// Thumbnail URL and upload timestamp are read from the info JSON that yt-dlp
	// wrote during the download (--write-info-json). This avoids extra yt-dlp
	// network round-trips that would re-fetch data we already have on disk.
	info := downloader.LoadInfoJSON(fullFilePath)
	if info != nil && info.Thumbnail != "" {
		metadata[downloader.ThumbnailUrlTag] = info.Thumbnail
	} else {
		slog.Warn("no thumbnail url in info json, continuing without thumbnail", "filePath", fullFilePath)
	}

	if info != nil && info.Timestamp > 0 {
		metadata["date"] = time.Unix(info.Timestamp, 0).UTC().Format("2006-01-02T15:04:05")
	} else {
		slog.Warn("no timestamp in info json, will fall back to date tag", "filePath", fullFilePath)
	}

	if err := mp3joiner.SetFFmpegMetadataTag(fullFilePath, metadata, chapters); err != nil {
		return fmt.Errorf("writing metadata: %w", err)
	}
	return nil
}

func (y *YoutubeAudioDownloader) download(ctx context.Context, targetDirectory string, url string) ([]string, error) {
	// set download behavior
	tempFilenameTemplate := fmt.Sprintf("%s%c%s", targetDirectory, os.PathSeparator, "%(channel)s/%(title)s_%(id)s.%(ext)s")

	args := y.buildBaseArgs(false)
	args = append(args,
		"--extract-audio",
		"--audio-format", "mp3",
		"--embed-metadata",
		"--write-info-json",
		"--no-progress",
		"--sponsorblock-remove", sponsorBlockCategories,
		// Abort if any fragment is unavailable (e.g. 403) so the download
		// fails cleanly and the retry logic can re-fetch fresh stream URLs.
		// SponsorBlock API failures are PostProcessingErrors and are unaffected by this flag.
		"--abort-on-unavailable-fragments",
	)

	args = append(args,
		// Prefer m4a/HLS formats over WebM to avoid mweb GVS 403 errors.
		// web_safari provides HLS (m3u8) formats that do not require a GVS PO token.
		"--format", "bestaudio[ext=m4a]/bestaudio/best[height<=360]",
		"--output", tempFilenameTemplate,
		url,
	)

	cmd := exec.CommandContext(ctx, "yt-dlp", args...) //nolint:gosec // G204: yt-dlp invoked with controlled args
	slog.Info("constructed yt-dlp command", "args", args)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("yt-dlp command failed: %w", err)
	}

	files, err := filemanagement.GetAudioFiles(targetDirectory)
	if err != nil {
		return nil, fmt.Errorf("collecting downloaded audio files: %w", err)
	}
	return files, nil
}

// IsVideoSupported reports whether the URL is a YouTube video, playlist or short link.
func (y *YoutubeAudioDownloader) IsVideoSupported(url string) bool {
	return playlistPattern.MatchString(url) ||
		youtubeVideoPattern.MatchString(url) ||
		youtubeTinyPattern.MatchString(url)
}

// CheckVideoAvailability returns nil if the video can be downloaded, ErrVideoLive if it is live, or an error otherwise.
func (y *YoutubeAudioDownloader) CheckVideoAvailability(ctx context.Context, url string) error {
	slog.Info("checking video availability", "url", url)

	args := y.buildBaseArgs(true)
	args = append(args, "--print", downloader.LiveStatusKey, url)

	cmd := exec.CommandContext(ctx, "yt-dlp", args...) //nolint:gosec // G204: yt-dlp invoked with controlled args
	output, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("yt-dlp availability check failed: %w", err)
	}

	if downloader.IsLiveFromOutput(output) {
		slog.Warn("video is currently live; treating as unavailable", "url", url)
		return downloader.ErrVideoLive
	}

	return nil
}

// buildBaseArgs creates base arguments for yt-dlp command.
// When simulate is true, adds --simulate and --quiet flags for dry-run operations.
func (y *YoutubeAudioDownloader) buildBaseArgs(simulate bool) []string {
	args := downloader.AppendCookieArgs(make([]string, 0), y.cookiesConfig)

	if simulate {
		args = append(args, "--simulate", "--quiet")
	} else if y.ytDlpConfig != nil && y.ytDlpConfig.Verbose {
		args = append(args, "--verbose")
	}

	return args
}

// ListIndividualVideoURLs returns individual video URLs for a given input URL.
// For playlist URLs, it returns all video URLs in the playlist.
// For single video URLs, it returns a slice containing the original URL.
func (y *YoutubeAudioDownloader) ListIndividualVideoURLs(ctx context.Context, url string) ([]string, error) {
	if !playlistPattern.MatchString(url) {
		return []string{url}, nil
	}

	args := y.buildBaseArgs(true)
	// Use flat playlist to avoid resolving each entry and just print the URL
	args = append(args, "--flat-playlist", "--print", "url", url)

	cmd := exec.CommandContext(ctx, "yt-dlp", args...) //nolint:gosec // G204: yt-dlp invoked with controlled args
	output, err := cmd.Output()
	if err != nil {
		slog.Error("error listing playlist entries", "url", url, "err", err)
		return nil, fmt.Errorf("listing playlist entries: %w", err)
	}

	entries := make([]string, 0)
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "http://") || strings.HasPrefix(line, "https://") {
			entries = append(entries, line)
		}
	}
	return entries, nil
}
