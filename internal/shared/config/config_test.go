package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMakeAbsolutePathFromRoot_AbsoluteUnchanged(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("failed to get cwd: %v", err)
	}

	abs := filepath.Join(cwd, "some", "path")
	got := makeAbsolutePathFromRoot(abs, cwd)
	if got != abs {
		t.Fatalf("expected absolute path unchanged, got %s want %s", got, abs)
	}
}

func TestMakeAbsolutePathFromRoot_RelativeResolved(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("failed to get cwd: %v", err)
	}

	rel := filepath.Join(".", "mount", "resources", "media")
	got := makeAbsolutePathFromRoot(rel, cwd)
	want := filepath.Join(cwd, rel)
	if got != want {
		t.Fatalf("expected relative path resolved, got %s want %s", got, want)
	}
}

func TestMakeAbsoluteConnectionStringFromRoot_NonFileUnchanged(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("failed to get cwd: %v", err)
	}

	cs := "memory:db"
	if got := makeAbsoluteConnectionStringFromRoot(cs, cwd); got != cs {
		t.Fatalf("expected non-file conn string unchanged, got %s want %s", got, cs)
	}
}

func TestMakeAbsoluteConnectionStringFromRoot_AbsoluteFileUnchanged(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("failed to get cwd: %v", err)
	}

	absFile := "file:" + filepath.Join(cwd, "mount", "database", "db.sqlite")
	if got := makeAbsoluteConnectionStringFromRoot(absFile, cwd); got != absFile {
		t.Fatalf("expected absolute file conn string unchanged, got %s want %s", got, absFile)
	}
}

func TestMakeAbsoluteConnectionStringFromRoot_RelativeFileResolved(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("failed to get cwd: %v", err)
	}

	relFile := filepath.Join(".", "mount", "database", "db.sqlite")
	got := makeAbsoluteConnectionStringFromRoot("file:"+relFile, cwd)
	want := "file:" + filepath.ToSlash(filepath.Join(cwd, relFile))
	if got != want {
		t.Fatalf("expected relative file conn string resolved, got %s want %s", got, want)
	}
}

func TestExtractPathFromConnectionString_NonFileEmpty(t *testing.T) {
	if got := extractPathFromConnectionString("memory:db"); got != "" {
		t.Fatalf("expected empty for non-file conn string, got %s", got)
	}
}

func TestExtractPathFromConnectionString_FileStripsPrefix(t *testing.T) {
	want := filepath.Join(".", "mount", "database", "db.sqlite")
	cs := "file:" + want
	if got := extractPathFromConnectionString(cs); got != want {
		t.Fatalf("expected extracted file path, got %s want %s", got, want)
	}
}

func TestCreateDirectoriesFromPaths(t *testing.T) {
	tmp := t.TempDir()
	paths := []string{
		filepath.Join(tmp, "a", "b"),
		filepath.Join(tmp, "c"),
	}
	if err := createDirectoriesFromPaths(paths); err != nil {
		t.Fatalf("createDirectoriesFromPaths returned error: %v", err)
	}
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("expected directory to exist: %s err: %v", p, err)
		}
		if !info.IsDir() {
			t.Fatalf("expected a directory at %s", p)
		}
	}
}

// --- ParseKubeDuration ---

func TestParseKubeDuration_ValidValues(t *testing.T) {
	tests := []struct {
		input string
		want  time.Duration
	}{
		{"30s", 30 * time.Second},
		{"5m", 5 * time.Minute},
		{"2h", 2 * time.Hour},
		{"1d", 24 * time.Hour},
		{"2d", 48 * time.Hour},
		{"1h30m", 90 * time.Minute},
		{"1d12h", 36 * time.Hour},
		{"1d2h3m4s", 24*time.Hour + 2*time.Hour + 3*time.Minute + 4*time.Second},
		{"24h", 24 * time.Hour},
		{"90m", 90 * time.Minute},
	}
	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			got, err := ParseKubeDuration(tc.input)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("ParseKubeDuration(%q) = %v, want %v", tc.input, got, tc.want)
			}
		})
	}
}

func TestParseKubeDuration_InvalidValues(t *testing.T) {
	invalid := []string{
		"",
		"abc",
		"1x",
		"1",
		"-1h",
		"1h2d", // wrong order
	}
	for _, s := range invalid {
		t.Run(s, func(t *testing.T) {
			_, err := ParseKubeDuration(s)
			if err == nil {
				t.Errorf("ParseKubeDuration(%q) expected error, got nil", s)
			}
		})
	}
}

func TestFailedJobTTL_UsesDefault_WhenEmpty(t *testing.T) {
	cfg := &Config{}
	cfg.Jobs.FailedTTL = ""
	got := cfg.FailedJobTTL()
	if got != 24*time.Hour {
		t.Errorf("expected 24h default, got %v", got)
	}
}

func TestFailedJobTTL_ParsesConfiguredValue(t *testing.T) {
	cfg := &Config{}
	cfg.Jobs.FailedTTL = "2d"
	got := cfg.FailedJobTTL()
	if got != 48*time.Hour {
		t.Errorf("expected 48h for 2d, got %v", got)
	}
}

func TestFailedJobTTL_FallsBackOnInvalid(t *testing.T) {
	cfg := &Config{}
	cfg.Jobs.FailedTTL = "bad"
	got := cfg.FailedJobTTL()
	if got != 24*time.Hour {
		t.Errorf("expected 24h fallback for invalid, got %v", got)
	}
}
