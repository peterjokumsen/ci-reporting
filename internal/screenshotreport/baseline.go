package screenshotreport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	artifacterr "github.com/peterjokumsen/ci-reporting/internal/artifact"
	"github.com/peterjokumsen/ci-reporting/internal/artifactzip"
	"github.com/peterjokumsen/ci-reporting/internal/ghapi"
	"github.com/peterjokumsen/ci-reporting/internal/runattempt"
)

const (
	// MaxScreenshotDimension is the largest accepted PNG width or height.
	MaxScreenshotDimension = 16384
	// MaxScreenshotPixels is the largest accepted PNG pixel count.
	MaxScreenshotPixels int64 = 32 * 1024 * 1024
)

const (
	BaselineStatusAvailable      = "available"
	BaselineStatusAwaiting       = "awaiting-baseline"
	BaselineStatusUnavailable    = "unavailable"
	BaselineReasonAvailable      = "available"
	BaselineReasonNoBaseline     = "no-prior-baseline"
	BaselineReasonMissing        = "artifact-missing"
	BaselineReasonExpired        = "artifact-expired"
	BaselineReasonIncomplete     = "artifact-incomplete"
	BaselineReasonIncompatible   = "artifact-incompatible"
	BaselineReasonDownloadFailed = "artifact-download-failed"
	BaselineReasonEmpty          = "artifact-empty"
	BaselineReasonQueryFailed    = "baseline-query-failed"
	BaselineReasonPartial        = "partial-compatible-baselines"
	baselineScopedMixedLabel     = "per-project baselines"
	baselinePartialLabelSuffix   = " (partial)"
	baselineAwaitingLabel        = "none (first run - no baseline yet)"
	baselineUnavailableLabel     = "unavailable (baseline artifact missing or expired)"
	baselineIncompleteLabel      = "unavailable (baseline artifact incomplete)"
	baselineIncompatibleLabel    = "unavailable (baseline artifact incompatible)"
	baselineDownloadFailedLabel  = "unavailable (baseline artifact download failed)"
	baselineEmptyLabel           = "unavailable (baseline artifact empty)"
	baselineQueryFailedLabel     = "unavailable (baseline selection failed)"
)

const (
	baselineOutcomeSelected       = "selected"
	baselineOutcomeSkipped        = "skipped"
	baselineOutcomeMissing        = "missing"
	baselineOutcomeExpired        = "expired"
	baselineOutcomeIncomplete     = "incomplete"
	baselineOutcomeIncompatible   = "incompatible"
	baselineOutcomeDownloadFailed = "download-failed"
	baselineOutcomeEmpty          = "empty"
	baselineOutcomeQueryFailed    = "query-failed"
	baselineOutcomeProjectMissing = "project-missing"
)

// CommandRunner executes gh with the provided arguments and returns stdout.
type CommandRunner func(ctx context.Context, args ...string) ([]byte, error)

// BaselineOptions configures selecting a screenshot baseline artifact.
type BaselineOptions struct {
	Workflows       []string
	Branch          string
	ArtifactName    string
	Destination     string
	Repository      string
	ExcludeRunID    int64
	SourceRunID     int64
	SourceCreatedAt string
	MaxRuns         int
	Current         string
	Projects        []string
	Expected        []ExpectedScenario
	Runner          CommandRunner
	StreamRunner    ghapi.StreamRunner
}

// BaselineSelection describes the baseline choice and why it was made.
type BaselineSelection struct {
	Status       string            `json:"status"`
	Label        string            `json:"label"`
	Reason       string            `json:"reason"`
	Workflow     string            `json:"workflow,omitempty"`
	ArtifactName string            `json:"artifactName,omitempty"`
	ArtifactID   int64             `json:"artifactId,omitempty"`
	Run          *RunProvenance    `json:"run,omitempty"`
	PNGCount     int               `json:"pngCount,omitempty"`
	Destination  string            `json:"destination,omitempty"`
	Projects     []ProjectBaseline `json:"projects,omitempty"`
}

type ghRun struct {
	DatabaseID int64  `json:"databaseId"`
	Attempt    int    `json:"attempt"`
	Conclusion string `json:"conclusion"`
	CreatedAt  string `json:"createdAt"`
	HeadSha    string `json:"headSha"`
	URL        string `json:"url"`
	workflow   string
}

type ghArtifact struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Expired   bool   `json:"expired"`
	CreatedAt string `json:"created_at"`
	ExpiresAt string `json:"expires_at"`
}

type ghArtifactResponse struct {
	TotalCount int          `json:"total_count"`
	Artifacts  []ghArtifact `json:"artifacts"`
}

type baselineOutcomes struct {
	missing        bool
	expired        bool
	incomplete     bool
	incompatible   bool
	downloadFailed bool
	empty          bool
	queryFailed    bool
}

// GhCommandRunner executes the GitHub CLI with bounded read-only retries and
// preserves useful stderr in errors.
func GhCommandRunner(ctx context.Context, args ...string) ([]byte, error) {
	return ghapi.DefaultRetryCall(ctx, ghCommandRunnerOnce, args...)
}

