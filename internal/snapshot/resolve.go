// Package snapshot discovers and verifies trusted successful workflow snapshot
// artifacts using bounded, attempt- and job-aware GitHub API queries.
package snapshot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/peterjokumsen/ci-reporting/internal/ghapi"
)

const (
	StatusFound = "found"
	StatusNone  = "none"

	ReasonFound            = "trusted-snapshot-found"
	ReasonNoSnapshot       = "no-snapshot"
	ReasonExpired          = "expired-snapshot"
	DefaultPublicationJob  = "report"
	DefaultMaxLookback     = 5
	DefaultPageSize        = 50
	DefaultMaxArtifactPage = 10
	DefaultMaxJobPage      = 10
)

var (
	// ErrProvenanceChanged identifies snapshot provenance that changed or no
	// longer matches a previously verified selection.
	ErrProvenanceChanged = errors.New("trusted snapshot provenance changed")

	repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	artifactPattern   = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	workflowPattern   = regexp.MustCompile(`^\.github/workflows/[A-Za-z0-9._-]+\.ya?ml$`)
	branchPattern     = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
	headSHAPattern    = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)
	jobPattern        = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
)

// Runner executes gh with the provided arguments and returns stdout.
type Runner func(ctx context.Context, args ...string) ([]byte, error)

// Options configures trusted snapshot discovery or explicit run resolution.
type Options struct {
	Repository     string
	CurrentRunID   int64
	RunID          int64
	ArtifactName   string
	WorkflowPath   string
	Branch         string
	PublicationJob string
	MaxPages       int
	Runner         Runner
}

// Selection describes a discovered snapshot artifact and its exact verified
// run, attempt, commit, artifact and publication-job provenance.
type Selection struct {
	Status                 string `json:"status"`
	Reason                 string `json:"reason"`
	RunID                  int64  `json:"runId,omitempty"`
	Attempt                int    `json:"attempt,omitempty"`
	HeadSHA                string `json:"headSha,omitempty"`
	ArtifactID             int64  `json:"artifactId,omitempty"`
	ArtifactName           string `json:"artifactName,omitempty"`
	CreatedAt              string `json:"createdAt,omitempty"`
	WorkflowPath           string `json:"workflowPath,omitempty"`
	Branch                 string `json:"branch,omitempty"`
	PublicationJob         string `json:"publicationJob,omitempty"`
	PublicationJobID       int64  `json:"publicationJobId,omitempty"`
	PublicationStartedAt   string `json:"publicationStartedAt,omitempty"`
	PublicationCompletedAt string `json:"publicationCompletedAt,omitempty"`
}

type workflowRun struct {
	ID             int64          `json:"id"`
	RunAttempt     int            `json:"run_attempt"`
	Event          string         `json:"event"`
	Conclusion     string         `json:"conclusion"`
	HeadBranch     string         `json:"head_branch"`
	HeadSHA        string         `json:"head_sha"`
	Path           string         `json:"path"`
	CreatedAt      string         `json:"created_at"`
	Repository     *repositoryRef `json:"repository"`
	HeadRepository *repositoryRef `json:"head_repository"`
	PullRequests   []any          `json:"pull_requests"`
}

type repositoryRef struct {
	FullName string `json:"full_name"`
}

type workflowRunsPage struct {
	TotalCount   int           `json:"total_count"`
	WorkflowRuns []workflowRun `json:"workflow_runs"`
}

type attemptMetadata struct {
	ID             int64          `json:"id"`
	RunAttempt     int            `json:"run_attempt"`
	Event          string         `json:"event"`
	Status         string         `json:"status"`
	Conclusion     string         `json:"conclusion"`
	HeadBranch     string         `json:"head_branch"`
	HeadSHA        string         `json:"head_sha"`
	Path           string         `json:"path"`
	RunStartedAt   string         `json:"run_started_at"`
	Repository     *repositoryRef `json:"repository"`
	HeadRepository *repositoryRef `json:"head_repository"`
	PullRequests   []any          `json:"pull_requests"`
}

