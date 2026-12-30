package artifactzip

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/peterjokumsen/ci-reporting/internal/artifact"
)

const (
	maxEntries = 5000

	// DefaultMaxBytes bounds extracted artifact contents.
	DefaultMaxBytes int64 = 256 * 1024 * 1024
	// maxArchiveOverhead bounds compressed archive bytes beyond the extracted
	// content limit to prevent oversized downloads and zip-bomb inputs.
	maxArchiveOverhead int64 = 64 * 1024 * 1024
)

// Download fetches an artifact zip by ID from the GitHub API and extracts it
// safely into destination. Only regular files are accepted and extraction is
// bounded by maxBytes.
func Download(
	ctx context.Context,
	runner func(context.Context, ...string) ([]byte, error),
	repository string,
	artifactID int64,
	destination string,
	maxBytes int64,
) error {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	raw, err := runner(ctx, "api", fmt.Sprintf("repos/%s/actions/artifacts/%d/zip", repository, artifactID))
	if err != nil {
		return fmt.Errorf("%w: artifact %d: %w", artifact.ErrDownload, artifactID, err)
	}
	archiveLimit := archiveLimitFor(maxBytes)
	if int64(len(raw)) > archiveLimit {
		return fmt.Errorf("%w: artifact archive exceeds %d bytes", artifact.ErrIncompatible, archiveLimit)
	}
	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return fmt.Errorf("%w: open artifact archive: %w", artifact.ErrIncompatible, err)
	}
	return extractZipReader(reader, destination, maxBytes)
}

// DownloadStream fetches an artifact zip while streaming the response into a
// bounded temporary file, then validates and extracts it safely. It never
// buffers the full compressed artifact in memory.
func DownloadStream(
	ctx context.Context,
	open func(context.Context, ...string) (io.ReadCloser, error),
	repository string,
	artifactID int64,
	destination string,
	maxBytes int64,
) error {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	reader, err := open(ctx, "api", fmt.Sprintf("repos/%s/actions/artifacts/%d/zip", repository, artifactID))
	if err != nil {
		return fmt.Errorf("%w: artifact %d: %w", artifact.ErrDownload, artifactID, err)
	}
	readerClosed := false
	defer func() {
		if !readerClosed {
			_ = reader.Close()
		}
	}()
	temp, err := os.CreateTemp("", "ci-artifact-download-*.zip")
	if err != nil {
		return fmt.Errorf("%w: create artifact download file: %w", artifact.ErrFilesystem, err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	archiveLimit := archiveLimitFor(maxBytes)
	written, copyErr := io.Copy(temp, io.LimitReader(reader, archiveLimit+1))
	closeReadErr := reader.Close()
	readerClosed = true
	if copyErr != nil {
		_ = temp.Close()
		return fmt.Errorf("%w: artifact %d download: %w", artifact.ErrDownload, artifactID, copyErr)
	}
	if closeReadErr != nil {
		_ = temp.Close()
		return fmt.Errorf("%w: artifact %d download: %w", artifact.ErrDownload, artifactID, closeReadErr)
	}
	if written > archiveLimit {
		_ = temp.Close()
		return fmt.Errorf("%w: artifact archive exceeds %d bytes", artifact.ErrIncompatible, archiveLimit)
	}
	if _, err := temp.Seek(0, io.SeekStart); err != nil {
		_ = temp.Close()
		return fmt.Errorf("%w: rewind artifact archive: %w", artifact.ErrFilesystem, err)
	}
	zipReader, err := zip.NewReader(temp, written)
	if err != nil {
		_ = temp.Close()
		return fmt.Errorf("%w: open artifact archive: %w", artifact.ErrIncompatible, err)
	}
	extractErr := extractZipReader(zipReader, destination, maxBytes)
	if closeErr := temp.Close(); closeErr != nil && extractErr == nil {
		return fmt.Errorf("%w: close artifact archive: %w", artifact.ErrFilesystem, closeErr)
	}
	return extractErr
}

func extractZipReader(reader *zip.Reader, destination string, maxBytes int64) error {
	var total int64
	entries := 0
	seen := make(map[string]struct{})
	for _, file := range reader.File {
		entries++
		if entries > maxEntries {
			return fmt.Errorf("%w: artifact exceeds %d entries", artifact.ErrIncompatible, maxEntries)
		}
		if err := extractZipEntry(file, destination, seen, &total, maxBytes); err != nil {
			return err
		}
	}
	return validateExtractedArtifact(destination, maxBytes)
}

func archiveLimitFor(maxBytes int64) int64 {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	if maxBytes > math.MaxInt64-maxArchiveOverhead {
		return math.MaxInt64
	}
	return maxBytes + maxArchiveOverhead
}

func extractZipEntry(file *zip.File, destination string, seen map[string]struct{}, total *int64, maxBytes int64) error {
	cleanName, err := safeZipEntryName(file.Name)
	if err != nil {
		return err
	}
	if _, exists := seen[cleanName]; exists {
		return fmt.Errorf("%w: artifact contains duplicate path %q", artifact.ErrIncompatible, file.Name)
	}
	seen[cleanName] = struct{}{}
	if file.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: artifact contains symbolic link %q", artifact.ErrIncompatible, file.Name)
	}
	target := filepath.Join(destination, filepath.FromSlash(cleanName))
	if file.FileInfo().IsDir() || strings.HasSuffix(file.Name, "/") {
		if err := os.MkdirAll(target, 0o755); err != nil {
			return fmt.Errorf("%w: create artifact directory: %w", artifact.ErrFilesystem, err)
		}
		return nil
	}
	if !file.Mode().IsRegular() {
		return fmt.Errorf("%w: artifact contains non-regular file %q", artifact.ErrIncompatible, file.Name)
	}
	if file.UncompressedSize64 > uint64(maxBytes) || *total+int64(file.UncompressedSize64) > maxBytes {
		return fmt.Errorf("%w: artifact exceeds %d bytes", artifact.ErrIncompatible, maxBytes)
	}
	reader, err := file.Open()
	if err != nil {
		return fmt.Errorf("%w: open artifact entry %q: %w", artifact.ErrIncompatible, file.Name, err)
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, maxBytes-*total+1))
	if err != nil {
		return fmt.Errorf("%w: read artifact entry %q: %w", artifact.ErrIncompatible, file.Name, err)
	}
	if *total+int64(len(data)) > maxBytes {
		return fmt.Errorf("%w: artifact exceeds %d bytes", artifact.ErrIncompatible, maxBytes)
	}
	*total += int64(len(data))
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fmt.Errorf("%w: create artifact directory: %w", artifact.ErrFilesystem, err)
	}
	if err := os.WriteFile(target, data, 0o644); err != nil {
		return fmt.Errorf("%w: write artifact file: %w", artifact.ErrFilesystem, err)
	}
	return nil
}

