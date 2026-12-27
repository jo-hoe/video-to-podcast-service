package ui

import (
	"fmt"
	"log/slog"
	"strconv"

	"github.com/jo-hoe/video-to-podcast-service/internal/shared/config"
	"github.com/jo-hoe/video-to-podcast-service/internal/shared/httpserver"
)

// StartUIServer configures and starts the UI HTTP server. It blocks until the
// server exits. The UI talks to the API at cfg.APIBaseURL over HTTP.
func StartUIServer(cfg *config.Config) {
	e := httpserver.New()

	uiService := NewUIService(cfg.APIBaseURL)
	uiService.SetUIRoutes(e)

	port := strconv.Itoa(cfg.Port)
	slog.Info("starting UI server", "apiBaseURL", cfg.APIBaseURL)
	slog.Info(fmt.Sprintf("UI available at http://localhost:%s/%s", port, MainPageName))
	e.Logger.Fatal(e.Start(fmt.Sprintf(":%s", port)))
}