type artifactWorkflowRun struct {
	ID               int64  `json:"id"`
	HeadSHA          string `json:"head_sha"`
	HeadBranch       string `json:"head_branch"`
	RepositoryID     int64  `json:"repository_id"`
	HeadRepositoryID int64  `json:"head_repository_id"`
}

type artifact struct {
	ID          int64                `json:"id"`
	Name        string               `json:"name"`
	Expired     bool                 `json:"expired"`
	CreatedAt   string               `json:"created_at"`
	WorkflowRun *artifactWorkflowRun `json:"workflow_run"`
}

type artifactPage struct {
	TotalCount int        `json:"total_count"`
	Artifacts  []artifact `json:"artifacts"`
}

type job struct {
	ID          int64  `json:"id"`
	RunID       int64  `json:"run_id"`
	RunAttempt  int    `json:"run_attempt"`
	HeadSHA     string `json:"head_sha"`
	Name        string `json:"name"`
	Status      string `json:"status"`
	Conclusion  string `json:"conclusion"`
	StartedAt   string `json:"started_at"`
	CompletedAt string `json:"completed_at"`
}

type jobPage struct {
	TotalCount int   `json:"total_count"`
	Jobs       []job `json:"jobs"`
}

type resolvedArtifact struct {
	artifact artifact
	created  time.Time
}

// Resolve finds the latest trusted successful workflow run attempt containing a
// verified snapshot artifact, or resolves an explicit trusted run when
// Options.RunID is set. It never falls back to untrusted provenance.
func Resolve(ctx context.Context, opts Options) (Selection, error) {
	opts, err := normalize(opts)
	if err != nil {
		return Selection{}, err
	}
	if opts.RunID > 0 {
		return resolveExplicit(ctx, opts)
	}
	runs, err := listRuns(ctx, opts)
	if err != nil {
		return Selection{}, err
	}
	sawExpired := false
	for _, run := range runs {
		if run.ID == opts.CurrentRunID {
			continue
		}
		if !trustedRun(run, opts) {
			continue
		}
		selection, err := resolveFromRun(ctx, opts, run)
		if err != nil {
			return Selection{}, err
		}
		if selection.Status == StatusFound {
			return selection, nil
		}
		if selection.Reason == ReasonExpired {
			sawExpired = true
		}
	}
	reason := ReasonNoSnapshot
	if sawExpired {
		reason = ReasonExpired
	}
	return Selection{
		Status:       StatusNone,
		Reason:       reason,
		WorkflowPath: opts.WorkflowPath,
		Branch:       opts.Branch,
	}, nil
}

// Verify re-resolves an explicit verified selection and fails closed if any
// run, attempt, commit, artifact or publication-job provenance changed.
func Verify(ctx context.Context, opts Options, expected Selection) (Selection, error) {
	if err := validateExpectedSelection(expected, opts); err != nil {
		return Selection{}, err
	}
	opts.RunID = expected.RunID
	opts, err := normalize(opts)
	if err != nil {
		return Selection{}, err
	}
	if expected.ArtifactName != opts.ArtifactName || expected.WorkflowPath != opts.WorkflowPath ||
		expected.Branch != opts.Branch {
		return Selection{}, fmt.Errorf("%w: expected selection does not match verification options", ErrProvenanceChanged)
	}
	fresh, err := resolveExplicit(ctx, opts)
	if err != nil {
		return Selection{}, fmt.Errorf("verify trusted snapshot provenance: %w", err)
	}
	if fresh.Status != StatusFound {
		return Selection{}, fmt.Errorf("%w: verified artifact is no longer available (%s)", ErrProvenanceChanged, fresh.Reason)
	}
	if !sameSelectionIdentity(expected, fresh) {
		return Selection{}, fmt.Errorf("%w: run %d attempt %d artifact %d provenance no longer matches verification", ErrProvenanceChanged, expected.RunID, expected.Attempt, expected.ArtifactID)
	}
	return fresh, nil
}

