package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func writePagesPublicationGhMock(t *testing.T, dir string) {
	t.Helper()
	writeExecutable(t, filepath.Join(dir, "gh"), `#!/usr/bin/env bash
set -euo pipefail
if [[ "${1:-}" != "api" ]]; then
  echo "unexpected gh command: $*" >&2
  exit 1
fi
url=""
for arg in "$@"; do
  if [[ "$arg" == repos/* ]]; then
    url="$arg"
  fi
done
if [[ -z "$url" ]]; then
  echo "missing api url: $*" >&2
  exit 1
fi
if [[ "$url" == *"/actions/workflows/"*"/runs?"* ]]; then
  cat "$MOCK_DIR/latest-run.json"
  exit 0
fi
if [[ "$url" == *"/artifacts?per_page=100" ]]; then
  if [[ -n "${MOCK_ARTIFACT_DELAY:-}" ]]; then
    count_file="$MOCK_DIR/artifact-calls"
    count=0
    if [[ -f "$count_file" ]]; then
      count="$(cat "$count_file")"
    fi
    count=$((count + 1))
    printf '%s' "$count" >"$count_file"
    if (( count <= MOCK_ARTIFACT_DELAY )); then
      echo '[{"artifacts":[]}]'
      exit 0
    fi
  fi
  cat "$MOCK_DIR/artifacts.json"
  exit 0
fi
if [[ "$url" =~ /actions/runs/([0-9]+)/attempts/([0-9]+)/jobs ]]; then
  attempt="${BASH_REMATCH[2]}"
  file="$MOCK_DIR/jobs-${attempt}.json"
  if [[ -f "$file" ]]; then
    cat "$file"
  else
    echo '{"jobs":[]}'
  fi
  exit 0
fi
echo "unexpected gh api url: $url" >&2
exit 1
`)
}

func writePagesArtifactsFixture(t *testing.T, dir string, artifacts ...map[string]any) {
	t.Helper()
	writeJSONFixture(t, filepath.Join(dir, "artifacts.json"), []any{
		map[string]any{"artifacts": artifacts},
	})
}

func writePagesJobsFixture(t *testing.T, dir string, attempt int, jobs ...map[string]any) {
	t.Helper()
	writeJSONFixture(t, filepath.Join(dir, "jobs-"+strconv.Itoa(attempt)+".json"), map[string]any{"jobs": jobs})
}

func pagesPublicationEnv(dir string, extra ...string) []string {
	env := []string{
		"PATH=" + dir + ":" + os.Getenv("PATH"),
		"MOCK_DIR=" + dir,
		"PAGES_ARTIFACT_POLL_INTERVAL=0",
	}
	return append(env, extra...)
}

func TestDogfoodPublicationConcurrencySerializesOnlyTrustedLifecycle(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	workflow := readContractFile(t, root, ".github/workflows/dogfood.yml")
	if count := strings.Count(workflow, "concurrency:"); count != 1 {
		t.Fatalf("dogfood workflow concurrency definitions = %d, want exactly one workflow-level definition", count)
	}
	concurrencyBlock := workflow[strings.Index(workflow, "concurrency:\n"):strings.Index(workflow, "\njobs:\n")]
	requireText(t, "dogfood workflow concurrency", concurrencyBlock,
		"github.event_name == 'workflow_run'",
		"github.event.workflow_run.event == 'push'",
		"github.event.workflow_run.head_branch == 'main'",
		"github.event.workflow_run.conclusion == 'success'",
		"github.event_name == 'schedule'",
		"github.event_name == 'workflow_dispatch'",
		"inputs.lane == 'source'",
		"github.ref == 'refs/heads/main'",
		"'ci-report-pages-publish') ||",
		"format('dogfood-{0}', github.event.workflow_run.id || inputs.run_id || github.run_id)",
		"cancel-in-progress: false",
		"queue: max",
	)
	rejectText(t, "dogfood workflow concurrency", concurrencyBlock, "cancel-in-progress: true", "queue: single")
}

