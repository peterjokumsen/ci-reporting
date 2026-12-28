package reporting

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeMinimalEvidence(t *testing.T, conclusion string) string {
	t.Helper()
	dir := t.TempDir()
	writeFixtureJSON(t, filepath.Join(dir, "run.json"), map[string]any{
		"id": 42, "run_attempt": 2, "html_url": "https://github.com/acme/widgets/actions/runs/42",
		"event": "schedule", "name": "build", "display_title": "nightly build",
		"status": "completed", "conclusion": conclusion,
		"head_sha": strings.Repeat("a", 40), "head_branch": "main",
		"run_started_at": "2026-12-28T10:00:00Z", "updated_at": "2026-12-28T10:02:00Z",
	})
	writeFixtureJSON(t, filepath.Join(dir, "jobs.json"), map[string]any{"jobs": []any{
		map[string]any{
			"id": 1, "name": "lint", "status": "completed", "conclusion": "success",
			"started_at": "2026-12-28T10:00:00Z", "completed_at": "2026-12-28T10:00:30Z",
			"html_url": "https://github.com/acme/widgets/actions/runs/42/job/1",
		},
		map[string]any{
			"id": 2, "name": "unit-tests", "status": "completed", "conclusion": conclusion,
			"started_at": "2026-12-28T10:00:00Z", "completed_at": "2026-12-28T10:01:00Z",
			"html_url": "https://github.com/acme/widgets/actions/runs/42/job/2",
		},
	}})
	writeFixtureJSON(t, filepath.Join(dir, "checks.json"), map[string]any{"check_runs": []any{}})
	return dir
}

