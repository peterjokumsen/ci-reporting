package screenshotreport

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/peterjokumsen/ci-reporting/internal/version"
	"github.com/peterjokumsen/ci-reporting/internal/visualdiff"
)

const (
	defaultCurrentDir          = "dist/.playwright/screenshots"
	defaultOutputDir           = "dist/ci-report/report"
	reasonNoCurrentScreenshots = "no-current-screenshots"
)

// BuildOptions configures converting Playwright screenshots and visual-diff
// results into a generic screenshot report directory.
type BuildOptions struct {
	Current       string
	DiffDir       string
	Results       string
	AppDir        string
	Output        string
	BaselineLabel string
	GeneratedAt   time.Time
	Out           io.Writer
	CurrentRun    *RunProvenance
	Capture       *CaptureInfo
	Comparison    *ComparisonInfo
	Expected      []ExpectedScenario
	Metadata      *ReportMetadata
}

type screenshotFile struct {
	app    string
	device string
	state  string
	path   string
}

// BuildWebReport copies the report app and screenshot assets into Output and
// writes a validated browser manifest for the Playwright screenshot output.
func BuildWebReport(opts BuildOptions) (Manifest, error) {
	currentDir, err := absolutePath(opts.Current, defaultCurrentDir)
	if err != nil {
		return Manifest{}, err
	}
	outputDir, err := absolutePath(opts.Output, defaultOutputDir)
	if err != nil {
		return Manifest{}, err
	}
	if err := prepareOutput(outputDir, opts.AppDir); err != nil {
		return Manifest{}, err
	}

	results, resultsDir, err := loadResults(opts.Results, opts.DiffDir)
	if err != nil {
		return Manifest{}, err
	}

	currentFiles, err := collectScreenshotFiles(currentDir)
	if err != nil {
		return Manifest{}, err
	}
	comparisonIndex := indexResults(results)
	entries, err := buildWebEntriesWithComparison(
		outputDir, currentFiles, comparisonIndex, results, opts, resultsDir,
	)
	if err != nil {
		return Manifest{}, err
	}
	sortManifestEntries(entries)

	generatedAt := opts.GeneratedAt
	if generatedAt.IsZero() {
		generatedAt = time.Now().UTC()
	}
	expected := opts.Expected
	provenance := resolveBuildProvenance(opts, results, expected, currentFiles)
	var projects []ProjectVisual
	var retention *RetentionInfo
	if opts.Metadata != nil {
		projects = opts.Metadata.Projects
		retention = opts.Metadata.Retention
	}
	manifest := Manifest{
		SchemaVersion: SchemaVersion,
		GeneratedAt:   generatedAt.UTC().Format(time.RFC3339),
		Baseline:      &Baseline{Label: provenance.baselineLabel, Reason: provenance.baselineReason, Run: provenance.baselineRun},
		Current:       provenance.current,
		Capture:       provenance.capture,
		Comparison:    provenance.comparison,
		Projects:      projects,
		Retention:     retention,
		Expected:      expected,
		Summary:       SummaryForEntries(entries),
		Entries:       entries,
	}
	if err := manifest.Validate(); err != nil {
		return Manifest{}, err
	}
	if err := writeManifest(filepath.Join(outputDir, ManifestFileName), manifest); err != nil {
		return Manifest{}, err
	}
	if opts.Out != nil {
		fmt.Fprintf(
			opts.Out,
			"Screenshot report manifest written: %d changed, %d new, %d removed, %d unchanged, %d not compared.\nReport: %s\nManifest: %s\n",
			manifest.Summary.Changed,
			manifest.Summary.New,
			manifest.Summary.Removed,
			manifest.Summary.Unchanged,
			manifest.Summary.NotCompared,
			outputDir,
			filepath.Join(outputDir, ManifestFileName),
		)
	}
	return manifest, nil
}

