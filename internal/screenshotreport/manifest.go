// Package screenshotreport converts Playwright screenshots and visual-diff
// results into a platform-agnostic gallery manifest and assembles the
// GitHub Pages site that hosts the report app.
package screenshotreport

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	SchemaVersion = 1

	PlatformWeb    = "web"
	PlatformMobile = "mobile"

	StatusChanged     = "changed"
	StatusNew         = "new"
	StatusRemoved     = "removed"
	StatusUnchanged   = "unchanged"
	StatusNotCompared = "not-compared"

	statusNotRun = "not-run"

	comparisonStatusCompared         = "compared"
	comparisonStatusAwaitingBaseline = "awaiting-baseline"
	comparisonStatusUnavailable      = "unavailable"
	comparisonStatusFailed           = "failed"
	comparisonStatusUnknown          = "unknown"

	CaptureStatusSucceeded   = "succeeded"
	CaptureStatusFailed      = "failed"
	CaptureStatusPartial     = "partial"
	CaptureStatusNotRun      = statusNotRun
	CaptureStatusNotAffected = "not-affected"
	CaptureStatusUnknown     = "unknown"

	RetentionStatusApplied      = "applied"
	RetentionStatusNone         = "none"
	RetentionStatusUnavailable  = "unavailable"
	RetentionReasonFirstRun     = "first-run"
	RetentionReasonCarried      = "retained-projects"
	RetentionReasonInvalidState = "invalid-snapshot-state"

	ManifestFileName    = "manifest.json"
	MetaFileName        = "meta.json"
	VisualStateFileName = "visual-state.json"
	VisualStateSchema   = 1
	DefaultMaxPRs       = 5
	DefaultMaxProjects  = 50
	DefaultMaxAgeDays   = 30

	appNonEmptyFormat = "%s.app must be a non-empty string"
)

// Baseline describes the comparison baseline used for a manifest.
type Baseline struct {
	Label        string            `json:"label"`
	Reason       string            `json:"reason,omitempty"`
	Workflow     string            `json:"workflow,omitempty"`
	ArtifactName string            `json:"artifactName,omitempty"`
	ArtifactID   int64             `json:"artifactId,omitempty"`
	Run          *RunProvenance    `json:"run,omitempty"`
	Projects     []ProjectBaseline `json:"projects,omitempty"`
}

// ProjectBaseline records the independent baseline selected for one project.
// Mixed captures use one project entry per project instead of pretending a
// single historical run/commit is the baseline for every project.
type ProjectBaseline struct {
	App          string         `json:"app"`
	Status       string         `json:"status"`
	Label        string         `json:"label"`
	Reason       string         `json:"reason,omitempty"`
	Workflow     string         `json:"workflow,omitempty"`
	ArtifactName string         `json:"artifactName,omitempty"`
	ArtifactID   int64          `json:"artifactId,omitempty"`
	Run          *RunProvenance `json:"run,omitempty"`
}

// ProjectCaptureInfo records the current run's explicit outcome for one
// project. It is intentionally separate from the provenance of any retained
// evidence displayed for that project.
type ProjectCaptureInfo struct {
	Status   string         `json:"status"`
	Scope    string         `json:"scope,omitempty"`
	Complete *bool          `json:"complete,omitempty"`
	Reason   string         `json:"reason,omitempty"`
	Run      *RunProvenance `json:"run,omitempty"`
}

// ProjectEvidence records the exact capture provenance of the screenshot
// entries currently displayed for a project.
type ProjectEvidence struct {
	Run       *RunProvenance `json:"run,omitempty"`
	Retained  bool           `json:"retained,omitempty"`
	Reason    string         `json:"reason,omitempty"`
	Refreshed string         `json:"refreshed,omitempty"`
}

// ProjectVisual combines one project's current capture status, displayed
// evidence provenance and compatible baseline provenance.
type ProjectVisual struct {
	App      string             `json:"app"`
	Capture  ProjectCaptureInfo `json:"capture"`
	Evidence *ProjectEvidence   `json:"evidence,omitempty"`
	Baseline *Baseline          `json:"baseline,omitempty"`
}

