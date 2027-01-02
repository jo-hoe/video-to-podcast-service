// Package handlers provides the HTTP API routes and handlers for the service.
package handlers

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/jo-hoe/gofeedx"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/core"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/feed"
	"github.com/jo-hoe/video-to-podcast-service/internal/shared/requestutil"
	"github.com/labstack/echo/v4"
)

const (
	apiVersion   = "v1/"
	addItemPaths = apiVersion + "addItems"

	// FeedsPath is the API path for listing and accessing feeds.
	FeedsPath = apiVersion + "feeds"

	// ItemsPath is the API path for listing podcast items as JSON (consumed by the UI).
	ItemsPath = apiVersion + "items"

	// JobsPath is the API path for listing active/recent download jobs.
	JobsPath = apiVersion + "jobs"

	// maxItemsReturned caps the number of items returned by the items endpoint.
	maxItemsReturned = 128
)

// APIService exposes the HTTP API routes and handlers.
type APIService struct { //nolint:revive // stutter: APIService is the established public name used across packages
	coreService core.Service
	defaultPort string
	// failedJobTTL is the retention window for failed/skipped jobs in the UI.
	failedJobTTL time.Duration
}

// DownloadItem represents a single URL to download.
type DownloadItem struct {
	URL string `json:"url" validate:"required"`
}

// DownloadItems represents a batch of URLs to download.
type DownloadItems struct {
	URLS []string `json:"urls" validate:"required"`
}

// NewAPIService creates a new APIService with the given failed-job retention TTL.
func NewAPIService(coreservice core.Service, defaultPort string, failedJobTTL time.Duration) *APIService {
	return &APIService{
		coreService:  coreservice,
		defaultPort:  defaultPort,
		failedJobTTL: failedJobTTL,
	}
}

// SetAPIRoutes registers the API routes on the given echo instance.
func (service *APIService) SetAPIRoutes(e *echo.Echo) {
	// API routes
	e.POST(addItemPaths, service.addItemsHandler)
	e.GET(FeedsPath, service.feedsHandler)
	e.GET(ItemsPath, service.itemsHandler)
	e.GET(JobsPath, service.jobsHandler)
	e.DELETE(fmt.Sprintf("%s%s", JobsPath, "/:jobID"), service.cancelJobHandler)
	e.GET(fmt.Sprintf("%s%s", FeedsPath, "/:feedTitle/rss.xml"), service.feedHandler)
	e.GET(fmt.Sprintf("%s%s", FeedsPath, "/:feedTitle/:audioFileName"), service.audioFileHandler)
	e.DELETE(fmt.Sprintf("%s%s", FeedsPath, "/:feedTitle/:podcastItemID"), service.deleteFeedItem)

	// Health endpoint for Kubernetes probes
	e.GET(HealthPath, service.healthHandler)

	// Set probe route
	e.GET(ProbePath, service.probeHandler)
}

func (service *APIService) deleteFeedItem(ctx echo.Context) error {
	podcastItemID := ctx.Param("podcastItemID")
	feedTitle := ctx.Param("feedTitle")
	validationError := service.validateItemPathComponents(podcastItemID, feedTitle)
	if validationError != nil {
		return validationError
	}

	err := service.coreService.DeletePodcastItem(podcastItemID)
	if err != nil {
		slog.Error("failed to delete podcast item", "podcastItemID", podcastItemID, "err", err)
		return echo.NewHTTPError(http.StatusInternalServerError, "Failed to delete podcast item.") //nolint:wrapcheck // echo handler response
	}

	return ctx.NoContent(http.StatusOK) //nolint:wrapcheck // echo handler response
}

