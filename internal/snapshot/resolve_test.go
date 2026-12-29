package snapshot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

type fakeGitHub struct {
	runs        map[string]string
	attempts    map[string]string
	artifacts   map[string]string
	calls       []string
	artifactErr error
}

func (fake *fakeGitHub) runner(ctx context.Context, args ...string) ([]byte, error) {
	_ = ctx
	fake.calls = append(fake.calls, strings.Join(args, " "))
	if len(args) < 2 || args[0] != "api" {
		return nil, fmt.Errorf("unexpected gh args: %v", args)
	}
	endpoint := args[1]
	if strings.Contains(endpoint, "/actions/workflows/") {
		if strings.Contains(endpoint, "page=1") {
			return []byte(fake.runs["page1"]), nil
		}
		if strings.Contains(endpoint, "page=2") {
			if body, ok := fake.runs["page2"]; ok {
				return []byte(body), nil
			}
			return []byte(`{"total_count":0,"workflow_runs":[]}`), nil
		}
		return []byte(`{"total_count":0,"workflow_runs":[]}`), nil
	}
	if strings.Contains(endpoint, "/attempts/") {
		parts := strings.Split(strings.TrimPrefix(endpoint, "/"), "/")
		_ = parts
		key := endpoint[strings.LastIndex(endpoint, "/attempts/")+len("/attempts/"):]
		runPart := endpoint[strings.LastIndex(endpoint, "/runs/")+len("/runs/"):]
		runPart = runPart[:strings.Index(runPart, "/attempts/")]
		key = runPart + ":" + key
		if body, ok := fake.attempts[key]; ok {
			return []byte(body), nil
		}
		return nil, fmt.Errorf("unexpected attempt %s", endpoint)
	}
	if strings.Contains(endpoint, "/artifacts") {
		if fake.artifactErr != nil {
			return nil, fake.artifactErr
		}
		runPart := endpoint[strings.LastIndex(endpoint, "/runs/")+len("/runs/"):]
		runPart = runPart[:strings.Index(runPart, "/artifacts")]
		if strings.Contains(endpoint, "page=2") {
			return []byte(`{"total_count":2,"artifacts":[]}`), nil
		}
		if body, ok := fake.artifacts[runPart]; ok {
			return []byte(body), nil
		}
		return []byte(`{"total_count":0,"artifacts":[]}`), nil
	}
	return nil, fmt.Errorf("unexpected endpoint %s", endpoint)
}

func trustedRunJSON(id int64, attempt int, event, conclusion, branch, path, created string) map[string]any {
	return map[string]any{
		"id": id, "run_attempt": attempt, "event": event, "conclusion": conclusion,
		"head_branch": branch, "path": path, "created_at": created,
		"repository":      map[string]any{"full_name": "org/repo"},
		"head_repository": map[string]any{"full_name": "org/repo"},
		"pull_requests":   []any{},
	}
}

func trustedAttemptJSON(id int64, attempt int, event, conclusion, branch, path, started string) map[string]any {
	return map[string]any{
		"id": id, "run_attempt": attempt, "event": event, "status": "completed", "conclusion": conclusion,
		"head_branch": branch, "path": path, "run_started_at": started,
		"repository":      map[string]any{"full_name": "org/repo"},
		"head_repository": map[string]any{"full_name": "org/repo"},
	}
}