// RetiredProject records explicit project retirement during assembly.
type RetiredProject struct {
	App       string `json:"app"`
	RetiredAt string `json:"retiredAt"`
	Reason    string `json:"reason,omitempty"`
}

// RetentionInfo records bounded retention/merge decisions and diagnostics.
type RetentionInfo struct {
	Status           string           `json:"status"`
	Reason           string           `json:"reason,omitempty"`
	RetainedProjects []string         `json:"retainedProjects,omitempty"`
	RetiredProjects  []RetiredProject `json:"retiredProjects,omitempty"`
	ExpiredProjects  []string         `json:"expiredProjects,omitempty"`
	PrunedProjects   []string         `json:"prunedProjects,omitempty"`
	MaxProjects      int              `json:"maxProjects,omitempty"`
	MaxAgeDays       int              `json:"maxAgeDays,omitempty"`
	SnapshotRun      *RunProvenance   `json:"snapshotRun,omitempty"`
}

// RunProvenance records verified source-run identifiers when available.
type RunProvenance struct {
	RunID       any    `json:"runId,omitempty"`
	Attempt     int    `json:"attempt,omitempty"`
	RunURL      string `json:"runUrl,omitempty"`
	Commit      string `json:"commit,omitempty"`
	Branch      string `json:"branch,omitempty"`
	PullRequest int    `json:"pullRequest,omitempty"`
	CapturedAt  string `json:"capturedAt,omitempty"`
	Status      string `json:"status,omitempty"`
	Scope       string `json:"scope,omitempty"`
}

// CaptureInfo records capture completeness separately from comparison data.
type CaptureInfo struct {
	Status   string         `json:"status,omitempty"`
	Scope    string         `json:"scope,omitempty"`
	Complete *bool          `json:"complete,omitempty"`
	Apps     []string       `json:"apps,omitempty"`
	Run      *RunProvenance `json:"run,omitempty"`
}

// ComparisonInfo records comparison completeness separately from capture data.
type ComparisonInfo struct {
	Status   string         `json:"status,omitempty"`
	Complete *bool          `json:"complete,omitempty"`
	Reason   string         `json:"reason,omitempty"`
	Run      *RunProvenance `json:"run,omitempty"`
}

// Summary counts entries by status.
type Summary struct {
	Changed     int `json:"changed"`
	New         int `json:"new"`
	Removed     int `json:"removed"`
	Unchanged   int `json:"unchanged"`
	NotCompared int `json:"notCompared,omitempty"`
	Total       int `json:"total"`
}

// Images holds relative paths to the images for one screenshot entry.
type Images struct {
	Current  string `json:"current,omitempty"`
	Previous string `json:"previous,omitempty"`
	Diff     string `json:"diff,omitempty"`
}

// Entry is one generic platform/app/device/state screenshot in a manifest.
type Entry struct {
	Platform         string `json:"platform"`
	App              string `json:"app"`
	Device           string `json:"device"`
	State            string `json:"state"`
	Status           string `json:"status"`
	ComparisonStatus string `json:"comparisonStatus,omitempty"`
	ComparisonReason string `json:"comparisonReason,omitempty"`
	Images           Images `json:"images"`
	DiffPixels       int    `json:"diffPixels,omitempty"`
	ComparisonPixels int    `json:"comparisonPixels,omitempty"`
}

// Manifest is the platform-agnostic screenshot report contract.
type Manifest struct {
	SchemaVersion int                `json:"schemaVersion"`
	GeneratedAt   string             `json:"generatedAt"`
	Baseline      *Baseline          `json:"baseline,omitempty"`
	Current       *RunProvenance     `json:"current,omitempty"`
	Capture       *CaptureInfo       `json:"capture,omitempty"`
	Comparison    *ComparisonInfo    `json:"comparison,omitempty"`
	Projects      []ProjectVisual    `json:"projects,omitempty"`
	Retention     *RetentionInfo     `json:"retention,omitempty"`
	Expected      []ExpectedScenario `json:"expected,omitempty"`
	Summary       Summary            `json:"summary"`
	Entries       []Entry            `json:"entries"`
}

