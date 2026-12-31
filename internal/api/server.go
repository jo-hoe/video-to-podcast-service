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
	// jobCleanupInterval controls how often the janitor runs.
	jobCleanupInterval = 5 * time.Minute
	// doneJobRetention is the short window for cleaning up 'done' jobs. Done jobs are
	// hidden from the UI immediately (the podcast item is the visible record), so they
	// only need to stay around long enough to avoid orphaned rows.
	doneJobRetention = 10 * time.Minute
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

	failedTTL := cfg.FailedJobTTL()
	slog.Info("job retention", "failedTTL", failedTTL, "doneRetention", doneJobRetention)

	// Mark any jobs left in-flight by a previous run as failed so they don't appear stuck.
	if n, err := databaseService.FailInterruptedJobs(); err != nil {
		slog.Error("failed to mark interrupted jobs", "err", err)
	} else if n > 0 {
		slog.Info("marked interrupted jobs as failed", "count", n)
	}

	// Run once immediately to clear aged jobs left over from before the restart.
	cleanupJobs(databaseService, failedTTL)

	// Background janitor: periodically delete old jobs using per-category cutoffs.
	go func() {
		ticker := time.NewTicker(jobCleanupInterval)
		defer ticker.Stop()
		for range ticker.C {
			cleanupJobs(databaseService, failedTTL)
		}
	}()

	e := httpserver.New()
	e.Validator = &genericValidator{Validator: validator.New()}

	coreService := core.NewCoreService(databaseService, cfg.Persistence.Media.MediaPath, &cfg.Persistence.Cookies, &cfg.Persistence.Media, &cfg.YtDlp)

	defaultPortStr := strconv.Itoa(cfg.Port)
	apiService := handlers.NewAPIService(coreService, defaultPortStr, failedTTL)
	apiService.SetAPIRoutes(e)

	port := strconv.Itoa(cfg.Port)
	slog.Info("starting API server")
	slog.Info(fmt.Sprintf("Explore all feeds via API at http://localhost:%s/%s", port, handlers.FeedsPath))
	e.Logger.Fatal(e.Start(fmt.Sprintf(":%s", port)))
}

// cleanupJobs deletes aged jobs using per-category retention windows:
//   - done jobs: removed after doneJobRetention (short, since they're hidden from UI immediately)
//   - failed/skipped: removed after failedTTL (configurable, default 24h)
func cleanupJobs(db database.DatabaseService, failedTTL time.Duration) {
	doneCutoff := time.Now().UTC().Add(-doneJobRetention)
	if n, err := db.DeleteDoneJobsBefore(doneCutoff); err != nil {
		slog.Error("failed to delete done jobs", "err", err)
	} else if n > 0 {
		slog.Info("deleted done jobs", "count", n)
	}

	failedCutoff := time.Now().UTC().Add(-failedTTL)
	if n, err := db.DeleteTerminalJobsBefore(failedCutoff); err != nil {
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
