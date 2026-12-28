package reporting

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	maxAPIPages               = 10
	maxArtifactEntries        = 5000
	artifactStatusDownloaded  = "downloaded"
	artifactStatusMissing     = "missing"
	artifactStatusExpired     = "expired"
	artifactStatusMissingFile = "missing-file"
)

var (
	secretPattern  = regexp.MustCompile(`(gh[pso]_[A-Za-z0-9_]{8,}|github_pat_[A-Za-z0-9_]{8,})`)
	headSHAPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// APIRunner executes gh with provided arguments and returns stdout.
type APIRunner func(ctx context.Context, args ...string) ([]byte, error)

// GhAPIRunner executes the GitHub CLI and redacts token-like output.
func GhAPIRunner(ctx context.Context, args ...string) ([]byte, error) {
	executable, err := exec.LookPath("gh")
	if err != nil {
		return nil, err
	}
	command := exec.CommandContext(ctx, executable, args...)
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		message := strings.TrimSpace(redactSecrets(stderr.String()))
		if message != "" {
			return nil, fmt.Errorf("%w: %s", err, message)
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}

func redactSecrets(value string) string {
	return secretPattern.ReplaceAllString(value, "[redacted]")
}

// CollectOptions configures explicit, attempt-scoped GitHub evidence collection.
type CollectOptions struct {
	Repository   string
	RunID        int64
	RunAttempt   int
	OutputDir    string
	Config       *Config
	Context      Context
	Runner       APIRunner
	HTTPClient   *http.Client
	SonarBaseURL string
	Out          io.Writer
}

// ArtifactStatus records how one configured artifact mapping was resolved.
type ArtifactStatus struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Path   string `json:"path,omitempty"`
	Reason string `json:"reason,omitempty"`
}

type artifactStatusDocument struct {
	Artifacts []ArtifactStatus `json:"artifacts"`
}

// CollectResult describes collected evidence for summaries and callers.
type CollectResult struct {
	Run       Run
	Context   Context
	Artifacts []ArtifactStatus
}

type attemptWindow struct {
	start time.Time
	end   *time.Time
}

// Collect fetches an exact workflow run attempt, its jobs/checks/artifacts and
// configured optional evidence. Attempt identity and provenance mismatches fail
// closed; absence of optional artifacts is recorded without fabricating data.
func Collect(ctx context.Context, opts CollectOptions) (result CollectResult, err error) {
	defer func() {
		if err != nil {
			err = errors.New(redactSecrets(err.Error()))
		}
	}()
	if err := validateCollectOptions(&opts); err != nil {
		return CollectResult{}, err
	}
	run, latestAttempt, runRaw, err := fetchRunAttempt(ctx, opts)
	if err != nil {
		return CollectResult{}, err
	}
	outputDir, err := filepath.Abs(opts.OutputDir)
	if err != nil {
		return CollectResult{}, err
	}
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return CollectResult{}, err
	}
	if err := os.WriteFile(filepath.Join(outputDir, "run.json"), runRaw, 0o644); err != nil {
		return CollectResult{}, err
	}
	if err := collectJobsAndChecks(ctx, opts, run, outputDir); err != nil {
		return CollectResult{}, err
	}
	window, err := attemptWindowFor(ctx, opts, run, latestAttempt)
	if err != nil {
		return CollectResult{}, err
	}
	artifacts, err := fetchAttemptArtifacts(ctx, opts, window)
	if err != nil {
		return CollectResult{}, err
	}
	if err := writeJSON(filepath.Join(outputDir, "artifacts.json"), map[string]any{"artifacts": artifacts}); err != nil {
		return CollectResult{}, err
	}
	runContext, err := buildRunContext(ctx, opts, run)
	if err != nil {
		return CollectResult{}, err
	}
	if err := writeJSON(filepath.Join(outputDir, "context.json"), runContext); err != nil {
		return CollectResult{}, err
	}
	statuses, err := collectArtifacts(ctx, opts, outputDir, artifacts)
	if err != nil {
		return CollectResult{}, err
	}
	if len(statuses) > 0 {
		if err := writeJSON(filepath.Join(outputDir, "artifact-status.json"), artifactStatusDocument{Artifacts: statuses}); err != nil {
			return CollectResult{}, err
		}
	}
	if opts.Config.Sonar != nil {
		if err := fetchSonarEvidence(ctx, opts, outputDir, runContext); err != nil {
			return CollectResult{}, err
		}
	}
	return CollectResult{Run: run, Context: runContext, Artifacts: statuses}, nil
}