// ReportMetadata carries optional capture-job provenance consumed by the
// manifest builder without changing the manifest contract.
type ReportMetadata struct {
	Baseline   *Baseline       `json:"baseline,omitempty"`
	Current    *RunProvenance  `json:"current,omitempty"`
	Capture    *CaptureInfo    `json:"capture,omitempty"`
	Comparison *ComparisonInfo `json:"comparison,omitempty"`
	Projects   []ProjectVisual `json:"projects,omitempty"`
	Retention  *RetentionInfo  `json:"retention,omitempty"`
}

// LoadReportMetadata reads an optional provenance metadata file.
func LoadReportMetadata(file string) (*ReportMetadata, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var metadata ReportMetadata
	if err := json.Unmarshal(data, &metadata); err != nil {
		return nil, fmt.Errorf("parse report metadata %s: %w", file, err)
	}
	return &metadata, nil
}

// SummaryForEntries computes manifest counts from a list of entries.
func SummaryForEntries(entries []Entry) Summary {
	var summary Summary
	for _, entry := range entries {
		switch entry.Status {
		case StatusChanged:
			summary.Changed++
		case StatusNew:
			summary.New++
		case StatusRemoved:
			summary.Removed++
		case StatusUnchanged:
			summary.Unchanged++
		case StatusNotCompared:
			summary.NotCompared++
		}
	}
	summary.Total = len(entries)
	return summary
}

// Validate checks a manifest against the documented contract.
func (manifest Manifest) Validate() error {
	problems := manifestProblems(manifest)
	if len(problems) == 0 {
		return nil
	}
	return errors.New(strings.Join(problems, "; "))
}

func manifestProblems(manifest Manifest) []string {
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}
	if manifest.SchemaVersion != SchemaVersion {
		add("schemaVersion must be %d", SchemaVersion)
	}
	if _, err := time.Parse(time.RFC3339, manifest.GeneratedAt); err != nil {
		add("generatedAt must be an RFC3339 timestamp")
	}
	validateBaselineShape("baseline", manifest.Baseline, add)
	validateRunProvenance("current", manifest.Current, add)
	validateRunProvenance("baseline.run", manifest.Baseline.RunOrNil(), add)
	validateCaptureInfo(manifest.Capture, add)
	validateComparisonInfo(manifest.Comparison, add)
	validateProjectVisuals(manifest.Projects, manifest.Entries, add)
	validateRetentionInfo(manifest.Retention, add)
	if manifest.Entries == nil {
		add("entries must be an array")
	}
	validateExpectedScenarios(manifest.Expected, add)
	seen := map[string]bool{}
	for index, entry := range manifest.Entries {
		manifestEntryProblems(index, entry, seen, add)
	}
	expected := SummaryForEntries(manifest.Entries)
	if manifest.Summary != expected {
		add("summary %+v does not match entries %+v", manifest.Summary, expected)
	}
	return problems
}

func manifestEntryProblems(index int, entry Entry, seen map[string]bool, add func(string, ...any)) {
	prefix := fmt.Sprintf("entries[%d]", index)
	if entry.Platform != PlatformWeb && entry.Platform != PlatformMobile {
		add("%s.platform must be web or mobile", prefix)
	}
	for name, value := range map[string]string{
		"app":    entry.App,
		"device": entry.Device,
		"state":  entry.State,
	} {
		if strings.TrimSpace(value) == "" {
			add("%s.%s must not be empty", prefix, name)
		}
	}
	if entry.App != "" && entry.Device != "" && entry.State != "" {
		key := entry.Platform + "/" + entry.App + "/" + entry.Device + "/" + entry.State
		if seen[key] {
			add("%s duplicates %s", prefix, key)
		}
		seen[key] = true
	}
	if !validStatus(entry.Status) {
		add("%s.status must be changed, new, removed, unchanged, or not-compared", prefix)
		return
	}
	validateEntryComparison(prefix, entry, add)
	validateImages(prefix, entry, add)
	if entry.Status == StatusChanged {
		if entry.DiffPixels <= 0 {
			add("%s.diffPixels must be greater than 0 for changed entries", prefix)
		}
		if entry.ComparisonPixels <= 0 {
			add("%s.comparisonPixels must be greater than 0 for changed entries", prefix)
		}
	}
}

