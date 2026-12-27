// Package ui provides the HTML UI routes and handlers for the service.
package ui

import (
	"fmt"
	"io"
	"net/http"
	"html/template"
	"net/url"
	"path/filepath"
	"sort"

	"github.com/jo-hoe/video-to-podcast-service/internal/core"
	"github.com/jo-hoe/video-to-podcast-service/internal/core/database"
	"github.com/jo-hoe/video-to-podcast-service/internal/server/requestutil"
	"github.com/jo-hoe/video-to-podcast-service/internal/server/api"
	"github.com/labstack/echo/v4"
)

// MainPageName is the filename of the UI landing page.
const MainPageName = "index.html"

// UIService exposes the HTML UI routes and handlers.
type UIService struct { //nolint:revive // stutter: UIService is the established public name used across packages
	coreservice *core.CoreService
}

// PodcastItemList is the view model passed to the item list templates.
type PodcastItemList struct {
	PodcastItems []*database.PodcastItem
	BaseURL      *url.URL
}

// NewUIService creates a new UIService.
func NewUIService(coreservice *core.CoreService) *UIService {
	return &UIService{
		coreservice: coreservice,
	}
}

// SetUIRoutes registers the UI routes on the given echo instance.
func (service *UIService) SetUIRoutes(e *echo.Echo) {
	// Create template with helper functions
	funcMap := template.FuncMap{
		"formatDuration":       formatDuration,
		"getFeedLink":          service.getFeedLink,
		"getFeedTitleFromPath": getFeedTitleFromPath,
	}

	e.Renderer = &Template{
		templates: template.Must(template.New("").Funcs(funcMap).ParseFS(templateFS, viewsPattern)),
	}
	// Set UI routes
	e.GET("/", service.rootRedirectHandler) // Redirect root to index.html
	e.GET(MainPageName, service.indexHandler)
	e.POST("/htmx/addItem", service.htmxAddItemHandler)
	e.GET("/htmx/items", service.htmxItemsHandler)
	e.GET("/icon.svg", service.iconHandler)
}

// rootRedirectHandler redirects root path to index.html
func (service *UIService) rootRedirectHandler(ctx echo.Context) error {
	return ctx.Redirect(http.StatusMovedPermanently, "/"+MainPageName) //nolint:wrapcheck // echo handler response
}

// Helper function to extract feed title from audio file path
func getFeedTitleFromPath(path string) string {
	// Assumes feed title is the parent directory of the audio file
	return filepath.Base(filepath.Dir(path))
}

func (service *UIService) buildItemList(ctx echo.Context) (*PodcastItemList, error) {
	podcastItems, err := service.coreservice.GetDatabaseService().GetAllPodcastItems()
	if err != nil {
		return nil, fmt.Errorf("getting podcast items: %w", err)
	}
	sort.Slice(podcastItems, func(i, j int) bool {
		return podcastItems[i].UpdatedAt.After(podcastItems[j].UpdatedAt)
	})
	if len(podcastItems) > 128 {
		podcastItems = podcastItems[:128]
	}
	return &PodcastItemList{
		PodcastItems: podcastItems,
		BaseURL:      requestutil.BaseURL(ctx),
	}, nil
}

func (service *UIService) indexHandler(ctx echo.Context) (err error) {
	data, err := service.buildItemList(ctx)
	if err != nil {
		return err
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

// New handler for HTMX single URL form
func (service *UIService) htmxAddItemHandler(ctx echo.Context) error {
	type SingleURL struct {
		URL string `json:"url" form:"url" validate:"required"`
	}
	var req SingleURL
	if err := ctx.Bind(&req); err != nil || req.URL == "" {
		return ctx.HTML(http.StatusBadRequest, "<span style='color:red'>Invalid or missing URL.</span>") //nolint:wrapcheck // echo handler response
	}
	if err := service.coreservice.DownloadItemsHandler(req.URL); err != nil {
		return ctx.HTML(http.StatusUnprocessableEntity, "<span style='color:red'>Could not process URL: "+err.Error()+"</span>") //nolint:wrapcheck // echo handler response
	}
	return ctx.HTML(http.StatusOK, "<span style='color:green'>Submitted successfully!</span>") //nolint:wrapcheck // echo handler response
}

// Icon handler to serve the embedded favicon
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

// Helper function to format duration from milliseconds to HH:MM:SS or MM:SS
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

// Helper function to generate feed link for a podcast item
func (service *UIService) getFeedLink(baseURL *url.URL, filePath string) string {
	return service.coreservice.GetLinkToFeed(baseURL, api.FeedsPath, filePath)
}