func collectJobsAndChecks(ctx context.Context, opts CollectOptions, run Run, outputDir string) error {
	jobs, err := fetchAttemptJobs(ctx, opts, run)
	if err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(outputDir, "jobs.json"), jobs); err != nil {
		return err
	}
	checks, err := fetchCheckRuns(ctx, opts, run)
	if err != nil {
		return err
	}
	return writeJSON(filepath.Join(outputDir, "checks.json"), map[string]any{"check_runs": checks})
}

func validateCollectOptions(opts *CollectOptions) error {
	opts.Repository = strings.TrimSpace(opts.Repository)
	if !repositoryPattern.MatchString(opts.Repository) {
		return fmt.Errorf("invalid repository: %q", opts.Repository)
	}
	if opts.RunID <= 0 {
		return errors.New("run id must be a positive integer")
	}
	if opts.RunAttempt < 0 {
		return errors.New("run attempt must be a positive integer when provided")
	}
	if strings.TrimSpace(opts.OutputDir) == "" {
		return errors.New("output directory is required")
	}
	if opts.Runner == nil {
		opts.Runner = GhAPIRunner
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
	config := DefaultConfig()
	if opts.Config != nil {
		config = *opts.Config
	}
	normalized, err := NormalizeConfig(config)
	if err != nil {
		return err
	}
	opts.Config = &normalized
	opts.Context.Repository = opts.Repository
	return nil
}

func fetchRunAttempt(ctx context.Context, opts CollectOptions) (Run, int, []byte, error) {
	latestRaw, err := opts.Runner(ctx, "api", fmt.Sprintf("repos/%s/actions/runs/%d", opts.Repository, opts.RunID))
	if err != nil {
		return Run{}, 0, nil, fmt.Errorf("read source run %d: %w", opts.RunID, err)
	}
	var latest runAttemptDocument
	if err := json.Unmarshal(latestRaw, &latest); err != nil {
		return Run{}, 0, nil, fmt.Errorf("parse source run %d: %w", opts.RunID, err)
	}
	if latest.ID != opts.RunID || latest.RunAttempt < 1 {
		return Run{}, 0, nil, fmt.Errorf("source run metadata does not match run id %d", opts.RunID)
	}
	attempt := opts.RunAttempt
	if attempt == 0 {
		attempt = latest.RunAttempt
	}
	if attempt > latest.RunAttempt {
		return Run{}, 0, nil, fmt.Errorf("requested attempt %d exceeds latest attempt %d for run %d", attempt, latest.RunAttempt, opts.RunID)
	}
	raw, err := opts.Runner(ctx, "api", fmt.Sprintf("repos/%s/actions/runs/%d/attempts/%d", opts.Repository, opts.RunID, attempt))
	if err != nil {
		return Run{}, 0, nil, fmt.Errorf("read source run %d attempt %d: %w", opts.RunID, attempt, err)
	}
	var run Run
	if err := json.Unmarshal(raw, &run); err != nil {
		return Run{}, 0, nil, fmt.Errorf("parse source run %d attempt %d: %w", opts.RunID, attempt, err)
	}
	if err := validateRunMetadata(opts, run, attempt); err != nil {
		return Run{}, 0, nil, err
	}
	normalized, err := json.MarshalIndent(run, "", "  ")
	if err != nil {
		return Run{}, 0, nil, err
	}
	normalized = append(normalized, '\n')
	return run, latest.RunAttempt, normalized, nil
}

func validateRunMetadata(opts CollectOptions, run Run, attempt int) error {
	if run.ID != opts.RunID {
		return fmt.Errorf("source run metadata id %d does not match requested run %d", run.ID, opts.RunID)
	}
	if run.Attempt != attempt {
		return fmt.Errorf("source run metadata attempt %d does not match requested attempt %d", run.Attempt, attempt)
	}
	if !headSHAPattern.MatchString(run.HeadSHA) {
		return fmt.Errorf("source run metadata head_sha is invalid: %q", run.HeadSHA)
	}
	if strings.TrimSpace(run.Event) == "" || strings.TrimSpace(run.HeadBranch) == "" || strings.TrimSpace(run.Status) == "" {
		return errors.New("source run metadata is missing event, head branch or status")
	}
	if run.Repository == nil || !strings.EqualFold(run.Repository.FullName, opts.Repository) {
		return fmt.Errorf("source run repository does not match %s", opts.Repository)
	}
	if run.HeadRepository == nil || strings.TrimSpace(run.HeadRepository.FullName) == "" {
		return errors.New("source run metadata is missing head_repository provenance")
	}
	return nil
}

type runAttemptDocument struct {
	ID         int64 `json:"id"`
	RunAttempt int   `json:"run_attempt"`
}

func fetchPaginated[T any](ctx context.Context, opts CollectOptions, description, prefix string, decode func([]byte) ([]T, int, error)) ([]T, error) {
	var all []T
	for page := 1; page <= maxAPIPages; page++ {
		raw, err := opts.Runner(ctx, "api", fmt.Sprintf("%s?per_page=100&page=%d", prefix, page))
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", description, err)
		}
		items, total, err := decode(raw)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", description, err)
		}
		all = append(all, items...)
		if len(items) < 100 || (total > 0 && len(all) >= total) {
			return nonNilSlice(all), nil
		}
	}
	return nil, fmt.Errorf("%s exceeded %d pages", description, maxAPIPages)
}