func TestGenericDashboardBasicModeUsesArbitraryJobs(t *testing.T) {
	dir := writeMinimalEvidence(t, "failure")
	output := filepath.Join(t.TempDir(), "dashboard.json")
	report, err := GenerateDashboard(DashboardOptions{
		EvidenceDir: dir, OutputPath: output, Repository: "acme/widgets",
		GeneratedAt: time.Date(2026, 12, 28, 10, 5, 0, 0, time.UTC),
		Extension:   map[string]any{"consumerMetric": map[string]any{"score": 7}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Repository != "acme/widgets" || report.Run.ID != 42 || report.Run.Attempt != 2 || report.Run.Event != "schedule" || report.Run.Conclusion != "failure" {
		t.Fatalf("run provenance = %+v", report.Run)
	}
	if report.Status != "failure" || report.Gate.Status != "failure" || !report.Gate.Authoritative || !report.Gate.Required || len(report.Gate.Results) != 1 || report.Gate.Results[0].Job != "build" {
		t.Fatalf("default gate = %+v status=%s", report.Gate, report.Status)
	}
	if len(report.Checks) != 2 || report.Checks[0].ID != "lint" || report.Checks[1].ID != "unit-tests" || report.Checks[1].Required {
		t.Fatalf("checks = %+v", report.Checks)
	}
	if len(report.Tests) != 0 || report.Coverage.Status != "not-applicable" || report.Sonar.Status != "not-applicable" || report.Visual.Status != "not-applicable" {
		t.Fatalf("optional adapters should be not-applicable: tests=%+v coverage=%+v sonar=%+v visual=%+v", report.Tests, report.Coverage, report.Sonar, report.Visual)
	}
	if report.Nx.Status != "not-applicable" || strings.Contains(*report.Nx.Reason, "Nx is") || strings.Contains(report.Nx.ExecutionReason, "Angular") || strings.Contains(report.Nx.ExecutionReason, "Go") {
		t.Fatalf("generic Nx reason leaked repository assumptions: %+v", report.Nx)
	}
	if len(report.Timings.Jobs) != 2 || report.Timings.CompletedJobSeconds == nil || *report.Timings.CompletedJobSeconds != 90 || report.Timings.ElapsedSeconds == nil || *report.Timings.ElapsedSeconds != 120 {
		t.Fatalf("timings = %+v", report.Timings)
	}
	if len(report.Links) == 0 || report.Links[0].URL != "https://github.com/acme/widgets/actions/runs/42" {
		t.Fatalf("links = %+v", report.Links)
	}
	foundDefaultGate := false
	for _, diagnostic := range report.Diagnostics {
		if diagnostic.Code == "gate-default-run-conclusion" {
			foundDefaultGate = true
		}
	}
	if !foundDefaultGate {
		t.Fatalf("missing default gate diagnostic: %+v", report.Diagnostics)
	}
	raw, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	if _, ok := document["consumerMetric"]; !ok {
		t.Fatalf("extension field missing: %s", raw)
	}
	if !strings.Contains(string(raw), `"id": 42`) || !strings.Contains(string(raw), `"attempt": 2`) {
		t.Fatalf("raw report lost run provenance: %s", raw)
	}
}

func TestGenericDashboardDefaultGateStatuses(t *testing.T) {
	for conclusion, expected := range map[string]string{
		"success": "success", "failure": "failure", "cancelled": "cancelled", "skipped": "skipped", "neutral": "skipped",
	} {
		t.Run(conclusion, func(t *testing.T) {
			dir := writeMinimalEvidence(t, conclusion)
			report, err := GenerateDashboard(DashboardOptions{EvidenceDir: dir, Repository: "acme/widgets"})
			if err != nil {
				t.Fatal(err)
			}
			if report.Status != expected || report.Gate.Status != expected {
				t.Fatalf("status/gate = %s/%s want %s", report.Status, report.Gate.Status, expected)
			}
		})
	}
}

func TestGenericDashboardAggregateGateAndConfiguredAdapters(t *testing.T) {
	dir := writeMinimalEvidence(t, "failure")
	writeFixtureFile(t, filepath.Join(dir, "lcov.info"), "LF:10\nLH:8\nBRF:4\nBRH:2\n")
	writeFixtureJSON(t, filepath.Join(dir, "results.json"), map[string]any{
		"numTotalTests": 3, "numPassedTests": 2, "numFailedTests": 1,
	})
	config := &Config{
		Gate:      &GateConfig{RequiredJobs: []RequiredJob{{ID: "lint"}, {ID: "unit-tests", Label: "Tests"}}},
		Tests:     []TestAdapter{{ID: "unit", Label: "Unit", Platform: "node", Job: "unit-tests", Adapter: AdapterVitestJSON, Path: "results.json"}},
		Coverage:  []CoverageAdapter{{ID: "app", Label: "App", Job: "unit-tests", Adapter: AdapterLCOV, Path: "lcov.info", Source: "coverage/lcov.info", ReportName: "unit"}},
		Links:     []LinkConfig{{Label: "Docs", URL: "https://example.com/docs", Kind: "docs"}},
		Extension: map[string]any{"custom": "value"},
		Producer:  &ProducerConfig{ID: "reporting", Label: "ACME reporting"},
		Visual:    nil,
	}
	output := filepath.Join(t.TempDir(), "dashboard.json")
	report, err := GenerateDashboard(DashboardOptions{EvidenceDir: dir, OutputPath: output, Repository: "acme/widgets", Config: config})
	if err != nil {
		t.Fatal(err)
	}
	if report.Gate.Status != "failure" || len(report.Gate.Results) != 2 || len(report.Gate.FailedJobs) != 1 || report.Gate.FailedJobs[0] != "unit-tests" {
		t.Fatalf("gate results should aggregate job statuses: %+v", report.Gate)
	}
	if report.Tests[0].Status != "failed" || report.Tests[0].Total == nil || *report.Tests[0].Failed != 1 {
		t.Fatalf("tests = %+v", report.Tests)
	}
	if report.Coverage.Status != "available" || report.Coverage.Groups[0].Totals == nil || *report.Coverage.Groups[0].Totals.LinePercent != 80 {
		t.Fatalf("coverage = %+v", report.Coverage)
	}
	if report.Producers[len(report.Producers)-1].Producer != "reporting" {
		t.Fatalf("producer = %+v", report.Producers)
	}
	if len(report.Links) == 0 || report.Links[len(report.Links)-1].Label != "Docs" {
		t.Fatalf("links = %+v", report.Links)
	}
	raw, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"custom": "value"`) {
		t.Fatalf("extension field missing: %s", raw)
	}
	config.Extension = map[string]any{"status": "overridden"}
	if _, err := GenerateDashboard(DashboardOptions{EvidenceDir: dir, OutputPath: output, Repository: "acme/widgets", Config: config}); err == nil {
		t.Fatal("reserved extension field should be rejected")
	}
}

func TestGenericDashboardForkAndCheckAttribution(t *testing.T) {
	dir := writeMinimalEvidence(t, "success")
	writeFixtureJSON(t, filepath.Join(dir, "context.json"), map[string]any{
		"repository": "acme/widgets", "event": "pull_request", "ref": "feat/fork",
		"headSha": strings.Repeat("a", 40), "baseRef": "main", "baseSha": strings.Repeat("b", 40),
		"pullRequest": 12, "headRepository": "fork/widgets", "fork": true,
		"runId": 42, "attempt": 2, "conclusion": "success",
	})
	writeFixtureJSON(t, filepath.Join(dir, "checks.json"), map[string]any{"check_runs": []any{
		map[string]any{"id": 1, "name": "ci-success", "status": "completed", "conclusion": "failure", "head_sha": strings.Repeat("c", 40)},
		map[string]any{"id": 2, "name": "ci-success", "status": "completed", "conclusion": "failure"},
	}})
	config := &Config{Gate: &GateConfig{Job: "ci-success", RequiredJobs: []RequiredJob{{ID: "lint"}}}}
	report, err := GenerateDashboard(DashboardOptions{EvidenceDir: dir, Repository: "acme/widgets", Config: config})
	if err != nil {
		t.Fatal(err)
	}
	if report.Candidate.PullRequest == nil || *report.Candidate.PullRequest != 12 {
		t.Fatalf("fork PR candidate = %+v", report.Candidate)
	}
	foundFork := false
	for _, diagnostic := range report.Diagnostics {
		if diagnostic.Code == "fork-pull-request" {
			foundFork = true
		}
	}
	if !foundFork {
		t.Fatalf("missing fork diagnostic: %+v", report.Diagnostics)
	}
	if report.Gate.Status == "failure" {
		t.Fatalf("mismatched/missing check attribution must not influence gate: %+v", report.Gate)
	}
}

func TestGenericDashboardExplicitGateJobWithoutRequiredJobsRejectedByConfig(t *testing.T) {
	if _, err := NormalizeConfig(Config{Gate: &GateConfig{Job: "ci-success"}}); err == nil {
		t.Fatal("gate job without required jobs should be rejected")
	}
}