func (service *APIService) validateItemPathComponents(podcastItemID string, feedTitle string) *echo.HTTPError {
	// validate podcastItemID
	if podcastItemID == "" {
		slog.Warn("podcastItemID is required for validation")
		return echo.NewHTTPError(http.StatusBadRequest, "podcastItemID is required")
	}

	databaseService := service.coreService.GetDatabaseService()
	podcastItem, err := databaseService.GetPodcastItemByID(podcastItemID)
	if err != nil || podcastItem == nil {
		slog.Warn("no podcast item found", "podcastItemID", podcastItemID)
		return echo.NewHTTPError(http.StatusBadRequest, "invalid podcast item")
	}

	// validate feedTitle
	if feedTitle == "" {
		slog.Warn("feedTitle is required for validation")
		return echo.NewHTTPError(http.StatusBadRequest, "feedTitle is required")
	}

	feedDirectory, err := service.coreService.GetFeedDirectory(podcastItem.AudioFilePath)
	if err != nil {
		slog.Warn("feed item not found (feed directory error)", "podcastItemID", podcastItemID)
		return echo.NewHTTPError(http.StatusNotFound, "feed item not found")
	}

	// Normalize both for comparison (case-insensitive, unescape)
	normFeedTitle, _ := url.PathUnescape(feedTitle)
	normFeedDirectory, _ := url.PathUnescape(feedDirectory)
	if !equalPath(normFeedTitle, normFeedDirectory) {
		slog.Warn("feed item not found (feed title mismatch)", "podcastItemID", podcastItemID)
		return echo.NewHTTPError(http.StatusNotFound, "feed item not found")
	}

	return nil
}

func (service *APIService) feedsHandler(ctx echo.Context) (err error) {
	baseURL := requestutil.BaseURL(ctx)
	feeds, err := service.getFeedService().GetFeeds(baseURL)
	if err != nil {
		slog.Error("failed to get feeds", "err", err)
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to get feeds") //nolint:wrapcheck // echo handler response
	}

	result := make([]string, 0)
	for _, feed := range feeds {
		result = append(result, feed.Link.Href)
	}

	return ctx.JSON(http.StatusOK, result) //nolint:wrapcheck // echo handler response
}

// Item is the JSON representation of a podcast item returned by the items endpoint.
// Feed and audio links are built server-side so the UI needs no link-construction logic.
type Item struct {
	ID                     string    `json:"id"`
	Title                  string    `json:"title"`
	Author                 string    `json:"author"`
	Thumbnail              string    `json:"thumbnail"`
	VideoURL               string    `json:"video_url"`
	DurationInMilliseconds int64     `json:"duration_in_milliseconds"`
	AudioFilePath          string    `json:"audio_file_path"`
	FeedLink               string    `json:"feed_link"`
	AudioLink              string    `json:"audio_link"`
	UpdatedAt              time.Time `json:"updated_at"`
}

// itemsHandler returns the podcast items as JSON, newest first, capped at
// maxItemsReturned. This is the UI's data source (the UI is a pure HTTP client).
func (service *APIService) itemsHandler(ctx echo.Context) error {
	baseURL := requestutil.BaseURL(ctx)
	items, err := service.coreService.GetDatabaseService().GetAllPodcastItems()
	if err != nil {
		slog.Error("failed to get podcast items", "err", err)
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to get items") //nolint:wrapcheck // echo handler response
	}

	sort.Slice(items, func(i, j int) bool {
		return items[i].UpdatedAt.After(items[j].UpdatedAt)
	})
	if len(items) > maxItemsReturned {
		items = items[:maxItemsReturned]
	}

	result := make([]Item, 0, len(items))
	for _, item := range items {
		result = append(result, Item{
			ID:                     item.ID,
			Title:                  item.Title,
			Author:                 item.Author,
			Thumbnail:              item.Thumbnail,
			VideoURL:               item.VideoURL,
			DurationInMilliseconds: item.DurationInMilliseconds,
			AudioFilePath:          item.AudioFilePath,
			FeedLink:               service.coreService.GetLinkToFeed(baseURL, FeedsPath, item.AudioFilePath),
			AudioLink:              service.coreService.GetLinkToAudioFile(baseURL, FeedsPath, item.AudioFilePath),
			UpdatedAt:              item.UpdatedAt,
		})
	}

	return ctx.JSON(http.StatusOK, result) //nolint:wrapcheck // echo handler response
}