func nonNilSlice[T any](values []T) []T {
	if values == nil {
		return make([]T, 0)
	}
	return values
}

func fetchAttemptJobs(ctx context.Context, opts CollectOptions, run Run) (jobsDocument, error) {
	prefix := fmt.Sprintf("repos/%s/actions/runs/%d/attempts/%d/jobs", opts.Repository, opts.RunID, run.Attempt)
	jobs, err := fetchPaginated(ctx, opts, fmt.Sprintf("jobs for run %d attempt %d", opts.RunID, run.Attempt), prefix, decodeJobsPage)
	if err != nil {
		return jobsDocument{}, err
	}
	return jobsDocument{Jobs: jobs}, nil
}

func decodeJobsPage(raw []byte) ([]Job, int, error) {
	var pageDocument struct {
		TotalCount int   `json:"total_count"`
		Jobs       []Job `json:"jobs"`
	}
	if err := json.Unmarshal(raw, &pageDocument); err != nil {
		return nil, 0, err
	}
	return pageDocument.Jobs, pageDocument.TotalCount, nil
}

func fetchAttemptArtifacts(ctx context.Context, opts CollectOptions, window attemptWindow) ([]Artifact, error) {
	prefix := fmt.Sprintf("repos/%s/actions/runs/%d/artifacts", opts.Repository, opts.RunID)
	all, err := fetchPaginated(ctx, opts, fmt.Sprintf("artifacts for run %d", opts.RunID), prefix, decodeArtifactsPage)
	if err != nil {
		return nil, err
	}
	filtered := make([]Artifact, 0, len(all))
	for _, artifact := range all {
		include, includeErr := artifactInWindow(artifact, window)
		if includeErr != nil {
			return nil, includeErr
		}
		if include {
			filtered = append(filtered, artifact)
		}
	}
	return filtered, nil
}

func decodeArtifactsPage(raw []byte) ([]Artifact, int, error) {
	var pageDocument struct {
		TotalCount int        `json:"total_count"`
		Artifacts  []Artifact `json:"artifacts"`
	}
	if err := json.Unmarshal(raw, &pageDocument); err != nil {
		return nil, 0, err
	}
	return pageDocument.Artifacts, pageDocument.TotalCount, nil
}

func artifactInWindow(artifact Artifact, window attemptWindow) (bool, error) {
	created, ok := parseTime(artifact.CreatedAt)
	if !ok {
		return false, fmt.Errorf("artifact %q is missing a valid created_at timestamp", artifact.Name)
	}
	if created.Before(window.start) {
		return false, nil
	}
	if window.end != nil && !created.Before(*window.end) {
		return false, nil
	}
	return true, nil
}

func attemptWindowFor(ctx context.Context, opts CollectOptions, run Run, latestAttempt int) (attemptWindow, error) {
	started, ok := parseTime(run.RunStartedAt)
	if !ok {
		return attemptWindow{}, fmt.Errorf("run %d attempt %d is missing run_started_at; cannot scope artifacts to one attempt", opts.RunID, run.Attempt)
	}
	window := attemptWindow{start: started}
	if run.Attempt >= latestAttempt {
		return window, nil
	}
	raw, err := opts.Runner(ctx, "api", fmt.Sprintf("repos/%s/actions/runs/%d/attempts/%d", opts.Repository, opts.RunID, run.Attempt+1))
	if err != nil {
		return attemptWindow{}, fmt.Errorf("read next attempt %d for run %d: %w", run.Attempt+1, opts.RunID, err)
	}
	var next Run
	if err := json.Unmarshal(raw, &next); err != nil {
		return attemptWindow{}, fmt.Errorf("parse next attempt %d for run %d: %w", run.Attempt+1, opts.RunID, err)
	}
	if next.ID != opts.RunID || next.Attempt != run.Attempt+1 {
		return attemptWindow{}, fmt.Errorf("next attempt metadata does not match run %d attempt %d", opts.RunID, run.Attempt+1)
	}
	nextStarted, ok := parseTime(next.RunStartedAt)
	if !ok || nextStarted.Before(started) {
		return attemptWindow{}, fmt.Errorf("next attempt %d for run %d has invalid run_started_at", run.Attempt+1, opts.RunID)
	}
	window.end = &nextStarted
	return window, nil
}

