// Package config loads and resolves the application configuration from YAML.
package config

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config represents the application configuration
type Config struct {
	Port          int         `yaml:"port"`
	LogLevel      string      `yaml:"logLevel"`
	PublicBaseURL string      `yaml:"publicBaseURL"`
	// APIBaseURL is the in-cluster URL the UI server uses to reach the API
	// (server-side calls). It is distinct from PublicBaseURL, which is used for
	// links rendered into HTML for the browser. Only the UI binary uses this.
	APIBaseURL  string      `yaml:"apiBaseURL"`
	Persistence Persistence `yaml:"persistence"`
	YtDlp       YtDlp       `yaml:"ytDlp"`
	Jobs        Jobs        `yaml:"jobs"`
}

// YtDlp holds yt-dlp specific configuration
type YtDlp struct {
	Verbose bool `yaml:"verbose"`
}

// Persistence holds all persistence-related configuration
type Persistence struct {
	Database Database `yaml:"database"`
	Cookies  Cookies  `yaml:"cookies"`
	Media    Media    `yaml:"media"`
}

// Jobs holds configuration for the download-job tracker and its cleanup.
type Jobs struct {
	// FailedTTL is how long failed and skipped jobs remain visible before the
	// janitor deletes them. Accepts Kubernetes-style durations (e.g. "30m",
	// "2h", "1d", "1h30m"). Defaults to 24h.
	FailedTTL string `yaml:"failedTTL"`
}

// Database holds database configuration
type Database struct {
	Driver           string `yaml:"driver"`
	ConnectionString string `yaml:"connectionString"`
}

// Cookies holds cookie configuration
type Cookies struct {
	Enabled    bool   `yaml:"enabled"`
	CookiePath string `yaml:"cookiePath"`
}

// Media holds media storage configuration
type Media struct {
	MediaPath             string `yaml:"mediaPath"`
	TempPath              string `yaml:"tempPath"`
	MaxParallelDownloads  int    `yaml:"maxParallelDownloads"`
	MaxParallelProcessing int    `yaml:"maxParallelProcessing"`
	AllowPartialDownloads bool   `yaml:"allowPartialDownloads"`
}

var globalConfig *Config

// LoadConfig loads configuration for the API server: it parses the YAML, applies
// defaults, resolves persistence paths to absolute paths, and creates the data
// directories. Use LoadConfigUI for the UI, which must not touch the filesystem.
func LoadConfig(configPath string) (*Config, error) {
	config, err := parseConfig(configPath)
	if err != nil {
		return nil, err
	}

	// Convert relative paths to absolute paths and create data directories.
	if err := makePathsAbsolute(config, filepath.Dir(configPath)); err != nil {
		return nil, fmt.Errorf("failed to resolve paths: %w", err)
	}

	logLoadedConfig(config)
	globalConfig = config
	return config, nil
}

// LoadConfigUI loads configuration for the UI server. The UI is a stateless HTTP
// client of the API, so this intentionally skips persistence-path resolution and
// directory creation — the UI container has no data volumes and runs read-only.
func LoadConfigUI(configPath string) (*Config, error) {
	config, err := parseConfig(configPath)
	if err != nil {
		return nil, err
	}
	// The UI is useless without a reachable API. If API_BASE_URL (env or YAML) was
	// not provided, warn loudly and fall back to a local default — this surfaces a
	// misconfiguration instead of silently pointing the UI's client at itself.
	if strings.TrimSpace(config.APIBaseURL) == "" {
		config.APIBaseURL = fmt.Sprintf("http://localhost:%d", config.Port)
		slog.Warn("API_BASE_URL is not set; defaulting to the local address. The UI will fail to load items unless the API is reachable there. Set API_BASE_URL to the in-cluster API service URL.",
			"defaulted", config.APIBaseURL)
	}
	logLoadedConfig(config)
	globalConfig = config
	return config, nil
}

// parseConfig reads and parses the YAML config and applies defaults, without any
// filesystem side effects.
func parseConfig(configPath string) (*Config, error) {
	data, err := os.ReadFile(configPath) //nolint:gosec // G304: path is internal/controlled
	if err != nil {
		return nil, fmt.Errorf("failed to read config file %s: %w", configPath, err)
	}

	var config Config
	if err := yaml.Unmarshal(data, &config); err != nil {
		return nil, fmt.Errorf("failed to parse config file %s: %w", configPath, err)
	}

	if err := setDefaults(&config); err != nil {
		return nil, fmt.Errorf("failed to set default values: %w", err)
	}
	return &config, nil
}

