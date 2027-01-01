package citest

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/peterjokumsen/ci-reporting/internal/ghapi"
)

const (
	selectionSchemaVersion = 1
	selectModeShards       = "shards"
	selectModePackaging    = "packaging"
	maxWorkflowAttempts    = 50
	artifactDigestPrefix   = "sha256:"
)

// SelectionArtifact records the immutable GitHub artifact chosen for a
// producer job execution.
type SelectionArtifact struct {
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	Digest          string `json:"digest"`
	ProducerJob     string `json:"producerJob"`
	ProducerAttempt int    `json:"producerAttempt"`
	Lane            string `json:"lane,omitempty"`
	Shard           string `json:"shard,omitempty"`
	Platform        string `json:"platform,omitempty"`
	JobStartedAt    string `json:"jobStartedAt"`
	JobCompletedAt  string `json:"jobCompletedAt"`
}

// Selection is the authoritative artifact selection for one consumer job.
type Selection struct {
	SchemaVersion int                 `json:"schemaVersion"`
	Mode          string              `json:"mode"`
	RunID         string              `json:"runId"`
	RunAttempt    int                 `json:"runAttempt"`
	HeadSHA       string              `json:"headSha"`
	RunHeadSHA    string              `json:"runHeadSha"`
	Artifacts     []SelectionArtifact `json:"artifacts"`
}

// SelectOptions configures authoritative artifact selection.
type SelectOptions struct {
	Mode       string
	Repo       string
	RepoRoot   string
	RunID      string
	RunAttempt string
	HeadSHA    string
	OutputPath string
}

