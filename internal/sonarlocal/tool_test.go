package sonarlocal

import (
	"archive/zip"
	"bytes"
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
	"sync"
	"sync/atomic"
	"testing"
	"time"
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
	if _, err := os.Stat(filepath.Join(repo, ".cache", "sonar-scanner", config.Scanner.Version+"-"+flavor, "archive.zip")); err != nil {
		t.Fatalf("pinned cache archive missing: %v", err)
	}
	if err := info.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := cache.Ensure(context.Background(), repo, config)
	if err != nil {
		t.Fatal(err)
	}
	if !second.Cached || second.Path == info.Path {
		t.Fatalf("second ensure did not reuse cache with isolated invocation copy: %+v", second)
	}
	if hits.Load() != 1 {
		t.Fatalf("download hits = %d, want 1", hits.Load())
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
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

func setupScannerCacheFixture(t *testing.T, binaryContent, dependencyContent string) (string, Config, string, *atomic.Int32, *httptest.Server) {
	t.Helper()
	flavor, binaryName, err := localScannerPlatform()
	if err != nil {
		t.Skip(err)
	}
	configTemplate := testConfig(t)
	distribution := "sonar-scanner-" + configTemplate.Scanner.Version + "-" + flavor
	archive := makeZip(t, map[string]string{
		distribution + "/":                      "",
		distribution + "/bin/" + binaryName:     binaryContent,
		distribution + "/lib/sonar-scanner.jar": dependencyContent,
	})
	digest := zipDigest(archive)
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write(archive)
	}))
	t.Cleanup(server.Close)
	return distribution, scannerTestConfig(t, server.URL, digest), digest, &hits, server
}

func TestHTTPToolCacheDetectsTamperedExecutableAndDependency(t *testing.T) {
	for _, tc := range []struct {
		name   string
		target string
	}{
		{name: "executable", target: "bin"},
		{name: "dependency", target: "lib"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			flavor, binaryName, err := localScannerPlatform()
			if err != nil {
				t.Skip(err)
			}
			distribution, config, _, hits, _ := setupScannerCacheFixture(t, "#!/bin/sh\nexit 0\n", "trusted-jar")
			repo := t.TempDir()
			cache := HTTPToolCache{HTTPClient: &http.Client{Timeout: 5 * time.Second}}
			info, err := cache.Ensure(context.Background(), repo, config)
			if err != nil {
				t.Fatal(err)
			}
			if err := info.Close(); err != nil {
				t.Fatal(err)
			}
			cachedRoot := filepath.Join(repo, ".cache", "sonar-scanner", config.Scanner.Version+"-"+flavor)
			tamperedPath := filepath.Join(cachedRoot, distribution, "bin", binaryName)
			if tc.target == "lib" {
				tamperedPath = filepath.Join(cachedRoot, distribution, "lib", "sonar-scanner.jar")
			}
			if err := os.WriteFile(tamperedPath, []byte("tampered"), 0o755); err != nil {
				t.Fatal(err)
			}
			repaired, err := cache.Ensure(context.Background(), repo, config)
			if err != nil {
				t.Fatalf("tampered %s should be repaired: %v", tc.name, err)
			}
			if repaired.Cached || repaired.Path == info.Path {
				t.Fatalf("tampered %s was accepted from cache: %+v", tc.name, repaired)
			}
			if hits.Load() != 2 {
				t.Fatalf("tampered %s download hits = %d, want 2", tc.name, hits.Load())
			}
			if err := repaired.Close(); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(tamperedPath)
			if err != nil {
				t.Fatal(err)
			}
			want := "trusted-jar"
			if tc.target == "bin" {
				want = "#!/bin/sh\nexit 0\n"
			}
			if string(data) != want {
				t.Fatalf("tampered %s was not restored: %q", tc.name, data)
			}
		})
	}
}

