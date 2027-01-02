package core

import (
	"net/url"
	"time"

	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/database"
	"github.com/jo-hoe/video-to-podcast-service/internal/shared/config"
)

// Service is the interface that the API layer depends on.
type Service interface {
	GetDatabaseService() database.DatabaseService
	GetAudioSourceDirectory() string
	GetCookieConfig() *config.Cookies
	GetFeedDirectory(audioFilePath string) (string, error)
	GetLinkToFeed(baseURL *url.URL, apiPath string, audioFilePath string) string
	GetLinkToAudioFile(baseURL *url.URL, apiPath string, audioFilePath string) string
	DeletePodcastItem(id string) error
	// CancelJob stops an in-progress job, kills any running yt-dlp process, and
	// removes the job row from the database. Returns an error if the job is not
	// found or is already in a terminal stage.
	CancelJob(id string) error
	DownloadItemsHandler(url string) error
	// GetActiveJobs returns current and recently-finished jobs for display in the UI.
	GetActiveJobs(retention time.Duration) ([]*database.Job, error)
}