func fetchCheckRuns(ctx context.Context, opts CollectOptions, run Run) ([]CheckRun, error) {
	if !headSHAPattern.MatchString(run.HeadSHA) {
		return nil, fmt.Errorf("source run head_sha is invalid: %q", run.HeadSHA)
	}
	prefix := fmt.Sprintf("repos/%s/commits/%s/check-runs", opts.Repository, run.HeadSHA)
	checks, err := fetchPaginated(ctx, opts, fmt.Sprintf("check runs for commit %s", run.HeadSHA), prefix, decodeChecksPage)
	if err != nil {
		return nil, err
	}
	for _, check := range checks {
		if !headSHAPattern.MatchString(check.HeadSHA) || !strings.EqualFold(check.HeadSHA, run.HeadSHA) {
			return nil, fmt.Errorf("check run %q is not attributed to commit %s", check.Name, run.HeadSHA)
		}
	}
	return checks, nil
}

func decodeChecksPage(raw []byte) ([]CheckRun, int, error) {
	var pageDocument struct {
		TotalCount int        `json:"total_count"`
		CheckRuns  []CheckRun `json:"check_runs"`
	}
	if err := json.Unmarshal(raw, &pageDocument); err != nil {
		return nil, 0, err
	}
	return pageDocument.CheckRuns, pageDocument.TotalCount, nil
}

func buildRunContext(ctx context.Context, opts CollectOptions, run Run) (Context, error) {
	contextValue, err := baseRunContext(opts, run)
	if err != nil {
		return Context{}, err
	}
	if err := applyRunIdentityOverrides(&contextValue, opts.Context, run); err != nil {
		return Context{}, err
	}
	if err := applyPRContextOverrides(&contextValue, opts.Context); err != nil {
		return Context{}, err
	}
	if err := discoverPullRequest(ctx, opts, &contextValue, run); err != nil {
		return Context{}, err
	}
	applyMetadataOverrides(&contextValue, opts.Context)
	if err := validateContextProvenance(contextValue); err != nil {
		return Context{}, err
	}
	return contextValue, nil
}

func baseRunContext(opts CollectOptions, run Run) (Context, error) {
	contextValue := Context{
		Repository:     opts.Repository,
		Event:          run.Event,
		Ref:            run.HeadBranch,
		HeadSHA:        run.HeadSHA,
		Workflow:       run.Name,
		RunID:          run.ID,
		Attempt:        run.Attempt,
		RunURL:         run.URL,
		Conclusion:     run.Conclusion,
		Lane:           "source",
		HeadRepository: run.HeadRepository.FullName,
		Fork:           !strings.EqualFold(run.HeadRepository.FullName, opts.Repository),
	}
	if run.Event == "push" {
		contextValue.BaseRef = run.HeadBranch
		contextValue.BaseSHA = run.HeadSHA
	}
	if len(run.PullRequests) == 0 {
		return contextValue, nil
	}
	pr := run.PullRequests[0]
	if pr.Number <= 0 || strings.TrimSpace(pr.Base.Ref) == "" || !headSHAPattern.MatchString(pr.Base.SHA) {
		return Context{}, errors.New("source run pull request provenance is incomplete")
	}
	number := pr.Number
	contextValue.PullRequest = &number
	contextValue.BaseRef = pr.Base.Ref
	contextValue.BaseSHA = pr.Base.SHA
	return contextValue, nil
}

type githubPullRequest struct {
	Number int `json:"number"`
	Base   struct {
		Ref  string        `json:"ref"`
		SHA  string        `json:"sha"`
		Repo RepositoryRef `json:"repo"`
	} `json:"base"`
	Head struct {
		Ref  string        `json:"ref"`
		SHA  string        `json:"sha"`
		Repo RepositoryRef `json:"repo"`
	} `json:"head"`
}

