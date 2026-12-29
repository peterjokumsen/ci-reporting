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
	BaselineReasonIncompatible   = "artifact-incompatible"
	BaselineReasonDownloadFailed = "artifact-download-failed"
	BaselineReasonEmpty          = "artifact-empty"
	BaselineReasonQueryFailed    = "baseline-query-failed"
	baselineAwaitingLabel        = "none (first run - no baseline yet)"
	baselineUnavailableLabel     = "unavailable (baseline artifact missing or expired)"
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
	baselineOutcomeIncompatible   = "incompatible"
	baselineOutcomeDownloadFailed = "download-failed"
	baselineOutcomeEmpty          = "empty"
	baselineOutcomeQueryFailed    = "query-failed"
)

// CommandRunner executes gh with the provided arguments and returns stdout.
type CommandRunner func(ctx context.Context, args ...string) ([]byte, error)

// BaselineOptions configures selecting a screenshot baseline artifact.
type BaselineOptions struct {
	Workflows    []string
	Branch       string
	ArtifactName string
	Destination  string
	Repository   string
	ExcludeRunID int64
	MaxRuns      int
	Runner       CommandRunner
}

// BaselineSelection describes the baseline choice and why it was made.
type BaselineSelection struct {
	Status      string         `json:"status"`
	Label       string         `json:"label"`
	Reason      string         `json:"reason"`
	Workflow    string         `json:"workflow,omitempty"`
	Run         *RunProvenance `json:"run,omitempty"`
	PNGCount    int            `json:"pngCount,omitempty"`
	Destination string         `json:"destination,omitempty"`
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
	incompatible   bool
	downloadFailed bool
	empty          bool
	queryFailed    bool
}

// GhCommandRunner executes the GitHub CLI and preserves useful stderr in errors.
func GhCommandRunner(ctx context.Context, args ...string) ([]byte, error) {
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
		message := strings.TrimSpace(stderr.String())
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
	runs, queryFailed := listBaselineRuns(ctx, opts)
	outcomes := baselineOutcomes{queryFailed: queryFailed}
	for _, run := range runs {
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

func normalizeBaselineOptions(opts BaselineOptions) (BaselineOptions, error) {
	if opts.Runner == nil {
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
	if run.DatabaseID == opts.ExcludeRunID {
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
		Status:     "succeeded",
		Scope:      "full",
	}
	return BaselineSelection{
		Status:      BaselineStatusAvailable,
		Label:       fmt.Sprintf("%s run #%d", run.workflow, run.DatabaseID),
		Reason:      BaselineReasonAvailable,
		Workflow:    run.workflow,
		Run:         provenance,
		PNGCount:    pngCount,
		Destination: destination,
	}
}

func (outcomes *baselineOutcomes) record(outcome string) {
	switch outcome {
	case baselineOutcomeMissing:
		outcomes.missing = true
	case baselineOutcomeExpired:
		outcomes.expired = true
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

func (outcomes baselineOutcomes) unavailableReason() (string, string) {
	switch {
	case outcomes.expired:
		return BaselineReasonExpired, baselineUnavailableLabel
	case outcomes.missing:
		return BaselineReasonMissing, baselineUnavailableLabel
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
	return artifactzip.Download(ctx, opts.Runner, opts.Repository, artifactID, destination, artifactzip.DefaultMaxBytes)
}

func countValidScreenshots(root string) (int, error) {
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
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if len(parts) != 3 {
			return nil
		}
		for _, part := range parts {
			if strings.TrimSpace(part) == "" {
				return nil
			}
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("%w: baseline screenshot is not a regular file: %s", artifacterr.ErrIncompatible, rel)
		}
		if err := validateScreenshotPNG(fullPath, rel); err != nil {
			return err
		}
		count++
		return nil
	})
	return count, err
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