func TestHTTPToolCacheRepairsTreeAndPermissionTampering(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, cacheRoot, distribution, binaryName string)
	}{
		{
			name: "same size dependency content",
			mutate: func(t *testing.T, cacheRoot, distribution, _ string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(cacheRoot, distribution, "lib", "sonar-scanner.jar"), []byte("trusted-jaX"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "missing dependency",
			mutate: func(t *testing.T, cacheRoot, distribution, _ string) {
				t.Helper()
				if err := os.Remove(filepath.Join(cacheRoot, distribution, "lib", "sonar-scanner.jar")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "executable mode removed",
			mutate: func(t *testing.T, cacheRoot, distribution, binaryName string) {
				t.Helper()
				if runtime.GOOS == "windows" {
					return
				}
				if err := os.Chmod(filepath.Join(cacheRoot, distribution, "bin", binaryName), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			flavor, binaryName, err := localScannerPlatform()
			if err != nil {
				t.Skip(err)
			}
			distribution, config, _, hits, _ := setupScannerCacheFixture(t, "#!/bin/sh\nexit 0\n", "trusted-jar")
			repo := t.TempDir()
			cache := HTTPToolCache{HTTPClient: &http.Client{Timeout: 5 * time.Second}}
			info, err := cache.Ensure(context.Background(), repo, config)
			if err != nil {
				t.Fatal(err)
			}
			if err := info.Close(); err != nil {
				t.Fatal(err)
			}
			cacheRoot := filepath.Join(repo, ".cache", "sonar-scanner", config.Scanner.Version+"-"+flavor)
			tc.mutate(t, cacheRoot, distribution, binaryName)
			repaired, err := cache.Ensure(context.Background(), repo, config)
			if err != nil {
				t.Fatalf("cache %s should be repaired: %v", tc.name, err)
			}
			if repaired.Cached || hits.Load() != 2 {
				t.Fatalf("cache %s was not repaired: %+v hits=%d", tc.name, repaired, hits.Load())
			}
			if err := repaired.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHTTPToolCacheRefusesUnverifiableExistingTargets(t *testing.T) {
	flavor, binaryName, err := localScannerPlatform()
	if err != nil {
		t.Skip(err)
	}
	configTemplate := testConfig(t)
	distribution := "sonar-scanner-" + configTemplate.Scanner.Version + "-" + flavor
	archive := makeZip(t, map[string]string{
		distribution + "/bin/" + binaryName:     "#!/bin/sh\nexit 0\n",
		distribution + "/lib/sonar-scanner.jar": "jar",
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	}))
	defer server.Close()
	config := scannerTestConfig(t, server.URL, zipDigest(archive))
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, cacheRoot string)
		path  func(cacheRoot string) string
	}{
		{
			name: "target is regular file",
			setup: func(t *testing.T, cacheRoot string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(cacheRoot), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(cacheRoot, []byte("keep"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			path: func(cacheRoot string) string { return cacheRoot },
		},
		{
			name: "archive digest tampered",
			setup: func(t *testing.T, cacheRoot string) {
				t.Helper()
				if err := os.MkdirAll(cacheRoot, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(cacheRoot, "archive.zip"), []byte("not pinned"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			path: func(cacheRoot string) string { return filepath.Join(cacheRoot, "archive.zip") },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := t.TempDir()
			cacheRoot := filepath.Join(repo, ".cache", "sonar-scanner", config.Scanner.Version+"-"+flavor)
			tc.setup(t, cacheRoot)
			target := tc.path(cacheRoot)
			before, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := (HTTPToolCache{HTTPClient: server.Client()}).Ensure(context.Background(), repo, config); err == nil {
				t.Fatal("unverifiable existing target must fail closed")
			}
			after, err := os.ReadFile(target)
			if err != nil || !bytes.Equal(after, before) {
				t.Fatalf("existing target changed: before=%q after=%q err=%v", before, after, err)
			}
		})
	}
}

func TestHTTPToolCacheReturnsIsolatedExecutionCopy(t *testing.T) {
	flavor, binaryName, err := localScannerPlatform()
	if err != nil {
		t.Skip(err)
	}
	distribution, config, _, hits, _ := setupScannerCacheFixture(t, "#!/bin/sh\nexit 0\n", "trusted-jar")
	repo := t.TempDir()
	cache := HTTPToolCache{HTTPClient: &http.Client{Timeout: 5 * time.Second}}
	info, err := cache.Ensure(context.Background(), repo, config)
	if err != nil {
		t.Fatal(err)
	}
	invocationRoot := filepath.Dir(filepath.Dir(filepath.Dir(info.Path)))
	cacheRoot := filepath.Join(repo, ".cache", "sonar-scanner", config.Scanner.Version+"-"+flavor)
	if strings.HasPrefix(info.Path, cacheRoot+string(filepath.Separator)) {
		t.Fatalf("scanner executable points into mutable cache: %s", info.Path)
	}
	cacheBinary := filepath.Join(cacheRoot, distribution, "bin", binaryName)
	cacheDependency := filepath.Join(cacheRoot, distribution, "lib", "sonar-scanner.jar")
	if err := os.WriteFile(cacheBinary, []byte("tampered-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cacheDependency, []byte("tampered-jar"), 0o644); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(info.Path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "#!/bin/sh\nexit 0\n" {
		t.Fatalf("execution copy changed when cache was modified: %q", data)
	}
	invocationDependency := filepath.Join(filepath.Dir(filepath.Dir(info.Path)), "lib", "sonar-scanner.jar")
	data, err = os.ReadFile(invocationDependency)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "trusted-jar" {
		t.Fatalf("execution dependency changed when cache was modified: %q", data)
	}
	type ensureResult struct {
		info ToolInfo
		err  error
	}
	repairedCh := make(chan ensureResult, 1)
	go func() {
		repaired, ensureErr := cache.Ensure(context.Background(), repo, config)
		repairedCh <- ensureResult{info: repaired, err: ensureErr}
	}()
	select {
	case result := <-repairedCh:
		t.Fatalf("concurrent cache repair completed while invocations were active: %+v err=%v", result.info, result.err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := info.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(invocationRoot); !os.IsNotExist(err) {
		t.Fatalf("invocation copy was not cleaned up: %v", err)
	}
	var repaired ensureResult
	select {
	case repaired = <-repairedCh:
	case <-time.After(5 * time.Second):
		t.Fatal("concurrent cache repair did not complete after tool release")
	}
	if repaired.err != nil {
		t.Fatalf("concurrent cache repair failed: %v", repaired.err)
	}
	if repaired.info.Cached || repaired.info.Path == info.Path {
		t.Fatalf("tampered cache should be repaired into a fresh invocation copy: %+v", repaired.info)
	}
	if hits.Load() != 2 {
		t.Fatalf("cache repair download hits = %d, want 2", hits.Load())
	}
	data, err = os.ReadFile(cacheDependency)
	if err != nil || string(data) != "trusted-jar" {
		t.Fatalf("cache dependency was not repaired: %q %v", data, err)
	}
	if err := repaired.info.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestHTTPToolCacheCleanupPreservesUnexpectedEntriesWithValidPinnedArchive(t *testing.T) {
	cases := []struct {
		name  string
		add   func(t *testing.T, cacheRoot, distribution string) string
		check func(t *testing.T, artifact string)
	}{
		{
			name: "unrelated root file",
			add: func(t *testing.T, cacheRoot, _ string) string {
				t.Helper()
				path := filepath.Join(cacheRoot, "unrelated.txt")
				if err := os.WriteFile(path, []byte("keep-root\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				return path
			},
			check: func(t *testing.T, artifact string) {
				t.Helper()
				if data, err := os.ReadFile(artifact); err != nil || string(data) != "keep-root\n" {
					t.Fatalf("unrelated root file changed: %q %v", data, err)
				}
			},
		},
		{
			name: "unrelated nested directory",
			add: func(t *testing.T, cacheRoot, distribution string) string {
				t.Helper()
				path := filepath.Join(cacheRoot, distribution, "notes", "keep.txt")
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("keep-nested\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				return path
			},
			check: func(t *testing.T, artifact string) {
				t.Helper()
				if data, err := os.ReadFile(artifact); err != nil || string(data) != "keep-nested\n" {
					t.Fatalf("unrelated nested file changed: %q %v", data, err)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			flavor, _, err := localScannerPlatform()
			if err != nil {
				t.Skip(err)
			}
			distribution, config, _, hits, _ := setupScannerCacheFixture(t, "#!/bin/sh\nexit 0\n", "jar")
			repo := t.TempDir()
			cache := HTTPToolCache{HTTPClient: &http.Client{Timeout: 5 * time.Second}}
			info, err := cache.Ensure(context.Background(), repo, config)
			if err != nil {
				t.Fatal(err)
			}
			if err := info.Close(); err != nil {
				t.Fatal(err)
			}
			cacheRoot := filepath.Join(repo, ".cache", "sonar-scanner", config.Scanner.Version+"-"+flavor)
			artifact := tc.add(t, cacheRoot, distribution)
			archivePath := filepath.Join(cacheRoot, "archive.zip")
			if _, err := os.Stat(archivePath); err != nil {
				t.Fatalf("pinned archive missing before cleanup: %v", err)
			}
			if _, err := cache.Ensure(context.Background(), repo, config); err == nil {
				t.Fatal("cleanup with unexpected cache contents must fail closed")
			}
			tc.check(t, artifact)
			if _, err := os.Stat(archivePath); err != nil {
				t.Fatalf("pinned archive was removed during refused cleanup: %v", err)
			}
			if hits.Load() != 1 {
				t.Fatalf("refused cleanup triggered download: hits=%d", hits.Load())
			}
		})
	}
}

func TestHTTPToolCacheCleanupPreservesExternalSymlinkAndSentinel(t *testing.T) {
	flavor, _, err := localScannerPlatform()
	if err != nil {
		t.Skip(err)
	}
	distribution, config, _, hits, _ := setupScannerCacheFixture(t, "#!/bin/sh\nexit 0\n", "jar")
	repo := t.TempDir()
	cache := HTTPToolCache{HTTPClient: &http.Client{Timeout: 5 * time.Second}}
	info, err := cache.Ensure(context.Background(), repo, config)
	if err != nil {
		t.Fatal(err)
	}
	if err := info.Close(); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	sentinel := filepath.Join(outside, "sentinel.txt")
	if err := os.WriteFile(sentinel, []byte("external\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cacheRoot := filepath.Join(repo, ".cache", "sonar-scanner", config.Scanner.Version+"-"+flavor)
	link := filepath.Join(cacheRoot, distribution, "external-link")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.Ensure(context.Background(), repo, config); err == nil {
		t.Fatal("cleanup with unexpected symlink must fail closed")
	}
	if target, err := os.Readlink(link); err != nil || target != outside {
		t.Fatalf("unexpected symlink changed: target=%q err=%v", target, err)
	}
	if data, err := os.ReadFile(sentinel); err != nil || string(data) != "external\n" {
		t.Fatalf("external sentinel changed: %q %v", data, err)
	}
	if hits.Load() != 1 {
		t.Fatalf("refused cleanup triggered download: hits=%d", hits.Load())
	}
}

func TestHTTPToolCacheRejectsForgedMarkerWithoutTrustedArchive(t *testing.T) {
	flavor, binaryName, err := localScannerPlatform()
	if err != nil {
		t.Skip(err)
	}
	config := testConfig(t)
	config.Local.ToolCacheDir = ".cache/sonar-scanner"
	repo := t.TempDir()
	distribution := "sonar-scanner-" + config.Scanner.Version + "-" + flavor
	cacheRoot := filepath.Join(repo, ".cache", "sonar-scanner", config.Scanner.Version+"-"+flavor)
	tamperedBinary := filepath.Join(cacheRoot, distribution, "bin", binaryName)
	if err := os.MkdirAll(filepath.Dir(tamperedBinary), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tamperedBinary, []byte("tampered"), 0o755); err != nil {
		t.Fatal(err)
	}
	forgedMarker := config.Scanner.Version + "\n" + flavor + "\n" + strings.Repeat("a", 64) + "\n"
	if err := os.WriteFile(filepath.Join(cacheRoot, ".verified"), []byte(forgedMarker), 0o644); err != nil {
		t.Fatal(err)
	}
	config.Scanner.SHA256 = map[string]string{flavor: strings.Repeat("a", 64)}
	if _, err := (HTTPToolCache{}).Ensure(context.Background(), repo, config); err == nil {
		t.Fatal("forged marker must not authorize an unverified cache")
	}
	if data, err := os.ReadFile(tamperedBinary); err != nil || string(data) != "tampered" {
		t.Fatalf("unowned forged cache was mutated: %q %v", data, err)
	}
}

func TestHTTPToolCacheRefusesUnownedAndTrackedCacheContents(t *testing.T) {
	t.Run("unowned directory", func(t *testing.T) {
		distribution, config, _, hits, _ := setupScannerCacheFixture(t, "#!/bin/sh\nexit 0\n", "jar")
		flavor, _, err := localScannerPlatform()
		if err != nil {
			t.Skip(err)
		}
		repo := t.TempDir()
		cacheRoot := filepath.Join(repo, ".cache", "sonar-scanner", config.Scanner.Version+"-"+flavor)
		if err := os.MkdirAll(filepath.Join(cacheRoot, distribution), 0o755); err != nil {
			t.Fatal(err)
		}
		sentinel := filepath.Join(cacheRoot, "user-data.txt")
		if err := os.WriteFile(sentinel, []byte("keep\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := (HTTPToolCache{}).Ensure(context.Background(), repo, config); err == nil {
			t.Fatal("unowned cache directory must not be replaced")
		}
		if data, err := os.ReadFile(sentinel); err != nil || string(data) != "keep\n" {
			t.Fatalf("unowned cache content changed: %q %v", data, err)
		}
		if hits.Load() != 0 {
			t.Fatalf("unowned cache triggered download: hits=%d", hits.Load())
		}
	})
	t.Run("tracked cache content", func(t *testing.T) {
		distribution, config, _, _, _ := setupScannerCacheFixture(t, "#!/bin/sh\nexit 0\n", "jar")
		flavor, _, err := localScannerPlatform()
		if err != nil {
			t.Skip(err)
		}
		repo := t.TempDir()
		runGitCommand(t, repo, "init", "-q", "-b", "main")
		cache := HTTPToolCache{}
		info, err := cache.Ensure(context.Background(), repo, config)
		if err != nil {
			t.Fatal(err)
		}
		if err := info.Close(); err != nil {
			t.Fatal(err)
		}
		cacheRoot := filepath.Join(repo, ".cache", "sonar-scanner", config.Scanner.Version+"-"+flavor)
		tracked := filepath.Join(cacheRoot, distribution, "tracked.txt")
		if err := os.WriteFile(tracked, []byte("tracked\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitCommand(t, repo, "add", "-f", filepath.ToSlash(filepath.Join(".cache", "sonar-scanner", config.Scanner.Version+"-"+flavor, distribution, "tracked.txt")))
		runGitCommand(t, repo, "commit", "-q", "-m", "track cache file")
		if err := os.WriteFile(filepath.Join(cacheRoot, distribution, "lib", "sonar-scanner.jar"), []byte("tampered"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := cache.Ensure(context.Background(), repo, config); err == nil {
			t.Fatal("cache cleanup must refuse tracked content")
		}
		if data, err := os.ReadFile(tracked); err != nil || string(data) != "tracked\n" {
			t.Fatalf("tracked cache content changed: %q %v", data, err)
		}
	})
}

func TestHTTPToolCacheSerializesConcurrentAccess(t *testing.T) {
	flavor, binaryName, err := localScannerPlatform()
	if err != nil {
		t.Skip(err)
	}
	configTemplate := testConfig(t)
	distribution := "sonar-scanner-" + configTemplate.Scanner.Version + "-" + flavor
	archive := makeZip(t, map[string]string{
		distribution + "/bin/" + binaryName:     "#!/bin/sh\nexit 0\n",
		distribution + "/lib/sonar-scanner.jar": "jar",
	})
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		time.Sleep(150 * time.Millisecond)
		_, _ = w.Write(archive)
	}))
	defer server.Close()
	config := scannerTestConfig(t, server.URL, zipDigest(archive))
	repo := t.TempDir()
	cache := HTTPToolCache{HTTPClient: server.Client()}
	start := make(chan struct{})
	errs := make(chan error, 4)
	paths := make(chan string, 4)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			info, ensureErr := cache.Ensure(context.Background(), repo, config)
			if ensureErr != nil {
				errs <- ensureErr
				return
			}
			if closeErr := info.Close(); closeErr != nil {
				errs <- closeErr
				return
			}
			paths <- info.Path
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	close(paths)
	for ensureErr := range errs {
		t.Fatalf("concurrent Ensure failed: %v", ensureErr)
	}
	count := 0
	for path := range paths {
		count++
		if path == "" {
			t.Fatal("concurrent Ensure returned empty path")
		}
	}
	if count != 4 {
		t.Fatalf("successful concurrent calls = %d, want 4", count)
	}
	if hits.Load() != 1 {
		t.Fatalf("concurrent download hits = %d, want 1", hits.Load())
	}
}
