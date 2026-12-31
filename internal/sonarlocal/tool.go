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
	"time"
)

const (
	maxScannerDownloadBytes       = 256 << 20
	maxScannerUncompressedBytes   = 512 << 20
	scannerBinaryName             = "sonar-scanner"
	scannerWindowsBinaryName      = "sonar-scanner.bat"
	scannerCacheArchiveName       = "archive.zip"
	scannerCacheResource          = "scanner cache"
	scannerCacheDirectoryResource = "scanner cache directory"
	scannerCacheLockDirectory     = ".cache/sonar-local/locks"
	scannerInvocationDirectory    = ".cache/sonar-local/tools"
	scannerInvocationResource     = "scanner invocation directory"
	scannerCacheLockPollInterval  = 10 * time.Millisecond
)

var errScannerCacheLocked = errors.New("scanner cache is already locked")

// HTTPToolCache downloads, SHA-256 verifies, extracts and caches the pinned
// SonarScanner distribution. Only the tool is cached, never candidate evidence.
type HTTPToolCache struct {
	HTTPClient *http.Client
}

type scannerCacheLayout struct {
	rootRelative    string
	parentRelative  string
	archiveRelative string
	binaryRelative  string
	distribution    string
	binaryName      string
}

func (l scannerCacheLayout) withRoot(rootRelative string) scannerCacheLayout {
	l.rootRelative = rootRelative
	l.archiveRelative = filepath.Join(rootRelative, scannerCacheArchiveName)
	l.binaryRelative = filepath.Join(rootRelative, l.distribution, "bin", l.binaryName)
	return l
}

func newScannerCacheLayout(config Config, flavor, binaryName string) (scannerCacheLayout, error) {
	if err := validateRelativePath("scanner tool cache path", config.Local.ToolCacheDir); err != nil {
		return scannerCacheLayout{}, err
	}
	if err := validateSafeRepositoryPath("scanner tool cache path", config.Local.ToolCacheDir); err != nil {
		return scannerCacheLayout{}, err
	}
	cacheInput := filepath.ToSlash(filepath.Join(config.Local.ToolCacheDir, config.Scanner.Version+"-"+flavor))
	rootRelative, err := cleanRepoRelativePath(scannerCacheResource, cacheInput)
	if err != nil {
		return scannerCacheLayout{}, err
	}
	distribution := "sonar-scanner-" + config.Scanner.Version + "-" + flavor
	layout := scannerCacheLayout{
		rootRelative:   rootRelative,
		parentRelative: filepath.Dir(rootRelative),
		binaryRelative: filepath.Join(rootRelative, distribution, "bin", binaryName),
		distribution:   distribution,
		binaryName:     binaryName,
	}
	layout.archiveRelative = filepath.Join(rootRelative, scannerCacheArchiveName)
	return layout, nil
}

// Ensure returns a verified invocation-owned scanner executable, downloading
// the pinned archive into the repository tool cache on first use. The cache
// lock is held until the returned ToolInfo is closed so cache repair cannot
// race execution.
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
	lockRelease, err := lockScannerCache(ctx, fsRoot, layout)
	if err != nil {
		_ = fsRoot.Close()
		return ToolInfo{}, err
	}
	handedOff := false
	defer func() {
		if !handedOff {
			_ = lockRelease()
			_ = fsRoot.Close()
		}
	}()
	cached := verifyScannerCacheLayout(fsRoot, layout, expectedDigest) == nil
	if !cached {
		if err := c.downloadAndCacheScanner(ctx, fsRoot, layout, config, flavor, expectedDigest); err != nil {
			return ToolInfo{}, err
		}
	}
	invocationLayout, err := createInvocationScanner(fsRoot, layout, config.Scanner.Version, expectedDigest)
	if err != nil {
		return ToolInfo{}, err
	}
	release := newScannerToolRelease(fsRoot, invocationLayout.rootRelative, lockRelease)
	handedOff = true
	return ToolInfo{
		Path:    filepath.Join(fsRoot.rootPath, invocationLayout.binaryRelative),
		Version: config.Scanner.Version,
		Flavor:  flavor,
		Cached:  cached,
		release: release,
	}, nil
}