func (baseline *Baseline) RunOrNil() *RunProvenance {
	if baseline == nil {
		return nil
	}
	return baseline.Run
}

var captureStatuses = map[string]bool{
	"succeeded": true, "failed": true, "partial": true, statusNotRun: true, "not-affected": true, "unknown": true,
}

var baselineStatuses = map[string]bool{
	BaselineStatusAvailable: true, BaselineStatusAwaiting: true, BaselineStatusUnavailable: true,
}

var retentionStatuses = map[string]bool{
	RetentionStatusApplied: true, RetentionStatusNone: true, RetentionStatusUnavailable: true,
}

var comparisonStatuses = map[string]bool{
	"compared": true, "awaiting-baseline": true, "unavailable": true, "failed": true, statusNotRun: true, "unknown": true,
}

var captureScopes = map[string]bool{"full": true, "affected": true, "unknown": true}

func validRunID(value any) bool {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed) != ""
	case int:
		return typed >= 0
	case int64:
		return typed >= 0
	case float64:
		return typed >= 0 && typed == float64(int64(typed))
	default:
		return false
	}
}

func validHTTPURL(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil {
		return false
	}
	return (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Host != ""
}

func parsePublicURL(value string) (bool, error) {
	parsed, err := url.Parse(value)
	if err != nil {
		return false, err
	}
	if parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		return false, errors.New("unsupported public URL")
	}
	host := strings.ToLower(parsed.Hostname())
	if host != "github.com" && host != "api.github.com" && host != "cloud.nx.app" &&
		host != "sonarcloud.io" && host != "www.sonarcloud.io" &&
		!strings.HasSuffix(host, ".github.io") {
		return false, errors.New("public URL host is not allowlisted")
	}
	return true, nil
}

func validateRunProvenance(prefix string, run *RunProvenance, add func(string, ...any)) {
	if run == nil {
		return
	}
	if run.RunID != nil && !validRunID(run.RunID) {
		add("%s.runId must be a non-empty string or non-negative integer", prefix)
	}
	if run.Attempt < 0 {
		add("%s.attempt must be a positive integer", prefix)
	}
	if run.RunURL != "" && !validHTTPURL(run.RunURL) {
		add("%s.runUrl must be an http(s) URL", prefix)
	}
	if run.CapturedAt != "" {
		if _, err := time.Parse(time.RFC3339, run.CapturedAt); err != nil {
			add("%s.capturedAt must be an RFC3339 timestamp", prefix)
		}
	}
	if run.PullRequest < 0 {
		add("%s.pullRequest must be a positive integer", prefix)
	}
	if run.Status != "" && !captureStatuses[run.Status] {
		add("%s.status is not a supported run status", prefix)
	}
	if run.Scope != "" && !captureScopes[run.Scope] {
		add("%s.scope is not a supported capture scope", prefix)
	}
}

func validateCaptureInfo(capture *CaptureInfo, add func(string, ...any)) {
	if capture == nil {
		return
	}
	if capture.Status != "" && !captureStatuses[capture.Status] {
		add("capture.status is not a supported capture status")
	}
	if capture.Scope != "" && !captureScopes[capture.Scope] {
		add("capture.scope is not a supported capture scope")
	}
	for _, app := range capture.Apps {
		if strings.TrimSpace(app) == "" {
			add("capture.apps must contain non-empty strings")
			break
		}
	}
	validateRunProvenance("capture.run", capture.Run, add)
}

func validateBaselineShape(prefix string, baseline *Baseline, add func(string, ...any)) {
	if baseline == nil {
		return
	}
	if strings.TrimSpace(baseline.Label) == "" {
		add("%s.label must not be empty", prefix)
	}
	if baseline.ArtifactID < 0 {
		add("%s.artifactId must be a non-negative integer", prefix)
	}
	validateRunProvenance(prefix+".run", baseline.Run, add)
	seen := map[string]bool{}
	for index, project := range baseline.Projects {
		projectPrefix := fmt.Sprintf("%s.projects[%d]", prefix, index)
		if strings.TrimSpace(project.App) == "" {
			add(appNonEmptyFormat, projectPrefix)
			continue
		}
		if seen[project.App] {
			add("%s duplicates project %s", projectPrefix, project.App)
		}
		seen[project.App] = true
		if !baselineStatuses[project.Status] {
			add("%s.status must be available, awaiting-baseline, or unavailable", projectPrefix)
		}
		if strings.TrimSpace(project.Label) == "" {
			add("%s.label must not be empty", projectPrefix)
		}
		if project.ArtifactID < 0 {
			add("%s.artifactId must be a non-negative integer", projectPrefix)
		}
		validateRunProvenance(projectPrefix+".run", project.Run, add)
	}
}

