package reporting

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peterjokumsen/ci-reporting/internal/screenshotreport"
)

func writeScenarioFile(t *testing.T, root, app, device, state string) {
	t.Helper()
	path := filepath.Join(root, app, device, state+".png")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func expectedFile(t *testing.T, dir string, states ...string) string {
	t.Helper()
	scenarios := make([]map[string]any, 0, len(states))
	for _, state := range states {
		scenarios = append(scenarios, map[string]any{
			"platform": "web", "app": "ci-report-viewer", "device": "desktop-1280",
			"state": state, "theme": "light",
		})
	}
	path := filepath.Join(dir, "expected-coverage.json")
	writeFixtureJSON(t, path, map[string]any{"expected": scenarios})
	return path
}

func baseVisualFixture(t *testing.T) (string, VisualOptions) {
	t.Helper()
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	writeFixtureJSON(t, contextPath, map[string]any{
		"repository": "peterjokumsen/ci-reporting", "headSha": strings.Repeat("a", 40),
		"ref": "feat/x", "pullRequest": 61, "runId": 500, "attempt": 1,
		"runUrl": "https://github.com/peterjokumsen/ci-reporting/actions/runs/500",
	})
	screenshots := filepath.Join(dir, "screenshots")
	writeScenarioFile(t, screenshots, "ci-report-viewer", "desktop-1280", "overview-light")
	baselinePath := filepath.Join(dir, "baseline.json")
	writeFixtureJSON(t, baselinePath, map[string]any{
		"status": "available", "label": "ci.yml run #400", "reason": "available",
		"workflow": "ci.yml",
		"run": map[string]any{
			"runId": 400, "attempt": 2, "runUrl": "https://github.com/peterjokumsen/ci-reporting/actions/runs/400",
			"commit": strings.Repeat("c", 40), "branch": "main",
			"capturedAt": "2026-12-27T10:00:00Z", "status": "succeeded", "scope": "full",
		},
	})
	opts := VisualOptions{
		BaselineSelectionPath: baselinePath,
		ExpectedCoveragePath:  expectedFile(t, dir, "overview-light"),
		ScreenshotsDir:        screenshots,
		ContextPath:           contextPath,
		CaptureResult:         "success",
		CompareResult:         "success",
		MetadataOutputPath:    filepath.Join(dir, "metadata.json"),
		EvidenceOutputPath:    filepath.Join(dir, "visual-evidence.json"),
	}
	return dir, opts
}

func TestGenerateVisualMetadataAvailableBaseline(t *testing.T) {
	dir, opts := baseVisualFixture(t)
	evidence, metadata, err := GenerateVisualMetadata(opts)
	if err != nil {
		t.Fatal(err)
	}
	if evidence.Status != "compared" || evidence.Baseline.Status != "valid" || evidence.Capture.Status != "succeeded" || evidence.Capture.Complete == nil || !*evidence.Capture.Complete {
		t.Fatalf("evidence = %+v", evidence)
	}
	if evidence.Comparison.Status != "compared" || evidence.Comparison.Complete == nil || !*evidence.Comparison.Complete || evidence.Comparison.Comparable == nil || !*evidence.Comparison.Comparable {
		t.Fatalf("comparison = %+v", evidence.Comparison)
	}
	if evidence.Baseline.Provenance == nil || evidence.Baseline.Provenance.RunID == nil || *evidence.Baseline.Provenance.RunID != 400 || evidence.Baseline.Provenance.CapturedAt == nil || evidence.Baseline.Provenance.Attempt == nil || *evidence.Baseline.Provenance.Attempt != 2 {
		t.Fatalf("baseline provenance = %+v", evidence.Baseline.Provenance)
	}
	if metadata.Baseline == nil || metadata.Baseline.Label != "ci.yml run #400" || metadata.Baseline.Run == nil {
		t.Fatalf("metadata baseline = %+v", metadata.Baseline)
	}
	if metadata.Current == nil || metadata.Current.RunID != int64(500) || metadata.Current.PullRequest != 61 || metadata.Current.Commit != strings.Repeat("a", 40) || metadata.Current.Status != "succeeded" {
		t.Fatalf("metadata current = %+v", metadata.Current)
	}
	if metadata.Current.Attempt != 1 {
		t.Fatalf("metadata current attempt = %+v", metadata.Current)
	}
	if metadata.Capture == nil || metadata.Capture.Status != "succeeded" || metadata.Capture.Complete == nil || !*metadata.Capture.Complete {
		t.Fatalf("metadata capture = %+v", metadata.Capture)
	}
	if metadata.Comparison == nil || metadata.Comparison.Status != "compared" || metadata.Comparison.Complete == nil || !*metadata.Comparison.Complete {
		t.Fatalf("metadata comparison = %+v", metadata.Comparison)
	}
	for _, name := range []string{"metadata.json", "visual-evidence.json"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("missing output %s: %v", name, err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "metadata.json"))
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"baseline", "current", "capture", "comparison"} {
		if _, ok := decoded[key]; !ok {
			t.Errorf("metadata missing %s", key)
		}
	}
}