func validateExpectedSelection(selection Selection, opts Options) error {
	if selection.Status != StatusFound || selection.RunID <= 0 || selection.Attempt < 1 ||
		selection.ArtifactID <= 0 || strings.TrimSpace(selection.ArtifactName) == "" ||
		!headSHAPattern.MatchString(selection.HeadSHA) ||
		strings.TrimSpace(selection.CreatedAt) == "" ||
		strings.TrimSpace(selection.WorkflowPath) == "" || strings.TrimSpace(selection.Branch) == "" ||
		strings.TrimSpace(selection.PublicationJob) == "" || selection.PublicationJobID <= 0 ||
		strings.TrimSpace(selection.PublicationStartedAt) == "" ||
		strings.TrimSpace(selection.PublicationCompletedAt) == "" {
		return fmt.Errorf("%w: selection is incomplete or invalid", ErrProvenanceChanged)
	}
	if opts.CurrentRunID <= 0 {
		return errors.New("snapshot current run id must be a positive integer")
	}
	if _, err := time.Parse(time.RFC3339, selection.CreatedAt); err != nil {
		return fmt.Errorf("%w: selection createdAt is invalid", ErrProvenanceChanged)
	}
	if _, err := time.Parse(time.RFC3339, selection.PublicationStartedAt); err != nil {
		return fmt.Errorf("%w: selection publicationStartedAt is invalid", ErrProvenanceChanged)
	}
	if _, err := time.Parse(time.RFC3339, selection.PublicationCompletedAt); err != nil {
		return fmt.Errorf("%w: selection publicationCompletedAt is invalid", ErrProvenanceChanged)
	}
	return nil
}

func sameSelectionIdentity(expected, fresh Selection) bool {
	if expected.RunID != fresh.RunID || expected.Attempt != fresh.Attempt ||
		!strings.EqualFold(expected.HeadSHA, fresh.HeadSHA) ||
		expected.ArtifactID != fresh.ArtifactID || expected.ArtifactName != fresh.ArtifactName ||
		expected.WorkflowPath != fresh.WorkflowPath || expected.Branch != fresh.Branch ||
		expected.PublicationJob != fresh.PublicationJob ||
		expected.PublicationJobID != fresh.PublicationJobID {
		return false
	}
	return sameTimestamp(expected.CreatedAt, fresh.CreatedAt) &&
		sameTimestamp(expected.PublicationStartedAt, fresh.PublicationStartedAt) &&
		sameTimestamp(expected.PublicationCompletedAt, fresh.PublicationCompletedAt)
}

func sameTimestamp(left, right string) bool {
	leftTime, leftErr := time.Parse(time.RFC3339, left)
	rightTime, rightErr := time.Parse(time.RFC3339, right)
	return leftErr == nil && rightErr == nil && leftTime.Equal(rightTime)
}

func resolveExplicit(ctx context.Context, opts Options) (Selection, error) {
	run, err := fetchRun(ctx, opts, opts.RunID)
	if err != nil {
		return Selection{}, fmt.Errorf("read trusted snapshot run %d: %w", opts.RunID, err)
	}
	if !trustedRun(run, opts) {
		return Selection{}, fmt.Errorf("trusted snapshot run %d is not trusted successful provenance for %s on %s", opts.RunID, opts.WorkflowPath, opts.Branch)
	}
	return resolveFromRun(ctx, opts, run)
}