type buildProvenance struct {
	baselineLabel  string
	baselineReason string
	baselineRun    *RunProvenance
	current        *RunProvenance
	capture        *CaptureInfo
	comparison     *ComparisonInfo
}

func sortManifestEntries(entries []Entry) {
	sort.Slice(entries, func(left, right int) bool {
		a, b := entries[left], entries[right]
		if a.Platform != b.Platform {
			return a.Platform < b.Platform
		}
		if a.App != b.App {
			return a.App < b.App
		}
		if a.Device != b.Device {
			return a.Device < b.Device
		}
		return a.State < b.State
	})
}

func resolveBuildProvenance(
	opts BuildOptions,
	results *visualdiff.Results,
	expected []ExpectedScenario,
	currentFiles map[string]screenshotFile,
) buildProvenance {
	baselineLabel, baselineReason, baselineRun := resolveBaseline(opts, results)
	provenance := buildProvenance{
		baselineLabel:  baselineLabel,
		baselineReason: baselineReason,
		baselineRun:    baselineRun,
		current:        opts.CurrentRun,
		capture:        opts.Capture,
		comparison:     opts.Comparison,
	}
	if results != nil && results.Comparison != nil && provenance.comparison == nil {
		complete := results.Comparison.Complete
		provenance.comparison = &ComparisonInfo{
			Status: results.Comparison.Status, Complete: &complete, Reason: results.Comparison.Reason,
		}
	}
	if opts.Metadata != nil {
		if provenance.current == nil {
			provenance.current = opts.Metadata.Current
		}
		if provenance.capture == nil {
			provenance.capture = opts.Metadata.Capture
		}
		if provenance.comparison == nil {
			provenance.comparison = opts.Metadata.Comparison
		}
	}
	if provenance.capture != nil {
		provenance.capture = normalizeCaptureInfo(provenance.capture, expected, currentFiles)
	}
	if len(currentFiles) == 0 && provenance.comparison != nil && provenance.comparison.Status == comparisonStatusCompared {
		comparison := *provenance.comparison
		complete := false
		comparison.Status = statusNotRun
		comparison.Complete = &complete
		comparison.Reason = reasonNoCurrentScreenshots
		provenance.comparison = &comparison
	}
	return provenance
}

func resolveBaseline(opts BuildOptions, results *visualdiff.Results) (string, string, *RunProvenance) {
	var label string
	var reason string
	var run *RunProvenance
	if opts.Metadata != nil && opts.Metadata.Baseline != nil {
		label = opts.Metadata.Baseline.Label
		reason = opts.Metadata.Baseline.Reason
		run = opts.Metadata.Baseline.Run
	}
	if opts.BaselineLabel != "" {
		label = opts.BaselineLabel
	} else if label == "" && results != nil {
		label = results.Baseline.Label
	}
	if label == "" {
		label = "none (no baseline found)"
	}
	return label, reason, run
}

func absolutePath(value, fallback string) (string, error) {
	if value == "" {
		value = fallback
	}
	return filepath.Abs(value)
}

func prepareOutput(outputDir, appDir string) error {
	if appDir == "" {
		return os.MkdirAll(outputDir, 0o755)
	}
	appPath, err := filepath.Abs(appDir)
	if err != nil {
		return err
	}
	info, err := os.Stat(appPath)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("report app directory is not a directory: %s", appPath)
	}
	if err := CheckViewerCompatibility(appPath, version.String()); err != nil {
		return err
	}
	if err := os.RemoveAll(outputDir); err != nil {
		return err
	}
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return err
	}
	return copyTree(appPath, outputDir)
}

