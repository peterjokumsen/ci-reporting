package sonarlocal

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	maxScannerDownloadBytes       = 256 << 20
	scannerBinaryName             = "sonar-scanner"
	scannerWindowsBinaryName      = "sonar-scanner.bat"
	scannerCacheResource          = "scanner cache"
	scannerCacheDirectoryResource = "scanner cache directory"
)

// HTTPToolCache downloads, SHA-256 verifies, extracts and caches the pinned
// SonarScanner distribution. Only the tool is cached, never candidate evidence.
type HTTPToolCache struct {
	HTTPClient *http.Client
}

type scannerCacheLayout struct {
	rootRelative   string
	parentRelative string
	markerRelative string
	binaryRelative string
	distribution   string
	binaryName     string
}

func newScannerCacheLayout(config Config, flavor, binaryName string) (scannerCacheLayout, error) {
	if err := validateRelativePath("scanner tool cache path", config.Local.ToolCacheDir); err != nil {
		return scannerCacheLayout{}, err
	}
	if err := validateSafeRepositoryPath("scanner tool cache path", config.Local.ToolCacheDir); err != nil {
		return scannerCacheLayout{}, err
	}
	cacheInput := filepath.ToSlash(filepath.Join(config.Local.ToolCacheDir, config.Scanner.Version+"-"+flavor))
	rootRelative, err := cleanRepoRelativePath("scanner cache", cacheInput)
	if err != nil {
		return scannerCacheLayout{}, err
	}
	distribution := "sonar-scanner-" + config.Scanner.Version + "-" + flavor
	return scannerCacheLayout{
		rootRelative:   rootRelative,
		parentRelative: filepath.Dir(rootRelative),
		markerRelative: filepath.Join(rootRelative, ".verified"),
		binaryRelative: filepath.Join(rootRelative, distribution, "bin", binaryName),
		distribution:   distribution,
		binaryName:     binaryName,
	}, nil
}

func scannerCacheMarker(version, flavor, expectedDigest string) string {
	return version + "\n" + flavor + "\n" + expectedDigest + "\n"
}

func cachedScannerTool(fsRoot *repoFS, layout scannerCacheLayout, version, flavor, expectedMarker string) (ToolInfo, bool) {
	marker, err := fsRoot.readRegularFile("scanner cache marker", layout.markerRelative)
	if err != nil || string(marker) != expectedMarker {
		return ToolInfo{}, false
	}
	info, _, err := fsRoot.lstat("cached scanner binary", layout.binaryRelative)
	if err != nil || !info.Mode().IsRegular() {
		return ToolInfo{}, false
	}
	return ToolInfo{
		Path:    filepath.Join(fsRoot.rootPath, layout.binaryRelative),
		Version: version,
		Flavor:  flavor,
		Cached:  true,
	}, true
}

// Ensure returns the verified pinned scanner executable, downloading it into
// the repository tool cache on first use.
func (c HTTPToolCache) Ensure(ctx context.Context, repoRoot string, config Config) (ToolInfo, error) {
	flavor, binaryName, err := localScannerPlatform()
	if err != nil {
		return ToolInfo{}, err
	}
	expectedDigest := config.Scanner.SHA256[flavor]
	if expectedDigest == "" {
		return ToolInfo{}, fmt.Errorf("no pinned SHA-256 for scanner platform %s", flavor)
	}
	layout, err := newScannerCacheLayout(config, flavor, binaryName)
	if err != nil {
		return ToolInfo{}, err
	}
	fsRoot, err := openRepoFS(repoRoot)
	if err != nil {
		return ToolInfo{}, err
	}
	defer func() { _ = fsRoot.Close() }()
	expectedMarker := scannerCacheMarker(config.Scanner.Version, flavor, expectedDigest)
	if cached, ok := cachedScannerTool(fsRoot, layout, config.Scanner.Version, flavor, expectedMarker); ok {
		return cached, nil
	}
	if err := c.downloadAndCacheScanner(ctx, fsRoot, layout, config, flavor, expectedDigest); err != nil {
		return ToolInfo{}, err
	}
	return ToolInfo{
		Path:    filepath.Join(fsRoot.rootPath, layout.binaryRelative),
		Version: config.Scanner.Version,
		Flavor:  flavor,
		Cached:  false,
	}, nil
}