type githubRun struct {
	ID         int64  `json:"id"`
	RunAttempt int    `json:"run_attempt"`
	HeadSHA    string `json:"head_sha"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
}

type githubAttempt struct {
	ID           int64  `json:"id"`
	RunAttempt   int    `json:"run_attempt"`
	RunStartedAt string `json:"run_started_at"`
}

type githubJob struct {
	ID          int64  `json:"id"`
	RunID       int64  `json:"run_id"`
	RunAttempt  int    `json:"run_attempt"`
	Name        string `json:"name"`
	Status      string `json:"status"`
	Conclusion  string `json:"conclusion"`
	HeadSHA     string `json:"head_sha"`
	StartedAt   string `json:"started_at"`
	CompletedAt string `json:"completed_at"`
}

type githubArtifact struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	SizeInBytes int64  `json:"size_in_bytes"`
	Expired     bool   `json:"expired"`
	CreatedAt   string `json:"created_at"`
	Digest      string `json:"digest"`
	WorkflowRun struct {
		ID      int64  `json:"id"`
		HeadSHA string `json:"head_sha"`
	} `json:"workflow_run"`
}

type artifactSpec struct {
	ProducerJob string
	Lane        string
	Shard       string
	Platform    string
	Name        func(attempt int) string
}

// DefaultGHAPIRunner executes the repository's standard read-only GitHub CLI.
func DefaultGHAPIRunner(ctx context.Context) ghapi.Runner {
	return func(ctx context.Context, args ...string) ([]byte, error) {
		executable, err := exec.LookPath("gh")
		if err != nil {
			return nil, err
		}
		command := exec.CommandContext(ctx, executable, args...)
		var stderr bytes.Buffer
		command.Stderr = &stderr
		output, err := command.Output()
		if err == nil {
			return output, nil
		}
		message := strings.TrimSpace(ghapi.Redact(stderr.String()))
		if message == "" {
			message = err.Error()
		}
		return nil, errors.New(message)
	}
}

// SelectArtifacts resolves authoritative producer executions and immutable
// artifact IDs for one consumer job. It returns comma-separated artifact IDs.
func SelectArtifacts(ctx context.Context, options SelectOptions, runner ghapi.Runner) (string, error) {
	if err := validateSelectOptions(options); err != nil {
		return "", err
	}
	plan, err := LoadPlan(options.RepoRoot)
	if err != nil {
		return "", err
	}
	specs, err := expectedSpecs(options.Mode, plan)
	if err != nil {
		return "", err
	}
	attempt, err := parseWorkflowAttempt(options.RunAttempt)
	if err != nil {
		return "", err
	}
	run, err := fetchRun(ctx, runner, options.Repo, options.RunID)
	if err != nil {
		return "", err
	}
	if run.RunAttempt != attempt {
		return "", fmt.Errorf("workflow run attempt %d does not match current attempt %d", run.RunAttempt, attempt)
	}
	attemptStarts, err := fetchAttemptStarts(ctx, runner, options.Repo, options.RunID, attempt)
	if err != nil {
		return "", err
	}
	jobs, err := fetchProducerJobs(ctx, runner, options.Repo, options.RunID, attempt, attemptStarts, run.HeadSHA)
	if err != nil {
		return "", err
	}
	artifacts, err := fetchRunArtifacts(ctx, runner, options.Repo, options.RunID)
	if err != nil {
		return "", err
	}
	selected, ids, err := resolveSelection(options, run.HeadSHA, specs, jobs, artifacts)
	if err != nil {
		return "", err
	}
	selection := Selection{
		SchemaVersion: selectionSchemaVersion,
		Mode:          options.Mode,
		RunID:         options.RunID,
		RunAttempt:    attempt,
		HeadSHA:       options.HeadSHA,
		RunHeadSHA:    run.HeadSHA,
		Artifacts:     selected,
	}
	if err := writeSelection(options.OutputPath, selection); err != nil {
		return "", err
	}
	return strings.Join(ids, ","), nil
}

func validateSelectOptions(options SelectOptions) error {
	if options.Mode != selectModeShards && options.Mode != selectModePackaging {
		return fmt.Errorf("unsupported selection mode %q", options.Mode)
	}
	if !validRepo(options.Repo) {
		return fmt.Errorf("invalid repository %q", options.Repo)
	}
	if _, err := parsePositive(options.RunID); err != nil {
		return fmt.Errorf("invalid run id %q", options.RunID)
	}
	if _, err := parsePositive(options.RunAttempt); err != nil {
		return fmt.Errorf("invalid run attempt %q", options.RunAttempt)
	}
	if !validSHA(options.HeadSHA) {
		return fmt.Errorf("invalid head SHA %q", options.HeadSHA)
	}
	if options.OutputPath == "" {
		return errors.New("selection output path is required")
	}
	return nil
}

func validRepo(repo string) bool {
	parts := strings.Split(repo, "/")
	return len(parts) == 2 && parts[0] != "" && parts[1] != ""
}

func validSHA(sha string) bool {
	if len(sha) != 40 {
		return false
	}
	for _, char := range sha {
		if !strings.ContainsRune("0123456789abcdef", char) {
			return false
		}
	}
	return true
}

func parseWorkflowAttempt(value string) (int, error) {
	attempt, err := strconv.Atoi(value)
	if err != nil || attempt < 1 || attempt > maxWorkflowAttempts {
		return 0, fmt.Errorf("invalid workflow run attempt %q", value)
	}
	return attempt, nil
}

func parsePositive(value string) (int, error) {
	number, err := strconv.Atoi(value)
	if err != nil || number < 1 {
		return 0, errors.New("not a positive integer")
	}
	return number, nil
}

func parseTimestamp(value string) (time.Time, error) {
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid timestamp %q", value)
	}
	return parsed, nil
}

func expectedSpecs(mode string, plan *Plan) ([]artifactSpec, error) {
	switch mode {
	case selectModeShards:
		var specs []artifactSpec
		for _, key := range plan.ShardKeys() {
			lane, shard := key.Lane, key.Shard
			specs = append(specs, artifactSpec{
				ProducerJob: ShardProducerJob(lane, shard),
				Lane:        lane,
				Shard:       shard,
				Name:        func(attempt int) string { return ShardArtifactName(lane, shard, attempt) },
			})
		}
		return specs, nil
	case selectModePackaging:
		var specs []artifactSpec
		for _, platform := range SonarLocalPlatforms {
			value := platform
			specs = append(specs, artifactSpec{
				ProducerJob: PackagingProducerJob(value),
				Platform:    value,
				Name:        func(attempt int) string { return PackagingArtifactName(value, attempt) },
			})
		}
		return specs, nil
	default:
		return nil, fmt.Errorf("unsupported selection mode %q", mode)
	}
}

func fetchRun(ctx context.Context, runner ghapi.Runner, repo, runID string) (githubRun, error) {
	endpoint := fmt.Sprintf("repos/%s/actions/runs/%s", repo, runID)
	data, err := runner(ctx, "api", endpoint)
	if err != nil {
		return githubRun{}, fmt.Errorf("read workflow run: %w", err)
	}
	var run githubRun
	if err := json.Unmarshal(data, &run); err != nil {
		return githubRun{}, fmt.Errorf("parse workflow run: %w", err)
	}
	if strconv.FormatInt(run.ID, 10) != runID || !validSHA(run.HeadSHA) || run.RunAttempt < 1 {
		return githubRun{}, errors.New("workflow run metadata is invalid")
	}
	return run, nil
}

func fetchAttemptStarts(ctx context.Context, runner ghapi.Runner, repo, runID string, current int) (map[int]time.Time, error) {
	starts := map[int]time.Time{}
	for attempt := 1; attempt <= current; attempt++ {
		endpoint := fmt.Sprintf("repos/%s/actions/runs/%s/attempts/%d", repo, runID, attempt)
		data, err := runner(ctx, "api", endpoint)
		if err != nil {
			return nil, fmt.Errorf("read workflow attempt %d: %w", attempt, err)
		}
		started, err := decodeAttemptStart(data, runID, attempt)
		if err != nil {
			return nil, fmt.Errorf("workflow attempt %d: %w", attempt, err)
		}
		starts[attempt] = started
	}
	return starts, nil
}

func decodeAttemptStart(data []byte, runID string, attempt int) (time.Time, error) {
	var metadata githubAttempt
	if err := json.Unmarshal(data, &metadata); err != nil {
		return time.Time{}, fmt.Errorf("parse metadata: %w", err)
	}
	if strconv.FormatInt(metadata.ID, 10) != runID || metadata.RunAttempt != attempt {
		return time.Time{}, fmt.Errorf("metadata does not match run %s attempt %d", runID, attempt)
	}
	started, err := parseTimestamp(metadata.RunStartedAt)
	if err != nil {
		return time.Time{}, fmt.Errorf("start: %w", err)
	}
	return started, nil
}

func fetchProducerJobs(ctx context.Context, runner ghapi.Runner, repo, runID string, current int, attemptStarts map[int]time.Time, runHeadSHA string) (map[string]githubJob, error) {
	latest := map[string]githubJob{}
	for attempt := 1; attempt <= current; attempt++ {
		jobs, err := fetchAttemptJobs(ctx, runner, repo, runID, attempt)
		if err != nil {
			return nil, err
		}
		if err := mergeAttemptJobs(latest, jobs, attempt, attemptStarts); err != nil {
			return nil, err
		}
	}
	return latest, nil
}

func mergeAttemptJobs(latest map[string]githubJob, jobs []githubJob, attempt int, attemptStarts map[int]time.Time) error {
	for _, job := range jobs {
		actualAttempt, ok := actualJobAttempt(job, attempt, attemptStarts)
		if !ok || actualAttempt != attempt || job.RunAttempt != attempt {
			continue
		}
		existing, found := latest[job.Name]
		if found && existing.RunAttempt == actualAttempt {
			return fmt.Errorf("duplicate producer job %q at attempt %d", job.Name, actualAttempt)
		}
		if found && existing.RunAttempt > actualAttempt {
			continue
		}
		job.RunAttempt = actualAttempt
		latest[job.Name] = job
	}
	return nil
}

func actualJobAttempt(job githubJob, endpointAttempt int, attemptStarts map[int]time.Time) (int, bool) {
	started, err := parseTimestamp(job.StartedAt)
	if err != nil || job.RunAttempt != endpointAttempt {
		return 0, false
	}
	best := 0
	for attempt, attemptStart := range attemptStarts {
		if !attemptStart.After(started) && attempt > best {
			best = attempt
		}
	}
	return best, best > 0
}

func fetchAttemptJobs(ctx context.Context, runner ghapi.Runner, repo, runID string, attempt int) ([]githubJob, error) {
	endpoint := fmt.Sprintf("repos/%s/actions/runs/%s/attempts/%d/jobs", repo, runID, attempt)
	return ghapi.Paginate(ctx, runner, fmt.Sprintf("jobs for run %s attempt %d", runID, attempt), endpoint, nil, 10, decodeJobsPage)
}

func decodeJobsPage(raw []byte) ([]githubJob, int, error) {
	var page struct {
		TotalCount int         `json:"total_count"`
		Jobs       []githubJob `json:"jobs"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		return nil, 0, err
	}
	if page.TotalCount < 0 {
		return nil, 0, errors.New("negative job total_count")
	}
	return page.Jobs, page.TotalCount, nil
}

