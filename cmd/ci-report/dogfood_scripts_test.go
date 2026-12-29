package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeExecutable(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func writeJSONFixture(t *testing.T, path string, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func runScript(t *testing.T, root, script string, env []string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("bash", append([]string{filepath.Join(root, "scripts", script)}, args...)...)
	cmd.Env = append(os.Environ(), env...)
	output, err := cmd.CombinedOutput()
	return string(output), err
}

func TestResolveDogfoodSourceWorkflowRunAndDispatch(t *testing.T) {
	root := repoRoot(t)
	mockDir := t.TempDir()
	writeExecutable(t, filepath.Join(mockDir, "gh"), `#!/usr/bin/env bash
set -euo pipefail
if [[ "$1" == "api" ]]; then
  if [[ "$*" == *"/actions/workflows/ci.yml/runs?"* ]]; then
    if [[ "${MOCK_EMPTY_RUNS:-}" == "1" ]]; then
      echo '{"workflow_runs":[]}'
    else
      jq -n --argjson run "$(cat "$MOCK_DIR/run.json")" '{workflow_runs: [$run]}'
    fi
    exit 0
  fi
  cat "$MOCK_DIR/run.json"
  exit 0
fi
exit 1
`)
	writeJSONFixture(t, filepath.Join(mockDir, "run.json"), map[string]any{
		"id": 700, "run_attempt": 2, "head_sha": strings.Repeat("a", 40), "head_branch": "main",
		"event": "push", "conclusion": "success", "html_url": "https://github.com/o/r/actions/runs/700",
		"pull_requests": []any{},
	})
	pathEnv := "PATH=" + mockDir + ":" + os.Getenv("PATH")
	mockEnv := "MOCK_DIR=" + mockDir
	runJSON := `{"id":800,"run_attempt":1,"head_sha":"` + strings.Repeat("b", 40) + `","head_branch":"feat/x","event":"pull_request","conclusion":"failure","html_url":"https://github.com/o/r/actions/runs/800","pull_requests":[{"number":61,"base":{"ref":"main","sha":"` + strings.Repeat("c", 40) + `"}}]}`
	output, err := runScript(t, root, "resolve-dogfood-source.sh", []string{pathEnv, "WORKFLOW_RUN_JSON=" + runJSON}, "workflow_run", "", "", "o/r")
	if err != nil {
		t.Fatalf("workflow_run resolve failed: %v\n%s", err, output)
	}
	for _, want := range []string{"run_id=800", "run_attempt=1", "head_sha=" + strings.Repeat("b", 40), "head_ref=feat/x", "event=pull_request", "pr_number=61", "trusted=false", "conclusion=failure", "base_ref=main", "base_sha=" + strings.Repeat("c", 40)} {
		if !strings.Contains(output, want) {
			t.Errorf("workflow_run output missing %q:\n%s", want, output)
		}
	}
	output, err = runScript(t, root, "resolve-dogfood-source.sh", []string{pathEnv, mockEnv, "GH_TOKEN=token"}, "workflow_dispatch", "700", "2", "o/r")
	if err != nil {
		t.Fatalf("workflow_dispatch resolve failed: %v\n%s", err, output)
	}
	for _, want := range []string{"run_id=700", "run_attempt=2", "trusted=true", "base_ref=main", "base_sha=" + strings.Repeat("a", 40)} {
		if !strings.Contains(output, want) {
			t.Errorf("workflow_dispatch output missing %q:\n%s", want, output)
		}
	}
	output, err = runScript(t, root, "resolve-dogfood-source.sh", []string{pathEnv, mockEnv, "GH_TOKEN=token"}, "schedule", "", "", "o/r")
	if err != nil {
		t.Fatalf("schedule resolve failed: %v\n%s", err, output)
	}
	for _, want := range []string{"run_id=700", "trusted=true", "event=push", "conclusion=success"} {
		if !strings.Contains(output, want) {
			t.Errorf("schedule output missing %q:\n%s", want, output)
		}
	}
	if _, err := runScript(t, root, "resolve-dogfood-source.sh", []string{pathEnv, mockEnv, "GH_TOKEN=token", "MOCK_EMPTY_RUNS=1"}, "schedule", "", "", "o/r"); err == nil {
		t.Fatal("schedule without successful main run should fail")
	}
	for _, args := range [][]string{
		{"workflow_run", "", "", "o/r"},
		{"workflow_dispatch", "not-a-number", "", "o/r"},
		{"workflow_dispatch", "700", "bad", "o/r"},
		{"push", "", "", "o/r"},
		{"workflow_run", "", "", "bad repo"},
	} {
		env := []string{pathEnv, mockEnv, "GH_TOKEN=token"}
		if _, err := runScript(t, root, "resolve-dogfood-source.sh", env, args...); err == nil {
			t.Errorf("expected failure for args %v", args)
		}
	}
}

func TestCheckReleaseAvailabilityCases(t *testing.T) {
	root := repoRoot(t)
	cases := []struct {
		name        string
		releases    []map[string]any
		wantError   bool
		wantAvail   string
		wantReason  string
		wantRelease string
	}{
		{
			name: "published complete",
			releases: []map[string]any{{
				"id": 55, "tag_name": "v0.1.0", "draft": false, "prerelease": false,
				"html_url": "https://github.com/o/r/releases/tag/v0.1.0",
				"assets": []any{
					map[string]any{"name": "ci-report-viewer-v0.1.0.tar.gz"},
					map[string]any{"name": "ci-report-viewer-v0.1.0.tar.gz.sha256"},
					map[string]any{"name": "ci-report-cli-v0.1.0-linux-amd64.tar.gz"},
					map[string]any{"name": "ci-report-cli-v0.1.0-linux-amd64.tar.gz.sha256"},
				},
			}},
			wantAvail: "true", wantReason: "verified-assets-present", wantRelease: "55",
		},
		{
			name: "draft blocker",
			releases: []map[string]any{{
				"id": 500898224, "tag_name": "v0.1.0", "draft": true, "prerelease": false,
				"html_url": "https://github.com/o/r/releases/tag/v0.1.0", "assets": []any{},
			}},
			wantAvail: "false", wantReason: "release-draft", wantRelease: "500898224",
		},
		{
			name:      "missing release",
			releases:  []map[string]any{{"id": 1, "tag_name": "v0.0.1", "draft": false}},
			wantAvail: "false", wantReason: "release-not-found",
		},
		{
			name: "missing assets",
			releases: []map[string]any{{
				"id": 56, "tag_name": "v0.1.0", "draft": false, "assets": []any{
					map[string]any{"name": "ci-report-viewer-v0.1.0.tar.gz"},
				},
			}},
			wantAvail: "false", wantReason: "missing-release-assets:ci-report-viewer-v0.1.0.tar.gz.sha256,ci-report-cli-v0.1.0-linux-amd64.tar.gz,ci-report-cli-v0.1.0-linux-amd64.tar.gz.sha256",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeJSONFixture(t, filepath.Join(dir, "releases.json"), tc.releases)
			writeExecutable(t, filepath.Join(dir, "gh"), `#!/usr/bin/env bash
set -euo pipefail
if [[ "$1" == "api" ]]; then cat "$MOCK_DIR/releases.json"; exit 0; fi
exit 1
`)
			outputFile := filepath.Join(dir, "output.txt")
			output, err := runScript(t, root, "check-release-availability.sh", []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "MOCK_DIR=" + dir}, "o/r", "v0.1.0", outputFile)
			if tc.wantError && err == nil {
				t.Fatal("expected error")
			}
			if !tc.wantError && err != nil {
				t.Fatalf("script failed: %v\n%s", err, output)
			}
			data, err := os.ReadFile(outputFile)
			if err != nil {
				t.Fatal(err)
			}
			text := string(data)
			for _, want := range []string{"available=" + tc.wantAvail, "reason=" + tc.wantReason, "release_id=" + tc.wantRelease, "release_tag=v0.1.0"} {
				if !strings.Contains(text, want) {
					t.Errorf("output missing %q:\n%s", want, text)
				}
			}
		})
	}
	dir := t.TempDir()
	for _, args := range [][]string{
		{"o/r", "latest", filepath.Join(dir, "out")},
		{"o/r", "v0.1.0", ""},
		{"bad", "v0.1.0", filepath.Join(dir, "out")},
	} {
		if _, err := runScript(t, root, "check-release-availability.sh", []string{"PATH=" + dir + ":" + os.Getenv("PATH")}, args...); err == nil {
			t.Errorf("expected validation failure for %v", args)
		}
	}
}

