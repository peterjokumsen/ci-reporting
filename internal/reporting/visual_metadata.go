package reporting

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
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
	Scope                 string
	MetadataOutputPath    string
	EvidenceOutputPath    string
}

// GenerateVisualMetadata derives truthful capture, baseline and comparison
// provenance from evidence. It never converts a missing baseline or failed
// comparison into a comparable success.
func GenerateVisualMetadata(opts VisualOptions) (VisualEvidence, screenshotreport.ReportMetadata, error) {
	var evidence VisualEvidence
	var metadata screenshotreport.ReportMetadata
	scope := strings.TrimSpace(strings.ToLower(opts.Scope))
	if scope == "" {
		scope = "full"
	}
	if scope != "full" && scope != "affected" {
		return evidence, metadata, fmt.Errorf("visual scope must be full or affected (received: %q)", opts.Scope)
	}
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
	actualKeys, actualByApp := inspectScreenshotKeys(opts.ScreenshotsDir)
	actualCount := len(actualKeys)
	missing := missingExpectedScenariosForScope(expected, actualKeys, actualByApp, scope)
	expectedCount := len(expected)
	if scope == "affected" {
		expectedCount = countExpectedScenariosForApps(expected, actualByApp)
	}
	captureStatus, captureComplete, captureDetail := resolveCapture(captureResult, captureReason, expectedAvailable, expectedCount, actualCount, missing)
	comparisonStatus, comparisonComplete, comparisonComparable, comparisonReason := resolveComparison(
		baseline, opts.CompareResult, actualCount,
	)
	overallStatus := resolveVisualStatus(captureStatus, captureComplete, comparisonStatus)
	overallReason := comparisonReason
	if overallReason == nil {
		overallReason = captureDetail
	}
	baselineManifest := convertBaselineSelection(baseline, baselineLabel, baselineReason)
	projects, evidenceProjects := deriveProjectVisuals(projectVisualInput{
		context: context, baseline: baseline, baselineManifest: baselineManifest,
		scope: scope, captureStatus: captureStatus, captureDetail: captureDetail,
		expected: expected, expectedAvailable: expectedAvailable, actualByApp: actualByApp,
	})
	evidence = VisualEvidence{
		Status: overallStatus,
		Scope:  scope,
		Reason: overallReason,
		Baseline: VisualBaseline{
			Status:     mapBaselineStatus(baseline.Status),
			Label:      baselineLabel,
			Reason:     stringPointerOrNil(baselineReason),
			Provenance: convertBaselineRun(baseline.Run),
			Projects:   convertBaselineProjects(baseline.Projects),
		},
		Capture: VisualCapture{
			Status:   captureStatus,
			Scope:    scope,
			Complete: captureComplete,
		},
		Comparison: VisualComparison{
			Status:     comparisonStatus,
			Complete:   comparisonComplete,
			Comparable: comparisonComparable,
			Reason:     comparisonReason,
		},
		Projects: evidenceProjects,
	}
	metadata = screenshotreport.ReportMetadata{
		Baseline: baselineManifest,
		Current:  convertCurrentContext(context, captureStatus, scope),
		Capture:  &screenshotreport.CaptureInfo{Status: captureStatus, Scope: scope, Complete: captureComplete},
		Comparison: &screenshotreport.ComparisonInfo{
			Status: comparisonStatus, Complete: comparisonComplete, Reason: stringPointerValue(comparisonReason),
		},
		Projects: projects,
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

const (
	baselineSelectionMissing   = "baseline-selection-missing"
	reasonNoCurrentScreenshots = "no-current-screenshots"
)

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

func inspectScreenshotKeys(dir string) (map[string]bool, map[string]map[string]bool) {
	actual := map[string]bool{}
	byApp := map[string]map[string]bool{}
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
			key := parts[0] + "/" + parts[1] + "/" + state
			actual[key] = true
			if byApp[parts[0]] == nil {
				byApp[parts[0]] = map[string]bool{}
			}
			byApp[parts[0]][key] = true
			return nil
		})
	}
	return actual, byApp
}

func missingExpectedScenariosForScope(
	expected []screenshotreport.ExpectedScenario,
	actual map[string]bool,
	actualByApp map[string]map[string]bool,
	scope string,
) []string {
	missing := []string{}
	for _, scenario := range expected {
		if !expectedScenarioRequiresCapture(scenario) {
			continue
		}
		if scope == "affected" && len(actualByApp[scenario.App]) == 0 {
			continue
		}
		key := scenario.App + "/" + scenario.Device + "/" + scenario.State
		if !actual[key] {
			missing = append(missing, key)
		}
	}
	return missing
}

func countExpectedScenariosForApps(
	expected []screenshotreport.ExpectedScenario,
	apps map[string]map[string]bool,
) int {
	count := 0
	for _, scenario := range expected {
		if !expectedScenarioRequiresCapture(scenario) {
			continue
		}
		if len(apps[scenario.App]) > 0 {
			count++
		}
	}
	return count
}