// GetConfig returns the globally loaded configuration
func GetConfig() *Config {
	if globalConfig == nil {
		panic("configuration not loaded - call LoadConfig first")
	}
	return globalConfig
}

// makePathsAbsolute converts relative paths in the config to absolute paths
// Paths starting with "./" are resolved relative to the current working directory (project root)
func makePathsAbsolute(config *Config, _ string) error {
	// Get current working directory (project root) for resolving ./mount paths
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get current working directory: %w", err)
	}

	// Define path mappings for DRY conversion
	pathMappings := []*string{
		&config.Persistence.Cookies.CookiePath,
		&config.Persistence.Media.MediaPath,
		&config.Persistence.Media.TempPath,
	}

	// Convert all relative paths to absolute paths
	// Use project root (cwd) instead of config file location for ./mount paths
	for _, pathPtr := range pathMappings {
		*pathPtr = makeAbsolutePathFromRoot(*pathPtr, cwd)
	}

	// Convert connection string path if it's a file-based database
	config.Persistence.Database.ConnectionString = makeAbsoluteConnectionStringFromRoot(config.Persistence.Database.ConnectionString, cwd)

	// Ensure directories exist
	return createDirectories(config)
}

// makeAbsolutePathFromRoot converts a relative path to absolute path using project root
func makeAbsolutePathFromRoot(path, projectRoot string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(projectRoot, path)
}

// createDirectories creates necessary directories if they don't exist
func createDirectories(config *Config) error {
	// Define directory paths dynamically to avoid duplication
	// All paths are guaranteed to have values due to setDefaults()
	directoryPaths := []string{
		filepath.Dir(config.Persistence.Cookies.CookiePath),
		config.Persistence.Media.MediaPath,
		config.Persistence.Media.TempPath,
		filepath.Dir(extractPathFromConnectionString(config.Persistence.Database.ConnectionString)),
	}

	return createDirectoriesFromPaths(directoryPaths)
}

// makeAbsoluteConnectionStringFromRoot converts relative paths in connection strings to absolute paths using project root
func makeAbsoluteConnectionStringFromRoot(connectionString, projectRoot string) string {
	// Handle SQLite file: prefix (guaranteed to exist due to defaults)
	if strings.HasPrefix(connectionString, "file:") {
		filePath := connectionString[5:] // Remove "file:" prefix
		if !filepath.IsAbs(filePath) {
			return "file:" + filepath.ToSlash(filepath.Join(projectRoot, filePath))
		}
	}
	return connectionString
}

// extractPathFromConnectionString extracts the file path from a connection string
func extractPathFromConnectionString(connectionString string) string {
	// Handle SQLite file: prefix (guaranteed to exist due to defaults)
	if strings.HasPrefix(connectionString, "file:") {
		return connectionString[5:] // Remove "file:" prefix
	}
	return ""
}

// setDefaults sets default values for configuration fields that weren't specified
func setDefaults(config *Config) error {
	// Allow the listen port to be overridden via env (used by compose/k8s so the
	// UI and API containers can each pick their port without separate config files).
	if env := strings.TrimSpace(os.Getenv("PORT")); env != "" {
		if p, err := strconv.Atoi(env); err == nil && p > 0 {
			config.Port = p
		}
	}
	// Set default port if not specified
	if config.Port == 0 {
		config.Port = 8080
	}
	// Set default log level if not specified
	if strings.TrimSpace(config.LogLevel) == "" {
		config.LogLevel = "info"
	}

	// The UI's API base URL may be overridden via env (common in compose/k8s).
	// If unset here it is left empty; LoadConfigUI decides the fallback and warns,
	// so a misconfigured UI does not silently point its API client at itself.
	if env := strings.TrimSpace(os.Getenv("API_BASE_URL")); env != "" {
		config.APIBaseURL = env
	}

	// Set default database configuration if not specified
	if config.Persistence.Database.Driver == "" {
		config.Persistence.Database.Driver = "sqlite3"
	}
	if config.Persistence.Database.ConnectionString == "" {
		config.Persistence.Database.ConnectionString = "file:" + filepath.ToSlash(filepath.Join("mount", "database", "video-to-podcast-service.db"))
	}

	// Set default cookie configuration if not specified
	if config.Persistence.Cookies.CookiePath == "" {
		config.Persistence.Cookies.CookiePath = filepath.Join(".", "mount", "cookies", "youtube-cookies.txt")
	}
	// Default cookies to enabled
	// Note: We can't distinguish between false and unset for bool, so we assume false means disabled

	// Set default media configuration if not specified
	if config.Persistence.Media.MediaPath == "" {
		config.Persistence.Media.MediaPath = filepath.Join(".", "mount", "resources", "media")
	}
	if config.Persistence.Media.TempPath == "" {
		config.Persistence.Media.TempPath = filepath.Join(".", "mount", "resources", "temp")
	}
	// Set default max parallel downloads if not specified or invalid
	if config.Persistence.Media.MaxParallelDownloads <= 0 {
		config.Persistence.Media.MaxParallelDownloads = 1
	}
	// Set default max parallel processing if not specified or invalid
	if config.Persistence.Media.MaxParallelProcessing <= 0 {
		config.Persistence.Media.MaxParallelProcessing = 1
	}

	// Default the failed/skipped job TTL to 24h if not specified.
	if strings.TrimSpace(config.Jobs.FailedTTL) == "" {
		config.Jobs.FailedTTL = "24h"
	}

	return nil
}

