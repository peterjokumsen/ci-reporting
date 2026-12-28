// Package reporting contains generic, configuration-driven CI evidence
// collection and dashboard projection for the versioned report contracts.
package reporting

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Evidence is the local snapshot of a GitHub Actions workflow run and its
// downloaded artifacts. Missing optional files are represented by nil slices
// and diagnostics rather than fabricated success.
type Evidence struct {
	Dir          string
	Run          Run
	Jobs         []Job
	Artifacts    []Artifact
	CheckRuns    []CheckRun
	Context      Context
	HasJobs      bool
	HasArtifacts bool
	HasChecks    bool
	HasContext   bool
}

type Run struct {
	ID             int64            `json:"id"`
	Attempt        int              `json:"run_attempt"`
	URL            string           `json:"html_url"`
	Event          string           `json:"event"`
	Name           string           `json:"name"`
	DisplayTitle   string           `json:"display_title"`
	Status         string           `json:"status"`
	Conclusion     string           `json:"conclusion"`
	HeadSHA        string           `json:"head_sha"`
	HeadBranch     string           `json:"head_branch"`
	Path           string           `json:"path"`
	CreatedAt      string           `json:"created_at"`
	UpdatedAt      string           `json:"updated_at"`
	RunStartedAt   string           `json:"run_started_at"`
	HeadRepository *RepositoryRef   `json:"head_repository,omitempty"`
	Repository     *RepositoryRef   `json:"repository,omitempty"`
	PullRequests   []RunPullRequest `json:"pull_requests"`
}

// RepositoryRef identifies a repository in GitHub API evidence.
type RepositoryRef struct {
	FullName string `json:"full_name"`
	Fork     bool   `json:"fork,omitempty"`
	HTMLURL  string `json:"html_url,omitempty"`
}

type RunPullRequest struct {
	Number int    `json:"number"`
	Head   RunRef `json:"head"`
	Base   RunRef `json:"base"`
}

type RunRef struct {
	Ref string `json:"ref"`
	SHA string `json:"sha"`
}

type Job struct {
	ID          int64  `json:"id"`
	RunID       int64  `json:"run_id"`
	Attempt     int    `json:"run_attempt"`
	Name        string `json:"name"`
	Status      string `json:"status"`
	Conclusion  string `json:"conclusion"`
	StartedAt   string `json:"started_at"`
	CompletedAt string `json:"completed_at"`
	URL         string `json:"html_url"`
}

type Artifact struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	SizeInBytes int64  `json:"size_in_bytes"`
	Expired     bool   `json:"expired"`
	CreatedAt   string `json:"created_at"`
	ExpiresAt   string `json:"expires_at"`
	URL         string `json:"archive_download_url"`
}

type CheckRun struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	DetailsURL string `json:"details_url"`
	HeadSHA    string `json:"head_sha"`
	Output     struct {
		Title   string `json:"title"`
		Summary string `json:"summary"`
	} `json:"output"`
}

// Context carries trusted workflow event metadata that is not present in the
// actions run API response (for example an explicit base commit SHA).
type Context struct {
	Repository     string `json:"repository"`
	Event          string `json:"event"`
	Ref            string `json:"ref"`
	HeadSHA        string `json:"headSha"`
	BaseRef        string `json:"baseRef"`
	BaseSHA        string `json:"baseSha"`
	PullRequest    *int   `json:"pullRequest"`
	Workflow       string `json:"workflow"`
	RunID          int64  `json:"runId"`
	Attempt        int    `json:"attempt"`
	RunURL         string `json:"runUrl"`
	Conclusion     string `json:"conclusion"`
	HeadRepository string `json:"headRepository,omitempty"`
	Fork           bool   `json:"fork,omitempty"`
	Lane           string `json:"lane,omitempty"`
	ReleaseTag     string `json:"releaseTag,omitempty"`
}

type jobsDocument struct {
	Jobs []Job `json:"jobs"`
}

type artifactsDocument struct {
	Artifacts []Artifact `json:"artifacts"`
}