func writeJSON(t *testing.T, target string, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestResolveFindsLatestTrustedAttemptArtifactAndHandlesExpiredFallback(t *testing.T) {
	runs := map[string]any{"total_count": 4, "workflow_runs": []any{
		trustedRunJSON(15, 2, "push", "success", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z"),
		trustedRunJSON(14, 1, "pull_request", "success", "main", ".github/workflows/report.yml", "2026-12-29T09:00:00Z"),
		trustedRunJSON(13, 1, "push", "failure", "main", ".github/workflows/report.yml", "2026-12-29T08:00:00Z"),
		trustedRunJSON(12, 1, "push", "success", "feature", ".github/workflows/report.yml", "2026-12-29T07:00:00Z"),
	}}
	fake := &fakeGitHub{
		runs: map[string]string{"page1": writeJSON(t, "", runs)},
		attempts: map[string]string{
			"15:2": writeJSON(t, "", trustedAttemptJSON(15, 2, "push", "success", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z")),
		},
		artifacts: map[string]string{
			"15": writeJSON(t, "", map[string]any{"total_count": 1, "artifacts": []any{
				map[string]any{"id": 150, "name": "snapshot", "expired": false, "created_at": "2026-12-29T10:05:00Z"},
			}}),
		},
	}
	selection, err := Resolve(context.Background(), Options{
		Repository: "org/repo", CurrentRunID: 99, ArtifactName: "snapshot",
		WorkflowPath: ".github/workflows/report.yml", Branch: "main", Runner: fake.runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if selection.Status != StatusFound || selection.RunID != 15 || selection.Attempt != 2 || selection.ArtifactID != 150 ||
		selection.Reason != ReasonFound || selection.CreatedAt != "2026-12-29T10:05:00Z" {
		t.Fatalf("selection = %+v", selection)
	}

	// Expired newest artifact falls back to an older trusted run if available.
	older := map[string]any{"total_count": 2, "workflow_runs": []any{
		trustedRunJSON(20, 1, "workflow_run", "success", "main", ".github/workflows/report.yml", "2026-12-29T12:00:00Z"),
		trustedRunJSON(19, 1, "schedule", "success", "main", ".github/workflows/report.yml", "2026-12-29T11:00:00Z"),
	}}
	fallback := &fakeGitHub{
		runs: map[string]string{"page1": writeJSON(t, "", older)},
		attempts: map[string]string{
			"20:1": writeJSON(t, "", trustedAttemptJSON(20, 1, "workflow_run", "success", "main", ".github/workflows/report.yml", "2026-12-29T12:00:00Z")),
			"19:1": writeJSON(t, "", trustedAttemptJSON(19, 1, "schedule", "success", "main", ".github/workflows/report.yml", "2026-12-29T11:00:00Z")),
		},
		artifacts: map[string]string{
			"20": writeJSON(t, "", map[string]any{"total_count": 1, "artifacts": []any{
				map[string]any{"id": 200, "name": "snapshot", "expired": true, "created_at": "2026-12-29T12:05:00Z"},
			}}),
			"19": writeJSON(t, "", map[string]any{"total_count": 1, "artifacts": []any{
				map[string]any{"id": 190, "name": "snapshot", "expired": false, "created_at": "2026-12-29T11:05:00Z"},
			}}),
		},
	}
	selection, err = Resolve(context.Background(), Options{
		Repository: "org/repo", CurrentRunID: 99, ArtifactName: "snapshot",
		WorkflowPath: ".github/workflows/report.yml", Branch: "main", Runner: fallback.runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if selection.Status != StatusFound || selection.RunID != 19 {
		t.Fatalf("fallback selection = %+v", selection)
	}

	// Only expired -> none/expired-snapshot, never unverified older fallback.
	fake.artifacts["15"] = writeJSON(t, "", map[string]any{"total_count": 1, "artifacts": []any{
		map[string]any{"id": 150, "name": "snapshot", "expired": true, "created_at": "2026-12-29T10:05:00Z"},
	}})
	selection, err = Resolve(context.Background(), Options{
		Repository: "org/repo", CurrentRunID: 99, ArtifactName: "snapshot",
		WorkflowPath: ".github/workflows/report.yml", Branch: "main", Runner: fake.runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if selection.Status != StatusNone || selection.Reason != ReasonExpired {
		t.Fatalf("expired selection = %+v", selection)
	}
}

func TestResolveRejectsAmbiguousUntrustedAndIncompleteEvidence(t *testing.T) {
	runs := map[string]any{"total_count": 1, "workflow_runs": []any{
		trustedRunJSON(30, 1, "push", "success", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z"),
	}}
	fake := &fakeGitHub{
		runs: map[string]string{"page1": writeJSON(t, "", runs)},
		attempts: map[string]string{
			"30:1": writeJSON(t, "", trustedAttemptJSON(30, 1, "push", "success", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z")),
		},
		artifacts: map[string]string{
			"30": writeJSON(t, "", map[string]any{"total_count": 2, "artifacts": []any{
				map[string]any{"id": 301, "name": "snapshot", "expired": false, "created_at": "2026-12-29T10:05:00Z"},
				map[string]any{"id": 302, "name": "snapshot", "expired": false, "created_at": "2026-12-29T10:06:00Z"},
			}}),
		},
	}
	opts := Options{Repository: "org/repo", CurrentRunID: 99, ArtifactName: "snapshot", WorkflowPath: ".github/workflows/report.yml", Branch: "main", Runner: fake.runner}
	if _, err := Resolve(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "multiple non-expired") {
		t.Fatalf("expected ambiguous artifact failure, got %v", err)
	}

	// Artifact created before attempt start is ignored, producing none.
	fake.artifacts["30"] = writeJSON(t, "", map[string]any{"total_count": 1, "artifacts": []any{
		map[string]any{"id": 301, "name": "snapshot", "expired": false, "created_at": "2026-12-29T09:59:00Z"},
	}})
	selection, err := Resolve(context.Background(), opts)
	if err != nil || selection.Status != StatusNone || selection.Reason != ReasonNoSnapshot {
		t.Fatalf("pre-attempt artifact should be ignored: %+v err=%v", selection, err)
	}

	// Incomplete enumeration fails closed.
	fake.artifacts["30"] = writeJSON(t, "", map[string]any{"total_count": 2, "artifacts": []any{
		map[string]any{"id": 301, "name": "snapshot", "expired": false, "created_at": "2026-12-29T10:05:00Z"},
	}})
	if _, err := Resolve(context.Background(), opts); err == nil {
		t.Fatal("incomplete artifact enumeration should fail")
	}

	// API artifacts failure fails closed.
	fake.artifactErr = errors.New("HTTP 500")
	if _, err := Resolve(context.Background(), opts); err == nil {
		t.Fatal("artifact API failure should fail")
	}

	// Nontrusted attempt metadata (failed conclusion / wrong path / fork repo) fails closed.
	fake.artifactErr = nil
	fake.attempts["30:1"] = writeJSON(t, "", map[string]any{
		"id": 30, "run_attempt": 1, "event": "push", "status": "completed", "conclusion": "failure",
		"head_branch": "main", "path": ".github/workflows/report.yml", "run_started_at": "2026-12-29T10:00:00Z",
		"repository": map[string]any{"full_name": "org/repo"}, "head_repository": map[string]any{"full_name": "org/repo"},
	})
	if _, err := Resolve(context.Background(), opts); err == nil {
		t.Fatal("untrusted attempt metadata should fail closed")
	}
}

func TestResolveRejectsUntrustedRunsAndReadFailures(t *testing.T) {
	runs := map[string]any{"total_count": 3, "workflow_runs": []any{
		func() map[string]any {
			run := trustedRunJSON(40, 1, "push", "success", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z")
			run["pull_requests"] = []any{map[string]any{"number": 4}}
			return run
		}(),
		trustedRunJSON(41, 1, "push", "success", "main", ".github/workflows/other.yml", "2026-12-29T09:00:00Z"),
		func() map[string]any {
			run := trustedRunJSON(42, 1, "push", "success", "main", ".github/workflows/report.yml", "2026-12-29T08:00:00Z")
			run["head_repository"] = map[string]any{"full_name": "fork/repo"}
			return run
		}(),
	}}
	fake := &fakeGitHub{runs: map[string]string{"page1": writeJSON(t, "", runs)}}
	selection, err := Resolve(context.Background(), Options{
		Repository: "org/repo", CurrentRunID: 1, ArtifactName: "snapshot",
		WorkflowPath: ".github/workflows/report.yml", Branch: "main", Runner: fake.runner,
	})
	if err != nil || selection.Status != StatusNone || selection.Reason != ReasonNoSnapshot {
		t.Fatalf("untrusted runs should be ignored: %+v err=%v", selection, err)
	}

	fake.runs["page1"] = writeJSON(t, "", map[string]any{"total_count": 1, "workflow_runs": []any{
		trustedRunJSON(43, 1, "push", "success", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z"),
	}})
	fake.attempts = nil
	if _, err := Resolve(context.Background(), Options{
		Repository: "org/repo", CurrentRunID: 1, ArtifactName: "snapshot",
		WorkflowPath: ".github/workflows/report.yml", Branch: "main", Runner: fake.runner,
	}); err == nil {
		t.Fatal("missing attempt metadata should fail closed")
	}

	dupRuns := make([]any, 50)
	for i := range dupRuns {
		dupRuns[i] = trustedRunJSON(int64(1000+i), 1, "push", "success", "main", ".github/workflows/other.yml", "2026-12-29T10:00:00Z")
	}
	duplicate := &fakeGitHub{runs: map[string]string{
		"page1": writeJSON(t, "", map[string]any{"total_count": 51, "workflow_runs": dupRuns}),
		"page2": writeJSON(t, "", map[string]any{"total_count": 51, "workflow_runs": []any{dupRuns[0]}}),
	}}
	if _, err := Resolve(context.Background(), Options{
		Repository: "org/repo", CurrentRunID: 1, ArtifactName: "snapshot",
		WorkflowPath: ".github/workflows/report.yml", Branch: "main", Runner: duplicate.runner, MaxPages: 2,
	}); err == nil || !strings.Contains(err.Error(), "duplicate workflow run") {
		t.Fatalf("duplicate run page should fail: %v", err)
	}
	badJSON := &fakeGitHub{runs: map[string]string{"page1": "not json"}}
	if _, err := Resolve(context.Background(), Options{
		Repository: "org/repo", CurrentRunID: 1, ArtifactName: "snapshot",
		WorkflowPath: ".github/workflows/report.yml", Branch: "main", Runner: badJSON.runner,
	}); err == nil {
		t.Fatal("malformed runs page should fail")
	}
	fake.attempts = map[string]string{"43:1": writeJSON(t, "", trustedAttemptJSON(99, 1, "push", "success", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z"))}
	if _, err := Resolve(context.Background(), Options{
		Repository: "org/repo", CurrentRunID: 1, ArtifactName: "snapshot",
		WorkflowPath: ".github/workflows/report.yml", Branch: "main", Runner: fake.runner,
	}); err == nil {
		t.Fatal("attempt mismatch should fail")
	}
	fake.attempts = map[string]string{"43:1": "not json"}
	if _, err := Resolve(context.Background(), Options{
		Repository: "org/repo", CurrentRunID: 1, ArtifactName: "snapshot",
		WorkflowPath: ".github/workflows/report.yml", Branch: "main", Runner: fake.runner,
	}); err == nil {
		t.Fatal("malformed attempt metadata should fail")
	}
	fake.attempts = map[string]string{"43:1": writeJSON(t, "", trustedAttemptJSON(43, 1, "pull_request", "success", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z"))}
	if _, err := Resolve(context.Background(), Options{
		Repository: "org/repo", CurrentRunID: 1, ArtifactName: "snapshot",
		WorkflowPath: ".github/workflows/report.yml", Branch: "main", Runner: fake.runner,
	}); err == nil {
		t.Fatal("unsupported attempt event should fail")
	}
	fake.attempts = map[string]string{"43:1": writeJSON(t, "", map[string]any{"id": 43, "run_attempt": 1, "event": "push", "status": "completed", "conclusion": "success",
		"head_branch": "main", "path": ".github/workflows/report.yml", "run_started_at": "bad-time",
		"repository": map[string]any{"full_name": "org/repo"}, "head_repository": map[string]any{"full_name": "org/repo"}})}
	if _, err := Resolve(context.Background(), Options{
		Repository: "org/repo", CurrentRunID: 1, ArtifactName: "snapshot",
		WorkflowPath: ".github/workflows/report.yml", Branch: "main", Runner: fake.runner,
	}); err == nil || !strings.Contains(err.Error(), "run_started_at") {
		t.Fatalf("invalid attempt timestamp should fail: %v", err)
	}
	fake.attempts = map[string]string{"43:1": writeJSON(t, "", trustedAttemptJSON(43, 1, "push", "success", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z"))}
	fake.artifacts = map[string]string{"43": writeJSON(t, "", map[string]any{"total_count": 1, "artifacts": []any{
		map[string]any{"id": 0, "name": "snapshot", "expired": false, "created_at": "2026-12-29T10:05:00Z"},
	}})}
	if _, err := Resolve(context.Background(), Options{
		Repository: "org/repo", CurrentRunID: 1, ArtifactName: "snapshot",
		WorkflowPath: ".github/workflows/report.yml", Branch: "main", Runner: fake.runner,
	}); err == nil {
		t.Fatal("invalid artifact id should fail")
	}
	fake.artifacts["43"] = writeJSON(t, "", map[string]any{"total_count": 1, "artifacts": []any{
		map[string]any{"id": 431, "name": "snapshot", "expired": false, "created_at": "bad-time"},
	}})
	if _, err := Resolve(context.Background(), Options{
		Repository: "org/repo", CurrentRunID: 1, ArtifactName: "snapshot",
		WorkflowPath: ".github/workflows/report.yml", Branch: "main", Runner: fake.runner,
	}); err == nil {
		t.Fatal("invalid artifact timestamp should fail")
	}
}

func TestResolveValidationAndPaginationBounds(t *testing.T) {
	base := Options{Repository: "org/repo", CurrentRunID: 1, ArtifactName: "snapshot", WorkflowPath: ".github/workflows/report.yml", Branch: "main", Runner: (&fakeGitHub{}).runner}
	for name, mutate := range map[string]func(*Options){
		"repository":    func(o *Options) { o.Repository = "bad repo" },
		"current run":   func(o *Options) { o.CurrentRunID = 0 },
		"artifact":      func(o *Options) { o.ArtifactName = "bad name" },
		"workflow path": func(o *Options) { o.WorkflowPath = "../workflow.yml" },
		"branch":        func(o *Options) { o.Branch = "bad..branch" },
		"pages":         func(o *Options) { o.MaxPages = 11 },
	} {
		t.Run(name, func(t *testing.T) {
			opts := base
			mutate(&opts)
			if _, err := Resolve(context.Background(), opts); err == nil {
				t.Fatal("expected validation failure")
			}
		})
	}
	// Bounded pagination across two pages finds an older artifact.
	page1 := make([]any, 50)
	for i := range page1 {
		page1[i] = trustedRunJSON(int64(1000+i), 1, "push", "success", "main", ".github/workflows/other.yml", "2026-12-29T10:00:00Z")
	}
	fake := &fakeGitHub{
		runs: map[string]string{
			"page1": writeJSON(t, "", map[string]any{"total_count": 51, "workflow_runs": page1}),
			"page2": writeJSON(t, "", map[string]any{"total_count": 51, "workflow_runs": []any{
				trustedRunJSON(900, 1, "push", "success", "main", ".github/workflows/report.yml", "2026-12-28T10:00:00Z"),
			}}),
		},
		attempts: map[string]string{
			"900:1": writeJSON(t, "", trustedAttemptJSON(900, 1, "push", "success", "main", ".github/workflows/report.yml", "2026-12-28T10:00:00Z")),
		},
		artifacts: map[string]string{
			"900": writeJSON(t, "", map[string]any{"total_count": 1, "artifacts": []any{
				map[string]any{"id": 9001, "name": "snapshot", "expired": false, "created_at": "2026-12-28T10:05:00Z"},
			}}),
		},
	}
	selection, err := Resolve(context.Background(), Options{
		Repository: "org/repo", CurrentRunID: 1, ArtifactName: "snapshot",
		WorkflowPath: ".github/workflows/report.yml", Branch: "main", Runner: fake.runner, MaxPages: 2,
	})
	if err != nil || selection.Status != StatusFound || selection.RunID != 900 {
		t.Fatalf("pagination selection = %+v err=%v", selection, err)
	}
}