func resolveFromRun(ctx context.Context, opts Options, listed workflowRun) (Selection, error) {
	latest, attempt, started, err := verifiedRunAttempt(ctx, opts, listed)
	if err != nil {
		return Selection{}, err
	}
	artifacts, err := listArtifacts(ctx, opts, latest.ID)
	if err != nil {
		return Selection{}, err
	}
	candidate, sawExpired, err := selectTrustedArtifact(artifacts, latest, opts)
	if err != nil {
		return Selection{}, err
	}
	if candidate == nil {
		return noneSelection(opts, sawExpired), nil
	}
	if err := validateArtifactBinding(candidate.artifact, latest, attempt, opts); err != nil {
		return Selection{}, err
	}
	if candidate.created.Before(started) {
		return Selection{}, fmt.Errorf("trusted run %d attempt %d artifact %d was created before the verified attempt window", latest.ID, latest.RunAttempt, candidate.artifact.ID)
	}
	jobs, err := listJobs(ctx, opts, latest.ID, latest.RunAttempt)
	if err != nil {
		return Selection{}, err
	}
	publication, err := selectPublicationJob(jobs, opts, latest, attempt, candidate.artifact.ID, candidate.created, started)
	if err != nil {
		return Selection{}, err
	}
	return foundSelection(opts, latest, attempt, *candidate, publication), nil
}

func verifiedRunAttempt(
	ctx context.Context,
	opts Options,
	listed workflowRun,
) (workflowRun, attemptMetadata, time.Time, error) {
	latest, err := fetchRun(ctx, opts, listed.ID)
	if err != nil {
		return workflowRun{}, attemptMetadata{}, time.Time{}, fmt.Errorf("revalidate trusted snapshot run %d: %w", listed.ID, err)
	}
	if !trustedRun(latest, opts) {
		return workflowRun{}, attemptMetadata{}, time.Time{}, fmt.Errorf("%w: trusted snapshot run %d no longer matches trusted provenance", ErrProvenanceChanged, listed.ID)
	}
	if latest.RunAttempt != listed.RunAttempt || !strings.EqualFold(latest.HeadSHA, listed.HeadSHA) {
		return workflowRun{}, attemptMetadata{}, time.Time{}, fmt.Errorf("%w: trusted snapshot run %d attempt or commit changed", ErrProvenanceChanged, listed.ID)
	}
	if latest.RunAttempt < 1 {
		return workflowRun{}, attemptMetadata{}, time.Time{}, fmt.Errorf("trusted workflow run %d has invalid attempt %d", latest.ID, latest.RunAttempt)
	}
	attempt, err := fetchAttempt(ctx, opts, latest.ID, latest.RunAttempt)
	if err != nil {
		return workflowRun{}, attemptMetadata{}, time.Time{}, err
	}
	if err := validateAttempt(attempt, latest, opts); err != nil {
		return workflowRun{}, attemptMetadata{}, time.Time{}, err
	}
	started, err := time.Parse(time.RFC3339, attempt.RunStartedAt)
	if err != nil {
		return workflowRun{}, attemptMetadata{}, time.Time{}, fmt.Errorf("trusted run %d attempt %d has invalid run_started_at", latest.ID, latest.RunAttempt)
	}
	return latest, attempt, started, nil
}

func selectTrustedArtifact(
	artifacts []artifact,
	latest workflowRun,
	opts Options,
) (*resolvedArtifact, bool, error) {
	sawExpired := false
	valid := make([]resolvedArtifact, 0, 1)
	for _, item := range artifacts {
		if item.Name != opts.ArtifactName {
			continue
		}
		created, err := parseArtifactMetadata(item, latest)
		if err != nil {
			return nil, false, err
		}
		if item.Expired {
			sawExpired = true
			continue
		}
		valid = append(valid, resolvedArtifact{artifact: item, created: created})
	}
	if len(valid) > 1 {
		return nil, false, fmt.Errorf("multiple non-expired %s artifacts exist in trusted run %d attempt %d", opts.ArtifactName, latest.ID, latest.RunAttempt)
	}
	if len(valid) == 0 {
		return nil, sawExpired, nil
	}
	return &valid[0], sawExpired, nil
}