func discoverPullRequest(ctx context.Context, opts CollectOptions, contextValue *Context, run Run) error {
	if !isPullRequestEvent(contextValue.Event) || pullRequestProvenanceComplete(*contextValue) {
		return nil
	}
	candidates, commitErr := pullRequestsForCommit(ctx, opts, run.HeadSHA)
	if len(candidates) == 0 {
		headCandidates, headErr := pullRequestsForHead(ctx, opts, run)
		if len(headCandidates) == 0 {
			return pullRequestDiscoveryError(commitErr, headErr)
		}
		candidates = headCandidates
	}
	matches := make([]githubPullRequest, 0, 1)
	for _, candidate := range candidates {
		if pullRequestMatches(candidate, opts, run) {
			matches = append(matches, candidate)
		}
	}
	if len(matches) == 0 {
		return errors.New("source run pull request association is missing; no matching pull request was found")
	}
	if len(matches) > 1 {
		return errors.New("source run pull request association is ambiguous; multiple pull requests match")
	}
	return applyDiscoveredPullRequest(contextValue, matches[0])
}

func isPullRequestEvent(event string) bool {
	return event == "pull_request" || event == "pull_request_target"
}

func pullRequestProvenanceComplete(contextValue Context) bool {
	return contextValue.PullRequest != nil && contextValue.BaseRef != "" && headSHAPattern.MatchString(contextValue.BaseSHA)
}

func pullRequestsForCommit(ctx context.Context, opts CollectOptions, headSHA string) ([]githubPullRequest, error) {
	raw, err := opts.Runner(ctx, "api", fmt.Sprintf("repos/%s/commits/%s/pulls?per_page=100", opts.Repository, headSHA))
	if err != nil {
		return nil, err
	}
	return decodePullRequests(raw)
}

func pullRequestsForHead(ctx context.Context, opts CollectOptions, run Run) ([]githubPullRequest, error) {
	owner, _, found := strings.Cut(run.HeadRepository.FullName, "/")
	if !found || owner == "" || strings.TrimSpace(run.HeadBranch) == "" {
		return nil, errors.New("source run metadata is missing head repository owner or branch for pull request discovery")
	}
	query := url.Values{
		"head":     {owner + ":" + run.HeadBranch},
		"state":    {"all"},
		"per_page": {"100"},
	}.Encode()
	raw, err := opts.Runner(ctx, "api", fmt.Sprintf("repos/%s/pulls?%s", opts.Repository, query))
	if err != nil {
		return nil, err
	}
	return decodePullRequests(raw)
}

func decodePullRequests(raw []byte) ([]githubPullRequest, error) {
	var pullRequests []githubPullRequest
	if err := json.Unmarshal(raw, &pullRequests); err != nil {
		return nil, err
	}
	return pullRequests, nil
}

func pullRequestMatches(pr githubPullRequest, opts CollectOptions, run Run) bool {
	if pr.Number <= 0 || pr.Base.Ref == "" || !headSHAPattern.MatchString(pr.Base.SHA) {
		return false
	}
	if pr.Head.Ref != "" && pr.Head.Ref != run.HeadBranch {
		return false
	}
	if pr.Head.SHA != "" && !strings.EqualFold(pr.Head.SHA, run.HeadSHA) {
		return false
	}
	if pr.Head.Repo.FullName != "" && !strings.EqualFold(pr.Head.Repo.FullName, run.HeadRepository.FullName) {
		return false
	}
	if pr.Base.Repo.FullName != "" && !strings.EqualFold(pr.Base.Repo.FullName, opts.Repository) {
		return false
	}
	return true
}

func pullRequestDiscoveryError(commitErr, headErr error) error {
	if commitErr != nil && headErr != nil {
		return fmt.Errorf("discover pull request association: commits lookup failed: %v; head lookup failed: %w", commitErr, headErr)
	}
	if commitErr != nil {
		return fmt.Errorf("discover pull request association: commits lookup failed: %w", commitErr)
	}
	if headErr != nil {
		return fmt.Errorf("discover pull request association: head lookup failed: %w", headErr)
	}
	return errors.New("source run pull request association is missing; no associated pull request was found")
}

func applyDiscoveredPullRequest(contextValue *Context, pr githubPullRequest) error {
	if contextValue.PullRequest != nil && *contextValue.PullRequest != pr.Number {
		return fmt.Errorf("discovered pull request %d conflicts with existing pull request %d", pr.Number, *contextValue.PullRequest)
	}
	if contextValue.BaseRef != "" && contextValue.BaseRef != pr.Base.Ref {
		return fmt.Errorf("discovered pull request base ref %q conflicts with %q", pr.Base.Ref, contextValue.BaseRef)
	}
	if contextValue.BaseSHA != "" && !strings.EqualFold(contextValue.BaseSHA, pr.Base.SHA) {
		return fmt.Errorf("discovered pull request base SHA conflicts with existing base SHA")
	}
	number := pr.Number
	contextValue.PullRequest = &number
	contextValue.BaseRef = pr.Base.Ref
	contextValue.BaseSHA = pr.Base.SHA
	return nil
}

