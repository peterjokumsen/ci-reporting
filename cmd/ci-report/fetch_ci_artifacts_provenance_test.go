package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func fetchJob(id int, name, conclusion string, attempt int, started, completed string) map[string]any {
	return map[string]any{
		"id":           id,
		"name":         name,
		"conclusion":   conclusion,
		"run_attempt":  attempt,
		"started_at":   started,
		"completed_at": completed,
	}
}

func fetchArtifact(id int, name string, runID int, createdAt string, expired bool) map[string]any {
	return map[string]any{
		"id":            id,
		"name":          name,
		"expired":       expired,
		"created_at":    createdAt,
		"size_in_bytes": 100,
		"workflow_run":  map[string]any{"id": runID},
	}
}

func writeFetchJobs(t *testing.T, dir string, runID, attempt int, jobs ...map[string]any) {
	t.Helper()
	writeJSONFixture(t, filepath.Join(dir, "jobs-"+strconv.Itoa(runID)+"-"+strconv.Itoa(attempt)+".json"), []any{
		map[string]any{"jobs": jobs},
	})
}

func writeFetchArtifacts(t *testing.T, dir string, runID int, artifacts ...map[string]any) {
	t.Helper()
	writeJSONFixture(t, filepath.Join(dir, "artifacts-"+strconv.Itoa(runID)+".json"), []any{
		map[string]any{"artifacts": artifacts},
	})
}