func (c HTTPToolCache) downloadAndCacheScanner(ctx context.Context, fsRoot *repoFS, layout scannerCacheLayout, config Config, flavor, expectedDigest string) error {
	if err := fsRoot.removeAll(scannerCacheResource, layout.rootRelative); err != nil {
		return fmt.Errorf("clean invalid scanner cache: %w", err)
	}
	if layout.parentRelative != "." {
		if err := fsRoot.mkdirAll(scannerCacheDirectoryResource, layout.parentRelative); err != nil {
			return err
		}
	}
	parent, err := fsRoot.resolveExisting(scannerCacheDirectoryResource, layout.parentRelative)
	if err != nil {
		return err
	}
	downloadURL := strings.TrimRight(config.Scanner.BinariesURL, "/") + "/sonar-scanner-cli-" + config.Scanner.Version + "-" + flavor + ".zip"
	archive, err := c.download(ctx, downloadURL, expectedDigest, parent)
	if err != nil {
		return err
	}
	defer os.Remove(archive)
	expectedMarker := scannerCacheMarker(config.Scanner.Version, flavor, expectedDigest)
	return extractAndInstallScanner(fsRoot, layout, archive, config.Scanner.Version, layout.binaryName, expectedMarker)
}

func extractAndInstallScanner(fsRoot *repoFS, layout scannerCacheLayout, archive, version, binaryName, expectedMarker string) error {
	parent, err := fsRoot.resolveExisting(scannerCacheDirectoryResource, layout.parentRelative)
	if err != nil {
		return err
	}
	extractDir, err := os.MkdirTemp(parent, ".extract-"+version+"-")
	if err != nil {
		return fmt.Errorf("create scanner extraction directory: %w", err)
	}
	cleanupExtract := true
	defer func() {
		if cleanupExtract {
			_ = os.RemoveAll(extractDir)
		}
	}()
	if err := extractZipSafely(archive, extractDir); err != nil {
		return err
	}
	extractedBinary := filepath.Join(extractDir, layout.distribution, "bin", binaryName)
	if err := prepareExtractedScanner(extractedBinary, layout); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(extractDir, ".verified"), []byte(expectedMarker), 0o644); err != nil {
		return fmt.Errorf("write scanner cache marker: %w", err)
	}
	cacheRootPath := filepath.Join(fsRoot.rootPath, layout.rootRelative)
	if _, err := fsRoot.validateNoSymlinks(scannerCacheResource, layout.rootRelative, true); err != nil {
		return err
	}
	if err := os.Rename(extractDir, cacheRootPath); err != nil {
		return fmt.Errorf("cache scanner tool: %w", err)
	}
	cleanupExtract = false
	return nil
}

func prepareExtractedScanner(extractedBinary string, layout scannerCacheLayout) error {
	info, err := os.Stat(extractedBinary)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("verified scanner archive is missing %s", filepath.ToSlash(filepath.Join(layout.distribution, "bin", filepath.Base(extractedBinary))))
	}
	if runtime.GOOS == "windows" {
		return nil
	}
	if err := os.Chmod(extractedBinary, 0o700); err != nil {
		return fmt.Errorf("make scanner executable: %w", err)
	}
	return nil
}

func localScannerPlatform() (string, string, error) {
	return scannerPlatform(runtime.GOOS, runtime.GOARCH)
}

func scannerPlatform(goos, goarch string) (string, string, error) {
	switch goos + "/" + goarch {
	case "linux/amd64":
		return "linux-x64", scannerBinaryName, nil
	case "linux/arm64":
		return "linux-aarch64", scannerBinaryName, nil
	case "darwin/amd64":
		return "macosx-x64", scannerBinaryName, nil
	case "darwin/arm64":
		return "macosx-aarch64", scannerBinaryName, nil
	case "windows/amd64":
		return "windows-x64", scannerWindowsBinaryName, nil
	default:
		return "", "", fmt.Errorf("unsupported scanner platform %s/%s", goos, goarch)
	}
}