func TestGenerateVisualMetadataPartialAndMissingCoverage(t *testing.T) {
	_, opts := baseVisualFixture(t)
	dir := filepath.Dir(opts.BaselineSelectionPath)
	opts.ExpectedCoveragePath = expectedFile(t, dir, "overview-light", "matrix-light")
	evidence, metadata, err := GenerateVisualMetadata(opts)
	if err != nil {
		t.Fatal(err)
	}
	if evidence.Capture.Status != "partial" || evidence.Capture.Complete == nil || *evidence.Capture.Complete {
		t.Fatalf("partial capture = %+v", evidence.Capture)
	}
	if evidence.Status != "partial" || evidence.Reason == nil || !strings.Contains(*evidence.Reason, "1 expected screenshot") {
		t.Fatalf("partial visual = %+v", evidence)
	}
	if metadata.Capture.Status != "partial" || metadata.Current.Status != "partial" {
		t.Fatalf("metadata = %+v %+v", metadata.Capture, metadata.Current)
	}
	if metadata.Comparison.Status != "compared" {
		t.Fatalf("comparison should still report compared: %+v", metadata.Comparison)
	}

	_, missingOpts := baseVisualFixture(t)
	missingOpts.ExpectedCoveragePath = filepath.Join(dir, "missing-expected.json")
	missingEvidence, missingMetadata, err := GenerateVisualMetadata(missingOpts)
	if err != nil {
		t.Fatal(err)
	}
	if missingEvidence.Capture.Status != "succeeded" || missingEvidence.Capture.Complete != nil {
		t.Fatalf("missing expected coverage must not claim completeness: %+v", missingEvidence.Capture)
	}
	if missingMetadata.Capture.Complete != nil {
		t.Fatalf("metadata capture completeness = %+v", missingMetadata.Capture)
	}
	if missingEvidence.Reason == nil || !strings.Contains(*missingEvidence.Reason, "expected coverage configuration unavailable") {
		t.Fatalf("reason = %+v", missingEvidence.Reason)
	}
}

