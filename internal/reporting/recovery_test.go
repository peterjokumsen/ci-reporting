package reporting

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPartialEvidenceProducesTruthfulRecoverableReport(t *testing.T) {
	dir := t.TempDir()
	writeFixtureJSON(t, filepath.Join(dir, "run.json"), map[string]any{
		"id": 800, "run_attempt": 2,
		"html_url": "https://github.com/acme/widgets/actions/runs/800",
		"event":    "push", "name": "ci", "status": "completed", "conclusion": "failure",
		"head_sha": strings.Repeat("f", 40), "head_branch": "main",
		"run_started_at": "2026-12-28T10:00:00Z", "updated_at": "2026-12-28T10:03:00Z",
	})
	writeFixtureJSON(t, filepath.Join(dir, "jobs.json"), map[string]any{"jobs": []any{
		map[string]any{"id": 1, "name": "build", "status": "completed", "conclusion": "failure", "started_at": "2026-12-28T10:00:00Z", "completed_at": "2026-12-28T10:01:00Z"},
		map[string]any{"id": 2, "name": "web", "status": "completed", "conclusion": "success", "started_at": "2026-12-28T10:00:00Z", "completed_at": "2026-12-28T10:01:30Z"},
		map[string]any{"id": 3, "name": "e2e", "status": "completed", "conclusion": "skipped"},
	}})
	writeFixtureFile(t, filepath.Join(dir, "web-test.json"), "{not-json")
	writeFixtureFile(t, filepath.Join(dir, "lcov.info"), "{\"not\":\"lcov\"}\n")
	writeFixtureJSON(t, filepath.Join(dir, "artifact-status.json"), map[string]any{"artifacts": []any{
		map[string]any{"name": "optional-report", "status": "expired"},
	}})
	config, err := NormalizeConfig(Config{
		Tests: []TestAdapter{{
			ID: "web-tests", Label: "Web tests", Platform: "node", Job: "web",
			Adapter: AdapterVitestJSON, Path: "web-test.json",
		}},
		Coverage: []CoverageAdapter{{
			ID: "web", Label: "Web coverage", Job: "web", Adapter: AdapterLCOV, Path: "lcov.info",
		}},
		Visual: &VisualConfig{Job: "e2e", ArtifactName: "screenshots", Workflows: []string{"ci.yml"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	report, err := GenerateDashboard(DashboardOptions{
		EvidenceDir: dir, Repository: "acme/widgets", Config: &config,
		GeneratedAt: time.Date(2026, 12, 28, 10, 4, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != "failure" || report.ReportingStatus != "partial" {
		t.Fatalf("states = status:%s reporting:%s", report.Status, report.ReportingStatus)
	}
	if report.Gate.Status != "failure" || report.Run.Attempt != 2 {
		t.Fatalf("gate/attempt = %+v / %d", report.Gate, report.Run.Attempt)
	}
	if report.Visual.Capture.Status != "not-run" || report.Visual.Comparison.Status != "not-run" {
		t.Fatalf("skipped visual evidence = %+v", report.Visual)
	}
	if len(report.Tests) != 1 || report.Tests[0].Status != "unavailable" || report.Tests[0].Total != nil ||
		report.Tests[0].Failed != nil || report.Tests[0].Passed != nil {
		t.Fatalf("malformed tests must not fabricate counts: %+v", report.Tests)
	}
	if report.Coverage.Status != "unavailable" || len(report.Coverage.Groups) != 1 ||
		report.Coverage.Groups[0].Status != "unavailable" || report.Coverage.Groups[0].Totals != nil {
		t.Fatalf("malformed coverage must not fabricate totals: %+v", report.Coverage)
	}
	codes := map[string]Diagnostic{}
	for _, diagnostic := range report.Diagnostics {
		codes[diagnostic.Code] = diagnostic
	}
	for _, code := range []string{
		"invalid-web-tests-test-results", "invalid-web-coverage",
		"visual-capture-not-run", "visual-comparison-not-run", "run-retry",
	} {
		if _, ok := codes[code]; !ok {
			t.Errorf("missing diagnostic %s: %+v", code, report.Diagnostics)
		}
	}
	if diag := codes["invalid-web-tests-test-results"]; !strings.Contains(diag.Message, "could not be parsed") {
		t.Fatalf("malformed test diagnostic = %+v", diag)
	}
}