func expectedScenarioRequiresCapture(scenario screenshotreport.ExpectedScenario) bool {
	switch scenario.Outcome {
	case "not-applicable", "unsupported", "not-run", "unknown":
		return false
	default:
		return true
	}
}

func convertBaselineSelection(
	selection screenshotreport.BaselineSelection,
	label, reason string,
) *screenshotreport.Baseline {
	manifestReason := ""
	if selection.Status != screenshotreport.BaselineStatusAvailable {
		manifestReason = reason
	}
	baseline := &screenshotreport.Baseline{
		Label:        label,
		Reason:       manifestReason,
		Workflow:     selection.Workflow,
		ArtifactName: selection.ArtifactName,
		ArtifactID:   selection.ArtifactID,
		Run:          selection.Run,
	}
	if len(selection.Projects) > 0 {
		baseline.Projects = make([]screenshotreport.ProjectBaseline, 0, len(selection.Projects))
		for _, project := range selection.Projects {
			converted := project
			if converted.Status == screenshotreport.BaselineStatusAvailable {
				converted.Reason = ""
			}
			baseline.Projects = append(baseline.Projects, converted)
		}
	}
	return baseline
}

func convertBaselineProjects(projects []screenshotreport.ProjectBaseline) []VisualBaselineProject {
	if len(projects) == 0 {
		return nil
	}
	converted := make([]VisualBaselineProject, 0, len(projects))
	for _, project := range projects {
		status := mapBaselineStatus(project.Status)
		var reason *string
		if status != "valid" {
			reason = stringPointerOrNil(project.Reason)
		}
		item := VisualBaselineProject{
			App:          project.App,
			Status:       status,
			Label:        project.Label,
			Reason:       reason,
			Workflow:     project.Workflow,
			ArtifactName: project.ArtifactName,
			Provenance:   convertBaselineRun(project.Run),
		}
		if project.ArtifactID > 0 {
			item.ArtifactID = int64Pointer(project.ArtifactID)
		}
		converted = append(converted, item)
	}
	return converted
}

func int64Pointer(value int64) *int64 {
	converted := value
	return &converted
}

func projectBaselineFromSelection(
	app string,
	selection screenshotreport.BaselineSelection,
	top *screenshotreport.Baseline,
) *screenshotreport.Baseline {
	for _, project := range selection.Projects {
		if project.App != app {
			continue
		}
		reason := project.Reason
		if project.Status == screenshotreport.BaselineStatusAvailable {
			reason = ""
		}
		return &screenshotreport.Baseline{
			Label:        project.Label,
			Reason:       reason,
			Workflow:     project.Workflow,
			ArtifactName: project.ArtifactName,
			ArtifactID:   project.ArtifactID,
			Run:          project.Run,
		}
	}
	if len(selection.Projects) == 0 && top != nil {
		copyBaseline := *top
		copyBaseline.Projects = nil
		return &copyBaseline
	}
	return nil
}

type projectVisualInput struct {
	context           Context
	baseline          screenshotreport.BaselineSelection
	baselineManifest  *screenshotreport.Baseline
	scope             string
	captureStatus     string
	captureDetail     *string
	expected          []screenshotreport.ExpectedScenario
	expectedAvailable bool
	actualByApp       map[string]map[string]bool
}

func deriveProjectVisuals(input projectVisualInput) ([]screenshotreport.ProjectVisual, []VisualProject) {
	expectedByApp := expectedScenariosByApp(input.expected)
	ordered := orderedProjectApps(expectedByApp, input.actualByApp)
	projects := make([]screenshotreport.ProjectVisual, 0, len(ordered))
	evidenceProjects := make([]VisualProject, 0, len(ordered))
	for _, app := range ordered {
		actual := input.actualByApp[app]
		if input.scope == "affected" && len(actual) == 0 {
			continue
		}
		expectedKeys := expectedByApp[app]
		status, complete, reason := projectCaptureOutcome(
			app, input.captureStatus, input.captureDetail, input.expectedAvailable, len(expectedKeys), actual, expectedKeys,
		)
		if status == "" {
			continue
		}
		project, visualProject := buildProjectVisuals(input, app, status, complete, reason, len(actual) > 0)
		projects = append(projects, project)
		evidenceProjects = append(evidenceProjects, visualProject)
	}
	return projects, evidenceProjects
}

func expectedScenariosByApp(expected []screenshotreport.ExpectedScenario) map[string]map[string]bool {
	byApp := map[string]map[string]bool{}
	for _, scenario := range expected {
		if !expectedScenarioRequiresCapture(scenario) {
			continue
		}
		if byApp[scenario.App] == nil {
			byApp[scenario.App] = map[string]bool{}
		}
		byApp[scenario.App][scenario.App+"/"+scenario.Device+"/"+scenario.State] = true
	}
	return byApp
}

