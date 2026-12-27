package database

import (
	"crypto/md5" //nolint:gosec // G501: md5 used for a non-security stable id
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	mp3joiner "github.com/jo-hoe/mp3-joiner"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/common"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/download/downloader"
)

// PodcastItem represents a single downloaded podcast episode and its metadata.
type PodcastItem struct {
	ID                     string    `json:"id"` // Unique identifier for the video item
	Title                  string    `json:"title"`
	Description            string    `json:"description"`
	Author                 string    `json:"author"`
	Thumbnail              string    `json:"thumbnail"`
	DurationInMilliseconds int64     `json:"duration_in_milliseconds"` // Duration in seconds
	VideoURL               string    `json:"video_url"`
	AudioFilePath          string    `json:"audio_file_path"` // Path to the downloaded audio file
	CreatedAt              time.Time `json:"created_at"`
	UpdatedAt              time.Time `json:"updated_at"`
}

// NewPodcastItem builds a PodcastItem from the metadata of the audio file at audioFilePath.
func NewPodcastItem(audioFilePath string) (podcastItem *PodcastItem, err error) {
	audioMetadata, err := mp3joiner.GetFFmpegMetadataTag(audioFilePath)
	if err != nil {
		return nil, fmt.Errorf("reading metadata tags: %w", err)
	}

	lengthInSeconds, err := mp3joiner.GetLengthInSeconds(audioFilePath)
	if err != nil {
		return nil, fmt.Errorf("reading audio length: %w", err)
	}

	fileInfo, err := os.Stat(audioFilePath)
	if err != nil {
		return nil, fmt.Errorf("stat audio file: %w", err)
	}
	fileNameWithoutExtension := strings.TrimSuffix(fileInfo.Name(), filepath.Ext(fileInfo.Name()))

	videoURL := audioMetadata[downloader.VideoDownloadLink]
	title := common.ValueOrDefault(audioMetadata[downloader.Title], fileNameWithoutExtension)
	description := common.ValueOrDefault(audioMetadata[downloader.PodcastDescriptionTag], "")

	// Derive the ID from the video URL when available. When it is missing,
	// fall back to the audio file path so that distinct files do not all hash
	// to the same value (which would collide under INSERT OR REPLACE).
	idSeed := videoURL
	if idSeed == "" {
		idSeed = audioFilePath
	}

	uploadTime := parseUploadTime(audioMetadata["date"], fileInfo)

	podcastItem = &PodcastItem{
		ID:                     stringToHash(idSeed),
		Title:                  title,
		Description:            description,
		Author:                 audioMetadata[downloader.Artist],
		Thumbnail:              audioMetadata[downloader.ThumbnailUrlTag],
		DurationInMilliseconds: int64(lengthInSeconds * 1000), // Convert seconds to milliseconds
		VideoURL:               videoURL,
		AudioFilePath:          audioFilePath,
		CreatedAt:              uploadTime.UTC(),
		UpdatedAt:              time.Now().UTC(),
	}

	return podcastItem, nil
}

func stringToHash(input string) string {
	// take an audio file path and hash it to a UUIDv4
	data := []byte(input)
	hash := md5.Sum(data) //nolint:gosec // G401: md5 used for a non-security stable id
	hashBytes := hash[:]

	uuid := make([]byte, 16)
	copy(uuid, hashBytes)

	// Set version (4) and variant bits according to RFC 4122
	uuid[6] = (uuid[6] & 0x0f) | 0x40 // Version 4
	uuid[8] = (uuid[8] & 0x3f) | 0x80 // Variant is 10

	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		uuid[0:4],
		uuid[4:6],
		uuid[6:8],
		uuid[8:10],
		uuid[10:16],
	)
}

func parseUploadTime(dateTag string, fileInfo os.FileInfo) time.Time {
	// Try full ISO 8601 datetime first (set when Unix timestamp is available)
	if t, err := time.Parse("2006-01-02T15:04:05", dateTag); err == nil {
		return t.UTC()
	}
	// Fall back to date-only format embedded by yt-dlp
	if t, err := time.Parse("20060102", dateTag); err == nil {
		return t.UTC()
	}
	slog.Warn("could not parse date tag, reverting to file mod time", "dateTag", dateTag)
	return fileInfo.ModTime().UTC()
}