func parseArtifactMetadata(item artifact, latest workflowRun) (time.Time, error) {
	if item.ID <= 0 || strings.TrimSpace(item.CreatedAt) == "" {
		return time.Time{}, fmt.Errorf("trusted run %d attempt %d artifact %d has invalid metadata", latest.ID, latest.RunAttempt, item.ID)
	}
	created, err := time.Parse(time.RFC3339, item.CreatedAt)
	if err != nil {
		return time.Time{}, fmt.Errorf("trusted run %d attempt %d artifact %d has invalid created_at", latest.ID, latest.RunAttempt, item.ID)
	}
	return created, nil
}

func noneSelection(opts Options, sawExpired bool) Selection {
	reason := ReasonNoSnapshot
	if sawExpired {
		reason = ReasonExpired
	}
	return Selection{
		Status: StatusNone, Reason: reason,
		WorkflowPath: opts.WorkflowPath, Branch: opts.Branch,
	}
}

func foundSelection(
	opts Options,
	latest workflowRun,
	attempt attemptMetadata,
	candidate resolvedArtifact,
	publication job,
) Selection {
	return Selection{
		Status:                 StatusFound,
		Reason:                 ReasonFound,
		RunID:                  latest.ID,
		Attempt:                latest.RunAttempt,
		HeadSHA:                strings.ToLower(attempt.HeadSHA),
		ArtifactID:             candidate.artifact.ID,
		ArtifactName:           candidate.artifact.Name,
		CreatedAt:              candidate.artifact.CreatedAt,
		WorkflowPath:           opts.WorkflowPath,
		Branch:                 opts.Branch,
		PublicationJob:         publication.Name,
		PublicationJobID:       publication.ID,
		PublicationStartedAt:   publication.StartedAt,
		PublicationCompletedAt: publication.CompletedAt,
	}
}

func validateArtifactBinding(item artifact, latest workflowRun, attempt attemptMetadata, opts Options) error {
	if item.WorkflowRun == nil {
		return fmt.Errorf("trusted run %d attempt %d artifact %d is missing workflow_run provenance", latest.ID, latest.RunAttempt, item.ID)
	}
	if item.WorkflowRun.ID != latest.ID {
		return fmt.Errorf("trusted run %d attempt %d artifact %d workflow_run id %d does not match", latest.ID, latest.RunAttempt, item.ID, item.WorkflowRun.ID)
	}
	if !headSHAPattern.MatchString(item.WorkflowRun.HeadSHA) ||
		!strings.EqualFold(item.WorkflowRun.HeadSHA, attempt.HeadSHA) {
		return fmt.Errorf("trusted run %d attempt %d artifact %d workflow_run head_sha does not match verified commit", latest.ID, latest.RunAttempt, item.ID)
	}
	if item.WorkflowRun.HeadBranch != opts.Branch {
		return fmt.Errorf("trusted run %d attempt %d artifact %d workflow_run head_branch %q does not match %q", latest.ID, latest.RunAttempt, item.ID, item.WorkflowRun.HeadBranch, opts.Branch)
	}
	return nil
}

func selectPublicationJob(
	jobs []job,
	opts Options,
	latest workflowRun,
	attempt attemptMetadata,
	artifactID int64,
	created, attemptStarted time.Time,
) (job, error) {
	matches := matchingPublicationJobs(jobs, opts.PublicationJob)
	if len(matches) == 0 {
		return job{}, fmt.Errorf("trusted run %d attempt %d has no verified %q publication job", latest.ID, latest.RunAttempt, opts.PublicationJob)
	}
	var selected *job
	for index := range matches {
		item := matches[index]
		started, completed, err := publicationJobWindow(item, latest, attempt, attemptStarted)
		if err != nil {
			return job{}, err
		}
		if created.Before(started) || created.After(completed) {
			continue
		}
		if selected != nil {
			return job{}, fmt.Errorf("trusted run %d attempt %d has multiple matching %q publication job windows", latest.ID, latest.RunAttempt, opts.PublicationJob)
		}
		copyJob := item
		selected = &copyJob
	}
	if selected == nil {
		return job{}, fmt.Errorf("trusted run %d attempt %d artifact %d was created outside the verified %q publication job window", latest.ID, latest.RunAttempt, artifactID, opts.PublicationJob)
	}
	return *selected, nil
}

