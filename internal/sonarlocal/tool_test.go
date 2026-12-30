package sonarlocal

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

func makeZip(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tool.zip")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	for name, content := range entries {
		header := &zip.FileHeader{Name: name, Method: zip.Deflate}
		if strings.HasSuffix(name, "/") {
			header.SetMode(os.ModeDir | 0o755)
		} else {
			header.SetMode(0o755)
		}
		entry, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func zipDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func scannerTestConfig(t *testing.T, baseURL, digest string) Config {
	t.Helper()
	config := testConfig(t)
	flavor, _, err := localScannerPlatform()
	if err != nil {
		t.Skipf("unsupported test platform: %v", err)
	}
	config.Scanner.BinariesURL = baseURL
	config.Scanner.SHA256 = map[string]string{flavor: digest}
	config.Local.ToolCacheDir = ".cache/sonar-scanner"
	return config
}

func TestHTTPToolCacheDownloadsVerifiesCachesAndReusesTool(t *testing.T) {
	flavor, binaryName, err := localScannerPlatform()
	if err != nil {
		t.Skip(err)
	}
	configTemplate := testConfig(t)
	distribution := "sonar-scanner-" + configTemplate.Scanner.Version + "-" + flavor
	archive := makeZip(t, map[string]string{
		distribution + "/":                      "",
		distribution + "/bin/" + binaryName:     "#!/bin/sh\nexit 0\n",
		distribution + "/lib/sonar-scanner.jar": "jar",
	})
	digest := zipDigest(archive)
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		expectedPath := "/sonar-scanner-cli-" + configTemplate.Scanner.Version + "-" + flavor + ".zip"
		if r.URL.Path != expectedPath {
			t.Errorf("download path = %q, want %q", r.URL.Path, expectedPath)
		}
		_, _ = w.Write(archive)
	}))
	defer server.Close()
	config := scannerTestConfig(t, server.URL, digest)
	repo := t.TempDir()
	cache := HTTPToolCache{HTTPClient: server.Client()}
	info, err := cache.Ensure(context.Background(), repo, config)
	if err != nil {
		t.Fatal(err)
	}
	if info.Cached || info.Version != config.Scanner.Version || info.Flavor != flavor {
		t.Fatalf("unexpected tool info: %+v", info)
	}
	if target, err := filepath.EvalSymlinks(info.Path); err != nil {
		t.Fatalf("scanner path missing: %v", err)
	} else if _, err := os.Stat(target); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		stat, err := os.Stat(info.Path)
		if err != nil || stat.Mode().Perm()&0o111 == 0 {
			t.Fatalf("scanner binary not executable: %v %v", stat, err)
		}
	}
	if _, err := os.Stat(filepath.Join(repo, ".cache", "sonar-scanner", config.Scanner.Version+"-"+flavor, ".verified")); err != nil {
		t.Fatalf("cache marker missing: %v", err)
	}
	second, err := cache.Ensure(context.Background(), repo, config)
	if err != nil {
		t.Fatal(err)
	}
	if !second.Cached || second.Path != info.Path {
		t.Fatalf("second ensure did not reuse cache: %+v", second)
	}
	if hits.Load() != 1 {
		t.Fatalf("download hits = %d, want 1", hits.Load())
	}
	// A corrupted marker forces a fresh verified download instead of trusting stale cache.
	if err := os.WriteFile(filepath.Join(repo, ".cache", "sonar-scanner", config.Scanner.Version+"-"+flavor, ".verified"), []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	repaired, err := cache.Ensure(context.Background(), repo, config)
	if err != nil {
		t.Fatal(err)
	}
	if repaired.Cached || hits.Load() != 2 {
		t.Fatalf("tampered cache should redownload: %+v hits=%d", repaired, hits.Load())
	}
}

func TestHTTPToolCacheRejectsChecksumArchiveAndHTTPFailures(t *testing.T) {
	flavor, binaryName, err := localScannerPlatform()
	if err != nil {
		t.Skip(err)
	}
	configTemplate := testConfig(t)
	distribution := "sonar-scanner-" + configTemplate.Scanner.Version + "-" + flavor
	validArchive := makeZip(t, map[string]string{distribution + "/bin/" + binaryName: "bin"})
	t.Run("checksum mismatch", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(validArchive)
		}))
		defer server.Close()
		config := scannerTestConfig(t, server.URL, strings.Repeat("0", 64))
		repo := t.TempDir()
		_, err := (HTTPToolCache{HTTPClient: server.Client()}).Ensure(context.Background(), repo, config)
		if err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
			t.Fatalf("checksum mismatch error = %v", err)
		}
		cacheEntries, _ := os.ReadDir(filepath.Join(repo, ".cache", "sonar-scanner"))
		if len(cacheEntries) != 0 {
			t.Fatalf("failed download left cache entries: %v", cacheEntries)
		}
	})
	t.Run("http error", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer server.Close()
		config := scannerTestConfig(t, server.URL, zipDigest(validArchive))
		_, err := (HTTPToolCache{HTTPClient: server.Client()}).Ensure(context.Background(), t.TempDir(), config)
		if err == nil || !strings.Contains(err.Error(), "unexpected HTTP 500") {
			t.Fatalf("http error = %v", err)
		}
	})
	t.Run("zip slip rejected", func(t *testing.T) {
		archive := makeZip(t, map[string]string{
			distribution + "/bin/" + binaryName: "bin",
			"../escape.txt":                     "escape",
		})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(archive)
		}))
		defer server.Close()
		config := scannerTestConfig(t, server.URL, zipDigest(archive))
		repo := t.TempDir()
		if _, err := (HTTPToolCache{HTTPClient: server.Client()}).Ensure(context.Background(), repo, config); err == nil {
			t.Fatal("zip slip archive should fail")
		}
		if _, err := os.Stat(filepath.Join(repo, "escape.txt")); !os.IsNotExist(err) {
			t.Fatal("zip slip wrote outside extraction root")
		}
	})
	t.Run("missing pinned binary", func(t *testing.T) {
		archive := makeZip(t, map[string]string{distribution + "/lib/other.jar": "jar"})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(archive)
		}))
		defer server.Close()
		config := scannerTestConfig(t, server.URL, zipDigest(archive))
		if _, err := (HTTPToolCache{HTTPClient: server.Client()}).Ensure(context.Background(), t.TempDir(), config); err == nil || !strings.Contains(err.Error(), "missing") {
			t.Fatalf("missing binary error = %v", err)
		}
	})
	t.Run("missing platform checksum", func(t *testing.T) {
		config := scannerTestConfig(t, "https://example.invalid", zipDigest(validArchive))
		config.Scanner.SHA256 = map[string]string{}
		if _, err := (HTTPToolCache{}).Ensure(context.Background(), t.TempDir(), config); err == nil || !strings.Contains(err.Error(), "no pinned SHA-256") {
			t.Fatalf("missing checksum error = %v", err)
		}
	})
	if fmt.Sprint(flavor) == "" {
		t.Fatal("flavor must not be empty")
	}
}
