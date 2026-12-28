package reporting

import (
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

var secretPattern = regexp.MustCompile(`(gh[pso]_[A-Za-z0-9_]{8,}|github_pat_[A-Za-z0-9_]{8,})`)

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
	run, runRaw, err := fetchRunAttempt(ctx, opts)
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
	jobs, err := fetchAttemptJobs(ctx, opts, run)
	if err != nil {
		return CollectResult{}, err
	}
	if err := writeJSON(filepath.Join(outputDir, "jobs.json"), jobs); err != nil {
		return CollectResult{}, err
	}
	artifacts, err := fetchAttemptArtifacts(ctx, opts, run)
	if err != nil {
		return CollectResult{}, err
	}
	if err := writeJSON(filepath.Join(outputDir, "artifacts.json"), map[string]any{"artifacts": artifacts}); err != nil {
		return CollectResult{}, err
	}
	checks, err := fetchCheckRuns(ctx, opts, run)
	if err != nil {
		return CollectResult{}, err
	}
	if err := writeJSON(filepath.Join(outputDir, "checks.json"), map[string]any{"check_runs": checks}); err != nil {
		return CollectResult{}, err
	}
	runContext, err := buildRunContext(opts, run)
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

type runAttemptDocument struct {
	ID           int64  `json:"id"`
	RunAttempt   int    `json:"run_attempt"`
	HeadSHA      string `json:"head_sha"`
	HeadBranch   string `json:"head_branch"`
	Event        string `json:"event"`
	Name         string `json:"name"`
	Status       string `json:"status"`
	Conclusion   string `json:"conclusion"`
	HTMLURL      string `json:"html_url"`
	RunStartedAt string `json:"run_started_at"`
}

func fetchRunAttempt(ctx context.Context, opts CollectOptions) (Run, []byte, error) {
	attempt := opts.RunAttempt
	if attempt == 0 {
		raw, err := opts.Runner(ctx, "api", fmt.Sprintf("repos/%s/actions/runs/%d", opts.Repository, opts.RunID))
		if err != nil {
			return Run{}, nil, fmt.Errorf("read source run %d: %w", opts.RunID, err)
		}
		var latest runAttemptDocument
		if err := json.Unmarshal(raw, &latest); err != nil {
			return Run{}, nil, fmt.Errorf("parse source run %d: %w", opts.RunID, err)
		}
		if latest.ID != opts.RunID || latest.RunAttempt < 1 {
			return Run{}, nil, fmt.Errorf("source run metadata does not match run id %d", opts.RunID)
		}
		attempt = latest.RunAttempt
	}
	raw, err := opts.Runner(ctx, "api", fmt.Sprintf("repos/%s/actions/runs/%d/attempts/%d", opts.Repository, opts.RunID, attempt))
	if err != nil {
		return Run{}, nil, fmt.Errorf("read source run %d attempt %d: %w", opts.RunID, attempt, err)
	}
	var run Run
	if err := json.Unmarshal(raw, &run); err != nil {
		return Run{}, nil, fmt.Errorf("parse source run %d attempt %d: %w", opts.RunID, attempt, err)
	}
	if run.ID != opts.RunID {
		return Run{}, nil, fmt.Errorf("source run metadata id %d does not match requested run %d", run.ID, opts.RunID)
	}
	if run.Attempt != attempt {
		return Run{}, nil, fmt.Errorf("source run metadata attempt %d does not match requested attempt %d", run.Attempt, attempt)
	}
	if run.HeadSHA == "" {
		return Run{}, nil, errors.New("source run metadata is missing head_sha")
	}
	normalized, err := json.MarshalIndent(run, "", "  ")
	if err != nil {
		return Run{}, nil, err
	}
	normalized = append(normalized, '\n')
	return run, normalized, nil
}

func fetchAttemptJobs(ctx context.Context, opts CollectOptions, run Run) (jobsDocument, error) {
	var all []Job
	for page := 1; page <= maxAPIPages; page++ {
		raw, err := opts.Runner(ctx, "api", fmt.Sprintf("repos/%s/actions/runs/%d/attempts/%d/jobs?per_page=100&page=%d", opts.Repository, opts.RunID, run.Attempt, page))
		if err != nil {
			return jobsDocument{}, fmt.Errorf("read jobs for run %d attempt %d: %w", opts.RunID, run.Attempt, err)
		}
		var pageDocument struct {
			TotalCount int   `json:"total_count"`
			Jobs       []Job `json:"jobs"`
		}
		if err := json.Unmarshal(raw, &pageDocument); err != nil {
			return jobsDocument{}, fmt.Errorf("parse jobs for run %d attempt %d: %w", opts.RunID, run.Attempt, err)
		}
		all = append(all, pageDocument.Jobs...)
		if len(pageDocument.Jobs) < 100 || (pageDocument.TotalCount > 0 && len(all) >= pageDocument.TotalCount) {
			break
		}
		if page == maxAPIPages {
			return jobsDocument{}, fmt.Errorf("jobs evidence for run %d exceeded %d pages", opts.RunID, maxAPIPages)
		}
	}
	if all == nil {
		all = []Job{}
	}
	return jobsDocument{Jobs: all}, nil
}

func fetchAttemptArtifacts(ctx context.Context, opts CollectOptions, run Run) ([]Artifact, error) {
	var all []Artifact
	for page := 1; page <= maxAPIPages; page++ {
		raw, err := opts.Runner(ctx, "api", fmt.Sprintf("repos/%s/actions/runs/%d/artifacts?per_page=100&page=%d", opts.Repository, opts.RunID, page))
		if err != nil {
			return nil, fmt.Errorf("read artifacts for run %d: %w", opts.RunID, err)
		}
		var pageDocument struct {
			TotalCount int        `json:"total_count"`
			Artifacts  []Artifact `json:"artifacts"`
		}
		if err := json.Unmarshal(raw, &pageDocument); err != nil {
			return nil, fmt.Errorf("parse artifacts for run %d: %w", opts.RunID, err)
		}
		all = append(all, pageDocument.Artifacts...)
		if len(pageDocument.Artifacts) < 100 || (pageDocument.TotalCount > 0 && len(all) >= pageDocument.TotalCount) {
			break
		}
		if page == maxAPIPages {
			return nil, fmt.Errorf("artifact metadata for run %d exceeded %d pages", opts.RunID, maxAPIPages)
		}
	}
	started, ok := parseTime(run.RunStartedAt)
	if run.Attempt > 1 && !ok {
		return nil, fmt.Errorf("run %d attempt %d is missing run_started_at; cannot scope artifacts to one attempt", opts.RunID, run.Attempt)
	}
	filtered := make([]Artifact, 0, len(all))
	for _, artifact := range all {
		if run.Attempt > 1 {
			created, createdOK := parseTime(artifact.CreatedAt)
			if !createdOK || created.Before(started) {
				continue
			}
		}
		filtered = append(filtered, artifact)
	}
	if filtered == nil {
		filtered = []Artifact{}
	}
	return filtered, nil
}

func fetchCheckRuns(ctx context.Context, opts CollectOptions, run Run) ([]CheckRun, error) {
	if !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(run.HeadSHA) {
		return nil, fmt.Errorf("source run head_sha is invalid: %q", run.HeadSHA)
	}
	var all []CheckRun
	for page := 1; page <= maxAPIPages; page++ {
		raw, err := opts.Runner(ctx, "api", fmt.Sprintf("repos/%s/commits/%s/check-runs?per_page=100&page=%d", opts.Repository, run.HeadSHA, page))
		if err != nil {
			return nil, fmt.Errorf("read check runs for commit %s: %w", run.HeadSHA, err)
		}
		var pageDocument struct {
			TotalCount int        `json:"total_count"`
			CheckRuns  []CheckRun `json:"check_runs"`
		}
		if err := json.Unmarshal(raw, &pageDocument); err != nil {
			return nil, fmt.Errorf("parse check runs for commit %s: %w", run.HeadSHA, err)
		}
		all = append(all, pageDocument.CheckRuns...)
		if len(pageDocument.CheckRuns) < 100 || (pageDocument.TotalCount > 0 && len(all) >= pageDocument.TotalCount) {
			break
		}
		if page == maxAPIPages {
			return nil, fmt.Errorf("check runs for commit %s exceeded %d pages", run.HeadSHA, maxAPIPages)
		}
	}
	if all == nil {
		all = []CheckRun{}
	}
	return all, nil
}

func buildRunContext(opts CollectOptions, run Run) (Context, error) {
	contextValue := Context{
		Repository: opts.Repository,
		Event:      run.Event,
		Ref:        run.HeadBranch,
		HeadSHA:    run.HeadSHA,
		Workflow:   run.Name,
		RunID:      run.ID,
		Attempt:    run.Attempt,
		RunURL:     run.URL,
		Conclusion: run.Conclusion,
		Lane:       "source",
	}
	if run.Event == "push" {
		contextValue.BaseRef = run.HeadBranch
		contextValue.BaseSHA = run.HeadSHA
	}
	if len(run.PullRequests) > 0 {
		pr := run.PullRequests[0]
		if pr.Number > 0 {
			number := pr.Number
			contextValue.PullRequest = &number
		}
		contextValue.BaseRef = pr.Base.Ref
		contextValue.BaseSHA = pr.Base.SHA
	}
	override := opts.Context
	if override.Event != "" && override.Event != run.Event {
		return Context{}, fmt.Errorf("event override %q does not match source run event %q", override.Event, run.Event)
	}
	if override.Ref != "" && override.Ref != run.HeadBranch {
		return Context{}, fmt.Errorf("ref override %q does not match source run branch %q", override.Ref, run.HeadBranch)
	}
	if override.HeadSHA != "" && !strings.EqualFold(override.HeadSHA, run.HeadSHA) {
		return Context{}, fmt.Errorf("head SHA override %q does not match source run head_sha %q", override.HeadSHA, run.HeadSHA)
	}
	if override.RunURL != "" && run.URL != "" && override.RunURL != run.URL {
		return Context{}, fmt.Errorf("run URL override %q does not match source run url %q", override.RunURL, run.URL)
	}
	if override.Conclusion != "" && run.Conclusion != "" && override.Conclusion != run.Conclusion {
		return Context{}, fmt.Errorf("conclusion override %q does not match source run conclusion %q", override.Conclusion, run.Conclusion)
	}
	if override.PullRequest != nil {
		if *override.PullRequest <= 0 {
			return Context{}, errors.New("pull request override must be a positive integer")
		}
		if contextValue.PullRequest != nil && *contextValue.PullRequest != *override.PullRequest {
			return Context{}, fmt.Errorf("pull request override %d does not match source run pull request %d", *override.PullRequest, *contextValue.PullRequest)
		}
		number := *override.PullRequest
		contextValue.PullRequest = &number
	}
	if override.BaseRef != "" {
		if contextValue.BaseRef != "" && contextValue.BaseRef != override.BaseRef {
			return Context{}, fmt.Errorf("base ref override %q does not match source run base ref %q", override.BaseRef, contextValue.BaseRef)
		}
		contextValue.BaseRef = override.BaseRef
	}
	if override.BaseSHA != "" {
		if contextValue.BaseSHA != "" && !strings.EqualFold(contextValue.BaseSHA, override.BaseSHA) {
			return Context{}, fmt.Errorf("base SHA override %q does not match source run base sha %q", override.BaseSHA, contextValue.BaseSHA)
		}
		contextValue.BaseSHA = override.BaseSHA
	}
	if override.Workflow != "" {
		contextValue.Workflow = override.Workflow
	}
	if override.RunURL != "" {
		contextValue.RunURL = override.RunURL
	}
	if override.Lane != "" {
		contextValue.Lane = override.Lane
	}
	if override.ReleaseTag != "" {
		contextValue.ReleaseTag = override.ReleaseTag
	}
	if contextValue.BaseRef == "" && contextValue.Event == "push" {
		contextValue.BaseRef = contextValue.Ref
		contextValue.BaseSHA = contextValue.HeadSHA
	}
	return contextValue, nil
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

func selectArtifact(artifacts []Artifact, name string) (Artifact, string) {
	var chosen *Artifact
	sawExpired := false
	for index := range artifacts {
		artifact := &artifacts[index]
		if artifact.Name != name {
			continue
		}
		if artifact.Expired {
			sawExpired = true
			continue
		}
		if chosen == nil {
			chosen = artifact
			continue
		}
		left, leftOK := parseTime(artifact.CreatedAt)
		right, rightOK := parseTime(chosen.CreatedAt)
		if leftOK && (!rightOK || left.After(right)) {
			chosen = artifact
		}
	}
	if chosen != nil {
		return *chosen, "found"
	}
	if sawExpired {
		return Artifact{}, artifactStatusExpired
	}
	return Artifact{}, artifactStatusMissing
}

func collectArtifact(ctx context.Context, opts CollectOptions, outputDir string, artifacts []Artifact, mapping ArtifactMapping) (ArtifactStatus, error) {
	selected, state := selectArtifact(artifacts, mapping.Name)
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
	if _, err := opts.Runner(ctx, "run", "download", strconv.FormatInt(opts.RunID, 10), "--repo", opts.Repository, "--name", mapping.Name, "--dir", tempDir); err != nil {
		return ArtifactStatus{}, fmt.Errorf("download artifact %s: %w", mapping.Name, err)
	}
	if err := validateExtractedArtifact(tempDir, opts.Config.MaxArtifactBytes); err != nil {
		return ArtifactStatus{}, fmt.Errorf("validate artifact %s: %w", mapping.Name, err)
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
