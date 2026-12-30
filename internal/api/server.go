// Package apiserver wires up and starts the API HTTP server.
package apiserver

import (
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/jo-hoe/video-to-podcast-service/internal/api/core"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/database"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/handlers"
	"github.com/jo-hoe/video-to-podcast-service/internal/shared/config"
	"github.com/jo-hoe/video-to-podcast-service/internal/shared/httpserver"
	"github.com/jo-hoe/video-to-podcast-service/internal/shared/requestutil"

	"github.com/go-playground/validator"
	"github.com/labstack/echo/v4"
)

const (
	// jobCleanupInterval controls how often the janitor removes old terminal jobs.
	jobCleanupInterval = 5 * time.Minute
	// jobCleanupRetention matches the UI visibility window: jobs older than this are deleted.
	jobCleanupRetention = 10 * time.Minute
)

// StartAPIServer configures and starts the API HTTP server. It blocks until the
// server exits.
func StartAPIServer(databaseService database.DatabaseService, cfg *config.Config) {
	// Configure an explicit, trusted base URL for generated links if set.
	// When configured, client-supplied forwarded/host headers are ignored.
	if err := requestutil.SetPublicBaseURL(cfg.PublicBaseURL); err != nil {
		slog.Error("invalid publicBaseURL configuration", "value", cfg.PublicBaseURL, "err", err)
		panic(err)
	}

	// Mark any jobs left in-flight by a previous run as failed so they don't appear stuck.
	if n, err := databaseService.FailInterruptedJobs(); err != nil {
		slog.Error("failed to mark interrupted jobs", "err", err)
	} else if n > 0 {
		slog.Info("marked interrupted jobs as failed", "count", n)
	}

	// Run once immediately to clear aged terminal jobs left over from before the restart.
	cleanupTerminalJobs(databaseService)

	// Background janitor: periodically delete terminal jobs older than the retention window.
	go func() {
		ticker := time.NewTicker(jobCleanupInterval)
		defer ticker.Stop()
		for range ticker.C {
			cleanupTerminalJobs(databaseService)
		}
	}()

	e := httpserver.New()
	e.Validator = &genericValidator{Validator: validator.New()}

	coreService := core.NewCoreService(databaseService, cfg.Persistence.Media.MediaPath, &cfg.Persistence.Cookies, &cfg.Persistence.Media, &cfg.YtDlp)

	defaultPortStr := strconv.Itoa(cfg.Port)
	apiService := handlers.NewAPIService(coreService, defaultPortStr)
	apiService.SetAPIRoutes(e)

	port := strconv.Itoa(cfg.Port)
	slog.Info("starting API server")
	slog.Info(fmt.Sprintf("Explore all feeds via API at http://localhost:%s/%s", port, handlers.FeedsPath))
	e.Logger.Fatal(e.Start(fmt.Sprintf(":%s", port)))
}

// cleanupTerminalJobs deletes terminal jobs older than jobCleanupRetention.
func cleanupTerminalJobs(db database.DatabaseService) {
	cutoff := time.Now().UTC().Add(-jobCleanupRetention)
	if n, err := db.DeleteTerminalJobsBefore(cutoff); err != nil {
		slog.Error("failed to delete terminal jobs", "err", err)
	} else if n > 0 {
		slog.Info("deleted terminal jobs", "count", n)
	}
}

type genericValidator struct {
	Validator *validator.Validate
}

func (gv *genericValidator) Validate(i any) error {
	if err := gv.Validator.Struct(i); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, fmt.Sprintf("received invalid request body: %v", err)) //nolint:wrapcheck // echo handler response
	}
	return nil
}
