package artifactzip

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	maxEntries = 5000

	// DefaultMaxBytes bounds extracted artifact contents.
	DefaultMaxBytes int64 = 256 * 1024 * 1024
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
		return err
	}
	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return fmt.Errorf("open artifact archive: %w", err)
	}
	var total int64
	entries := 0
	for _, file := range reader.File {
		entries++
		if entries > maxEntries {
			return fmt.Errorf("artifact exceeds %d entries", maxEntries)
		}
		if err := extractZipEntry(file, destination, &total, maxBytes); err != nil {
			return err
		}
	}
	return validateExtractedArtifact(destination, maxBytes)
}

func extractZipEntry(file *zip.File, destination string, total *int64, maxBytes int64) error {
	cleanName, err := safeZipEntryName(file.Name)
	if err != nil {
		return err
	}
	if file.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("artifact contains symbolic link %q", file.Name)
	}
	target := filepath.Join(destination, filepath.FromSlash(cleanName))
	if file.FileInfo().IsDir() || strings.HasSuffix(file.Name, "/") {
		return os.MkdirAll(target, 0o755)
	}
	if !file.Mode().IsRegular() {
		return fmt.Errorf("artifact contains non-regular file %q", file.Name)
	}
	if file.UncompressedSize64 > uint64(maxBytes) || *total+int64(file.UncompressedSize64) > maxBytes {
		return fmt.Errorf("artifact exceeds %d bytes", maxBytes)
	}
	reader, err := file.Open()
	if err != nil {
		return err
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, maxBytes-*total+1))
	if err != nil {
		return err
	}
	if *total+int64(len(data)) > maxBytes {
		return fmt.Errorf("artifact exceeds %d bytes", maxBytes)
	}
	*total += int64(len(data))
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.WriteFile(target, data, 0o644)
}

func safeZipEntryName(name string) (string, error) {
	if name == "" || strings.Contains(name, "\\") || strings.ContainsRune(name, '\x00') || strings.HasPrefix(name, "/") {
		return "", fmt.Errorf("artifact contains unsafe path %q", name)
	}
	trimmed := strings.TrimSuffix(name, "/")
	for _, segment := range strings.Split(trimmed, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return "", fmt.Errorf("artifact contains unsafe path %q", name)
		}
	}
	cleaned := path.Clean(trimmed)
	if cleaned == "." || cleaned == ".." || path.IsAbs(cleaned) {
		return "", fmt.Errorf("artifact contains unsafe path %q", name)
	}
	return cleaned, nil
}

func validateExtractedArtifact(root string, maxBytes int64) error {
	entries := 0
	var total int64
	err := filepath.WalkDir(root, func(fullPath string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if fullPath == root {
			return nil
		}
		entries++
		if entries > maxEntries {
			return fmt.Errorf("artifact exceeds %d entries", maxEntries)
		}
		info, err := os.Lstat(fullPath)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("artifact contains symbolic link %s", filepath.Base(fullPath))
		}
		if info.IsDir() {
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("artifact contains non-regular file %s", filepath.Base(fullPath))
		}
		total += info.Size()
		if total > maxBytes {
			return fmt.Errorf("artifact exceeds %d bytes", maxBytes)
		}
		return nil
	})
	return err
}
