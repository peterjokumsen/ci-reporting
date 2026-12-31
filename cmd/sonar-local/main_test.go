package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peterjokumsen/ci-reporting/internal/sonarlocal"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func preflightRepo(t *testing.T) (string, string) {
	t.Helper()
	sourceRoot := repoRoot(t)
	repo := t.TempDir()
	for _, relative := range []string{
		".gitignore", "sonar-local.json", "sonar-project.properties",
		"scripts/prepare-go-coverage.sh", "scripts/prepare-web-coverage.sh",
	} {
		data, err := os.ReadFile(filepath.Join(sourceRoot, filepath.FromSlash(relative)))
		if err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o644)
		if strings.HasPrefix(relative, "scripts/") {
			mode = 0o755
		}
		writeFile(t, filepath.Join(repo, filepath.FromSlash(relative)), string(data), mode)
	}
	writeFile(t, filepath.Join(repo, "web", "keep.txt"), "placeholder\n", 0o644)
	gitRun(t, repo, "init", "-q", "-b", "main")
	gitRun(t, repo, "add", ".")
	gitRun(t, repo, "commit", "-q", "-m", "base")
	gitRun(t, repo, "checkout", "-q", "-b", "feature")
	writeFile(t, filepath.Join(repo, "feature.txt"), "candidate\n", 0o644)
	gitRun(t, repo, "add", "feature.txt")
	gitRun(t, repo, "commit", "-q", "-m", "candidate")
	sha := gitRun(t, repo, "rev-parse", "HEAD")

	bin := t.TempDir()
	writeFile(t, filepath.Join(bin, "go"), `#!/usr/bin/env bash
set -euo pipefail
profile=""
json=0
for arg in "$@"; do
  case "$arg" in
    -coverprofile=*) profile="${arg#-coverprofile=}" ;;
    -json) json=1 ;;
  esac
done
if [[ "$json" == "1" ]]; then echo '{"Action":"pass"}'; fi
printf 'mode: atomic\nexample.com/pkg/file.go:1.1,2.2 1 1\n' > "$profile"
`, 0o755)
	writeFile(t, filepath.Join(bin, "pnpm"), `#!/usr/bin/env bash
set -euo pipefail
mkdir -p coverage/ci-dashboard
printf 'SF:src/app.ts\nDA:1,1\nend_of_record\n' > coverage/ci-dashboard/lcov.info
`, 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return repo, sha
}

func TestRunCLIPreflightWritesVersionedResult(t *testing.T) {
	repo, sha := preflightRepo(t)
	var stdout, stderr bytes.Buffer
	code := runCLI([]string{"--repo-root", repo, "--result", "dist/sonar-local/result.json"}, &stdout, &stderr, func(string) string { return "" })
	if code != 0 {
		t.Fatalf("preflight exit = %d stderr=%s stdout=%s", code, stderr.String(), stdout.String())
	}
	var result sonarlocal.Result
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if err := result.Validate(); err != nil {
		t.Fatal(err)
	}
	if result.Status != sonarlocal.StatusPassed || result.ExitCode != 0 || result.Mode != sonarlocal.ModePreflight {
		t.Fatalf("unexpected preflight result: %+v", result)
	}
	if result.Candidate.CommitSHA != sha || result.Project.TargetBranch == "" || result.Scope.Coverage != sonarlocal.CoverageFull {
		t.Fatalf("unexpected preflight evidence: %+v", result)
	}
	fileData, err := os.ReadFile(filepath.Join(repo, "dist", "sonar-local", "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(fileData, stdout.Bytes()) {
		t.Fatal("result file and stdout differ")
	}
	if status := gitRun(t, repo, "status", "--porcelain=v1", "--untracked-files=all"); status != "" {
		t.Fatalf("preflight changed tracked/untracked source tree: %s", status)
	}
}

func TestRunCLISubmitWithoutTokenBlocksWithoutNetwork(t *testing.T) {
	repo, sha := preflightRepo(t)
	target := "local-" + sha[:12] + "-0123456789abcdef"
	var stdout, stderr bytes.Buffer
	code := runCLI([]string{"--repo-root", repo, "--submit", "--target", target, "--result", "submit.json"}, &stdout, &stderr, func(string) string { return "" })
	if code != sonarlocal.ExitBlocked {
		t.Fatalf("submit without token exit = %d stderr=%s", code, stderr.String())
	}
	var result sonarlocal.Result
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if err := result.Validate(); err != nil {
		t.Fatal(err)
	}
	if result.Status != sonarlocal.StatusBlocked || result.Mode != sonarlocal.ModeSubmit || result.Submission.UploadAttempted {
		t.Fatalf("unexpected blocked result: %+v", result)
	}
	found := false
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.Code == "auth-missing" {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing auth-missing diagnostic: %+v", result.Diagnostics)
	}
}

func TestRunCLIUsageAndConfigFailuresAreMachineReadable(t *testing.T) {
	t.Run("help", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if code := runCLI([]string{"--help"}, &stdout, &stderr, os.Getenv); code != 0 {
			t.Fatalf("help exit = %d", code)
		}
		if !strings.Contains(stderr.String(), "Usage: sonar-local") || !strings.Contains(stderr.String(), "read-only local preflight") {
			t.Fatalf("unexpected help output: %s", stderr.String())
		}
	})
	t.Run("unknown flag", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if code := runCLI([]string{"--unknown"}, &stdout, &stderr, os.Getenv); code != sonarlocal.ExitInvalid {
			t.Fatalf("unknown flag exit = %d", code)
		}
	})
	t.Run("positional argument", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if code := runCLI([]string{"unexpected"}, &stdout, &stderr, os.Getenv); code != sonarlocal.ExitInvalid {
			t.Fatalf("positional exit = %d", code)
		}
	})
	t.Run("invalid config", func(t *testing.T) {
		repo := t.TempDir()
		var stdout, stderr bytes.Buffer
		code := runCLI([]string{"--repo-root", repo, "--result", "result.json"}, &stdout, &stderr, func(string) string { return "" })
		if code != sonarlocal.ExitInvalid {
			t.Fatalf("invalid config exit = %d stderr=%s", code, stderr.String())
		}
		var result sonarlocal.Result
		if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if err := result.Validate(); err != nil {
			t.Fatal(err)
		}
		if result.Status != sonarlocal.StatusInvalid || result.Diagnostics[0].Code != "config-invalid" {
			t.Fatalf("unexpected invalid config result: %+v", result)
		}
		if _, err := os.Stat(filepath.Join(repo, "result.json")); err != nil {
			t.Fatalf("result file missing: %v", err)
		}
	})
	t.Run("result write failure", func(t *testing.T) {
		repo := t.TempDir()
		writeFile(t, filepath.Join(repo, "blocker"), "file\n", 0o644)
		var stdout, stderr bytes.Buffer
		code := runCLI([]string{"--repo-root", repo, "--result", "blocker/result.json"}, &stdout, &stderr, func(string) string { return "" })
		if code != sonarlocal.ExitUnavailable {
			t.Fatalf("write failure exit = %d stderr=%s", code, stderr.String())
		}
		if !strings.Contains(stderr.String(), "write result file") {
			t.Fatalf("missing write diagnostic: %s", stderr.String())
		}
	})
}

