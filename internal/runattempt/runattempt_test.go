package runattempt

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

const (
	testRepo    = "acme/widgets"
	testSHA     = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	testOtherSH = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

type fakeRunner struct {
	responses map[string]string
	errors    map[string]error
	calls     []string
}

func (fake *fakeRunner) run(_ context.Context, args ...string) ([]byte, error) {
	path := strings.Join(args, " ")
	fake.calls = append(fake.calls, path)
	endpoint := args[len(args)-1]
	if err, ok := fake.errors[endpoint]; ok {
		return nil, err
	}
	body, ok := fake.responses[endpoint]
	if !ok {
		return nil, errors.New("unexpected endpoint " + endpoint)
	}
	return []byte(body), nil
}

func metadataJSON(id int64, attempt int, sha, start, status, conclusion string) string {
	raw, _ := json.Marshal(map[string]any{
		"id": id, "run_attempt": attempt, "head_sha": sha, "status": status,
		"conclusion": conclusion, "run_started_at": start,
		"repository": map[string]any{"full_name": testRepo},
	})
	return string(raw)
}

func newFakeRunner(attempts map[int]string, latest string) *fakeRunner {
	fake := &fakeRunner{responses: map[string]string{"repos/acme/widgets/actions/runs/900": latest}, errors: map[string]error{}}
	for attempt, body := range attempts {
		fake.responses["repos/acme/widgets/actions/runs/900/attempts/"+string(rune('0'+attempt))] = body
	}
	return fake
}

func TestValidateAttemptMetadata(t *testing.T) {
	metadata := Metadata{
		ID: 900, RunAttempt: 2, HeadSHA: testSHA, Status: StatusCompleted,
		Conclusion: ConclusionSuccess, RunStartedAt: "2026-12-28T10:00:00Z",
		Repository: &Repository{FullName: testRepo},
	}
	valid := Request{Repository: testRepo, RunID: 900, Attempt: 2, HeadSHA: testSHA, RequireSuccess: true}
	if err := Validate(metadata, valid); err != nil {
		t.Fatal(err)
	}
	failed := metadata
	failed.Conclusion = "failure"
	if err := Validate(failed, Request{Repository: testRepo, RunID: 900, Attempt: 2, HeadSHA: testSHA}); err != nil {
		t.Fatalf("failed run must be allowed for collection: %v", err)
	}
	cases := []struct {
		name     string
		metadata Metadata
		request  Request
		want     error
	}{
		{"invalid expectation", metadata, Request{Repository: "", RunID: 900, Attempt: 2}, ErrInvalidMetadata},
		{"missing id", Metadata{RunAttempt: 2}, valid, ErrInvalidMetadata},
		{"missing attempt", Metadata{ID: 900}, valid, ErrInvalidMetadata},
		{"missing repository", Metadata{ID: 900, RunAttempt: 2, HeadSHA: testSHA, Status: "completed", Conclusion: "success", RunStartedAt: "2026-12-28T10:00:00Z"}, valid, ErrInvalidMetadata},
		{"invalid head sha", func() Metadata { value := metadata; value.HeadSHA = "abc"; return value }(), valid, ErrInvalidMetadata},
		{"missing status", func() Metadata { value := metadata; value.Status = ""; return value }(), valid, ErrInvalidMetadata},
		{"invalid start", func() Metadata { value := metadata; value.RunStartedAt = "yesterday"; return value }(), valid, ErrInvalidMetadata},
		{"run id mismatch", func() Metadata { value := metadata; value.ID = 901; return value }(), valid, ErrProvenanceMismatch},
		{"repository mismatch", func() Metadata {
			value := metadata
			value.Repository = &Repository{FullName: "other/repo"}
			return value
		}(), valid, ErrProvenanceMismatch},
		{"attempt mismatch", func() Metadata { value := metadata; value.RunAttempt = 1; return value }(), valid, ErrProvenanceMismatch},
		{"head mismatch", func() Metadata { value := metadata; value.HeadSHA = testOtherSH; return value }(), valid, ErrProvenanceMismatch},
		{"baseline incomplete", func() Metadata { value := metadata; value.Status = "in_progress"; return value }(), valid, ErrAttemptNotSuccessful},
		{"collection incomplete", func() Metadata { value := metadata; value.Status = "in_progress"; return value }(), Request{Repository: testRepo, RunID: 900, Attempt: 2}, ErrAttemptNotSuccessful},
		{"baseline failed", func() Metadata { value := metadata; value.Conclusion = "failure"; return value }(), valid, ErrAttemptNotSuccessful},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			err := Validate(test.metadata, test.request)
			if !errors.Is(err, test.want) {
				t.Fatalf("expected %v, got %v", test.want, err)
			}
		})
	}
}