func matchingPublicationJobs(jobs []job, expected string) []job {
	matches := make([]job, 0, 1)
	for _, item := range jobs {
		if jobNameMatches(item.Name, expected) {
			matches = append(matches, item)
		}
	}
	return matches
}

func publicationJobWindow(
	item job,
	latest workflowRun,
	attempt attemptMetadata,
	attemptStarted time.Time,
) (time.Time, time.Time, error) {
	if item.ID <= 0 || item.RunID != latest.ID || item.RunAttempt != latest.RunAttempt {
		return time.Time{}, time.Time{}, fmt.Errorf("trusted run %d attempt %d publication job has mismatched identity", latest.ID, latest.RunAttempt)
	}
	if !headSHAPattern.MatchString(item.HeadSHA) || !strings.EqualFold(item.HeadSHA, attempt.HeadSHA) {
		return time.Time{}, time.Time{}, fmt.Errorf("trusted run %d attempt %d publication job %d has mismatched commit", latest.ID, latest.RunAttempt, item.ID)
	}
	if item.Status != "completed" || item.Conclusion != "success" {
		return time.Time{}, time.Time{}, fmt.Errorf("trusted run %d attempt %d publication job %d did not succeed", latest.ID, latest.RunAttempt, item.ID)
	}
	started, err := time.Parse(time.RFC3339, item.StartedAt)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("trusted run %d attempt %d publication job %d has invalid started_at", latest.ID, latest.RunAttempt, item.ID)
	}
	completed, err := time.Parse(time.RFC3339, item.CompletedAt)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("trusted run %d attempt %d publication job %d has invalid completed_at", latest.ID, latest.RunAttempt, item.ID)
	}
	if started.Before(attemptStarted) || completed.Before(started) {
		return time.Time{}, time.Time{}, fmt.Errorf("trusted run %d attempt %d publication job %d has inconsistent execution timestamps", latest.ID, latest.RunAttempt, item.ID)
	}
	return started, completed, nil
}

func jobNameMatches(name, expected string) bool {
	name = strings.TrimSpace(name)
	expected = strings.TrimSpace(expected)
	if name == expected {
		return true
	}
	if expected == "" || strings.Contains(expected, "/") {
		return false
	}
	index := strings.LastIndex(name, "/")
	if index < 0 {
		return false
	}
	return strings.TrimSpace(name[index+1:]) == expected
}

func normalize(opts Options) (Options, error) {
	if opts.Runner == nil {
		opts.Runner = ghRunner
	}
	opts.Repository = strings.TrimSpace(opts.Repository)
	opts.ArtifactName = strings.TrimSpace(opts.ArtifactName)
	opts.WorkflowPath = strings.TrimSpace(opts.WorkflowPath)
	opts.Branch = strings.TrimSpace(opts.Branch)
	opts.PublicationJob = strings.TrimSpace(opts.PublicationJob)
	if opts.PublicationJob == "" {
		opts.PublicationJob = DefaultPublicationJob
	}
	if !repositoryPattern.MatchString(opts.Repository) {
		return opts, fmt.Errorf("snapshot repository is invalid: %q", opts.Repository)
	}
	if opts.CurrentRunID <= 0 {
		return opts, errors.New("snapshot current run id must be a positive integer")
	}
	if opts.RunID < 0 {
		return opts, errors.New("snapshot run id must be non-negative")
	}
	if !artifactPattern.MatchString(opts.ArtifactName) {
		return opts, fmt.Errorf("snapshot artifact name is invalid: %q", opts.ArtifactName)
	}
	if !workflowPattern.MatchString(opts.WorkflowPath) {
		return opts, fmt.Errorf("snapshot workflow path is invalid: %q", opts.WorkflowPath)
	}
	if !branchPattern.MatchString(opts.Branch) || strings.HasPrefix(opts.Branch, "/") ||
		strings.HasSuffix(opts.Branch, "/") || strings.Contains(opts.Branch, "..") {
		return opts, fmt.Errorf("snapshot branch is invalid: %q", opts.Branch)
	}
	if !jobPattern.MatchString(opts.PublicationJob) {
		return opts, fmt.Errorf("snapshot publication job is invalid: %q", opts.PublicationJob)
	}
	if opts.MaxPages <= 0 {
		opts.MaxPages = DefaultMaxLookback
	}
	if opts.MaxPages > 10 {
		return opts, errors.New("snapshot max pages must be at most 10")
	}
	return opts, nil
}

