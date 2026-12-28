package screenshotreport

import (
	"encoding/json"
	"html"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func dashboardDocument(title, sha, conclusion, status string) map[string]any {
	emptySummary := map[string]any{
		"total": 0, "passed": 0, "failed": 0, "skipped": 0, "cancelled": 0, "unknown": 0,
		"localCacheHits": 0, "remoteCacheHits": 0, "cacheMisses": 0, "nonCacheable": 0,
		"unknownCache": 0, "cacheableObserved": 0, "cacheHitRatePercent": nil,
		"cacheHitRateDenominator": "cacheableObserved", "tasksAvailable": true,
		"tasksTruncated": false, "incompatibleData": false, "availableInvocations": 1,
		"unavailableInvocations": 0, "incompleteInvocations": 0,
	}
	return map[string]any{
		"schemaVersion":   1,
		"kind":            DashboardKind,
		"generatedAt":     "2026-12-25T10:00:00Z",
		"repository":      "example-org/example-app",
		"status":          status,
		"reportingStatus": "complete",
		"noAffected":      false,
		"run": map[string]any{
			"id": 100, "attempt": 2, "url": "https://github.com/example-org/example-app/actions/runs/100",
			"event": "pull_request", "workflow": "ci", "status": "completed",
			"conclusion": conclusion, "title": title, "elapsedSeconds": 12.5,
		},
		"candidate": map[string]any{
			"sha": sha, "ref": "feat/x", "baseRef": "main",
			"baseSha": strings.Repeat("a", 40), "pullRequest": 9,
		},
		"scope": map[string]any{
			"mode": "affected", "reason": "pr-cumulative", "validationMode": "affected",
			"validationReason": "pr-cumulative", "base": strings.Repeat("a", 40),
			"head": sha, "incrementalBase": strings.Repeat("a", 40), "cumulativeBase": strings.Repeat("a", 40),
			"incremental": map[string]any{
				"mode": "affected", "base": strings.Repeat("a", 40), "head": sha, "reason": "pr-incremental",
				"status": "planned", "planStatus": "planned", "targets": []string{"build"}, "taskCount": 1,
				"affectedProjects": []string{"consumer-dashboard"}, "affectedProjectCount": 1,
				"affectedProjectsKnown": true, "affectedProjectsTruncated": false,
			},
			"cumulative": map[string]any{
				"mode": "affected", "base": strings.Repeat("a", 40), "head": sha, "reason": "pr-cumulative",
				"status": "planned", "planStatus": "planned", "targets": []string{"test:coverage"}, "taskCount": 1,
				"affectedProjects": []string{"consumer-dashboard"}, "affectedProjectCount": 1,
				"affectedProjectsKnown": true, "affectedProjectsTruncated": false,
			},
			"overlap": map[string]any{
				"available": true, "overlapProjectCount": 1, "cumulativeOnlyProjectCount": 0,
				"cumulativeOnlyProjects": []string{},
			},
		},
		"gate": map[string]any{
			"status": status, "authoritative": true, "required": true,
			"failedJobs": []string{}, "results": []any{},
		},
		"checks": []any{},
		"nx": map[string]any{
			"status": "available", "reason": nil, "executionMode": "local", "executionReason": "local",
			"cloud":     map[string]any{"state": "disabled", "reason": "no cloud", "runUrl": ""},
			"aggregate": emptySummary, "invocations": []any{}, "slowestTasks": []any{},
			"failedTasks": []any{}, "byProject": []any{}, "byTarget": []any{},
			"timeline":      map[string]any{"status": "unavailable", "reason": "none", "spanSeconds": nil, "peakConcurrency": nil, "summedTaskSeconds": nil, "unaccountedWallSeconds": nil},
			"criticalPath":  map[string]any{"status": "unavailable", "reason": "none", "durationSeconds": nil, "basis": "", "path": []string{}},
			"resourceUsage": map[string]any{"status": "unavailable", "mode": "non-distributed", "reason": "none", "source": "unknown", "sampleCount": nil},
			"workers":       map[string]any{"requested": nil, "started": nil, "stopReason": ""},
			"credits":       map[string]any{"measured": nil, "estimateCredits": nil, "estimateKind": nil, "reason": nil},
		},
		"tests":    []any{},
		"coverage": map[string]any{"status": "not-applicable", "reason": "none", "groups": []any{}},
		"sonar":    map[string]any{"status": "not-applicable", "gateStatus": "", "analysisId": "", "projectKey": "", "reason": "none", "dashboardUrl": ""},
		"visual": map[string]any{
			"status": "not-applicable", "scope": "affected", "reason": "none",
			"baseline":   map[string]any{"status": "unavailable", "label": "not captured", "reason": "none", "provenance": nil},
			"capture":    map[string]any{"status": "not-run", "scope": "affected", "complete": false},
			"comparison": map[string]any{"status": "not-run", "complete": false, "comparable": false, "reason": "none", "counts": nil},
			"counts":     nil,
		},
		"timings":     map[string]any{"status": "unavailable", "elapsedSeconds": nil, "completedJobSeconds": nil, "reason": "none", "jobs": []any{}},
		"diagnostics": []any{},
		"links":       []any{},
		"producers":   []any{},
	}
}

func writeDashboardReport(t *testing.T, dir string, document map[string]any) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, DashboardFileName), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAssembleSitePublishesDashboardOnlyReportAndLandingMetadata(t *testing.T) {
	root := t.TempDir()
	reportDir := filepath.Join(root, "report")
	sha := "f9e8d7c6b5a4938271605f4e3d2c1b0a99887766"
	writeDashboardReport(t, reportDir, dashboardDocument(`<script>alert(1)</script>`, sha, "failure", "failure"))
	output := filepath.Join(root, "site")
	if err := AssembleSite(AssembleOptions{
		Report:    reportDir,
		Output:    output,
		Kind:      "pr",
		PRNumber:  9,
		RunURL:    "https://github.com/example-org/example-app/actions/runs/100",
		UpdatedAt: time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(output, "pr", "9", DashboardFileName)); err != nil {
		t.Fatalf("dashboard.json missing from published report: %v", err)
	}
	if _, err := os.Stat(filepath.Join(output, "pr", "9", ManifestFileName)); !os.IsNotExist(err) {
		t.Fatalf("dashboard-only report should not create manifest.json")
	}
	metaRaw, err := os.ReadFile(filepath.Join(output, "pr", "9", MetaFileName))
	if err != nil {
		t.Fatal(err)
	}
	var meta ReportMeta
	if err := json.Unmarshal(metaRaw, &meta); err != nil {
		t.Fatal(err)
	}
	if meta.HasScreenshots || meta.CandidateSha != sha || meta.Conclusion != "failure" ||
		meta.Status != "failure" || meta.RunAttempt != 2 || meta.Title == "" ||
		meta.Repository != "example-org/example-app" {
		t.Fatalf("unexpected dashboard meta: %+v", meta)
	}
	indexRaw, err := os.ReadFile(filepath.Join(output, indexFileName))
	if err != nil {
		t.Fatal(err)
	}
	text := string(indexRaw)
	for _, want := range []string{
		"<title>example-org/example-app · CI Report</title>",
		"<h1>example-org/example-app</h1>",
		"PR #9 — &lt;script&gt;alert(1)&lt;/script&gt;",
		`<code title="f9e8d7c6b5a4938271605f4e3d2c1b0a99887766">f9e8d7c6b5a4</code>`,
		`<details class="meta-details"><summary>Full candidate SHA</summary><code>f9e8d7c6b5a4938271605f4e3d2c1b0a99887766</code></details>`,
		`status-pill status-failure">failure</span>`,
		">Attempt</span> 2<",
		"Screenshots</span> unavailable",
		"pr/9/",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("root index missing %q: %s", want, text)
		}
	}
	if strings.Contains(text, "<script>alert(1)</script>") {
		t.Fatalf("root index did not escape dashboard metadata: %s", text)
	}
}

