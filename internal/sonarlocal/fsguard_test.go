package sonarlocal

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func symlinkTestConfig(repo, reportPath, command string) Config {
	write := func(name, data string, mode os.FileMode) {
		path := filepath.Join(repo, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			panic(err)
		}
		if err := os.WriteFile(path, []byte(data), mode); err != nil {
			panic(err)
		}
	}
	configJSON := `{
  "schemaVersion": 1,
  "hostUrl": "https://sonarcloud.io",
  "coverage": {"commands": [
    {"id":"go","argv":["` + command + `"],"workingDirectory":".","reports":[{"path":"` + reportPath + `","format":"go-coverprofile","language":"go"}]}
  ]},
  "local":{"targetNamespacePrefix":"local-","defaultResultPath":"dist/sonar-local/result.json","toolCacheDir":".cache/sonar-scanner"}
}`
	write(DefaultConfigPath, configJSON, 0o644)
	write(ProjectPropertiesPath, "sonar.projectKey=example_project\nsonar.organization=example-org\nsonar.go.coverage.reportPaths="+reportPath+"\n", 0o644)
	config, err := LoadConfig(repo)
	if err != nil {
		panic(err)
	}
	return config
}

func TestCoverageSymlinkAndTrackedExclusionRegression(t *testing.T) {
	validReport := "mode: atomic\nexample.com/pkg/file.go:1.1,2.2 1 1\n"
	t.Run("symlink parent directory cannot delete or read external sentinel", func(t *testing.T) {
		repo := t.TempDir()
		outside := t.TempDir()
		sentinel := filepath.Join(outside, "go", "coverage.out")
		if err := os.MkdirAll(filepath.Dir(sentinel), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(sentinel, []byte(validReport), 0o644); err != nil {
			t.Fatal(err)
		}
		writeExecutable(t, filepath.Join(repo, "scripts", "cov.sh"), "#!/usr/bin/env bash\nexit 0\n")
		config := symlinkTestConfig(repo, "coverage/go/coverage.out", "./scripts/cov.sh")
		if err := os.Symlink(outside, filepath.Join(repo, "coverage")); err != nil {
			t.Fatal(err)
		}
		evidence, err := (CommandCoveragePreparer{}).Prepare(context.Background(), repo, config)
		if err == nil {
			t.Fatal("symlink parent cleanup must fail closed")
		}
		if evidence.Reports[0].Status != CoverageStatusInvalid {
			t.Fatalf("symlink parent report status = %q", evidence.Reports[0].Status)
		}
		data, readErr := os.ReadFile(sentinel)
		if readErr != nil {
			t.Fatalf("external sentinel was removed: %v", readErr)
		}
		if string(data) != validReport {
			t.Fatal("external sentinel content changed")
		}
		if data, status := readValidatedReport(repo, "coverage/go/coverage.out", FormatGoCoverprofile); status == CoverageStatusAvailable || data != nil {
			t.Fatalf("symlink parent report must not be read, status=%q", status)
		}
	})

	t.Run("nested missing parent sentinel and final symlink rejected", func(t *testing.T) {
		repo := t.TempDir()
		outside := t.TempDir()
		nestedSentinel := filepath.Join(outside, "b", "coverage.out")
		if err := os.MkdirAll(filepath.Dir(nestedSentinel), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(nestedSentinel, []byte(validReport), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(repo, "a")); err != nil {
			t.Fatal(err)
		}
		if err := removeStaleReport(repo, "a/b/coverage.out"); err == nil {
			t.Fatal("nested symlink parent removal must fail")
		}
		if _, err := os.Stat(nestedSentinel); err != nil {
			t.Fatalf("nested external sentinel was modified: %v", err)
		}

		repo = t.TempDir()
		outside = t.TempDir()
		finalSentinel := filepath.Join(outside, "sentinel.out")
		if err := os.WriteFile(finalSentinel, []byte(validReport), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(repo, "coverage", "go"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(finalSentinel, filepath.Join(repo, "coverage", "go", "coverage.out")); err != nil {
			t.Fatal(err)
		}
		if err := removeStaleReport(repo, "coverage/go/coverage.out"); err == nil {
			t.Fatal("final symlink removal must fail")
		}
		if data, err := os.ReadFile(finalSentinel); err != nil || string(data) != validReport {
			t.Fatalf("external symlink target changed: %q %v", data, err)
		}
		if data, status := readValidatedReport(repo, "coverage/go/coverage.out", FormatGoCoverprofile); status == CoverageStatusAvailable || data != nil {
			t.Fatalf("final symlink must not be read: status=%q", status)
		}
	})

	t.Run("missing output directories succeed and valid in-repo paths refresh", func(t *testing.T) {
		repo := t.TempDir()
		writeExecutable(t, filepath.Join(repo, "scripts", "cov.sh"), "#!/usr/bin/env bash\nset -euo pipefail\nmkdir -p nested/missing\nprintf 'mode: atomic\\nexample.com/pkg/file.go:1.1,2.2 1 1\\n' > nested/missing/coverage.out\n")
		config := symlinkTestConfig(repo, "nested/missing/coverage.out", "./scripts/cov.sh")
		if err := removeStaleReport(repo, "nested/missing/coverage.out"); err != nil {
			t.Fatalf("missing report path removal should succeed: %v", err)
		}
		evidence, err := (CommandCoveragePreparer{}).Prepare(context.Background(), repo, config)
		if err != nil || evidence.Reports[0].Status != CoverageStatusAvailable {
			t.Fatalf("missing parent preparation = %+v err=%v", evidence, err)
		}
		stale := filepath.Join(repo, "nested", "missing", "coverage.out")
		if err := os.WriteFile(stale, []byte(validReport), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := removeStaleReport(repo, "nested/missing/coverage.out"); err != nil {
			t.Fatalf("valid in-repo stale report removal failed: %v", err)
		}
		if _, err := os.Lstat(stale); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("stale report should be removed, err=%v", err)
		}
	})

	t.Run("tracked report path is never deleted", func(t *testing.T) {
		repo := t.TempDir()
		runGitCommand(t, repo, "init", "-q", "-b", "main")
		tracked := filepath.Join(repo, "coverage", "go", "coverage.out")
		if err := os.MkdirAll(filepath.Dir(tracked), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(tracked, []byte("tracked source\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitCommand(t, repo, "add", ".")
		runGitCommand(t, repo, "commit", "-q", "-m", "track report")
		writeExecutable(t, filepath.Join(repo, "scripts", "cov.sh"), "#!/usr/bin/env bash\nexit 0\n")
		config := symlinkTestConfig(repo, "coverage/go/coverage.out", "./scripts/cov.sh")
		if err := removeStaleReport(repo, "coverage/go/coverage.out"); err == nil || !strings.Contains(err.Error(), "tracked") {
			t.Fatalf("tracked report removal error = %v", err)
		}
		data, err := os.ReadFile(tracked)
		if err != nil || string(data) != "tracked source\n" {
			t.Fatalf("tracked file changed: %q %v", data, err)
		}
		if _, err := (CommandCoveragePreparer{}).Prepare(context.Background(), repo, config); err == nil {
			t.Fatal("preparation must fail closed on tracked report path")
		}
	})
}

func TestCachePathsCannotEscapeThroughSymlinks(t *testing.T) {
	t.Run("scanner tool cache symlink", func(t *testing.T) {
		repo := t.TempDir()
		outside := t.TempDir()
		sentinel := filepath.Join(outside, "sentinel.txt")
		if err := os.WriteFile(sentinel, []byte("external\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(repo, ".cache")); err != nil {
			t.Fatal(err)
		}
		config := testConfig(t)
		config.Scanner.SHA256 = map[string]string{"linux-x64": strings.Repeat("a", 64)}
		config.Local.ToolCacheDir = ".cache/sonar-scanner"
		if _, err := (HTTPToolCache{}).Ensure(context.Background(), repo, config); err == nil {
			t.Fatal("scanner cache must reject symlinked cache directory")
		}
		if data, err := os.ReadFile(sentinel); err != nil || string(data) != "external\n" {
			t.Fatalf("external sentinel changed: %q %v", data, err)
		}
		entries, err := os.ReadDir(outside)
		if err != nil || len(entries) != 1 {
			t.Fatalf("external cache directory mutated: %v %v", entries, err)
		}
	})

	t.Run("target lock cache symlink", func(t *testing.T) {
		repo := t.TempDir()
		outside := t.TempDir()
		sentinel := filepath.Join(outside, "sentinel.txt")
		if err := os.WriteFile(sentinel, []byte("external\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(repo, ".cache")); err != nil {
			t.Fatal(err)
		}
		if _, err := (FileTargetLock{}).Lock(context.Background(), repo, testTarget); err == nil {
			t.Fatal("target lock must reject symlinked cache directory")
		}
		entries, err := os.ReadDir(outside)
		if err != nil || len(entries) != 1 {
			t.Fatalf("external lock directory mutated: %v %v", entries, err)
		}
		if data, err := os.ReadFile(sentinel); err != nil || string(data) != "external\n" {
			t.Fatalf("external lock sentinel changed: %q %v", data, err)
		}
	})
}

func TestConfigAndResultPathContainmentRejectsSymlinks(t *testing.T) {
	t.Run("config and properties symlink escapes", func(t *testing.T) {
		repo := t.TempDir()
		outside := t.TempDir()
		writeOutside := func(name, content string) string {
			path := filepath.Join(outside, name)
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			return path
		}
		externalConfig := writeOutside("sonar-local.json", `{"schemaVersion":1}`)
		externalProperties := writeOutside("sonar-project.properties", "sonar.projectKey=x\nsonar.organization=y\n")
		if err := os.Symlink(externalConfig, filepath.Join(repo, DefaultConfigPath)); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(externalProperties, filepath.Join(repo, ProjectPropertiesPath)); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadConfig(repo); err == nil {
			t.Fatal("symlinked config must be rejected")
		}
		if data, err := ReadRepositoryFile(repo, DefaultConfigPath); err == nil || data != nil && len(data) > 0 {
			t.Fatalf("symlinked repository file must not be read: %q err=%v", data, err)
		}
		if err := os.Remove(filepath.Join(repo, DefaultConfigPath)); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(repo, ProjectPropertiesPath)); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(repo, "configs"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(repo, "linked")); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadConfigAt(repo, "linked/sonar-local.json"); err == nil {
			t.Fatal("symlinked config directory must be rejected")
		}
		if err := os.Symlink(outside, filepath.Join(repo, "configs", "linked")); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadConfigAt(repo, "configs/linked/sonar-local.json"); err == nil {
			t.Fatal("nested config symlink directory must be rejected")
		}
	})

	t.Run("atomic output cannot escape through symlink or overwrite tracked file", func(t *testing.T) {
		repo := t.TempDir()
		outside := t.TempDir()
		sentinel := filepath.Join(outside, "result.json")
		if err := os.WriteFile(sentinel, []byte("external\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(repo, "dist")); err != nil {
			t.Fatal(err)
		}
		if err := WriteRepositoryFileAtomic(repo, "dist/result.json", []byte("new"), 0o644); err == nil {
			t.Fatal("symlinked output directory must be rejected")
		}
		if data, err := os.ReadFile(sentinel); err != nil || string(data) != "external\n" {
			t.Fatalf("external sentinel changed: %q %v", data, err)
		}
		if err := os.Remove(filepath.Join(repo, "dist")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(sentinel, filepath.Join(repo, "result.json")); err != nil {
			t.Fatal(err)
		}
		if err := WriteRepositoryFileAtomic(repo, "result.json", []byte("new"), 0o644); err == nil {
			t.Fatal("symlinked output file must be rejected")
		}
		if data, err := os.ReadFile(sentinel); err != nil || string(data) != "external\n" {
			t.Fatalf("external symlink target changed: %q %v", data, err)
		}
		if err := os.Remove(filepath.Join(repo, "result.json")); err != nil {
			t.Fatal(err)
		}
		if err := WriteRepositoryFileAtomic(repo, "nested/output/result.json", []byte("ok"), 0o644); err != nil {
			t.Fatalf("valid nested output failed: %v", err)
		}
		data, err := ReadRepositoryFile(repo, "nested/output/result.json")
		if err != nil || string(data) != "ok" {
			t.Fatalf("written output = %q err=%v", data, err)
		}
		if err := WriteRepositoryFileAtomic(repo, "../outside.json", []byte("x"), 0o644); err == nil {
			t.Fatal("traversal output path must be rejected")
		}
		if err := WriteRepositoryFileAtomic(repo, ".git/config", []byte("x"), 0o644); err == nil {
			t.Fatal(".git output path must be rejected")
		}
		if err := WriteRepositoryFileAtomic(repo, "nested", []byte("x"), 0o644); err == nil {
			t.Fatal("existing directory output path must be rejected")
		}
		runGitCommand(t, repo, "init", "-q", "-b", "main")
		tracked := filepath.Join(repo, "tracked.json")
		if err := os.WriteFile(tracked, []byte("keep\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitCommand(t, repo, "add", "tracked.json")
		runGitCommand(t, repo, "commit", "-q", "-m", "track")
		if err := WriteRepositoryFileAtomic(repo, "tracked.json", []byte("replace"), 0o644); err == nil || !strings.Contains(err.Error(), "tracked") {
			t.Fatalf("tracked output overwrite error = %v", err)
		}
		if data, err := os.ReadFile(tracked); err != nil || string(data) != "keep\n" {
			t.Fatalf("tracked output changed: %q %v", data, err)
		}
		if _, err := ReadRepositoryFile(repo, "nested"); err == nil {
			t.Fatal("directory read should fail")
		}
		if _, err := cleanRepoRelativePath("path", "bad\x00name"); err == nil {
			t.Fatal("NUL path must fail")
		}
		if _, err := openRepoFS(filepath.Join(repo, "missing")); err == nil {
			t.Fatal("missing repo root must fail")
		}
		if _, err := openRepoFS(tracked); err == nil {
			t.Fatal("file repo root must fail")
		}
		if _, err := openRepoFS(""); err == nil {
			t.Fatal("empty repo root must fail")
		}
	})
}

func TestFilesystemGuardFailureBranches(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "file"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	fsRoot, err := openRepoFS(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fsRoot.Close() }()
	if _, err := fsRoot.removeRegularFile("test", "dir"); err == nil {
		t.Fatal("removeRegularFile on directory should fail")
	}
	if err := fsRoot.mkdirAll("test", "file"); err == nil {
		t.Fatal("mkdirAll over file should fail")
	}
	if err := fsRoot.removeAll("test", "."); err == nil {
		t.Fatal("removeAll on repository root should fail")
	}
	if err := fsRoot.writeAtomic("test", ".", []byte("x"), 0o644); err == nil {
		t.Fatal("writeAtomic to repository root should fail")
	}
	t.Run("git failures fail closed", func(t *testing.T) {
		invalid := t.TempDir()
		if err := os.MkdirAll(filepath.Join(invalid, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(invalid, "tracked"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		invalidFS, err := openRepoFS(invalid)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = invalidFS.Close() }()
		if _, err := invalidFS.removeRegularFile("test", "tracked"); err == nil {
			t.Fatal("tracked status lookup failure should fail closed")
		}
		if err := WriteRepositoryFileAtomic(invalid, "tracked", []byte("y"), 0o644); err == nil {
			t.Fatal("tracked status lookup failure should fail output write")
		}
	})
	t.Run("missing git executable fails closed", func(t *testing.T) {
		t.Setenv("PATH", "")
		gitRepo := t.TempDir()
		if err := os.MkdirAll(filepath.Join(gitRepo, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := gitTrackedFile(gitRepo, "file"); err == nil {
			t.Fatal("missing git executable should fail tracked lookup")
		}
	})
	if runtime.GOOS != "windows" {
		t.Run("read-only output directory fails closed", func(t *testing.T) {
			readOnly := t.TempDir()
			dir := filepath.Join(readOnly, "out")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, 0o500); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = os.Chmod(dir, 0o755) }()
			if err := WriteRepositoryFileAtomic(readOnly, "out/result.json", []byte("x"), 0o644); err == nil {
				t.Fatal("write into read-only directory should fail")
			}
		})
	}
}