func loadResults(resultsFile, diffDir string) (*visualdiff.Results, string, error) {
	if resultsFile == "" {
		resolved, err := absOptional(diffDir)
		return nil, resolved, err
	}
	resultsPath, err := filepath.Abs(resultsFile)
	if err != nil {
		return nil, "", err
	}
	resolvedDiffDir := diffDir
	if resolvedDiffDir == "" {
		resolvedDiffDir = filepath.Dir(resultsPath)
	}
	resolvedDiffDir, err = filepath.Abs(resolvedDiffDir)
	if err != nil {
		return nil, "", err
	}
	data, err := os.ReadFile(resultsPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, resolvedDiffDir, nil
	}
	if err != nil {
		return nil, "", err
	}
	var results visualdiff.Results
	if err := json.Unmarshal(data, &results); err != nil {
		return nil, "", err
	}
	return &results, resolvedDiffDir, nil
}

func absOptional(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	return filepath.Abs(value)
}

type comparisonIndex struct {
	changed        map[string]visualdiff.ChangedEntry
	newScreenshots map[string]bool
	unchanged      map[string]bool
	notCompared    map[string]visualdiff.NotComparedEntry
	removed        []visualdiff.ScreenshotEntry
	scopeApps      map[string]bool
	explicit       bool
	legacy         bool
}

func indexResults(results *visualdiff.Results) comparisonIndex {
	index := comparisonIndex{
		changed:        map[string]visualdiff.ChangedEntry{},
		newScreenshots: map[string]bool{},
		unchanged:      map[string]bool{},
		notCompared:    map[string]visualdiff.NotComparedEntry{},
		scopeApps:      map[string]bool{},
	}
	if results == nil {
		return index
	}
	for _, entry := range results.Changed {
		index.changed[entryKey(entry.App, entry.Device, entry.State)] = entry
	}
	for _, entry := range results.NewScreenshots {
		index.newScreenshots[entryKey(entry.App, entry.Device, entry.State)] = true
	}
	index.removed = results.Removed
	for _, app := range results.Scope.Apps {
		index.scopeApps[app] = true
	}
	if results.Comparison != nil {
		index.explicit = true
		for _, entry := range results.Unchanged {
			index.unchanged[entryKey(entry.App, entry.Device, entry.State)] = true
		}
		for _, entry := range results.NotCompared {
			index.notCompared[entryKey(entry.App, entry.Device, entry.State)] = entry
		}
	} else {
		index.legacy = true
	}
	return index
}

func entryKey(app, device, state string) string {
	return app + "/" + device + "/" + state
}

