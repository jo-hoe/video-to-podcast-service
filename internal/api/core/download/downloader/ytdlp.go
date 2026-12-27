package downloader

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/jo-hoe/video-to-podcast-service/internal/shared/config"
)

const (
	// LiveStatusKey is the yt-dlp field name for the live status of a video.
	LiveStatusKey = "live_status"
	// LiveStatusLiveValue is the yt-dlp live_status value for an active live stream.
	LiveStatusLiveValue = "is_live"
	// VideoURLID3Key is the ID3 tag yt-dlp uses to store the original video URL.
	VideoURLID3Key = "purl"
)

// AppendCookieArgs appends --cookies <path> to args when cookiesConfig is enabled
// and the cookie file exists on disk.
func AppendCookieArgs(args []string, cookiesConfig *config.Cookies) []string {
	if cookiesConfig == nil || !cookiesConfig.Enabled || cookiesConfig.CookiePath == "" {
		return args
	}
	if _, err := os.Stat(cookiesConfig.CookiePath); err == nil {
		slog.Info("using cookie file path", "path", cookiesConfig.CookiePath)
		return append(args, "--cookies", cookiesConfig.CookiePath)
	}
	slog.Warn("cookie file path specified but not found", "path", cookiesConfig.CookiePath)
	return args
}

// IsLiveFromOutput returns true if any non-empty line in the yt-dlp --print live_status
// output equals LiveStatusLiveValue, indicating the content is currently streaming live.
func IsLiveFromOutput(output []byte) bool {
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		if strings.TrimSpace(line) == LiveStatusLiveValue {
			return true
		}
	}
	return false
}

// FirstHTTPSLineFromOutput returns the first line starting with "https" from
// yt-dlp --print output, or an empty string if none is found.
func FirstHTTPSLineFromOutput(output []byte) string {
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		if strings.HasPrefix(line, "https") {
			return line
		}
	}
	return ""
}

// InfoJSON holds the subset of yt-dlp's --write-info-json output that we read
// locally after a download, so we do not have to re-fetch it over the network.
// Duration is intentionally NOT read from here: it is unreliable (and would be
// the pre-SponsorBlock length), so the accurate decoded length is obtained via
// mp3joiner.GetLengthInSeconds instead.
type InfoJSON struct {
	Thumbnail string `json:"thumbnail"`
	Timestamp int64  `json:"timestamp"`
}

// ParseInfoJSON reads and parses a yt-dlp info JSON file.
func ParseInfoJSON(infoJSONPath string) (*InfoJSON, error) {
	data, err := os.ReadFile(infoJSONPath) //nolint:gosec // path is controlled by internal callers only
	if err != nil {
		return nil, fmt.Errorf("failed to read info json %q: %w", infoJSONPath, err)
	}
	var info InfoJSON
	if err := json.Unmarshal(data, &info); err != nil {
		return nil, fmt.Errorf("failed to parse info json %q: %w", infoJSONPath, err)
	}
	return &info, nil
}

// FindInfoJSON locates the yt-dlp info JSON written alongside a downloaded audio
// file. yt-dlp writes "<base>.info.json" next to the media file when
// --write-info-json is used. It first tries the exact sibling name, then falls
// back to the first *.info.json in the same directory.
func FindInfoJSON(audioFilePath string) (string, error) {
	dir := filepath.Dir(audioFilePath)
	base := strings.TrimSuffix(filepath.Base(audioFilePath), filepath.Ext(audioFilePath))
	exact := filepath.Join(dir, base+".info.json")
	if _, err := os.Stat(exact); err == nil {
		return exact, nil
	}

	matches, err := filepath.Glob(filepath.Join(dir, "*.info.json"))
	if err != nil {
		return "", fmt.Errorf("failed to search for info json in %q: %w", dir, err)
	}
	if len(matches) == 0 {
		return "", fmt.Errorf("no info json found next to %q", audioFilePath)
	}
	return matches[0], nil
}

// LoadInfoJSON finds and parses the info JSON next to a downloaded audio file.
// On any failure it returns a nil pointer and logs a warning, so callers can
// gracefully degrade (continue without thumbnail, fall back to date tag).
func LoadInfoJSON(audioFilePath string) *InfoJSON {
	path, err := FindInfoJSON(audioFilePath)
	if err != nil {
		slog.Warn("could not locate yt-dlp info json, continuing without it", "audioFilePath", audioFilePath, "err", err)
		return nil
	}
	info, err := ParseInfoJSON(path)
	if err != nil {
		slog.Warn("could not parse yt-dlp info json, continuing without it", "path", path, "err", err)
		return nil
	}
	return info
}
