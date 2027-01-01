package main

import (
	"encoding/json"
	"fmt"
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
	t.Parallel()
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
	t.Parallel()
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
				"html_url":         "https://github.com/o/r/releases/tag/v0.1.0",
				"target_commitish": strings.Repeat("a", 40),
				"assets": []any{
					map[string]any{"id": 1, "name": "ci-report-viewer-v0.1.0.tar.gz", "size": 10, "state": "uploaded"},
					map[string]any{"id": 2, "name": "ci-report-viewer-v0.1.0.tar.gz.sha256", "size": 10, "state": "uploaded"},
					map[string]any{"id": 3, "name": "ci-report-cli-v0.1.0-linux-amd64.tar.gz", "size": 10, "state": "uploaded"},
					map[string]any{"id": 4, "name": "ci-report-cli-v0.1.0-linux-amd64.tar.gz.sha256", "size": 10, "state": "uploaded"},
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
			writeJSONFixture(t, filepath.Join(dir, "tag-ref.json"), map[string]any{
				"ref": "refs/tags/v0.1.0", "object": map[string]any{"type": "commit", "sha": strings.Repeat("a", 40)},
			})
			writeExecutable(t, filepath.Join(dir, "gh"), `#!/usr/bin/env bash
set -euo pipefail
if [[ "$1" == "api" ]]; then
  if [[ "$2" == */contents/scripts/package-sonar-local.sh* ]]; then echo 'gh: Not Found (HTTP 404)' >&2; exit 1; fi
  if [[ "$2" == */git/ref/tags/* ]]; then cat "$MOCK_DIR/tag-ref.json"; else cat "$MOCK_DIR/releases.json"; fi
  exit 0
fi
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

func snapshotRun(id int, event, conclusion, branch, path string) map[string]any {
	run := map[string]any{"id": id, "event": event, "conclusion": conclusion, "head_branch": branch, "run_attempt": 1}
	if path != "" {
		run["path"] = path
	}
	return run
}

func snapshotRunAttempt(id, attempt int, event, conclusion, branch, path string) map[string]any {
	run := snapshotRun(id, event, conclusion, branch, path)
	run["run_attempt"] = attempt
	return run
}

func writeSnapshotJobs(t *testing.T, dir string, runID, attempt int, jobs ...map[string]any) {
	t.Helper()
	list := make([]any, 0, len(jobs))
	for _, job := range jobs {
		copied := map[string]any{
			"started_at":   "2020-01-01T00:00:00Z",
			"completed_at": "2030-01-01T00:00:00Z",
		}
		for key, value := range job {
			copied[key] = value
		}
		list = append(list, copied)
	}
	writeJSONFixture(t, filepath.Join(dir, fmt.Sprintf("jobs-%d-%d.json", runID, attempt)), map[string]any{"jobs": list})
}

func writeSnapshotRuns(t *testing.T, dir, workflow string, page int, runs []any) {
	t.Helper()
	writeJSONFixture(t, filepath.Join(dir, fmt.Sprintf("%s-%d.json", workflow, page)), map[string]any{"workflow_runs": runs})
}

func writeSnapshotArtifact(t *testing.T, dir string, runID int, artifactID int, expired bool, created string) {
	t.Helper()
	writeJSONFixture(t, filepath.Join(dir, fmt.Sprintf("artifacts-%d.json", runID)), map[string]any{"artifacts": []any{
		map[string]any{"id": artifactID, "name": "ci-report-pages-snapshot", "expired": expired, "created_at": created},
	}})
}

func writeSnapshotGhMock(t *testing.T, dir string) {
	t.Helper()
	writeExecutable(t, filepath.Join(dir, "gh"), `#!/usr/bin/env bash
set -euo pipefail
if [[ "$1" != "api" ]]; then exit 1; fi
url="$2"
if [[ "$url" == *"/actions/runs?branch=main"* ]]; then
  echo "unexpected generic runs endpoint: $url" >&2
  exit 1
fi
workflow=""
if [[ "$url" == *"/actions/workflows/dogfood.yml/runs"* ]]; then workflow="current"; fi
if [[ "$url" == *"/actions/workflows/dogfood-report.yml/runs"* ]]; then workflow="legacy"; fi
if [[ -n "$workflow" ]]; then
  if [[ "$workflow" == "current" && "${MOCK_FAIL_CURRENT:-}" == "1" ]]; then
    echo "HTTP 500" >&2; exit 1
  fi
  if [[ "$workflow" == "legacy" && "${MOCK_LEGACY_404:-}" == "1" ]]; then
    echo "gh: Not Found (HTTP 404)" >&2; exit 1
  fi
  if [[ "$workflow" == "legacy" && "${MOCK_FAIL_LEGACY:-}" == "1" ]]; then
    echo "HTTP 500" >&2; exit 1
  fi
  page="${url##*page=}"
  file="$MOCK_DIR/${workflow}-${page}.json"
  if [[ -f "$file" ]]; then cat "$file"; else echo '{"workflow_runs":[]}'; fi
  exit 0
fi
if [[ "$url" =~ /actions/runs/([0-9]+)/attempts/([0-9]+)/jobs ]]; then
  run_id="${BASH_REMATCH[1]}"
  attempt="${BASH_REMATCH[2]}"
  file="$MOCK_DIR/jobs-${run_id}-${attempt}.json"
  if [[ -f "$file" ]]; then
    cat "$file"
  else
    printf '{"jobs":[{"name":"publish-pages","conclusion":"success","run_attempt":%s,"started_at":"2020-01-01T00:00:00Z","completed_at":"2030-01-01T00:00:00Z"}]}\n' "$attempt"
  fi
  exit 0
fi
if [[ "$url" =~ /actions/runs/([0-9]+)/artifacts ]]; then
  run_id="${BASH_REMATCH[1]}"
  if [[ -f "$MOCK_DIR/artifacts-${run_id}.json" ]]; then
    cat "$MOCK_DIR/artifacts-${run_id}.json"
    exit 0
  fi
  echo "missing artifact fixture ${run_id}" >&2
  exit 1
fi
if [[ "$url" == *"/actions/runs/"* && "$url" != *"/attempts/"* && "$url" != *"/artifacts"* ]]; then
  run_id="${url##*/}"
  file="$MOCK_DIR/run-${run_id}.json"
  if [[ -f "$file" ]]; then
    cat "$file"
    exit 0
  fi
fi
echo "unexpected api ${url}" >&2
exit 1
`)
}

func snapshotScriptEnv(dir string) []string {
	return []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "MOCK_DIR=" + dir}
}

func TestResolvePagesSnapshotPrefersCurrentAndRecoversLegacyWorkflow(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	dir := t.TempDir()
	writeSnapshotGhMock(t, dir)
	// Newer current workflow snapshot wins over older legacy workflow snapshot.
	writeSnapshotRuns(t, dir, "current", 1, []any{
		snapshotRun(20, "push", "success", "main", ".github/workflows/dogfood.yml"),
	})
	writeSnapshotRuns(t, dir, "legacy", 1, []any{
		snapshotRun(9, "schedule", "success", "main", ".github/workflows/dogfood-report.yml"),
	})
	writeSnapshotArtifact(t, dir, 20, 201, false, "2026-12-28T12:00:00Z")
	writeSnapshotArtifact(t, dir, 9, 91, false, "2026-12-26T10:00:00Z")
	outputFile := filepath.Join(dir, "output-current.txt")
	output, err := runScript(t, root, "resolve-pages-snapshot.sh", snapshotScriptEnv(dir), "o/r", "99", "ci-report-pages-snapshot", outputFile)
	if err != nil {
		t.Fatalf("current resolve failed: %v\n%s", err, output)
	}
	data, _ := os.ReadFile(outputFile)
	for _, want := range []string{"snapshot_status=found", "snapshot_run_id=20", "snapshot_artifact_id=201", "snapshot_reason=trusted-snapshot-found"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("current snapshot output missing %q:\n%s", want, data)
		}
	}

	// If the current workflow only has an expired snapshot, recover the older
	// active legacy snapshot after the rename.
	writeSnapshotRuns(t, dir, "current", 1, []any{
		snapshotRun(21, "push", "success", "main", ".github/workflows/dogfood.yml"),
	})
	writeSnapshotArtifact(t, dir, 21, 211, true, "2026-12-29T10:00:00Z")
	outputFile = filepath.Join(dir, "output-legacy.txt")
	output, err = runScript(t, root, "resolve-pages-snapshot.sh", snapshotScriptEnv(dir), "o/r", "99", "ci-report-pages-snapshot", outputFile)
	if err != nil {
		t.Fatalf("legacy migration resolve failed: %v\n%s", err, output)
	}
	data, _ = os.ReadFile(outputFile)
	if !strings.Contains(string(data), "snapshot_status=found") || !strings.Contains(string(data), "snapshot_run_id=9") || !strings.Contains(string(data), "snapshot_artifact_id=91") {
		t.Fatalf("expected active legacy snapshot to be recovered: %s", data)
	}

	// A missing legacy workflow after rename is tolerated and yields no snapshot.
	writeSnapshotRuns(t, dir, "current", 1, nil)
	outputFile = filepath.Join(dir, "output-404.txt")
	output, err = runScript(t, root, "resolve-pages-snapshot.sh", append(snapshotScriptEnv(dir), "MOCK_LEGACY_404=1"), "o/r", "99", "ci-report-pages-snapshot", outputFile)
	if err != nil {
		t.Fatalf("legacy 404 should be tolerated: %v\n%s", err, output)
	}
	data, _ = os.ReadFile(outputFile)
	if !strings.Contains(string(data), "snapshot_status=none") || !strings.Contains(string(data), "snapshot_reason=no-snapshot") {
		t.Fatalf("expected clean no-snapshot for missing legacy workflow: %s", data)
	}

	// API failures for either workflow fail closed.
	if _, err := runScript(t, root, "resolve-pages-snapshot.sh", append(snapshotScriptEnv(dir), "MOCK_FAIL_CURRENT=1"), "o/r", "99", "ci-report-pages-snapshot", filepath.Join(dir, "fail-current.txt")); err == nil {
		t.Fatal("current workflow API failure should fail closed")
	}
	if _, err := runScript(t, root, "resolve-pages-snapshot.sh", append(snapshotScriptEnv(dir), "MOCK_FAIL_LEGACY=1"), "o/r", "99", "ci-report-pages-snapshot", filepath.Join(dir, "fail-legacy.txt")); err == nil {
		t.Fatal("legacy workflow API failure should fail closed")
	}
}

func TestResolvePagesSnapshotRequiresTrustedIdentityAndToleratesUnrelatedLaneFailure(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	dir := t.TempDir()
	writeSnapshotGhMock(t, dir)
	writeSnapshotRuns(t, dir, "current", 1, []any{
		snapshotRun(50, "push", "success", "main", ""),
		snapshotRun(49, "push", "success", "main", ".github/workflows/other.yml"),
		snapshotRun(48, "push", "success", "main", ".github/workflows/dogfood-report.yml.bak"),
		snapshotRun(47, "pull_request", "success", "feat/x", ".github/workflows/dogfood.yml"),
		snapshotRun(46, "push", "success", "feature/x", ".github/workflows/dogfood.yml"),
		snapshotRun(45, "push", "failure", "main", ".github/workflows/dogfood.yml"),
	})
	for _, id := range []int{50, 49, 48, 47, 46, 45} {
		writeSnapshotArtifact(t, dir, id, id*10+1, false, "2026-12-28T12:00:00Z")
	}
	outputFile := filepath.Join(dir, "output.txt")
	output, err := runScript(t, root, "resolve-pages-snapshot.sh", snapshotScriptEnv(dir), "o/r", "99", "ci-report-pages-snapshot", outputFile)
	if err != nil {
		t.Fatalf("identity resolve failed: %v\n%s", err, output)
	}
	data, _ := os.ReadFile(outputFile)
	// Run 45 is allowed despite overall workflow failure because publish-pages
	// uploaded a trusted snapshot artifact while an unrelated lane failed.
	if !strings.Contains(string(data), "snapshot_status=found") || !strings.Contains(string(data), "snapshot_run_id=45") {
		t.Fatalf("expected trusted failed-lane snapshot run 45, got: %s", data)
	}
	if !strings.Contains(string(data), "snapshot_artifact_id=451") {
		t.Fatalf("expected artifact 451, got: %s", data)
	}

	// Missing or mismatched identity alone never yields a snapshot.
	writeSnapshotRuns(t, dir, "current", 1, []any{
		snapshotRun(50, "push", "success", "main", ""),
		snapshotRun(49, "push", "success", "main", ".github/workflows/other.yml"),
	})
	writeSnapshotRuns(t, dir, "legacy", 1, nil)
	outputFile = filepath.Join(dir, "output-rejected.txt")
	output, err = runScript(t, root, "resolve-pages-snapshot.sh", snapshotScriptEnv(dir), "o/r", "99", "ci-report-pages-snapshot", outputFile)
	if err != nil {
		t.Fatalf("rejected identity resolve failed: %v\n%s", err, output)
	}
	data, _ = os.ReadFile(outputFile)
	if !strings.Contains(string(data), "snapshot_status=none") || !strings.Contains(string(data), "snapshot_reason=no-snapshot") {
		t.Fatalf("expected missing/mismatched workflow identity to be rejected: %s", data)
	}
}

func TestResolvePagesSnapshotPaginatesAndIsolatesWorkflowBudgets(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	dir := t.TempDir()
	writeSnapshotGhMock(t, dir)

	// Current workflow page 1 is full of irrelevant PR runs; page 2 has the
	// trusted snapshot and must still be reached.
	pageRuns := func(prefix int) []any {
		var runs []any
		for i := 0; i < 50; i++ {
			runs = append(runs, snapshotRun(prefix-i, "pull_request", "success", "feat/x", ".github/workflows/dogfood.yml"))
		}
		return runs
	}
	writeSnapshotRuns(t, dir, "current", 1, pageRuns(2000))
	writeSnapshotRuns(t, dir, "current", 2, []any{
		snapshotRun(500, "push", "success", "main", ".github/workflows/dogfood.yml"),
	})
	writeSnapshotArtifact(t, dir, 500, 5001, false, "2026-12-28T12:00:00Z")
	outputFile := filepath.Join(dir, "output-page2.txt")
	output, err := runScript(t, root, "resolve-pages-snapshot.sh", snapshotScriptEnv(dir), "o/r", "99", "ci-report-pages-snapshot", outputFile)
	if err != nil {
		t.Fatalf("page 2 resolve failed: %v\n%s", err, output)
	}
	data, _ := os.ReadFile(outputFile)
	if !strings.Contains(string(data), "snapshot_run_id=500") || !strings.Contains(string(data), "snapshot_artifact_id=5001") {
		t.Fatalf("expected trusted snapshot from page 2: %s", data)
	}

	// Exhausting the current workflow's 5-page budget with unrelated PR runs
	// must not prevent finding a legacy workflow snapshot.
	for page := 1; page <= 5; page++ {
		writeSnapshotRuns(t, dir, "current", page, pageRuns(3000-page*100))
	}
	writeSnapshotRuns(t, dir, "legacy", 1, []any{
		snapshotRun(9, "schedule", "success", "main", ".github/workflows/dogfood-report.yml"),
	})
	writeSnapshotArtifact(t, dir, 9, 91, false, "2026-12-26T10:00:00Z")
	writeSnapshotRuns(t, dir, "current", 2, nil)
	outputFile = filepath.Join(dir, "output-legacy-budget.txt")
	output, err = runScript(t, root, "resolve-pages-snapshot.sh", snapshotScriptEnv(dir), "o/r", "99", "ci-report-pages-snapshot", outputFile)
	if err != nil {
		t.Fatalf("legacy budget resolve failed: %v\n%s", err, output)
	}
	data, _ = os.ReadFile(outputFile)
	if !strings.Contains(string(data), "snapshot_run_id=9") || !strings.Contains(string(data), "snapshot_artifact_id=91") {
		t.Fatalf("expected legacy snapshot despite exhausted current budget: %s", data)
	}
}

func TestResolvePagesSnapshotRequiresSuccessfulDeploymentInLatestAttempt(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	dir := t.TempDir()
	writeSnapshotGhMock(t, dir)

	// A newer run whose publish-pages job failed is skipped in favor of an older
	// successfully deployed snapshot, even though an artifact exists.
	writeSnapshotRuns(t, dir, "current", 1, []any{
		snapshotRun(60, "push", "success", "main", ".github/workflows/dogfood.yml"),
		snapshotRun(59, "push", "success", "main", ".github/workflows/dogfood.yml"),
	})
	writeSnapshotJobs(t, dir, 60, 1, map[string]any{"name": "publish-pages", "conclusion": "failure", "run_attempt": 1})
	writeSnapshotJobs(t, dir, 59, 1, map[string]any{"name": "publish-pages", "conclusion": "success", "run_attempt": 1})
	writeSnapshotArtifact(t, dir, 60, 601, false, "2026-12-28T12:00:00Z")
	writeSnapshotArtifact(t, dir, 59, 591, false, "2026-12-27T12:00:00Z")
	outputFile := filepath.Join(dir, "output-failed-deploy.txt")
	output, err := runScript(t, root, "resolve-pages-snapshot.sh", snapshotScriptEnv(dir), "o/r", "99", "ci-report-pages-snapshot", outputFile)
	if err != nil {
		t.Fatalf("failed deployment resolve failed: %v\n%s", err, output)
	}
	data, _ := os.ReadFile(outputFile)
	if !strings.Contains(string(data), "snapshot_status=found") || !strings.Contains(string(data), "snapshot_run_id=59") || !strings.Contains(string(data), "snapshot_artifact_id=591") {
		t.Fatalf("expected fallback to successfully deployed run 59, got: %s", data)
	}

	// Repeated attempt 2 with a failed publish-pages job must reject the run
	// even when attempt 1 had succeeded and the artifact still exists.
	writeSnapshotRuns(t, dir, "current", 1, []any{
		snapshotRunAttempt(70, 2, "push", "success", "main", ".github/workflows/dogfood.yml"),
	})
	writeSnapshotJobs(t, dir, 70, 1, map[string]any{"name": "publish-pages", "conclusion": "success", "run_attempt": 1})
	writeSnapshotJobs(t, dir, 70, 2, map[string]any{"name": "publish-pages", "conclusion": "failure", "run_attempt": 2})
	writeSnapshotArtifact(t, dir, 70, 701, false, "2026-12-28T12:00:00Z")
	writeSnapshotRuns(t, dir, "legacy", 1, nil)
	outputFile = filepath.Join(dir, "output-attempt-failed.txt")
	output, err = runScript(t, root, "resolve-pages-snapshot.sh", snapshotScriptEnv(dir), "o/r", "99", "ci-report-pages-snapshot", outputFile)
	if err != nil {
		t.Fatalf("failed attempt resolve failed: %v\n%s", err, output)
	}
	data, _ = os.ReadFile(outputFile)
	if !strings.Contains(string(data), "snapshot_status=none") || !strings.Contains(string(data), "snapshot_reason=no-snapshot") {
		t.Fatalf("expected failed latest attempt to reject snapshot, got: %s", data)
	}

	// Repeated attempt 2 with successful publish-pages (despite attempt 1 failure
	// and unrelated lane failure overall) is accepted.
	writeSnapshotRuns(t, dir, "current", 1, []any{
		snapshotRunAttempt(71, 2, "push", "failure", "main", ".github/workflows/dogfood.yml"),
	})
	writeSnapshotJobs(t, dir, 71, 1, map[string]any{"name": "publish-pages", "conclusion": "failure", "run_attempt": 1})
	writeSnapshotJobs(t, dir, 71, 2, map[string]any{"name": "publish-pages", "conclusion": "success", "run_attempt": 2})
	writeSnapshotArtifact(t, dir, 71, 711, false, "2026-12-28T12:00:00Z")
	writeSnapshotRuns(t, dir, "legacy", 1, nil)
	outputFile = filepath.Join(dir, "output-attempt-success.txt")
	output, err = runScript(t, root, "resolve-pages-snapshot.sh", snapshotScriptEnv(dir), "o/r", "99", "ci-report-pages-snapshot", outputFile)
	if err != nil {
		t.Fatalf("successful attempt resolve failed: %v\n%s", err, output)
	}
	data, _ = os.ReadFile(outputFile)
	if !strings.Contains(string(data), "snapshot_status=found") || !strings.Contains(string(data), "snapshot_run_id=71") || !strings.Contains(string(data), "snapshot_artifact_id=711") {
		t.Fatalf("expected successful attempt 2 snapshot, got: %s", data)
	}
}

func TestResolvePagesSnapshotSupportsTrustedWorkflowRunPublication(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	dir := t.TempDir()
	writeSnapshotGhMock(t, dir)
	writeSnapshotRuns(t, dir, "current", 1, []any{
		map[string]any{
			"id": 80, "event": "workflow_run", "conclusion": "success", "head_branch": "main",
			"path": ".github/workflows/dogfood.yml", "run_attempt": 1,
			"repository":      map[string]any{"full_name": "o/r"},
			"head_repository": map[string]any{"full_name": "o/r"},
			"pull_requests":   []any{},
		},
	})
	writeSnapshotJobs(t, dir, 80, 1, map[string]any{"name": "publish-pages", "conclusion": "success", "run_attempt": 1})
	writeSnapshotArtifact(t, dir, 80, 801, false, "2026-12-28T12:00:00Z")
	outputFile := filepath.Join(dir, "output-workflow-run.txt")
	output, err := runScript(t, root, "resolve-pages-snapshot.sh", snapshotScriptEnv(dir), "o/r", "99", "ci-report-pages-snapshot", outputFile)
	if err != nil {
		t.Fatalf("workflow_run resolve failed: %v\n%s", err, output)
	}
	data, _ := os.ReadFile(outputFile)
	if !strings.Contains(string(data), "snapshot_status=found") || !strings.Contains(string(data), "snapshot_run_id=80") || !strings.Contains(string(data), "snapshot_artifact_id=801") {
		t.Fatalf("expected successful workflow_run snapshot, got: %s", data)
	}

	// PR-controlled or mismatched provenance workflow_run runs are excluded.
	writeSnapshotRuns(t, dir, "current", 1, []any{
		map[string]any{
			"id": 81, "event": "workflow_run", "conclusion": "success", "head_branch": "main",
			"path": ".github/workflows/dogfood.yml", "run_attempt": 1,
			"repository":      map[string]any{"full_name": "o/r"},
			"head_repository": map[string]any{"full_name": "o/r"},
			"pull_requests":   []any{map[string]any{"number": 12}},
		},
		map[string]any{
			"id": 82, "event": "workflow_run", "conclusion": "failure", "head_branch": "main",
			"path": ".github/workflows/dogfood.yml", "run_attempt": 1,
			"repository":      map[string]any{"full_name": "o/r"},
			"head_repository": map[string]any{"full_name": "fork/r"},
			"pull_requests":   []any{},
		},
		map[string]any{
			"id": 83, "event": "workflow_run", "conclusion": "failure", "head_branch": "main",
			"path": ".github/workflows/dogfood.yml", "run_attempt": 1,
			"repository":      map[string]any{"full_name": "o/r"},
			"head_repository": map[string]any{"full_name": "o/r"},
			"pull_requests":   []any{},
		},
	})
	for _, id := range []int{81, 82} {
		writeSnapshotJobs(t, dir, id, 1, map[string]any{"name": "publish-pages", "conclusion": "success", "run_attempt": 1})
		writeSnapshotArtifact(t, dir, id, id*10+1, false, "2026-12-28T12:00:00Z")
	}
	writeSnapshotJobs(t, dir, 83, 1, map[string]any{"name": "publish-pages", "conclusion": "skipped", "run_attempt": 1})
	writeSnapshotArtifact(t, dir, 83, 831, false, "2026-12-28T12:00:00Z")
	writeSnapshotRuns(t, dir, "legacy", 1, nil)
	outputFile = filepath.Join(dir, "output-workflow-run-rejected.txt")
	output, err = runScript(t, root, "resolve-pages-snapshot.sh", snapshotScriptEnv(dir), "o/r", "99", "ci-report-pages-snapshot", outputFile)
	if err != nil {
		t.Fatalf("rejected workflow_run resolve failed: %v\n%s", err, output)
	}
	data, _ = os.ReadFile(outputFile)
	if !strings.Contains(string(data), "snapshot_status=none") || !strings.Contains(string(data), "snapshot_reason=no-snapshot") {
		t.Fatalf("expected PR/mismatched/skipped workflow_run snapshots to be rejected, got: %s", data)
	}
}

func TestResolvePagesSnapshotBindsArtifactsToExactAttempt(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	dir := t.TempDir()
	writeSnapshotGhMock(t, dir)

	// Missing run_attempt must reject the candidate instead of defaulting to 1.
	missingAttempt := snapshotRun(90, "push", "success", "main", ".github/workflows/dogfood.yml")
	delete(missingAttempt, "run_attempt")
	writeSnapshotRuns(t, dir, "current", 1, []any{missingAttempt})
	writeSnapshotRuns(t, dir, "legacy", 1, nil)
	writeSnapshotJobs(t, dir, 90, 1, map[string]any{"name": "publish-pages", "conclusion": "success", "run_attempt": 1})
	writeSnapshotArtifact(t, dir, 90, 901, false, "2026-12-29T12:05:00Z")
	outputFile := filepath.Join(dir, "output-missing-attempt.txt")
	output, err := runScript(t, root, "resolve-pages-snapshot.sh", snapshotScriptEnv(dir), "o/r", "99", "ci-report-pages-snapshot", outputFile)
	if err != nil {
		t.Fatalf("missing attempt resolve failed: %v\n%s", err, output)
	}
	data, _ := os.ReadFile(outputFile)
	if !strings.Contains(string(data), "snapshot_status=none") || !strings.Contains(string(data), "snapshot_reason=no-snapshot") {
		t.Fatalf("expected missing run_attempt to be rejected, got: %s", data)
	}

	// Rerun attempt 2 contains a stale attempt-1 artifact and a current attempt-2
	// artifact; only the artifact created during attempt 2's publish-pages job
	// window (and matching the run ID) is selected.
	writeSnapshotRuns(t, dir, "current", 1, []any{
		snapshotRunAttempt(91, 2, "push", "success", "main", ".github/workflows/dogfood.yml"),
	})
	writeSnapshotRuns(t, dir, "legacy", 1, nil)
	writeSnapshotJobs(t, dir, 91, 2, map[string]any{
		"name": "publish-pages", "conclusion": "success", "run_attempt": 2,
		"started_at": "2026-12-29T12:00:00Z", "completed_at": "2026-12-29T12:10:00Z",
	})
	writeJSONFixture(t, filepath.Join(dir, "artifacts-91.json"), map[string]any{"artifacts": []any{
		map[string]any{"id": 911, "name": "ci-report-pages-snapshot", "expired": false, "created_at": "2026-12-29T11:00:00Z", "workflow_run": map[string]any{"id": 91}},
		map[string]any{"id": 912, "name": "ci-report-pages-snapshot", "expired": false, "created_at": "2026-12-29T12:05:00Z", "workflow_run": map[string]any{"id": 91}},
		map[string]any{"id": 913, "name": "ci-report-pages-snapshot", "expired": false, "created_at": "2026-12-29T12:06:00Z", "workflow_run": map[string]any{"id": 999}},
		map[string]any{"id": 914, "name": "ci-report-pages-snapshot", "expired": false, "created_at": "2026-12-29T12:20:00Z", "workflow_run": map[string]any{"id": 91}},
	}})
	outputFile = filepath.Join(dir, "output-mixed-attempts.txt")
	output, err = runScript(t, root, "resolve-pages-snapshot.sh", snapshotScriptEnv(dir), "o/r", "99", "ci-report-pages-snapshot", outputFile)
	if err != nil {
		t.Fatalf("mixed attempt resolve failed: %v\n%s", err, output)
	}
	data, _ = os.ReadFile(outputFile)
	if !strings.Contains(string(data), "snapshot_status=found") || !strings.Contains(string(data), "snapshot_run_id=91") || !strings.Contains(string(data), "snapshot_artifact_id=912") {
		t.Fatalf("expected attempt-2 artifact 912, got: %s", data)
	}

	// Legacy workflow snapshots remain compatible when attempt, deployment job
	// and artifact window all verify.
	writeSnapshotRuns(t, dir, "current", 1, nil)
	writeSnapshotRuns(t, dir, "legacy", 1, []any{
		snapshotRunAttempt(92, 2, "schedule", "success", "main", ".github/workflows/dogfood-report.yml"),
	})
	writeSnapshotJobs(t, dir, 92, 2, map[string]any{
		"name": "publish-pages", "conclusion": "success", "run_attempt": 2,
		"started_at": "2026-12-28T12:00:00Z", "completed_at": "2026-12-28T12:10:00Z",
	})
	writeJSONFixture(t, filepath.Join(dir, "artifacts-92.json"), map[string]any{"artifacts": []any{
		map[string]any{"id": 922, "name": "ci-report-pages-snapshot", "expired": false, "created_at": "2026-12-28T12:03:00Z", "workflow_run": map[string]any{"id": 92}},
	}})
	outputFile = filepath.Join(dir, "output-legacy-attempt.txt")
	output, err = runScript(t, root, "resolve-pages-snapshot.sh", snapshotScriptEnv(dir), "o/r", "99", "ci-report-pages-snapshot", outputFile)
	if err != nil {
		t.Fatalf("legacy attempt resolve failed: %v\n%s", err, output)
	}
	data, _ = os.ReadFile(outputFile)
	if !strings.Contains(string(data), "snapshot_status=found") || !strings.Contains(string(data), "snapshot_run_id=92") || !strings.Contains(string(data), "snapshot_artifact_id=922") {
		t.Fatalf("expected verified legacy snapshot 922, got: %s", data)
	}
}

func TestResolvePagesSnapshotRejectsMissingOrMalformedJobTimestamps(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	dir := t.TempDir()
	writeSnapshotGhMock(t, dir)
	writeSnapshotRuns(t, dir, "legacy", 1, nil)
	writeSnapshotArtifact(t, dir, 100, 1001, false, "2026-12-29T12:05:00Z")
	cases := []struct {
		name string
		job  map[string]any
	}{
		{
			name: "missing started_at",
			job:  map[string]any{"name": "publish-pages", "conclusion": "success", "run_attempt": 1, "completed_at": "2026-12-29T12:10:00Z"},
		},
		{
			name: "missing completed_at",
			job:  map[string]any{"name": "publish-pages", "conclusion": "success", "run_attempt": 1, "started_at": "2026-12-29T12:00:00Z"},
		},
		{
			name: "malformed started_at",
			job:  map[string]any{"name": "publish-pages", "conclusion": "success", "run_attempt": 1, "started_at": "not-a-timestamp", "completed_at": "2026-12-29T12:10:00Z"},
		},
		{
			name: "malformed completed_at",
			job:  map[string]any{"name": "publish-pages", "conclusion": "success", "run_attempt": 1, "started_at": "2026-12-29T12:00:00Z", "completed_at": "2026-13-40T99:99:99Z"},
		},
		{
			name: "completed before started",
			job:  map[string]any{"name": "publish-pages", "conclusion": "success", "run_attempt": 1, "started_at": "2026-12-29T12:10:00Z", "completed_at": "2026-12-29T12:00:00Z"},
		},
	}
	for index, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			writeSnapshotRuns(t, dir, "current", 1, []any{
				snapshotRun(100+index, "push", "success", "main", ".github/workflows/dogfood.yml"),
			})
			runID := 100 + index
			writeSnapshotArtifact(t, dir, runID, runID*10+1, false, "2026-12-29T12:05:00Z")
			writeJSONFixture(t, filepath.Join(dir, fmt.Sprintf("jobs-%d-1.json", runID)), map[string]any{"jobs": []any{tc.job}})
			outputFile := filepath.Join(dir, fmt.Sprintf("output-timestamp-%d.txt", index))
			output, err := runScript(t, root, "resolve-pages-snapshot.sh", snapshotScriptEnv(dir), "o/r", "99", "ci-report-pages-snapshot", outputFile)
			if err != nil {
				t.Fatalf("timestamp resolve failed: %v\n%s", err, output)
			}
			data, _ := os.ReadFile(outputFile)
			if !strings.Contains(string(data), "snapshot_status=none") || !strings.Contains(string(data), "snapshot_reason=no-snapshot") {
				t.Fatalf("expected candidate rejection for %s, got: %s", tc.name, data)
			}
		})
	}
}

func TestResolvePagesSnapshotExpiredAndValidation(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	dir := t.TempDir()
	writeSnapshotGhMock(t, dir)
	writeSnapshotRuns(t, dir, "current", 1, []any{
		snapshotRun(10, "push", "success", "main", ".github/workflows/dogfood.yml"),
	})
	writeSnapshotArtifact(t, dir, 10, 101, true, "2026-12-27T10:00:00Z")
	outputFile := filepath.Join(dir, "output-expired.txt")
	output, err := runScript(t, root, "resolve-pages-snapshot.sh", snapshotScriptEnv(dir), "o/r", "20", "ci-report-pages-snapshot", outputFile)
	if err != nil {
		t.Fatalf("expired resolve failed: %v\n%s", err, output)
	}
	data, _ := os.ReadFile(outputFile)
	if !strings.Contains(string(data), "snapshot_status=none") || !strings.Contains(string(data), "snapshot_reason=expired-snapshot") {
		t.Fatalf("expected expired snapshot to be reported cleanly: %s", data)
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
	t.Parallel()
	root := repoRoot(t)
	dir := t.TempDir()
	artifacts := map[string]any{"artifacts": []any{
		map[string]any{"id": 901, "name": "go-coverage", "expired": false},
		map[string]any{"id": 902, "name": "go-test-results", "expired": false},
		map[string]any{"id": 903, "name": "web-coverage", "expired": false},
		map[string]any{"id": 904, "name": "web-test-results", "expired": false},
		map[string]any{"id": 905, "name": "e2e-results", "expired": false},
		map[string]any{"id": 906, "name": "dogfood-config", "expired": false},
		map[string]any{"id": 907, "name": "viewer-screenshots", "expired": false},
		map[string]any{"id": 908, "name": "candidate-tools", "expired": false},
		map[string]any{"id": 909, "name": "candidate-viewer", "expired": false},
		map[string]any{"id": 910, "name": "go-coverage-extra", "expired": true},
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
    *"/actions/artifacts/"*"/zip") cat "$MOCK_DIR/zip-$(basename "$(dirname "$url")").zip" ;;
    *"/actions/runs/900/artifacts"*) cat "$MOCK_DIR/artifacts.json" ;;
    *) echo "unexpected api $url" >&2; exit 1 ;;
  esac
  exit 0
fi
echo "unexpected gh args: $*" >&2
exit 1
`)
	writeZipFixture(t, filepath.Join(dir, "zip-901.zip"), []zipFixtureEntry{{name: "coverage.out", content: "mode: atomic\n"}})
	writeZipFixture(t, filepath.Join(dir, "zip-902.zip"), []zipFixtureEntry{{name: "go-test.json", content: "{}"}})
	writeZipFixture(t, filepath.Join(dir, "zip-903.zip"), []zipFixtureEntry{{name: "coverage-web.info", content: "LF:1\n"}})
	writeZipFixture(t, filepath.Join(dir, "zip-904.zip"), []zipFixtureEntry{{name: "unit-test-results.json", content: "{}"}})
	writeZipFixture(t, filepath.Join(dir, "zip-905.zip"), []zipFixtureEntry{{name: "e2e-results.json", content: "{}"}})
	writeZipFixture(t, filepath.Join(dir, "zip-906.zip"), []zipFixtureEntry{{name: "expected-coverage.json", content: "[]"}})
	writeZipFixture(t, filepath.Join(dir, "zip-907.zip"), []zipFixtureEntry{{name: "viewer/desktop/state.png", content: "png"}})
	writeZipFixture(t, filepath.Join(dir, "zip-908.zip"), []zipFixtureEntry{{name: "ci-report", content: "#!/bin/sh\n", mode: 0o755}})
	writeZipFixture(t, filepath.Join(dir, "zip-909.zip"), []zipFixtureEntry{{name: "index.html", content: "viewer"}})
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
	// Released lane skips candidate source artifacts in a smaller fixture.
	releasedDir := t.TempDir()
	writeJSONFixture(t, filepath.Join(releasedDir, "run.json"), map[string]any{
		"id": 900, "run_attempt": 2, "head_sha": strings.Repeat("d", 40),
	})
	writeJSONFixture(t, filepath.Join(releasedDir, "jobs.json"), map[string]any{"jobs": []any{}})
	writeJSONFixture(t, filepath.Join(releasedDir, "checks.json"), []any{})
	writeJSONFixture(t, filepath.Join(releasedDir, "artifacts.json"), map[string]any{"artifacts": []any{
		map[string]any{"id": 911, "name": "candidate-tools", "expired": false},
		map[string]any{"id": 912, "name": "candidate-viewer", "expired": false},
		map[string]any{"id": 913, "name": "go-coverage", "expired": false},
		map[string]any{"id": 914, "name": "viewer-screenshots", "expired": false},
	}})
	writeZipFixture(t, filepath.Join(releasedDir, "zip-913.zip"), []zipFixtureEntry{{name: "coverage.out", content: "mode: atomic\n"}})
	writeZipFixture(t, filepath.Join(releasedDir, "zip-914.zip"), []zipFixtureEntry{{name: "viewer/desktop/state.png", content: "png"}})
	releaseOut := filepath.Join(dir, "release-evidence")
	output, err = runScript(t, root, "fetch-ci-artifacts.sh", []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "MOCK_DIR=" + releasedDir, "SKIP_CANDIDATE_ARTIFACTS=true"}, "900", "2", "o/r", releaseOut)
	if err != nil {
		t.Fatalf("release fetch failed: %v\n%s", err, output)
	}
	for _, forbidden := range []string{"candidate-tools", "candidate-viewer"} {
		if _, err := os.Stat(filepath.Join(releaseOut, forbidden)); !os.IsNotExist(err) {
			t.Errorf("released fetch should skip %s", forbidden)
		}
	}
	for _, kept := range []string{"coverage.out", "viewer-screenshots/viewer/desktop/state.png"} {
		if _, err := os.Stat(filepath.Join(releaseOut, kept)); err != nil {
			t.Fatalf("released fetch should keep %s: %v", kept, err)
		}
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
	t.Parallel()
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

func TestDogfoodReleasedLaneDownloadsRESTVerifiedAssets(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	workflow := readContractFile(t, root, ".github/workflows/dogfood.yml")
	script := extractWorkflowStepScript(t, workflow, "Download and verify pinned release assets")
	workspace := t.TempDir()
	fixtureDir := filepath.Join(workspace, "fixture")
	createReleaseFixture(t, filepath.Join(fixtureDir, "release"), releaseFixtureOptions{tag: "v9.9.9"})
	writeFakeToolingGitHub(t, workspace, fixtureDir)
	for _, relative := range []string{"scripts/archive-verification.sh", "internal/release/assets/archive-verification.sh"} {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(relative)))
		if err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(workspace, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	env := map[string]string{
		"GH_TOKEN":          "token-value",
		"CI_REPORT_VERSION": "v9.9.9",
		"FIXTURE_DIR":       fixtureDir,
		"PATH":              filepath.Join(workspace, "fake-bin") + string(os.PathListSeparator) + os.Getenv("PATH"),
	}
	if _, output, err := runWorkflowStep(t, script, workspace, env); err != nil {
		t.Fatalf("dogfood released download step failed: %v\n%s", err, output)
	}
	for _, relative := range []string{"dist/release/viewer/index.html", "dist/release/cli/ci-report"} {
		if _, err := os.Stat(filepath.Join(workspace, filepath.FromSlash(relative))); err != nil {
			t.Fatalf("missing extracted released asset %s: %v", relative, err)
		}
	}
	if err := os.WriteFile(filepath.Join(fixtureDir, "tag-ref-sha"), []byte(strings.Repeat("b", 40)), 0o644); err != nil {
		t.Fatal(err)
	}
	workspace2 := t.TempDir()
	fixtureDir2 := filepath.Join(workspace2, "fixture")
	createReleaseFixture(t, filepath.Join(fixtureDir2, "release"), releaseFixtureOptions{tag: "v9.9.9"})
	writeFakeToolingGitHub(t, workspace2, fixtureDir2)
	if err := os.WriteFile(filepath.Join(fixtureDir2, "tag-ref-sha"), []byte(strings.Repeat("b", 40)), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, relative := range []string{"scripts/archive-verification.sh", "internal/release/assets/archive-verification.sh"} {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(relative)))
		if err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(workspace2, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	env["FIXTURE_DIR"] = fixtureDir2
	env["PATH"] = filepath.Join(workspace2, "fake-bin") + string(os.PathListSeparator) + os.Getenv("PATH")
	if _, output, err := runWorkflowStep(t, script, workspace2, env); err == nil {
		t.Fatalf("moved release tag commit should fail:\n%s", output)
	}
}
