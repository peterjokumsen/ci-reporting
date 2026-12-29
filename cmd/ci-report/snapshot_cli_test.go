package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunSnapshotAndAffectedVisualCLI(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeGh := `#!/usr/bin/env bash
set -euo pipefail
endpoint=""
for arg in "$@"; do endpoint="$arg"; done
sha="aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
case "$endpoint" in
  *"/actions/workflows/report.yml/runs"*)
    cat <<JSON
{"total_count":1,"workflow_runs":[{"id":500,"run_attempt":2,"event":"push","conclusion":"success","head_branch":"main","head_sha":"$sha","path":".github/workflows/report.yml","created_at":"2026-12-29T10:00:00Z","repository":{"full_name":"acme/widgets"},"head_repository":{"full_name":"acme/widgets"},"pull_requests":[]}]}
JSON
    ;;
  *"/actions/runs/500/attempts/2/jobs"*)
    cat <<JSON
{"total_count":1,"jobs":[{"id":800,"run_id":500,"run_attempt":2,"head_sha":"$sha","name":"report / report","status":"completed","conclusion":"success","started_at":"2026-12-29T10:02:00Z","completed_at":"2026-12-29T10:06:00Z"}]}
JSON
    ;;
  *"/actions/runs/500/attempts/2"*)
    cat <<JSON
{"id":500,"run_attempt":2,"event":"push","status":"completed","conclusion":"success","head_branch":"main","head_sha":"$sha","path":".github/workflows/report.yml","run_started_at":"2026-12-29T10:00:00Z","repository":{"full_name":"acme/widgets"},"head_repository":{"full_name":"acme/widgets"},"pull_requests":[]}
JSON
    ;;
  *"/actions/runs/500/artifacts"*)
    cat <<JSON
{"total_count":1,"artifacts":[{"id":900,"name":"snapshot","expired":false,"created_at":"2026-12-29T10:05:00Z","workflow_run":{"id":500,"head_sha":"$sha","head_branch":"main"}}]}
JSON
    ;;
  *"/actions/runs/500")
    cat <<JSON
{"id":500,"run_attempt":2,"event":"push","conclusion":"success","head_branch":"main","head_sha":"$sha","path":".github/workflows/report.yml","created_at":"2026-12-29T10:00:00Z","repository":{"full_name":"acme/widgets"},"head_repository":{"full_name":"acme/widgets"},"pull_requests":[]}
JSON
    ;;
  *) echo "unexpected endpoint $endpoint" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(fakeGh), 0o755); err != nil {
		t.Fatal(err)
	}
	oldPath := os.Getenv("PATH")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+oldPath)
	outputPath := filepath.Join(root, "snapshot.json")
	runSnapshot([]string{
		"--repository", "acme/widgets",
		"--current-run-id", "501",
		"--artifact-name", "snapshot",
		"--workflow-path", ".github/workflows/report.yml",
		"--branch", "main",
		"--max-pages", "1",
		"--output", outputPath,
	})
	raw, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	var selection struct {
		Status           string `json:"status"`
		RunID            int64  `json:"runId"`
		Attempt          int    `json:"attempt"`
		HeadSHA          string `json:"headSha"`
		ArtifactID       int64  `json:"artifactId"`
		PublicationJob   string `json:"publicationJob"`
		PublicationJobID int64  `json:"publicationJobId"`
		Reason           string `json:"reason"`
	}
	if err := json.Unmarshal(raw, &selection); err != nil {
		t.Fatal(err)
	}
	if selection.Status != "found" || selection.RunID != 500 || selection.Attempt != 2 ||
		selection.ArtifactID != 900 || selection.HeadSHA != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" ||
		selection.PublicationJob != "report / report" || selection.PublicationJobID != 800 ||
		selection.Reason != "trusted-snapshot-found" {
		t.Fatalf("snapshot selection = %+v", selection)
	}
	// Verify the exact selection immediately before download.
	verifiedPath := filepath.Join(root, "snapshot-verified.json")
	runSnapshot([]string{
		"--repository", "acme/widgets",
		"--current-run-id", "501",
		"--artifact-name", "snapshot",
		"--workflow-path", ".github/workflows/report.yml",
		"--branch", "main",
		"--verify-selection", outputPath,
		"--output", verifiedPath,
	})
	raw, err = os.ReadFile(verifiedPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &selection); err != nil {
		t.Fatal(err)
	}
	if selection.Status != "found" || selection.ArtifactID != 900 || selection.RunID != 500 {
		t.Fatalf("verified snapshot selection = %+v", selection)
	}
	// Explicit trusted run references use the same validation.
	explicitPath := filepath.Join(root, "snapshot-explicit.json")
	runSnapshot([]string{
		"--repository", "acme/widgets",
		"--current-run-id", "501",
		"--run-id", "500",
		"--artifact-name", "snapshot",
		"--workflow-path", ".github/workflows/report.yml",
		"--branch", "main",
		"--output", explicitPath,
	})
	raw, err = os.ReadFile(explicitPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &selection); err != nil {
		t.Fatal(err)
	}
	if selection.Status != "found" || selection.ArtifactID != 900 || selection.RunID != 500 {
		t.Fatalf("explicit snapshot selection = %+v", selection)
	}

	// Visual CLI affected scope and failed capture branches.
	visualDir := filepath.Join(root, "visual")
	if err := os.MkdirAll(filepath.Join(visualDir, "screenshots", "beta", "desktop"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestScreenshot(t, filepath.Join(visualDir, "screenshots", "beta", "desktop", "ready.png"))
	if err := os.WriteFile(filepath.Join(visualDir, "expected.json"), []byte(`{"expected":[{"platform":"web","app":"alpha","device":"desktop","state":"ready","theme":"light"},{"platform":"web","app":"beta","device":"desktop","state":"ready","theme":"light"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(visualDir, "baseline.json"), []byte(`{"status":"awaiting-baseline","label":"none (first run)","reason":"no-prior-baseline"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	metadata := filepath.Join(visualDir, "metadata.json")
	evidence := filepath.Join(visualDir, "evidence.json")
	runVisual([]string{
		"--baseline-selection", filepath.Join(visualDir, "baseline.json"),
		"--expected-coverage", filepath.Join(visualDir, "expected.json"),
		"--screenshots", filepath.Join(visualDir, "screenshots"),
		"--capture-result", "success",
		"--compare-result", "skipped",
		"--metadata-output", metadata,
		"--evidence-output", evidence,
	})
	raw, err = os.ReadFile(metadata)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"scope": "full"`) || !strings.Contains(string(raw), `"beta"`) {
		t.Fatalf("visual metadata = %s", raw)
	}
	runVisual([]string{
		"--baseline-selection", filepath.Join(visualDir, "baseline.json"),
		"--screenshots", filepath.Join(visualDir, "screenshots"),
		"--capture-result", "failure",
		"--compare-result", "skipped",
		"--metadata-output", metadata,
		"--evidence-output", evidence,
	})
	raw, err = os.ReadFile(evidence)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"status": "failed"`) {
		t.Fatalf("failed visual evidence = %s", raw)
	}
}