func (service *APIService) addItemsHandler(ctx echo.Context) (err error) {
	downloadItems := new(DownloadItems)
	if err = ctx.Bind(downloadItems); err != nil {
		slog.Error("failed to bind download items", "err", err)
		return echo.NewHTTPError(http.StatusBadRequest, "invalid request body") //nolint:wrapcheck // echo handler response
	}
	if err = ctx.Validate(downloadItems); err != nil {
		slog.Error("failed to validate download items", "err", err)
		return echo.NewHTTPError(http.StatusBadRequest, "invalid request data") //nolint:wrapcheck // echo handler response
	}

	var failedURLs []string
	for _, u := range downloadItems.URLS {
		if err = service.coreService.DownloadItemsHandler(u); err != nil {
			slog.Error("failed to handle download", "url", u, "err", err)
			failedURLs = append(failedURLs, u)
		}
	}

	if len(failedURLs) > 0 {
		return echo.NewHTTPError(http.StatusBadRequest, map[string]any{ //nolint:wrapcheck // echo handler response
			"message":     "one or more URLs could not be processed",
			"failed_urls": failedURLs,
		})
	}

	// 202 Accepted: the URLs have been queued; progress is tracked via GET /v1/jobs.
	return ctx.NoContent(http.StatusAccepted) //nolint:wrapcheck // echo handler response
}