func lockScannerCache(ctx context.Context, fsRoot *repoFS, layout scannerCacheLayout) (func() error, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := fsRoot.mkdirAll("scanner cache lock directory", scannerCacheLockDirectory); err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(layout.rootRelative))
	lockRelative := filepath.Join(filepath.FromSlash(scannerCacheLockDirectory), "scanner-"+hex.EncodeToString(sum[:])+".lock")
	cleanLock, err := fsRoot.validateNoSymlinks("scanner cache lock", lockRelative, true)
	if err != nil {
		return nil, err
	}
	file, err := fsRoot.root.OpenFile(cleanLock, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open scanner cache lock: %w", err)
	}
	for {
		err = lockScannerCacheFile(file)
		if err == nil {
			break
		}
		if !errors.Is(err, errScannerCacheLocked) {
			_ = file.Close()
			return nil, fmt.Errorf("lock scanner cache: %w", err)
		}
		if err := sleepContext(ctx, scannerCacheLockPollInterval); err != nil {
			_ = file.Close()
			return nil, err
		}
	}
	released := false
	release := func() error {
		if released {
			return nil
		}
		released = true
		unlockErr := unlockScannerCacheFile(file)
		closeErr := file.Close()
		if unlockErr != nil {
			return unlockErr
		}
		return closeErr
	}
	return release, nil
}

func (c HTTPToolCache) downloadAndCacheScanner(ctx context.Context, fsRoot *repoFS, layout scannerCacheLayout, config Config, flavor, expectedDigest string) error {
	if err := removeScannerCacheRoot(fsRoot, layout, expectedDigest); err != nil {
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
	return extractAndInstallScanner(fsRoot, layout, archive, config.Scanner.Version, expectedDigest)
}

func extractAndInstallScanner(fsRoot *repoFS, layout scannerCacheLayout, archive, version, expectedDigest string) error {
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
	extractedBinary := filepath.Join(extractDir, layout.distribution, "bin", layout.binaryName)
	if err := prepareExtractedScanner(extractedBinary, layout); err != nil {
		return err
	}
	cachedArchive := filepath.Join(extractDir, scannerCacheArchiveName)
	if _, err := os.Lstat(cachedArchive); err == nil {
		return errors.New("scanner archive conflicts with cache archive path")
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect scanner cache archive path: %w", err)
	}
	if err := os.Rename(archive, cachedArchive); err != nil {
		return fmt.Errorf("retain verified scanner archive in cache: %w", err)
	}
	stagingRelative, err := filepath.Rel(fsRoot.rootPath, extractDir)
	if err != nil {
		return fmt.Errorf("resolve scanner staging path: %w", err)
	}
	stagingRelative = filepath.ToSlash(stagingRelative)
	if err := verifyScannerCacheLayout(fsRoot, layout.withRoot(stagingRelative), expectedDigest); err != nil {
		return fmt.Errorf("verify extracted scanner cache: %w", err)
	}
	if _, err := fsRoot.root.Lstat(layout.rootRelative); err == nil {
		return errors.New("scanner cache target appeared during installation; refusing overwrite")
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect scanner cache target: %w", err)
	}
	if err := fsRoot.root.Rename(filepath.FromSlash(stagingRelative), layout.rootRelative); err != nil {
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
	return extractScannerArchive(&reader.Reader, destination)
}

func extractScannerArchive(reader *zip.Reader, destination string) error {
	if _, err := indexScannerArchive(reader); err != nil {
		return err
	}
	base, err := filepath.Abs(destination)
	if err != nil {
		return fmt.Errorf("resolve extraction root: %w", err)
	}
	for _, entry := range reader.File {
		target, entryErr := safeArchiveTarget(base, entry)
		if entryErr != nil {
			return entryErr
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
	name, err := scannerArchiveEntryPath(entry)
	if err != nil {
		return "", err
	}
	target := filepath.Join(base, filepath.FromSlash(name))
	relative, err := filepath.Rel(base, target)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || relative == "." {
		return "", fmt.Errorf("scanner archive path escapes extraction root: %q", entry.Name)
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
	_, copyErr := io.Copy(output, io.LimitReader(input, maxScannerUncompressedBytes))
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