func TestQueuedOlderPublicationCannotDisplaceNewerPublication(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	workflow := readContractFile(t, root, ".github/workflows/dogfood.yml")
	concurrencyBlock := workflow[strings.Index(workflow, "concurrency:\n"):strings.Index(workflow, "\njobs:\n")]
	requireText(t, "dogfood workflow publication queue", concurrencyBlock,
		"'ci-report-pages-publish') ||",
		"format('dogfood-{0}', github.event.workflow_run.id || inputs.run_id || github.run_id)",
		"cancel-in-progress: false",
		"queue: max",
	)
	for _, job := range []string{"publish-pages", "deploy-pages", "source-report"} {
		if strings.Contains(workflowJobBlock(t, workflow, job), "concurrency:") {
			t.Fatalf("%s must inherit workflow-level publication concurrency", job)
		}
	}
	// Queue: max preserves pending runs instead of replacing them. Once a newer
	// trusted publication is latest, both publish and deploy guards must skip an
	// older queued run so it cannot displace newer site state.
	dir := t.TempDir()
	writePagesPublicationGhMock(t, dir)
	writeJSONFixture(t, filepath.Join(dir, "latest-run.json"), map[string]any{
		"workflow_runs": []any{map[string]any{"id": 701, "run_attempt": 1}},
	})
	for _, testCase := range []struct {
		name    string
		source  string
		attempt string
		skip    string
	}{
		{name: "older queued run after newer publication", source: "700", attempt: "1", skip: "true"},
		{name: "newer publication run remains eligible", source: "701", attempt: "1", skip: "false"},
	} {
		outputFile := filepath.Join(dir, testCase.name+".out")
		if err := os.WriteFile(outputFile, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		output, err := runScript(t, root, "pages-publication.sh", pagesPublicationEnv(dir),
			"guard", "o/r", testCase.source, testCase.attempt, "ci.yml", outputFile)
		if err != nil {
			t.Fatalf("%s guard failed: %v\n%s", testCase.name, err, output)
		}
		data, err := os.ReadFile(outputFile)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), "skip_publication="+testCase.skip) {
			t.Fatalf("%s guard output = %q, want skip_publication=%s", testCase.name, data, testCase.skip)
		}
	}
}

func TestPagesPublicationGuardRejectsStaleSourceRuns(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	dir := t.TempDir()
	writePagesPublicationGhMock(t, dir)
	writeJSONFixture(t, filepath.Join(dir, "latest-run.json"), map[string]any{
		"workflow_runs": []any{map[string]any{"id": 700, "run_attempt": 2}},
	})

	cases := []struct {
		name    string
		source  string
		attempt string
		skip    string
	}{
		{name: "latest matching run and attempt", source: "700", attempt: "2", skip: "false"},
		{name: "older source run", source: "699", attempt: "2", skip: "true"},
		{name: "older attempt of same run", source: "700", attempt: "1", skip: "true"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			outputFile := filepath.Join(dir, testCase.name+".out")
			if err := os.WriteFile(outputFile, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			output, err := runScript(t, root, "pages-publication.sh", pagesPublicationEnv(dir),
				"guard", "o/r", testCase.source, testCase.attempt, "ci.yml", outputFile)
			if err != nil {
				t.Fatalf("guard failed: %v\n%s", err, output)
			}
			data, err := os.ReadFile(outputFile)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(data), "skip_publication="+testCase.skip) {
				t.Fatalf("guard output = %q, want skip_publication=%s", data, testCase.skip)
			}
		})
	}

	writeJSONFixture(t, filepath.Join(dir, "latest-run.json"), map[string]any{"workflow_runs": []any{}})
	if _, err := runScript(t, root, "pages-publication.sh", pagesPublicationEnv(dir),
		"guard", "o/r", "700", "2", "ci.yml", filepath.Join(dir, "missing.out")); err == nil {
		t.Fatal("guard without a latest successful trusted main run should fail closed")
	}
}