func applyRunIdentityOverrides(contextValue *Context, override Context, run Run) error {
	checks := []struct {
		destination *string
		override    string
		actual      string
		name        string
		fold        bool
	}{
		{&contextValue.Event, override.Event, run.Event, "event", false},
		{&contextValue.Ref, override.Ref, run.HeadBranch, "ref", false},
		{&contextValue.HeadSHA, override.HeadSHA, run.HeadSHA, "head SHA", true},
		{&contextValue.RunURL, override.RunURL, run.URL, "run URL", false},
		{&contextValue.Conclusion, override.Conclusion, run.Conclusion, "conclusion", false},
	}
	for _, check := range checks {
		if err := applyStringOverride(check.destination, check.override, check.actual, check.name, check.fold); err != nil {
			return err
		}
	}
	return nil
}

func applyStringOverride(destination *string, override, actual, name string, fold bool) error {
	if override == "" {
		return nil
	}
	if actual != "" {
		matches := override == actual
		if fold {
			matches = strings.EqualFold(override, actual)
		}
		if !matches {
			return fmt.Errorf("%s override %q does not match source run %s %q", name, override, name, actual)
		}
	}
	*destination = override
	return nil
}

func applyPRContextOverrides(contextValue *Context, override Context) error {
	if err := applyPullRequestOverride(&contextValue.PullRequest, override.PullRequest); err != nil {
		return err
	}
	if err := applyStringOverride(&contextValue.BaseRef, override.BaseRef, contextValue.BaseRef, "base ref", false); err != nil {
		return err
	}
	return applyStringOverride(&contextValue.BaseSHA, override.BaseSHA, contextValue.BaseSHA, "base SHA", true)
}

func applyPullRequestOverride(destination **int, override *int) error {
	if override == nil {
		return nil
	}
	if *override <= 0 {
		return errors.New("pull request override must be a positive integer")
	}
	if *destination != nil && **destination != *override {
		return fmt.Errorf("pull request override %d does not match source run pull request %d", *override, **destination)
	}
	number := *override
	*destination = &number
	return nil
}

func applyMetadataOverrides(contextValue *Context, override Context) {
	if override.Workflow != "" {
		contextValue.Workflow = override.Workflow
	}
	if override.Lane != "" {
		contextValue.Lane = override.Lane
	}
	if override.ReleaseTag != "" {
		contextValue.ReleaseTag = override.ReleaseTag
	}
}

func validateContextProvenance(contextValue Context) error {
	if contextValue.Event != "pull_request" && contextValue.Event != "pull_request_target" {
		return nil
	}
	if contextValue.PullRequest == nil || contextValue.BaseRef == "" || !headSHAPattern.MatchString(contextValue.BaseSHA) {
		return errors.New("pull request provenance is missing pull request number, base ref or base commit")
	}
	return nil
}

func collectArtifacts(ctx context.Context, opts CollectOptions, outputDir string, artifacts []Artifact) ([]ArtifactStatus, error) {
	mappings := opts.Config.Artifacts
	if len(mappings) == 0 {
		return nil, nil
	}
	statuses := make([]ArtifactStatus, 0, len(mappings))
	for _, mapping := range mappings {
		status, err := collectArtifact(ctx, opts, outputDir, artifacts, mapping)
		if err != nil {
			return nil, err
		}
		statuses = append(statuses, status)
	}
	return statuses, nil
}

func selectArtifact(artifacts []Artifact, name string) (Artifact, string, error) {
	matches := make([]Artifact, 0, 1)
	sawExpired := false
	for _, artifact := range artifacts {
		if artifact.Name != name {
			continue
		}
		if artifact.Expired {
			sawExpired = true
			continue
		}
		matches = append(matches, artifact)
	}
	switch len(matches) {
	case 0:
		if sawExpired {
			return Artifact{}, artifactStatusExpired, nil
		}
		return Artifact{}, artifactStatusMissing, nil
	case 1:
		return matches[0], "found", nil
	default:
		return Artifact{}, "", fmt.Errorf("multiple non-expired artifacts named %q found in one run attempt", name)
	}
}

