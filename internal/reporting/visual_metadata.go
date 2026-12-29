package reporting

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/peterjokumsen/ci-reporting/internal/screenshotreport"
)

// VisualOptions configures repository-specific visual metadata generation. It
// combines baseline selection, expected coverage and capture/comparison results
// into the generic build metadata and the dashboard visual evidence.
type VisualOptions struct {
	BaselineSelectionPath string
	ExpectedCoveragePath  string
	ScreenshotsDir        string
	ContextPath           string
	JobsPath              string
	CaptureJob            string
	CaptureResult         string
	CompareResult         string
	MetadataOutputPath    string
	EvidenceOutputPath    string
}

// GenerateVisualMetadata derives truthful capture, baseline and comparison
// provenance from evidence. It never converts a missing baseline or failed
// comparison into a comparable success.
func GenerateVisualMetadata(opts VisualOptions) (VisualEvidence, screenshotreport.ReportMetadata, error) {
	var evidence VisualEvidence
	var metadata screenshotreport.ReportMetadata
	context, err := loadOptionalContext(opts.ContextPath)
	if err != nil {
		return evidence, metadata, err
	}
	baseline, baselineLabel, baselineReason, err := loadBaselineSelection(opts.BaselineSelectionPath)
	if err != nil {
		return evidence, metadata, err
	}
	expected, expectedAvailable, err := loadExpectedCoverageConfig(opts.ExpectedCoveragePath)
	if err != nil {
		return evidence, metadata, err
	}
	captureResult, captureReason, err := resolveCaptureResult(opts, context)
	if err != nil {
		return evidence, metadata, err
	}
	actualCount, missing := inspectScreenshots(opts.ScreenshotsDir, expected)
	captureStatus, captureComplete, captureDetail := resolveCapture(captureResult, captureReason, expectedAvailable, len(expected), actualCount, missing)
	comparisonStatus, comparisonComplete, comparisonComparable, comparisonReason := resolveComparison(
		baseline.Status, baselineReason, opts.CompareResult,
	)
	overallStatus := resolveVisualStatus(captureStatus, captureComplete, comparisonStatus)
	overallReason := comparisonReason
	if overallReason == nil {
		overallReason = captureDetail
	}
	evidence = VisualEvidence{
		Status: overallStatus,
		Scope:  "full",
		Reason: overallReason,
		Baseline: VisualBaseline{
			Status:     mapBaselineStatus(baseline.Status),
			Label:      baselineLabel,
			Reason:     stringPointerOrNil(baselineReason),
			Provenance: convertBaselineRun(baseline.Run),
		},
		Capture: VisualCapture{
			Status:   captureStatus,
			Scope:    "full",
			Complete: captureComplete,
		},
		Comparison: VisualComparison{
			Status:     comparisonStatus,
			Complete:   comparisonComplete,
			Comparable: comparisonComparable,
			Reason:     comparisonReason,
		},
	}
	baselineManifestReason := ""
	if baseline.Status != screenshotreport.BaselineStatusAvailable {
		baselineManifestReason = baselineReason
	}
	metadata = screenshotreport.ReportMetadata{
		Baseline: &screenshotreport.Baseline{
			Label:  baselineLabel,
			Reason: baselineManifestReason,
			Run:    baseline.Run,
		},
		Current:    convertCurrentContext(context, captureStatus),
		Capture:    &screenshotreport.CaptureInfo{Status: captureStatus, Scope: "full", Complete: captureComplete},
		Comparison: &screenshotreport.ComparisonInfo{Status: comparisonStatus, Complete: comparisonComplete},
	}
	if strings.TrimSpace(opts.MetadataOutputPath) != "" {
		if err := writeJSON(opts.MetadataOutputPath, metadata); err != nil {
			return evidence, metadata, err
		}
	}
	if strings.TrimSpace(opts.EvidenceOutputPath) != "" {
		if err := writeJSON(opts.EvidenceOutputPath, evidence); err != nil {
			return evidence, metadata, err
		}
	}
	return evidence, metadata, nil
}

func loadOptionalContext(path string) (Context, error) {
	var context Context
	if strings.TrimSpace(path) == "" {
		return context, nil
	}
	found, err := readOptionalJSON(path, &context)
	if err != nil {
		return context, fmt.Errorf("load visual context: %w", err)
	}
	if !found {
		return Context{}, nil
	}
	return context, nil
}

const baselineSelectionMissing = "baseline-selection-missing"

func missingBaselineSelection(defaultLabel string) (screenshotreport.BaselineSelection, string, string, error) {
	return screenshotreport.BaselineSelection{
		Status: screenshotreport.BaselineStatusUnavailable,
		Label:  defaultLabel,
		Reason: baselineSelectionMissing,
	}, defaultLabel, baselineSelectionMissing, nil
}