func TestResolveLatestAndHistoricalAttemptWindows(t *testing.T) {
	latest := metadataJSON(900, 2, testSHA, "2026-12-28T10:00:00Z", "completed", "success")
	attemptOne := metadataJSON(900, 1, testSHA, "2026-12-28T09:00:00Z", "completed", "success")
	fake := newFakeRunner(map[int]string{1: attemptOne, 2: latest}, latest)

	latestSnapshot, err := Resolve(context.Background(), fake.run, Request{Repository: testRepo, RunID: 900})
	if err != nil {
		t.Fatal(err)
	}
	if latestSnapshot.Target.RunAttempt != 2 || latestSnapshot.Window.End != nil ||
		latestSnapshot.Next != nil || len(latestSnapshot.TargetRaw) == 0 {
		t.Fatalf("latest snapshot = %+v", latestSnapshot)
	}

	fake.calls = nil
	historical, err := Resolve(context.Background(), fake.run, Request{Repository: testRepo, RunID: 900, Attempt: 1, RequireSuccess: true})
	if err != nil {
		t.Fatal(err)
	}
	if historical.Target.RunAttempt != 1 || historical.Window.End == nil ||
		!historical.Window.End.Equal(time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)) ||
		historical.Next == nil || historical.Next.RunAttempt != 2 {
		t.Fatalf("historical snapshot = %+v", historical)
	}
	if len(fake.calls) != 3 {
		t.Fatalf("calls = %v", fake.calls)
	}
}

func TestResolveRejectsInvalidMetadataAndBoundaries(t *testing.T) {
	latest := metadataJSON(900, 2, testSHA, "2026-12-28T10:00:00Z", "completed", "success")
	attemptOne := metadataJSON(900, 1, testSHA, "2026-12-28T09:00:00Z", "completed", "success")
	cases := []struct {
		name      string
		responses map[string]string
		errors    map[string]error
		request   Request
		want      error
	}{
		{
			name:    "invalid request",
			request: Request{Repository: "", RunID: 900},
			want:    ErrInvalidMetadata,
		},
		{
			name: "malformed latest",
			responses: map[string]string{
				"repos/acme/widgets/actions/runs/900": "not-json",
			},
			request: Request{Repository: testRepo, RunID: 900},
			want:    ErrInvalidMetadata,
		},
		{
			name: "latest missing repository",
			responses: map[string]string{
				"repos/acme/widgets/actions/runs/900": `{"id":900,"run_attempt":2,"head_sha":"` + testSHA + `","status":"completed","conclusion":"success","run_started_at":"2026-12-28T10:00:00Z"}`,
			},
			request: Request{Repository: testRepo, RunID: 900},
			want:    ErrInvalidMetadata,
		},
		{
			name: "latest run mismatch",
			responses: map[string]string{
				"repos/acme/widgets/actions/runs/900": metadataJSON(901, 2, testSHA, "2026-12-28T10:00:00Z", "completed", "success"),
			},
			request: Request{Repository: testRepo, RunID: 900},
			want:    ErrProvenanceMismatch,
		},
		{
			name:      "requested attempt exceeds latest",
			responses: map[string]string{"repos/acme/widgets/actions/runs/900": latest},
			request:   Request{Repository: testRepo, RunID: 900, Attempt: 3},
			want:      ErrProvenanceMismatch,
		},
		{
			name: "failed target rejected for baseline",
			responses: map[string]string{
				"repos/acme/widgets/actions/runs/900":            latest,
				"repos/acme/widgets/actions/runs/900/attempts/2": metadataJSON(900, 2, testSHA, "2026-12-28T10:00:00Z", "completed", "failure"),
			},
			request: Request{Repository: testRepo, RunID: 900, Attempt: 2, RequireSuccess: true},
			want:    ErrAttemptNotSuccessful,
		},
		{
			name: "next attempt missing timestamp",
			responses: map[string]string{
				"repos/acme/widgets/actions/runs/900":            latest,
				"repos/acme/widgets/actions/runs/900/attempts/1": attemptOne,
				"repos/acme/widgets/actions/runs/900/attempts/2": `{"id":900,"run_attempt":2,"head_sha":"` + testSHA + `","status":"completed","conclusion":"success","run_started_at":"","repository":{"full_name":"` + testRepo + `"}}`,
			},
			request: Request{Repository: testRepo, RunID: 900, Attempt: 1},
			want:    ErrInvalidMetadata,
		},
		{
			name: "ambiguous equal boundary",
			responses: map[string]string{
				"repos/acme/widgets/actions/runs/900":            latest,
				"repos/acme/widgets/actions/runs/900/attempts/1": attemptOne,
				"repos/acme/widgets/actions/runs/900/attempts/2": metadataJSON(900, 2, testSHA, "2026-12-28T09:00:00Z", "completed", "success"),
			},
			request: Request{Repository: testRepo, RunID: 900, Attempt: 1},
			want:    ErrAmbiguousBoundary,
		},
		{
			name: "ambiguous reversed boundary",
			responses: map[string]string{
				"repos/acme/widgets/actions/runs/900":            latest,
				"repos/acme/widgets/actions/runs/900/attempts/1": attemptOne,
				"repos/acme/widgets/actions/runs/900/attempts/2": metadataJSON(900, 2, testSHA, "2026-12-28T08:00:00Z", "completed", "success"),
			},
			request: Request{Repository: testRepo, RunID: 900, Attempt: 1},
			want:    ErrAmbiguousBoundary,
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			fake := &fakeRunner{responses: test.responses, errors: test.errors}
			_, err := Resolve(context.Background(), fake.run, test.request)
			if !errors.Is(err, test.want) {
				t.Fatalf("expected %v, got %v", test.want, err)
			}
		})
	}
}

