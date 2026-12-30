package sonarlocal

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeExecutable(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func fakeGo() string {
	return `#!/usr/bin/env bash
set -euo pipefail
if [[ "${MOCK_GO_FAIL:-}" == "1" ]]; then echo "test failed" >&2; exit 1; fi
profile=""
for arg in "$@"; do
  case "$arg" in
    -coverprofile=*) profile="${arg#-coverprofile=}" ;;
  esac
done
if [[ -z "$profile" ]]; then echo "missing coverprofile" >&2; exit 2; fi
if [[ "${MOCK_GO_JSON:-}" == "1" ]]; then echo '{"Action":"pass"}'; fi
if [[ "${MOCK_GO_EMPTY:-}" == "1" ]]; then : > "$profile"; exit 0; fi
if [[ "${MOCK_GO_INVALID:-}" == "1" ]]; then printf 'invalid\n' > "$profile"; exit 0; fi
printf 'mode: atomic\nexample.com/pkg/file.go:1.1,2.2 1 1\n' > "$profile"
`
}

func TestPrepareGoCoverageScriptValidatesFreshReportsAndPreservesOutputs(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, "scripts", "prepare-go-coverage.sh")
	bin := t.TempDir()
	writeExecutable(t, filepath.Join(bin, "go"), fakeGo())
	dir := t.TempDir()
	out := filepath.Join(dir, "coverage", "coverage.out")
	jsonOut := filepath.Join(dir, "go-test.json")
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jsonOut, []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", script, out, jsonOut)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "MOCK_GO_JSON=1")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("script failed: %v\n%s", err, output)
	}
	profile, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(profile), "mode: atomic") || strings.Contains(string(profile), "stale") {
		t.Fatalf("coverage profile not refreshed: %q", profile)
	}
	jsonData, err := os.ReadFile(jsonOut)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(jsonData), `"Action":"pass"`) {
		t.Fatalf("test JSON not written: %q", jsonData)
	}

	alone := filepath.Join(dir, "alone.out")
	cmd = exec.Command("bash", script, alone)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("script without JSON failed: %v\n%s", err, output)
	}
	if data, err := os.ReadFile(alone); err != nil || !strings.Contains(string(data), "mode: atomic") {
		t.Fatalf("profile without JSON invalid: %v %q", err, data)
	}

	for _, tc := range []struct {
		name string
		env  string
	}{
		{name: "empty", env: "MOCK_GO_EMPTY=1"},
		{name: "invalid", env: "MOCK_GO_INVALID=1"},
		{name: "command failure", env: "MOCK_GO_FAIL=1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failedOut := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "-")+".out")
			if err := os.WriteFile(failedOut, []byte("stale"), 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", script, failedOut)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), tc.env)
			if output, err := cmd.CombinedOutput(); err == nil {
				t.Fatalf("expected failure, got output: %s", output)
			}
			if data, err := os.ReadFile(failedOut); err == nil && strings.Contains(string(data), "stale") {
				t.Fatal("stale coverage report was preserved")
			}
		})
	}
	cmd = exec.Command("bash", script)
	if err := cmd.Run(); err == nil {
		t.Fatal("missing output argument should fail")
	}
}

func TestPrepareWebCoverageScriptValidatesFreshLCOV(t *testing.T) {
	root := repoRoot(t)
	original, err := os.ReadFile(filepath.Join(root, "scripts", "prepare-web-coverage.sh"))
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	script := filepath.Join(repo, "scripts", "prepare-web-coverage.sh")
	writeExecutable(t, script, string(original))
	if err := os.MkdirAll(filepath.Join(repo, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	writeExecutable(t, filepath.Join(bin, "pnpm"), `#!/usr/bin/env bash
set -euo pipefail
if [[ "${1:-}" != "test:coverage" || "${2:-}" != "--watch=false" ]]; then
  echo "unexpected pnpm args: $*" >&2
  exit 2
fi
mkdir -p coverage/ci-dashboard
if [[ "${MOCK_WEB_MISSING:-}" == "1" ]]; then exit 0; fi
if [[ "${MOCK_WEB_EMPTY:-}" == "1" ]]; then : > coverage/ci-dashboard/lcov.info; exit 0; fi
if [[ "${MOCK_WEB_INVALID:-}" == "1" ]]; then printf 'invalid\n' > coverage/ci-dashboard/lcov.info; exit 0; fi
printf 'SF:src/app.ts\nDA:1,1\nend_of_record\n' > coverage/ci-dashboard/lcov.info
`)

	run := func(tcEnv, out string) (string, error) {
		cmd := exec.Command("bash", script, out)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
		if tcEnv != "" {
			cmd.Env = append(cmd.Env, tcEnv)
		}
		output, err := cmd.CombinedOutput()
		return string(output), err
	}

	out := filepath.Join(repo, "coverage", "web", "coverage-web.info")
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	output, err := run("", out)
	if err != nil {
		t.Fatalf("web coverage script failed: %v\n%s", err, output)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "SF:src/app.ts") || strings.Contains(string(data), "stale") {
		t.Fatalf("LCOV output not refreshed: %q", data)
	}
	if _, err := os.Stat(filepath.Join(repo, "web", "coverage", "ci-dashboard", "lcov.info")); err != nil {
		t.Fatalf("native web coverage output path was not preserved: %v", err)
	}

	for _, tc := range []struct {
		name string
		env  string
	}{
		{name: "missing", env: "MOCK_WEB_MISSING=1"},
		{name: "empty", env: "MOCK_WEB_EMPTY=1"},
		{name: "invalid", env: "MOCK_WEB_INVALID=1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failedOut := filepath.Join(repo, "failed-"+tc.name+".info")
			if err := os.WriteFile(failedOut, []byte("stale"), 0o644); err != nil {
				t.Fatal(err)
			}
			output, err := run(tc.env, failedOut)
			if err == nil {
				t.Fatalf("expected failure, got output: %s", output)
			}
			if data, err := os.ReadFile(failedOut); err == nil && strings.Contains(string(data), "stale") {
				t.Fatal("stale LCOV output was preserved")
			}
		})
	}
	cmd := exec.Command("bash", script)
	if err := cmd.Run(); err == nil {
		t.Fatal("missing output argument should fail")
	}
}