func loadBaselineSelection(path string) (screenshotreport.BaselineSelection, string, string, error) {
	defaultLabel := "unavailable (baseline selection evidence unavailable)"
	if strings.TrimSpace(path) == "" {
		return missingBaselineSelection(defaultLabel)
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return missingBaselineSelection(defaultLabel)
	}
	if err != nil {
		return screenshotreport.BaselineSelection{}, "", "", err
	}
	var selection screenshotreport.BaselineSelection
	if err := json.Unmarshal(data, &selection); err != nil {
		return screenshotreport.BaselineSelection{}, "", "", fmt.Errorf("parse baseline selection: %w", err)
	}
	label := strings.TrimSpace(selection.Label)
	if label == "" {
		label = defaultLabel
	}
	reason := strings.TrimSpace(selection.Reason)
	if selection.Status == "" {
		selection.Status = screenshotreport.BaselineStatusUnavailable
		if reason == "" {
			reason = "baseline-status-unknown"
		}
	}
	if reason == "" && selection.Status != screenshotreport.BaselineStatusAvailable {
		reason = "baseline-unavailable"
	}
	selection.Label = label
	selection.Reason = reason
	return selection, label, reason, nil
}

func loadExpectedCoverageConfig(path string) ([]screenshotreport.ExpectedScenario, bool, error) {
	if strings.TrimSpace(path) == "" {
		return nil, false, nil
	}
	scenarios, err := screenshotreport.LoadExpectedCoverage(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return scenarios, true, nil
}

func resolveCaptureResult(opts VisualOptions, context Context) (string, string, error) {
	result := strings.ToLower(strings.TrimSpace(opts.CaptureResult))
	if result != "" {
		return result, "capture result: " + result, nil
	}
	if strings.TrimSpace(opts.JobsPath) == "" {
		return "unknown", "capture result was not provided", nil
	}
	var document jobsDocument
	found, err := readOptionalJSON(opts.JobsPath, &document)
	if err != nil {
		return "", "", fmt.Errorf("load jobs evidence for capture result: %w", err)
	}
	if !found {
		return "unknown", "jobs evidence unavailable", nil
	}
	captureJob := strings.TrimSpace(opts.CaptureJob)
	if captureJob == "" {
		captureJob = "e2e"
	}
	for _, job := range document.Jobs {
		if job.Name == captureJob {
			if !strings.EqualFold(job.Status, "completed") {
				return "unknown", captureJob + " job not completed", nil
			}
			return strings.ToLower(strings.TrimSpace(job.Conclusion)), captureJob + " job conclusion: " + job.Conclusion, nil
		}
	}
	return "unknown", captureJob + " job record missing", nil
}

func inspectScreenshots(dir string, expected []screenshotreport.ExpectedScenario) (int, []string) {
	actual := map[string]bool{}
	if strings.TrimSpace(dir) != "" {
		root := filepath.Clean(dir)
		_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".png") {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return nil
			}
			parts := strings.Split(filepath.ToSlash(rel), "/")
			if len(parts) != 3 {
				return nil
			}
			state := strings.TrimSuffix(parts[2], filepath.Ext(parts[2]))
			actual[parts[0]+"/"+parts[1]+"/"+state] = true
			return nil
		})
	}
	missing := []string{}
	for _, scenario := range expected {
		key := scenario.App + "/" + scenario.Device + "/" + scenario.State
		if !actual[key] {
			missing = append(missing, key)
		}
	}
	return len(actual), missing
}

func resolveCapture(result, reason string, expectedAvailable bool, expectedCount, actualCount int, missing []string) (string, *bool, *string) {
	switch result {
	case "success", "succeeded":
		return resolveSuccessfulCapture(expectedAvailable, expectedCount, actualCount, missing)
	case "failure", "failed", "timed_out", "startup_failure":
		detail := nonEmptyReason(reason, "screenshot capture job failed")
		return "failed", boolPtr(false), &detail
	case "skipped":
		detail := nonEmptyReason(reason, "screenshot capture job was skipped")
		return statusNotRun, boolPtr(false), &detail
	case "cancelled":
		detail := nonEmptyReason(reason, "screenshot capture job was cancelled")
		return statusNotRun, boolPtr(false), &detail
	default:
		detail := nonEmptyReason(reason, "screenshot capture outcome is unknown")
		return "unknown", nil, &detail
	}
}

