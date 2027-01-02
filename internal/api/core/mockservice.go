package core

import (
	"fmt"
	"net/url"
	"time"

	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/database"
	"github.com/jo-hoe/video-to-podcast-service/internal/shared/config"
)

// MockService is a test double for Service. Override fields to inject specific behaviour;
// zero values produce safe no-op defaults.
type MockService struct {
	DatabaseService          database.DatabaseService
	AudioSourceDirectory     string
	CookieConfig             *config.Cookies
	DownloadItemsHandlerFunc func(url string) error
	DeletePodcastItemFunc    func(id string) error
	CancelJobFunc            func(id string) error
	GetFeedDirectoryFunc     func(audioFilePath string) (string, error)
	GetActiveJobsFunc        func(retention time.Duration) ([]*database.Job, error)
}

// NewMockService returns a MockService backed by a MockDatabase.
func NewMockService() *MockService {
	return &MockService{
		DatabaseService: database.NewMockDatabase(),
	}
}

// GetDatabaseService returns the configured database service.
func (m *MockService) GetDatabaseService() database.DatabaseService {
	return m.DatabaseService
}

// GetAudioSourceDirectory returns the configured audio source directory.
func (m *MockService) GetAudioSourceDirectory() string {
	return m.AudioSourceDirectory
}

// GetCookieConfig returns the configured cookie config.
func (m *MockService) GetCookieConfig() *config.Cookies {
	return m.CookieConfig
}

// GetFeedDirectory returns a feed directory, or delegates to GetFeedDirectoryFunc if set.
func (m *MockService) GetFeedDirectory(audioFilePath string) (string, error) {
	if m.GetFeedDirectoryFunc != nil {
		return m.GetFeedDirectoryFunc(audioFilePath)
	}
	return "", nil
}

// GetLinkToFeed returns an empty string for the mock.
func (m *MockService) GetLinkToFeed(_ *url.URL, _ string, _ string) string {
	return ""
}

// GetLinkToAudioFile returns an empty string for the mock.
func (m *MockService) GetLinkToAudioFile(_ *url.URL, _ string, _ string) string {
	return ""
}

// DeletePodcastItem deletes an item, or delegates to DeletePodcastItemFunc if set.
func (m *MockService) DeletePodcastItem(id string) error {
	if m.DeletePodcastItemFunc != nil {
		return m.DeletePodcastItemFunc(id)
	}
	return nil
}

// CancelJob cancels a job, or delegates to CancelJobFunc if set.
func (m *MockService) CancelJob(id string) error {
	if m.CancelJobFunc != nil {
		return m.CancelJobFunc(id)
	}
	return nil
}

// DownloadItemsHandler handles a download request, or delegates to DownloadItemsHandlerFunc if set.
func (m *MockService) DownloadItemsHandler(url string) error {
	if m.DownloadItemsHandlerFunc != nil {
		return m.DownloadItemsHandlerFunc(url)
	}
	return nil
}

// GetActiveJobs returns active jobs, or delegates to GetActiveJobsFunc if set.
func (m *MockService) GetActiveJobs(retention time.Duration) ([]*database.Job, error) {
	if m.GetActiveJobsFunc != nil {
		return m.GetActiveJobsFunc(retention)
	}
	jobs, err := m.DatabaseService.GetActiveJobs(retention)
	if err != nil {
		return nil, fmt.Errorf("getting active jobs: %w", err)
	}
	return jobs, nil
}