func validateProjectVisuals(projects []ProjectVisual, entries []Entry, add func(string, ...any)) {
	seen := map[string]bool{}
	for index, project := range projects {
		prefix := fmt.Sprintf("projects[%d]", index)
		if strings.TrimSpace(project.App) == "" {
			add(appNonEmptyFormat, prefix)
			continue
		}
		if seen[project.App] {
			add("%s duplicates project %s", prefix, project.App)
		}
		seen[project.App] = true
		validateProjectCapture(prefix+".capture", project.Capture, add)
		validateProjectEvidence(prefix+".evidence", project.Evidence, add)
		validateBaselineShape(prefix+".baseline", project.Baseline, add)
	}
	if len(projects) == 0 {
		return
	}
	for index, entry := range entries {
		if !seen[entry.App] {
			add("entries[%d].app %s has no projects provenance record", index, entry.App)
		}
	}
}

func validateProjectCapture(prefix string, capture ProjectCaptureInfo, add func(string, ...any)) {
	if !captureStatuses[capture.Status] {
		add("%s.status is not a supported capture status", prefix)
	}
	if capture.Scope != "" && !captureScopes[capture.Scope] {
		add("%s.scope is not a supported capture scope", prefix)
	}
	validateRunProvenance(prefix+".run", capture.Run, add)
}

func validateProjectEvidence(prefix string, evidence *ProjectEvidence, add func(string, ...any)) {
	if evidence == nil {
		return
	}
	validateRunProvenance(prefix+".run", evidence.Run, add)
	if evidence.Retained && strings.TrimSpace(evidence.Reason) == "" {
		add("%s.reason is required for retained evidence", prefix)
	}
}

func validateRetentionInfo(retention *RetentionInfo, add func(string, ...any)) {
	if retention == nil {
		return
	}
	if !retentionStatuses[retention.Status] {
		add("retention.status must be applied, none, or unavailable")
	}
	if retention.MaxProjects < 0 {
		add("retention.maxProjects must be a non-negative integer")
	}
	if retention.MaxAgeDays < 0 {
		add("retention.maxAgeDays must be a non-negative integer")
	}
	for index, project := range retention.RetiredProjects {
		prefix := fmt.Sprintf("retention.retiredProjects[%d]", index)
		if strings.TrimSpace(project.App) == "" {
			add(appNonEmptyFormat, prefix)
		}
		if _, err := time.Parse(time.RFC3339, project.RetiredAt); err != nil {
			add("%s.retiredAt must be an RFC3339 timestamp", prefix)
		}
	}
	for index, project := range retention.ExpiredProjects {
		if strings.TrimSpace(project) == "" {
			add("retention.expiredProjects[%d] must be a non-empty string", index)
		}
	}
	for index, project := range retention.PrunedProjects {
		if strings.TrimSpace(project) == "" {
			add("retention.prunedProjects[%d] must be a non-empty string", index)
		}
	}
	validateRunProvenance("retention.snapshotRun", retention.SnapshotRun, add)
}

func validateComparisonInfo(comparison *ComparisonInfo, add func(string, ...any)) {
	if comparison == nil {
		return
	}
	if comparison.Status != "" && !comparisonStatuses[comparison.Status] {
		add("comparison.status is not a supported comparison status")
	}
	validateRunProvenance("comparison.run", comparison.Run, add)
}

var expectedThemes = map[string]bool{"light": true, "dark": true, "both": true, "any": true}

var expectedOutcomes = map[string]bool{
	"expected": true, "unsupported": true, "not-applicable": true, statusNotRun: true, "unknown": true,
}

