package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIUsageAndValidationPaths(t *testing.T) {
	t.Parallel()
	if code := run(nil); code != 2 {
		t.Fatalf("no args exit = %d, want 2", code)
	}
	if code := run([]string{"unknown"}); code != 2 {
		t.Fatalf("unknown command exit = %d, want 2", code)
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"validate-partition", "--repo-root", root}); code != 0 {
		t.Fatalf("validate-partition exit = %d, want 0", code)
	}
	if code := run([]string{"validate-partition", "--repo-root", t.TempDir()}); code != 1 {
		t.Fatalf("invalid repo root exit = %d, want 1", code)
	}
	for _, args := range [][]string{
		{"validate-partition", "--bad-flag"},
		{"run", "--bad-flag"},
		{"run"},
		{"merge", "--bad-flag"},
		{"merge"},
		{"prepare-packaging", "--bad-flag"},
		{"prepare-packaging"},
		{"select", "--bad-flag"},
		{"select", "--mode", "invalid"},
	} {
		if code := run(args); code != 1 {
			t.Errorf("run(%v) exit = %d, want 1", args, code)
		}
	}
}

func TestCLIRunShardSuccessPath(t *testing.T) {
	t.Parallel()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	fakeGo := `#!/usr/bin/env python3
import glob, json, os, re, sys
args = sys.argv[1:]
if "-json" not in args:
    profile = next(a.split("=", 1)[1] for a in args if a.startswith("-coverprofile="))
    open(profile, "w").write("mode: atomic\n")
    sys.exit(0)
pkg = args[-1].lstrip("./")
pattern = args[args.index("-run") + 1]
profile = next(a.split("=", 1)[1] for a in args if a.startswith("-coverprofile="))
full = "github.com/peterjokumsen/ci-reporting/" + pkg
tests = []
for path in glob.glob(os.path.join(os.environ["FAKE_REPO"], pkg, "*_test.go")):
    for match in re.finditer(r"^func ((?:Test|Fuzz)\w+)\s*\(", open(path).read(), re.M):
        if re.match(pattern, match.group(1)):
            tests.append(match.group(1))
tests.sort()
print(json.dumps({"Action": "start", "Package": full}))
for test in tests:
    print(json.dumps({"Action": "run", "Package": full, "Test": test}))
    print(json.dumps({"Action": "pass", "Package": full, "Test": test}))
print(json.dumps({"Action": "pass", "Package": full}))
open(profile, "w").write("mode: atomic\nexample.com/x/x.go:1.1,2.2 1 1\n")
`
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(fakeGo), 0o755); err != nil {
		t.Fatal(err)
	}
	shardDir := filepath.Join(t.TempDir(), "shard")
	oldRepo := os.Getenv("FAKE_REPO")
	if err := os.Setenv("FAKE_REPO", root); err != nil {
		t.Fatal(err)
	}
	defer os.Setenv("FAKE_REPO", oldRepo)
	if code := run([]string{
		"run", "--lane", "go-release-lifecycle", "--shard", "1",
		"--repo-root", root, "--output-dir", shardDir,
		"--head-sha", strings.Repeat("a", 40), "--run-id", "42", "--run-attempt", "1",
		"--go", filepath.Join(bin, "go"),
	}); code != 0 {
		t.Fatalf("run shard exit = %d, want 0", code)
	}
	if _, err := os.Stat(filepath.Join(shardDir, "metadata.json")); err != nil {
		t.Fatal(err)
	}
}

func TestCLISelectSuccessPathWithFakeGH(t *testing.T) {
	t.Parallel()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	fixture := t.TempDir()
	sha := strings.Repeat("a", 40)
	writeJSON := func(name string, value any) {
		t.Helper()
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(fixture, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeJSON("run.json", map[string]any{"id": 42, "run_attempt": 1, "head_sha": sha, "status": "completed", "conclusion": "success"})
	writeJSON("attempt.json", map[string]any{"id": 42, "run_attempt": 1, "run_started_at": "2027-01-01T00:00:00Z"})
	platforms := []string{"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64", "windows-amd64"}
	var jobs []map[string]any
	var artifacts []map[string]any
	for index, platform := range platforms {
		name := "go-release-packaging-build (" + platform + ")"
		jobs = append(jobs, map[string]any{
			"id": 100 + index, "run_id": 42, "run_attempt": 1, "name": name,
			"status": "completed", "conclusion": "success", "head_sha": sha,
			"started_at": "2027-01-01T00:00:10Z", "completed_at": "2027-01-01T00:00:50Z",
		})
		artifacts = append(artifacts, map[string]any{
			"id": 500 + index, "name": fmt.Sprintf("go-packaging-%s-attempt-1", platform),
			"size_in_bytes": 100, "expired": false, "created_at": "2027-01-01T00:00:40Z",
			"digest":       "sha256:" + strings.Repeat("0", 62) + fmt.Sprintf("%02d", index),
			"workflow_run": map[string]any{"id": 42, "head_sha": sha},
		})
	}
	writeJSON("jobs.json", map[string]any{"total_count": len(jobs), "jobs": jobs})
	writeJSON("artifacts.json", map[string]any{"total_count": len(artifacts), "artifacts": artifacts})
	bin := t.TempDir()
	fakeGH := `#!/usr/bin/env bash
set -euo pipefail
url="${2:-}"
case "$url" in
  *"/attempts/1/jobs"*) cat "$FIXTURE_DIR/jobs.json" ;;
  *"/attempts/1"*) cat "$FIXTURE_DIR/attempt.json" ;;
  *"/actions/runs/42?per_page=100&page=1") cat "$FIXTURE_DIR/run.json" ;;
  *"/actions/runs/42") cat "$FIXTURE_DIR/run.json" ;;
  *"/artifacts"*) cat "$FIXTURE_DIR/artifacts.json" ;;
  *) echo "unexpected url $url" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(fakeGH), 0o755); err != nil {
		t.Fatal(err)
	}
	oldPath := os.Getenv("PATH")
	if err := os.Setenv("PATH", bin+string(os.PathListSeparator)+oldPath); err != nil {
		t.Fatal(err)
	}
	defer os.Setenv("PATH", oldPath)
	if err := os.Setenv("FIXTURE_DIR", fixture); err != nil {
		t.Fatal(err)
	}
	defer os.Unsetenv("FIXTURE_DIR")
	selection := filepath.Join(t.TempDir(), "selection.json")
	if code := run([]string{
		"select", "--mode", "packaging", "--repo", "o/r", "--repo-root", root,
		"--run-id", "42", "--run-attempt", "1", "--head-sha", sha, "--output", selection,
	}); code != 0 {
		t.Fatalf("select exit = %d, want 0", code)
	}
	if _, err := os.Stat(selection); err != nil {
		t.Fatal(err)
	}
}