func TestResolvePagesSnapshotSelectsOnlyTrustedRuns(t *testing.T) {
	root := repoRoot(t)
	dir := t.TempDir()
	writeJSONFixture(t, filepath.Join(dir, "runs.json"), map[string]any{"workflow_runs": []any{
		map[string]any{"id": 11, "event": "pull_request", "conclusion": "success", "head_branch": "feat/x", "path": ".github/workflows/dogfood.yml"},
		map[string]any{"id": 12, "event": "push", "conclusion": "failure", "head_branch": "main", "path": ".github/workflows/dogfood.yml"},
		map[string]any{"id": 13, "event": "push", "conclusion": "success", "head_branch": "main", "path": ".github/workflows/dogfood.yml"},
		map[string]any{"id": 14, "event": "push", "conclusion": "success", "head_branch": "main", "path": ".github/workflows/other.yml"},
		map[string]any{"id": 10, "event": "push", "conclusion": "success", "head_branch": "main", "path": ".github/workflows/dogfood.yml"},
		map[string]any{"id": 9, "event": "schedule", "conclusion": "success", "head_branch": "main", "path": ".github/workflows/dogfood-report.yml"},
	}})
	artifacts := map[string]any{
		"14": map[string]any{"artifacts": []any{map[string]any{"id": 141, "name": "ci-report-pages-snapshot", "expired": false, "created_at": "2026-12-28T11:00:00Z"}}},
		"11": map[string]any{"artifacts": []any{map[string]any{"id": 111, "name": "ci-report-pages-snapshot", "expired": false, "created_at": "2026-12-28T10:00:00Z"}}},
		"12": map[string]any{"artifacts": []any{map[string]any{"id": 121, "name": "ci-report-pages-snapshot", "expired": false, "created_at": "2026-12-28T10:00:00Z"}}},
		"13": map[string]any{"artifacts": []any{map[string]any{"id": 131, "name": "ci-report-pages-snapshot", "expired": false, "created_at": "2026-12-28T10:00:00Z"}}},
		"10": map[string]any{"artifacts": []any{map[string]any{"id": 101, "name": "ci-report-pages-snapshot", "expired": true, "created_at": "2026-12-27T10:00:00Z"}}},
		"9":  map[string]any{"artifacts": []any{map[string]any{"id": 91, "name": "ci-report-pages-snapshot", "expired": false, "created_at": "2026-12-26T10:00:00Z"}}},
	}
	for runID, artifactsJSON := range artifacts {
		writeJSONFixture(t, filepath.Join(dir, "artifacts-"+runID+".json"), artifactsJSON)
	}
	writeExecutable(t, filepath.Join(dir, "gh"), `#!/usr/bin/env bash
set -euo pipefail
if [[ "$1" != "api" ]]; then exit 1; fi
url="$2"
if [[ "${MOCK_LIST_FAIL:-}" == "1" && "$url" == *"/actions/runs?branch=main"* ]]; then
  echo "HTTP 500" >&2; exit 1
fi
if [[ "$url" == *"/actions/runs?branch=main"* ]]; then
  if [[ "$url" == *"page=2"* ]]; then echo '{"workflow_runs":[]}'; else cat "$MOCK_DIR/runs.json"; fi
  exit 0
fi
if [[ "$url" =~ /actions/runs/([0-9]+)/artifacts ]]; then
  run_id="${BASH_REMATCH[1]}"
  cat "$MOCK_DIR/artifacts-${run_id}.json"
  exit 0
fi
echo "unexpected api ${url}" >&2
exit 1
`)
	outputFile := filepath.Join(dir, "output.txt")
	output, err := runScript(t, root, "resolve-pages-snapshot.sh", []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "MOCK_DIR=" + dir}, "o/r", "13", "ci-report-pages-snapshot", outputFile)
	if err != nil {
		t.Fatalf("resolve failed: %v\n%s", err, output)
	}
	data, err := os.ReadFile(outputFile)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{"snapshot_status=found", "snapshot_run_id=9", "snapshot_artifact_id=91", "snapshot_created_at=2026-12-26T10:00:00Z", "snapshot_reason=trusted-snapshot-found"} {
		if !strings.Contains(text, want) {
			t.Errorf("snapshot output missing %q:\n%s", want, text)
		}
	}
	// Only an expired trusted snapshot exists -> clean fresh deployment.
	writeJSONFixture(t, filepath.Join(dir, "runs.json"), map[string]any{"workflow_runs": []any{
		map[string]any{"id": 10, "event": "push", "conclusion": "success", "head_branch": "main", "path": ".github/workflows/dogfood.yml"},
	}})
	outputFile = filepath.Join(dir, "output-expired.txt")
	output, err = runScript(t, root, "resolve-pages-snapshot.sh", []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "MOCK_DIR=" + dir}, "o/r", "20", "ci-report-pages-snapshot", outputFile)
	if err != nil {
		t.Fatalf("expired resolve failed: %v\n%s", err, output)
	}
	data, _ = os.ReadFile(outputFile)
	if !strings.Contains(string(data), "snapshot_status=none") || !strings.Contains(string(data), "snapshot_reason=expired-snapshot") {
		t.Fatalf("expected expired snapshot to be reported cleanly: %s", data)
	}
	// No snapshot at all.
	writeJSONFixture(t, filepath.Join(dir, "runs.json"), map[string]any{"workflow_runs": []any{
		map[string]any{"id": 11, "event": "pull_request", "conclusion": "success", "head_branch": "feat/x", "path": ".github/workflows/dogfood.yml"},
	}})
	outputFile = filepath.Join(dir, "output-none.txt")
	output, err = runScript(t, root, "resolve-pages-snapshot.sh", []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "MOCK_DIR=" + dir}, "o/r", "20", "ci-report-pages-snapshot", outputFile)
	if err != nil {
		t.Fatalf("none resolve failed: %v\n%s", err, output)
	}
	data, _ = os.ReadFile(outputFile)
	if !strings.Contains(string(data), "snapshot_status=none") || !strings.Contains(string(data), "snapshot_reason=no-snapshot") {
		t.Fatalf("expected no-snapshot output: %s", data)
	}
	if _, err := runScript(t, root, "resolve-pages-snapshot.sh", []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "MOCK_DIR=" + dir, "MOCK_LIST_FAIL=1"}, "o/r", "20", "ci-report-pages-snapshot", filepath.Join(dir, "fail.txt")); err == nil {
		t.Fatal("API list failure should fail closed")
	}
	for _, args := range [][]string{
		{"bad", "1", "ci-report-pages-snapshot", filepath.Join(dir, "o")},
		{"o/r", "bad", "ci-report-pages-snapshot", filepath.Join(dir, "o")},
		{"o/r", "1", "bad artifact!", filepath.Join(dir, "o")},
		{"o/r", "1", "ci-report-pages-snapshot", ""},
	} {
		if _, err := runScript(t, root, "resolve-pages-snapshot.sh", nil, args...); err == nil {
			t.Errorf("expected validation failure for %v", args)
		}
	}
}