func TestGenerateVisualMetadataBaselineStates(t *testing.T) {
	cases := []struct {
		name           string
		selection      map[string]any
		compareResult  string
		wantBaseline   string
		wantComparison string
		wantVisual     string
		wantReason     string
	}{
		{
			name: "awaiting baseline",
			selection: map[string]any{
				"status": "awaiting-baseline", "label": "none (first run - no baseline yet)", "reason": "no-prior-baseline",
			},
			compareResult: "success", wantBaseline: "awaiting", wantComparison: "awaiting-baseline",
			wantVisual: "awaiting-baseline", wantReason: "no-prior-baseline",
		},
		{
			name: "expired baseline",
			selection: map[string]any{
				"status": "unavailable", "label": "unavailable (baseline artifact missing or expired)", "reason": "artifact-expired",
			},
			compareResult: "success", wantBaseline: "unavailable", wantComparison: "unavailable",
			wantVisual: "unavailable", wantReason: "artifact-expired",
		},
		{
			name: "incompatible baseline",
			selection: map[string]any{
				"status": "unavailable", "label": "unavailable (baseline artifact incompatible)", "reason": "artifact-incompatible",
			},
			compareResult: "success", wantBaseline: "unavailable", wantComparison: "unavailable",
			wantVisual: "unavailable", wantReason: "artifact-incompatible",
		},
		{
			name: "empty status",
			selection: map[string]any{
				"status": "", "label": "", "reason": "",
			},
			compareResult: "success", wantBaseline: "unavailable", wantComparison: "unavailable",
			wantVisual: "unavailable", wantReason: "baseline-status-unknown",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, opts := baseVisualFixture(t)
			writeFixtureJSON(t, opts.BaselineSelectionPath, testCase.selection)
			opts.CompareResult = testCase.compareResult
			evidence, metadata, err := GenerateVisualMetadata(opts)
			if err != nil {
				t.Fatal(err)
			}
			if evidence.Baseline.Status != testCase.wantBaseline || evidence.Comparison.Status != testCase.wantComparison || evidence.Status != testCase.wantVisual {
				t.Fatalf("evidence = %+v", evidence)
			}
			if evidence.Comparison.Reason == nil || *evidence.Comparison.Reason != testCase.wantReason {
				t.Fatalf("reason = %+v", evidence.Comparison.Reason)
			}
			if evidence.Comparison.Comparable == nil || *evidence.Comparison.Comparable {
				t.Fatalf("baseline problems must not be comparable: %+v", evidence.Comparison)
			}
			wantLabel, _ := testCase.selection["label"].(string)
			if metadata.Comparison.Status != testCase.wantComparison || metadata.Baseline.Label == "" ||
				(wantLabel != "" && metadata.Baseline.Label != wantLabel) ||
				metadata.Baseline.Reason != testCase.wantReason {
				t.Fatalf("metadata = %+v %+v", metadata.Baseline, metadata.Comparison)
			}
			if testCase.wantReason == "artifact-incompatible" {
				if evidence.Baseline.Reason == nil || *evidence.Baseline.Reason != "artifact-incompatible" ||
					evidence.Comparison.Reason == nil || *evidence.Comparison.Reason != "artifact-incompatible" {
					t.Fatalf("incompatible reason did not propagate: baseline=%+v comparison=%+v", evidence.Baseline, evidence.Comparison)
				}
				if strings.Contains(evidence.Baseline.Label, "missing or expired") {
					t.Fatalf("incompatible label is inaccurate: %q", evidence.Baseline.Label)
				}
			}
		})
	}
}

func TestGenerateVisualMetadataComparisonAndCaptureFailures(t *testing.T) {
	_, opts := baseVisualFixture(t)
	opts.CompareResult = "failure"
	evidence, _, err := GenerateVisualMetadata(opts)
	if err != nil {
		t.Fatal(err)
	}
	if evidence.Comparison.Status != "failed" || evidence.Status != "failed" {
		t.Fatalf("compare failure = %+v", evidence)
	}
	opts.CompareResult = "skipped"
	evidence, _, err = GenerateVisualMetadata(opts)
	if err != nil {
		t.Fatal(err)
	}
	if evidence.Comparison.Status != "not-run" || evidence.Comparison.Comparable == nil || *evidence.Comparison.Comparable {
		t.Fatalf("compare skipped = %+v", evidence.Comparison)
	}
	opts.CompareResult = "cancelled"
	evidence, _, err = GenerateVisualMetadata(opts)
	if err != nil {
		t.Fatal(err)
	}
	if evidence.Comparison.Status != "unavailable" {
		t.Fatalf("compare cancelled = %+v", evidence.Comparison)
	}
	opts.CompareResult = "weird"
	evidence, _, err = GenerateVisualMetadata(opts)
	if err != nil {
		t.Fatal(err)
	}
	if evidence.Comparison.Status != "unknown" {
		t.Fatalf("compare unknown = %+v", evidence.Comparison)
	}

	opts.CompareResult = "success"
	for _, result := range []struct {
		input      string
		wantStatus string
		wantVisual string
	}{
		{"failure", "failed", "failed"},
		{"skipped", "not-run", "compared"},
		{"cancelled", "not-run", "compared"},
		{"unknown", "unknown", "partial"},
	} {
		t.Run(result.input, func(t *testing.T) {
			opts.CaptureResult = result.input
			evidence, metadata, err := GenerateVisualMetadata(opts)
			if err != nil {
				t.Fatal(err)
			}
			if evidence.Capture.Status != result.wantStatus {
				t.Fatalf("capture = %+v", evidence.Capture)
			}
			if metadata.Current.Status == "" {
				t.Fatalf("current provenance status missing: %+v", metadata.Current)
			}
			if result.input == "failure" && evidence.Capture.Complete == nil || result.input == "failure" && *evidence.Capture.Complete {
				t.Fatalf("failure must be incomplete: %+v", evidence.Capture)
			}
		})
	}
}

