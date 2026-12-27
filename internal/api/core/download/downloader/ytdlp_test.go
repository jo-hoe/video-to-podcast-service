package downloader

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jo-hoe/video-to-podcast-service/internal/shared/config"
)

func TestIsLiveFromOutput(t *testing.T) {
	tests := []struct {
		name   string
		output []byte
		want   bool
	}{
		{
			name:   "single live status line",
			output: []byte("is_live"),
			want:   true,
		},
		{
			name:   "live status among multiple lines",
			output: []byte("none\nis_live\nnone"),
			want:   true,
		},
		{
			name:   "live status with surrounding whitespace",
			output: []byte("  is_live  "),
			want:   true,
		},
		{
			name:   "not live",
			output: []byte("was_live"),
			want:   false,
		},
		{
			name:   "empty output",
			output: []byte(""),
			want:   false,
		},
		{
			name:   "output with only newlines",
			output: []byte("\n\n\n"),
			want:   false,
		},
		{
			name:   "partial match is not live",
			output: []byte("is_live_stream"),
			want:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsLiveFromOutput(tt.output); got != tt.want {
				t.Errorf("IsLiveFromOutput() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestFirstHTTPSLineFromOutput(t *testing.T) {
	tests := []struct {
		name   string
		output []byte
		want   string
	}{
		{
			name:   "single https line",
			output: []byte("https://example.com/audio.mp3"),
			want:   "https://example.com/audio.mp3",
		},
		{
			name:   "https line among multiple lines",
			output: []byte("some metadata\nhttps://example.com/audio.mp3\nmore data"),
			want:   "https://example.com/audio.mp3",
		},
		{
			name:   "returns first https line when multiple present",
			output: []byte("https://first.com\nhttps://second.com"),
			want:   "https://first.com",
		},
		{
			name:   "no https line returns empty string",
			output: []byte("http://example.com\nsome other line"),
			want:   "",
		},
		{
			name:   "empty output returns empty string",
			output: []byte(""),
			want:   "",
		},
		{
			name:   "http prefix does not match",
			output: []byte("http://example.com"),
			want:   "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FirstHTTPSLineFromOutput(tt.output); got != tt.want {
				t.Errorf("FirstHTTPSLineFromOutput() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestAppendCookieArgs(t *testing.T) {
	t.Run("nil config returns args unchanged", func(t *testing.T) {
		args := []string{"--format", "mp3"}
		got := AppendCookieArgs(args, nil)
		if len(got) != len(args) {
			t.Errorf("expected %d args, got %d", len(args), len(got))
		}
	})

	t.Run("disabled cookies returns args unchanged", func(t *testing.T) {
		args := []string{"--format", "mp3"}
		cfg := &config.Cookies{Enabled: false, CookiePath: "/some/path"}
		got := AppendCookieArgs(args, cfg)
		if len(got) != len(args) {
			t.Errorf("expected %d args, got %d", len(args), len(got))
		}
	})

	t.Run("empty cookie path returns args unchanged", func(t *testing.T) {
		args := []string{"--format", "mp3"}
		cfg := &config.Cookies{Enabled: true, CookiePath: ""}
		got := AppendCookieArgs(args, cfg)
		if len(got) != len(args) {
			t.Errorf("expected %d args, got %d", len(args), len(got))
		}
	})

	t.Run("non-existent cookie file returns args unchanged", func(t *testing.T) {
		args := []string{"--format", "mp3"}
		cfg := &config.Cookies{Enabled: true, CookiePath: "/non/existent/cookies.txt"}
		got := AppendCookieArgs(args, cfg)
		if len(got) != len(args) {
			t.Errorf("expected %d args, got %d", len(args), len(got))
		}
	})

	t.Run("existing cookie file appends cookie args", func(t *testing.T) {
		cookieFile := filepath.Join(t.TempDir(), "cookies.txt")
		if err := os.WriteFile(cookieFile, []byte("# cookie data"), 0600); err != nil {
			t.Fatalf("failed to create temp cookie file: %v", err)
		}

		args := []string{"--format", "mp3"}
		cfg := &config.Cookies{Enabled: true, CookiePath: cookieFile}
		got := AppendCookieArgs(args, cfg)

		if len(got) != len(args)+2 {
			t.Fatalf("expected %d args, got %d", len(args)+2, len(got))
		}
		if got[len(got)-2] != "--cookies" {
			t.Errorf("expected --cookies flag, got %q", got[len(got)-2])
		}
		if got[len(got)-1] != cookieFile {
			t.Errorf("expected cookie path %q, got %q", cookieFile, got[len(got)-1])
		}
	})
}

func TestParseInfoJSON(t *testing.T) {
	t.Run("parses thumbnail and timestamp", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "video.info.json")
		content := `{"thumbnail":"https://example.com/thumb.jpg","timestamp":1700000000,"duration":3600}`
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatalf("failed to write info json: %v", err)
		}

		info, err := ParseInfoJSON(path)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if info.Thumbnail != "https://example.com/thumb.jpg" {
			t.Errorf("expected thumbnail, got %q", info.Thumbnail)
		}
		if info.Timestamp != 1700000000 {
			t.Errorf("expected timestamp 1700000000, got %d", info.Timestamp)
		}
	})

	t.Run("missing fields yield zero values", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "video.info.json")
		if err := os.WriteFile(path, []byte(`{"title":"only title"}`), 0600); err != nil {
			t.Fatalf("failed to write info json: %v", err)
		}

		info, err := ParseInfoJSON(path)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if info.Thumbnail != "" {
			t.Errorf("expected empty thumbnail, got %q", info.Thumbnail)
		}
		if info.Timestamp != 0 {
			t.Errorf("expected zero timestamp, got %d", info.Timestamp)
		}
	})

	t.Run("malformed json returns error", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "video.info.json")
		if err := os.WriteFile(path, []byte(`{not valid json`), 0600); err != nil {
			t.Fatalf("failed to write info json: %v", err)
		}

		if _, err := ParseInfoJSON(path); err == nil {
			t.Error("expected error for malformed json, got nil")
		}
	})

	t.Run("missing file returns error", func(t *testing.T) {
		if _, err := ParseInfoJSON(filepath.Join(t.TempDir(), "nope.info.json")); err == nil {
			t.Error("expected error for missing file, got nil")
		}
	})
}