func safeZipEntryName(name string) (string, error) {
	if name == "" || strings.Contains(name, "\\") || strings.ContainsRune(name, '\x00') || strings.HasPrefix(name, "/") {
		return "", fmt.Errorf("%w: artifact contains unsafe path %q", artifact.ErrIncompatible, name)
	}
	trimmed := strings.TrimSuffix(name, "/")
	for _, segment := range strings.Split(trimmed, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return "", fmt.Errorf("%w: artifact contains unsafe path %q", artifact.ErrIncompatible, name)
		}
	}
	return trimmed, nil
}

func validateExtractedArtifact(root string, maxBytes int64) error {
	entries := 0
	var total int64
	err := filepath.WalkDir(root, func(fullPath string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("%w: walk extracted artifact: %w", artifact.ErrFilesystem, walkErr)
		}
		if fullPath == root {
			return nil
		}
		entries++
		if entries > maxEntries {
			return fmt.Errorf("%w: artifact exceeds %d entries", artifact.ErrIncompatible, maxEntries)
		}
		info, err := os.Lstat(fullPath)
		if err != nil {
			return fmt.Errorf("%w: inspect extracted artifact: %w", artifact.ErrFilesystem, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: artifact contains symbolic link %s", artifact.ErrIncompatible, filepath.Base(fullPath))
		}
		if info.IsDir() {
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%w: artifact contains non-regular file %s", artifact.ErrIncompatible, filepath.Base(fullPath))
		}
		total += info.Size()
		if total > maxBytes {
			return fmt.Errorf("%w: artifact exceeds %d bytes", artifact.ErrIncompatible, maxBytes)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return nil
}