func collectScreenshotFiles(root string) (map[string]screenshotFile, error) {
	files := map[string]screenshotFile{}
	info, err := os.Stat(root)
	if errors.Is(err, os.ErrNotExist) {
		return files, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return files, nil
	}
	err = filepath.WalkDir(root, func(fullPath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".png") {
			return nil
		}
		rel, err := filepath.Rel(root, fullPath)
		if err != nil {
			return err
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if len(parts) != 3 {
			return nil
		}
		state := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
		key := entryKey(parts[0], parts[1], state)
		files[key] = screenshotFile{
			app: parts[0], device: parts[1], state: state, path: fullPath,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

func buildWebEntriesWithComparison(
	outputDir string,
	currentFiles map[string]screenshotFile,
	index comparisonIndex,
	results *visualdiff.Results,
	opts BuildOptions,
	resultsDir string,
) ([]Entry, error) {
	entries := make([]Entry, 0, len(currentFiles)+len(index.removed))
	seen := map[string]bool{}
	legacyUnchanged := legacyUnchangedEligibility(currentFiles, index, results)
	for _, key := range sortedKeys(currentFiles) {
		file := currentFiles[key]
		classification := classifyCurrentEntry(file, key, index, results, legacyUnchanged, opts)
		entry, err := buildCurrentEntry(outputDir, file, classification, resultsDir)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
		seen[key] = true
	}
	for _, previous := range index.removed {
		key := entryKey(previous.App, previous.Device, previous.State)
		if seen[key] {
			continue
		}
		entry, err := buildRemovedEntry(outputDir, previous, resultsDir)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
		seen[key] = true
	}
	return entries, nil
}

func legacyUnchangedEligibility(
	currentFiles map[string]screenshotFile,
	index comparisonIndex,
	results *visualdiff.Results,
) map[string]bool {
	eligible := map[string]bool{}
	if results == nil || !index.legacy {
		return eligible
	}
	for key, file := range currentFiles {
		if index.changed[key].App != "" || index.newScreenshots[key] {
			continue
		}
		if len(index.scopeApps) > 0 && !index.scopeApps[file.app] {
			continue
		}
		eligible[key] = true
	}
	if len(eligible) != results.Summary.Unchanged {
		return map[string]bool{}
	}
	return eligible
}

type entryComparison struct {
	status            string
	changed           visualdiff.ChangedEntry
	isNew             bool
	notComparedStatus string
	notComparedReason string
}

func classifyCurrentEntry(
	file screenshotFile,
	key string,
	index comparisonIndex,
	results *visualdiff.Results,
	legacyUnchanged map[string]bool,
	opts BuildOptions,
) entryComparison {
	if changed, ok := index.changed[key]; ok && changed.App != "" {
		return entryComparison{status: StatusChanged, changed: changed}
	}
	if index.newScreenshots[key] {
		return entryComparison{status: StatusNew, isNew: true}
	}
	if results == nil {
		return metadataNotComparedEntry(opts.Metadata, opts.BaselineLabel, file.app)
	}
	if comparison, ok := classifyExplicitCurrentEntry(index, key); ok {
		return comparison
	}
	// Legacy results files only listed changed/new/removed entries. Only project
	// apps in results.scope.apps were compared; any other app is explicitly not
	// compared rather than inferred unchanged.
	if len(index.scopeApps) > 0 && !index.scopeApps[file.app] {
		return metadataNotComparedEntry(opts.Metadata, opts.BaselineLabel, file.app)
	}
	if legacyUnchanged[key] {
		return entryComparison{status: StatusUnchanged}
	}
	if results.Summary.Unchanged > 0 {
		return notComparedEntryComparison(comparisonStatusUnavailable, "comparison-evidence-incomplete")
	}
	return metadataNotComparedEntry(opts.Metadata, opts.BaselineLabel, file.app)
}

func classifyExplicitCurrentEntry(index comparisonIndex, key string) (entryComparison, bool) {
	if !index.explicit {
		return entryComparison{}, false
	}
	if index.unchanged[key] {
		return entryComparison{status: StatusUnchanged}, true
	}
	if entry, ok := index.notCompared[key]; ok {
		status := normalizeNotComparedStatus(entry.Status)
		reason := strings.TrimSpace(entry.Reason)
		if reason == "" {
			reason = defaultNotComparedReason(status)
		}
		return notComparedEntryComparison(status, reason), true
	}
	return notComparedEntryComparison(comparisonStatusUnavailable, "comparison-evidence-missing"), true
}

func metadataNotComparedEntry(metadata *ReportMetadata, baselineLabel, app string) entryComparison {
	status, reason := metadataNotComparedState(metadata, baselineLabel, app)
	return notComparedEntryComparison(status, reason)
}

func notComparedEntryComparison(status, reason string) entryComparison {
	return entryComparison{status: StatusNotCompared, notComparedStatus: status, notComparedReason: reason}
}

func normalizeNotComparedStatus(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case comparisonStatusAwaitingBaseline, comparisonStatusUnavailable, statusNotRun, comparisonStatusFailed, comparisonStatusUnknown:
		return strings.ToLower(strings.TrimSpace(value))
	default:
		return comparisonStatusUnavailable
	}
}

func defaultNotComparedReason(status string) string {
	switch status {
	case comparisonStatusAwaitingBaseline:
		return "no-prior-baseline"
	case statusNotRun:
		return "comparison-not-run"
	case comparisonStatusFailed:
		return "comparison-failed"
	case comparisonStatusUnknown:
		return "comparison-status-unknown"
	default:
		return "baseline-unavailable"
	}
}

func metadataNotComparedState(metadata *ReportMetadata, baselineLabel, app string) (string, string) {
	if metadata == nil {
		return notComparedStateFromBaseline(baselineLabel, "")
	}
	if status, reason, ok := comparisonMetadataNotComparedState(metadata.Comparison); ok {
		return status, reason
	}
	if status, reason, ok := projectMetadataNotComparedState(metadata.Projects, app); ok {
		return status, reason
	}
	if metadata.Baseline == nil {
		return notComparedStateFromBaseline(baselineLabel, "")
	}
	if status, reason, ok := baselineProjectMetadataNotComparedState(metadata.Baseline.Projects, app); ok {
		return status, reason
	}
	return notComparedStateFromBaseline(metadata.Baseline.Label, metadata.Baseline.Reason)
}

func comparisonMetadataNotComparedState(comparison *ComparisonInfo) (string, string, bool) {
	if comparison == nil || comparison.Status == comparisonStatusCompared {
		return "", "", false
	}
	status := normalizeNotComparedStatus(comparison.Status)
	reason := strings.TrimSpace(comparison.Reason)
	if reason == "" {
		reason = defaultNotComparedReason(status)
	}
	return status, reason, true
}

func projectMetadataNotComparedState(projects []ProjectVisual, app string) (string, string, bool) {
	for _, project := range projects {
		if project.App != app || project.Baseline == nil {
			continue
		}
		status, reason := notComparedStateFromBaseline(project.Baseline.Label, project.Baseline.Reason)
		return status, reason, true
	}
	return "", "", false
}

func baselineProjectMetadataNotComparedState(projects []ProjectBaseline, app string) (string, string, bool) {
	for _, project := range projects {
		if project.App != app {
			continue
		}
		status, reason := notComparedStateFromBaseline(project.Label, project.Reason)
		return status, reason, true
	}
	return "", "", false
}

func notComparedStateFromBaseline(label, reason string) (string, string) {
	trimmed := strings.TrimSpace(label)
	switch {
	case trimmed == "" || strings.HasPrefix(trimmed, "none"):
		if strings.TrimSpace(reason) == "" {
			reason = "no-prior-baseline"
		}
		return comparisonStatusAwaitingBaseline, reason
	case strings.HasPrefix(trimmed, comparisonStatusUnavailable):
		if strings.TrimSpace(reason) == "" {
			reason = "baseline-unavailable"
		}
		return comparisonStatusUnavailable, reason
	default:
		return comparisonStatusUnavailable, "comparison-results-unavailable"
	}
}

func buildCurrentEntry(
	outputDir string,
	file screenshotFile,
	classification entryComparison,
	resultsDir string,
) (Entry, error) {
	entry := Entry{
		Platform: PlatformWeb,
		App:      file.app,
		Device:   file.device,
		State:    file.state,
		Status:   classification.status,
	}
	currentAsset := path.Join("images", "current", file.app, file.device, file.state+".png")
	if err := copyFile(file.path, filepath.Join(outputDir, filepath.FromSlash(currentAsset))); err != nil {
		return Entry{}, err
	}
	entry.Images.Current = currentAsset
	switch classification.status {
	case StatusChanged:
		changed := classification.changed
		entry.DiffPixels = changed.DiffPixels
		entry.ComparisonPixels = changed.ComparisonPixels
		previousAsset, err := copyResultAsset(outputDir, resultsDir, changed.Assets.Previous, "previous", file)
		if err != nil {
			return Entry{}, err
		}
		diffAsset, err := copyResultAsset(outputDir, resultsDir, changed.Assets.Diff, "diff", file)
		if err != nil {
			return Entry{}, err
		}
		entry.Images.Previous = previousAsset
		entry.Images.Diff = diffAsset
	case StatusNotCompared:
		entry.ComparisonStatus = classification.notComparedStatus
		entry.ComparisonReason = classification.notComparedReason
	}
	return entry, nil
}

func buildRemovedEntry(outputDir string, previous visualdiff.ScreenshotEntry, resultsDir string) (Entry, error) {
	file := screenshotFile{app: previous.App, device: previous.Device, state: previous.State}
	asset, err := copyResultAsset(outputDir, resultsDir, previous.Asset, "previous", file)
	if err != nil {
		return Entry{}, err
	}
	return Entry{
		Platform: PlatformWeb,
		App:      previous.App,
		Device:   previous.Device,
		State:    previous.State,
		Status:   StatusRemoved,
		Images:   Images{Previous: asset},
	}, nil
}

func copyResultAsset(outputDir, resultsDir, relative, category string, file screenshotFile) (string, error) {
	if relative == "" {
		return "", fmt.Errorf("missing %s asset for %s/%s/%s", category, file.app, file.device, file.state)
	}
	source := filepath.Join(resultsDir, filepath.FromSlash(relative))
	asset := path.Join("images", category, file.app, file.device, file.state+".png")
	target := filepath.Join(outputDir, filepath.FromSlash(asset))
	if err := copyFile(source, target); err != nil {
		return "", err
	}
	return asset, nil
}

func scenarioRequiresCapture(scenario ExpectedScenario) bool {
	switch scenario.Outcome {
	case "not-applicable", "unsupported", statusNotRun, "unknown":
		return false
	default:
		return true
	}
}

func normalizeCaptureInfo(
	capture *CaptureInfo,
	expected []ExpectedScenario,
	files map[string]screenshotFile,
) *CaptureInfo {
	result := *capture
	if capture.Apps != nil {
		result.Apps = append([]string(nil), capture.Apps...)
	}
	if result.Scope == "" {
		result.Scope = "unknown"
	}
	if result.Status == "" {
		result.Status = "unknown"
	}
	actualApps, actualKeys := collectCaptureActuals(files)
	if len(result.Apps) == 0 {
		result.Apps = sortedKeys(actualApps)
	}
	if result.Complete != nil {
		if result.Status == "succeeded" && !*result.Complete {
			result.Status = "partial"
		}
		return &result
	}
	if result.Status == "unknown" {
		return &result
	}
	complete := result.Status == "succeeded" &&
		!hasMissingExpectedScenario(&result, expected, actualKeys)
	if result.Status == "succeeded" && !complete {
		result.Status = "partial"
	}
	result.Complete = &complete
	return &result
}

func collectCaptureActuals(files map[string]screenshotFile) (map[string]bool, map[string]bool) {
	actualApps := map[string]bool{}
	actualKeys := map[string]bool{}
	for _, file := range files {
		actualApps[file.app] = true
		actualKeys[file.app+"/"+file.device+"/"+file.state] = true
	}
	return actualApps, actualKeys
}

func hasMissingExpectedScenario(
	capture *CaptureInfo,
	expected []ExpectedScenario,
	actualKeys map[string]bool,
) bool {
	appFilter := map[string]bool{}
	for _, app := range capture.Apps {
		appFilter[app] = true
	}
	for _, scenario := range expected {
		if !scenarioRequiresCapture(scenario) {
			continue
		}
		if capture.Scope == "affected" && !appFilter[scenario.App] {
			continue
		}
		if !actualKeys[scenario.App+"/"+scenario.Device+"/"+scenario.State] {
			return true
		}
	}
	return false
}

func copyTree(source, target string) error {
	return filepath.WalkDir(source, func(fullPath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(source, fullPath)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		destination := filepath.Join(target, rel)
		if entry.IsDir() {
			return os.MkdirAll(destination, 0o755)
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		return copyFile(fullPath, destination)
	})
}

func copyFile(source, target string) error {
	data, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.WriteFile(target, data, 0o644)
}