func TestGenerateVisualMetadataEmptyCaptureNeverReportsCompleteComparison(t *testing.T) {
	for _, expectedAvailable := range []bool{false, true} {
		t.Run(map[bool]string{false: "without-expected", true: "with-expected"}[expectedAvailable], func(t *testing.T) {
			dir, opts := baseVisualFixture(t)
			opts.ScreenshotsDir = filepath.Join(dir, "empty-screenshots")
			if err := os.MkdirAll(opts.ScreenshotsDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if !expectedAvailable {
				opts.ExpectedCoveragePath = ""
			}
			evidence, metadata, err := GenerateVisualMetadata(opts)
			if err != nil {
				t.Fatal(err)
			}
			if evidence.Comparison.Status != "not-run" || evidence.Comparison.Complete == nil ||
				*evidence.Comparison.Complete || evidence.Comparison.Comparable == nil || *evidence.Comparison.Comparable ||
				evidence.Comparison.Reason == nil || *evidence.Comparison.Reason != "no-current-screenshots" {
				t.Fatalf("evidence comparison = %+v", evidence.Comparison)
			}
			if metadata.Comparison == nil || metadata.Comparison.Status != "not-run" || metadata.Comparison.Complete == nil ||
				*metadata.Comparison.Complete || metadata.Comparison.Reason != "no-current-screenshots" {
				t.Fatalf("metadata comparison = %+v", metadata.Comparison)
			}
		})
	}
}

func TestGenerateVisualMetadataInferredCaptureAndErrors(t *testing.T) {
	_, opts := baseVisualFixture(t)
	dir := filepath.Dir(opts.BaselineSelectionPath)
	jobsPath := filepath.Join(dir, "jobs.json")
	opts.CaptureResult = ""
	opts.JobsPath = jobsPath
	writeFixtureJSON(t, jobsPath, map[string]any{"jobs": []any{
		map[string]any{"name": "e2e", "status": "completed", "conclusion": "skipped"},
	}})
	evidence, _, err := GenerateVisualMetadata(opts)
	if err != nil {
		t.Fatal(err)
	}
	if evidence.Capture.Status != "not-run" {
		t.Fatalf("inferred skipped capture = %+v", evidence.Capture)
	}
	writeFixtureJSON(t, jobsPath, map[string]any{"jobs": []any{
		map[string]any{"name": "e2e", "status": "in_progress"},
	}})
	evidence, _, err = GenerateVisualMetadata(opts)
	if err != nil {
		t.Fatal(err)
	}
	if evidence.Capture.Status != "unknown" {
		t.Fatalf("inferred incomplete job = %+v", evidence.Capture)
	}
	writeFixtureJSON(t, jobsPath, map[string]any{"jobs": []any{}})
	evidence, _, err = GenerateVisualMetadata(opts)
	if err != nil {
		t.Fatal(err)
	}
	if evidence.Capture.Status != "unknown" {
		t.Fatalf("inferred missing job = %+v", evidence.Capture)
	}
	opts.JobsPath = filepath.Join(dir, "missing-jobs.json")
	evidence, _, err = GenerateVisualMetadata(opts)
	if err != nil {
		t.Fatal(err)
	}
	if evidence.Capture.Status != "unknown" {
		t.Fatalf("missing jobs file = %+v", evidence.Capture)
	}
	opts.JobsPath = ""
	opts.CaptureResult = "success"
	opts.ScreenshotsDir = filepath.Join(dir, "empty-screenshots")
	opts.ExpectedCoveragePath = ""
	evidence, _, err = GenerateVisualMetadata(opts)
	if err != nil {
		t.Fatal(err)
	}
	if evidence.Capture.Status != "failed" {
		t.Fatalf("successful job without screenshot artifacts must fail capture: %+v", evidence.Capture)
	}

	opts.ExpectedCoveragePath = filepath.Join(dir, "bad-expected.json")
	writeFixtureFile(t, opts.ExpectedCoveragePath, "not json")
	if _, _, err := GenerateVisualMetadata(opts); err == nil {
		t.Fatal("invalid expected coverage should fail")
	}
	opts.ExpectedCoveragePath = expectedFile(t, dir, "overview-light")
	opts.BaselineSelectionPath = filepath.Join(dir, "bad-baseline.json")
	writeFixtureFile(t, opts.BaselineSelectionPath, "not json")
	if _, _, err := GenerateVisualMetadata(opts); err == nil {
		t.Fatal("invalid baseline selection should fail")
	}
	opts.BaselineSelectionPath = filepath.Join(dir, "missing-baseline.json")
	evidence, _, err = GenerateVisualMetadata(opts)
	if err != nil {
		t.Fatal(err)
	}
	if evidence.Baseline.Status != "unavailable" || evidence.Baseline.Reason == nil || *evidence.Baseline.Reason != "baseline-selection-missing" {
		t.Fatalf("missing baseline selection = %+v", evidence.Baseline)
	}
	opts.BaselineSelectionPath = baseVisualFixturePath(t, dir)
	opts.ContextPath = filepath.Join(dir, "bad-context.json")
	writeFixtureFile(t, opts.ContextPath, "not json")
	if _, _, err := GenerateVisualMetadata(opts); err == nil {
		t.Fatal("invalid context should fail")
	}
	opts.ContextPath = ""
	opts.ScreenshotsDir = ""
	opts.CaptureResult = "success"
	opts.ExpectedCoveragePath = ""
	evidence, _, err = GenerateVisualMetadata(opts)
	if err != nil {
		t.Fatal(err)
	}
	if evidence.Capture.Status != "failed" {
		t.Fatalf("no screenshots and no expected config = %+v", evidence.Capture)
	}
}

func baseVisualFixturePath(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "baseline.json")
	writeFixtureJSON(t, path, map[string]any{
		"status": "available", "label": "ci.yml run #400", "reason": "available",
	})
	return path
}

