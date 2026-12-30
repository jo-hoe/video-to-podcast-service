// Package ui provides the HTML UI routes and handlers for the service.
// The UI is a pure HTTP client of the API: it holds no core service or database
// access and talks to the API over HTTP via the configured API base URL.
package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"time"

	"github.com/jo-hoe/video-to-podcast-service/internal/ui/client"
	"github.com/labstack/echo/v4"
)

// MainPageName is the filename of the UI landing page.
const MainPageName = "index.html"

// UIService exposes the HTML UI routes and handlers. It renders data fetched from
// the API over HTTP; it has no direct database or core-service access.
type UIService struct { //nolint:revive // stutter: UIService is the established public name used across packages
	api *client.Client
}

// Item mirrors the API's items response (the UI↔API contract). The UI only needs
// the fields the templates render; links are built server-side by the API.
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

// Job mirrors the API's jobs response for display in the Processing section.
type Job struct {
	ID           string    `json:"id"`
	ParentURL    string    `json:"parent_url"`
	VideoURL     string    `json:"video_url"`
	Title        string    `json:"title"`
	Stage        string    `json:"stage"`
	ErrorMessage string    `json:"error_message"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// PodcastItemList is the view model passed to the item list templates.
type PodcastItemList struct {
	PodcastItems []Item
}

// JobList is the view model passed to the jobs fragment template.
type JobList struct {
	Jobs []Job
}

// IndexData is the combined view model for the index page (items + jobs).
type IndexData struct {
	PodcastItems []Item
	Jobs         []Job
}

// NewUIService creates a new UIService that talks to the API at apiBaseURL.
func NewUIService(apiBaseURL string) *UIService {
	return &UIService{
		api: client.New(apiBaseURL, &http.Client{Timeout: 30 * time.Second}),
	}
}

// SetUIRoutes registers the UI routes on the given echo instance.
func (service *UIService) SetUIRoutes(e *echo.Echo) {
	funcMap := template.FuncMap{
		"formatDuration":       formatDuration,
		"getFeedTitleFromPath": getFeedTitleFromPath,
	}

	e.Renderer = &Template{
		templates: template.Must(template.New("").Funcs(funcMap).ParseFS(templateFS, viewsPattern)),
	}
	e.GET("/", service.rootRedirectHandler)
	e.GET(MainPageName, service.indexHandler)
	e.GET("/healthz", service.healthzHandler)
	e.POST("/htmx/addItem", service.htmxAddItemHandler)
	e.GET("/htmx/items", service.htmxItemsHandler)
	e.GET("/htmx/jobs", service.htmxJobsHandler)
	e.GET("/icon.svg", service.iconHandler)
}

// healthzHandler is the UI's own liveness/readiness check. It deliberately does
// NOT call the API, so an API outage cannot take the UI pods NotReady or trigger
// a liveness restart (the UI process being up is what this reports).
func (service *UIService) healthzHandler(ctx echo.Context) error {
	return ctx.String(http.StatusOK, "ok") //nolint:wrapcheck // echo handler response
}

// rootRedirectHandler redirects root path to index.html
func (service *UIService) rootRedirectHandler(ctx echo.Context) error {
	return ctx.Redirect(http.StatusMovedPermanently, "/"+MainPageName) //nolint:wrapcheck // echo handler response
}

// getFeedTitleFromPath extracts the feed title (parent directory) from an audio file path.
func getFeedTitleFromPath(path string) string {
	return filepath.Base(filepath.Dir(path))
}

func (service *UIService) buildItemList(ctx echo.Context) (*PodcastItemList, error) {
	var items []Item
	if err := service.api.GetJSON(ctx.Request().Context(), "v1/items", &items); err != nil {
		return nil, fmt.Errorf("fetching items from API: %w", err)
	}
	return &PodcastItemList{PodcastItems: items}, nil
}

func (service *UIService) buildJobList(ctx echo.Context) (*JobList, error) {
	var jobs []Job
	if err := service.api.GetJSON(ctx.Request().Context(), "v1/jobs", &jobs); err != nil {
		return nil, fmt.Errorf("fetching jobs from API: %w", err)
	}
	return &JobList{Jobs: jobs}, nil
}

func (service *UIService) indexHandler(ctx echo.Context) error {
	items, err := service.buildItemList(ctx)
	if err != nil {
		// Degrade gracefully: the page still renders (empty list) if the API is
		// unavailable, rather than returning a 500. The polling /htmx/items
		// fragment will populate the list once the API recovers.
		slog.Warn("could not load items for index page, rendering empty list", "err", err)
		items = &PodcastItemList{}
	}
	jobs, err := service.buildJobList(ctx)
	if err != nil {
		jobs = &JobList{}
	}
	data := &IndexData{
		PodcastItems: items.PodcastItems,
		Jobs:         jobs.Jobs,
	}
	return ctx.Render(http.StatusOK, "index", data) //nolint:wrapcheck // echo handler response
}

// htmxItemsHandler renders only the items list fragment for polling-based auto-refresh.
func (service *UIService) htmxItemsHandler(ctx echo.Context) error {
	data, err := service.buildItemList(ctx)
	if err != nil {
		return ctx.HTML(http.StatusInternalServerError, "<p>Error loading items.</p>") //nolint:wrapcheck // echo handler response
	}
	return ctx.Render(http.StatusOK, "items", data) //nolint:wrapcheck // echo handler response
}

// htmxJobsHandler renders the jobs progress fragment for polling-based auto-refresh.
func (service *UIService) htmxJobsHandler(ctx echo.Context) error {
	data, err := service.buildJobList(ctx)
	if err != nil {
		// Return empty job list rather than an error so the section stays quiet.
		data = &JobList{Jobs: nil}
	}
	return ctx.Render(http.StatusOK, "jobs", data) //nolint:wrapcheck // echo handler response
}

// htmxAddItemHandler forwards a single URL submission to the API's addItems endpoint.
func (service *UIService) htmxAddItemHandler(ctx echo.Context) error {
	type singleURL struct {
		URL string `json:"url" form:"url" validate:"required"`
	}
	var req singleURL
	if err := ctx.Bind(&req); err != nil || req.URL == "" {
		return ctx.HTML(http.StatusBadRequest, "<span style='color:red'>Invalid or missing URL.</span>") //nolint:wrapcheck // echo handler response
	}

	payload, err := json.Marshal(map[string][]string{"urls": {req.URL}})
	if err != nil {
		return ctx.HTML(http.StatusInternalServerError, "<span style='color:red'>Internal error.</span>") //nolint:wrapcheck // echo handler response
	}
	if err := service.api.Post(ctx.Request().Context(), "v1/addItems", bytes.NewReader(payload)); err != nil {
		return ctx.HTML(http.StatusUnprocessableEntity, "<span style='color:red'>Could not process URL: "+err.Error()+"</span>") //nolint:wrapcheck // echo handler response
	}
	return ctx.HTML(http.StatusOK, "<span style='color:green'>Queued for processing!</span>") //nolint:wrapcheck // echo handler response
}

// iconHandler serves the embedded favicon.
func (service *UIService) iconHandler(ctx echo.Context) error {
	file, err := templateFS.Open("views/icon.svg")
	if err != nil {
		return ctx.NoContent(http.StatusNotFound) //nolint:wrapcheck // echo handler response
	}
	defer func() {
		if cerr := file.Close(); cerr != nil {
			ctx.Logger().Errorf("failed to close icon file: %v", cerr)
		}
	}()

	ctx.Response().Header().Set(echo.HeaderContentType, "image/svg+xml")
	if _, err = io.Copy(ctx.Response().Writer, file); err != nil {
		return fmt.Errorf("copying icon to response: %w", err)
	}
	return nil
}

// formatDuration formats a duration in milliseconds as HH:MM:SS or MM:SS.
func formatDuration(milliseconds int64) string {
	totalSeconds := milliseconds / 1000
	hours := totalSeconds / 3600
	minutes := (totalSeconds % 3600) / 60
	seconds := totalSeconds % 60

	if hours > 0 {
		return fmt.Sprintf("%d:%02d:%02d", hours, minutes, seconds)
	}
	return fmt.Sprintf("%d:%02d", minutes, seconds)
}