// logLoadedConfig logs the loaded configuration values
func logLoadedConfig(config *Config) {
	slog.Info("=== Configuration Loaded ===")
	slog.Info("Port", "value", config.Port)
	slog.Info("Log Level", "value", config.LogLevel)
	slog.Info("Public Base URL", "value", config.PublicBaseURL)
	slog.Info("API Base URL", "value", config.APIBaseURL)
	slog.Info("Database Driver", "value", config.Persistence.Database.Driver)
	slog.Info("Database Connection", "value", config.Persistence.Database.ConnectionString)
	slog.Info("Cookies Enabled", "value", config.Persistence.Cookies.Enabled)
	slog.Info("Cookie Path", "value", config.Persistence.Cookies.CookiePath)
	slog.Info("Media Path", "value", config.Persistence.Media.MediaPath)
	slog.Info("Temp Path", "value", config.Persistence.Media.TempPath)
	slog.Info("Max Parallel Downloads", "value", config.Persistence.Media.MaxParallelDownloads)
	slog.Info("Max Parallel Processing", "value", config.Persistence.Media.MaxParallelProcessing)
	slog.Info("Allow Partial Downloads", "value", config.Persistence.Media.AllowPartialDownloads)
	slog.Info("Failed Job TTL", "value", config.Jobs.FailedTTL)
	slog.Info("yt-dlp Verbose", "value", config.YtDlp.Verbose)
	slog.Info("============================")
}

// createDirectoriesFromPaths creates directories from a list of paths
func createDirectoriesFromPaths(paths []string) error {
	for _, dir := range paths {
		if err := os.MkdirAll(dir, 0750); err != nil {
			return fmt.Errorf("failed to create directory %s: %w", dir, err)
		}
	}
	return nil
}

// kubeDurationPattern matches one or more <number><unit> segments where unit is
// d (days), h (hours), m (minutes), or s (seconds). E.g. "24h", "1d", "1h30m", "90m".
var kubeDurationPattern = regexp.MustCompile(`^(\d+d)?(\d+h)?(\d+m)?(\d+s)?$`)

// ParseKubeDuration parses a Kubernetes-style duration string into a time.Duration.
// Unlike time.ParseDuration it supports the "d" (day) unit and composed values
// like "1d12h". An empty or invalid string returns an error.
func ParseKubeDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("empty duration")
	}
	if !kubeDurationPattern.MatchString(s) {
		return 0, fmt.Errorf("invalid duration %q (use forms like 30m, 2h, 1d, 1h30m)", s)
	}

	var total time.Duration
	units := map[byte]time.Duration{
		'd': 24 * time.Hour,
		'h': time.Hour,
		'm': time.Minute,
		's': time.Second,
	}
	num := ""
	matched := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			num += string(c)
			continue
		}
		unit, ok := units[c]
		if !ok || num == "" {
			return 0, fmt.Errorf("invalid duration %q", s)
		}
		n, err := strconv.Atoi(num)
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q: %w", s, err)
		}
		total += time.Duration(n) * unit
		num = ""
		matched = true
	}
	if num != "" || !matched {
		return 0, fmt.Errorf("invalid duration %q (trailing number without unit)", s)
	}
	return total, nil
}

// FailedJobTTL returns the parsed failed/skipped job retention duration, falling
// back to 24h if the configured value is empty or unparseable.
func (c *Config) FailedJobTTL() time.Duration {
	const fallback = 24 * time.Hour
	if c == nil {
		return fallback
	}
	d, err := ParseKubeDuration(c.Jobs.FailedTTL)
	if err != nil {
		slog.Warn("invalid jobs.failedTTL; using default", "value", c.Jobs.FailedTTL, "default", fallback, "err", err)
		return fallback
	}
	return d
}