func TestVisualHelpers(t *testing.T) {
	if mapBaselineStatus("available") != "valid" || mapBaselineStatus("awaiting-baseline") != "awaiting" || mapBaselineStatus("weird") != "unavailable" {
		t.Fatal("unexpected baseline status mapping")
	}
	if convertBaselineRun(nil) != nil {
		t.Fatal("nil baseline run should stay nil")
	}
	converted := convertBaselineRun(&screenshotreport.RunProvenance{
		RunID: 42, Attempt: 2, RunURL: "https://github.com/peterjokumsen/ci-reporting/actions/runs/42",
		Commit: strings.Repeat("c", 40), Branch: "main", Status: "succeeded", Scope: "full",
	})
	if converted == nil || converted.RunID == nil || *converted.RunID != 42 || converted.Attempt == nil || *converted.Attempt != 2 || converted.Status == nil {
		t.Fatalf("expected converted provenance: %+v", converted)
	}
	converted = convertBaselineRun(&screenshotreport.RunProvenance{RunID: "not-a-number"})
	if converted == nil || converted.RunID != nil {
		t.Fatalf("invalid string run id should not be fabricated: %+v", converted)
	}
	if _, ok := parseRunIDValue("42"); !ok {
		t.Fatal("string run id should parse")
	}
	if _, ok := parseRunIDValue(float64(42)); !ok {
		t.Fatal("float run id should parse")
	}
	if _, ok := parseRunIDValue(int(42)); !ok {
		t.Fatal("int run id should parse")
	}
	if _, ok := parseRunIDValue(int64(42)); !ok {
		t.Fatal("int64 run id should parse")
	}
	if _, ok := parseRunIDValue(-1); ok {
		t.Fatal("negative run id should not parse")
	}
	if convertCurrentContext(Context{}, "succeeded", "full") != nil {
		t.Fatal("empty context should stay nil")
	}
	if stringPointerOrNil("") != nil || stringPointerOrNil("x") == nil {
		t.Fatal("stringPointerOrNil behavior")
	}
}