func (c HTTPToolCache) download(ctx context.Context, rawURL, expectedDigest, directory string) (string, error) {
	client := c.HTTPClient
	if client == nil {
		client = &http.Client{}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", fmt.Errorf("create scanner download request: %w", err)
	}
	response, err := client.Do(request)
	if err != nil {
		return "", fmt.Errorf("download scanner archive: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download scanner archive: unexpected HTTP %d", response.StatusCode)
	}
	file, err := os.CreateTemp(directory, ".scanner-*.zip")
	if err != nil {
		return "", fmt.Errorf("create scanner archive file: %w", err)
	}
	archivePath := file.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(archivePath)
		}
	}()
	hash := sha256.New()
	limited := io.LimitReader(response.Body, maxScannerDownloadBytes+1)
	written, copyErr := io.Copy(io.MultiWriter(file, hash), limited)
	closeErr := file.Close()
	if copyErr != nil {
		return "", fmt.Errorf("download scanner archive: %w", copyErr)
	}
	if closeErr != nil {
		return "", fmt.Errorf("close scanner archive: %w", closeErr)
	}
	if written > maxScannerDownloadBytes {
		return "", fmt.Errorf("scanner archive exceeds %d byte limit", maxScannerDownloadBytes)
	}
	actual := hex.EncodeToString(hash.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(actual), []byte(expectedDigest)) != 1 {
		return "", fmt.Errorf("scanner archive SHA-256 mismatch: got %s", actual)
	}
	cleanup = false
	return archivePath, nil
}

func extractZipSafely(archivePath, destination string) error {
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("open scanner archive: %w", err)
	}
	defer reader.Close()
	if len(reader.File) == 0 || len(reader.File) > 10000 {
		return errors.New("scanner archive has an invalid number of entries")
	}
	base, err := filepath.Abs(destination)
	if err != nil {
		return fmt.Errorf("resolve extraction root: %w", err)
	}
	var total uint64
	for _, entry := range reader.File {
		target, entryErr := safeArchiveTarget(base, entry)
		if entryErr != nil {
			return entryErr
		}
		total += entry.UncompressedSize64
		if total > 512<<20 {
			return errors.New("scanner archive exceeds uncompressed size limit")
		}
		if entry.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return fmt.Errorf("create scanner directory: %w", err)
			}
			continue
		}
		if err := extractZipFile(entry, target); err != nil {
			return err
		}
	}
	return nil
}

func safeArchiveTarget(base string, entry *zip.File) (string, error) {
	name := entry.Name
	if name == "" || strings.Contains(name, "\\") || strings.HasPrefix(name, "/") || hasParentSegment(name) {
		return "", fmt.Errorf("scanner archive contains unsafe path %q", name)
	}
	mode := entry.Mode()
	if mode&os.ModeSymlink != 0 || (!mode.IsRegular() && !mode.IsDir()) {
		return "", fmt.Errorf("scanner archive contains unsupported entry %q", name)
	}
	target := filepath.Join(base, filepath.FromSlash(name))
	relative, err := filepath.Rel(base, target)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("scanner archive path escapes extraction root: %q", name)
	}
	return target, nil
}

func extractZipFile(entry *zip.File, target string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fmt.Errorf("create scanner parent directory: %w", err)
	}
	input, err := entry.Open()
	if err != nil {
		return fmt.Errorf("open scanner archive entry %q: %w", entry.Name, err)
	}
	permissions := entry.Mode().Perm()
	if permissions == 0 {
		permissions = 0o644
	}
	output, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, permissions)
	if err != nil {
		_ = input.Close()
		return fmt.Errorf("create scanner file %q: %w", entry.Name, err)
	}
	_, copyErr := io.Copy(output, io.LimitReader(input, 512<<20))
	closeInputErr := input.Close()
	closeOutputErr := output.Close()
	if copyErr != nil {
		return fmt.Errorf("extract scanner file %q: %w", entry.Name, copyErr)
	}
	if closeInputErr != nil {
		return fmt.Errorf("close scanner archive entry %q: %w", entry.Name, closeInputErr)
	}
	if closeOutputErr != nil {
		return fmt.Errorf("close scanner file %q: %w", entry.Name, closeOutputErr)
	}
	return nil
}
