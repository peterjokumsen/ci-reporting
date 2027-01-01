package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/peterjokumsen/ci-reporting/internal/sonarlocal"
)

func hostReleasePlatform(t *testing.T) string {
	t.Helper()
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64":
		return runtime.GOOS + "-" + runtime.GOARCH
	default:
		t.Skipf("unsupported standalone host platform %s/%s", runtime.GOOS, runtime.GOARCH)
		return ""
	}
}

func TestStandaloneReleaseAssetsRunExternalConsumerPreflight(t *testing.T) {
	root := repoRoot(t)
	tag := "v0.0.0-rehearsal"
	releaseDir := filepath.Join(t.TempDir(), "release")
	output, err := exec.Command("bash", filepath.Join(root, "scripts", "package-sonar-local.sh"), tag, root, releaseDir).CombinedOutput()
	if err != nil {
		t.Fatalf("package-sonar-local failed: %v\n%s", err, output)
	}
	platforms := []string{"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64", "windows-amd64"}
	for _, platform := range platforms {
		name := "sonar-local-" + tag + "-" + platform + ".tar.gz"
		data, err := os.ReadFile(filepath.Join(releaseDir, name))
		if err != nil {
			t.Fatalf("missing packaged asset %s: %v", name, err)
		}
		digest := sha256.Sum256(data)
		checksum, err := os.ReadFile(filepath.Join(releaseDir, name+".sha256"))
		if err != nil {
			t.Fatalf("missing checksum %s: %v", name, err)
		}
		if !strings.Contains(string(checksum), hex.EncodeToString(digest[:])) || !strings.Contains(string(checksum), name) {
			t.Fatalf("invalid checksum for %s: %q", name, checksum)
		}
	}

	hostPlatform := hostReleasePlatform(t)
	installDir := filepath.Join(t.TempDir(), "install")
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(releaseDir, "sonar-local-"+tag+"-"+hostPlatform+".tar.gz")
	if output, err := exec.Command("tar", "-xzf", archive, "-C", installDir).CombinedOutput(); err != nil {
		t.Fatalf("extract standalone archive failed: %v\n%s", err, output)
	}
	binary := filepath.Join(installDir, "sonar-local")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	versionOutput, err := exec.Command(binary, "--version").CombinedOutput()
	if err != nil || strings.TrimSpace(string(versionOutput)) != "sonar-local "+tag {
		t.Fatalf("standalone --version = %q err=%v", versionOutput, err)
	}
	helpOutput, err := exec.Command(binary, "--help").CombinedOutput()
	if err != nil || !strings.Contains(string(helpOutput), "Usage: sonar-local") {
		t.Fatalf("standalone --help = %q err=%v", helpOutput, err)
	}

	// External consumer checkout with its own native coverage command, minimal
	// config and explicit CLI invocation; ci-reporting sources are not present.
	fixture := t.TempDir()
	writeMainTestFile := func(relative, content string, mode os.FileMode) {
		t.Helper()
		path := filepath.Join(fixture, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	writeMainTestFile(".gitignore", "coverage/\ndist/\n", 0o644)
	writeMainTestFile("scripts/coverage.sh", "#!/usr/bin/env bash\nset -euo pipefail\nmkdir -p coverage\nprintf '<coverage><packages><package name=\"pkg\"><classes><class name=\"app\" filename=\"app.py\"><lines><line number=\"1\" hits=\"1\"/></lines></class></classes></package></packages></coverage>\\n' > coverage/coverage.xml\n", 0o755)
	configJSON := `{
  "schemaVersion": 1,
  "hostUrl": "https://sonarcloud.io",
  "coverage": {"commands": [
    {"id":"python","argv":["./scripts/coverage.sh"],"workingDirectory":".","reports":[{"path":"coverage/coverage.xml","format":"cobertura","language":"python"}]}
  ]},
  "local":{"targetNamespacePrefix":"local-","defaultResultPath":"dist/sonar-local/result.json","toolCacheDir":".cache/sonar-scanner"}
}`
	writeMainTestFile("sonar-local.json", configJSON, 0o644)
	writeMainTestFile("sonar-project.properties", "sonar.projectKey=external_fixture\nsonar.organization=example\nsonar.python.coverage.reportPaths=coverage/coverage.xml\n", 0o644)
	writeMainTestFile("app.py", "answer = 42\n", 0o644)
	gitRun(t, fixture, "init", "-q", "-b", "main")
	gitRun(t, fixture, "add", ".")
	gitRun(t, fixture, "commit", "-q", "-m", "base")
	gitRun(t, fixture, "checkout", "-q", "-b", "feature")
	writeMainTestFile("feature.py", "feature = True\n", 0o644)
	gitRun(t, fixture, "add", "feature.py")
	gitRun(t, fixture, "commit", "-q", "-m", "candidate")
	sha := gitRun(t, fixture, "rev-parse", "HEAD")

	run := func(workDir string, args ...string) (string, string, int) {
		t.Helper()
		cmd := exec.Command(binary, args...)
		cmd.Dir = workDir
		cmd.Env = []string{
			"PATH=" + os.Getenv("PATH"),
			"HOME=" + fixture,
			"TMPDIR=" + t.TempDir(),
			"LC_ALL=C",
		}
		var stdout, stderr strings.Builder
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		code := 0
		if err != nil {
			if exitErr, ok := err.(*exec.ExitError); ok {
				code = exitErr.ExitCode()
			} else {
				t.Fatalf("run standalone binary failed: %v", err)
			}
		}
		return stdout.String(), stderr.String(), code
	}
	stdout, stderr, code := run(fixture, "--repo-root", fixture, "--result", "dist/sonar-local/result.json")
	if code != 0 {
		t.Fatalf("external preflight exit = %d stderr=%s stdout=%s", code, stderr, stdout)
	}
	result, err := sonarlocal.ParseResult([]byte(stdout))
	if err != nil {
		t.Fatalf("external result failed strict parse/validation: %v\n%s", err, stdout)
	}
	if result.Status != sonarlocal.StatusPassed || result.Mode != sonarlocal.ModePreflight || result.Candidate.CommitSHA != sha || result.Scope.Coverage != sonarlocal.CoverageFull {
		t.Fatalf("unexpected external result: %+v", result)
	}
	if len(result.Scope.Reports) != 1 || result.Scope.Reports[0].Language != sonarlocal.LanguagePython || result.Scope.Reports[0].Format != sonarlocal.FormatCobertura {
		t.Fatalf("unexpected external coverage reports: %+v", result.Scope.Reports)
	}
	fileData, err := os.ReadFile(filepath.Join(fixture, "dist", "sonar-local", "result.json"))
	if err != nil || string(fileData) != stdout {
		t.Fatalf("external result file mismatch: %v", err)
	}
	// Current-directory discovery with an explicit config override.
	if err := os.WriteFile(filepath.Join(fixture, "custom-sonar.json"), []byte(configJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, fixture, "add", "custom-sonar.json")
	gitRun(t, fixture, "commit", "-q", "-m", "custom config")
	stdout, stderr, code = run(fixture, "--config", "custom-sonar.json", "--result", "dist/sonar-local/custom.json")
	if code != 0 {
		t.Fatalf("explicit config preflight exit = %d stderr=%s stdout=%s", code, stderr, stdout)
	}
	if _, err := sonarlocal.ParseResult([]byte(stdout)); err != nil {
		t.Fatalf("explicit config result failed validation: %v", err)
	}
	// Explicit invalid config fails closed with machine-readable invalid result.
	stdout, _, code = run(fixture, "--config", "missing.json", "--result", "dist/sonar-local/invalid.json")
	if code != sonarlocal.ExitInvalid {
		t.Fatalf("missing config exit = %d, want %d", code, sonarlocal.ExitInvalid)
	}
	var invalid sonarlocal.Result
	if err := json.Unmarshal([]byte(stdout), &invalid); err != nil || invalid.Status != sonarlocal.StatusInvalid {
		t.Fatalf("invalid config result = %s err=%v", stdout, err)
	}
}