func TestFetchCIArtifactsMapsEvidenceAndToleratesMissing(t *testing.T) {
	root := repoRoot(t)
	dir := t.TempDir()
	artifacts := map[string]any{"artifacts": []any{
		map[string]any{"name": "go-coverage", "expired": false},
		map[string]any{"name": "go-test-results", "expired": false},
		map[string]any{"name": "web-coverage", "expired": false},
		map[string]any{"name": "web-test-results", "expired": false},
		map[string]any{"name": "e2e-results", "expired": false},
		map[string]any{"name": "dogfood-config", "expired": false},
		map[string]any{"name": "viewer-screenshots", "expired": false},
		map[string]any{"name": "candidate-tools", "expired": false},
		map[string]any{"name": "candidate-viewer", "expired": false},
		map[string]any{"name": "go-coverage-extra", "expired": true},
	}}
	writeJSONFixture(t, filepath.Join(dir, "artifacts.json"), artifacts)
	writeJSONFixture(t, filepath.Join(dir, "run.json"), map[string]any{
		"id": 900, "run_attempt": 2, "head_sha": strings.Repeat("d", 40),
	})
	writeJSONFixture(t, filepath.Join(dir, "jobs.json"), map[string]any{"jobs": []any{}})
	writeJSONFixture(t, filepath.Join(dir, "checks.json"), []any{map[string]any{
		"check_runs": []any{map[string]any{"name": "ci-success", "status": "completed", "conclusion": "success"}},
	}})
	writeExecutable(t, filepath.Join(dir, "gh"), `#!/usr/bin/env bash
set -euo pipefail
if [[ "$1" == "api" ]]; then
  shift
  if [[ "$1" == "--paginate" ]]; then
    shift; [[ "$1" == "--slurp" ]] && shift
    cat "$MOCK_DIR/checks.json"
    exit 0
  fi
  url="$1"
  case "$url" in
    *"/runs/900/attempts/2"*) cat "$MOCK_DIR/run.json" ;;
    *"/jobs"*) cat "$MOCK_DIR/jobs.json" ;;
    *"/artifacts"*) cat "$MOCK_DIR/artifacts.json" ;;
    *) echo "unexpected api $url" >&2; exit 1 ;;
  esac
  exit 0
fi
if [[ "$1" == "run" && "$2" == "download" ]]; then
  shift 2
  run_id="$1"; shift
  name=""; target=""
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --repo) shift 2 ;;
      --name) name="$2"; shift 2 ;;
      --dir) target="$2"; shift 2 ;;
      *) echo "unexpected download arg $1" >&2; exit 1 ;;
    esac
  done
  mkdir -p "$target"
  source="$MOCK_DIR/artifacts/$name"
  if [[ ! -d "$source" ]]; then exit 1; fi
  cp -a "$source/." "$target/"
  exit 0
fi
echo "unexpected gh args: $*" >&2
exit 1
`)
	writeFixtureTree(t, filepath.Join(dir, "artifacts", "go-coverage", "coverage.out"), "mode: atomic\n")
	writeFixtureTree(t, filepath.Join(dir, "artifacts", "go-test-results", "go-test.json"), "{}")
	writeFixtureTree(t, filepath.Join(dir, "artifacts", "web-coverage", "coverage-web.info"), "LF:1\n")
	writeFixtureTree(t, filepath.Join(dir, "artifacts", "web-test-results", "unit-test-results.json"), "{}")
	writeFixtureTree(t, filepath.Join(dir, "artifacts", "e2e-results", "e2e-results.json"), "{}")
	writeFixtureTree(t, filepath.Join(dir, "artifacts", "dogfood-config", "expected-coverage.json"), "[]")
	writeFixtureTree(t, filepath.Join(dir, "artifacts", "viewer-screenshots", "viewer", "desktop", "state.png"), "png")
	writeFixtureTree(t, filepath.Join(dir, "artifacts", "candidate-tools", "ci-report"), "#!/bin/sh\n")
	writeFixtureTree(t, filepath.Join(dir, "artifacts", "candidate-viewer", "index.html"), "viewer")
	out := filepath.Join(dir, "evidence")
	output, err := runScript(t, root, "fetch-ci-artifacts.sh", []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "MOCK_DIR=" + dir}, "900", "2", "o/r", out)
	if err != nil {
		t.Fatalf("fetch failed: %v\n%s", err, output)
	}
	for _, file := range []string{"run.json", "jobs.json", "artifacts.json", "checks.json", "coverage.out", "go-test.json", "lcov.info", "web-test.json", "e2e-results.json", "expected-coverage.json", "viewer-screenshots/viewer/desktop/state.png", "candidate-tools/ci-report", "candidate-viewer/index.html"} {
		if _, err := os.Stat(filepath.Join(out, file)); err != nil {
			t.Errorf("mapped evidence missing %s: %v\n%s", file, err, output)
		}
	}
	checks, err := os.ReadFile(filepath.Join(out, "checks.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(checks), `"check_runs"`) {
		t.Fatalf("check runs not flattened: %s", checks)
	}
	info, err := os.Stat(filepath.Join(out, "candidate-tools", "ci-report"))
	if err != nil || info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("candidate CLI not executable: %v %v", info, err)
	}
	// Released lane skips candidate source artifacts.
	releaseOut := filepath.Join(dir, "release-evidence")
	output, err = runScript(t, root, "fetch-ci-artifacts.sh", []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "MOCK_DIR=" + dir, "SKIP_CANDIDATE_ARTIFACTS=true"}, "900", "2", "o/r", releaseOut)
	if err != nil {
		t.Fatalf("release fetch failed: %v\n%s", err, output)
	}
	for _, forbidden := range []string{"candidate-tools", "candidate-viewer"} {
		if _, err := os.Stat(filepath.Join(releaseOut, forbidden)); !os.IsNotExist(err) {
			t.Errorf("released fetch should skip %s", forbidden)
		}
	}
	if _, err := os.Stat(filepath.Join(releaseOut, "viewer-screenshots")); err != nil {
		t.Fatalf("released fetch should keep screenshots: %v", err)
	}
	// API failure for run metadata is fatal, but missing optional artifacts tolerate absence.
	broken := t.TempDir()
	writeExecutable(t, filepath.Join(broken, "gh"), "#!/usr/bin/env bash\necho 'gh: HTTP 500' >&2\nexit 1\n")
	output, err = runScript(t, root, "fetch-ci-artifacts.sh", []string{"PATH=" + broken + ":" + os.Getenv("PATH")}, "900", "2", "o/r", filepath.Join(broken, "out"))
	if err == nil {
		t.Fatalf("missing run metadata should fail: %s", output)
	}
	if strings.Contains(output, "ghp_") {
		t.Fatal("token-like output should not appear")
	}
	for _, args := range [][]string{{"bad", "1", "o/r", dir}, {"1", "bad", "o/r", dir}, {"1", "1", "bad repo", dir}, {"1", "1", "o/r", ""}} {
		if _, err := runScript(t, root, "fetch-ci-artifacts.sh", nil, args...); err == nil {
			t.Errorf("expected validation failure for %v", args)
		}
	}
}

