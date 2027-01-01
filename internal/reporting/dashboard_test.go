package reporting

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFixtureJSON(t *testing.T, path string, value any) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeFixtureFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

type fixture struct {
	t   *testing.T
	dir string
}

func newFixture(t *testing.T, conclusion string) *fixture {
	t.Helper()
	f := &fixture{t: t, dir: t.TempDir()}
	writeFixtureJSON(t, filepath.Join(f.dir, "run.json"), map[string]any{
		"id": 500, "run_attempt": 1, "html_url": "https://github.com/peterjokumsen/ci-reporting/actions/runs/500",
		"event": "pull_request", "name": "ci", "display_title": "feat: dogfood",
		"status": "completed", "conclusion": conclusion,
		"head_sha": strings.Repeat("a", 40), "head_branch": "feat/59-dogfood",
		"run_started_at": "2026-12-28T10:00:00Z", "updated_at": "2026-12-28T10:03:20Z",
		"pull_requests": []any{map[string]any{
			"number": 61,
			"head":   map[string]any{"ref": "feat/59-dogfood", "sha": strings.Repeat("a", 40)},
			"base":   map[string]any{"ref": "main", "sha": strings.Repeat("b", 40)},
		}},
	})
	writeFixtureJSON(t, filepath.Join(f.dir, "context.json"), map[string]any{
		"repository": "peterjokumsen/ci-reporting", "event": "pull_request",
		"ref": "feat/59-dogfood", "headSha": strings.Repeat("a", 40),
		"baseRef": "main", "baseSha": strings.Repeat("b", 40), "pullRequest": 61,
		"workflow": "ci", "runId": 500, "attempt": 1,
		"runUrl":     "https://github.com/peterjokumsen/ci-reporting/actions/runs/500",
		"conclusion": conclusion, "lane": "source",
	})
	f.jobs(conclusion)
	f.checks(conclusion, 900)
	return f
}

func (f *fixture) jobs(conclusion string) {
	status := func(name string, id int64) map[string]any {
		return map[string]any{
			"id": id, "run_id": 500, "run_attempt": 1, "name": name, "status": "completed",
			"conclusion": conclusion,
			"started_at": "2026-12-28T10:00:00Z", "completed_at": "2026-12-28T10:00:30Z",
			"html_url": "https://github.com/peterjokumsen/ci-reporting/actions/runs/500/job/" + name,
		}
	}
	writeFixtureJSON(f.t, filepath.Join(f.dir, "jobs.json"), map[string]any{
		"jobs": []any{
			status("build", 101), status("go-format", 102), status("go-test", 107), status("release-validation", 109), status("web", 103), status("web-test", 108),
			status("sonar", 104), status("e2e", 105), status("ci-success", 106),
		},
	})
}

func (f *fixture) checks(conclusion string, jobID int64) {
	writeFixtureJSON(f.t, filepath.Join(f.dir, "checks.json"), map[string]any{
		"check_runs": []any{
			map[string]any{
				"id": 7001, "name": "ci-success", "status": "completed", "conclusion": conclusion,
				"head_sha":    strings.Repeat("a", 40),
				"details_url": "https://github.com/peterjokumsen/ci-reporting/actions/runs/500/job/106",
			},
			map[string]any{
				"id": 7000, "name": "ci-success", "status": "completed", "conclusion": "failure",
				"head_sha":    strings.Repeat("a", 40),
				"details_url": "https://github.com/peterjokumsen/ci-reporting/actions/runs/500/job/900",
			},
		},
	})
	_ = jobID
}

func (f *fixture) allSuccessEvidence() {
	t := f.t
	writeFixtureFile(t, filepath.Join(f.dir, "go-test.json"), strings.Join([]string{
		`{"Time":"2026-12-28T10:00:01Z","Action":"run","Package":"example/a","Test":"TestOne"}`,
		`{"Time":"2026-12-28T10:00:01Z","Action":"pass","Package":"example/a","Test":"TestOne"}`,
		`{"Time":"2026-12-28T10:00:02Z","Action":"run","Package":"example/a","Test":"TestTwo"}`,
		`{"Time":"2026-12-28T10:00:02Z","Action":"skip","Package":"example/a","Test":"TestTwo"}`,
		`{"Time":"2026-12-28T10:00:02Z","Action":"pass","Package":"example/a"}`,
	}, "\n"))
	writeFixtureJSON(t, filepath.Join(f.dir, "web-test.json"), map[string]any{
		"numTotalTests": 179, "numPassedTests": 178, "numFailedTests": 0, "numPendingTests": 1, "numTodoTests": 0,
	})
	writeFixtureJSON(t, filepath.Join(f.dir, "e2e-results.json"), map[string]any{
		"stats": map[string]any{"expected": 2, "unexpected": 0, "flaky": 0, "skipped": 0},
		"suites": []any{map[string]any{
			"title": "pipeline",
			"specs": []any{
				map[string]any{"title": "renders", "tests": []any{map[string]any{"results": []any{map[string]any{"status": "passed"}}}}},
				map[string]any{"title": "captures", "tests": []any{map[string]any{"results": []any{map[string]any{"status": "passed"}}}}},
			},
		}},
	})
	writeFixtureFile(t, filepath.Join(f.dir, "coverage.out"), "mode: atomic\nexample/a/a.go:1.1,2.1 4 1\nexample/a/a.go:3.1,4.1 6 0\n")
	writeFixtureFile(t, filepath.Join(f.dir, "lcov.info"), "SF:a.ts\nLF:100\nLH:85\nBRF:20\nBRH:15\nend_of_record\n")
	writeFixtureJSON(t, filepath.Join(f.dir, "sonar-gate.json"), map[string]any{
		"projectStatus": map[string]any{"status": "OK"},
	})
	writeFixtureJSON(t, filepath.Join(f.dir, "sonar-analyses.json"), map[string]any{
		"analyses": []any{map[string]any{"key": "analysis-123", "revision": strings.Repeat("a", 40)}},
	})
	writeFixtureJSON(t, filepath.Join(f.dir, "sonar-pull-requests.json"), map[string]any{
		"pullRequests": []any{map[string]any{
			"key": "61", "status": map[string]any{"qualityGateStatus": "OK"},
			"commit": map[string]any{"sha": strings.Repeat("a", 40)},
		}},
	})
	writeFixtureJSON(t, filepath.Join(f.dir, "manifest.json"), map[string]any{
		"schemaVersion": 1, "generatedAt": "2026-12-28T10:03:00Z",
		"baseline": map[string]any{
			"label": "ci.yml run #400",
			"run": map[string]any{
				"runId": 400, "attempt": 2, "runUrl": "https://github.com/peterjokumsen/ci-reporting/actions/runs/400",
				"commit": strings.Repeat("c", 40), "branch": "main", "status": "succeeded", "scope": "full",
				"capturedAt": "2026-12-27T10:00:00Z",
			},
		},
		"current":    map[string]any{"runId": 500, "commit": strings.Repeat("a", 40), "branch": "feat/59-dogfood", "pullRequest": 61, "status": "succeeded", "scope": "full"},
		"capture":    map[string]any{"status": "succeeded", "scope": "full", "complete": true},
		"comparison": map[string]any{"status": "compared", "complete": true},
		"summary":    map[string]any{"changed": 1, "new": 0, "removed": 0, "unchanged": 3, "total": 4},
		"entries":    []any{},
	})
}

