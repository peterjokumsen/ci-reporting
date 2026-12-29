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
case "$endpoint" in
  *"/actions/workflows/report.yml/runs"*)
    cat <<'JSON'
{"total_count":1,"workflow_runs":[{"id":500,"run_attempt":2,"event":"push","conclusion":"success","head_branch":"main","path":".github/workflows/report.yml","created_at":"2026-12-29T10:00:00Z","repository":{"full_name":"acme/widgets"},"head_repository":{"full_name":"acme/widgets"},"pull_requests":[]}]}
JSON
    ;;
  *"/actions/runs/500/attempts/2"*)
    cat <<'JSON'
{"id":500,"run_attempt":2,"event":"push","status":"completed","conclusion":"success","head_branch":"main","path":".github/workflows/report.yml","run_started_at":"2026-12-29T10:00:00Z","repository":{"full_name":"acme/widgets"},"head_repository":{"full_name":"acme/widgets"}}
JSON
    ;;
  *"/actions/runs/500/artifacts"*)
    cat <<'JSON'
{"total_count":1,"artifacts":[{"id":900,"name":"snapshot","expired":false,"created_at":"2026-12-29T10:05:00Z"}]}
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
		Status     string `json:"status"`
		RunID      int64  `json:"runId"`
		Attempt    int    `json:"attempt"`
		ArtifactID int64  `json:"artifactId"`
		Reason     string `json:"reason"`
	}
	if err := json.Unmarshal(raw, &selection); err != nil {
		t.Fatal(err)
	}
	if selection.Status != "found" || selection.RunID != 500 || selection.Attempt != 2 ||
		selection.ArtifactID != 900 || selection.Reason != "trusted-snapshot-found" {
		t.Fatalf("snapshot selection = %+v", selection)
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