func listRuns(ctx context.Context, opts Options) ([]workflowRun, error) {
	workflowFile := strings.TrimPrefix(opts.WorkflowPath, ".github/workflows/")
	var runs []workflowRun
	seen := map[int64]bool{}
	for page := 1; page <= opts.MaxPages; page++ {
		query := url.Values{}
		query.Set("branch", opts.Branch)
		query.Set("per_page", fmt.Sprintf("%d", DefaultPageSize))
		query.Set("page", fmt.Sprintf("%d", page))
		endpoint := fmt.Sprintf("repos/%s/actions/workflows/%s/runs?%s", opts.Repository, workflowFile, query.Encode())
		raw, err := opts.Runner(ctx, "api", endpoint)
		if err != nil {
			return nil, fmt.Errorf("list trusted snapshot workflow runs: %w", err)
		}
		var decoded workflowRunsPage
		if err := json.Unmarshal(raw, &decoded); err != nil {
			return nil, fmt.Errorf("parse trusted snapshot workflow runs: %w", err)
		}
		for _, run := range decoded.WorkflowRuns {
			if seen[run.ID] {
				return nil, fmt.Errorf("duplicate workflow run %d in bounded snapshot lookback", run.ID)
			}
			seen[run.ID] = true
			runs = append(runs, run)
		}
		if len(decoded.WorkflowRuns) < DefaultPageSize {
			break
		}
	}
	sort.Slice(runs, func(i, j int) bool {
		if runs[i].CreatedAt != runs[j].CreatedAt {
			return runs[i].CreatedAt > runs[j].CreatedAt
		}
		return runs[i].ID > runs[j].ID
	})
	return runs, nil
}

func trustedRun(run workflowRun, opts Options) bool {
	if run.Conclusion != "success" || run.HeadBranch != opts.Branch || run.Path != opts.WorkflowPath ||
		!headSHAPattern.MatchString(run.HeadSHA) {
		return false
	}
	if len(run.PullRequests) > 0 {
		return false
	}
	if run.Repository == nil || run.HeadRepository == nil ||
		run.Repository.FullName != opts.Repository || run.HeadRepository.FullName != opts.Repository {
		return false
	}
	switch run.Event {
	case "push", "schedule", "workflow_dispatch", "workflow_run":
		return true
	default:
		return false
	}
}

func fetchRun(ctx context.Context, opts Options, runID int64) (workflowRun, error) {
	endpoint := fmt.Sprintf("repos/%s/actions/runs/%d", opts.Repository, runID)
	raw, err := opts.Runner(ctx, "api", endpoint)
	if err != nil {
		return workflowRun{}, err
	}
	var run workflowRun
	if err := json.Unmarshal(raw, &run); err != nil {
		return workflowRun{}, fmt.Errorf("parse workflow run metadata: %w", err)
	}
	if run.ID != runID {
		return workflowRun{}, fmt.Errorf("%w: workflow run metadata id %d does not match %d", ErrProvenanceChanged, run.ID, runID)
	}
	return run, nil
}

func fetchAttempt(ctx context.Context, opts Options, runID int64, attempt int) (attemptMetadata, error) {
	endpoint := fmt.Sprintf("repos/%s/actions/runs/%d/attempts/%d", opts.Repository, runID, attempt)
	raw, err := opts.Runner(ctx, "api", endpoint)
	if err != nil {
		return attemptMetadata{}, fmt.Errorf("read trusted snapshot run %d attempt %d: %w", runID, attempt, err)
	}
	var metadata attemptMetadata
	if err := json.Unmarshal(raw, &metadata); err != nil {
		return attemptMetadata{}, fmt.Errorf("parse trusted snapshot run %d attempt %d: %w", runID, attempt, err)
	}
	return metadata, nil
}