func validateExpectedScenario(prefix string, scenario ExpectedScenario, add func(string, ...any)) {
	if scenario.Platform != PlatformWeb && scenario.Platform != PlatformMobile {
		add("%s.platform must be web or mobile", prefix)
	}
	for field, value := range map[string]string{
		"app": scenario.App, "device": scenario.Device, "state": scenario.State,
	} {
		if strings.TrimSpace(value) == "" {
			add("%s.%s must be a non-empty string", prefix, field)
		}
	}
	if scenario.Theme != "" && !expectedThemes[scenario.Theme] {
		add("%s.theme is not a supported theme", prefix)
	}
	if scenario.Outcome != "" && !expectedOutcomes[scenario.Outcome] {
		add("%s.outcome is not a supported expected outcome", prefix)
	}
}

func validateExpectedScenarios(scenarios []ExpectedScenario, add func(string, ...any)) {
	seen := map[string]bool{}
	for index, scenario := range scenarios {
		prefix := fmt.Sprintf("expected[%d]", index)
		validateExpectedScenario(prefix, scenario, add)
		key := scenario.Platform + "/" + scenario.App + "/" + scenario.Device + "/" + scenario.State + "/" + scenario.Theme
		if seen[key] {
			add("%s duplicates %s", prefix, key)
		}
		seen[key] = true
	}
}

func validStatus(status string) bool {
	switch status {
	case StatusChanged, StatusNew, StatusRemoved, StatusUnchanged, StatusNotCompared:
		return true
	default:
		return false
	}
}

var notComparedStatuses = map[string]bool{
	comparisonStatusAwaitingBaseline: true,
	comparisonStatusUnavailable:      true,
	statusNotRun:                     true,
	comparisonStatusFailed:           true,
	comparisonStatusUnknown:          true,
}

func validateEntryComparison(prefix string, entry Entry, add func(string, ...any)) {
	if entry.Status == StatusNotCompared {
		if !notComparedStatuses[entry.ComparisonStatus] {
			add("%s.comparisonStatus must be awaiting-baseline, unavailable, not-run, failed, or unknown for not-compared entries", prefix)
		}
		if strings.TrimSpace(entry.ComparisonReason) == "" {
			add("%s.comparisonReason is required for not-compared entries", prefix)
		}
		if entry.DiffPixels != 0 || entry.ComparisonPixels != 0 {
			add("%s pixel comparison metrics must be absent for not-compared entries", prefix)
		}
		return
	}
	if entry.ComparisonStatus != "" || entry.ComparisonReason != "" {
		add("%s.comparisonStatus/comparisonReason are only valid for not-compared entries", prefix)
	}
}

func validateImages(prefix string, entry Entry, add func(string, ...any)) {
	validateRequiredImages(prefix, entry, add)
	validateImagePaths(prefix, entry.Images, add)
}

func validateRequiredImages(prefix string, entry Entry, add func(string, ...any)) {
	switch entry.Status {
	case StatusRemoved:
		requireImageField(prefix, "previous", entry.Images.Previous, entry.Status, add)
	case StatusNew, StatusUnchanged, StatusNotCompared:
		requireImageField(prefix, "current", entry.Images.Current, entry.Status, add)
		if entry.Status == StatusNotCompared && (entry.Images.Previous != "" || entry.Images.Diff != "") {
			add("%s.images.previous/diff must be absent for not-compared entries", prefix)
		}
	case StatusChanged:
		requireImageField(prefix, "current", entry.Images.Current, entry.Status, add)
		requireImageField(prefix, "diff", entry.Images.Diff, entry.Status, add)
		requireImageField(prefix, "previous", entry.Images.Previous, entry.Status, add)
	}
}

func requireImageField(prefix, field, value, status string, add func(string, ...any)) {
	if value == "" {
		add("%s.images.%s is required for %s entries", prefix, field, status)
	}
}

func validateImagePaths(prefix string, images Images, add func(string, ...any)) {
	for field, value := range map[string]string{
		"current":  images.Current,
		"previous": images.Previous,
		"diff":     images.Diff,
	} {
		if value != "" && !safeRelativePath(value) {
			add("%s.images.%s must be a relative path inside the report", prefix, field)
		}
	}
}