func TestRootIndexRepositoryIdentityLongNamesAndLegacyFallback(t *testing.T) {
	root := t.TempDir()
	longRepository := "owner/" + strings.Repeat("very-long-repository-name-", 8) + "<script>"
	doc := dashboardDocument("Long repository report", strings.Repeat("c", 40), "success", "success")
	doc["repository"] = longRepository
	longReport := filepath.Join(root, "long-report")
	writeDashboardReport(t, longReport, doc)
	longOutput := filepath.Join(root, "long-site")
	if err := AssembleSite(AssembleOptions{Report: longReport, Output: longOutput, Kind: "pr", PRNumber: 4}); err != nil {
		t.Fatal(err)
	}
	indexRaw, err := os.ReadFile(filepath.Join(longOutput, indexFileName))
	if err != nil {
		t.Fatal(err)
	}
	indexText := string(indexRaw)
	escapedRepository := html.EscapeString(longRepository)
	for _, want := range []string{
		"<title>" + escapedRepository + " · CI Report</title>",
		"<h1>" + escapedRepository + "</h1>",
		"overflow-wrap: anywhere",
	} {
		if !strings.Contains(indexText, want) {
			t.Errorf("long repository index missing %q: %s", want, indexText)
		}
	}
	if strings.Contains(indexText, longRepository) {
		t.Fatalf("long repository index did not escape identity: %s", indexText)
	}
	meta := loadReportMeta(filepath.Join(longOutput, "pr", "4"))
	if meta.Repository != longRepository {
		t.Fatalf("meta repository = %q", meta.Repository)
	}

	legacyReport := filepath.Join(root, "legacy-report")
	writeTestReport(t, legacyReport, "2026-12-25T10:00:00Z", 1)
	legacyOutput := filepath.Join(root, "legacy-site")
	if err := AssembleSite(AssembleOptions{Report: legacyReport, Output: legacyOutput, Kind: "nightly"}); err != nil {
		t.Fatal(err)
	}
	legacyRaw, err := os.ReadFile(filepath.Join(legacyOutput, indexFileName))
	if err != nil {
		t.Fatal(err)
	}
	legacyText := string(legacyRaw)
	for _, want := range []string{
		"<title>CI Report Dashboard</title>",
		"<h1>CI Report Dashboard</h1>",
		"Repository identity unavailable in report metadata",
	} {
		if !strings.Contains(legacyText, want) {
			t.Errorf("legacy index missing %q: %s", want, legacyText)
		}
	}
	if strings.Contains(legacyText, "ci-reporting") {
		t.Fatalf("legacy index fabricated repository identity: %s", legacyText)
	}
}

