// Package download selects the appropriate audio downloader for a given URL.
package download

import (
	"fmt"

	"github.com/jo-hoe/video-to-podcast-service/internal/shared/config"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/download/downloader"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/download/twitch"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/download/youtube"
)

// ErrIsVideoSupported is the format string for the error returned when no downloader supports a URL.
const ErrIsVideoSupported = "this downloader is not responsible for this URL '%s'"

// GetVideoDownloader returns the first AudioDownloader that supports the given URL, or an error if none do.
func GetVideoDownloader(url string, cookiesConfig *config.Cookies, mediaConfig *config.Media, ytDlpConfig *config.YtDlp) (downloader.AudioDownloader, error) {
	twitchAudioDownloader := twitch.NewTwitchAudioDownloader(cookiesConfig, mediaConfig)
	if twitchAudioDownloader.IsVideoSupported(url) {
		return twitchAudioDownloader, nil
	}

	youtubeAudioDownloader := youtube.NewYoutubeAudioDownloader(cookiesConfig, mediaConfig, ytDlpConfig)
	if youtubeAudioDownloader.IsVideoSupported(url) {
		return youtubeAudioDownloader, nil
	}

	return nil, fmt.Errorf(ErrIsVideoSupported, url)
}
