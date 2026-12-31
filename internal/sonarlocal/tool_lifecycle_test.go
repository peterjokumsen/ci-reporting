package sonarlocal

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type failingHashReader struct{}

func (failingHashReader) Read([]byte) (int, error) {
	return 0, errors.New("read failed")
}

func writeZipBytes(t *testing.T, entries []zipEntry) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, entry := range entries {
		header := &zip.FileHeader{Name: entry.name, Method: zip.Deflate}
		if entry.mode != 0 {
			header.SetMode(entry.mode)
		}
		created, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := created.Write([]byte(entry.content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

type zipEntry struct {
	name    string
	content string
	mode    os.FileMode
}

func TestHTTPToolCacheScopeAndLockFailureBranches(t *testing.T) {
	missingDigestConfig := testConfig(t)
	missingDigestConfig.Scanner.SHA256 = map[string]string{}
	if _, err := (HTTPToolCache{}).Ensure(context.Background(), t.TempDir(), missingDigestConfig); err == nil {
		t.Fatal("missing pinned platform checksum should fail")
	}
	baseConfig := testConfig(t)
	flavor, _, err := localScannerPlatform()
	if err != nil {
		t.Skip(err)
	}
	baseConfig.Scanner.SHA256 = map[string]string{flavor: strings.Repeat("a", 64)}
	for _, toolCacheDir := range []string{"", "../escape", ".git/cache"} {
		config := baseConfig
		config.Local.ToolCacheDir = toolCacheDir
		if _, err := (HTTPToolCache{}).Ensure(context.Background(), t.TempDir(), config); err == nil {
			t.Errorf("toolCacheDir %q should fail layout validation", toolCacheDir)
		}
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (HTTPToolCache{}).Ensure(canceled, t.TempDir(), baseConfig); err == nil {
		t.Fatal("canceled context should fail Ensure")
	}
	if _, err := (HTTPToolCache{}).Ensure(context.Background(), filepath.Join(t.TempDir(), "missing"), baseConfig); err == nil {
		t.Fatal("missing repository root should fail Ensure")
	}
	_, config, _, _, _ := setupScannerCacheFixture(t, "#!/bin/sh\nexit 0\n", "trusted-jar")
	repo := t.TempDir()
	cache := HTTPToolCache{HTTPClient: &http.Client{Timeout: 5 * time.Second}}
	info, err := cache.Ensure(context.Background(), repo, config)
	if err != nil {
		t.Fatal(err)
	}
	waitCtx, cancelWait := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancelWait()
	if _, err := cache.Ensure(waitCtx, repo, config); err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting Ensure error = %v, want deadline exceeded", err)
	}
	if err := info.Close(); err != nil {
		t.Fatal(err)
	}
	if err := info.Close(); err != nil {
		t.Fatalf("ToolInfo.Close must be idempotent: %v", err)
	}
	conflictArchive := makeZip(t, map[string]string{
		"archive.zip": "conflict",
		"sonar-scanner-" + config.Scanner.Version + "-" + flavor + "/bin/sonar-scanner": "bin",
	})
	conflictServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(conflictArchive)
	}))
	defer conflictServer.Close()
	conflictConfig := scannerTestConfig(t, conflictServer.URL, zipDigest(conflictArchive))
	if _, err := (HTTPToolCache{HTTPClient: conflictServer.Client()}).Ensure(context.Background(), t.TempDir(), conflictConfig); err == nil {
		t.Fatal("archive conflicting with cache archive path should fail installation")
	}
	badURL := baseConfig
	badURL.Scanner.BinariesURL = "://bad-url"
	if _, err := (HTTPToolCache{}).Ensure(context.Background(), t.TempDir(), badURL); err == nil {
		t.Fatal("invalid scanner download URL should fail")
	}
	unreachable := baseConfig
	unreachable.Scanner.BinariesURL = "http://127.0.0.1:1"
	if _, err := (HTTPToolCache{HTTPClient: &http.Client{Timeout: 200 * time.Millisecond}}).Ensure(context.Background(), t.TempDir(), unreachable); err == nil {
		t.Fatal("unreachable scanner download should fail")
	}
	blockedRepo := t.TempDir()
	rootRelative, err := cleanRepoRelativePath("scanner cache", filepath.Join(config.Local.ToolCacheDir, config.Scanner.Version+"-"+flavor))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(rootRelative))
	lockDir := filepath.Join(blockedRepo, filepath.FromSlash(scannerCacheLockDirectory))
	if err := os.MkdirAll(filepath.Join(lockDir, "scanner-"+hex.EncodeToString(sum[:])+".lock"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := (HTTPToolCache{}).Ensure(context.Background(), blockedRepo, config); err == nil {
		t.Fatal("directory lock path should fail Ensure")
	}
}

func TestScannerToolReleaseAndInvocationFailureBranches(t *testing.T) {
	root := t.TempDir()
	fsRoot, err := openRepoFS(root)
	if err != nil {
		t.Fatal(err)
	}
	lockCalls := 0
	release := newScannerToolRelease(fsRoot, ".", func() error {
		lockCalls++
		return errors.New("unlock failed")
	})
	firstErr := release()
	if firstErr == nil || !strings.Contains(firstErr.Error(), "unlock failed") {
		t.Fatalf("release error = %v", firstErr)
	}
	if lockCalls != 1 {
		t.Fatalf("lock release calls = %d", lockCalls)
	}
	if err := release(); err != nil {
		t.Fatalf("second release should be no-op: %v", err)
	}

	badParent := t.TempDir()
	if err := os.WriteFile(filepath.Join(badParent, ".cache"), []byte("file"), 0o644); err != nil {
		t.Fatal(err)
	}
	badFS, err := openRepoFS(badParent)
	if err != nil {
		t.Fatal(err)
	}
	layout := scannerCacheLayout{
		rootRelative:    ".cache/sonar-scanner/version-flavor",
		parentRelative:  ".cache/sonar-scanner",
		archiveRelative: ".cache/sonar-scanner/version-flavor/archive.zip",
		distribution:    "sonar-scanner-version-flavor",
		binaryName:      "sonar-scanner",
	}
	if _, err := createInvocationScanner(badFS, layout, "1.0.0", strings.Repeat("a", 64)); err == nil {
		t.Fatal("invocation creation under file cache parent should fail")
	}
	_ = badFS.Close()
	emptyRepo := t.TempDir()
	emptyFS, err := openRepoFS(emptyRepo)
	if err != nil {
		t.Fatal(err)
	}
	if err := populateInvocationScanner(emptyFS, layout, layout, strings.Repeat("a", 64)); err == nil {
		t.Fatal("populate without pinned archive should fail")
	}
	_ = emptyFS.Close()
	symlinkRepo := t.TempDir()
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(symlinkRepo, ".cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(symlinkRepo, ".cache", "sonar-local")); err != nil {
		t.Fatal(err)
	}
	symlinkFS, err := openRepoFS(symlinkRepo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := createInvocationScanner(symlinkFS, layout, "1.0.0", strings.Repeat("a", 64)); err == nil {
		t.Fatal("invocation creation through symlinked parent should fail")
	}
	_ = symlinkFS.Close()

	writeRoot := t.TempDir()
	writeFS, err := openRepoFS(writeRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writeFS.Close() }()
	closed, err := os.CreateTemp(writeRoot, "closed-")
	if err != nil {
		t.Fatal(err)
	}
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	validLayout := layout.withRoot("root")
	if err := writeInvocationArchive(writeFS, closed, validLayout); err == nil {
		t.Fatal("closed source archive should fail")
	}
	source := filepath.Join(writeRoot, "source.zip")
	if err := os.WriteFile(source, []byte("content"), 0o644); err != nil {
		t.Fatal(err)
	}
	sourceFile, err := os.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sourceFile.Close() }()
	unsafeLayout := layout.withRoot("root")
	unsafeLayout.archiveRelative = "../escape.zip"
	if err := writeInvocationArchive(writeFS, sourceFile, unsafeLayout); err == nil {
		t.Fatal("unsafe invocation archive path should fail")
	}
	if err := os.MkdirAll(filepath.Join(writeRoot, "root"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(writeRoot, "root", "archive.zip"), []byte("existing"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeInvocationArchive(writeFS, sourceFile, validLayout); err == nil {
		t.Fatal("existing invocation archive target should fail")
	}
	dirSource, err := os.Open(writeRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dirSource.Close() }()
	copyLayout := layout.withRoot("copy")
	if err := writeInvocationArchive(writeFS, dirSource, copyLayout); err == nil {
		t.Fatal("directory archive source should fail copy")
	}
	closedRoot := t.TempDir()
	closedFS, err := openRepoFS(closedRoot)
	if err != nil {
		t.Fatal(err)
	}
	if err := closedFS.Close(); err != nil {
		t.Fatal(err)
	}
	closedRelease := newScannerToolRelease(closedFS, "root", func() error { return nil })
	if err := closedRelease(); err == nil {
		t.Fatal("release with closed repository root should report errors")
	}
}

func TestPopulateInvocationScannerFailureBranches(t *testing.T) {
	flavor, binaryName, err := localScannerPlatform()
	if err != nil {
		t.Skip(err)
	}
	config := testConfig(t)
	config.Local.ToolCacheDir = ".cache/sonar-scanner"
	distribution := "sonar-scanner-" + config.Scanner.Version + "-" + flavor
	archive := makeZip(t, map[string]string{
		distribution + "/bin/" + binaryName:     "#!/bin/sh\nexit 0\n",
		distribution + "/lib/sonar-scanner.jar": "jar",
	})
	digest := zipDigest(archive)
	repo := t.TempDir()
	layout, err := newScannerCacheLayout(config, flavor, binaryName)
	if err != nil {
		t.Fatal(err)
	}
	cacheRoot := filepath.Join(repo, filepath.FromSlash(filepath.ToSlash(layout.rootRelative)))
	if err := os.MkdirAll(cacheRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheRoot, "archive.zip"), archive, 0o644); err != nil {
		t.Fatal(err)
	}
	fsRoot, err := openRepoFS(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fsRoot.Close() }()
	if err := populateInvocationScanner(fsRoot, layout, layout.withRoot("missing-invocation"), digest); err == nil {
		t.Fatal("missing invocation directory should fail")
	}
	fileInvocation := filepath.Join(repo, "file-invocation")
	if err := os.WriteFile(fileInvocation, []byte("file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := populateInvocationScanner(fsRoot, layout, layout.withRoot("file-invocation"), digest); err == nil {
		t.Fatal("file invocation destination should fail extraction")
	}
	existingArchiveInvocation := filepath.Join(repo, "existing-archive-invocation")
	if err := os.MkdirAll(existingArchiveInvocation, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(existingArchiveInvocation, "archive.zip"), []byte("existing"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := populateInvocationScanner(fsRoot, layout, layout.withRoot("existing-archive-invocation"), digest); err == nil {
		t.Fatal("existing invocation archive should fail")
	}
	unexpectedInvocation := filepath.Join(repo, "unexpected-invocation")
	if err := os.MkdirAll(unexpectedInvocation, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unexpectedInvocation, "unexpected.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := populateInvocationScanner(fsRoot, layout, layout.withRoot("unexpected-invocation"), digest); err == nil {
		t.Fatal("invocation copy with unexpected content should fail verification")
	}
	if _, err := createInvocationScanner(fsRoot, layout, "1.0.0", strings.Repeat("a", 64)); err == nil {
		t.Fatal("invocation creation with wrong pinned digest should fail and clean staging")
	}
	if runtime.GOOS != "windows" {
		toolsParent := filepath.Join(repo, filepath.FromSlash(scannerInvocationDirectory))
		if err := os.Chmod(toolsParent, 0o500); err != nil {
			t.Fatal(err)
		}
		if _, err := createInvocationScanner(fsRoot, layout, "1.0.0", digest); err == nil {
			t.Fatal("invocation creation in unwritable parent should fail")
		}
		if err := os.Chmod(toolsParent, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Direct extractor failure branches.
	if err := extractZipSafely(filepath.Join(repo, "missing.zip"), repo); err == nil {
		t.Fatal("missing archive should fail extraction")
	}
	invalid := filepath.Join(repo, "invalid.zip")
	if err := os.WriteFile(invalid, []byte("not a zip"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := extractZipSafely(invalid, repo); err == nil {
		t.Fatal("invalid archive should fail extraction")
	}
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	destinationFile := filepath.Join(t.TempDir(), "destination-file")
	if err := os.WriteFile(destinationFile, []byte("file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := extractScannerArchive(reader, destinationFile); err == nil {
		t.Fatal("extraction into a file destination should fail")
	}
}

func TestScannerArchiveIndexAndVerificationFailureBranches(t *testing.T) {
	cases := []struct {
		name    string
		entries []zipEntry
	}{
		{name: "empty archive", entries: nil},
		{name: "symlink entry", entries: []zipEntry{{name: "link", content: "target", mode: os.ModeSymlink | 0o777}}},
		{name: "unsafe parent path", entries: []zipEntry{{name: "../escape.txt", content: "x", mode: 0o644}}},
		{name: "duplicate file", entries: []zipEntry{{name: "a", content: "1", mode: 0o644}, {name: "a", content: "2", mode: 0o644}}},
		{name: "duplicate directory", entries: []zipEntry{{name: "dir/", content: "", mode: os.ModeDir | 0o755}, {name: "dir/", content: "", mode: os.ModeDir | 0o755}}},
		{name: "file directory conflict", entries: []zipEntry{{name: "a", content: "1", mode: 0o644}, {name: "a/b", content: "2", mode: 0o644}}},
		{name: "unclean path", entries: []zipEntry{{name: "a//b", content: "1", mode: 0o644}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := writeZipBytes(t, tc.entries)
			reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := indexScannerArchive(reader); err == nil {
				t.Fatalf("indexScannerArchive accepted %s", tc.name)
			}
		})
	}
	if _, _, err := hashStreamSHA256(strings.NewReader("abcd"), 3); err == nil {
		t.Fatal("over-limit stream should fail")
	}
	if _, err := readerMatchesSHA256(failingHashReader{}, strings.Repeat("a", 64)); err == nil {
		t.Fatal("reader error should fail")
	}

	flavor, binaryName, err := localScannerPlatform()
	if err != nil {
		t.Skip(err)
	}
	config := testConfig(t)
	distribution := "sonar-scanner-" + config.Scanner.Version + "-" + flavor
	layout, err := newScannerCacheLayout(config, flavor, binaryName)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	fsRoot, err := openRepoFS(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fsRoot.Close() }()
	layout = layout.withRoot("cache")
	if err := os.MkdirAll(filepath.Join(root, "cache", "archive.zip"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := verifyScannerCacheLayout(fsRoot, layout, strings.Repeat("a", 64)); err == nil {
		t.Fatal("directory archive should fail verification")
	}
	if err := os.RemoveAll(filepath.Join(root, "cache")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	invalidArchive := []byte("not a zip archive")
	if err := os.WriteFile(filepath.Join(root, "cache", "archive.zip"), invalidArchive, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifyScannerCacheLayout(fsRoot, layout, DigestData(invalidArchive)); err == nil {
		t.Fatal("invalid zip should fail verification")
	}
	missingBinary := makeZip(t, map[string]string{distribution + "/lib/other.jar": "jar"})
	if err := os.WriteFile(filepath.Join(root, "cache", "archive.zip"), missingBinary, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifyScannerCacheLayout(fsRoot, layout, zipDigest(missingBinary)); err == nil {
		t.Fatal("archive missing pinned binary should fail verification")
	}
	conflictArchive := makeZip(t, map[string]string{
		"archive.zip":                       "conflict",
		distribution + "/bin/" + binaryName: "bin",
	})
	if err := os.WriteFile(filepath.Join(root, "cache", "archive.zip"), conflictArchive, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifyScannerCacheLayout(fsRoot, layout, zipDigest(conflictArchive)); err == nil {
		t.Fatal("archive conflicting with cache archive should fail verification")
	}
	validArchive := makeZip(t, map[string]string{distribution + "/bin/" + binaryName: "bin"})
	reader, err := zip.NewReader(bytes.NewReader(validArchive), int64(len(validArchive)))
	if err != nil {
		t.Fatal(err)
	}
	index, err := indexScannerArchive(reader)
	if err != nil {
		t.Fatal(err)
	}
	zipFile := index.files[pathJoinForTest(distribution, "bin", binaryName)]
	if err := os.MkdirAll(filepath.Join(root, "cache", "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := verifyCachedScannerFile(fsRoot, layout, "missing", zipFile, nil); err == nil {
		t.Fatal("missing cached scanner file should fail")
	}
	if err := verifyCachedScannerFile(fsRoot, layout, "dir", zipFile, nil); err == nil {
		t.Fatal("directory cached scanner file should fail")
	}
	if err := verifyScannerCacheTree(fsRoot, layout.withRoot("missing"), index); err == nil {
		t.Fatal("missing cache tree should fail")
	}
	uncleanArchive := writeZipBytes(t, []zipEntry{{name: "a//b", content: "x", mode: 0o644}})
	if err := os.WriteFile(filepath.Join(root, "cache", "archive.zip"), uncleanArchive, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifyScannerCacheLayout(fsRoot, layout, DigestData(uncleanArchive)); err == nil {
		t.Fatal("unclean archive path should fail index verification")
	}
	if runtime.GOOS != "windows" {
		archivePath := filepath.Join(root, "cache", "archive.zip")
		if err := os.WriteFile(archivePath, validArchive, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(archivePath, 0o000); err != nil {
			t.Fatal(err)
		}
		if err := verifyScannerCacheLayout(fsRoot, layout, zipDigest(validArchive)); err == nil {
			t.Fatal("unreadable cached archive should fail verification")
		}
		if err := os.Chmod(archivePath, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	entry := &zip.File{FileHeader: zip.FileHeader{Name: "../escape.txt"}}
	if _, err := safeArchiveTarget(root, entry); err == nil {
		t.Fatal("unsafe archive target should fail")
	}
	prepRoot := t.TempDir()
	prepLayout := layout
	if err := prepareExtractedScanner(filepath.Join(prepRoot, "missing-binary"), prepLayout); err == nil {
		t.Fatal("missing extracted binary should fail preparation")
	}
	if err := prepareExtractedScanner(prepRoot, prepLayout); err == nil {
		t.Fatal("directory extracted binary should fail preparation")
	}
	missingParentLayout := layout.withRoot("missing-parent/root")
	if err := extractAndInstallScanner(fsRoot, missingParentLayout, filepath.Join(root, "does-not-exist.zip"), "1.0.0", strings.Repeat("a", 64)); err == nil {
		t.Fatal("missing extraction parent should fail installation")
	}
	if runtime.GOOS != "windows" {
		readonlyRepo := t.TempDir()
		readonlyFS, err := openRepoFS(readonlyRepo)
		if err != nil {
			t.Fatal(err)
		}
		parent := filepath.Join(readonlyRepo, ".cache", "sonar-scanner")
		if err := os.MkdirAll(parent, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(parent, 0o500); err != nil {
			t.Fatal(err)
		}
		readonlyLayout := layout.withRoot(".cache/sonar-scanner/version-flavor")
		archivePath := filepath.Join(readonlyRepo, "archive.zip")
		if err := os.WriteFile(archivePath, validArchive, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := extractAndInstallScanner(readonlyFS, readonlyLayout, archivePath, "1.0.0", zipDigest(validArchive)); err == nil {
			t.Fatal("unwritable extraction parent should fail")
		}
		_ = os.Chmod(parent, 0o755)
		_ = readonlyFS.Close()
	}
	defaultPermissionsArchive := writeZipBytes(t, []zipEntry{{name: "dist/file.txt", content: "x"}})
	defaultZipPath := filepath.Join(root, "default-mode.zip")
	if err := os.WriteFile(defaultZipPath, defaultPermissionsArchive, 0o644); err != nil {
		t.Fatal(err)
	}
	defaultDestination := filepath.Join(root, "default-mode-destination")
	if err := extractZipSafely(defaultZipPath, defaultDestination); err != nil {
		t.Fatalf("default mode extraction failed: %v", err)
	}
}

func pathJoinForTest(elements ...string) string {
	return strings.Join(elements, "/")
}

func TestManagedScannerCacheRemovalFailureBranches(t *testing.T) {
	root := t.TempDir()
	fsRoot, err := openRepoFS(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fsRoot.Close() }()
	layout := scannerCacheLayout{rootRelative: "cache/root", distribution: "dist", binaryName: "bin"}
	if err := os.MkdirAll(filepath.Join(root, "cache", "root"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := removeManagedScannerCache(fsRoot, layout, managedScannerCache{
		files: map[string]bool{"missing.txt": true},
		dirs:  map[string]bool{"missing-dir": true},
	}); err != nil {
		t.Fatalf("missing managed entries should be ignored: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "cache", "root", "dist", "file"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := removeManagedScannerCache(fsRoot, layout, managedScannerCache{
		files: map[string]bool{"dist/file": true},
		dirs:  map[string]bool{"dist": true},
	}); err == nil {
		t.Fatal("directory replacing managed file should fail cleanup")
	}
	if err := os.RemoveAll(filepath.Join(root, "cache", "root")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "cache", "root"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "cache", "root", "dist"), []byte("file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := removeManagedScannerCache(fsRoot, layout, managedScannerCache{
		files: map[string]bool{},
		dirs:  map[string]bool{"dist": true},
	}); err == nil {
		t.Fatal("file replacing managed directory should fail cleanup")
	}
	if err := os.RemoveAll(filepath.Join(root, "cache", "root")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "cache", "root"), 0o755); err != nil {
		t.Fatal(err)
	}
	unexpected := filepath.Join(root, "cache", "root", "unexpected.txt")
	if err := os.WriteFile(unexpected, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := removeManagedScannerCache(fsRoot, layout, managedScannerCache{
		files: map[string]bool{},
		dirs:  map[string]bool{},
	}); err == nil {
		t.Fatal("non-empty cache root should fail cleanup")
	}
	if data, err := os.ReadFile(unexpected); err != nil || string(data) != "keep" {
		t.Fatalf("unexpected file changed: %q %v", data, err)
	}
}