func collectArtifact(ctx context.Context, opts CollectOptions, outputDir string, artifacts []Artifact, mapping ArtifactMapping) (ArtifactStatus, error) {
	selected, state, err := selectArtifact(artifacts, mapping.Name)
	if err != nil {
		return ArtifactStatus{}, err
	}
	if state != "found" {
		return ArtifactStatus{Name: mapping.Name, Status: state}, nil
	}
	if selected.SizeInBytes > opts.Config.MaxArtifactBytes {
		return ArtifactStatus{}, fmt.Errorf("artifact %s size %d exceeds configured limit %d", mapping.Name, selected.SizeInBytes, opts.Config.MaxArtifactBytes)
	}
	tempDir, err := os.MkdirTemp("", "ci-report-artifact-*")
	if err != nil {
		return ArtifactStatus{}, err
	}
	defer os.RemoveAll(tempDir)
	if err := downloadArtifactZip(ctx, opts, selected.ID, tempDir); err != nil {
		return ArtifactStatus{}, fmt.Errorf("download artifact %s: %w", mapping.Name, err)
	}
	if mapping.File != "" {
		source, err := findArtifactFile(tempDir, mapping.File)
		if err != nil {
			return ArtifactStatus{}, fmt.Errorf("artifact %s: %w", mapping.Name, err)
		}
		if source == "" {
			return ArtifactStatus{Name: mapping.Name, Status: artifactStatusMissingFile, Reason: mapping.File + " not found in artifact"}, nil
		}
		target := filepath.Join(outputDir, filepath.FromSlash(mapping.Target))
		if err := copyRegularFile(source, target); err != nil {
			return ArtifactStatus{}, err
		}
		return ArtifactStatus{Name: mapping.Name, Status: artifactStatusDownloaded, Path: mapping.Target}, nil
	}
	target := filepath.Join(outputDir, filepath.FromSlash(mapping.Path))
	if err := copyArtifactTree(tempDir, target); err != nil {
		return ArtifactStatus{}, err
	}
	return ArtifactStatus{Name: mapping.Name, Status: artifactStatusDownloaded, Path: mapping.Path}, nil
}

func downloadArtifactZip(ctx context.Context, opts CollectOptions, artifactID int64, destination string) error {
	raw, err := opts.Runner(ctx, "api", fmt.Sprintf("repos/%s/actions/artifacts/%d/zip", opts.Repository, artifactID))
	if err != nil {
		return err
	}
	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return fmt.Errorf("open artifact archive: %w", err)
	}
	var total int64
	entries := 0
	for _, file := range reader.File {
		entries++
		if entries > maxArtifactEntries {
			return fmt.Errorf("artifact exceeds %d entries", maxArtifactEntries)
		}
		if err := extractZipEntry(file, destination, &total, opts.Config.MaxArtifactBytes); err != nil {
			return err
		}
	}
	return validateExtractedArtifact(destination, opts.Config.MaxArtifactBytes)
}

func extractZipEntry(file *zip.File, destination string, total *int64, maxBytes int64) error {
	cleanName, err := safeZipEntryName(file.Name)
	if err != nil {
		return err
	}
	if file.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("artifact contains symbolic link %q", file.Name)
	}
	target := filepath.Join(destination, filepath.FromSlash(cleanName))
	if file.FileInfo().IsDir() || strings.HasSuffix(file.Name, "/") {
		return os.MkdirAll(target, 0o755)
	}
	if !file.Mode().IsRegular() {
		return fmt.Errorf("artifact contains non-regular file %q", file.Name)
	}
	if file.UncompressedSize64 > uint64(maxBytes) || *total+int64(file.UncompressedSize64) > maxBytes {
		return fmt.Errorf("artifact exceeds %d bytes", maxBytes)
	}
	reader, err := file.Open()
	if err != nil {
		return err
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, maxBytes-*total+1))
	if err != nil {
		return err
	}
	if *total+int64(len(data)) > maxBytes {
		return fmt.Errorf("artifact exceeds %d bytes", maxBytes)
	}
	*total += int64(len(data))
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.WriteFile(target, data, 0o644)
}

func safeZipEntryName(name string) (string, error) {
	if name == "" || strings.Contains(name, "\\") || strings.ContainsRune(name, '\x00') || strings.HasPrefix(name, "/") {
		return "", fmt.Errorf("artifact contains unsafe path %q", name)
	}
	trimmed := strings.TrimSuffix(name, "/")
	cleaned := path.Clean(trimmed)
	if cleaned == "." || cleaned == ".." || path.IsAbs(cleaned) || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("artifact contains unsafe path %q", name)
	}
	for _, segment := range strings.Split(cleaned, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return "", fmt.Errorf("artifact contains unsafe path %q", name)
		}
	}
	return cleaned, nil
}