func TestGenerateDashboardFromRealEvidence(t *testing.T) {
	f := newFixture(t, "success")
	f.allSuccessEvidence()
	output := filepath.Join(t.TempDir(), "dashboard.json")
	report, err := generateRichDashboard(t, DashboardOptions{
		EvidenceDir: f.dir, OutputPath: output, Repository: "peterjokumsen/ci-reporting",
		GeneratedAt: time.Date(2026, 12, 28, 10, 4, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.SchemaVersion != 1 || report.Kind != DashboardKind || report.GeneratedAt != "2026-12-28T10:04:00Z" {
		t.Fatalf("unexpected identity: %+v", report)
	}
	if report.Status != "success" || report.ReportingStatus != "complete" {
		t.Fatalf("status/reporting = %s/%s", report.Status, report.ReportingStatus)
	}
	if report.NoAffected != nil {
		t.Fatal("noAffected must remain null without Nx data")
	}
	if report.Run.ID != 500 || report.Run.Attempt != 1 || report.Run.Event != "pull_request" || report.Run.Workflow != "ci" || report.Run.Title != "feat: dogfood" {
		t.Fatalf("run = %+v", report.Run)
	}
	if report.Run.URL != "https://github.com/peterjokumsen/ci-reporting/actions/runs/500" || report.Run.ElapsedSeconds == nil || *report.Run.ElapsedSeconds != 200 {
		t.Fatalf("run timing/url fields invalid: %+v", report.Run)
	}
	if report.Candidate.SHA != strings.Repeat("a", 40) || report.Candidate.Ref != "feat/59-dogfood" {
		t.Fatalf("candidate identity fields missing: %+v", report.Candidate)
	}
	if report.Candidate.PullRequest == nil || *report.Candidate.PullRequest != 61 || report.Candidate.BaseRef != "main" || report.Candidate.BaseSHA != strings.Repeat("b", 40) {
		t.Fatalf("candidate = %+v", report.Candidate)
	}
	if report.Gate.Status != "success" || !report.Gate.Authoritative || !report.Gate.Required || len(report.Gate.FailedJobs) != 0 || len(report.Gate.Results) != 9 {
		t.Fatalf("gate = %+v", report.Gate)
	}
	if len(report.Checks) != 9 || report.Checks[0].Status != "success" || report.Checks[0].DurationSeconds == nil || *report.Checks[0].DurationSeconds != 30 {
		t.Fatalf("checks = %+v", report.Checks)
	}
	if report.Nx.Status != "not-applicable" || report.Nx.Aggregate.Total != nil || len(report.Nx.Invocations) != 0 {
		t.Fatalf("Nx should be explicitly not-applicable without fake counts: %+v", report.Nx)
	}
	if len(report.Tests) != 3 {
		t.Fatalf("tests = %+v", report.Tests)
	}
	if report.Tests[0].Total == nil || *report.Tests[0].Total != 2 || *report.Tests[0].Passed != 1 || *report.Tests[0].Skipped != 1 || *report.Tests[0].Failed != 0 || report.Tests[0].Status != "passed" {
		t.Fatalf("go tests = %+v", report.Tests[0])
	}
	if report.Tests[1].Total == nil || *report.Tests[1].Total != 179 || *report.Tests[1].Passed != 178 || *report.Tests[1].Skipped != 1 || report.Tests[1].Status != "passed" {
		t.Fatalf("web tests = %+v", report.Tests[1])
	}
	if report.Tests[2].Total == nil || *report.Tests[2].Total != 2 || *report.Tests[2].Passed != 2 || report.Tests[2].Status != "passed" {
		t.Fatalf("e2e tests = %+v", report.Tests[2])
	}
	if report.Coverage.Status != "available" || len(report.Coverage.Groups) != 2 {
		t.Fatalf("coverage = %+v", report.Coverage)
	}
	goGroup := report.Coverage.Groups[0]
	if goGroup.Status != "available" || goGroup.Totals == nil || *goGroup.Totals.LinePercent != 40 || goGroup.Totals.BranchPercent != nil || *goGroup.Totals.LinesCovered != 4 || *goGroup.Totals.LinesTotal != 10 {
		t.Fatalf("go coverage = %+v", goGroup)
	}
	webGroup := report.Coverage.Groups[1]
	if webGroup.Status != "available" || webGroup.Totals == nil || *webGroup.Totals.LinePercent != 85 || *webGroup.Totals.BranchPercent != 75 || *webGroup.Totals.BranchesTotal != 20 {
		t.Fatalf("web coverage = %+v", webGroup)
	}
	if report.Sonar.Status != "available" || report.Sonar.GateStatus != "passed" || report.Sonar.AnalysisID != "analysis-123" || !strings.Contains(report.Sonar.DashboardURL, "pullRequest=61") {
		t.Fatalf("sonar = %+v", report.Sonar)
	}
	if report.Visual.Status != "compared" || report.Visual.Baseline.Status != "valid" || report.Visual.Baseline.Provenance == nil || *report.Visual.Baseline.Provenance.RunID != 400 || report.Visual.Baseline.Provenance.Attempt == nil || *report.Visual.Baseline.Provenance.Attempt != 2 {
		t.Fatalf("visual = %+v", report.Visual)
	}
	if report.Visual.Capture.Complete == nil || !*report.Visual.Capture.Complete || report.Visual.Comparison.Comparable == nil || !*report.Visual.Comparison.Comparable {
		t.Fatalf("visual completeness = %+v", report.Visual)
	}
	if report.Visual.Counts == nil || report.Visual.Counts.Changed != 1 || report.Visual.Counts.Unchanged != 3 || report.Visual.Comparison.Counts == nil {
		t.Fatalf("visual counts = %+v", report.Visual)
	}
	if report.Timings.Status != "available" || report.Timings.ElapsedSeconds == nil || *report.Timings.ElapsedSeconds != 200 || report.Timings.CompletedJobSeconds == nil || *report.Timings.CompletedJobSeconds != 270 || len(report.Timings.Jobs) != 9 {
		t.Fatalf("timings = %+v", report.Timings)
	}
	if len(report.Diagnostics) == 0 || report.Diagnostics[0].Code != "reporting-lane" {
		t.Fatalf("diagnostics = %+v", report.Diagnostics)
	}
	if len(report.Links) == 0 || report.Links[0].URL != "https://github.com/peterjokumsen/ci-reporting/actions/runs/500" {
		t.Fatalf("links = %+v", report.Links)
	}
	if len(report.Producers) == 0 || report.Producers[len(report.Producers)-1].Producer != "dogfood-report" {
		t.Fatalf("producers = %+v", report.Producers)
	}
	raw, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	var persisted map[string]any
	if err := json.Unmarshal(raw, &persisted); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"schemaVersion", "kind", "generatedAt", "repository", "status", "reportingStatus", "noAffected", "run", "candidate", "scope", "gate", "checks", "nx", "tests", "coverage", "sonar", "visual", "timings", "diagnostics", "links", "producers"} {
		if _, ok := persisted[key]; !ok {
			t.Errorf("dashboard.json missing %s", key)
		}
	}
	requireJSONKeys(t, persisted, "run", "id", "attempt", "url", "event", "workflow", "status", "conclusion", "title", "elapsedSeconds")
	runObject := objectAt(t, persisted, "run")
	if _, exists := runObject["run_attempt"]; exists {
		t.Fatal("dashboard run must use attempt, not raw run_attempt")
	}
	if _, exists := runObject["html_url"]; exists {
		t.Fatal("dashboard run must use url, not raw html_url")
	}
	requireJSONKeys(t, persisted, "candidate", "sha", "ref", "baseRef", "baseSha", "pullRequest")
	requireJSONKeys(t, persisted, "gate", "status", "authoritative", "required", "failedJobs", "results")
	requireJSONKeys(t, persisted, "visual", "status", "scope", "reason", "baseline", "capture", "comparison", "counts")
	requireJSONKeys(t, persisted, "sonar", "status", "gateStatus", "analysisId", "projectKey", "reason", "dashboardUrl")
	requireJSONKeys(t, persisted, "timings", "status", "elapsedSeconds", "completedJobSeconds", "reason", "jobs")
	requireJSONKeys(t, persisted, "coverage", "status", "reason", "groups")
	requireJSONKeys(t, persisted, "nx", "status", "reason", "executionMode", "executionReason", "cloud", "aggregate", "invocations", "slowestTasks", "failedTasks", "byProject", "byTarget", "timeline", "criticalPath", "resourceUsage", "workers", "credits")
}

func objectAt(t *testing.T, document map[string]any, key string) map[string]any {
	t.Helper()
	value, ok := document[key].(map[string]any)
	if !ok {
		t.Fatalf("%s must be a JSON object, got %T", key, document[key])
	}
	return value
}

func requireJSONKeys(t *testing.T, document map[string]any, key string, keys ...string) {
	t.Helper()
	object := objectAt(t, document, key)
	for _, required := range keys {
		if _, ok := object[required]; !ok {
			t.Errorf("%s missing required key %s", key, required)
		}
	}
}

func TestGenerateDashboardFailedAndPartialCI(t *testing.T) {
	f := newFixture(t, "failure")
	writeFixtureJSON(t, filepath.Join(f.dir, "jobs.json"), map[string]any{"jobs": []any{
		map[string]any{"id": 101, "name": "build", "status": "completed", "conclusion": "failure", "started_at": "2026-12-28T10:00:00Z", "completed_at": "2026-12-28T10:00:40Z", "html_url": "https://github.com/peterjokumsen/ci-reporting/actions/runs/500/job/101"},
		map[string]any{"id": 102, "name": "go-format", "status": "completed", "conclusion": "success", "started_at": "2026-12-28T10:00:00Z", "completed_at": "2026-12-28T10:00:10Z"},
		map[string]any{"id": 107, "name": "go-test", "status": "completed", "conclusion": "failure"},
		map[string]any{"id": 103, "name": "web", "status": "completed", "conclusion": "skipped"},
		map[string]any{"id": 108, "name": "web-test", "status": "completed", "conclusion": "skipped"},
		map[string]any{"id": 104, "name": "sonar", "status": "completed", "conclusion": "skipped"},
		map[string]any{"id": 105, "name": "e2e", "status": "completed", "conclusion": "failure", "started_at": "2026-12-28T10:00:00Z", "completed_at": "2026-12-28T10:01:00Z"},
		map[string]any{"id": 106, "name": "ci-success", "status": "completed", "conclusion": "failure", "started_at": "2026-12-28T10:01:00Z", "completed_at": "2026-12-28T10:01:05Z"},
	}})
	f.checks("failure", 106)
	writeFixtureFile(t, filepath.Join(f.dir, "go-test.json"), strings.Join([]string{
		`{"Action":"run","Package":"example/a","Test":"TestPassed"}`,
		`{"Action":"pass","Package":"example/a","Test":"TestPassed"}`,
		`{"Action":"run","Package":"example/a","Test":"TestFailed"}`,
		`{"Action":"fail","Package":"example/a","Test":"TestFailed"}`,
		`{"Action":"fail","Package":"example/a"}`,
	}, "\n"))
	report, err := generateRichDashboard(t, DashboardOptions{
		EvidenceDir: f.dir, Repository: "peterjokumsen/ci-reporting",
		GeneratedAt: time.Date(2026, 12, 28, 10, 4, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != "failure" || report.ReportingStatus != "partial" {
		t.Fatalf("status = %s reporting = %s", report.Status, report.ReportingStatus)
	}
	if report.Gate.Status != "failure" || len(report.Gate.FailedJobs) != 4 {
		t.Fatalf("gate = %+v", report.Gate)
	}
	if report.Tests[0].Status != "failed" || report.Tests[0].Total == nil || *report.Tests[0].Total != 2 || *report.Tests[0].Failed != 1 || *report.Tests[0].Passed != 1 {
		t.Fatalf("go tests = %+v", report.Tests[0])
	}
	if report.Tests[1].Status != "skipped" || report.Tests[1].Total != nil {
		t.Fatalf("web tests must not invent counts when skipped: %+v", report.Tests[1])
	}
	if report.Tests[2].Status != "failed" || report.Tests[2].Total != nil {
		t.Fatalf("e2e tests should report failure without fabricated zero counts: %+v", report.Tests[2])
	}
	if report.Coverage.Status != "unavailable" {
		t.Fatalf("coverage = %+v", report.Coverage)
	}
	for _, group := range report.Coverage.Groups {
		if group.Totals != nil {
			t.Fatalf("missing coverage must have null totals: %+v", group)
		}
	}
	if report.Sonar.Status != "skipped" || report.Sonar.GateStatus != "" || report.Sonar.AnalysisID != "" {
		t.Fatalf("sonar = %+v", report.Sonar)
	}
	if report.Visual.Capture.Status != "failed" || report.Visual.Capture.Complete == nil || *report.Visual.Capture.Complete {
		t.Fatalf("visual capture = %+v", report.Visual)
	}
	if report.Timings.Jobs[0].DurationSeconds == nil || *report.Timings.Jobs[0].DurationSeconds != 40 || report.Timings.Jobs[2].DurationSeconds != nil {
		t.Fatalf("timings = %+v", report.Timings)
	}
	found := map[string]bool{}
	for _, diagnostic := range report.Diagnostics {
		found[diagnostic.Code] = true
	}
	for _, code := range []string{"go-tests-failed", "missing-web-coverage", "missing-go-coverage", "missing-sonar-evidence", "visual-capture-failed"} {
		if !found[code] {
			t.Errorf("missing diagnostic %s: %+v", code, report.Diagnostics)
		}
	}
}

func TestGenerateDashboardCancelledAndMissingEvidence(t *testing.T) {
	f := newFixture(t, "cancelled")
	writeFixtureJSON(t, filepath.Join(f.dir, "jobs.json"), map[string]any{"jobs": []any{
		map[string]any{"id": 101, "name": "build", "status": "completed", "conclusion": "cancelled"},
		map[string]any{"id": 106, "name": "ci-success", "status": "completed", "conclusion": "cancelled"},
	}})
	f.checks("cancelled", 106)
	report, err := generateRichDashboard(t, DashboardOptions{EvidenceDir: f.dir, Repository: "repo", GeneratedAt: time.Date(2026, 12, 28, 10, 4, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != "cancelled" || report.ReportingStatus != "incomplete" || report.Gate.Status != "cancelled" {
		t.Fatalf("cancelled report = %+v", report)
	}
	if report.Visual.Capture.Status != "not-run" || report.Visual.Comparison.Comparable == nil || *report.Visual.Comparison.Comparable {
		t.Fatalf("visual = %+v", report.Visual)
	}
	if report.Timings.Status != "available" || report.Timings.ElapsedSeconds == nil || *report.Timings.ElapsedSeconds != 200 || report.Timings.CompletedJobSeconds != nil {
		t.Fatalf("timings = %+v", report.Timings)
	}
	if report.Timings.Jobs[0].DurationSeconds != nil {
		t.Fatalf("cancelled job without timestamps must not invent duration: %+v", report.Timings.Jobs[0])
	}

	partial := &fixture{dir: t.TempDir()}
	writeFixtureJSON(t, filepath.Join(partial.dir, "run.json"), map[string]any{
		"id": 501, "run_attempt": 1, "status": "completed", "conclusion": "",
		"head_sha": strings.Repeat("d", 40),
	})
	missing, err := generateRichDashboard(t, DashboardOptions{EvidenceDir: partial.dir, Repository: "repo", GeneratedAt: time.Date(2026, 12, 28, 10, 4, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	if missing.Gate.Status != "unknown" || missing.Gate.Authoritative {
		t.Fatalf("missing gate must be unknown/not authoritative: %+v", missing.Gate)
	}
	if missing.ReportingStatus != "partial" {
		t.Fatalf("missing evidence should be partial: %s", missing.ReportingStatus)
	}
	if missing.Tests[0].Total != nil || missing.Coverage.Groups[0].Totals != nil {
		t.Fatalf("missing evidence must not invent counts: %+v %+v", missing.Tests, missing.Coverage)
	}
	for _, test := range missing.Tests {
		if test.Status != "unknown" {
			t.Errorf("missing job %q status = %q, want unknown", test.ID, test.Status)
		}
	}
	for _, group := range missing.Coverage.Groups {
		if group.Status != "unknown" {
			t.Errorf("missing coverage job %q status = %q, want unknown", group.ID, group.Status)
		}
	}
}

func TestGenerateDashboardRetryUsesCurrentAttemptAndChecks(t *testing.T) {
	f := newFixture(t, "success")
	writeFixtureJSON(t, filepath.Join(f.dir, "run.json"), map[string]any{
		"id": 500, "run_attempt": 2, "html_url": "https://github.com/peterjokumsen/ci-reporting/actions/runs/500",
		"event": "push", "name": "ci", "status": "completed", "conclusion": "success",
		"head_sha": strings.Repeat("a", 40), "head_branch": "main",
		"run_started_at": "2026-12-28T10:00:00Z", "updated_at": "2026-12-28T10:02:00Z",
	})
	writeFixtureJSON(t, filepath.Join(f.dir, "checks.json"), map[string]any{
		"check_runs": []any{
			map[string]any{
				"id": 7000, "name": "ci-success", "status": "completed", "conclusion": "failure",
				"details_url": "https://github.com/peterjokumsen/ci-reporting/actions/runs/500/job/900",
			},
			map[string]any{
				"id": 7001, "name": "ci-success", "status": "completed", "conclusion": "success",
				"details_url": "https://github.com/peterjokumsen/ci-reporting/actions/runs/500/job/106",
			},
		},
	})
	writeFixtureJSON(t, filepath.Join(f.dir, "context.json"), map[string]any{
		"repository": "peterjokumsen/ci-reporting", "event": "push",
		"ref": "main", "headSha": strings.Repeat("a", 40), "baseRef": "main",
		"baseSha": strings.Repeat("a", 40), "workflow": "ci", "runId": 500,
		"attempt": 2, "runUrl": "https://github.com/peterjokumsen/ci-reporting/actions/runs/500",
		"conclusion": "success", "lane": "source",
	})
	f.jobs("success")
	report, err := generateRichDashboard(t, DashboardOptions{EvidenceDir: f.dir, Repository: "repo", GeneratedAt: time.Date(2026, 12, 28, 10, 4, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	if report.Gate.Status != "success" || report.Run.Attempt != 2 || report.Candidate.BaseRef != "main" || report.Candidate.BaseSHA != strings.Repeat("a", 40) {
		t.Fatalf("retry report = %+v", report)
	}
	found := false
	for _, diagnostic := range report.Diagnostics {
		if diagnostic.Code == "run-retry" && diagnostic.Message == "This report describes attempt 2 of run 500." {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing retry diagnostic: %+v", report.Diagnostics)
	}
}

func TestGenerateDashboardGateMismatchAndFailureInference(t *testing.T) {
	f := newFixture(t, "failure")
	f.jobs("failure")
	writeFixtureJSON(t, filepath.Join(f.dir, "jobs.json"), map[string]any{"jobs": []any{
		map[string]any{"id": 106, "name": "ci-success", "status": "completed", "conclusion": "failure"},
	}})
	writeFixtureJSON(t, filepath.Join(f.dir, "checks.json"), map[string]any{"check_runs": []any{
		map[string]any{"name": "ci-success", "status": "completed", "conclusion": "success", "head_sha": strings.Repeat("a", 40), "details_url": "https://github.com/peterjokumsen/ci-reporting/actions/runs/500/job/106"},
	}})
	report, err := generateRichDashboard(t, DashboardOptions{EvidenceDir: f.dir, Repository: "repo", GeneratedAt: time.Date(2026, 12, 28, 10, 4, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	if report.Gate.Status != "success" {
		t.Fatalf("check run should be authoritative when present: %+v", report.Gate)
	}
	foundMismatch := false
	for _, diagnostic := range report.Diagnostics {
		if diagnostic.Code == "gate-check-mismatch" {
			foundMismatch = true
		}
	}
	if !foundMismatch {
		t.Fatalf("expected gate mismatch diagnostic: %+v", report.Diagnostics)
	}

}

func TestGenerateDashboardVisualEvidenceVariants(t *testing.T) {
	cases := []struct {
		name     string
		evidence *VisualEvidence
		manifest map[string]any
		check    func(*testing.T, Visual)
	}{
		{
			name: "awaiting baseline with partial capture",
			manifest: map[string]any{
				"schemaVersion": 1, "generatedAt": "2026-12-28T10:03:00Z",
				"baseline":   map[string]any{"label": "none (first run - no baseline yet)"},
				"capture":    map[string]any{"status": "succeeded", "scope": "full", "complete": false},
				"comparison": map[string]any{"status": "awaiting-baseline", "complete": false},
				"summary":    map[string]any{"changed": 0, "new": 1, "removed": 0, "unchanged": 0, "total": 1},
				"entries":    []any{},
			},
			check: func(t *testing.T, visual Visual) {
				if visual.Baseline.Status != "awaiting" || visual.Baseline.Reason == nil {
					t.Fatalf("baseline = %+v", visual.Baseline)
				}
				if visual.Capture.Status != "succeeded" || visual.Capture.Complete == nil || *visual.Capture.Complete {
					t.Fatalf("capture = %+v", visual.Capture)
				}
				if visual.Comparison.Status != "awaiting-baseline" || visual.Comparison.Comparable == nil || *visual.Comparison.Comparable {
					t.Fatalf("comparison = %+v", visual.Comparison)
				}
				if visual.Counts == nil || visual.Counts.New != 1 {
					t.Fatalf("counts = %+v", visual.Counts)
				}
			},
		},
		{
			name: "unavailable manifest with string run id",
			manifest: map[string]any{
				"schemaVersion": 1, "generatedAt": "2026-12-28T10:03:00Z",
				"baseline":   map[string]any{"label": "unavailable (baseline artifact missing or expired)", "run": map[string]any{"runId": "400", "runUrl": "https://github.com/owner/repo/actions/runs/400", "capturedAt": "2026-12-27T00:00:00Z"}},
				"capture":    map[string]any{"status": "failed", "scope": "full", "complete": false},
				"comparison": map[string]any{"status": "unavailable", "complete": false},
				"summary":    map[string]any{},
				"entries":    []any{},
			},
			check: func(t *testing.T, visual Visual) {
				if visual.Baseline.Status != "unavailable" || visual.Baseline.Provenance == nil || visual.Baseline.Provenance.RunID == nil || *visual.Baseline.Provenance.RunID != 400 {
					t.Fatalf("baseline = %+v", visual.Baseline)
				}
				if visual.Baseline.Provenance.CapturedAt == nil {
					t.Fatalf("capturedAt = %+v", visual.Baseline.Provenance)
				}
			},
		},
		{
			name: "incompatible manifest baseline reason is preserved",
			manifest: map[string]any{
				"schemaVersion": 1, "generatedAt": "2026-12-28T10:03:00Z",
				"baseline":   map[string]any{"label": "unavailable (baseline artifact incompatible)", "reason": "artifact-incompatible"},
				"capture":    map[string]any{"status": "succeeded", "scope": "full", "complete": true},
				"comparison": map[string]any{"status": "unavailable", "complete": false},
				"summary":    map[string]any{"changed": 0, "new": 1, "removed": 0, "unchanged": 0, "total": 1},
				"entries":    []any{},
			},
			check: func(t *testing.T, visual Visual) {
				if visual.Baseline.Status != "unavailable" || visual.Baseline.Reason == nil ||
					*visual.Baseline.Reason != "artifact-incompatible" ||
					!strings.Contains(visual.Baseline.Label, "incompatible") {
					t.Fatalf("baseline = %+v", visual.Baseline)
				}
			},
		},
		{
			name: "incompatible visual evidence reason is preserved",
			evidence: &VisualEvidence{
				Status: "unavailable", Scope: "full", Reason: stringPtr("artifact-incompatible"),
				Baseline: VisualBaseline{
					Status: "unavailable", Label: "unavailable (baseline artifact incompatible)",
					Reason: stringPtr("artifact-incompatible"),
				},
				Capture:    VisualCapture{Status: "succeeded", Scope: "full", Complete: boolPtr(true)},
				Comparison: VisualComparison{Status: "unavailable", Complete: boolPtr(false), Comparable: boolPtr(false), Reason: stringPtr("artifact-incompatible")},
			},
			manifest: map[string]any{
				"schemaVersion": 1, "generatedAt": "2026-12-28T10:03:00Z",
				"baseline": map[string]any{"label": "unavailable (baseline artifact incompatible)", "reason": "artifact-incompatible"},
				"capture":  map[string]any{"status": "succeeded", "scope": "full", "complete": true},
				"summary":  map[string]any{"changed": 0, "new": 1, "removed": 0, "unchanged": 0, "total": 1},
				"entries":  []any{},
			},
			check: func(t *testing.T, visual Visual) {
				if visual.Baseline.Status != "unavailable" || visual.Baseline.Reason == nil ||
					*visual.Baseline.Reason != "artifact-incompatible" {
					t.Fatalf("baseline = %+v", visual.Baseline)
				}
				if visual.Comparison.Reason == nil || *visual.Comparison.Reason != "artifact-incompatible" {
					t.Fatalf("comparison = %+v", visual.Comparison)
				}
			},
		},
		{
			name: "explicit visual evidence overrides manifest",
			evidence: &VisualEvidence{
				Status: "partial", Scope: "full", Reason: stringPtr("partial capture"),
				Baseline:   VisualBaseline{Status: "valid", Label: "main baseline"},
				Capture:    VisualCapture{Status: "partial", Scope: "full", Complete: boolPtr(false)},
				Comparison: VisualComparison{Status: "unavailable", Complete: boolPtr(false), Comparable: boolPtr(false), Reason: stringPtr("not comparable")},
			},
			manifest: map[string]any{
				"schemaVersion": 1, "generatedAt": "2026-12-28T10:03:00Z",
				"baseline": map[string]any{"label": "main baseline"},
				"capture":  map[string]any{"status": "succeeded", "scope": "full", "complete": true},
				"summary":  map[string]any{"changed": 2, "new": 0, "removed": 0, "unchanged": 0, "total": 2},
				"entries":  []any{},
			},
			check: func(t *testing.T, visual Visual) {
				if visual.Status != "partial" || visual.Capture.Status != "partial" || visual.Capture.Complete == nil || *visual.Capture.Complete {
					t.Fatalf("visual = %+v", visual)
				}
				if visual.Counts == nil || visual.Counts.Changed != 2 || visual.Comparison.Counts == nil {
					t.Fatalf("manifest counts should be attached: %+v", visual)
				}
			},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			f := newFixture(t, "success")
			f.allSuccessEvidence()
			if testCase.evidence != nil {
				writeFixtureJSON(t, filepath.Join(f.dir, "visual-evidence.json"), testCase.evidence)
			}
			if testCase.manifest != nil {
				writeFixtureJSON(t, filepath.Join(f.dir, "manifest.json"), testCase.manifest)
			}
			report, err := generateRichDashboard(t, DashboardOptions{EvidenceDir: f.dir, Repository: "repo", GeneratedAt: time.Date(2026, 12, 28, 10, 4, 0, 0, time.UTC)})
			if err != nil {
				t.Fatal(err)
			}
			testCase.check(t, report.Visual)
		})
	}
}

func TestGenerateDashboardProblemEvidenceAndParseErrors(t *testing.T) {
	f := newFixture(t, "success")
	f.allSuccessEvidence()
	writeFixtureFile(t, filepath.Join(f.dir, "go-test.json"), "not-json\n")
	writeFixtureFile(t, filepath.Join(f.dir, "coverage.out"), "mode: atomic\nmalformed\n")
	writeFixtureFile(t, filepath.Join(f.dir, "lcov.info"), "LF:oops\n")
	writeFixtureJSON(t, filepath.Join(f.dir, "web-test.json"), map[string]any{"numTotalTests": 0})
	writeFixtureJSON(t, filepath.Join(f.dir, "e2e-results.json"), map[string]any{"stats": map[string]any{"expected": 1, "unexpected": 1}, "suites": []any{}})
	writeFixtureJSON(t, filepath.Join(f.dir, "sonar-gate.json"), map[string]any{"projectStatus": map[string]any{"status": "ERROR"}})
	writeFixtureJSON(t, filepath.Join(f.dir, "sonar-analyses.json"), map[string]any{"analyses": []any{map[string]any{"key": "analysis-err", "revision": strings.Repeat("a", 40)}}})
	writeFixtureJSON(t, filepath.Join(f.dir, "sonar-pull-requests.json"), map[string]any{"pullRequests": []any{
		map[string]any{"key": "61", "status": map[string]any{"qualityGateStatus": "ERROR"}, "commit": map[string]any{"sha": strings.Repeat("a", 40)}},
	}})
	writeFixtureFile(t, filepath.Join(f.dir, "manifest.json"), "{broken")
	report, err := generateRichDashboard(t, DashboardOptions{EvidenceDir: f.dir, Repository: "repo", GeneratedAt: time.Date(2026, 12, 28, 10, 4, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	if report.Tests[0].Status != "unavailable" || report.Tests[0].Total != nil {
		t.Fatalf("malformed go tests = %+v", report.Tests[0])
	}
	if report.Tests[1].Status != "unavailable" || report.Tests[1].Total != nil {
		t.Fatalf("empty web tests = %+v", report.Tests[1])
	}
	if report.Tests[2].Status != "failed" || report.Tests[2].Total == nil || *report.Tests[2].Failed != 1 {
		t.Fatalf("stats fallback e2e = %+v", report.Tests[2])
	}
	if report.Sonar.Status != "available" || report.Sonar.GateStatus != "failed" {
		t.Fatalf("sonar failed gate = %+v", report.Sonar)
	}
	codes := map[string]bool{}
	for _, diagnostic := range report.Diagnostics {
		codes[diagnostic.Code] = true
	}
	for _, code := range []string{"invalid-go-test-results", "invalid-go-coverage", "invalid-web-coverage", "empty-web-test-results", "invalid-visual-manifest", "sonar-gate-failed"} {
		if !codes[code] {
			t.Errorf("missing diagnostic %s: %+v", code, report.Diagnostics)
		}
	}
}

func TestSonarEvidenceRequiresMatchingJobAndCommit(t *testing.T) {
	sonarFiles := func(t *testing.T, dir string, gateStatus, prGate, gitRevision, prSHA string, includePR bool) {
		t.Helper()
		if gateStatus != "" {
			writeFixtureJSON(t, filepath.Join(dir, "sonar-gate.json"), map[string]any{"projectStatus": map[string]any{"status": gateStatus}})
		}
		if gitRevision != "" {
			writeFixtureJSON(t, filepath.Join(dir, "sonar-analyses.json"), map[string]any{"analyses": []any{
				map[string]any{"key": "analysis-match", "revision": gitRevision},
			}})
		}
		if includePR {
			writeFixtureJSON(t, filepath.Join(dir, "sonar-pull-requests.json"), map[string]any{"pullRequests": []any{
				map[string]any{"key": "61", "status": map[string]any{"qualityGateStatus": prGate}, "commit": map[string]any{"sha": prSHA}},
				map[string]any{"key": "99", "status": map[string]any{"qualityGateStatus": "OK"}, "commit": map[string]any{"sha": prSHA}},
			}})
		}
	}
	generate := func(t *testing.T, f *fixture) DashboardReport {
		t.Helper()
		report, err := generateRichDashboard(t, DashboardOptions{EvidenceDir: f.dir, Repository: "repo", GeneratedAt: time.Date(2026, 12, 28, 10, 4, 0, 0, time.UTC)})
		if err != nil {
			t.Fatal(err)
		}
		return report
	}
	hasDiagnostic := func(report DashboardReport, code string) bool {
		for _, diagnostic := range report.Diagnostics {
			if diagnostic.Code == code {
				return true
			}
		}
		return false
	}

	t.Run("pull request success with matching commit and optional analysis id", func(t *testing.T) {
		f := newFixture(t, "success")
		sonarFiles(t, f.dir, "OK", "OK", strings.Repeat("b", 40), strings.Repeat("a", 40), true)
		report := generate(t, f)
		if report.Sonar.Status != "available" || report.Sonar.GateStatus != "passed" || report.Sonar.AnalysisID != "" || !strings.Contains(report.Sonar.DashboardURL, "pullRequest=61") {
			t.Fatalf("sonar = %+v", report.Sonar)
		}
	})
	t.Run("pull request commit mismatch", func(t *testing.T) {
		f := newFixture(t, "success")
		sonarFiles(t, f.dir, "OK", "OK", strings.Repeat("a", 40), strings.Repeat("b", 40), true)
		report := generate(t, f)
		if report.Sonar.Status != "unavailable" || report.Sonar.GateStatus != "" || !hasDiagnostic(report, "sonar-evidence-mismatch") {
			t.Fatalf("sonar = %+v diagnostics=%+v", report.Sonar, report.Diagnostics)
		}
	})
	t.Run("pull request missing entry and missing file", func(t *testing.T) {
		f := newFixture(t, "success")
		sonarFiles(t, f.dir, "OK", "OK", strings.Repeat("a", 40), strings.Repeat("a", 40), false)
		report := generate(t, f)
		if report.Sonar.Status != "unavailable" || !hasDiagnostic(report, "missing-sonar-evidence") {
			t.Fatalf("missing PR evidence = %+v", report.Sonar)
		}
		writeFixtureJSON(t, filepath.Join(f.dir, "sonar-pull-requests.json"), map[string]any{"pullRequests": []any{
			map[string]any{"key": "7", "status": map[string]any{"qualityGateStatus": "OK"}, "commit": map[string]any{"sha": strings.Repeat("a", 40)}},
		}})
		report = generate(t, f)
		if report.Sonar.Status != "unavailable" {
			t.Fatalf("unmatched PR entry = %+v", report.Sonar)
		}
	})
	t.Run("pull request blank gate status and invalid json", func(t *testing.T) {
		f := newFixture(t, "success")
		sonarFiles(t, f.dir, "OK", "", strings.Repeat("a", 40), strings.Repeat("a", 40), true)
		report := generate(t, f)
		if report.Sonar.Status != "unavailable" {
			t.Fatalf("blank PR gate = %+v", report.Sonar)
		}
		writeFixtureFile(t, filepath.Join(f.dir, "sonar-pull-requests.json"), "{broken")
		report = generate(t, f)
		if report.Sonar.Status != "unavailable" || !hasDiagnostic(report, "invalid-sonar-evidence") {
			t.Fatalf("invalid PR evidence = %+v diagnostics=%+v", report.Sonar, report.Diagnostics)
		}
	})
	t.Run("pull request failed gate records error diagnostic", func(t *testing.T) {
		f := newFixture(t, "success")
		sonarFiles(t, f.dir, "OK", "ERROR", strings.Repeat("a", 40), strings.Repeat("a", 40), true)
		report := generate(t, f)
		if report.Sonar.Status != "available" || report.Sonar.GateStatus != "failed" || !hasDiagnostic(report, "sonar-gate-failed") {
			t.Fatalf("failed gate = %+v diagnostics=%+v", report.Sonar, report.Diagnostics)
		}
	})
	t.Run("branch success requires matching revision", func(t *testing.T) {
		f := newFixture(t, "success")
		writeFixtureJSON(t, filepath.Join(f.dir, "context.json"), map[string]any{
			"repository": "peterjokumsen/ci-reporting", "event": "push", "ref": "main",
			"headSha": strings.Repeat("a", 40), "baseRef": "main", "baseSha": strings.Repeat("a", 40),
			"runId": 500, "attempt": 1, "lane": "source",
		})
		sonarFiles(t, f.dir, "ERROR", "", strings.Repeat("a", 40), "", false)
		report := generate(t, f)
		if report.Sonar.Status != "available" || report.Sonar.GateStatus != "failed" || report.Sonar.AnalysisID != "analysis-match" || !strings.Contains(report.Sonar.DashboardURL, "analysisId=analysis-match") {
			t.Fatalf("branch sonar = %+v", report.Sonar)
		}
		sonarFiles(t, f.dir, "OK", "", strings.Repeat("b", 40), "", false)
		report = generate(t, f)
		if report.Sonar.Status != "unavailable" || !hasDiagnostic(report, "sonar-evidence-mismatch") {
			t.Fatalf("branch mismatch = %+v diagnostics=%+v", report.Sonar, report.Diagnostics)
		}
		writeFixtureFile(t, filepath.Join(f.dir, "sonar-gate.json"), "{broken")
		report = generate(t, f)
		if report.Sonar.Status != "unavailable" || !hasDiagnostic(report, "invalid-sonar-evidence") {
			t.Fatalf("branch invalid gate = %+v", report.Sonar)
		}
		deleteFixture(t, filepath.Join(f.dir, "sonar-gate.json"))
		writeFixtureJSON(t, filepath.Join(f.dir, "sonar-analyses.json"), map[string]any{"analyses": []any{}})
		report = generate(t, f)
		if report.Sonar.Status != "unavailable" {
			t.Fatalf("branch missing gate/analysis = %+v", report.Sonar)
		}
	})
	t.Run("sonar job skipped or failed ignores API files", func(t *testing.T) {
		for _, conclusion := range []string{"skipped", "failure", "cancelled"} {
			f := newFixture(t, "success")
			writeFixtureJSON(t, filepath.Join(f.dir, "jobs.json"), map[string]any{"jobs": []any{
				map[string]any{"id": 104, "name": "sonar", "status": "completed", "conclusion": conclusion},
			}})
			sonarFiles(t, f.dir, "OK", "OK", strings.Repeat("a", 40), strings.Repeat("a", 40), true)
			report := generate(t, f)
			if report.Sonar.Status == "available" {
				t.Fatalf("job %s must not accept API evidence: %+v", conclusion, report.Sonar)
			}
			if !hasDiagnostic(report, "missing-sonar-evidence") {
				t.Fatalf("job %s missing diagnostic: %+v", conclusion, report.Diagnostics)
			}
		}
	})
}

func deleteFixture(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestEvidenceValidationAndParsers(t *testing.T) {
	if _, err := LoadEvidence(""); err == nil {
		t.Fatal("empty evidence dir should fail")
	}
	if _, err := LoadEvidence(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing run.json should fail")
	}
	dir := t.TempDir()
	writeFixtureJSON(t, filepath.Join(dir, "run.json"), map[string]any{"id": 1, "run_attempt": 0})
	if _, err := LoadEvidence(dir); err == nil {
		t.Fatal("attempt < 1 should fail")
	}
	writeFixtureJSON(t, filepath.Join(dir, "run.json"), map[string]any{"id": 0, "run_attempt": 1})
	if _, err := LoadEvidence(dir); err == nil {
		t.Fatal("missing id should fail")
	}
	writeFixtureJSON(t, filepath.Join(dir, "run.json"), map[string]any{"id": 1, "run_attempt": 1})
	writeFixtureFile(t, filepath.Join(dir, "jobs.json"), "{")
	if _, err := LoadEvidence(dir); err == nil {
		t.Fatal("invalid jobs JSON should fail")
	}
	if _, err := generateRichDashboard(t, DashboardOptions{EvidenceDir: dir, Repository: ""}); err == nil {
		t.Fatal("missing repository should fail")
	}

	parseDir := t.TempDir()
	for name, content := range map[string]string{
		"missing":        "",
		"malformed":      "mode: atomic\nbad\n",
		"bad-count":      "mode: atomic\na.go:1.1,2.1 2 x\n",
		"bad-statements": "mode: atomic\na.go:1.1,2.1 x 2\n",
	} {
		t.Run("go-coverage-"+name, func(t *testing.T) {
			path := filepath.Join(parseDir, "coverage-"+name+".out")
			if content != "" {
				writeFixtureFile(t, path, content)
			}
			_, err := parseGoCoverage(path)
			if name == "missing" && err != nil {
				t.Fatal(err)
			}
			if name != "missing" && err == nil {
				t.Fatal("expected parse error")
			}
		})
	}
	for name, content := range map[string]string{
		"missing": "",
		"json":    "{\"total\":1}",
		"bad":     "LF:nope\n",
		"branch":  "BRF:nope\n",
	} {
		t.Run("lcov-"+name, func(t *testing.T) {
			path := filepath.Join(parseDir, "lcov-"+name+".info")
			if content != "" {
				writeFixtureFile(t, path, content)
			}
			_, err := parseLCOV(path)
			if name == "missing" && err != nil {
				t.Fatal(err)
			}
			if name != "missing" && err == nil {
				t.Fatal("expected parse error")
			}
		})
	}
	for name, content := range map[string]string{
		"missing":      "",
		"empty":        "",
		"package-fail": `{"Action":"fail","Package":"a"}`,
		"malformed":    "nope\n",
		"parent-sub":   "{\"Action\":\"pass\",\"Package\":\"a\",\"Test\":\"TestA\"}\n{\"Action\":\"fail\",\"Package\":\"a\",\"Test\":\"TestA/sub\"}\n",
	} {
		t.Run("go-test-"+name, func(t *testing.T) {
			path := filepath.Join(parseDir, "go-test-"+name+".json")
			if content != "" {
				writeFixtureFile(t, path, content)
			}
			counts, status, _, err := parseGoTestJSON(path)
			switch name {
			case "missing":
				if err != nil || status != "" {
					t.Fatalf("missing file = %+v %q %v", counts, status, err)
				}
			case "empty":
				if err != nil || status != "" {
					t.Fatalf("empty file = %+v %q %v", counts, status, err)
				}
			case "package-fail":
				if err != nil || status != "failed" {
					t.Fatalf("package fail = %+v %q %v", counts, status, err)
				}
			case "malformed":
				if err == nil {
					t.Fatal("expected parse error")
				}
			case "parent-sub":
				if err != nil || status != "passed" || counts.total != 1 {
					t.Fatalf("subtests should not double count = %+v %q %v", counts, status, err)
				}
			}
		})
	}
	if parsed, ok := parseNonNegativeInt("123"); !ok || parsed != 123 {
		t.Fatalf("parseNonNegativeInt = %d %v", parsed, ok)
	}
	if _, ok := parseNonNegativeInt("-1"); ok {
		t.Fatal("negative should parse false")
	}
	if _, ok := parseNonNegativeInt(""); ok {
		t.Fatal("empty should parse false")
	}
	if got := playwrightOutcome(playwrightTest{Status: "expected"}); got != "passed" {
		t.Fatalf("status fallback = %s", got)
	}
	if got := playwrightOutcome(playwrightTest{Status: "skipped"}); got != "skipped" {
		t.Fatalf("status fallback = %s", got)
	}
	if got := playwrightOutcome(playwrightTest{Status: "unexpected"}); got != "failed" {
		t.Fatalf("status fallback = %s", got)
	}
	if got := playwrightOutcome(playwrightTest{}); got != "failed" {
		t.Fatalf("unknown status should be failed: %s", got)
	}
}

func looseGateJob(id int64, attempt int, name, conclusion string) map[string]any {
	return map[string]any{
		"id": id, "run_id": 502, "run_attempt": attempt, "name": name,
		"status": "completed", "conclusion": conclusion,
	}
}

func looseGateCheck(id int64, jobID int64, conclusion string) map[string]any {
	return map[string]any{
		"id": id, "name": "ci-success", "status": "completed", "conclusion": conclusion,
		"head_sha":    strings.Repeat("e", 40),
		"details_url": fmt.Sprintf("https://github.com/peterjokumsen/ci-reporting/actions/runs/502/job/%d", jobID),
	}
}

func generateLooseGateReport(t *testing.T, attempt int, runConclusion string, jobs, checks []any) DashboardReport {
	t.Helper()
	dir := t.TempDir()
	writeFixtureJSON(t, filepath.Join(dir, "run.json"), map[string]any{
		"id": 502, "run_attempt": attempt,
		"html_url": "https://github.com/peterjokumsen/ci-reporting/actions/runs/502",
		"event":    "push", "name": "ci", "status": "completed", "conclusion": runConclusion,
		"head_sha": strings.Repeat("e", 40), "head_branch": "main",
		"run_started_at": "2026-12-28T10:00:00Z", "updated_at": "2026-12-28T10:02:00Z",
	})
	writeFixtureJSON(t, filepath.Join(dir, "jobs.json"), map[string]any{"jobs": jobs})
	writeFixtureJSON(t, filepath.Join(dir, "checks.json"), map[string]any{"check_runs": checks})
	config := &Config{Gate: &GateConfig{
		Job: "ci-success", Producer: "ci",
		RequiredJobs: []RequiredJob{{ID: "ci-success", Label: "Required gate"}},
	}}
	report, err := GenerateDashboard(DashboardOptions{
		EvidenceDir: dir, Repository: "repo", Config: config,
		GeneratedAt: time.Date(2026, 12, 28, 10, 4, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func hasDiagnosticCode(report DashboardReport, code string) bool {
	for _, diagnostic := range report.Diagnostics {
		if diagnostic.Code == code {
			return true
		}
	}
	return false
}

func TestLooseCheckRequiresExactAttemptAttribution(t *testing.T) {
	t.Run("correct run attempt and job identity", func(t *testing.T) {
		report := generateLooseGateReport(t, 2, "success",
			[]any{looseGateJob(200, 2, "renamed-gate", "success")},
			[]any{looseGateCheck(900, 200, "success")},
		)
		if report.Gate.Status != "success" || !report.Gate.Authoritative {
			t.Fatalf("exact attempt attribution failed: %+v", report.Gate)
		}
		if hasDiagnosticCode(report, "gate-check-attribution-unavailable") {
			t.Fatalf("unexpected attribution diagnostic: %+v", report.Diagnostics)
		}
	})

	t.Run("same run and commit from different attempt is rejected", func(t *testing.T) {
		report := generateLooseGateReport(t, 2, "success",
			[]any{looseGateJob(201, 1, "renamed-gate", "success"), looseGateJob(203, 2, "current-attempt", "failure")},
			[]any{looseGateCheck(900, 201, "success")},
		)
		if report.Gate.Status != "unknown" || report.Gate.Authoritative {
			t.Fatalf("different-attempt check must not be authoritative: %+v", report.Gate)
		}
		if !hasDiagnosticCode(report, "gate-check-attribution-unavailable") {
			t.Fatalf("missing attribution diagnostic: %+v", report.Diagnostics)
		}
	})

	t.Run("missing job in exact attempt is rejected", func(t *testing.T) {
		report := generateLooseGateReport(t, 2, "success",
			[]any{looseGateJob(203, 2, "current-attempt", "success")},
			[]any{looseGateCheck(900, 201, "success")},
		)
		if report.Gate.Status != "unknown" || report.Gate.Authoritative {
			t.Fatalf("unattributed check must not be authoritative: %+v", report.Gate)
		}
	})

	t.Run("historical replay uses exact attempt check not successful rerun", func(t *testing.T) {
		report := generateLooseGateReport(t, 1, "success",
			[]any{looseGateJob(101, 1, "renamed-gate", "failure")},
			[]any{
				looseGateCheck(901, 101, "failure"),
				looseGateCheck(902, 202, "success"),
			},
		)
		if report.Gate.Status != "failure" || !report.Gate.Authoritative {
			t.Fatalf("historical replay should use attempt 1 failure: %+v", report.Gate)
		}
	})

	t.Run("historical replay never falls back to later successful check", func(t *testing.T) {
		report := generateLooseGateReport(t, 1, "success",
			[]any{looseGateJob(101, 1, "renamed-gate", "success")},
			[]any{looseGateCheck(902, 202, "success")},
		)
		if report.Gate.Status != "unknown" || report.Gate.Authoritative {
			t.Fatalf("later attempt success must not be used: %+v", report.Gate)
		}
		if !hasDiagnosticCode(report, "gate-check-attribution-unavailable") {
			t.Fatalf("missing attribution diagnostic: %+v", report.Diagnostics)
		}
	})

	t.Run("missing or invalid check identity rejected", func(t *testing.T) {
		for name, check := range map[string]map[string]any{
			"missing check id": func() map[string]any {
				value := looseGateCheck(0, 200, "success")
				delete(value, "id")
				return value
			}(),
			"missing details url": func() map[string]any {
				value := looseGateCheck(900, 200, "success")
				delete(value, "details_url")
				return value
			}(),
			"wrong run details": func() map[string]any {
				value := looseGateCheck(900, 200, "success")
				value["details_url"] = "https://github.com/peterjokumsen/ci-reporting/actions/runs/999/job/200"
				return value
			}(),
			"missing commit": func() map[string]any {
				value := looseGateCheck(900, 200, "success")
				value["head_sha"] = ""
				return value
			}(),
			"incomplete check": func() map[string]any {
				value := looseGateCheck(900, 200, "success")
				value["status"] = "in_progress"
				return value
			}(),
		} {
			t.Run(name, func(t *testing.T) {
				report := generateLooseGateReport(t, 2, "success",
					[]any{looseGateJob(200, 2, "renamed-gate", "success")},
					[]any{check},
				)
				if report.Gate.Status != "unknown" || report.Gate.Authoritative {
					t.Fatalf("invalid check identity should not be authoritative: %+v", report.Gate)
				}
				if !hasDiagnosticCode(report, "gate-check-attribution-unavailable") {
					t.Fatalf("missing attribution diagnostic: %+v", report.Diagnostics)
				}
			})
		}
	})

	t.Run("missing attempt job evidence rejected", func(t *testing.T) {
		report := generateLooseGateReport(t, 2, "success",
			[]any{},
			[]any{looseGateCheck(900, 200, "success")},
		)
		if report.Gate.Status != "unknown" || report.Gate.Authoritative {
			t.Fatalf("missing jobs evidence must not authenticate check: %+v", report.Gate)
		}
		if !hasDiagnosticCode(report, "gate-check-attribution-unavailable") {
			t.Fatalf("missing attribution diagnostic: %+v", report.Diagnostics)
		}
	})

	t.Run("ambiguous check attribution rejected", func(t *testing.T) {
		report := generateLooseGateReport(t, 2, "success",
			[]any{looseGateJob(200, 2, "renamed-gate", "failure")},
			[]any{
				looseGateCheck(901, 200, "success"),
				looseGateCheck(902, 200, "failure"),
			},
		)
		if report.Gate.Status != "unknown" || report.Gate.Authoritative {
			t.Fatalf("ambiguous check attribution must not be authoritative: %+v", report.Gate)
		}
		if !hasDiagnosticCode(report, "gate-check-attribution-unavailable") {
			t.Fatalf("missing attribution diagnostic: %+v", report.Diagnostics)
		}
	})

	t.Run("conflicting check and job outcomes report mismatch", func(t *testing.T) {
		checkSuccessJobFailure := generateLooseGateReport(t, 2, "success",
			[]any{looseGateJob(200, 2, "renamed-gate", "failure")},
			[]any{looseGateCheck(900, 200, "success")},
		)
		if checkSuccessJobFailure.Gate.Status != "success" || !checkSuccessJobFailure.Gate.Authoritative {
			t.Fatalf("check outcome should remain authoritative with mismatch diagnostic: %+v", checkSuccessJobFailure.Gate)
		}
		if !hasDiagnosticCode(checkSuccessJobFailure, "gate-check-mismatch") {
			t.Fatalf("missing gate-check-mismatch diagnostic: %+v", checkSuccessJobFailure.Diagnostics)
		}

		checkFailureJobSuccess := generateLooseGateReport(t, 2, "success",
			[]any{looseGateJob(200, 2, "renamed-gate", "success")},
			[]any{looseGateCheck(900, 200, "failure")},
		)
		if checkFailureJobSuccess.Gate.Status != "failure" || !checkFailureJobSuccess.Gate.Authoritative {
			t.Fatalf("failing check should remain authoritative: %+v", checkFailureJobSuccess.Gate)
		}
		if !hasDiagnosticCode(checkFailureJobSuccess, "gate-check-mismatch") {
			t.Fatalf("missing gate-check-mismatch diagnostic: %+v", checkFailureJobSuccess.Diagnostics)
		}
	})
}