func writeFixtureTree(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	mode := os.FileMode(0o644)
	if strings.HasSuffix(path, "ci-report") {
		mode = 0o755
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func TestWriteDogfoodContextAndFetchSonar(t *testing.T) {
	root := repoRoot(t)
	dir := t.TempDir()
	out := filepath.Join(dir, "context.json")
	env := []string{
		"RUN_ID=700", "RUN_ATTEMPT=2", "HEAD_SHA=" + strings.Repeat("a", 40),
		"HEAD_REF=main", "BASE_REF=main", "BASE_SHA=" + strings.Repeat("a", 40),
		"EVENT=push", "RUN_URL=https://github.com/o/r/actions/runs/700",
		"CONCLUSION=success", "LANE=released", "RELEASE_TAG=v0.1.0", "PR_NUMBER=",
	}
	output, err := runScript(t, root, "write-dogfood-context.sh", env, out, "o/r")
	if err != nil {
		t.Fatalf("context script failed: %v\n%s", err, output)
	}
	var context map[string]any
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &context); err != nil {
		t.Fatal(err)
	}
	if context["lane"] != "released" || context["releaseTag"] != "v0.1.0" || context["pullRequest"] != nil || context["headSha"] != strings.Repeat("a", 40) {
		t.Fatalf("unexpected context: %+v", context)
	}
	if _, err := runScript(t, root, "write-dogfood-context.sh", []string{"RUN_ID=700", "RUN_ATTEMPT=2", "HEAD_SHA=bad"}, filepath.Join(dir, "bad.json"), "o/r"); err == nil {
		t.Fatal("invalid context inputs should fail")
	}
	if _, err := runScript(t, root, "write-dogfood-context.sh", append(env, "RELEASE_TAG="), filepath.Join(dir, "missing-tag.json"), "o/r"); err == nil {
		t.Fatal("released lane without release tag should fail")
	}

	mockDir := t.TempDir()
	curlLog := filepath.Join(mockDir, "curl.log")
	writeExecutable(t, filepath.Join(mockDir, "curl"), `#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >> "$MOCK_CURL_LOG"
if [[ "${MOCK_CURL_FAIL:-}" == "1" ]]; then echo "curl: (22) HTTP 500" >&2; exit 22; fi
out=""
while [[ $# -gt 0 ]]; do
  if [[ "$1" == "-o" ]]; then out="$2"; shift 2; else shift; fi
done
if [[ "$out" == *"sonar-gate.json"* ]]; then
  echo '{"projectStatus":{"status":"OK"}}' > "$out"
elif [[ "$out" == *"sonar-pull-requests.json"* ]]; then
  echo '{"pullRequests":[{"key":"61","status":{"qualityGateStatus":"OK"},"commit":{"sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}]}' > "$out"
else
  echo '{"analyses":[{"key":"a1"}]}' > "$out"
fi
`)
	sonarOut := filepath.Join(dir, "sonar")
	output, err = runScript(t, root, "fetch-sonar-evidence.sh", []string{"PATH=" + mockDir + ":" + os.Getenv("PATH"), "MOCK_CURL_LOG=" + curlLog}, sonarOut, "project_key", "feat/x", "61")
	if err != nil {
		t.Fatalf("sonar fetch failed: %v\n%s", err, output)
	}
	for _, file := range []string{"sonar-gate.json", "sonar-analyses.json", "sonar-pull-requests.json"} {
		if _, err := os.Stat(filepath.Join(sonarOut, file)); err != nil {
			t.Errorf("missing sonar evidence %s", file)
		}
	}
	calls, err := os.ReadFile(curlLog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(calls), "pullRequest=61") || strings.Contains(string(calls), "branch=") || !strings.Contains(string(calls), "project_pull_requests/list") {
		t.Fatalf("PR sonar call did not use pullRequest/PR-list context: %s", calls)
	}
	if err := os.WriteFile(curlLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	branchOut := filepath.Join(dir, "sonar-branch")
	output, err = runScript(t, root, "fetch-sonar-evidence.sh", []string{"PATH=" + mockDir + ":" + os.Getenv("PATH"), "MOCK_CURL_LOG=" + curlLog}, branchOut, "project_key", "main", "")
	if err != nil {
		t.Fatalf("branch sonar fetch failed: %v\n%s", err, output)
	}
	calls, err = os.ReadFile(curlLog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(calls), "branch=main") || strings.Contains(string(calls), "pullRequest=") || strings.Contains(string(calls), "project_pull_requests/list") {
		t.Fatalf("branch sonar call did not use branch context only: %s", calls)
	}
	if _, err := os.Stat(filepath.Join(branchOut, "sonar-pull-requests.json")); !os.IsNotExist(err) {
		t.Fatal("branch sonar fetch must not write pull request evidence")
	}
	failOut := filepath.Join(dir, "sonar-fail")
	output, err = runScript(t, root, "fetch-sonar-evidence.sh", []string{"PATH=" + mockDir + ":" + os.Getenv("PATH"), "MOCK_CURL_LOG=" + curlLog, "MOCK_CURL_FAIL=1"}, failOut, "project_key", "main", "")
	if err != nil {
		t.Fatalf("sonar failure should tolerate unavailable evidence: %v\n%s", err, output)
	}
	if _, err := os.Stat(filepath.Join(failOut, "sonar-gate.json")); !os.IsNotExist(err) {
		t.Fatal("failed sonar fetch should not leave partial evidence")
	}
	for _, args := range [][]string{{"out", "bad key!", "main", ""}, {"out", "key", "main", "abc"}} {
		if _, err := runScript(t, root, "fetch-sonar-evidence.sh", nil, args...); err == nil {
			t.Errorf("expected validation failure for %v", args)
		}
	}
}