func TestFindInfoJSON(t *testing.T) {
	t.Run("finds exact sibling by basename", func(t *testing.T) {
		dir := t.TempDir()
		audio := filepath.Join(dir, "My Video_abc123.mp3")
		info := filepath.Join(dir, "My Video_abc123.info.json")
		if err := os.WriteFile(audio, []byte("fake mp3"), 0600); err != nil {
			t.Fatalf("failed to write audio: %v", err)
		}
		if err := os.WriteFile(info, []byte("{}"), 0600); err != nil {
			t.Fatalf("failed to write info: %v", err)
		}

		got, err := FindInfoJSON(audio)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != info {
			t.Errorf("expected %q, got %q", info, got)
		}
	})

	t.Run("falls back to glob in same directory", func(t *testing.T) {
		dir := t.TempDir()
		audio := filepath.Join(dir, "audio.mp3")
		info := filepath.Join(dir, "differently-named.info.json")
		if err := os.WriteFile(audio, []byte("fake mp3"), 0600); err != nil {
			t.Fatalf("failed to write audio: %v", err)
		}
		if err := os.WriteFile(info, []byte("{}"), 0600); err != nil {
			t.Fatalf("failed to write info: %v", err)
		}

		got, err := FindInfoJSON(audio)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != info {
			t.Errorf("expected %q, got %q", info, got)
		}
	})

	t.Run("no info json returns error", func(t *testing.T) {
		dir := t.TempDir()
		audio := filepath.Join(dir, "audio.mp3")
		if err := os.WriteFile(audio, []byte("fake mp3"), 0600); err != nil {
			t.Fatalf("failed to write audio: %v", err)
		}
		if _, err := FindInfoJSON(audio); err == nil {
			t.Error("expected error when no info json present, got nil")
		}
	})
}

func TestLoadInfoJSON(t *testing.T) {
	t.Run("returns parsed info when present", func(t *testing.T) {
		dir := t.TempDir()
		audio := filepath.Join(dir, "clip_xyz.mp3")
		info := filepath.Join(dir, "clip_xyz.info.json")
		if err := os.WriteFile(audio, []byte("fake mp3"), 0600); err != nil {
			t.Fatalf("failed to write audio: %v", err)
		}
		if err := os.WriteFile(info, []byte(`{"thumbnail":"https://t.example/x.jpg","timestamp":42}`), 0600); err != nil {
			t.Fatalf("failed to write info: %v", err)
		}

		got := LoadInfoJSON(audio)
		if got == nil {
			t.Fatal("expected non-nil info")
		}
		if got.Thumbnail != "https://t.example/x.jpg" || got.Timestamp != 42 {
			t.Errorf("unexpected info: %+v", got)
		}
	})

	t.Run("returns nil when info json missing", func(t *testing.T) {
		dir := t.TempDir()
		audio := filepath.Join(dir, "clip.mp3")
		if err := os.WriteFile(audio, []byte("fake mp3"), 0600); err != nil {
			t.Fatalf("failed to write audio: %v", err)
		}
		if got := LoadInfoJSON(audio); got != nil {
			t.Errorf("expected nil, got %+v", got)
		}
	})
}