func TestRunCLIResultWriteRejectsSymlinkAndTraversalEscapes(t *testing.T) {
	repo, _ := preflightRepo(t)
	outside := t.TempDir()
	sentinel := filepath.Join(outside, "result.json")
	if err := os.WriteFile(sentinel, []byte("external\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(repo, "dist")); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := runCLI([]string{"--repo-root", repo, "--result", "dist/result.json"}, &stdout, &stderr, func(string) string { return "" })
	if code != sonarlocal.ExitUnavailable || !strings.Contains(stderr.String(), "write result file") {
		t.Fatalf("symlink result escape exit=%d stderr=%s", code, stderr.String())
	}
	if data, err := os.ReadFile(sentinel); err != nil || string(data) != "external\n" {
		t.Fatalf("external sentinel changed: %q err=%v", data, err)
	}
	stdout.Reset()
	stderr.Reset()
	code = runCLI([]string{"--repo-root", repo, "--result", "../escape.json"}, &stdout, &stderr, func(string) string { return "" })
	if code != sonarlocal.ExitUnavailable || !strings.Contains(stderr.String(), "write result file") {
		t.Fatalf("traversal result escape exit=%d stderr=%s", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(repo), "escape.json")); !os.IsNotExist(err) {
		t.Fatalf("traversal result file must not be created: %v", err)
	}
}

func TestRunCLIResultWriteRenameFailure(t *testing.T) {
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, "result-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := runCLI([]string{"--repo-root", repo, "--result", "result-dir"}, &stdout, &stderr, func(string) string { return "" })
	if code != sonarlocal.ExitUnavailable {
		t.Fatalf("directory result target exit = %d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "write result file") {
		t.Fatalf("missing write failure diagnostic: %s", stderr.String())
	}
}

func TestRunCLIVersionAndExplicitConfigSelection(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := runCLI([]string{"--version"}, &stdout, &stderr, func(string) string { return "" }); code != sonarlocal.ExitSuccess {
		t.Fatalf("version exit = %d stderr=%s", code, stderr.String())
	}
	if !strings.HasPrefix(strings.TrimSpace(stdout.String()), "sonar-local v") {
		t.Fatalf("unexpected version output: %q", stdout.String())
	}
	repo, _ := preflightRepo(t)
	writeFile(t, filepath.Join(repo, "custom-sonar.json"), readMainTestFile(t, filepath.Join(repo, "sonar-local.json")), 0o644)
	gitRun(t, repo, "add", "sonar-local.json", "custom-sonar.json")
	gitRun(t, repo, "commit", "-q", "-m", "add explicit config")
	stdout.Reset()
	stderr.Reset()
	code := runCLI([]string{"--repo-root", repo, "--config", "custom-sonar.json", "--result", "explicit.json"}, &stdout, &stderr, func(string) string { return "" })
	if code != sonarlocal.ExitSuccess {
		t.Fatalf("explicit config preflight exit = %d stderr=%s stdout=%s", code, stderr.String(), stdout.String())
	}
	var result sonarlocal.Result
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if err := result.Validate(); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := runCLI([]string{"--repo-root", repo, "--config", "../outside.json", "--result", "bad.json"}, &stdout, &stderr, func(string) string { return "" }); code != sonarlocal.ExitInvalid {
		t.Fatalf("unsafe config path exit = %d stderr=%s", code, stderr.String())
	}
}

func readMainTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
