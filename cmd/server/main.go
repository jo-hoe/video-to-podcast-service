// Package main is the entry point for the video-to-podcast-service API server.
package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	apiserver "github.com/jo-hoe/video-to-podcast-service/internal/api"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/database"
	"github.com/jo-hoe/video-to-podcast-service/internal/shared/config"
)

func getConfigPath() string {
	if configPath := os.Getenv("CONFIG_PATH"); configPath != "" {
		return configPath
	}
	cwd, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	return filepath.Join(cwd, "config", "config.yaml")
}

func main() {
	tmpHandler := slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})
	slog.SetDefault(slog.New(tmpHandler))

	configPath := getConfigPath()
	cfg, err := config.LoadConfig(configPath)
	if err != nil {
		slog.Error("Failed to load config", "path", configPath, "err", err)
		panic(err)
	}

	level := parseLogLevel(cfg.LogLevel)
	handler := slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level})
	slog.SetDefault(slog.New(handler))

	databaseService, err := database.NewDatabase(cfg.Persistence.Database.ConnectionString, cfg.Persistence.Media.MediaPath)
	if err != nil {
		slog.Error("Failed to initialize database", "err", err)
		panic(err)
	}

	apiserver.StartAPIServer(databaseService, cfg)
}

// parseLogLevel maps a string to slog.Level with a safe default.
func parseLogLevel(lvl string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(lvl)) {
	case "debug":
		return slog.LevelDebug
	case "info":
		return slog.LevelInfo
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