func safeRelativePath(value string) bool {
	if strings.Contains(value, "\\") || strings.Contains(value, ":") {
		return false
	}
	decoded, err := url.PathUnescape(value)
	if err != nil || decoded != value {
		// Reject malformed or percent-encoded asset paths so encoded traversal
		// cannot bypass the segment checks below.
		return false
	}
	if strings.HasPrefix(decoded, "/") || path.IsAbs(decoded) {
		return false
	}
	cleaned := path.Clean(decoded)
	return cleaned != "." && cleaned != ".." && !strings.HasPrefix(cleaned, "../")
}

// ReportMeta records publication metadata for one published report directory.
type ReportMeta struct {
	Kind             string   `json:"kind"`
	PRNumber         int      `json:"prNumber,omitempty"`
	Repository       string   `json:"repository,omitempty"`
	UpdatedAt        string   `json:"updatedAt"`
	GeneratedAt      string   `json:"generatedAt,omitempty"`
	Title            string   `json:"title,omitempty"`
	CandidateSha     string   `json:"candidateSha,omitempty"`
	CandidateRef     string   `json:"candidateRef,omitempty"`
	Conclusion       string   `json:"conclusion,omitempty"`
	Status           string   `json:"status,omitempty"`
	RunAttempt       int      `json:"runAttempt,omitempty"`
	RunID            int64    `json:"runId,omitempty"`
	RunURL           string   `json:"runUrl,omitempty"`
	HasScreenshots   bool     `json:"hasScreenshots,omitempty"`
	RetentionStatus  string   `json:"retentionStatus,omitempty"`
	RetainedProjects []string `json:"retainedProjects,omitempty"`
	Summary          Summary  `json:"summary"`
}

func (meta ReportMeta) updatedTime() time.Time {
	parsed, err := time.Parse(time.RFC3339, meta.UpdatedAt)
	if err != nil {
		return time.Time{}
	}
	return parsed
}

// LoadManifest reads and validates a manifest file.
func LoadManifest(file string) (Manifest, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return Manifest{}, err
	}
	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return Manifest{}, err
	}
	if err := manifest.Validate(); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

func writeManifest(file string, manifest Manifest) error {
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(file, data, 0o644)
}

func writeReportMeta(reportDir string, meta ReportMeta) error {
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(filepath.Join(reportDir, MetaFileName), data, 0o644)
}

func loadReportMeta(reportDir string) ReportMeta {
	if meta, ok := readReportMeta(reportDir); ok {
		// Older snapshots predate repository/run metadata in meta.json; keep
		// reading authoritative dashboard.json so identity stays available.
		return fillReportMetaFromDashboard(reportDir, meta)
	}
	return fallbackReportMeta(reportDir)
}

func readReportMeta(reportDir string) (ReportMeta, bool) {
	data, err := os.ReadFile(filepath.Join(reportDir, MetaFileName))
	if err != nil {
		return ReportMeta{}, false
	}
	var meta ReportMeta
	if json.Unmarshal(data, &meta) != nil {
		return ReportMeta{}, false
	}
	return meta, true
}

func fillReportMetaFromDashboard(reportDir string, meta ReportMeta) ReportMeta {
	dashboard, _, dashboardErr := loadDashboardMeta(reportDir)
	if dashboardErr != nil || dashboard == nil {
		return meta
	}
	if meta.Repository == "" {
		meta.Repository = dashboard.Repository
	}
	if meta.CandidateRef == "" {
		meta.CandidateRef = dashboard.CandidateRef
	}
	if meta.RunID == 0 {
		meta.RunID = dashboard.RunID
	}
	if meta.RunURL == "" {
		meta.RunURL = dashboard.RunURL
	}
	return meta
}

func fallbackReportMeta(reportDir string) ReportMeta {
	meta := ReportMeta{}
	if manifest, err := LoadManifest(filepath.Join(reportDir, ManifestFileName)); err == nil {
		meta.Summary = manifest.Summary
		meta.HasScreenshots = true
	}
	if info, err := os.Stat(reportDir); err == nil {
		meta.UpdatedAt = info.ModTime().UTC().Format(time.RFC3339)
	}
	return meta
}

func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