func TestPagesPublicationArtifactVerificationWaitsForDelayedVisibility(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	dir := t.TempDir()
	writePagesPublicationGhMock(t, dir)
	writePagesArtifactsFixture(t, dir,
		map[string]any{
			"id": 900, "name": "github-pages-1", "expired": false, "size_in_bytes": 100,
			"created_at": "2026-01-01T10:05:00Z", "workflow_run": map[string]any{"id": 500},
		},
		map[string]any{
			"id": 901, "name": "github-pages-2", "expired": false, "size_in_bytes": 123,
			"created_at": "2026-01-01T11:05:00Z", "workflow_run": map[string]any{"id": 500},
		},
	)
	outputFile := filepath.Join(dir, "resolved.out")
	if err := os.WriteFile(outputFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	output, err := runScript(t, root, "pages-publication.sh",
		pagesPublicationEnv(dir, "PAGES_ARTIFACT_POLL_ATTEMPTS=4", "MOCK_ARTIFACT_DELAY=2"),
		"resolve-artifact", "o/r", "500", "2", "publish-pages", "901", "github-pages-2", outputFile)
	if err != nil {
		t.Fatalf("artifact resolution failed: %v\n%s", err, output)
	}
	data, err := os.ReadFile(outputFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"pages_artifact_id=901", "pages_artifact_name=github-pages-2", "pages_artifact_size_bytes=123"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("resolved output = %q, missing %q", data, want)
		}
	}
	calls, err := os.ReadFile(filepath.Join(dir, "artifact-calls"))
	if err != nil {
		t.Fatal(err)
	}
	if string(calls) != "3" {
		t.Fatalf("artifact polling calls = %q, want 3", calls)
	}
}

