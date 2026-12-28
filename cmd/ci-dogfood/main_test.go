package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestRunDashboardCLI(t *testing.T) {
	dir := t.TempDir()
	write := func(relative string, value any) {
		t.Helper()
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, relative)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("evidence/run.json", map[string]any{
		"id": 1, "run_attempt": 1, "html_url": "https://github.com/peterjokumsen/ci-reporting/actions/runs/1",
		"event": "push", "name": "ci", "status": "completed", "conclusion": "success",
		"head_sha": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "head_branch": "main",
		"run_started_at": "2026-12-28T10:00:00Z", "updated_at": "2026-12-28T10:01:00Z",
	})
	write("evidence/jobs.json", map[string]any{"jobs": []any{}})
	output := filepath.Join(dir, "dashboard.json")
	runDashboard([]string{
		"--evidence", filepath.Join(dir, "evidence"),
		"--output", output,
		"--repository", "peterjokumsen/ci-reporting",
		"--generated-at", "2026-12-28T10:02:00Z",
	})
	if _, err := os.Stat(output); err != nil {
		t.Fatalf("dashboard output missing: %v", err)
	}
}

func TestRunVisualCLI(t *testing.T) {
	dir := t.TempDir()
	write := func(relative string, value any) {
		t.Helper()
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, relative)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("baseline.json", map[string]any{"status": "awaiting-baseline", "label": "none (first run)", "reason": "no-prior-baseline"})
	write("expected.json", map[string]any{"expected": []any{
		map[string]any{"platform": "web", "app": "viewer", "device": "desktop", "state": "overview"},
	}})
	screenshot := filepath.Join(dir, "screenshots", "viewer", "desktop", "overview.png")
	if err := os.MkdirAll(filepath.Dir(screenshot), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(screenshot, []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	metadata := filepath.Join(dir, "metadata.json")
	evidence := filepath.Join(dir, "visual-evidence.json")
	runVisual([]string{
		"--baseline-selection", filepath.Join(dir, "baseline.json"),
		"--expected-coverage", filepath.Join(dir, "expected.json"),
		"--screenshots", filepath.Join(dir, "screenshots"),
		"--capture-result", "success",
		"--metadata-output", metadata,
		"--evidence-output", evidence,
	})
	if _, err := os.Stat(metadata); err != nil {
		t.Fatalf("metadata output missing: %v", err)
	}
	if _, err := os.Stat(evidence); err != nil {
		t.Fatalf("visual evidence output missing: %v", err)
	}
}

func TestRunCompareCLI(t *testing.T) {
	dir := t.TempDir()
	results := filepath.Join(dir, "results.json")
	runCompare([]string{
		"--current", filepath.Join(dir, "missing-current"),
		"--baseline", filepath.Join(dir, "missing-baseline"),
		"--output", filepath.Join(dir, "diff"),
		"--results", results,
		"--baseline-label", "test baseline",
	})
	if _, err := os.Stat(results); err != nil {
		t.Fatalf("comparison results missing: %v", err)
	}
}