func TestSnapshotRevalidateDetectsConcurrentChanges(t *testing.T) {
	latest := metadataJSON(900, 2, testSHA, "2026-12-28T10:00:00Z", "completed", "success")
	attemptTwo := metadataJSON(900, 2, testSHA, "2026-12-28T10:00:00Z", "completed", "success")
	fake := newFakeRunner(map[int]string{2: attemptTwo}, latest)
	snapshot, err := Resolve(context.Background(), fake.run, Request{Repository: testRepo, RunID: 900, Attempt: 2, RequireSuccess: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := snapshot.Revalidate(context.Background(), fake.run); err != nil {
		t.Fatalf("unchanged revalidation failed: %v", err)
	}

	rerun := snapshot
	fake.responses["repos/acme/widgets/actions/runs/900"] = metadataJSON(900, 3, testSHA, "2026-12-28T11:00:00Z", "completed", "success")
	fake.responses["repos/acme/widgets/actions/runs/900/attempts/3"] = metadataJSON(900, 3, testSHA, "2026-12-28T11:00:00Z", "completed", "success")
	if err := rerun.Revalidate(context.Background(), fake.run); !errors.Is(err, ErrAttemptChanged) {
		t.Fatalf("expected attempt changed error, got %v", err)
	}

	changedTarget := snapshot
	fake.responses["repos/acme/widgets/actions/runs/900"] = latest
	delete(fake.responses, "repos/acme/widgets/actions/runs/900/attempts/3")
	fake.responses["repos/acme/widgets/actions/runs/900/attempts/2"] = metadataJSON(900, 2, testOtherSH, "2026-12-28T10:00:00Z", "completed", "success")
	if err := changedTarget.Revalidate(context.Background(), fake.run); !errors.Is(err, ErrAttemptChanged) {
		t.Fatalf("expected changed head error, got %v", err)
	}

	missing := &fakeRunner{responses: map[string]string{"repos/acme/widgets/actions/runs/900": latest}, errors: map[string]error{
		"repos/acme/widgets/actions/runs/900/attempts/2": errors.New("network"),
	}}
	if err := snapshot.Revalidate(context.Background(), missing.run); err == nil || errors.Is(err, ErrAttemptChanged) {
		t.Fatalf("expected query error without false change classification, got %v", err)
	}
}

func TestWindowContainsAndEquality(t *testing.T) {
	start := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	window := Window{Start: start, End: &end}
	if window.Contains(start.Add(-time.Second)) || !window.Contains(start) ||
		!window.Contains(end.Add(-time.Second)) || window.Contains(end) {
		t.Fatal("unexpected window membership")
	}
	open := Window{Start: start}
	if !open.Contains(start.Add(24 * time.Hour)) {
		t.Fatal("open window should include later timestamps")
	}
	if !window.Equal(Window{Start: start, End: &end}) || window.Equal(open) || open.Equal(Window{Start: start.Add(time.Second)}) {
		t.Fatal("unexpected window equality")
	}
}