func fetchRunArtifacts(ctx context.Context, runner ghapi.Runner, repo, runID string) ([]githubArtifact, error) {
	endpoint := fmt.Sprintf("repos/%s/actions/runs/%s/artifacts", repo, runID)
	return ghapi.Paginate(ctx, runner, fmt.Sprintf("artifacts for run %s", runID), endpoint, nil, 10, decodeArtifactsPage)
}

func decodeArtifactsPage(raw []byte) ([]githubArtifact, int, error) {
	var page struct {
		TotalCount int              `json:"total_count"`
		Artifacts  []githubArtifact `json:"artifacts"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		return nil, 0, err
	}
	if page.TotalCount < 0 {
		return nil, 0, errors.New("negative artifact total_count")
	}
	return page.Artifacts, page.TotalCount, nil
}

func resolveSelection(options SelectOptions, runHeadSHA string, specs []artifactSpec, jobs map[string]githubJob, artifacts []githubArtifact) ([]SelectionArtifact, []string, error) {
	selected := make([]SelectionArtifact, 0, len(specs))
	ids := make([]string, 0, len(specs))
	for _, spec := range specs {
		job, ok := jobs[spec.ProducerJob]
		if !ok {
			return nil, nil, fmt.Errorf("missing producer job %q", spec.ProducerJob)
		}
		if err := validateProducerJob(job, options, runHeadSHA, spec.ProducerJob); err != nil {
			return nil, nil, err
		}
		artifact, err := selectArtifact(artifacts, options, runHeadSHA, spec, job)
		if err != nil {
			return nil, nil, err
		}
		entry := SelectionArtifact{
			ID: artifact.ID, Name: artifact.Name, Digest: artifact.Digest,
			ProducerJob: spec.ProducerJob, ProducerAttempt: job.RunAttempt,
			Lane: spec.Lane, Shard: spec.Shard, Platform: spec.Platform,
			JobStartedAt: job.StartedAt, JobCompletedAt: job.CompletedAt,
		}
		selected = append(selected, entry)
		ids = append(ids, strconv.FormatInt(artifact.ID, 10))
	}
	return selected, ids, nil
}

func validateProducerJob(job githubJob, options SelectOptions, runHeadSHA, name string) error {
	if job.HeadSHA != runHeadSHA {
		return fmt.Errorf("producer job %q has head SHA %q, expected run head %q", name, job.HeadSHA, runHeadSHA)
	}
	if strconv.FormatInt(job.RunID, 10) != options.RunID {
		return fmt.Errorf("producer job %q has run id %d, expected %s", name, job.RunID, options.RunID)
	}
	if job.Status != "completed" || job.Conclusion != "success" {
		return fmt.Errorf("producer job %q attempt %d is not successful (status=%s conclusion=%s)", name, job.RunAttempt, job.Status, job.Conclusion)
	}
	started, err := parseTimestamp(job.StartedAt)
	if err != nil {
		return fmt.Errorf("producer job %q start: %w", name, err)
	}
	completed, err := parseTimestamp(job.CompletedAt)
	if err != nil {
		return fmt.Errorf("producer job %q completion: %w", name, err)
	}
	if completed.Before(started) {
		return fmt.Errorf("producer job %q has inconsistent timestamps", name)
	}
	return nil
}

func selectArtifact(artifacts []githubArtifact, options SelectOptions, runHeadSHA string, spec artifactSpec, job githubJob) (githubArtifact, error) {
	expectedName := spec.Name(job.RunAttempt)
	started, _ := parseTimestamp(job.StartedAt)
	completed, _ := parseTimestamp(job.CompletedAt)
	var matches []githubArtifact
	var invalid []string
	for _, artifact := range artifacts {
		if artifact.Name != expectedName {
			continue
		}
		if err := validateArtifact(artifact, options, runHeadSHA, started, completed); err != nil {
			invalid = append(invalid, fmt.Sprintf("artifact %d: %v", artifact.ID, err))
			continue
		}
		matches = append(matches, artifact)
	}
	if len(invalid) > 0 {
		return githubArtifact{}, fmt.Errorf("invalid artifact %q: %s", expectedName, strings.Join(invalid, "; "))
	}
	if len(matches) == 0 {
		return githubArtifact{}, fmt.Errorf("missing artifact %q for producer job %q attempt %d", expectedName, spec.ProducerJob, job.RunAttempt)
	}
	if len(matches) > 1 {
		return githubArtifact{}, fmt.Errorf("duplicate artifact %q for producer job %q attempt %d", expectedName, spec.ProducerJob, job.RunAttempt)
	}
	return matches[0], nil
}

func validateArtifact(artifact githubArtifact, options SelectOptions, runHeadSHA string, started, completed time.Time) error {
	if artifact.ID <= 0 {
		return errors.New("invalid id")
	}
	if artifact.Expired || artifact.SizeInBytes <= 0 {
		return errors.New("expired or empty")
	}
	if artifact.WorkflowRun.ID == 0 || strconv.FormatInt(artifact.WorkflowRun.ID, 10) != options.RunID {
		return errors.New("wrong run id")
	}
	if artifact.WorkflowRun.HeadSHA != runHeadSHA {
		return errors.New("wrong head SHA")
	}
	if !validArtifactDigest(artifact.Digest) {
		return errors.New("missing or invalid digest")
	}
	created, err := parseTimestamp(artifact.CreatedAt)
	if err != nil {
		return err
	}
	if created.Before(started) || created.After(completed) {
		return errors.New("creation timestamp outside producer job window")
	}
	return nil
}

func validArtifactDigest(digest string) bool {
	if !strings.HasPrefix(digest, artifactDigestPrefix) || len(digest) != len(artifactDigestPrefix)+64 {
		return false
	}
	_, err := hex.DecodeString(digest[len(artifactDigestPrefix):])
	return err == nil
}

func writeSelection(path string, selection Selection) error {
	data, err := json.MarshalIndent(selection, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(data, '\n'))
}

// LoadSelection parses a selection file strictly.
func LoadSelection(path string) (*Selection, error) {
	data, err := readRegularFile(path)
	if err != nil {
		return nil, err
	}
	var selection Selection
	if err := validateStrictJSON(data, &selection); err != nil {
		return nil, err
	}
	if selection.SchemaVersion != selectionSchemaVersion {
		return nil, fmt.Errorf("unsupported selection schemaVersion %d", selection.SchemaVersion)
	}
	if selection.Mode != selectModeShards && selection.Mode != selectModePackaging {
		return nil, fmt.Errorf("unsupported selection mode %q", selection.Mode)
	}
	if _, err := parsePositive(selection.RunID); err != nil || !validSHA(selection.HeadSHA) || !validSHA(selection.RunHeadSHA) || selection.RunAttempt < 1 {
		return nil, errors.New("selection has invalid run id, attempt or head SHA")
	}
	if len(selection.Artifacts) == 0 {
		return nil, errors.New("selection has no artifacts")
	}
	seenID := map[int64]bool{}
	seenName := map[string]bool{}
	for _, artifact := range selection.Artifacts {
		if artifact.ID <= 0 || seenID[artifact.ID] || artifact.Name == "" || seenName[artifact.Name] || artifact.ProducerJob == "" || artifact.ProducerAttempt <= 0 || !validArtifactDigest(artifact.Digest) {
			return nil, fmt.Errorf("invalid or duplicate selected artifact %q", artifact.Name)
		}
		seenID[artifact.ID] = true
		seenName[artifact.Name] = true
	}
	return &selection, nil
}

func validateShardSelection(selection *Selection, options MergeOptions, plan *Plan) (map[ShardKey]SelectionArtifact, error) {
	if selection.Mode != selectModeShards || selection.RunID != options.ExpectedRunID || selection.HeadSHA != options.ExpectedHeadSHA {
		return nil, errors.New("selection does not match expected shard provenance")
	}
	expected := map[ShardKey]bool{}
	for _, key := range plan.ShardKeys() {
		expected[key] = true
	}
	result := map[ShardKey]SelectionArtifact{}
	for _, artifact := range selection.Artifacts {
		key := ShardKey{Lane: artifact.Lane, Shard: artifact.Shard}
		if !expected[key] || result[key].ID != 0 {
			return nil, fmt.Errorf("unexpected or duplicate selected shard %s/%s", artifact.Lane, artifact.Shard)
		}
		if artifact.ProducerJob != ShardProducerJob(artifact.Lane, artifact.Shard) || artifact.Name != ShardArtifactName(artifact.Lane, artifact.Shard, artifact.ProducerAttempt) || artifact.Platform != "" {
			return nil, fmt.Errorf("selected shard %s/%s has inconsistent producer metadata", artifact.Lane, artifact.Shard)
		}
		result[key] = artifact
	}
	if len(result) != len(expected) {
		return nil, errors.New("selection is missing expected shard artifacts")
	}
	return result, nil
}

func validatePackagingSelection(selection *Selection, options PreparePackagingOptions) (map[string]SelectionArtifact, error) {
	if selection.Mode != selectModePackaging || selection.RunID != options.ExpectedRunID || selection.HeadSHA != options.ExpectedHeadSHA {
		return nil, errors.New("selection does not match expected packaging provenance")
	}
	expected := map[string]bool{}
	for _, platform := range SonarLocalPlatforms {
		expected[platform] = true
	}
	result := map[string]SelectionArtifact{}
	for _, artifact := range selection.Artifacts {
		if !expected[artifact.Platform] || result[artifact.Platform].ID != 0 {
			return nil, fmt.Errorf("unexpected or duplicate selected platform %q", artifact.Platform)
		}
		if artifact.ProducerJob != PackagingProducerJob(artifact.Platform) || artifact.Name != PackagingArtifactName(artifact.Platform, artifact.ProducerAttempt) || artifact.Lane != "" || artifact.Shard != "" {
			return nil, fmt.Errorf("selected platform %q has inconsistent producer metadata", artifact.Platform)
		}
		result[artifact.Platform] = artifact
	}
	if len(result) != len(expected) {
		return nil, errors.New("selection is missing expected packaging artifacts")
	}
	return result, nil
}