// JobView is the JSON representation of a download job returned by the jobs endpoint.
type JobView struct {
	ID           string    `json:"id"`
	ParentURL    string    `json:"parent_url"`
	VideoURL     string    `json:"video_url"`
	Title        string    `json:"title"`
	Stage        string    `json:"stage"`
	ErrorMessage string    `json:"error_message,omitempty"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// jobsHandler returns active and recently-failed/skipped download jobs as JSON.
// Done jobs are excluded — the podcast item in the list is the visible record of success.
func (service *APIService) jobsHandler(ctx echo.Context) error {
	jobs, err := service.coreService.GetActiveJobs(service.failedJobTTL)
	if err != nil {
		slog.Error("failed to get active jobs", "err", err)
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to get jobs") //nolint:wrapcheck // echo handler response
	}

	result := make([]JobView, 0, len(jobs))
	for _, j := range jobs {
		result = append(result, JobView{
			ID:           j.ID,
			ParentURL:    j.ParentURL,
			VideoURL:     j.VideoURL,
			Title:        j.Title,
			Stage:        string(j.Stage),
			ErrorMessage: j.ErrorMessage,
			UpdatedAt:    j.UpdatedAt,
		})
	}
	return ctx.JSON(http.StatusOK, result) //nolint:wrapcheck // echo handler response
}

// cancelJobHandler stops an in-progress job and removes it from the job list.
// It returns 200 on success, 404 if the job is not found or already terminal.
func (service *APIService) cancelJobHandler(ctx echo.Context) error {
	jobID := ctx.Param("jobID")
	if jobID == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "jobID is required") //nolint:wrapcheck // echo handler response
	}

	if err := service.coreService.CancelJob(jobID); err != nil {
		slog.Warn("cancel job failed", "jobID", jobID, "err", err)
		return echo.NewHTTPError(http.StatusNotFound, "job not found or already finished") //nolint:wrapcheck // echo handler response
	}

	return ctx.NoContent(http.StatusOK) //nolint:wrapcheck // echo handler response
}

func (service *APIService) feedHandler(ctx echo.Context) (err error) {
	feedTitle, err := service.getPathAttributeValue(ctx, "feedTitle")
	if err != nil {
		return err
	}
	baseURL := requestutil.BaseURL(ctx)
	result, err := service.getFeed(baseURL, feedTitle)
	if err != nil {
		slog.Error("failed to get feed", "feedTitle", feedTitle, "err", err)
		return echo.NewHTTPError(http.StatusNotFound, "feed not found") //nolint:wrapcheck // echo handler response
	}

	psp, err := gofeedx.ToPSP(result)
	if err != nil {
		slog.Error("failed to generate PSP", "feedTitle", feedTitle, "err", err)
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to generate PSP") //nolint:wrapcheck // echo handler response
	}
	ctx.Response().Header().Set(echo.HeaderContentType, "application/rss+xml; charset=utf-8")
	if _, err = ctx.Response().Writer.Write([]byte(psp)); err != nil {
		return fmt.Errorf("writing feed response: %w", err)
	}
	return nil
}

func (service *APIService) audioFileHandler(ctx echo.Context) (err error) {
	decodedFeedTitle, err := service.getPathAttributeValue(ctx, "feedTitle")
	if err != nil {
		slog.Error("failed to get feedTitle from path", "err", err)
		return echo.NewHTTPError(http.StatusBadRequest, "invalid feed title") //nolint:wrapcheck // echo handler response
	}
	decodedAudioFileName, err := service.getPathAttributeValue(ctx, "audioFileName")
	if err != nil {
		slog.Error("failed to get audioFileName from path", "err", err)
		return echo.NewHTTPError(http.StatusBadRequest, "invalid audio file name") //nolint:wrapcheck // echo handler response
	}

	expectedPath := filepath.Clean(filepath.Join(service.coreService.GetAudioSourceDirectory(), decodedFeedTitle, decodedAudioFileName))

	// Confine the resolved path to the media root to prevent path traversal
	// (e.g. "..%2F..%2Fetc%2Fpasswd"). This is the primary control; the DB
	// membership check below is a secondary defense.
	root := filepath.Clean(service.coreService.GetAudioSourceDirectory())
	if expectedPath != root && !isWithinRoot(expectedPath, root) {
		slog.Warn("rejected path outside media root", "feedTitle", decodedFeedTitle, "audioFileName", decodedAudioFileName)
		return echo.NewHTTPError(http.StatusBadRequest, "invalid audio file path") //nolint:wrapcheck // echo handler response
	}

	podcastItems, err := service.coreService.GetDatabaseService().GetAllPodcastItems()
	if err != nil {
		slog.Error("failed to retrieve podcast items", "err", err)
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to retrieve podcast items") //nolint:wrapcheck // echo handler response
	}

	foundItem := false
	// loop through all podcast items to find the one with the expected audio file path
	// this can be optimized by introducing a dedicated method in the database service to find a podcast item by its audio file path
	for _, item := range podcastItems {
		if equalPath(item.AudioFilePath, expectedPath) {
			foundItem = true
			break
		}
	}
	if !foundItem {
		slog.Warn("audio file not found", "feedTitle", decodedFeedTitle, "audioFileName", decodedAudioFileName)
		return echo.NewHTTPError(http.StatusNotFound, "audio file not found") //nolint:wrapcheck // echo handler response
	}

	return ctx.File(expectedPath) //nolint:wrapcheck // echo handler response
}

// equalPath compares two paths for equality, case-insensitive on Windows, and normalizes separators.
func equalPath(a, b string) bool {
	ca := filepath.Clean(a)
	cb := filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

// isWithinRoot reports whether cleanPath is contained within root (which must
// already be cleaned). Comparison is case-insensitive on Windows to match equalPath.
func isWithinRoot(cleanPath, root string) bool {
	prefix := root + string(os.PathSeparator)
	if runtime.GOOS == "windows" {
		return strings.HasPrefix(strings.ToLower(cleanPath), strings.ToLower(prefix))
	}
	return strings.HasPrefix(cleanPath, prefix)
}

// getPathAttributeValue returns a decoded path parameter or an error if missing/invalid.
func (*APIService) getPathAttributeValue(ctx echo.Context, attributeName string) (string, error) {
	value := ctx.Param(attributeName)
	if value == "" {
		return "", echo.NewHTTPError(http.StatusBadRequest, attributeName+" is required") //nolint:wrapcheck // echo handler response
	}
	unescaped, err := url.PathUnescape(value)
	if err != nil {
		return "", fmt.Errorf("unescaping path attribute %q: %w", attributeName, err)
	}
	return unescaped, nil
}

func (service *APIService) getFeed(baseURL *url.URL, feedTitle string) (result *gofeedx.Feed, err error) {
	if feedTitle == "" {
		return nil, echo.NewHTTPError(http.StatusBadRequest, "feedTitle is required") //nolint:wrapcheck // echo handler response
	}

	feedItems, err := service.getFeedService().GetFeeds(baseURL)
	if err != nil {
		return nil, fmt.Errorf("getting feeds: %w", err)
	}

	for _, feed := range feedItems {
		if feed.Title == feedTitle {
			result = feed
			break
		}
	}

	if result == nil {
		return nil, echo.NewHTTPError(http.StatusNotFound, "feed not found") //nolint:wrapcheck // echo handler response
	}

	return result, nil
}

func (service *APIService) probeHandler(ctx echo.Context) (err error) {
	return ctx.NoContent(http.StatusOK) //nolint:wrapcheck // echo handler response
}

func (service *APIService) getFeedService() *feed.FeedService {
	return feed.NewFeedService(service.coreService, service.defaultPort, FeedsPath)
}