// Package runattempt resolves and validates exact GitHub Actions workflow run
// attempts and their artifact attribution windows.
package runattempt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	StatusCompleted   = "completed"
	ConclusionSuccess = "success"
)

var (
	// ErrInvalidMetadata identifies missing or malformed attempt metadata.
	ErrInvalidMetadata = errors.New("invalid workflow run attempt metadata")
	// ErrProvenanceMismatch identifies metadata that does not match the request.
	ErrProvenanceMismatch = errors.New("workflow run attempt provenance mismatch")
	// ErrAttemptNotSuccessful identifies attempts that did not succeed.
	ErrAttemptNotSuccessful = errors.New("workflow run attempt was not successfully completed")
	// ErrAttemptChanged identifies a concurrent rerun or attempt change.
	ErrAttemptChanged = errors.New("workflow run attempt changed during operation")
	// ErrAmbiguousBoundary identifies overlapping or ambiguous attempt timestamps.
	ErrAmbiguousBoundary = errors.New("workflow run attempt timestamp boundary is ambiguous")
)

var headSHAPattern = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)

// Repository identifies the repository that owns a workflow run.
type Repository struct {
	FullName string `json:"full_name"`
}

// Metadata is the minimal verified workflow run attempt metadata.
type Metadata struct {
	ID           int64       `json:"id"`
	RunAttempt   int         `json:"run_attempt"`
	HeadSHA      string      `json:"head_sha"`
	Status       string      `json:"status"`
	Conclusion   string      `json:"conclusion"`
	RunStartedAt string      `json:"run_started_at"`
	Repository   *Repository `json:"repository"`
}

// Request describes the attempt identity to resolve and validate.
type Request struct {
	Repository     string
	RunID          int64
	Attempt        int
	HeadSHA        string
	RequireSuccess bool
}

// Window is the half-open [Start, End) attribution window for an attempt.
type Window struct {
	Start time.Time
	End   *time.Time
}

// Contains reports whether timestamp belongs to the half-open attempt window.
func (window Window) Contains(timestamp time.Time) bool {
	if timestamp.Before(window.Start) {
		return false
	}
	return window.End == nil || timestamp.Before(*window.End)
}

// Equal compares two windows by exact instants and bound presence.
func (window Window) Equal(other Window) bool {
	if !window.Start.Equal(other.Start) {
		return false
	}
	if window.End == nil || other.End == nil {
		return window.End == nil && other.End == nil
	}
	return window.End.Equal(*other.End)
}

// Snapshot is a verified attempt resolution that can be revalidated.
type Snapshot struct {
	Request   Request
	Latest    Metadata
	Target    Metadata
	Next      *Metadata
	Window    Window
	TargetRaw []byte
}

// Runner executes gh with the provided arguments and returns stdout.
type Runner func(ctx context.Context, args ...string) ([]byte, error)

// Validate verifies repository, run, attempt, head SHA, and workflow status.
func Validate(metadata Metadata, expect Request) error {
	if strings.TrimSpace(expect.Repository) == "" || expect.RunID <= 0 || expect.Attempt < 0 {
		return fmt.Errorf("%w: invalid attempt expectation", ErrInvalidMetadata)
	}
	if err := validateMetadataShape(metadata); err != nil {
		return err
	}
	if err := validateMetadataIdentity(metadata, expect); err != nil {
		return err
	}
	if !strings.EqualFold(metadata.Status, StatusCompleted) {
		return fmt.Errorf("%w: status %q is not completed", ErrAttemptNotSuccessful, metadata.Status)
	}
	if expect.RequireSuccess && !strings.EqualFold(metadata.Conclusion, ConclusionSuccess) {
		return fmt.Errorf("%w: status %q conclusion %q", ErrAttemptNotSuccessful, metadata.Status, metadata.Conclusion)
	}
	return nil
}

