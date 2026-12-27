// Package main is the entry point for the video-to-podcast-service UI server.
// The UI is a standalone HTTP server that renders data fetched from the API; it
// has no database or core-service dependencies.
package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/jo-hoe/video-to-podcast-service/internal/shared/config"
	"github.com/jo-hoe/video-to-podcast-service/internal/ui"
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
	cfg, err := config.LoadConfigUI(configPath)
	if err != nil {
		slog.Error("Failed to load config", "path", configPath, "err", err)
		panic(err)
	}

	level := parseLogLevel(cfg.LogLevel)
	handler := slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level})
	slog.SetDefault(slog.New(handler))

	ui.StartUIServer(cfg)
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
