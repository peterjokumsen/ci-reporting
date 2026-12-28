package dogfood

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDogfoodWrappers(t *testing.T) {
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
	write("run.json", map[string]any{
		"id": 1, "run_attempt": 1, "html_url": "https://github.com/o/r/actions/runs/1",
		"event": "push", "name": "ci", "status": "completed", "conclusion": "success",
		"head_sha": strings.Repeat("a", 40), "head_branch": "main",
		"run_started_at": "2026-12-28T10:00:00Z", "updated_at": "2026-12-28T10:00:10Z",
	})
	write("jobs.json", map[string]any{"jobs": []any{}})
	report, err := GenerateDashboard(DashboardOptions{
		EvidenceDir: dir, Repository: "o/r",
		GeneratedAt: time.Date(2026, 12, 28, 10, 1, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Repository != "o/r" || report.Status != "success" {
		t.Fatalf("dashboard = %+v", report)
	}

	evidence, _, err := GenerateVisualMetadata(VisualOptions{
		BaselineSelectionPath: filepath.Join(dir, "missing-baseline.json"),
		CaptureResult:         "success",
		EvidenceOutputPath:    filepath.Join(dir, "visual-evidence.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if evidence.Status == "" {
		t.Fatal("visual metadata status is empty")
	}
}