func orderedProjectApps(
	expectedByApp, actualByApp map[string]map[string]bool,
) []string {
	apps := map[string]bool{}
	for app := range actualByApp {
		apps[app] = true
	}
	for app := range expectedByApp {
		apps[app] = true
	}
	ordered := make([]string, 0, len(apps))
	for app := range apps {
		ordered = append(ordered, app)
	}
	sort.Strings(ordered)
	return ordered
}

func buildProjectVisuals(
	input projectVisualInput,
	app, status string,
	complete *bool,
	reason string,
	hasCurrent bool,
) (screenshotreport.ProjectVisual, VisualProject) {
	currentRun := convertCurrentContext(input.context, status, input.scope)
	project := screenshotreport.ProjectVisual{
		App: app,
		Capture: screenshotreport.ProjectCaptureInfo{
			Status: status, Scope: input.scope, Complete: complete, Reason: reason, Run: currentRun,
		},
	}
	project.Baseline = projectBaselineFromSelection(app, input.baseline, input.baselineManifest)
	if hasCurrent {
		project.Evidence = &screenshotreport.ProjectEvidence{Run: currentRun, Retained: false, Refreshed: "captured"}
	}
	visualProject := VisualProject{
		App: app,
		Capture: VisualProjectCapture{
			App: app, Status: status, Scope: input.scope, Complete: complete,
			Reason: stringPointerOrNil(reason), Provenance: convertBaselineRun(currentRun),
		},
		Baseline: convertManifestBaseline(project.Baseline),
	}
	if project.Evidence != nil {
		visualProject.Evidence = &VisualProjectEvidence{
			Retained: false, Refreshed: stringPointerOrNil("captured"),
			Provenance: convertBaselineRun(project.Evidence.Run),
		}
	}
	return project, visualProject
}

func projectCaptureOutcome(
	app, globalStatus string,
	detail *string,
	expectedAvailable bool,
	expectedCount int,
	actual, expectedKeys map[string]bool,
) (string, *bool, string) {
	reason := ""
	if detail != nil {
		reason = *detail
	}
	switch globalStatus {
	case "failed":
		return "failed", boolPtr(false), reason
	case statusNotRun:
		return statusNotRun, boolPtr(false), reason
	case "unknown":
		return "unknown", nil, reason
	case "succeeded", "partial":
		// Continue to app-level completeness below.
	default:
		if len(actual) > 0 {
			return "succeeded", nil, reason
		}
		return "", nil, ""
	}
	if len(actual) == 0 && expectedCount == 0 {
		return "", nil, ""
	}
	if expectedCount == 0 {
		detail := reason
		if !expectedAvailable {
			detail = "expected coverage configuration unavailable"
		}
		return "succeeded", nil, detail
	}
	missing := 0
	for key := range expectedKeys {
		if !actual[key] {
			missing++
		}
	}
	if missing == 0 {
		return "succeeded", boolPtr(true), ""
	}
	return "partial", boolPtr(false), fmt.Sprintf("%d expected screenshot scenario(s) missing for %s", missing, app)
}

func convertManifestBaseline(baseline *screenshotreport.Baseline) *VisualBaseline {
	if baseline == nil {
		return nil
	}
	status, reason := baselineStatusForLabel(baseline.Label, baseline.Reason)
	return &VisualBaseline{
		Status:     status,
		Label:      baseline.Label,
		Reason:     reason,
		Provenance: convertBaselineRun(baseline.Run),
	}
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

func resolveComparison(
	baseline screenshotreport.BaselineSelection,
	compareResult string,
	actualCount int,
) (string, *bool, *bool, *string) {
	reason := baseline.Reason
	if reason == "" {
		reason = "baseline is unavailable"
	}
	switch baseline.Status {
	case screenshotreport.BaselineStatusAvailable:
		switch strings.ToLower(strings.TrimSpace(compareResult)) {
		case "success", "succeeded":
			if actualCount == 0 {
				detail := reasonNoCurrentScreenshots
				return statusNotRun, boolPtr(false), boolPtr(false), &detail
			}
			if !allProjectBaselinesAvailable(baseline.Projects) {
				detail := "some projects were not compared because a compatible baseline was unavailable"
				return "compared", boolPtr(false), boolPtr(true), &detail
			}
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

func allProjectBaselinesAvailable(projects []screenshotreport.ProjectBaseline) bool {
	for _, project := range projects {
		if project.Status != screenshotreport.BaselineStatusAvailable {
			return false
		}
	}
	return true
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

func convertCurrentContext(context Context, captureStatus, scope string) *screenshotreport.RunProvenance {
	if context.RunID <= 0 && context.HeadSHA == "" && context.RunURL == "" {
		return nil
	}
	if scope == "" {
		scope = "full"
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
		Scope:   scope,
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

func stringPointerValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