func validateMetadataShape(metadata Metadata) error {
	if metadata.ID <= 0 || metadata.RunAttempt < 1 {
		return fmt.Errorf("%w: missing run id or attempt", ErrInvalidMetadata)
	}
	if metadata.Repository == nil || strings.TrimSpace(metadata.Repository.FullName) == "" {
		return fmt.Errorf("%w: missing repository", ErrInvalidMetadata)
	}
	if !headSHAPattern.MatchString(metadata.HeadSHA) {
		return fmt.Errorf("%w: invalid head_sha %q", ErrInvalidMetadata, metadata.HeadSHA)
	}
	if strings.TrimSpace(metadata.Status) == "" {
		return fmt.Errorf("%w: missing status", ErrInvalidMetadata)
	}
	if _, err := time.Parse(time.RFC3339, metadata.RunStartedAt); err != nil {
		return fmt.Errorf("%w: invalid run_started_at", ErrInvalidMetadata)
	}
	return nil
}

func validateMetadataIdentity(metadata Metadata, expect Request) error {
	if metadata.ID != expect.RunID {
		return fmt.Errorf("%w: run id %d does not match %d", ErrProvenanceMismatch, metadata.ID, expect.RunID)
	}
	if !strings.EqualFold(metadata.Repository.FullName, strings.TrimSpace(expect.Repository)) {
		return fmt.Errorf("%w: repository %q does not match %q", ErrProvenanceMismatch, metadata.Repository.FullName, expect.Repository)
	}
	if expect.Attempt > 0 && metadata.RunAttempt != expect.Attempt {
		return fmt.Errorf("%w: attempt %d does not match %d", ErrProvenanceMismatch, metadata.RunAttempt, expect.Attempt)
	}
	if expect.HeadSHA != "" && !strings.EqualFold(metadata.HeadSHA, expect.HeadSHA) {
		return fmt.Errorf("%w: head_sha %q does not match %q", ErrProvenanceMismatch, metadata.HeadSHA, expect.HeadSHA)
	}
	return nil
}

// Resolve fetches and validates the latest metadata, target attempt, and next
// attempt boundary when resolving a historical attempt.
func Resolve(ctx context.Context, runner func(context.Context, ...string) ([]byte, error), request Request) (Snapshot, error) {
	if strings.TrimSpace(request.Repository) == "" || request.RunID <= 0 || request.Attempt < 0 {
		return Snapshot{}, fmt.Errorf("%w: invalid attempt request", ErrInvalidMetadata)
	}
	latest, _, err := fetch(ctx, runner, request.Repository, request.RunID, 0)
	if err != nil {
		return Snapshot{}, fmt.Errorf("read source run %d: %w", request.RunID, err)
	}
	latestExpectation := Request{Repository: request.Repository, RunID: request.RunID, Attempt: 0, HeadSHA: request.HeadSHA}
	if err := Validate(latest, latestExpectation); err != nil {
		return Snapshot{}, fmt.Errorf("source run %d metadata: %w", request.RunID, err)
	}
	attempt := request.Attempt
	if attempt <= 0 {
		attempt = latest.RunAttempt
	}
	if attempt > latest.RunAttempt {
		return Snapshot{}, fmt.Errorf("%w: requested attempt %d exceeds latest attempt %d for run %d", ErrProvenanceMismatch, attempt, latest.RunAttempt, request.RunID)
	}
	target, targetRaw, err := fetch(ctx, runner, request.Repository, request.RunID, attempt)
	if err != nil {
		return Snapshot{}, fmt.Errorf("read source run %d attempt %d: %w", request.RunID, attempt, err)
	}
	targetExpectation := Request{Repository: request.Repository, RunID: request.RunID, Attempt: attempt, HeadSHA: request.HeadSHA, RequireSuccess: request.RequireSuccess}
	if err := Validate(target, targetExpectation); err != nil {
		return Snapshot{}, fmt.Errorf("source run %d attempt %d metadata: %w", request.RunID, attempt, err)
	}
	snapshot := Snapshot{
		Request:   Request{Repository: request.Repository, RunID: request.RunID, Attempt: attempt, HeadSHA: request.HeadSHA, RequireSuccess: request.RequireSuccess},
		Latest:    latest,
		Target:    target,
		Window:    Window{Start: mustTime(target.RunStartedAt)},
		TargetRaw: targetRaw,
	}
	if attempt >= latest.RunAttempt {
		return snapshot, nil
	}
	next, err := resolveNextAttempt(ctx, runner, snapshot, latest.RunAttempt)
	if err != nil {
		return Snapshot{}, err
	}
	snapshot.Next = &next
	end := mustTime(next.RunStartedAt)
	snapshot.Window.End = &end
	return snapshot, nil
}