func validateAttempt(attempt attemptMetadata, latest workflowRun, opts Options) error {
	if attempt.ID != latest.ID || attempt.RunAttempt != latest.RunAttempt {
		return fmt.Errorf("trusted snapshot run %d attempt %d metadata does not match request", latest.ID, latest.RunAttempt)
	}
	if attempt.Path != opts.WorkflowPath || attempt.HeadBranch != opts.Branch ||
		!strings.EqualFold(attempt.HeadSHA, latest.HeadSHA) ||
		attempt.Status != "completed" || attempt.Conclusion != "success" ||
		attempt.Repository == nil || attempt.HeadRepository == nil ||
		attempt.Repository.FullName != opts.Repository || attempt.HeadRepository.FullName != opts.Repository ||
		len(attempt.PullRequests) > 0 {
		return fmt.Errorf("trusted snapshot run %d attempt %d failed provenance validation", latest.ID, latest.RunAttempt)
	}
	switch attempt.Event {
	case "push", "schedule", "workflow_dispatch", "workflow_run":
	default:
		return fmt.Errorf("trusted snapshot run %d attempt %d has unsupported event %q", latest.ID, latest.RunAttempt, attempt.Event)
	}
	if _, err := time.Parse(time.RFC3339, attempt.RunStartedAt); err != nil {
		return fmt.Errorf("trusted run %d attempt %d has invalid run_started_at", latest.ID, latest.RunAttempt)
	}
	return nil
}

func listArtifacts(ctx context.Context, opts Options, runID int64) ([]artifact, error) {
	endpoint := fmt.Sprintf("repos/%s/actions/runs/%d/artifacts", opts.Repository, runID)
	query := url.Values{}
	query.Set("name", opts.ArtifactName)
	items, err := ghapi.Paginate(
		ctx,
		func(ctx context.Context, args ...string) ([]byte, error) { return opts.Runner(ctx, args...) },
		fmt.Sprintf("artifacts for trusted workflow run %d", runID),
		endpoint,
		query,
		DefaultMaxArtifactPage,
		decodeArtifactsPage,
	)
	if err != nil {
		return nil, err
	}
	if err := ghapi.EnsureUniqueIDs(items, func(item artifact) int64 { return item.ID }, "artifact"); err != nil {
		return nil, err
	}
	return items, nil
}

func decodeArtifactsPage(raw []byte) ([]artifact, int, error) {
	var response artifactPage
	if err := json.Unmarshal(raw, &response); err != nil {
		return nil, 0, err
	}
	return response.Artifacts, response.TotalCount, nil
}

func listJobs(ctx context.Context, opts Options, runID int64, attempt int) ([]job, error) {
	endpoint := fmt.Sprintf("repos/%s/actions/runs/%d/attempts/%d/jobs", opts.Repository, runID, attempt)
	items, err := ghapi.Paginate(
		ctx,
		func(ctx context.Context, args ...string) ([]byte, error) { return opts.Runner(ctx, args...) },
		fmt.Sprintf("jobs for trusted workflow run %d attempt %d", runID, attempt),
		endpoint,
		nil,
		DefaultMaxJobPage,
		decodeJobsPage,
	)
	if err != nil {
		return nil, err
	}
	if err := ghapi.EnsureUniqueIDs(items, func(item job) int64 { return item.ID }, "job"); err != nil {
		return nil, err
	}
	return items, nil
}

func decodeJobsPage(raw []byte) ([]job, int, error) {
	var response jobPage
	if err := json.Unmarshal(raw, &response); err != nil {
		return nil, 0, err
	}
	return response.Jobs, response.TotalCount, nil
}