func ghCommandRunnerOnce(ctx context.Context, args ...string) ([]byte, error) {
	executable, err := exec.LookPath("gh")
	if err != nil {
		return nil, err
	}
	return runGhCommand(ctx, executable, args...)
}

func runGhCommand(ctx context.Context, executable string, args ...string) ([]byte, error) {
	command := exec.CommandContext(ctx, executable, args...)
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		message := strings.TrimSpace(ghapi.Redact(stderr.String()))
		if message != "" {
			return nil, fmt.Errorf("%w: %s", err, message)
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}

// SelectBaseline chooses the latest successful main-branch screenshot artifact,
// skipping expired/missing/unreadable artifacts and the current run.
func SelectBaseline(ctx context.Context, opts BaselineOptions) (BaselineSelection, error) {
	opts, err := normalizeBaselineOptions(opts)
	if err != nil {
		return BaselineSelection{}, err
	}
	destination, err := filepath.Abs(opts.Destination)
	if err != nil {
		return BaselineSelection{}, err
	}
	if err := prepareBaselineDestination(destination); err != nil {
		return BaselineSelection{}, err
	}
	scoped, projects, err := resolveBaselineScope(opts)
	if err != nil {
		return BaselineSelection{}, err
	}
	if scoped {
		return selectScopedBaseline(ctx, opts, projects, destination)
	}
	runs, queryFailed := listBaselineRuns(ctx, opts)
	outcomes := baselineOutcomes{queryFailed: queryFailed}
	for _, run := range runs {
		if !baselineRunEligible(run, opts) {
			outcomes.record(baselineOutcomeSkipped)
			continue
		}
		selection, outcome, err := tryBaselineRun(ctx, opts, run, destination)
		if err != nil {
			return BaselineSelection{}, err
		}
		if selection != nil {
			return *selection, nil
		}
		outcomes.record(outcome)
	}
	return outcomes.selection(destination), nil
}

func baselineRunEligible(run ghRun, opts BaselineOptions) bool {
	if run.DatabaseID == opts.ExcludeRunID {
		return false
	}
	if opts.SourceRunID > 0 && run.DatabaseID >= opts.SourceRunID {
		return false
	}
	if strings.TrimSpace(opts.SourceCreatedAt) != "" {
		source, err := time.Parse(time.RFC3339, opts.SourceCreatedAt)
		if err != nil {
			return false
		}
		created, err := time.Parse(time.RFC3339, run.CreatedAt)
		if err != nil {
			return false
		}
		if created.After(source) {
			return false
		}
	}
	return true
}

func resolveBaselineScope(opts BaselineOptions) (bool, []string, error) {
	scoped := strings.TrimSpace(opts.Current) != "" || opts.Projects != nil
	if !scoped {
		return false, nil, nil
	}
	collector := &baselineScopeCollector{seen: map[string]bool{}, projects: make([]string, 0, len(opts.Projects))}
	for _, project := range opts.Projects {
		if err := collector.add(project); err != nil {
			return false, nil, err
		}
	}
	if strings.TrimSpace(opts.Current) != "" {
		if err := addCurrentBaselineProjects(collector, opts.Current); err != nil {
			return false, nil, err
		}
	}
	sort.Strings(collector.projects)
	return true, collector.projects, nil
}

type baselineScopeCollector struct {
	seen     map[string]bool
	projects []string
}

func (collector *baselineScopeCollector) add(value string) error {
	value = strings.TrimSpace(value)
	if value == "" || strings.ContainsAny(value, `/\`) || value == "." || value == ".." {
		return fmt.Errorf("baseline project identity is invalid: %q", value)
	}
	if !collector.seen[value] {
		collector.seen[value] = true
		collector.projects = append(collector.projects, value)
	}
	return nil
}

func addCurrentBaselineProjects(collector *baselineScopeCollector, current string) error {
	currentDir, err := filepath.Abs(current)
	if err != nil {
		return err
	}
	info, statErr := os.Stat(currentDir)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("%w: inspect current screenshots: %w", artifacterr.ErrFilesystem, statErr)
	}
	if !info.IsDir() {
		return nil
	}
	return filepath.WalkDir(currentDir, func(fullPath string, entry os.DirEntry, walkErr error) error {
		return addCurrentBaselineProject(collector, currentDir, fullPath, entry, walkErr)
	})
}

func addCurrentBaselineProject(
	collector *baselineScopeCollector,
	currentDir, fullPath string,
	entry os.DirEntry,
	walkErr error,
) error {
	if walkErr != nil {
		return fmt.Errorf("%w: walk current screenshots: %w", artifacterr.ErrFilesystem, walkErr)
	}
	if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".png") {
		return nil
	}
	rel, err := filepath.Rel(currentDir, fullPath)
	if err != nil {
		return err
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) != 3 {
		return nil
	}
	return collector.add(parts[0])
}

type scopedBaselineState struct {
	opts               BaselineOptions
	destination        string
	unresolved         map[string]bool
	outcomes           map[string]*baselineOutcomes
	selected           map[string]ProjectBaseline
	selectedRuns       map[int64]ghRun
	selectedCounts     map[string]int
	artifactMeta       map[int64]ghArtifact
	runWorkflow        map[int64]string
	expectedByProject  map[string]map[string]bool
	expectedConfigured bool
}

func newScopedBaselineState(
	opts BaselineOptions,
	projects []string,
	destination string,
) *scopedBaselineState {
	state := &scopedBaselineState{
		opts:               opts,
		destination:        destination,
		unresolved:         make(map[string]bool, len(projects)),
		outcomes:           make(map[string]*baselineOutcomes, len(projects)),
		selected:           map[string]ProjectBaseline{},
		selectedRuns:       map[int64]ghRun{},
		selectedCounts:     map[string]int{},
		artifactMeta:       map[int64]ghArtifact{},
		runWorkflow:        map[int64]string{},
		expectedByProject:  expectedScenarioRequirements(opts.Expected),
		expectedConfigured: len(opts.Expected) > 0,
	}
	for _, project := range projects {
		state.unresolved[project] = true
		state.outcomes[project] = &baselineOutcomes{}
	}
	return state
}

func selectScopedBaseline(
	ctx context.Context,
	opts BaselineOptions,
	projects []string,
	destination string,
) (BaselineSelection, error) {
	if len(projects) == 0 {
		return BaselineSelection{
			Status:      BaselineStatusAwaiting,
			Label:       baselineAwaitingLabel,
			Reason:      BaselineReasonNoBaseline,
			Destination: destination,
			Projects:    []ProjectBaseline{},
		}, nil
	}
	runs, queryFailed := listBaselineRuns(ctx, opts)
	state := newScopedBaselineState(opts, projects, destination)
	if queryFailed {
		state.recordAll(baselineOutcomeQueryFailed)
	}
	for _, run := range runs {
		stop, err := state.processRun(ctx, run)
		if err != nil {
			return BaselineSelection{}, err
		}
		if stop {
			break
		}
	}
	return state.selection(projects), nil
}

func (state *scopedBaselineState) processRun(ctx context.Context, run ghRun) (bool, error) {
	if len(state.unresolved) == 0 {
		return true, nil
	}
	if !baselineRunEligible(run, state.opts) {
		return false, nil
	}
	snapshot, err := runattempt.Resolve(ctx, state.opts.Runner, runattempt.Request{
		Repository:     state.opts.Repository,
		RunID:          run.DatabaseID,
		Attempt:        run.Attempt,
		HeadSHA:        run.HeadSha,
		RequireSuccess: true,
	})
	if err != nil {
		state.recordAll(classifyBaselineAttemptError(err))
		return false, nil
	}
	run.Attempt = snapshot.Target.RunAttempt
	run.HeadSha = snapshot.Target.HeadSHA
	artifacts, err := listRunArtifacts(ctx, state.opts, run.DatabaseID, state.opts.ArtifactName)
	if err != nil {
		state.recordAll(baselineOutcomeQueryFailed)
		return false, nil
	}
	if err := snapshot.Revalidate(ctx, state.opts.Runner); err != nil {
		state.recordAll(classifyBaselineAttemptError(err))
		return false, nil
	}
	artifact, outcome := selectBaselineArtifact(artifacts, state.opts.ArtifactName, snapshot.Window, run.workflow)
	if outcome != "" {
		state.recordAll(outcome)
		return false, nil
	}
	tempDir, err := os.MkdirTemp("", "ci-report-baseline-*")
	if err != nil {
		return false, fmt.Errorf("%w: create baseline temp dir: %w", artifacterr.ErrFilesystem, err)
	}
	err = state.processArtifact(ctx, run, artifact, tempDir)
	removeAll(tempDir)
	if err != nil {
		return false, err
	}
	return false, nil
}

func (state *scopedBaselineState) processArtifact(
	ctx context.Context,
	run ghRun,
	artifact ghArtifact,
	tempDir string,
) error {
	downloadErr := downloadArtifact(ctx, state.opts, artifact.ID, tempDir)
	if downloadErr != nil {
		outcome, err := baselineDownloadError(downloadErr)
		if err != nil {
			return err
		}
		state.recordAll(outcome)
		return nil
	}
	filesByApp, pngCount, err := collectValidScreenshotsByApp(tempDir)
	if err != nil {
		if !errors.Is(err, artifacterr.ErrIncompatible) {
			return err
		}
		state.recordAll(baselineOutcomeIncompatible)
		return nil
	}
	if pngCount == 0 {
		state.recordAll(baselineOutcomeEmpty)
		return nil
	}
	return state.selectProjects(run, artifact, tempDir, filesByApp)
}

func (state *scopedBaselineState) selectProjects(
	run ghRun,
	artifact ghArtifact,
	tempDir string,
	filesByApp map[string][]string,
) error {
	for project := range state.unresolved {
		files := filesByApp[project]
		if len(files) == 0 {
			state.outcomes[project].record(baselineOutcomeProjectMissing)
			continue
		}
		if outcome := validateProjectBaselineEvidence(project, files, state.expectedByProject, state.expectedConfigured); outcome != "" {
			state.outcomes[project].record(outcome)
			continue
		}
		if err := copyScreenshotFiles(tempDir, state.destination, files); err != nil {
			return fmt.Errorf("%w: copy baseline screenshots: %w", artifacterr.ErrFilesystem, err)
		}
		state.recordSelectedProject(run, artifact, project, len(files))
	}
	return nil
}

func (state *scopedBaselineState) recordSelectedProject(
	run ghRun,
	artifact ghArtifact,
	project string,
	fileCount int,
) {
	state.selected[project] = ProjectBaseline{
		App:          project,
		Status:       BaselineStatusAvailable,
		Label:        fmt.Sprintf("%s run #%d", run.workflow, run.DatabaseID),
		Reason:       BaselineReasonAvailable,
		Workflow:     run.workflow,
		ArtifactName: artifact.Name,
		ArtifactID:   artifact.ID,
		Run: &RunProvenance{
			RunID:      run.DatabaseID,
			Attempt:    run.Attempt,
			RunURL:     run.URL,
			Commit:     run.HeadSha,
			Branch:     state.opts.Branch,
			CapturedAt: artifact.CreatedAt,
			Status:     CaptureStatusSucceeded,
			Scope:      "affected",
		},
	}
	state.selectedRuns[run.DatabaseID] = run
	state.runWorkflow[run.DatabaseID] = run.workflow
	state.artifactMeta[run.DatabaseID] = artifact
	state.selectedCounts[project] = fileCount
	delete(state.unresolved, project)
}

func (state *scopedBaselineState) recordAll(outcome string) {
	for project := range state.unresolved {
		state.outcomes[project].record(outcome)
	}
}

func (state *scopedBaselineState) selection(projects []string) BaselineSelection {
	selection := BaselineSelection{
		Destination: state.destination,
		Projects:    make([]ProjectBaseline, 0, len(projects)),
	}
	totalCount := 0
	for _, project := range projects {
		if selectedProject, ok := state.selected[project]; ok {
			selection.Projects = append(selection.Projects, selectedProject)
			totalCount += state.selectedCounts[project]
			continue
		}
		selection.Projects = append(selection.Projects, state.outcomes[project].projectSelection(project, state.destination))
	}
	selection.PNGCount = totalCount
	if len(state.selected) == 0 {
		state.applyUnavailableSelection(&selection)
		return selection
	}
	state.applyAvailableSelection(&selection)
	if len(state.unresolved) > 0 {
		selection.Reason = BaselineReasonPartial
		selection.Label += baselinePartialLabelSuffix
	}
	return selection
}

func (state *scopedBaselineState) applyUnavailableSelection(selection *BaselineSelection) {
	selection.Status = BaselineStatusAwaiting
	selection.Label = baselineAwaitingLabel
	selection.Reason = BaselineReasonNoBaseline
	if reason, label := aggregateProjectUnavailable(state.outcomes); reason != "" {
		selection.Status = BaselineStatusUnavailable
		selection.Reason = reason
		selection.Label = label
	}
}

func (state *scopedBaselineState) applyAvailableSelection(selection *BaselineSelection) {
	firstRunID := firstSelectedRun(state.selected)
	run := state.selectedRuns[firstRunID]
	artifact := state.artifactMeta[firstRunID]
	selection.Status = BaselineStatusAvailable
	selection.Reason = BaselineReasonAvailable
	selection.Label = fmt.Sprintf("%s run #%d", run.workflow, firstRunID)
	selection.Workflow = run.workflow
	selection.ArtifactName = artifact.Name
	selection.ArtifactID = artifact.ID
	if len(state.selectedRuns) != 1 {
		selection.Label = baselineScopedMixedLabel
		selection.Workflow = ""
		selection.ArtifactName = ""
		selection.ArtifactID = 0
		return
	}
	selection.Run = &RunProvenance{
		RunID:      run.DatabaseID,
		Attempt:    run.Attempt,
		RunURL:     run.URL,
		Commit:     run.HeadSha,
		Branch:     state.opts.Branch,
		CapturedAt: artifact.CreatedAt,
		Status:     CaptureStatusSucceeded,
		Scope:      "affected",
	}
}

func expectedScenarioRequirements(expected []ExpectedScenario) map[string]map[string]bool {
	requirements := map[string]map[string]bool{}
	for _, scenario := range expected {
		switch scenario.Outcome {
		case "not-applicable", "unsupported", "not-run", "unknown":
			continue
		}
		if requirements[scenario.App] == nil {
			requirements[scenario.App] = map[string]bool{}
		}
		key := scenario.App + "/" + scenario.Device + "/" + scenario.State
		requirements[scenario.App][key] = true
	}
	return requirements
}

func actualProjectScenarios(files []string) map[string]bool {
	actual := map[string]bool{}
	for _, rel := range files {
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if len(parts) != 3 {
			continue
		}
		state := strings.TrimSuffix(parts[2], filepath.Ext(parts[2]))
		actual[parts[0]+"/"+parts[1]+"/"+state] = true
	}
	return actual
}

func validateProjectBaselineEvidence(
	project string,
	files []string,
	expected map[string]map[string]bool,
	expectedConfigured bool,
) string {
	if !expectedConfigured {
		return ""
	}
	required := expected[project]
	if len(required) == 0 {
		return baselineOutcomeIncomplete
	}
	actual := actualProjectScenarios(files)
	if len(actual) == 0 {
		return baselineOutcomeIncomplete
	}
	for key := range required {
		if !actual[key] {
			return baselineOutcomeIncomplete
		}
	}
	for key := range actual {
		if !required[key] {
			return baselineOutcomeIncompatible
		}
	}
	return ""
}

func firstSelectedRun(selected map[string]ProjectBaseline) int64 {
	var values []int64
	seen := map[int64]bool{}
	for _, project := range selected {
		if project.Run == nil {
			continue
		}
		id, ok := runIDInt64(project.Run.RunID)
		if !ok || seen[id] {
			continue
		}
		seen[id] = true
		values = append(values, id)
	}
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	if len(values) == 0 {
		return 0
	}
	return values[0]
}

func runIDInt64(value any) (int64, bool) {
	switch typed := value.(type) {
	case int64:
		return typed, true
	case int:
		return int64(typed), true
	case float64:
		return int64(typed), true
	case string:
		var parsed int64
		_, err := fmt.Sscanf(typed, "%d", &parsed)
		return parsed, err == nil
	default:
		return 0, false
	}
}

func aggregateProjectUnavailable(outcomes map[string]*baselineOutcomes) (string, string) {
	reasons := map[string]bool{}
	queryFailed := false
	for _, outcome := range outcomes {
		if outcome.queryFailed {
			queryFailed = true
		}
		reasons[outcome.unavailableReasonKey()] = true
	}
	if queryFailed {
		return BaselineReasonQueryFailed, baselineQueryFailedLabel
	}
	for _, reason := range []string{
		BaselineReasonExpired, BaselineReasonMissing, BaselineReasonIncomplete,
		BaselineReasonIncompatible, BaselineReasonDownloadFailed, BaselineReasonEmpty,
	} {
		if reasons[reason] {
			switch reason {
			case BaselineReasonExpired:
				return reason, baselineUnavailableLabel
			case BaselineReasonMissing:
				return reason, baselineUnavailableLabel
			case BaselineReasonIncomplete:
				return reason, baselineIncompleteLabel
			case BaselineReasonIncompatible:
				return reason, baselineIncompatibleLabel
			case BaselineReasonDownloadFailed:
				return reason, baselineDownloadFailedLabel
			case BaselineReasonEmpty:
				return reason, baselineEmptyLabel
			}
		}
	}
	return "", ""
}

func normalizeBaselineOptions(opts BaselineOptions) (BaselineOptions, error) {
	if opts.Runner == nil && opts.StreamRunner == nil {
		opts.Runner = GhCommandRunner
		opts.StreamRunner = ghapi.DefaultStreamCall
	} else if opts.StreamRunner == nil {
		runner := opts.Runner
		opts.StreamRunner = func(ctx context.Context, args ...string) (io.ReadCloser, error) {
			data, err := runner(ctx, args...)
			if err != nil {
				return nil, err
			}
			return io.NopCloser(bytes.NewReader(data)), nil
		}
	} else if opts.Runner == nil {
		opts.Runner = GhCommandRunner
	}
	if len(opts.Workflows) == 0 {
		return opts, errors.New("baseline selection requires at least one workflow")
	}
	if opts.Branch == "" {
		opts.Branch = "main"
	}
	if opts.ArtifactName == "" {
		opts.ArtifactName = "web-screenshots"
	}
	if opts.Destination == "" {
		return opts, errors.New("baseline selection requires a destination directory")
	}
	if opts.Repository == "" {
		return opts, errors.New("baseline selection requires a repository")
	}
	if opts.MaxRuns <= 0 {
		opts.MaxRuns = 30
	}
	if opts.SourceRunID < 0 {
		return opts, errors.New("baseline source run id must be non-negative")
	}
	if strings.TrimSpace(opts.SourceCreatedAt) != "" {
		parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(opts.SourceCreatedAt))
		if err != nil {
			return opts, fmt.Errorf("baseline source created at must be RFC3339: %w", err)
		}
		opts.SourceCreatedAt = parsed.UTC().Format(time.RFC3339)
	}
	return opts, nil
}

func prepareBaselineDestination(destination string) error {
	if err := os.RemoveAll(destination); err != nil {
		return fmt.Errorf("%w: remove baseline destination: %w", artifacterr.ErrFilesystem, err)
	}
	if err := os.MkdirAll(destination, 0o755); err != nil {
		return fmt.Errorf("%w: create baseline destination: %w", artifacterr.ErrFilesystem, err)
	}
	return nil
}

func tryBaselineRun(
	ctx context.Context,
	opts BaselineOptions,
	run ghRun,
	destination string,
) (*BaselineSelection, string, error) {
	if !baselineRunEligible(run, opts) {
		return nil, baselineOutcomeSkipped, nil
	}
	snapshot, err := runattempt.Resolve(ctx, opts.Runner, runattempt.Request{
		Repository:     opts.Repository,
		RunID:          run.DatabaseID,
		Attempt:        run.Attempt,
		HeadSHA:        run.HeadSha,
		RequireSuccess: true,
	})
	if err != nil {
		return nil, classifyBaselineAttemptError(err), nil
	}
	run.Attempt = snapshot.Target.RunAttempt
	run.HeadSha = snapshot.Target.HeadSHA
	artifacts, err := listRunArtifacts(ctx, opts, run.DatabaseID, opts.ArtifactName)
	if err != nil {
		return nil, baselineOutcomeQueryFailed, nil
	}
	if err := snapshot.Revalidate(ctx, opts.Runner); err != nil {
		return nil, classifyBaselineAttemptError(err), nil
	}
	artifact, outcome := selectBaselineArtifact(artifacts, opts.ArtifactName, snapshot.Window, run.workflow)
	if outcome != "" {
		return nil, outcome, nil
	}
	tempDir, err := os.MkdirTemp("", "ci-report-baseline-*")
	if err != nil {
		return nil, "", fmt.Errorf("%w: create baseline temp dir: %w", artifacterr.ErrFilesystem, err)
	}
	defer removeAll(tempDir)
	if err := downloadArtifact(ctx, opts, artifact.ID, tempDir); err != nil {
		outcome, err := baselineDownloadError(err)
		return nil, outcome, err
	}
	pngCount, err := countValidScreenshots(tempDir)
	if err != nil {
		if errors.Is(err, artifacterr.ErrIncompatible) {
			return nil, baselineOutcomeIncompatible, nil
		}
		return nil, "", err
	}
	if pngCount == 0 {
		return nil, baselineOutcomeEmpty, nil
	}
	if err := copyTree(tempDir, destination); err != nil {
		return nil, "", fmt.Errorf("%w: copy baseline screenshots: %w", artifacterr.ErrFilesystem, err)
	}
	selection := buildBaselineSelection(opts, run, artifact, pngCount, destination)
	return &selection, baselineOutcomeSelected, nil
}

func classifyBaselineAttemptError(err error) string {
	if errors.Is(err, runattempt.ErrProvenanceMismatch) {
		return baselineOutcomeIncompatible
	}
	return baselineOutcomeQueryFailed
}

func baselineDownloadError(err error) (string, error) {
	switch {
	case errors.Is(err, artifacterr.ErrIncompatible):
		return baselineOutcomeIncompatible, nil
	case errors.Is(err, artifacterr.ErrDownload):
		return baselineOutcomeDownloadFailed, nil
	default:
		return "", err
	}
}

type baselineArtifactDisposition int

const (
	baselineArtifactOutside baselineArtifactDisposition = iota
	baselineArtifactUnattributable
	baselineArtifactExpired
	baselineArtifactCandidate
)

type baselineArtifactMatches struct {
	candidates     []ghArtifact
	expired        bool
	named          bool
	unattributable bool
}

func selectBaselineArtifact(artifacts []ghArtifact, name string, window runattempt.Window, workflow string) (ghArtifact, string) {
	state := inspectBaselineArtifacts(artifacts, name, window)
	switch {
	case state.unattributable || len(state.candidates) > 1:
		return ghArtifact{}, baselineOutcomeIncompatible
	case len(state.candidates) == 1:
		return state.candidates[0], ""
	case state.expired:
		return ghArtifact{}, baselineOutcomeExpired
	case state.named:
		return ghArtifact{}, baselineOutcomeIncompatible
	case workflow == "ci.yml":
		return ghArtifact{}, baselineOutcomeSkipped
	default:
		return ghArtifact{}, baselineOutcomeMissing
	}
}

func inspectBaselineArtifacts(artifacts []ghArtifact, name string, window runattempt.Window) baselineArtifactMatches {
	var state baselineArtifactMatches
	for _, artifact := range artifacts {
		if artifact.Name != name {
			continue
		}
		state.named = true
		switch classifyBaselineArtifact(artifact, window) {
		case baselineArtifactUnattributable:
			state.unattributable = true
		case baselineArtifactExpired:
			state.expired = true
		case baselineArtifactCandidate:
			state.candidates = append(state.candidates, artifact)
		}
	}
	return state
}

func classifyBaselineArtifact(artifact ghArtifact, window runattempt.Window) baselineArtifactDisposition {
	if artifact.ID <= 0 || artifact.CreatedAt == "" {
		return baselineArtifactUnattributable
	}
	created, err := time.Parse(time.RFC3339, artifact.CreatedAt)
	if err != nil {
		return baselineArtifactUnattributable
	}
	if !window.Contains(created) {
		return baselineArtifactOutside
	}
	if artifact.Expired {
		return baselineArtifactExpired
	}
	return baselineArtifactCandidate
}

func buildBaselineSelection(
	opts BaselineOptions,
	run ghRun,
	artifact ghArtifact,
	pngCount int,
	destination string,
) BaselineSelection {
	provenance := &RunProvenance{
		RunID:      run.DatabaseID,
		Attempt:    run.Attempt,
		RunURL:     run.URL,
		Commit:     run.HeadSha,
		Branch:     opts.Branch,
		CapturedAt: artifact.CreatedAt,
		Status:     CaptureStatusSucceeded,
		Scope:      "full",
	}
	return BaselineSelection{
		Status:       BaselineStatusAvailable,
		Label:        fmt.Sprintf("%s run #%d", run.workflow, run.DatabaseID),
		Reason:       BaselineReasonAvailable,
		Workflow:     run.workflow,
		ArtifactName: artifact.Name,
		ArtifactID:   artifact.ID,
		Run:          provenance,
		PNGCount:     pngCount,
		Destination:  destination,
	}
}

func (outcomes *baselineOutcomes) record(outcome string) {
	switch outcome {
	case baselineOutcomeMissing:
		outcomes.missing = true
	case baselineOutcomeExpired:
		outcomes.expired = true
	case baselineOutcomeIncomplete:
		outcomes.incomplete = true
	case baselineOutcomeIncompatible:
		outcomes.incompatible = true
	case baselineOutcomeDownloadFailed:
		outcomes.downloadFailed = true
	case baselineOutcomeEmpty:
		outcomes.empty = true
	case baselineOutcomeQueryFailed:
		outcomes.queryFailed = true
	}
}

func (outcomes baselineOutcomes) selection(destination string) BaselineSelection {
	selection := BaselineSelection{
		Status:      BaselineStatusAwaiting,
		Label:       baselineAwaitingLabel,
		Reason:      BaselineReasonNoBaseline,
		Destination: destination,
	}
	reason, label := outcomes.unavailableReason()
	if reason == "" {
		return selection
	}
	selection.Status = BaselineStatusUnavailable
	selection.Reason = reason
	selection.Label = label
	return selection
}

func (outcomes *baselineOutcomes) unavailableReasonKey() string {
	reason, _ := outcomes.unavailableReason()
	return reason
}

func (outcomes *baselineOutcomes) projectSelection(app, destination string) ProjectBaseline {
	reason, label := outcomes.unavailableReason()
	if reason != "" {
		return ProjectBaseline{
			App:    app,
			Status: BaselineStatusUnavailable,
			Label:  label,
			Reason: reason,
		}
	}
	return ProjectBaseline{
		App:    app,
		Status: BaselineStatusAwaiting,
		Label:  fmt.Sprintf("none (no compatible baseline for %s)", app),
		Reason: BaselineReasonNoBaseline,
	}
}

func (outcomes baselineOutcomes) unavailableReason() (string, string) {
	switch {
	case outcomes.expired:
		return BaselineReasonExpired, baselineUnavailableLabel
	case outcomes.missing:
		return BaselineReasonMissing, baselineUnavailableLabel
	case outcomes.incomplete:
		return BaselineReasonIncomplete, baselineIncompleteLabel
	case outcomes.incompatible:
		return BaselineReasonIncompatible, baselineIncompatibleLabel
	case outcomes.downloadFailed:
		return BaselineReasonDownloadFailed, baselineDownloadFailedLabel
	case outcomes.empty:
		return BaselineReasonEmpty, baselineEmptyLabel
	case outcomes.queryFailed:
		return BaselineReasonQueryFailed, baselineQueryFailedLabel
	default:
		return "", ""
	}
}

// LoadBaselineSelection reads a baseline selection JSON report.
func LoadBaselineSelection(path string) (BaselineSelection, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return BaselineSelection{}, fmt.Errorf("read baseline selection: %w", err)
	}
	var selection BaselineSelection
	if err := json.Unmarshal(data, &selection); err != nil {
		return BaselineSelection{}, fmt.Errorf("parse baseline selection: %w", err)
	}
	return selection, nil
}

// WriteBaselineSelection writes a baseline selection JSON report.
func WriteBaselineSelection(path string, selection BaselineSelection) error {
	data, err := json.MarshalIndent(selection, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func listBaselineRuns(ctx context.Context, opts BaselineOptions) ([]ghRun, bool) {
	var runs []ghRun
	queryFailed := false
	workflows := append([]string(nil), opts.Workflows...)
	sort.Strings(workflows)
	for _, workflow := range workflows {
		listed, failed := listWorkflowRuns(ctx, opts, workflow)
		if failed {
			queryFailed = true
		}
		runs = append(runs, listed...)
	}
	sort.Slice(runs, func(left, right int) bool {
		leftTime, _ := time.Parse(time.RFC3339, runs[left].CreatedAt)
		rightTime, _ := time.Parse(time.RFC3339, runs[right].CreatedAt)
		if !leftTime.Equal(rightTime) {
			return leftTime.After(rightTime)
		}
		return runs[left].DatabaseID > runs[right].DatabaseID
	})
	return runs, queryFailed
}

func listWorkflowRuns(ctx context.Context, opts BaselineOptions, workflow string) ([]ghRun, bool) {
	output, err := opts.Runner(
		ctx,
		"run", "list",
		"--repo", opts.Repository,
		"--workflow", workflow,
		"--branch", opts.Branch,
		"--status", "completed",
		"--limit", fmt.Sprintf("%d", opts.MaxRuns),
		"--json", "databaseId,conclusion,createdAt,headSha,url,attempt",
	)
	if err != nil {
		return nil, true
	}
	var listed []ghRun
	if err := json.Unmarshal(output, &listed); err != nil {
		return nil, true
	}
	runs := make([]ghRun, 0, len(listed))
	for _, run := range listed {
		if run.Conclusion == "success" {
			run.workflow = workflow
			runs = append(runs, run)
		}
	}
	return runs, false
}

func listRunArtifacts(ctx context.Context, opts BaselineOptions, runID int64, name string) ([]ghArtifact, error) {
	endpoint := fmt.Sprintf("repos/%s/actions/runs/%d/artifacts", opts.Repository, runID)
	query := url.Values{}
	if trimmed := strings.TrimSpace(name); trimmed != "" {
		query.Set("name", trimmed)
	}
	artifacts, err := ghapi.Paginate(
		ctx,
		opts.Runner,
		fmt.Sprintf("artifacts for run %d", runID),
		endpoint,
		query,
		ghapi.DefaultMaxPages,
		decodeBaselineArtifactsPage,
	)
	if err != nil {
		return nil, err
	}
	if err := ghapi.EnsureUniqueIDs(artifacts, func(item ghArtifact) int64 { return item.ID }, "artifact"); err != nil {
		return nil, err
	}
	return artifacts, nil
}

func decodeBaselineArtifactsPage(raw []byte) ([]ghArtifact, int, error) {
	var response ghArtifactResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		return nil, 0, err
	}
	return response.Artifacts, response.TotalCount, nil
}

func downloadArtifact(ctx context.Context, opts BaselineOptions, artifactID int64, destination string) error {
	if opts.StreamRunner != nil {
		return artifactzip.DownloadStream(ctx, opts.StreamRunner, opts.Repository, artifactID, destination, artifactzip.DefaultMaxBytes)
	}
	return artifactzip.Download(ctx, opts.Runner, opts.Repository, artifactID, destination, artifactzip.DefaultMaxBytes)
}

func countValidScreenshots(root string) (int, error) {
	_, count, err := collectValidScreenshotsByApp(root)
	return count, err
}

func collectValidScreenshotsByApp(root string) (map[string][]string, int, error) {
	byApp := map[string][]string{}
	count := 0
	err := filepath.WalkDir(root, func(fullPath string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("%w: walk baseline screenshots: %w", artifacterr.ErrFilesystem, walkErr)
		}
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".png") {
			return nil
		}
		rel, err := filepath.Rel(root, fullPath)
		if err != nil {
			return fmt.Errorf("%w: resolve baseline screenshot path: %w", artifacterr.ErrFilesystem, err)
		}
		relSlash := filepath.ToSlash(rel)
		parts := strings.Split(relSlash, "/")
		if len(parts) != 3 {
			return nil
		}
		for _, part := range parts {
			if strings.TrimSpace(part) == "" {
				return nil
			}
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("%w: baseline screenshot is not a regular file: %s", artifacterr.ErrIncompatible, relSlash)
		}
		if err := validateScreenshotPNG(fullPath, relSlash); err != nil {
			return err
		}
		byApp[parts[0]] = append(byApp[parts[0]], relSlash)
		count++
		return nil
	})
	return byApp, count, err
}

func copyScreenshotFiles(sourceRoot, destinationRoot string, files []string) error {
	for _, rel := range files {
		clean := filepath.Clean(filepath.FromSlash(rel))
		if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return fmt.Errorf("%w: unsafe baseline screenshot path: %s", artifacterr.ErrIncompatible, rel)
		}
		source := filepath.Join(sourceRoot, clean)
		target := filepath.Join(destinationRoot, clean)
		if err := copyFile(source, target); err != nil {
			return err
		}
	}
	return nil
}

func validateScreenshotPNG(fullPath, rel string) error {
	file, err := os.Open(fullPath)
	if err != nil {
		return fmt.Errorf("%w: open baseline screenshot %s: %w", artifacterr.ErrFilesystem, rel, err)
	}
	config, decodeErr := png.DecodeConfig(file)
	if decodeErr != nil {
		_ = file.Close()
		return fmt.Errorf("%w: baseline screenshot is not a valid PNG: %s", artifacterr.ErrIncompatible, rel)
	}
	if err := validatePNGDimensions(config.Width, config.Height); err != nil {
		_ = file.Close()
		return fmt.Errorf("%w: %v: %s", artifacterr.ErrIncompatible, err, rel)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		_ = file.Close()
		return fmt.Errorf("%w: rewind baseline screenshot %s: %w", artifacterr.ErrFilesystem, rel, err)
	}
	_, decodeErr = png.Decode(file)
	closeErr := file.Close()
	if decodeErr != nil {
		return fmt.Errorf("%w: baseline screenshot is not a valid PNG: %s", artifacterr.ErrIncompatible, rel)
	}
	if closeErr != nil {
		return fmt.Errorf("%w: close baseline screenshot %s: %w", artifacterr.ErrFilesystem, rel, closeErr)
	}
	return nil
}

func validatePNGDimensions(width, height int) error {
	if width <= 0 || height <= 0 {
		return fmt.Errorf("baseline screenshot has invalid dimensions %dx%d", width, height)
	}
	if width > MaxScreenshotDimension || height > MaxScreenshotDimension ||
		int64(width)*int64(height) > MaxScreenshotPixels {
		return fmt.Errorf(
			"baseline screenshot dimensions %dx%d exceed limits (max %dx%d, %d pixels)",
			width, height, MaxScreenshotDimension, MaxScreenshotDimension, MaxScreenshotPixels,
		)
	}
	return nil
}

func removeAll(path string) {
	_ = os.RemoveAll(path)
}