func TestAssembleSitePreservesScreenshotAndDashboardAssetsTogether(t *testing.T) {
	root := t.TempDir()
	reportDir := filepath.Join(root, "report")
	writeTestReport(t, reportDir, "2026-12-25T10:00:00Z", 1)
	writeDashboardReport(t, reportDir, dashboardDocument("Dashboard title", strings.Repeat("b", 40), "success", "success"))
	output := filepath.Join(root, "site")
	if err := AssembleSite(AssembleOptions{Report: reportDir, Output: output, Kind: "pr", PRNumber: 3}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{ManifestFileName, DashboardFileName, MetaFileName} {
		if _, err := os.Stat(filepath.Join(output, "pr", "3", name)); err != nil {
			t.Fatalf("published report missing %s: %v", name, err)
		}
	}
	meta := loadReportMeta(filepath.Join(output, "pr", "3"))
	if !meta.HasScreenshots || meta.Title != "Dashboard title" {
		t.Fatalf("combined report meta lost assets: %+v", meta)
	}
}

func TestDashboardReportValidationRejectsUnsafeOrMalformedInput(t *testing.T) {
	cases := map[string]func(string) error{
		"schema": func(dir string) error {
			doc := dashboardDocument("Safe", strings.Repeat("a", 40), "success", "success")
			doc["schemaVersion"] = 2
			writeDashboardReport(t, dir, doc)
			return nil
		},
		"kind": func(dir string) error {
			doc := dashboardDocument("Safe", strings.Repeat("a", 40), "success", "success")
			doc["kind"] = "other"
			writeDashboardReport(t, dir, doc)
			return nil
		},
		"missing-field": func(dir string) error {
			doc := dashboardDocument("Safe", strings.Repeat("a", 40), "success", "success")
			delete(doc, "visual")
			writeDashboardReport(t, dir, doc)
			return nil
		},
		"bad-run-url": func(dir string) error {
			doc := dashboardDocument("Safe", strings.Repeat("a", 40), "success", "success")
			doc["run"].(map[string]any)["url"] = "javascript:alert(1)"
			writeDashboardReport(t, dir, doc)
			return nil
		},
		"symlink": func(dir string) error {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			target := filepath.Join(filepath.Dir(dir), "target.json")
			doc, _ := json.Marshal(dashboardDocument("Safe", strings.Repeat("a", 40), "success", "success"))
			if err := os.WriteFile(target, doc, 0o644); err != nil {
				return err
			}
			return os.Symlink(target, filepath.Join(dir, DashboardFileName))
		},
		"oversized": func(dir string) error {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dir, DashboardFileName), []byte(strings.Repeat(" ", maxDashboardReportBytes+1)), 0o644)
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			reportDir := filepath.Join(root, "report")
			if err := setup(reportDir); err != nil {
				t.Fatal(err)
			}
			if err := AssembleSite(AssembleOptions{
				Report: reportDir, Output: filepath.Join(root, "site"), Kind: "nightly",
			}); err == nil {
				t.Fatal("expected invalid dashboard report to fail")
			}
		})
	}
}