type checksDocument struct {
	CheckRuns []CheckRun `json:"check_runs"`
}

// LoadEvidence reads the evidence directory. run.json is required; other files
// are optional and recorded as missing so reports stay truthful on failed or
// partial runs.
func LoadEvidence(dir string) (*Evidence, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("evidence directory is required")
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	evidence := &Evidence{Dir: absDir}
	if err := readRequiredJSON(filepath.Join(absDir, "run.json"), &evidence.Run); err != nil {
		return nil, fmt.Errorf("load run evidence: %w", err)
	}
	if evidence.Run.Attempt < 1 {
		return nil, errors.New("run.json is missing a positive run_attempt")
	}
	if evidence.Run.ID <= 0 {
		return nil, errors.New("run.json is missing a positive run id")
	}
	var jobs jobsDocument
	if found, err := readOptionalJSON(filepath.Join(absDir, "jobs.json"), &jobs); err != nil {
		return nil, fmt.Errorf("load jobs evidence: %w", err)
	} else if found {
		evidence.HasJobs = true
		evidence.Jobs = jobs.Jobs
	}
	var artifacts artifactsDocument
	if found, err := readOptionalJSON(filepath.Join(absDir, "artifacts.json"), &artifacts); err != nil {
		return nil, fmt.Errorf("load artifacts evidence: %w", err)
	} else if found {
		evidence.HasArtifacts = true
		evidence.Artifacts = artifacts.Artifacts
	}
	var checks checksDocument
	if found, err := readOptionalJSON(filepath.Join(absDir, "checks.json"), &checks); err != nil {
		return nil, fmt.Errorf("load check-run evidence: %w", err)
	} else if found {
		evidence.HasChecks = true
		evidence.CheckRuns = checks.CheckRuns
	}
	if found, err := readOptionalJSON(filepath.Join(absDir, "context.json"), &evidence.Context); err != nil {
		return nil, fmt.Errorf("load context evidence: %w", err)
	} else if found {
		evidence.HasContext = true
	}
	return evidence, nil
}

func readRequiredJSON(path string, target any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, target); err != nil {
		return fmt.Errorf("parse %s: %w", filepath.Base(path), err)
	}
	return nil
}

func readOptionalJSON(path string, target any) (bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(data, target); err != nil {
		return false, fmt.Errorf("parse %s: %w", filepath.Base(path), err)
	}
	return true, nil
}

func (evidence *Evidence) file(name string) string {
	return filepath.Join(evidence.Dir, name)
}

func (evidence *Evidence) hasFile(name string) bool {
	info, err := os.Stat(evidence.file(name))
	return err == nil && info.Mode().IsRegular()
}

func (evidence *Evidence) findJob(name string) (Job, bool) {
	for _, job := range evidence.Jobs {
		if job.Name == name {
			return job, true
		}
	}
	return Job{}, false
}

func (evidence *Evidence) findJobByID(id int64) (Job, bool) {
	for _, job := range evidence.Jobs {
		if job.ID == id {
			return job, true
		}
	}
	return Job{}, false
}

func (evidence *Evidence) findPRNumber() *int {
	if evidence.HasContext {
		if evidence.Context.PullRequest != nil && *evidence.Context.PullRequest > 0 {
			value := *evidence.Context.PullRequest
			return &value
		}
		return nil
	}
	for _, pr := range evidence.Run.PullRequests {
		if pr.Number > 0 {
			value := pr.Number
			return &value
		}
	}
	return nil
}

func parseTime(value string) (time.Time, bool) {
	if strings.TrimSpace(value) == "" {
		return time.Time{}, false
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, false
	}
	return parsed, true
}

func durationSeconds(start, end string) *float64 {
	started, ok := parseTime(start)
	if !ok {
		return nil
	}
	finished, ok := parseTime(end)
	if !ok || finished.Before(started) {
		return nil
	}
	seconds := finished.Sub(started).Seconds()
	rounded := float64(int64(seconds*10+0.5)) / 10
	return &rounded
}
