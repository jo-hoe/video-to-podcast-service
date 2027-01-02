// Package twitch provides a Twitch audio downloader backed by yt-dlp.
package twitch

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
	twitchVodRegex   = `https://(?:www\.)?twitch\.tv/videos/(\d+)`
	twitchClipRegex  = `https://(?:www\.)?twitch\.tv/[A-Za-z0-9_]+/clip/([A-Za-z0-9_-]+)`
	twitchClipsRegex = `https://clips\.twitch\.tv/([A-Za-z0-9_-]+)`
)

var (
	twitchVodPattern   = regexp.MustCompile(twitchVodRegex)
	twitchClipPattern  = regexp.MustCompile(twitchClipRegex)
	twitchClipsPattern = regexp.MustCompile(twitchClipsRegex)
)

// TwitchAudioDownloader downloads audio from Twitch VODs and clips via yt-dlp.
type TwitchAudioDownloader struct { //nolint:revive // stutter: TwitchAudioDownloader is an established public API name used across packages
	cookiesConfig *config.Cookies
	mediaConfig   *config.Media
}

// NewTwitchAudioDownloader creates a TwitchAudioDownloader with the given configuration.
func NewTwitchAudioDownloader(cookiesConfig *config.Cookies, mediaConfig *config.Media) *TwitchAudioDownloader {
	return &TwitchAudioDownloader{
		cookiesConfig: cookiesConfig,
		mediaConfig:   mediaConfig,
	}
}

// IsVideoSupported reports whether the URL is a Twitch VOD, clip or clips link.
func (t *TwitchAudioDownloader) IsVideoSupported(url string) bool {
	return twitchVodPattern.MatchString(url) ||
		twitchClipPattern.MatchString(url) ||
		twitchClipsPattern.MatchString(url)
}

// CheckVideoAvailability returns nil if the stream can be downloaded, ErrVideoLive if it is live, or an error otherwise.
func (t *TwitchAudioDownloader) CheckVideoAvailability(ctx context.Context, url string) error {
	slog.Info("checking video availability", "url", url)

	args := t.buildBaseArgs(true)
	args = append(args, "--print", downloader.LiveStatusKey, url)

	cmd := exec.CommandContext(ctx, "yt-dlp", args...) //nolint:gosec // G204: yt-dlp invoked with controlled args
	output, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("yt-dlp availability check failed: %w", err)
	}

	if downloader.IsLiveFromOutput(output) {
		slog.Warn("stream is currently live; treating as unavailable", "url", url)
		return downloader.ErrVideoLive
	}

	return nil
}

// ListIndividualVideoURLs returns the input URL as a single-element slice; Twitch URLs are not expanded.
func (t *TwitchAudioDownloader) ListIndividualVideoURLs(_ context.Context, url string) ([]string, error) {
	return []string{url}, nil
}

// Download downloads the audio for a single Twitch URL into targetPath and returns the resulting file path.
// It is a convenience wrapper around DownloadRaw followed by ProcessAndFinalize.
func (t *TwitchAudioDownloader) Download(ctx context.Context, url string, targetPath string) (string, error) {
	raw, err := t.DownloadRaw(ctx, url)
	if err != nil {
		return "", err
	}
	return t.ProcessAndFinalize(ctx, raw, targetPath)
}

// DownloadRaw performs only the network-bound download into a temporary directory.
func (t *TwitchAudioDownloader) DownloadRaw(ctx context.Context, url string) (*downloader.RawDownload, error) {
	tempPath, err := os.MkdirTemp(t.mediaConfig.TempPath, "twitch-download-")
	if err != nil {
		return nil, fmt.Errorf("creating temp download directory: %w", err)
	}

	slog.Info("downloading", "url", url, "tempPath", tempPath)
	filePaths, err := t.download(ctx, tempPath, url)
	if err != nil {
		if rmErr := os.RemoveAll(tempPath); rmErr != nil {
			slog.Warn("error removing temp directory", "err", rmErr)
		}
		return nil, err
	}
	if len(filePaths) == 0 {
		if rmErr := os.RemoveAll(tempPath); rmErr != nil {
			slog.Warn("error removing temp directory", "err", rmErr)
		}
		return nil, fmt.Errorf("no audio files downloaded for url %s", url)
	}
	filePath := filePaths[0]
	slog.Info("done downloading file", "filePath", filePath)

	return &downloader.RawDownload{FilePath: filePath, TempDir: tempPath, SourceURL: url}, nil
}

// ProcessAndFinalize sets metadata on the downloaded file, moves it under targetPath,
// and removes the temp directory (even if processing fails).
func (t *TwitchAudioDownloader) ProcessAndFinalize(_ context.Context, raw *downloader.RawDownload, targetPath string) (string, error) {
	defer func() {
		if err := os.RemoveAll(raw.TempDir); err != nil {
			slog.Warn("error removing temp directory", "err", err)
		}
	}()

	slog.Info("setting metadata", "filePath", raw.FilePath)
	if err := t.setMetadata(raw.FilePath, raw.SourceURL); err != nil {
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

func (t *TwitchAudioDownloader) download(ctx context.Context, targetDirectory string, url string) ([]string, error) {
	tempFilenameTemplate := fmt.Sprintf("%s%c%s", targetDirectory, os.PathSeparator, "%(uploader)s/%(title)s_%(id)s.%(ext)s")

	args := t.buildBaseArgs(false)
	args = append(args,
		"--extract-audio",
		"--audio-format", "mp3",
		"--embed-metadata",
		"--write-info-json",
		"--no-progress",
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

func (t *TwitchAudioDownloader) setMetadata(fullFilePath string, sourceURL string) error {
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
		slog.Warn("no thumbnail url in info json, continuing without thumbnail", "url", sourceURL)
	}

	if info != nil && info.Timestamp > 0 {
		metadata["date"] = time.Unix(info.Timestamp, 0).UTC().Format("2006-01-02T15:04:05")
	} else {
		slog.Warn("no timestamp in info json, will fall back to date tag", "url", sourceURL)
	}

	if err := mp3joiner.SetFFmpegMetadataTag(fullFilePath, metadata, chapters); err != nil {
		return fmt.Errorf("writing metadata: %w", err)
	}
	return nil
}

// buildBaseArgs creates base arguments for yt-dlp command.
// When simulate is true, adds --simulate and --quiet flags for dry-run operations.
func (t *TwitchAudioDownloader) buildBaseArgs(simulate bool) []string {
	args := downloader.AppendCookieArgs(make([]string, 0), t.cookiesConfig)

	if simulate {
		args = append(args, "--simulate", "--quiet")
	}

	return args
}