func TestRootIndexReportCardsUseReadableMetadataAndSafeLinks(t *testing.T) {
	root := t.TempDir()
	reportDir := filepath.Join(root, "report")
	doc := dashboardDocument("Scannable report", "f9e8d7c6b5a4938271605f4e3d2c1b0a99887766", "failure", "failure")
	writeDashboardReport(t, reportDir, doc)
	output := filepath.Join(root, "site")
	if err := AssembleSite(AssembleOptions{
		Report:    reportDir,
		Output:    output,
		Kind:      "pr",
		PRNumber:  9,
		UpdatedAt: time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(output, indexFileName))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{
		`<time datetime="2026-12-25T10:00:00Z" title="2026-12-25T10:00:00Z">Dec 25, 2026, 10:00 UTC</time>`,
		`<span class="meta-label">Candidate</span> <code title="f9e8d7c6b5a4938271605f4e3d2c1b0a99887766">f9e8d7c6b5a4</code>`,
		`<span class="meta-label">Ref</span> <code>feat/x</code>`,
		`<span class="meta-label">Screenshots</span> unavailable`,
		`<a href="https://github.com/example-org/example-app/actions/runs/100" target="_blank" rel="noopener noreferrer">Workflow run #100</a>`,
		`<span class="status-pill status-failure">failure</span>`,
		`<a href="pr/9/">Open report</a>`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("root index missing %q", want)
		}
	}
	meta := loadReportMeta(filepath.Join(output, "pr", "9"))
	if meta.CandidateRef != "feat/x" || meta.RunID != 100 || meta.RunURL == "" {
		t.Fatalf("meta lost run/candidate metadata: %+v", meta)
	}
	if meta.GeneratedAt != "2026-12-25T10:00:00Z" {
		t.Fatalf("meta lost generated timestamp: %+v", meta)
	}
	if _, ok := humanTimestampUTC("2026-12-25T12:00:00+02:00"); !ok {
		t.Fatal("expected offset timestamp to format")
	}
	if got, _ := humanTimestampUTC("2026-12-25T12:00:00+02:00"); got != "Dec 25, 2026, 10:00 UTC" {
		t.Fatalf("UTC conversion = %q", got)
	}
}

func TestRootIndexEmptyPullRequestStatePointsToNightlyWhenAvailable(t *testing.T) {
	root := t.TempDir()
	nightlyReport := filepath.Join(root, "nightly-report")
	writeTestReport(t, nightlyReport, "2026-12-25T10:00:00Z", 1)
	output := filepath.Join(root, "site")
	if err := AssembleSite(AssembleOptions{
		Report:    nightlyReport,
		Output:    output,
		Kind:      "nightly",
		UpdatedAt: time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(output, indexFileName))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{
		`No pull request reports have been published yet. Open the <a href="nightly/">latest nightly report</a>.`,
		`Status not recorded`,
		`<span class="meta-label">Screenshots</span> 0 changed · 0 new · 0 removed · 1 unchanged · 1 total`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("nightly-only index missing %q: %s", want, text)
		}
	}
}
