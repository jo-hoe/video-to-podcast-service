package filemanagement

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// MoveToTarget moves sourcePath into a subdirectory of targetRootPath.
// The subdirectory name is taken from the immediate parent directory of sourcePath.
// e.g. sourcePath=/tmp/abc/channel/file.mp3, targetRootPath=/podcasts → /podcasts/channel/file.mp3
func MoveToTarget(sourcePath, targetRootPath string) (string, error) {
	directoryName := filepath.Base(filepath.Dir(sourcePath))
	// Guard against a directory name (derived from downloaded metadata such as
	// channel/uploader) that could escape the target root via traversal.
	if directoryName == "." || directoryName == ".." || directoryName == string(os.PathSeparator) ||
		strings.ContainsAny(directoryName, `/\`) {
		return "", fmt.Errorf("invalid target subdirectory name %q derived from source path", directoryName)
	}
	targetSubDirectory := filepath.Join(targetRootPath, directoryName)
	if err := os.MkdirAll(targetSubDirectory, 0750); err != nil {
		return "", fmt.Errorf("creating target subdirectory: %w", err)
	}

	targetPath := filepath.Join(targetSubDirectory, filepath.Base(sourcePath))
	if err := MoveFile(sourcePath, targetPath); err != nil {
		return "", err
	}
	return targetPath, nil
}

func calculateFileHash(filePath string) ([]byte, error) {
	file, err := os.Open(filePath) //nolint:gosec // G304: path is internal/controlled
	if err != nil {
		return make([]byte, 0), fmt.Errorf("opening file for hashing: %w", err)
	}
	defer func() {
		if err := file.Close(); err != nil {
			slog.Warn("Error closing file", "err", err)
		}
	}()

	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return make([]byte, 0), fmt.Errorf("hashing file: %w", err)
	}
	return hasher.Sum(nil), nil
}

func areFileEqual(leftFilePath string, rightFilePath string) (bool, error) {
	leftFileHash, err := calculateFileHash(leftFilePath)
	if err != nil {
		return false, err
	}
	slog.Info("creating hash of pre-existing file in target location")
	rightFileHash, err := calculateFileHash(rightFilePath)
	if err != nil {
		return false, err
	}
	return bytes.Equal(leftFileHash, rightFileHash), nil
}

func doesFileExist(filePath string) bool {
	_, err := os.Stat(filePath)
	return !errors.Is(err, os.ErrNotExist)
}

// MoveFile moves the file at sourcePath to targetPath, deduplicating against an
// existing target by content hash and writing via a temporary ".part" file.
func MoveFile(sourcePath, targetPath string) (err error) {
	inputFile, err := os.Open(sourcePath) //nolint:gosec // G304: path is internal/controlled
	if err != nil {
		return fmt.Errorf("opening source file: %w", err)
	}
	inputClosed := false
	closeInput := func() {
		if !inputClosed {
			inputClosed = true
			if cerr := inputFile.Close(); cerr != nil {
				slog.Warn("Error closing input file", "err", cerr)
			}
		}
	}
	defer closeInput()

	fileName := filepath.Base(inputFile.Name())

	if doesFileExist(targetPath) {
		slog.Info("file already exists at target", "fileName", fileName)
		slog.Info("creating hash of original file")
		filesEqual, err := areFileEqual(sourcePath, targetPath)
		if err != nil {
			return err
		}
		if filesEqual {
			slog.Info("hash equal, deleting file at origin")
			// Must close inputFile before os.Remove on Windows
			closeInput()
			if rerr := os.Remove(sourcePath); rerr != nil {
				return fmt.Errorf("removing source file: %w", rerr)
			}
			return nil
		}
		slog.Info("hash not equal, deleting file from target folder")
		if err = os.Remove(targetPath); err != nil {
			return fmt.Errorf("removing target file: %w", err)
		}
	}

	tempFileName := fmt.Sprintf("%s.part", targetPath)
	outputFile, err := os.Create(tempFileName) //nolint:gosec // G304: path is internal/controlled
	if err != nil {
		return fmt.Errorf("creating temp file: %w", err)
	}
	defer func() {
		slog.Info("securely cleaning cache and closing file")
		if cerr := outputFile.Close(); cerr != nil {
			slog.Warn("could not close output file", "err", cerr)
			return
		}

		if err != nil {
			return
		}

		slog.Info("renaming temp file", "targetPath", targetPath)
		err = os.Rename(tempFileName, targetPath)
		if err != nil {
			slog.Error("could not rename file", "err", err)
			return
		}

		slog.Info("file moved successfully", "fileName", fileName)
		slog.Info("deleting file from source folder", "fileName", fileName)
		// Must close inputFile before os.Remove on Windows
		closeInput()
		if rerr := os.Remove(sourcePath); rerr != nil {
			slog.Warn("could not remove source file", "err", rerr)
			err = rerr
		}
	}()

	_, err = io.Copy(outputFile, inputFile)
	if err != nil {
		return fmt.Errorf("copying file contents: %w", err)
	}
	return nil
}