func writeFetchGhMock(t *testing.T, dir string) {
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
if [[ "$url" == *"/check-runs"* ]]; then
  if [[ -f "$MOCK_DIR/checks.json" ]]; then cat "$MOCK_DIR/checks.json"; else echo '[{"check_runs":[]}]'; fi
  exit 0
fi
if [[ "$url" =~ /actions/runs/([0-9]+)/attempts/([0-9]+)$ ]]; then
  cat "$MOCK_DIR/run-${BASH_REMATCH[1]}.json"
  exit 0
fi
if [[ "$url" =~ /actions/runs/([0-9]+)/attempts/([0-9]+)/jobs ]]; then
  file="$MOCK_DIR/jobs-${BASH_REMATCH[1]}-${BASH_REMATCH[2]}.json"
  if [[ -f "$file" ]]; then cat "$file"; else echo '[{"jobs":[]}]'; fi
  exit 0
fi
if [[ "$url" =~ /actions/runs/([0-9]+)/artifacts ]]; then
  run="${BASH_REMATCH[1]}"
  if [[ -n "${MOCK_ARTIFACTS_DELAY:-}" ]]; then
    count_file="$MOCK_DIR/artifact-calls"
    count=0
    [[ ! -f "$count_file" ]] || count="$(cat "$count_file")"
    count=$((count + 1))
    printf '%s' "$count" >"$count_file"
    if ((count <= MOCK_ARTIFACTS_DELAY)); then
      if [[ -f "$MOCK_DIR/artifacts-initial-${run}.json" ]]; then
        cat "$MOCK_DIR/artifacts-initial-${run}.json"
      else
        echo '[{"artifacts":[]}]'
      fi
      exit 0
    fi
  fi
  cat "$MOCK_DIR/artifacts-${run}.json"
  exit 0
fi
if [[ "$url" =~ /actions/artifacts/([0-9]+)/zip$ ]]; then
  cat "$MOCK_DIR/zip-${BASH_REMATCH[1]}.zip"
  exit 0
fi
echo "unexpected gh api url: $url" >&2
exit 1
`)
}

func writeFetchRun(t *testing.T, dir string, runID int, attempt int) {
	t.Helper()
	writeJSONFixture(t, filepath.Join(dir, "run-"+strconv.Itoa(runID)+".json"), map[string]any{
		"id": runID, "run_attempt": attempt, "head_sha": strings.Repeat("d", 40),
	})
}

func writeFetchZip(t *testing.T, dir string, artifactID int, files ...string) {
	t.Helper()
	entries := make([]zipFixtureEntry, 0, len(files))
	for _, file := range files {
		content := "payload-" + file
		if file == "ci-report" {
			content = "#!/bin/sh\n"
			entries = append(entries, zipFixtureEntry{name: file, content: content, mode: 0o755})
			continue
		}
		if file == "index.html" {
			content = "<html></html>"
		}
		entries = append(entries, zipFixtureEntry{name: file, content: content})
	}
	writeZipFixture(t, filepath.Join(dir, "zip-"+strconv.Itoa(artifactID)+".zip"), entries)
}

func TestFetchCIArtifactsBindsProducerJobAttemptAndImmutableID(t *testing.T) {
	root := repoRoot(t)
	dir := t.TempDir()
	writeFetchRun(t, dir, 910, 2)
	writeFetchJobs(t, dir, 910, 2,
		fetchJob(1, "build", "success", 2, "2026-01-01T00:00:00Z", "2026-01-01T00:10:00Z"),
		fetchJob(2, "go-test", "success", 2, "2026-01-01T00:00:00Z", "2026-01-01T00:10:00Z"),
		fetchJob(3, "web", "success", 2, "2026-01-01T00:00:00Z", "2026-01-01T00:10:00Z"),
	)
	writeFetchArtifacts(t, dir, 910,
		fetchArtifact(1001, "candidate-tools", 910, "2026-01-01T00:05:00Z", false),
		fetchArtifact(1002, "candidate-viewer", 910, "2026-01-01T00:05:00Z", false),
		fetchArtifact(1003, "go-coverage", 910, "2026-01-01T00:05:00Z", false),
	)
	writeFetchZip(t, dir, 1001, "ci-report")
	writeFetchZip(t, dir, 1002, "index.html")
	writeFetchZip(t, dir, 1003, "coverage.out")
	writeFetchGhMock(t, dir)
	out := filepath.Join(dir, "evidence")
	output, err := runScript(t, root, "fetch-ci-artifacts.sh",
		[]string{"PATH=" + dir + ":" + os.Getenv("PATH"), "MOCK_DIR=" + dir, "ARTIFACT_METADATA_INTERVAL=0"},
		"910", "2", "o/r", out)
	if err != nil {
		t.Fatalf("fetch failed: %v\n%s", err, output)
	}
	for _, file := range []string{"candidate-tools/ci-report", "candidate-viewer/index.html", "coverage.out"} {
		if _, err := os.Stat(filepath.Join(out, file)); err != nil {
			t.Errorf("missing %s: %v\n%s", file, err, output)
		}
	}
	raw, err := os.ReadFile(filepath.Join(out, "artifact-provenance.json"))
	if err != nil {
		t.Fatal(err)
	}
	var provenance struct {
		Artifacts []map[string]any `json:"artifacts"`
	}
	if err := json.Unmarshal(raw, &provenance); err != nil {
		t.Fatal(err)
	}
	ids := map[string]float64{}
	for _, entry := range provenance.Artifacts {
		ids[entry["name"].(string)] = entry["id"].(float64)
		if entry["producerJob"] == nil || entry["producerJobId"] == nil || entry["attempt"].(float64) != 2 {
			t.Fatalf("incomplete provenance entry: %v", entry)
		}
	}
	if ids["candidate-tools"] != 1001 || ids["candidate-viewer"] != 1002 || ids["go-coverage"] != 1003 {
		t.Fatalf("unexpected artifact ids: %v", ids)
	}
}

func TestFetchCIArtifactsFullRerunAndPartialRerunProvenance(t *testing.T) {
	root := repoRoot(t)
	t.Run("full rerun selects current attempt artifacts", func(t *testing.T) {
		dir := t.TempDir()
		writeFetchRun(t, dir, 920, 2)
		writeFetchJobs(t, dir, 920, 2,
			fetchJob(1, "build", "success", 2, "2026-01-01T02:00:00Z", "2026-01-01T02:10:00Z"),
			fetchJob(2, "web", "success", 2, "2026-01-01T02:00:00Z", "2026-01-01T02:10:00Z"),
		)
		writeFetchJobs(t, dir, 920, 1,
			fetchJob(3, "build", "success", 1, "2026-01-01T00:00:00Z", "2026-01-01T00:10:00Z"),
			fetchJob(4, "web", "success", 1, "2026-01-01T00:00:00Z", "2026-01-01T00:10:00Z"),
		)
		writeFetchArtifacts(t, dir, 920,
			fetchArtifact(1101, "candidate-tools", 920, "2026-01-01T00:05:00Z", false),
			fetchArtifact(1102, "candidate-viewer", 920, "2026-01-01T00:05:00Z", false),
			fetchArtifact(1201, "candidate-tools", 920, "2026-01-01T02:05:00Z", false),
			fetchArtifact(1202, "candidate-viewer", 920, "2026-01-01T02:05:00Z", false),
		)
		writeFetchZip(t, dir, 1201, "ci-report")
		writeFetchZip(t, dir, 1202, "index.html")
		writeFetchGhMock(t, dir)
		out := filepath.Join(dir, "evidence")
		output, err := runScript(t, root, "fetch-ci-artifacts.sh",
			[]string{"PATH=" + dir + ":" + os.Getenv("PATH"), "MOCK_DIR=" + dir, "ARTIFACT_METADATA_INTERVAL=0"},
			"920", "2", "o/r", out)
		if err != nil {
			t.Fatalf("fetch failed: %v\n%s", err, output)
		}
		data, _ := os.ReadFile(filepath.Join(out, "artifact-provenance.json"))
		if !strings.Contains(string(data), `"candidate-tools"`) || !strings.Contains(string(data), `"id": 1201`) {
			t.Fatalf("full rerun did not select attempt-2 artifact: %s", data)
		}
		if strings.Contains(string(data), `"id": 1101`) || strings.Contains(string(data), `"id": 1102`) {
			t.Fatalf("full rerun reused attempt-1 artifact: %s", data)
		}
	})

	t.Run("partial rerun reuses verified older producer provenance", func(t *testing.T) {
		dir := t.TempDir()
		writeFetchRun(t, dir, 921, 2)
		writeFetchJobs(t, dir, 921, 2,
			fetchJob(10, "go-test", "success", 2, "2026-01-01T02:00:00Z", "2026-01-01T02:10:00Z"),
		)
		writeFetchJobs(t, dir, 921, 1,
			fetchJob(11, "build", "success", 1, "2026-01-01T00:00:00Z", "2026-01-01T00:10:00Z"),
			fetchJob(12, "go-test", "success", 1, "2026-01-01T00:00:00Z", "2026-01-01T00:10:00Z"),
		)
		writeFetchArtifacts(t, dir, 921,
			fetchArtifact(1301, "candidate-tools", 921, "2026-01-01T00:05:00Z", false),
			fetchArtifact(1302, "go-coverage", 921, "2026-01-01T00:05:00Z", false),
			fetchArtifact(1303, "go-coverage", 921, "2026-01-01T02:05:00Z", false),
		)
		writeFetchZip(t, dir, 1301, "ci-report")
		writeFetchZip(t, dir, 1303, "coverage.out")
		writeFetchGhMock(t, dir)
		out := filepath.Join(dir, "evidence")
		output, err := runScript(t, root, "fetch-ci-artifacts.sh",
			[]string{"PATH=" + dir + ":" + os.Getenv("PATH"), "MOCK_DIR=" + dir, "ARTIFACT_METADATA_INTERVAL=0"},
			"921", "2", "o/r", out)
		if err != nil {
			t.Fatalf("fetch failed: %v\n%s", err, output)
		}
		data, _ := os.ReadFile(filepath.Join(out, "artifact-provenance.json"))
		if !strings.Contains(string(data), `"name": "candidate-tools"`) || !strings.Contains(string(data), `"attempt": 1`) || !strings.Contains(string(data), `"id": 1301`) {
			t.Fatalf("partial rerun did not bind older verified candidate artifact: %s", data)
		}
		if !strings.Contains(string(data), `"name": "go-coverage"`) || !strings.Contains(string(data), `"attempt": 2`) || !strings.Contains(string(data), `"id": 1303`) {
			t.Fatalf("partial rerun did not bind current go coverage artifact: %s", data)
		}
		if strings.Contains(string(data), `"id": 1302`) {
			t.Fatalf("partial rerun misattributed old go coverage artifact: %s", data)
		}
	})
}

func TestFetchCIArtifactsDelayedVisibilityPaginationAndFailClosed(t *testing.T) {
	root := repoRoot(t)
	t.Run("delayed artifact metadata is retried with immutable id binding", func(t *testing.T) {
		dir := t.TempDir()
		writeFetchRun(t, dir, 930, 2)
		writeFetchJobs(t, dir, 930, 2,
			fetchJob(20, "build", "success", 2, "2026-01-01T00:00:00Z", "2026-01-01T00:10:00Z"),
		)
		writeJSONFixture(t, filepath.Join(dir, "artifacts-initial-930.json"), []any{
			map[string]any{"artifacts": []any{}},
		})
		writeFetchArtifacts(t, dir, 930,
			fetchArtifact(1401, "candidate-tools", 930, "2026-01-01T00:05:00Z", false),
		)
		writeFetchZip(t, dir, 1401, "ci-report")
		writeFetchGhMock(t, dir)
		out := filepath.Join(dir, "evidence")
		output, err := runScript(t, root, "fetch-ci-artifacts.sh",
			[]string{
				"PATH=" + dir + ":" + os.Getenv("PATH"),
				"MOCK_DIR=" + dir,
				"ARTIFACT_METADATA_ATTEMPTS=3",
				"ARTIFACT_METADATA_INTERVAL=0",
				"MOCK_ARTIFACTS_DELAY=1",
			},
			"930", "2", "o/r", out)
		if err != nil {
			t.Fatalf("delayed metadata fetch failed: %v\n%s", err, output)
		}
		if _, err := os.Stat(filepath.Join(out, "candidate-tools", "ci-report")); err != nil {
			t.Fatalf("delayed artifact not downloaded: %v\n%s", err, output)
		}
		calls, _ := os.ReadFile(filepath.Join(dir, "artifact-calls"))
		callCount, err := strconv.Atoi(string(calls))
		if err != nil || callCount < 2 {
			t.Fatalf("expected retry after delayed metadata, calls=%q err=%v", calls, err)
		}
	})

	t.Run("paginated artifact metadata is flattened", func(t *testing.T) {
		dir := t.TempDir()
		writeFetchRun(t, dir, 931, 1)
		writeFetchJobs(t, dir, 931, 1,
			fetchJob(30, "build", "success", 1, "2026-01-01T00:00:00Z", "2026-01-01T00:10:00Z"),
		)
		writeJSONFixture(t, filepath.Join(dir, "artifacts-931.json"), []any{
			map[string]any{"artifacts": []any{map[string]any{"id": 1, "name": "unrelated", "expired": false, "created_at": "2026-01-01T00:01:00Z", "size_in_bytes": 1, "workflow_run": map[string]any{"id": 931}}}},
			map[string]any{"artifacts": []any{fetchArtifact(1501, "candidate-tools", 931, "2026-01-01T00:05:00Z", false)}},
		})
		writeFetchZip(t, dir, 1501, "ci-report")
		writeFetchGhMock(t, dir)
		out := filepath.Join(dir, "evidence")
		output, err := runScript(t, root, "fetch-ci-artifacts.sh",
			[]string{"PATH=" + dir + ":" + os.Getenv("PATH"), "MOCK_DIR=" + dir, "ARTIFACT_METADATA_INTERVAL=0"},
			"931", "1", "o/r", out)
		if err != nil {
			t.Fatalf("paginated fetch failed: %v\n%s", err, output)
		}
		if _, err := os.Stat(filepath.Join(out, "candidate-tools", "ci-report")); err != nil {
			t.Fatalf("artifact from second page not downloaded: %v\n%s", err, output)
		}
	})

	t.Run("duplicate expired missing and mismatched artifacts fail closed", func(t *testing.T) {
		cases := []struct {
			name      string
			artifacts []map[string]any
			want      string
		}{
			{
				name: "duplicate active window artifacts",
				artifacts: []map[string]any{
					fetchArtifact(1601, "candidate-tools", 940, "2026-01-01T00:05:00Z", false),
					fetchArtifact(1602, "candidate-tools", 940, "2026-01-01T00:06:00Z", false),
				},
				want: "multiple active candidate-tools artifacts",
			},
			{
				name: "expired artifact",
				artifacts: []map[string]any{
					fetchArtifact(1603, "candidate-tools", 940, "2026-01-01T00:05:00Z", true),
				},
				want: "is expired",
			},
			{
				name: "missing producer artifact",
				artifacts: []map[string]any{
					fetchArtifact(1604, "other-artifact", 940, "2026-01-01T00:05:00Z", false),
				},
				want: "not yet visible",
			},
			{
				name: "wrong attempt artifact",
				artifacts: []map[string]any{
					fetchArtifact(1606, "candidate-tools", 940, "2026-01-01T02:05:00Z", false),
				},
				want: "not yet visible",
			},
			{
				name: "mismatched workflow run artifact",
				artifacts: []map[string]any{
					fetchArtifact(1605, "candidate-tools", 999, "2026-01-01T00:05:00Z", false),
				},
				want: "does not match source run",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				writeFetchRun(t, dir, 940, 1)
				writeFetchJobs(t, dir, 940, 1,
					fetchJob(40, "build", "success", 1, "2026-01-01T00:00:00Z", "2026-01-01T00:10:00Z"),
				)
				writeFetchArtifacts(t, dir, 940, tc.artifacts...)
				writeFetchGhMock(t, dir)
				out := filepath.Join(dir, "evidence")
				output, err := runScript(t, root, "fetch-ci-artifacts.sh",
					[]string{
						"PATH=" + dir + ":" + os.Getenv("PATH"),
						"MOCK_DIR=" + dir,
						"ARTIFACT_METADATA_ATTEMPTS=1",
						"ARTIFACT_METADATA_INTERVAL=0",
					},
					"940", "1", "o/r", out)
				if err != nil {
					t.Fatalf("fetch should tolerate unavailable optional artifact: %v\n%s", err, output)
				}
				if _, err := os.Stat(filepath.Join(out, "candidate-tools")); !os.IsNotExist(err) {
					t.Fatalf("failed artifact should not be downloaded: %v\n%s", err, output)
				}
				if !strings.Contains(output, tc.want) {
					t.Fatalf("output missing fail-closed reason %q:\n%s", tc.want, output)
				}
			})
		}
		t.Run("missing producer job", func(t *testing.T) {
			dir := t.TempDir()
			writeFetchRun(t, dir, 941, 1)
			writeFetchJobs(t, dir, 941, 1,
				fetchJob(41, "go-test", "success", 1, "2026-01-01T00:00:00Z", "2026-01-01T00:10:00Z"),
			)
			writeFetchArtifacts(t, dir, 941,
				fetchArtifact(1607, "candidate-tools", 941, "2026-01-01T00:05:00Z", false),
			)
			writeFetchGhMock(t, dir)
			out := filepath.Join(dir, "evidence")
			output, err := runScript(t, root, "fetch-ci-artifacts.sh",
				[]string{
					"PATH=" + dir + ":" + os.Getenv("PATH"),
					"MOCK_DIR=" + dir,
					"ARTIFACT_METADATA_ATTEMPTS=1",
					"ARTIFACT_METADATA_INTERVAL=0",
				},
				"941", "1", "o/r", out)
			if err != nil {
				t.Fatalf("fetch should tolerate unavailable optional artifact: %v\n%s", err, output)
			}
			if _, err := os.Stat(filepath.Join(out, "candidate-tools")); !os.IsNotExist(err) {
				t.Fatalf("artifact without producer job should not be downloaded: %v\n%s", err, output)
			}
			if !strings.Contains(output, "no successful build producer job") {
				t.Fatalf("output missing missing-producer reason:\n%s", output)
			}
		})
	})
}