func resolveNextAttempt(ctx context.Context, runner func(context.Context, ...string) ([]byte, error), snapshot Snapshot, latestAttempt int) (Metadata, error) {
	attempt := snapshot.Target.RunAttempt
	if attempt >= latestAttempt {
		return Metadata{}, nil
	}
	next, _, err := fetch(ctx, runner, snapshot.Request.Repository, snapshot.Request.RunID, attempt+1)
	if err != nil {
		return Metadata{}, fmt.Errorf("read next attempt %d for run %d: %w", attempt+1, snapshot.Request.RunID, err)
	}
	expectation := Request{Repository: snapshot.Request.Repository, RunID: snapshot.Request.RunID, Attempt: attempt + 1, HeadSHA: snapshot.Request.HeadSHA}
	if err := Validate(next, expectation); err != nil {
		return Metadata{}, fmt.Errorf("next attempt %d for run %d metadata: %w", attempt+1, snapshot.Request.RunID, err)
	}
	start := mustTime(snapshot.Target.RunStartedAt)
	nextStart := mustTime(next.RunStartedAt)
	if !nextStart.After(start) {
		return Metadata{}, fmt.Errorf("%w: next attempt %d for run %d starts at or before attempt %d", ErrAmbiguousBoundary, attempt+1, snapshot.Request.RunID, attempt)
	}
	return next, nil
}

func fetch(ctx context.Context, runner func(context.Context, ...string) ([]byte, error), repository string, runID int64, attempt int) (Metadata, []byte, error) {
	path := fmt.Sprintf("repos/%s/actions/runs/%d", strings.TrimSpace(repository), runID)
	if attempt > 0 {
		path = fmt.Sprintf("%s/attempts/%d", path, attempt)
	}
	raw, err := runner(ctx, "api", path)
	if err != nil {
		return Metadata{}, nil, err
	}
	var metadata Metadata
	if err := json.Unmarshal(raw, &metadata); err != nil {
		return Metadata{}, nil, fmt.Errorf("%w: parse workflow run metadata: %v", ErrInvalidMetadata, err)
	}
	return metadata, raw, nil
}

func mustTime(value string) time.Time {
	parsed, _ := time.Parse(time.RFC3339, value)
	return parsed
}

// Revalidate refetches attempt metadata and rejects concurrent reruns,
// boundary changes, or status changes observed after initial resolution.
func (snapshot Snapshot) Revalidate(ctx context.Context, runner func(context.Context, ...string) ([]byte, error)) error {
	current, err := Resolve(ctx, runner, snapshot.Request)
	if err != nil {
		return fmt.Errorf("revalidate run %d attempt %d: %w", snapshot.Request.RunID, snapshot.Request.Attempt, err)
	}
	if !snapshot.sameResolution(current) {
		return fmt.Errorf("%w: run %d attempt %d changed during artifact enumeration", ErrAttemptChanged, snapshot.Request.RunID, snapshot.Request.Attempt)
	}
	return nil
}

func (snapshot Snapshot) sameResolution(other Snapshot) bool {
	if snapshot.Request != other.Request || !snapshot.Window.Equal(other.Window) {
		return false
	}
	if !sameMetadata(snapshot.Latest, other.Latest) || !sameMetadata(snapshot.Target, other.Target) {
		return false
	}
	if snapshot.Next == nil || other.Next == nil {
		return snapshot.Next == nil && other.Next == nil
	}
	return sameMetadata(*snapshot.Next, *other.Next)
}

func sameMetadata(left, right Metadata) bool {
	return left.ID == right.ID &&
		left.RunAttempt == right.RunAttempt &&
		strings.EqualFold(left.HeadSHA, right.HeadSHA) &&
		strings.EqualFold(left.Status, right.Status) &&
		strings.EqualFold(left.Conclusion, right.Conclusion) &&
		left.RunStartedAt == right.RunStartedAt &&
		repositoryName(left) == repositoryName(right)
}

func repositoryName(metadata Metadata) string {
	if metadata.Repository == nil {
		return ""
	}
	return metadata.Repository.FullName
}
