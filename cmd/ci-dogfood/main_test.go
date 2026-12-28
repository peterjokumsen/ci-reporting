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
