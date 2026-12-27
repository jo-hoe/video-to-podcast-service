// Package convertvideo converts video files to audio using ffmpeg.
package convertvideo

import (
	"fmt"

	ffmpeg "github.com/u2takey/ffmpeg-go"
)

// ConvertVideoToAudio converts the video at videoFilePath to audio written to outputFilePath.
func ConvertVideoToAudio(videoFilePath string, outputFilePath string) error { //nolint:revive // stutter: ConvertVideoToAudio is an established public API name used across packages
	if err := ffmpeg.Input(videoFilePath).Output(outputFilePath).Run(); err != nil {
		return fmt.Errorf("converting video to audio: %w", err)
	}
	return nil
}
