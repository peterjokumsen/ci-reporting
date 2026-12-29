// Package snapshot discovers the latest trusted successful workflow snapshot
// artifact using bounded, attempt-aware GitHub API queries.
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
	DefaultMaxLookback     = 5
	DefaultPageSize        = 50
	DefaultMaxArtifactPage = 10
)

var (
	repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	artifactPattern   = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	workflowPattern   = regexp.MustCompile(`^\.github/workflows/[A-Za-z0-9._-]+\.ya?ml$`)
	branchPattern     = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
)

// Runner executes gh with the provided arguments and returns stdout.
type Runner func(ctx context.Context, args ...string) ([]byte, error)

// Options configures trusted snapshot discovery.
type Options struct {
	Repository   string
	CurrentRunID int64
	ArtifactName string
	WorkflowPath string
	Branch       string
	MaxPages     int
	Runner       Runner
}

// Selection describes a discovered snapshot artifact and its exact provenance.
type Selection struct {
	Status       string `json:"status"`
	Reason       string `json:"reason"`
	RunID        int64  `json:"runId,omitempty"`
	Attempt      int    `json:"attempt,omitempty"`
	ArtifactID   int64  `json:"artifactId,omitempty"`
	ArtifactName string `json:"artifactName,omitempty"`
	CreatedAt    string `json:"createdAt,omitempty"`
	WorkflowPath string `json:"workflowPath,omitempty"`
	Branch       string `json:"branch,omitempty"`
}

type workflowRun struct {
	ID             int64          `json:"id"`
	RunAttempt     int            `json:"run_attempt"`
	Event          string         `json:"event"`
	Conclusion     string         `json:"conclusion"`
	HeadBranch     string         `json:"head_branch"`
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
	Path           string         `json:"path"`
	RunStartedAt   string         `json:"run_started_at"`
	Repository     *repositoryRef `json:"repository"`
	HeadRepository *repositoryRef `json:"head_repository"`
}

type artifact struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Expired   bool   `json:"expired"`
	CreatedAt string `json:"created_at"`
}

type artifactPage struct {
	TotalCount int        `json:"total_count"`
	Artifacts  []artifact `json:"artifacts"`
}

// Resolve finds the latest trusted successful workflow run attempt containing
// a non-expired snapshot artifact. It never falls back to untrusted provenance.
func Resolve(ctx context.Context, opts Options) (Selection, error) {
	opts, err := normalize(opts)
	if err != nil {
		return Selection{}, err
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
		if run.RunAttempt < 1 {
			return Selection{}, fmt.Errorf("trusted workflow run %d has invalid attempt %d", run.ID, run.RunAttempt)
		}
		attempt, err := fetchAttempt(ctx, opts, run.ID, run.RunAttempt)
		if err != nil {
			return Selection{}, err
		}
		if err := validateAttempt(attempt, run.ID, run.RunAttempt, opts); err != nil {
			return Selection{}, err
		}
		started, err := time.Parse(time.RFC3339, attempt.RunStartedAt)
		if err != nil {
			return Selection{}, fmt.Errorf("trusted run %d attempt %d has invalid run_started_at", run.ID, run.RunAttempt)
		}
		artifacts, err := listArtifacts(ctx, opts, run.ID)
		if err != nil {
			return Selection{}, err
		}
		named := make([]artifact, 0, 1)
		for _, item := range artifacts {
			if item.Name != opts.ArtifactName {
				continue
			}
			named = append(named, item)
			if item.Expired {
				sawExpired = true
			}
		}
		if len(named) == 0 {
			continue
		}
		valid := make([]artifact, 0, len(named))
		for _, item := range named {
			if item.Expired {
				continue
			}
			if item.ID <= 0 || strings.TrimSpace(item.CreatedAt) == "" {
				return Selection{}, fmt.Errorf("trusted run %d attempt %d artifact %d has invalid metadata", run.ID, run.RunAttempt, item.ID)
			}
			created, err := time.Parse(time.RFC3339, item.CreatedAt)
			if err != nil {
				return Selection{}, fmt.Errorf("trusted run %d attempt %d artifact %d has invalid created_at", run.ID, run.RunAttempt, item.ID)
			}
			if created.Before(started) {
				continue
			}
			valid = append(valid, item)
		}
		if len(valid) > 1 {
			return Selection{}, fmt.Errorf("multiple non-expired %s artifacts exist in trusted run %d attempt %d", opts.ArtifactName, run.ID, run.RunAttempt)
		}
		if len(valid) == 1 {
			item := valid[0]
			return Selection{
				Status:       StatusFound,
				Reason:       ReasonFound,
				RunID:        run.ID,
				Attempt:      run.RunAttempt,
				ArtifactID:   item.ID,
				ArtifactName: item.Name,
				CreatedAt:    item.CreatedAt,
				WorkflowPath: opts.WorkflowPath,
				Branch:       opts.Branch,
			}, nil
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

func normalize(opts Options) (Options, error) {
	if opts.Runner == nil {
		opts.Runner = ghRunner
	}
	opts.Repository = strings.TrimSpace(opts.Repository)
	opts.ArtifactName = strings.TrimSpace(opts.ArtifactName)
	opts.WorkflowPath = strings.TrimSpace(opts.WorkflowPath)
	opts.Branch = strings.TrimSpace(opts.Branch)
	if !repositoryPattern.MatchString(opts.Repository) {
		return opts, fmt.Errorf("snapshot repository is invalid: %q", opts.Repository)
	}
	if opts.CurrentRunID <= 0 {
		return opts, errors.New("snapshot current run id must be a positive integer")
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
	if run.Conclusion != "success" || run.HeadBranch != opts.Branch || run.Path != opts.WorkflowPath {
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

func validateAttempt(attempt attemptMetadata, runID int64, attemptNumber int, opts Options) error {
	if attempt.ID != runID || attempt.RunAttempt != attemptNumber {
		return fmt.Errorf("trusted snapshot run %d attempt %d metadata does not match request", runID, attemptNumber)
	}
	if attempt.Path != opts.WorkflowPath || attempt.HeadBranch != opts.Branch ||
		attempt.Status != "completed" || attempt.Conclusion != "success" ||
		attempt.Repository == nil || attempt.HeadRepository == nil ||
		attempt.Repository.FullName != opts.Repository || attempt.HeadRepository.FullName != opts.Repository {
		return fmt.Errorf("trusted snapshot run %d attempt %d failed provenance validation", runID, attemptNumber)
	}
	switch attempt.Event {
	case "push", "schedule", "workflow_dispatch", "workflow_run":
	default:
		return fmt.Errorf("trusted snapshot run %d attempt %d has unsupported event %q", runID, attemptNumber, attempt.Event)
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