func validateExtractedArtifact(root string, maxBytes int64) error {
	entries := 0
	var total int64
	err := filepath.WalkDir(root, func(fullPath string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if fullPath == root {
			return nil
		}
		entries++
		if entries > maxArtifactEntries {
			return fmt.Errorf("artifact exceeds %d entries", maxArtifactEntries)
		}
		info, err := os.Lstat(fullPath)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("artifact contains symbolic link %s", filepath.Base(fullPath))
		}
		if info.IsDir() {
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("artifact contains non-regular file %s", filepath.Base(fullPath))
		}
		total += info.Size()
		if total > maxBytes {
			return fmt.Errorf("artifact exceeds %d bytes", maxBytes)
		}
		return nil
	})
	return err
}

func findArtifactFile(root, name string) (string, error) {
	var matches []string
	err := filepath.WalkDir(root, func(fullPath string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || entry.Name() != name {
			return nil
		}
		matches = append(matches, fullPath)
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(matches) > 1 {
		return "", fmt.Errorf("expected at most one %s file, found %d", name, len(matches))
	}
	if len(matches) == 0 {
		return "", nil
	}
	return matches[0], nil
}

func copyRegularFile(source, target string) error {
	data, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.WriteFile(target, data, 0o644)
}

func copyArtifactTree(source, target string) error {
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	return filepath.WalkDir(source, func(fullPath string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if fullPath == source {
			return nil
		}
		relative, err := filepath.Rel(source, fullPath)
		if err != nil {
			return err
		}
		destination := filepath.Join(target, relative)
		if entry.IsDir() {
			return os.MkdirAll(destination, 0o755)
		}
		return copyRegularFile(fullPath, destination)
	})
}

func fetchSonarEvidence(ctx context.Context, opts CollectOptions, outputDir string, runContext Context) error {
	base := strings.TrimRight(strings.TrimSpace(opts.SonarBaseURL), "/")
	if base == "" {
		base = "https://sonarcloud.io"
	}
	sonar := opts.Config.Sonar
	gateURL := base + "/api/qualitygates/project_status?" + sonarQuery(url.Values{
		"projectKey": {sonar.ProjectKey},
	}, runContext).Encode()
	analysesQuery := url.Values{"project": {sonar.ProjectKey}, "ps": {"1"}}
	if runContext.PullRequest != nil {
		analysesQuery.Set("pullRequest", strconv.Itoa(*runContext.PullRequest))
	} else if runContext.Ref != "" {
		analysesQuery.Set("branch", runContext.Ref)
	}
	analysesURL := base + "/api/project_analyses/search?" + analysesQuery.Encode()
	targets := []struct {
		file string
		url  string
	}{
		{"sonar-gate.json", gateURL},
		{"sonar-analyses.json", analysesURL},
	}
	if runContext.PullRequest != nil {
		targets = append(targets, struct{ file, url string }{
			"sonar-pull-requests.json",
			base + "/api/project_pull_requests/list?" + url.Values{"project": {sonar.ProjectKey}}.Encode(),
		})
	}
	for _, target := range targets {
		body, ok := fetchSonarDocument(ctx, opts, target.url)
		if !ok {
			continue
		}
		if err := os.WriteFile(filepath.Join(outputDir, target.file), body, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func sonarQuery(values url.Values, runContext Context) url.Values {
	if runContext.PullRequest != nil {
		values.Set("pullRequest", strconv.Itoa(*runContext.PullRequest))
	} else if runContext.Ref != "" {
		values.Set("branch", runContext.Ref)
	}
	return values
}

func fetchSonarDocument(ctx context.Context, opts CollectOptions, documentURL string) ([]byte, bool) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, documentURL, nil)
	if err != nil {
		return nil, false
	}
	response, err := opts.HTTPClient.Do(request)
	if err != nil {
		warnCollect(opts.Out, "SonarCloud evidence unavailable: "+redactSecrets(err.Error()))
		return nil, false
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		warnCollect(opts.Out, fmt.Sprintf("SonarCloud evidence unavailable for %s (HTTP %d)", request.URL.Path, response.StatusCode))
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 2*1024*1024))
	if err != nil || !json.Valid(body) {
		warnCollect(opts.Out, "SonarCloud evidence response was not valid JSON")
		return nil, false
	}
	body = bytes.TrimSpace(body)
	return append(body, '\n'), true
}

func warnCollect(out io.Writer, message string) {
	if out != nil {
		fmt.Fprintln(out, "warning: "+message)
	}
}