func TestPagesPublicationArtifactVerificationBoundsVisibilityWait(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	dir := t.TempDir()
	writePagesPublicationGhMock(t, dir)
	writePagesArtifactsFixture(t, dir,
		map[string]any{
			"id": 901, "name": "github-pages-2", "expired": false, "size_in_bytes": 123,
			"created_at": "2026-01-01T11:05:00Z", "workflow_run": map[string]any{"id": 500},
		},
	)
	outputFile := filepath.Join(dir, "bounded.out")
	if err := os.WriteFile(outputFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runScript(t, root, "pages-publication.sh",
		pagesPublicationEnv(dir, "PAGES_ARTIFACT_POLL_ATTEMPTS=3", "MOCK_ARTIFACT_DELAY=5"),
		"resolve-artifact", "o/r", "500", "2", "publish-pages", "901", "github-pages-2", outputFile); err == nil {
		t.Fatal("artifact resolution should fail closed after the bounded wait")
	}
	data, err := os.ReadFile(outputFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "pages_artifact_id=") {
		t.Fatalf("failed resolution must not emit artifact identity: %q", data)
	}
	calls, err := os.ReadFile(filepath.Join(dir, "artifact-calls"))
	if err != nil {
		t.Fatal(err)
	}
	if string(calls) != "3" {
		t.Fatalf("artifact polling calls = %q, want bounded 3", calls)
	}
}

func TestPagesPublicationArtifactVerificationSupportsDeployOnlyRetry(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	dir := t.TempDir()
	writePagesPublicationGhMock(t, dir)
	writePagesJobsFixture(t, dir, 2,
		map[string]any{"name": "deploy", "conclusion": "failure", "run_attempt": 2, "started_at": "2026-01-01T11:00:00Z", "completed_at": "2026-01-01T11:01:00Z"},
	)
	writePagesJobsFixture(t, dir, 1,
		map[string]any{"name": "publish-pages", "conclusion": "success", "run_attempt": 1, "started_at": "2026-01-01T10:00:00Z", "completed_at": "2026-01-01T10:10:00Z"},
	)
	writePagesArtifactsFixture(t, dir,
		map[string]any{
			"id": 800, "name": "github-pages-1", "expired": false, "size_in_bytes": 456,
			"created_at": "2026-01-01T10:05:00Z", "workflow_run": map[string]any{"id": 500},
		},
		map[string]any{
			"id": 799, "name": "github-pages-0", "expired": false, "size_in_bytes": 100,
			"created_at": "2026-01-01T09:05:00Z", "workflow_run": map[string]any{"id": 500},
		},
	)
	outputFile := filepath.Join(dir, "retry.out")
	if err := os.WriteFile(outputFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	output, err := runScript(t, root, "pages-publication.sh", pagesPublicationEnv(dir, "MOCK_ARTIFACT_DELAY=1"),
		"resolve-artifact", "o/r", "500", "2", "publish-pages", "", "", outputFile)
	if err != nil {
		t.Fatalf("deploy-only retry resolution failed: %v\n%s", err, output)
	}
	data, err := os.ReadFile(outputFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "pages_artifact_id=800") || !strings.Contains(string(data), "pages_artifact_name=github-pages-1") {
		t.Fatalf("deploy-only retry selected wrong artifact: %q", data)
	}
}

func TestPagesPublicationArtifactVerificationFailsClosedOnAmbiguityOrMissingIdentity(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	t.Run("ambiguous publish window", func(t *testing.T) {
		dir := t.TempDir()
		writePagesPublicationGhMock(t, dir)
		writePagesJobsFixture(t, dir, 1,
			map[string]any{"name": "publish-pages", "conclusion": "success", "run_attempt": 1, "started_at": "2026-01-01T10:00:00Z", "completed_at": "2026-01-01T10:10:00Z"},
		)
		writePagesArtifactsFixture(t, dir,
			map[string]any{"id": 800, "name": "github-pages-1", "expired": false, "size_in_bytes": 1, "created_at": "2026-01-01T10:05:00Z", "workflow_run": map[string]any{"id": 500}},
			map[string]any{"id": 801, "name": "github-pages-1", "expired": false, "size_in_bytes": 1, "created_at": "2026-01-01T10:06:00Z", "workflow_run": map[string]any{"id": 500}},
		)
		if _, err := runScript(t, root, "pages-publication.sh", pagesPublicationEnv(dir, "PAGES_ARTIFACT_POLL_ATTEMPTS=1"),
			"resolve-artifact", "o/r", "500", "1", "publish-pages", "", "", filepath.Join(dir, "ambiguous.out")); err == nil {
			t.Fatal("ambiguous artifact metadata should fail closed")
		}
	})
	t.Run("expired or wrong run is not accepted", func(t *testing.T) {
		dir := t.TempDir()
		writePagesPublicationGhMock(t, dir)
		writePagesArtifactsFixture(t, dir,
			map[string]any{"id": 901, "name": "github-pages-2", "expired": true, "size_in_bytes": 10, "created_at": "2026-01-01T11:05:00Z", "workflow_run": map[string]any{"id": 500}},
			map[string]any{"id": 902, "name": "github-pages-2", "expired": false, "size_in_bytes": 10, "created_at": "2026-01-01T11:05:00Z", "workflow_run": map[string]any{"id": 999}},
		)
		if _, err := runScript(t, root, "pages-publication.sh", pagesPublicationEnv(dir, "PAGES_ARTIFACT_POLL_ATTEMPTS=2"),
			"resolve-artifact", "o/r", "500", "2", "publish-pages", "902", "github-pages-2", filepath.Join(dir, "wrong-run.out")); err == nil {
			t.Fatal("expired or wrong-run artifact should fail closed")
		}
	})
	t.Run("missing successful publish job", func(t *testing.T) {
		dir := t.TempDir()
		writePagesPublicationGhMock(t, dir)
		writePagesArtifactsFixture(t, dir)
		if _, err := runScript(t, root, "pages-publication.sh", pagesPublicationEnv(dir, "PAGES_ARTIFACT_POLL_ATTEMPTS=2"),
			"resolve-artifact", "o/r", "500", "2", "publish-pages", "", "", filepath.Join(dir, "missing-job.out")); err == nil {
			t.Fatal("deploy-only retry without a successful publish job should fail closed")
		}
	})
}