func resolveSuccessfulCapture(expectedAvailable bool, expectedCount, actualCount int, missing []string) (string, *bool, *string) {
	if !expectedAvailable {
		if actualCount == 0 {
			detail := "screenshot capture succeeded without screenshot artifacts"
			return "failed", boolPtr(false), &detail
		}
		detail := "expected coverage configuration unavailable"
		return "succeeded", nil, &detail
	}
	if expectedCount > 0 && len(missing) == 0 {
		return "succeeded", boolPtr(true), nil
	}
	detail := fmt.Sprintf("%d expected screenshot scenario(s) missing", len(missing))
	if expectedCount == 0 {
		detail = "expected coverage configuration contains no scenarios"
	}
	return "partial", boolPtr(false), &detail
}

func nonEmptyReason(reason, fallback string) string {
	if reason != "" {
		return reason
	}
	return fallback
}

func resolveComparison(baselineStatus, baselineReason, compareResult string) (string, *bool, *bool, *string) {
	reason := baselineReason
	if reason == "" {
		reason = "baseline is unavailable"
	}
	switch baselineStatus {
	case screenshotreport.BaselineStatusAvailable:
		switch strings.ToLower(strings.TrimSpace(compareResult)) {
		case "success", "succeeded":
			return "compared", boolPtr(true), boolPtr(true), nil
		case "failure", "failed":
			detail := "visual comparison command failed"
			return "failed", boolPtr(false), boolPtr(false), &detail
		case "skipped":
			detail := "visual comparison was not run"
			return statusNotRun, boolPtr(false), boolPtr(false), &detail
		case "cancelled":
			detail := "visual comparison was cancelled"
			return "unavailable", boolPtr(false), boolPtr(false), &detail
		default:
			detail := "visual comparison outcome is unknown"
			return "unknown", boolPtr(false), boolPtr(false), &detail
		}
	case screenshotreport.BaselineStatusAwaiting:
		return "awaiting-baseline", boolPtr(false), boolPtr(false), &reason
	default:
		return "unavailable", boolPtr(false), boolPtr(false), &reason
	}
}

func resolveVisualStatus(captureStatus string, captureComplete *bool, comparisonStatus string) string {
	if captureStatus == "failed" {
		return "failed"
	}
	if comparisonStatus == "failed" {
		return "failed"
	}
	if comparisonStatus == "compared" {
		if captureComplete != nil && *captureComplete && captureStatus == "succeeded" {
			return "compared"
		}
		return "partial"
	}
	return comparisonStatus
}

func mapBaselineStatus(status string) string {
	switch status {
	case screenshotreport.BaselineStatusAvailable:
		return "valid"
	case screenshotreport.BaselineStatusAwaiting:
		return "awaiting"
	default:
		return "unavailable"
	}
}

func convertBaselineRun(run *screenshotreport.RunProvenance) *VisualProvenance {
	if run == nil {
		return nil
	}
	provenance := &VisualProvenance{
		RunURL:     run.RunURL,
		Commit:     run.Commit,
		Branch:     run.Branch,
		Status:     optionalString(run.Status),
		Scope:      optionalString(run.Scope),
		CapturedAt: optionalString(run.CapturedAt),
	}
	if run.Attempt > 0 {
		provenance.Attempt = intPtr(run.Attempt)
	}
	if run.PullRequest > 0 {
		provenance.PullRequest = intPtr(run.PullRequest)
	}
	if parsed, ok := parseRunIDValue(run.RunID); ok {
		provenance.RunID = int64Ptr(parsed)
	}
	return provenance
}

func parseRunIDValue(value any) (int64, bool) {
	switch typed := value.(type) {
	case float64:
		if typed >= 0 && typed == float64(int64(typed)) {
			return int64(typed), true
		}
	case int:
		if typed >= 0 {
			return int64(typed), true
		}
	case int64:
		if typed >= 0 {
			return typed, true
		}
	case string:
		return parseNonNegativeInt(strings.TrimSpace(typed))
	}
	return 0, false
}

func convertCurrentContext(context Context, captureStatus string) *screenshotreport.RunProvenance {
	if context.RunID <= 0 && context.HeadSHA == "" && context.RunURL == "" {
		return nil
	}
	status := "unknown"
	switch captureStatus {
	case "succeeded":
		status = "succeeded"
	case "partial":
		status = "partial"
	case "failed":
		status = "failed"
	case statusNotRun:
		status = statusNotRun
	}
	provenance := &screenshotreport.RunProvenance{
		Attempt: context.Attempt,
		RunURL:  context.RunURL,
		Commit:  context.HeadSHA,
		Branch:  context.Ref,
		Status:  status,
		Scope:   "full",
	}
	if context.RunID > 0 {
		provenance.RunID = context.RunID
	}
	if context.PullRequest != nil && *context.PullRequest > 0 {
		provenance.PullRequest = *context.PullRequest
	}
	return provenance
}

func stringPointerOrNil(value string) *string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return &value
}
