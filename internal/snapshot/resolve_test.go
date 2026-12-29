package snapshot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const (
	testRepo = "org/repo"
	testSHA  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	testSHA2 = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

var (
	runPathPattern       = regexp.MustCompile(`^repos/org/repo/actions/runs/([0-9]+)$`)
	attemptPathPattern   = regexp.MustCompile(`^repos/org/repo/actions/runs/([0-9]+)/attempts/([0-9]+)$`)
	jobsPathPattern      = regexp.MustCompile(`^repos/org/repo/actions/runs/([0-9]+)/attempts/([0-9]+)/jobs$`)
	artifactsPathPattern = regexp.MustCompile(`^repos/org/repo/actions/runs/([0-9]+)/artifacts$`)
)

type fakeGitHub struct {
	runs        map[string]string
	runsByID    map[string]string
	attempts    map[string]string
	artifacts   map[string]string
	jobs        map[string]string
	artifactErr error
	jobErr      error
	runErr      error
	calls       []string
}

func (fake *fakeGitHub) runner(ctx context.Context, args ...string) ([]byte, error) {
	_ = ctx
	fake.calls = append(fake.calls, strings.Join(args, " "))
	if len(args) < 2 || args[0] != "api" {
		return nil, fmt.Errorf("unexpected gh args: %v", args)
	}
	parsed, err := url.Parse("https://api.test/" + args[1])
	if err != nil {
		return nil, err
	}
	endpoint := strings.TrimPrefix(parsed.Path, "/")
	query := parsed.Query()
	page := 1
	if raw := query.Get("page"); raw != "" {
		page, _ = strconv.Atoi(raw)
	}
	if strings.Contains(endpoint, "/actions/workflows/") {
		if body, ok := fake.runs[strconv.Itoa(page)]; ok {
			return []byte(body), nil
		}
		return []byte(`{"total_count":0,"workflow_runs":[]}`), nil
	}
	if matches := jobsPathPattern.FindStringSubmatch(endpoint); matches != nil {
		if fake.jobErr != nil {
			return nil, fake.jobErr
		}
		return fake.pageResponse(fake.jobs, matches[1]+":"+matches[2], page, "jobs")
	}
	if matches := attemptPathPattern.FindStringSubmatch(endpoint); matches != nil {
		key := matches[1] + ":" + matches[2]
		if body, ok := fake.attempts[key]; ok {
			return []byte(body), nil
		}
		return nil, fmt.Errorf("unexpected attempt %s", endpoint)
	}
	if matches := artifactsPathPattern.FindStringSubmatch(endpoint); matches != nil {
		if fake.artifactErr != nil {
			return nil, fake.artifactErr
		}
		return fake.pageResponse(fake.artifacts, matches[1], page, "artifacts")
	}
	if matches := runPathPattern.FindStringSubmatch(endpoint); matches != nil {
		if fake.runErr != nil {
			return nil, fake.runErr
		}
		if body, ok := fake.runsByID[matches[1]]; ok {
			return []byte(body), nil
		}
		return nil, fmt.Errorf("unexpected run %s", endpoint)
	}
	return nil, fmt.Errorf("unexpected endpoint %s", endpoint)
}

func (fake *fakeGitHub) pageResponse(items map[string]string, key string, page int, field string) ([]byte, error) {
	if page > 1 {
		body := items[fmt.Sprintf("%s:page%d", key, page)]
		if body == "" {
			total := 0
			if first, ok := items[key]; ok {
				var decoded map[string]any
				if json.Unmarshal([]byte(first), &decoded) == nil {
					if value, ok := decoded["total_count"].(float64); ok {
						total = int(value)
					}
				}
			}
			return []byte(fmt.Sprintf(`{"total_count":%d,"%s":[]}`, total, field)), nil
		}
		return []byte(body), nil
	}
	body := items[key]
	if body == "" {
		return []byte(fmt.Sprintf(`{"total_count":0,"%s":[]}`, field)), nil
	}
	return []byte(body), nil
}

func encodeTestJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func trustedRunJSON(id int64, attempt int, event, conclusion, branch, path, created string) map[string]any {
	return map[string]any{
		"id": id, "run_attempt": attempt, "event": event, "conclusion": conclusion,
		"head_branch": branch, "head_sha": testSHA, "path": path, "created_at": created,
		"repository":      map[string]any{"full_name": testRepo},
		"head_repository": map[string]any{"full_name": testRepo},
		"pull_requests":   []any{},
	}
}

func trustedAttemptJSON(id int64, attempt int, event, conclusion, branch, path, started string) map[string]any {
	return map[string]any{
		"id": id, "run_attempt": attempt, "event": event, "status": "completed", "conclusion": conclusion,
		"head_branch": branch, "head_sha": testSHA, "path": path, "run_started_at": started,
		"repository":      map[string]any{"full_name": testRepo},
		"head_repository": map[string]any{"full_name": testRepo},
		"pull_requests":   []any{},
	}
}

func artifactMap(id int64, name string, expired bool, created string, runID int64) map[string]any {
	return map[string]any{
		"id": id, "name": name, "expired": expired, "created_at": created,
		"workflow_run": map[string]any{
			"id": runID, "head_sha": testSHA, "head_branch": "main",
			"repository_id": 1, "head_repository_id": 1,
		},
	}
}

func jobMap(id, runID int64, attempt int, name, started, completed string) map[string]any {
	return map[string]any{
		"id": id, "run_id": runID, "run_attempt": attempt, "head_sha": testSHA,
		"name": name, "status": "completed", "conclusion": "success",
		"started_at": started, "completed_at": completed,
	}
}

func artifactsBody(t *testing.T, items ...map[string]any) string {
	t.Helper()
	return encodeTestJSON(t, map[string]any{"total_count": len(items), "artifacts": items})
}

func jobsBody(t *testing.T, items ...map[string]any) string {
	t.Helper()
	return encodeTestJSON(t, map[string]any{"total_count": len(items), "jobs": items})
}

func foundFixture(t *testing.T) *fakeGitHub {
	t.Helper()
	run := trustedRunJSON(15, 2, "push", "success", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z")
	return &fakeGitHub{
		runs:     map[string]string{"1": encodeTestJSON(t, map[string]any{"total_count": 1, "workflow_runs": []any{run}})},
		runsByID: map[string]string{"15": encodeTestJSON(t, run)},
		attempts: map[string]string{
			"15:2": encodeTestJSON(t, trustedAttemptJSON(15, 2, "push", "success", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z")),
		},
		artifacts: map[string]string{
			"15": artifactsBody(t, artifactMap(150, "snapshot", false, "2026-12-29T10:05:00Z", 15)),
		},
		jobs: map[string]string{
			"15:2": jobsBody(t, jobMap(1501, 15, 2, "report-minimal / report", "2026-12-29T10:02:00Z", "2026-12-29T10:06:00Z")),
		},
	}
}

func baseOptions(fake *fakeGitHub) Options {
	return Options{
		Repository: testRepo, CurrentRunID: 99, ArtifactName: "snapshot",
		WorkflowPath: ".github/workflows/report.yml", Branch: "main", Runner: fake.runner,
	}
}

func TestResolveFindsLatestTrustedAttemptArtifactAndHandlesExpiredFallback(t *testing.T) {
	fake := foundFixture(t)
	selection, err := Resolve(context.Background(), baseOptions(fake))
	if err != nil {
		t.Fatal(err)
	}
	if selection.Status != StatusFound || selection.RunID != 15 || selection.Attempt != 2 ||
		selection.ArtifactID != 150 || selection.Reason != ReasonFound ||
		selection.CreatedAt != "2026-12-29T10:05:00Z" || selection.HeadSHA != testSHA ||
		selection.PublicationJob != "report-minimal / report" || selection.PublicationJobID != 1501 ||
		selection.PublicationStartedAt != "2026-12-29T10:02:00Z" ||
		selection.PublicationCompletedAt != "2026-12-29T10:06:00Z" {
		t.Fatalf("selection = %+v", selection)
	}

	// Expired newest artifact falls back to an older trusted run if available.
	older := map[string]any{"total_count": 2, "workflow_runs": []any{
		trustedRunJSON(20, 1, "workflow_run", "success", "main", ".github/workflows/report.yml", "2026-12-29T12:00:00Z"),
		trustedRunJSON(19, 1, "schedule", "success", "main", ".github/workflows/report.yml", "2026-12-29T11:00:00Z"),
	}}
	run20 := trustedRunJSON(20, 1, "workflow_run", "success", "main", ".github/workflows/report.yml", "2026-12-29T12:00:00Z")
	run19 := trustedRunJSON(19, 1, "schedule", "success", "main", ".github/workflows/report.yml", "2026-12-29T11:00:00Z")
	fallback := &fakeGitHub{
		runs:     map[string]string{"1": encodeTestJSON(t, older)},
		runsByID: map[string]string{"20": encodeTestJSON(t, run20), "19": encodeTestJSON(t, run19)},
		attempts: map[string]string{
			"20:1": encodeTestJSON(t, trustedAttemptJSON(20, 1, "workflow_run", "success", "main", ".github/workflows/report.yml", "2026-12-29T12:00:00Z")),
			"19:1": encodeTestJSON(t, trustedAttemptJSON(19, 1, "schedule", "success", "main", ".github/workflows/report.yml", "2026-12-29T11:00:00Z")),
		},
		artifacts: map[string]string{
			"20": artifactsBody(t, artifactMap(200, "snapshot", true, "2026-12-29T12:05:00Z", 20)),
			"19": artifactsBody(t, artifactMap(190, "snapshot", false, "2026-12-29T11:05:00Z", 19)),
		},
		jobs: map[string]string{
			"19:1": jobsBody(t, jobMap(1901, 19, 1, "report", "2026-12-29T11:02:00Z", "2026-12-29T11:06:00Z")),
		},
	}
	selection, err = Resolve(context.Background(), baseOptions(fallback))
	if err != nil {
		t.Fatal(err)
	}
	if selection.Status != StatusFound || selection.RunID != 19 || selection.PublicationJob != "report" {
		t.Fatalf("fallback selection = %+v", selection)
	}

	// Only expired -> none/expired-snapshot, never unverified older fallback.
	fake.artifacts["15"] = artifactsBody(t, artifactMap(150, "snapshot", true, "2026-12-29T10:05:00Z", 15))
	selection, err = Resolve(context.Background(), baseOptions(fake))
	if err != nil {
		t.Fatal(err)
	}
	if selection.Status != StatusNone || selection.Reason != ReasonExpired {
		t.Fatalf("expired selection = %+v", selection)
	}
}

func TestResolveRejectsAmbiguousUntrustedAndIncompleteEvidence(t *testing.T) {
	t.Run("ambiguous artifacts", func(t *testing.T) {
		fake := foundFixture(t)
		fake.artifacts["15"] = artifactsBody(t,
			artifactMap(151, "snapshot", false, "2026-12-29T10:05:00Z", 15),
			artifactMap(152, "snapshot", false, "2026-12-29T10:06:00Z", 15))
		if _, err := Resolve(context.Background(), baseOptions(fake)); err == nil || !strings.Contains(err.Error(), "multiple non-expired") {
			t.Fatalf("expected ambiguous artifact failure, got %v", err)
		}
	})

	t.Run("artifact outside attempt/publication window", func(t *testing.T) {
		fake := foundFixture(t)
		fake.artifacts["15"] = artifactsBody(t, artifactMap(150, "snapshot", false, "2026-12-29T09:59:00Z", 15))
		if _, err := Resolve(context.Background(), baseOptions(fake)); err == nil || !strings.Contains(err.Error(), "before the verified attempt window") {
			t.Fatalf("pre-attempt artifact should fail closed: %v", err)
		}

		fake = foundFixture(t)
		fake.jobs["15:2"] = jobsBody(t, jobMap(1501, 15, 2, "report", "2026-12-29T10:06:00Z", "2026-12-29T10:08:00Z"))
		if _, err := Resolve(context.Background(), baseOptions(fake)); err == nil || !strings.Contains(err.Error(), "outside the verified") {
			t.Fatalf("artifact outside publication window should fail closed: %v", err)
		}
	})

	t.Run("invalid publication job provenance", func(t *testing.T) {
		cases := []struct {
			name string
			jobs string
			want string
		}{
			{"missing", jobsBody(t, jobMap(1501, 15, 2, "other-job", "2026-12-29T10:02:00Z", "2026-12-29T10:06:00Z")), "no verified"},
			{"failed", func() string {
				item := jobMap(1501, 15, 2, "report", "2026-12-29T10:02:00Z", "2026-12-29T10:06:00Z")
				item["conclusion"] = "failure"
				return jobsBody(t, item)
			}(), "did not succeed"},
			{"incomplete status", func() string {
				item := jobMap(1501, 15, 2, "report", "2026-12-29T10:02:00Z", "2026-12-29T10:06:00Z")
				item["status"] = "in_progress"
				return jobsBody(t, item)
			}(), "did not succeed"},
			{"mismatched id", jobsBody(t, jobMap(1501, 14, 2, "report", "2026-12-29T10:02:00Z", "2026-12-29T10:06:00Z")), "mismatched identity"},
			{"mismatched attempt", jobsBody(t, jobMap(1501, 15, 1, "report", "2026-12-29T10:02:00Z", "2026-12-29T10:06:00Z")), "mismatched identity"},
			{"mismatched sha", func() string {
				item := jobMap(1501, 15, 2, "report", "2026-12-29T10:02:00Z", "2026-12-29T10:06:00Z")
				item["head_sha"] = testSHA2
				return jobsBody(t, item)
			}(), "mismatched commit"},
			{"invalid started", jobsBody(t, jobMap(1501, 15, 2, "report", "bad-time", "2026-12-29T10:06:00Z")), "invalid started_at"},
			{"invalid completed", jobsBody(t, jobMap(1501, 15, 2, "report", "2026-12-29T10:02:00Z", "bad-time")), "invalid completed_at"},
			{"inconsistent timestamps", jobsBody(t, jobMap(1501, 15, 2, "report", "2026-12-29T10:07:00Z", "2026-12-29T10:06:00Z")), "inconsistent execution timestamps"},
			{"before attempt", jobsBody(t, jobMap(1501, 15, 2, "report", "2026-12-29T09:58:00Z", "2026-12-29T10:06:00Z")), "inconsistent execution timestamps"},
		}
		for _, testCase := range cases {
			t.Run(testCase.name, func(t *testing.T) {
				fake := foundFixture(t)
				fake.jobs["15:2"] = testCase.jobs
				if _, err := Resolve(context.Background(), baseOptions(fake)); err == nil || !strings.Contains(err.Error(), testCase.want) {
					t.Fatalf("expected %q failure, got %v", testCase.want, err)
				}
			})
		}

		// Ambiguous matching job windows and exact job-name matching.
		fake := foundFixture(t)
		fake.jobs["15:2"] = jobsBody(t,
			jobMap(1501, 15, 2, "report", "2026-12-29T10:02:00Z", "2026-12-29T10:06:00Z"),
			jobMap(1502, 15, 2, "other / report", "2026-12-29T10:03:00Z", "2026-12-29T10:07:00Z"))
		if _, err := Resolve(context.Background(), baseOptions(fake)); err == nil || !strings.Contains(err.Error(), "multiple matching") {
			t.Fatalf("ambiguous publication job should fail: %v", err)
		}
		fake = foundFixture(t)
		item := jobMap(1501, 15, 2, "other / report", "2026-12-29T10:02:00Z", "2026-12-29T10:06:00Z")
		fake.jobs["15:2"] = jobsBody(t, item)
		opts := baseOptions(fake)
		opts.PublicationJob = "report"
		if selection, err := Resolve(context.Background(), opts); err != nil || selection.Status != StatusFound {
			t.Fatalf("suffix publication job match = %+v err=%v", selection, err)
		}
		opts.PublicationJob = "other / report"
		if _, err := Resolve(context.Background(), opts); err == nil {
			t.Fatal("publication job containing slash must only match exact name")
		}
	})

	t.Run("invalid artifact workflow_run provenance", func(t *testing.T) {
		cases := []struct {
			name   string
			mutate func(map[string]any)
		}{
			{"missing", func(item map[string]any) { delete(item, "workflow_run") }},
			{"run id", func(item map[string]any) { item["workflow_run"].(map[string]any)["id"] = 99 }},
			{"head sha", func(item map[string]any) { item["workflow_run"].(map[string]any)["head_sha"] = testSHA2 }},
			{"head branch", func(item map[string]any) { item["workflow_run"].(map[string]any)["head_branch"] = "feature" }},
			{"invalid head sha", func(item map[string]any) { item["workflow_run"].(map[string]any)["head_sha"] = "bad" }},
		}
		for _, testCase := range cases {
			t.Run(testCase.name, func(t *testing.T) {
				fake := foundFixture(t)
				item := artifactMap(150, "snapshot", false, "2026-12-29T10:05:00Z", 15)
				testCase.mutate(item)
				fake.artifacts["15"] = artifactsBody(t, item)
				if _, err := Resolve(context.Background(), baseOptions(fake)); err == nil || !strings.Contains(err.Error(), "workflow_run") {
					t.Fatalf("artifact binding should fail closed: %v", err)
				}
			})
		}
	})

	t.Run("incomplete enumeration and API failures", func(t *testing.T) {
		fake := foundFixture(t)
		fake.artifacts["15"] = encodeTestJSON(t, map[string]any{"total_count": 2, "artifacts": []any{artifactMap(150, "snapshot", false, "2026-12-29T10:05:00Z", 15)}})
		if _, err := Resolve(context.Background(), baseOptions(fake)); err == nil {
			t.Fatal("incomplete artifact enumeration should fail")
		}
		fake = foundFixture(t)
		fake.jobs["15:2"] = encodeTestJSON(t, map[string]any{"total_count": 2, "jobs": []any{jobMap(1501, 15, 2, "report", "2026-12-29T10:02:00Z", "2026-12-29T10:06:00Z")}})
		if _, err := Resolve(context.Background(), baseOptions(fake)); err == nil {
			t.Fatal("incomplete job enumeration should fail")
		}
		fake = foundFixture(t)
		fake.artifactErr = errors.New("HTTP 500")
		if _, err := Resolve(context.Background(), baseOptions(fake)); err == nil {
			t.Fatal("artifact API failure should fail")
		}
		fake = foundFixture(t)
		fake.jobErr = errors.New("HTTP 500")
		if _, err := Resolve(context.Background(), baseOptions(fake)); err == nil {
			t.Fatal("job API failure should fail")
		}
	})

	t.Run("nontrusted attempt metadata", func(t *testing.T) {
		fake := foundFixture(t)
		attempt := trustedAttemptJSON(15, 2, "push", "success", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z")
		attempt["conclusion"] = "failure"
		fake.attempts["15:2"] = encodeTestJSON(t, attempt)
		if _, err := Resolve(context.Background(), baseOptions(fake)); err == nil {
			t.Fatal("untrusted attempt metadata should fail closed")
		}
	})
}

func TestResolveRejectsUntrustedRunsAndReadFailures(t *testing.T) {
	pr := trustedRunJSON(40, 1, "push", "success", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z")
	pr["pull_requests"] = []any{map[string]any{"number": 4}}
	wrongPath := trustedRunJSON(41, 1, "push", "success", "main", ".github/workflows/other.yml", "2026-12-29T09:00:00Z")
	fork := trustedRunJSON(42, 1, "push", "success", "main", ".github/workflows/report.yml", "2026-12-29T08:00:00Z")
	fork["head_repository"] = map[string]any{"full_name": "fork/repo"}
	fake := &fakeGitHub{runs: map[string]string{"1": encodeTestJSON(t, map[string]any{"total_count": 3, "workflow_runs": []any{pr, wrongPath, fork}})}}
	selection, err := Resolve(context.Background(), baseOptions(fake))
	if err != nil || selection.Status != StatusNone || selection.Reason != ReasonNoSnapshot {
		t.Fatalf("untrusted runs should be ignored: %+v err=%v", selection, err)
	}

	fake = foundFixture(t)
	delete(fake.attempts, "15:2")
	if _, err := Resolve(context.Background(), baseOptions(fake)); err == nil {
		t.Fatal("missing attempt metadata should fail closed")
	}

	dupRuns := make([]any, 50)
	for i := range dupRuns {
		dupRuns[i] = trustedRunJSON(int64(1000+i), 1, "push", "success", "main", ".github/workflows/other.yml", "2026-12-29T10:00:00Z")
	}
	duplicate := &fakeGitHub{runs: map[string]string{
		"1": encodeTestJSON(t, map[string]any{"total_count": 51, "workflow_runs": dupRuns}),
		"2": encodeTestJSON(t, map[string]any{"total_count": 51, "workflow_runs": []any{dupRuns[0]}}),
	}}
	if _, err := Resolve(context.Background(), Options{
		Repository: testRepo, CurrentRunID: 1, ArtifactName: "snapshot",
		WorkflowPath: ".github/workflows/report.yml", Branch: "main", Runner: duplicate.runner, MaxPages: 2,
	}); err == nil || !strings.Contains(err.Error(), "duplicate workflow run") {
		t.Fatalf("duplicate run page should fail: %v", err)
	}
	badJSON := &fakeGitHub{runs: map[string]string{"1": "not json"}}
	if _, err := Resolve(context.Background(), baseOptions(badJSON)); err == nil {
		t.Fatal("malformed runs page should fail")
	}

	fake = foundFixture(t)
	attempt := trustedAttemptJSON(99, 2, "push", "success", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z")
	fake.attempts["15:2"] = encodeTestJSON(t, attempt)
	if _, err := Resolve(context.Background(), baseOptions(fake)); err == nil {
		t.Fatal("attempt mismatch should fail")
	}
	fake.attempts["15:2"] = "not json"
	if _, err := Resolve(context.Background(), baseOptions(fake)); err == nil {
		t.Fatal("malformed attempt metadata should fail")
	}
	fake = foundFixture(t)
	fake.attempts["15:2"] = encodeTestJSON(t, trustedAttemptJSON(15, 2, "pull_request", "success", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z"))
	if _, err := Resolve(context.Background(), baseOptions(fake)); err == nil {
		t.Fatal("unsupported attempt event should fail")
	}
	fake = foundFixture(t)
	attempt = trustedAttemptJSON(15, 2, "push", "success", "main", ".github/workflows/report.yml", "bad-time")
	fake.attempts["15:2"] = encodeTestJSON(t, attempt)
	if _, err := Resolve(context.Background(), baseOptions(fake)); err == nil || !strings.Contains(err.Error(), "run_started_at") {
		t.Fatalf("invalid attempt timestamp should fail: %v", err)
	}
	fake = foundFixture(t)
	attempt = trustedAttemptJSON(15, 2, "push", "success", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z")
	attempt["head_sha"] = testSHA2
	fake.attempts["15:2"] = encodeTestJSON(t, attempt)
	if _, err := Resolve(context.Background(), baseOptions(fake)); err == nil {
		t.Fatal("attempt head sha mismatch should fail")
	}
	fake = foundFixture(t)
	attempt = trustedAttemptJSON(15, 2, "push", "success", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z")
	attempt["pull_requests"] = []any{map[string]any{"number": 2}}
	fake.attempts["15:2"] = encodeTestJSON(t, attempt)
	if _, err := Resolve(context.Background(), baseOptions(fake)); err == nil {
		t.Fatal("attempt with pull requests should fail")
	}

	// Run metadata changes between listing and resolution fail closed.
	fake = foundFixture(t)
	changed := trustedRunJSON(15, 3, "push", "success", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z")
	fake.runsByID["15"] = encodeTestJSON(t, changed)
	if _, err := Resolve(context.Background(), baseOptions(fake)); !errors.Is(err, ErrProvenanceChanged) {
		t.Fatalf("attempt change should fail with provenance changed: %v", err)
	}
	fake = foundFixture(t)
	changed = trustedRunJSON(15, 2, "push", "success", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z")
	changed["head_sha"] = testSHA2
	fake.runsByID["15"] = encodeTestJSON(t, changed)
	if _, err := Resolve(context.Background(), baseOptions(fake)); !errors.Is(err, ErrProvenanceChanged) {
		t.Fatalf("commit change should fail with provenance changed: %v", err)
	}
	fake = foundFixture(t)
	changed = trustedRunJSON(15, 2, "push", "success", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z")
	changed["conclusion"] = "failure"
	fake.runsByID["15"] = encodeTestJSON(t, changed)
	if _, err := Resolve(context.Background(), baseOptions(fake)); err == nil {
		t.Fatal("run losing trusted provenance should fail closed")
	}
	fake = foundFixture(t)
	fake.runErr = errors.New("HTTP 500")
	if _, err := Resolve(context.Background(), baseOptions(fake)); err == nil {
		t.Fatal("run read failure should fail closed")
	}
	fake = foundFixture(t)
	fake.runsByID["15"] = encodeTestJSON(t, trustedRunJSON(99, 2, "push", "success", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z"))
	if _, err := Resolve(context.Background(), baseOptions(fake)); !errors.Is(err, ErrProvenanceChanged) {
		t.Fatalf("run id mismatch should fail provenance: %v", err)
	}
	fake = foundFixture(t)
	fake.runsByID["15"] = "not json"
	if _, err := Resolve(context.Background(), baseOptions(fake)); err == nil {
		t.Fatal("malformed run metadata should fail")
	}

	// Invalid artifact metadata fails closed.
	fake = foundFixture(t)
	fake.artifacts["15"] = artifactsBody(t, artifactMap(0, "snapshot", false, "2026-12-29T10:05:00Z", 15))
	if _, err := Resolve(context.Background(), baseOptions(fake)); err == nil {
		t.Fatal("invalid artifact id should fail")
	}
	fake = foundFixture(t)
	fake.artifacts["15"] = artifactsBody(t, artifactMap(151, "snapshot", false, "bad-time", 15))
	if _, err := Resolve(context.Background(), baseOptions(fake)); err == nil {
		t.Fatal("invalid artifact timestamp should fail")
	}
}

func TestResolveValidationAndPaginationBounds(t *testing.T) {
	base := baseOptions(foundFixture(t))
	for name, mutate := range map[string]func(*Options){
		"repository":      func(o *Options) { o.Repository = "bad repo" },
		"current run":     func(o *Options) { o.CurrentRunID = 0 },
		"negative run":    func(o *Options) { o.RunID = -1 },
		"artifact":        func(o *Options) { o.ArtifactName = "bad name" },
		"workflow path":   func(o *Options) { o.WorkflowPath = "../workflow.yml" },
		"branch":          func(o *Options) { o.Branch = "bad..branch" },
		"publication job": func(o *Options) { o.PublicationJob = "bad job/name" },
		"pages":           func(o *Options) { o.MaxPages = 11 },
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
	run900 := trustedRunJSON(900, 1, "push", "success", "main", ".github/workflows/report.yml", "2026-12-28T10:00:00Z")
	fake := &fakeGitHub{
		runs: map[string]string{
			"1": encodeTestJSON(t, map[string]any{"total_count": 51, "workflow_runs": page1}),
			"2": encodeTestJSON(t, map[string]any{"total_count": 51, "workflow_runs": []any{run900}}),
		},
		runsByID: map[string]string{"900": encodeTestJSON(t, run900)},
		attempts: map[string]string{
			"900:1": encodeTestJSON(t, trustedAttemptJSON(900, 1, "push", "success", "main", ".github/workflows/report.yml", "2026-12-28T10:00:00Z")),
		},
		artifacts: map[string]string{
			"900": artifactsBody(t, artifactMap(9001, "snapshot", false, "2026-12-28T10:05:00Z", 900)),
		},
		jobs: map[string]string{
			"900:1": jobsBody(t, jobMap(9002, 900, 1, "report", "2026-12-28T10:02:00Z", "2026-12-28T10:06:00Z")),
		},
	}
	selection, err := Resolve(context.Background(), Options{
		Repository: testRepo, CurrentRunID: 1, ArtifactName: "snapshot",
		WorkflowPath: ".github/workflows/report.yml", Branch: "main", Runner: fake.runner, MaxPages: 2,
	})
	if err != nil || selection.Status != StatusFound || selection.RunID != 900 {
		t.Fatalf("pagination selection = %+v err=%v", selection, err)
	}

	// Job pagination across two pages still finds the publication job.
	page1Jobs := make([]any, 100)
	for i := range page1Jobs {
		page1Jobs[i] = jobMap(int64(2000+i), 900, 1, "unrelated", "2026-12-28T10:00:00Z", "2026-12-28T10:01:00Z")
	}
	fake.jobs["900:1"] = encodeTestJSON(t, map[string]any{"total_count": 101, "jobs": page1Jobs})
	fake.jobs["900:1:page2"] = jobsBody(t, jobMap(9002, 900, 1, "report", "2026-12-28T10:02:00Z", "2026-12-28T10:06:00Z"))
	selection, err = Resolve(context.Background(), Options{
		Repository: testRepo, CurrentRunID: 1, ArtifactName: "snapshot",
		WorkflowPath: ".github/workflows/report.yml", Branch: "main", Runner: fake.runner, MaxPages: 2,
	})
	if err != nil || selection.Status != StatusFound || selection.PublicationJobID != 9002 {
		t.Fatalf("job pagination selection = %+v err=%v", selection, err)
	}
}

func TestResolveExplicitRunAndVerify(t *testing.T) {
	fake := foundFixture(t)
	explicit := baseOptions(fake)
	explicit.RunID = 15
	selection, err := Resolve(context.Background(), explicit)
	if err != nil || selection.Status != StatusFound || selection.RunID != 15 || selection.HeadSHA != testSHA {
		t.Fatalf("explicit selection = %+v err=%v", selection, err)
	}
	for _, call := range fake.calls {
		if strings.Contains(call, "/actions/workflows/") {
			t.Fatalf("explicit resolution must not list workflow runs: %v", fake.calls)
		}
	}

	untrusted := foundFixture(t)
	untrusted.runsByID["15"] = encodeTestJSON(t, func() map[string]any {
		run := trustedRunJSON(15, 2, "push", "failure", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z")
		return run
	}())
	explicit = baseOptions(untrusted)
	explicit.RunID = 15
	if _, err := Resolve(context.Background(), explicit); err == nil {
		t.Fatal("untrusted explicit run should fail closed")
	}

	missing := foundFixture(t)
	missing.artifacts["15"] = `{"total_count":0,"artifacts":[]}`
	explicit = baseOptions(missing)
	explicit.RunID = 15
	selection, err = Resolve(context.Background(), explicit)
	if err != nil || selection.Status != StatusNone || selection.Reason != ReasonNoSnapshot {
		t.Fatalf("missing explicit artifact = %+v err=%v", selection, err)
	}
	expired := foundFixture(t)
	expired.artifacts["15"] = artifactsBody(t, artifactMap(150, "snapshot", true, "2026-12-29T10:05:00Z", 15))
	explicit = baseOptions(expired)
	explicit.RunID = 15
	selection, err = Resolve(context.Background(), explicit)
	if err != nil || selection.Status != StatusNone || selection.Reason != ReasonExpired {
		t.Fatalf("expired explicit artifact = %+v err=%v", selection, err)
	}

	// Verification succeeds against unchanged provenance.
	verifyOpts := baseOptions(fake)
	verified, err := Verify(context.Background(), verifyOpts, selectionForVerify(t, foundFixture(t)))
	if err != nil || verified.Status != StatusFound || verified.ArtifactID != 150 {
		t.Fatalf("verify = %+v err=%v", verified, err)
	}

	// Any provenance change between discovery and download fails closed.
	for name, mutate := range map[string]func(*fakeGitHub){
		"artifact id": func(f *fakeGitHub) {
			f.artifacts["15"] = artifactsBody(t, artifactMap(151, "snapshot", false, "2026-12-29T10:05:00Z", 15))
		},
		"artifact created": func(f *fakeGitHub) {
			f.artifacts["15"] = artifactsBody(t, artifactMap(150, "snapshot", false, "2026-12-29T10:05:30Z", 15))
		},
		"artifact expired": func(f *fakeGitHub) {
			f.artifacts["15"] = artifactsBody(t, artifactMap(150, "snapshot", true, "2026-12-29T10:05:00Z", 15))
		},
		"head sha": func(f *fakeGitHub) {
			run := trustedRunJSON(15, 2, "push", "success", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z")
			run["head_sha"] = testSHA2
			f.runsByID["15"] = encodeTestJSON(t, run)
			attempt := trustedAttemptJSON(15, 2, "push", "success", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z")
			attempt["head_sha"] = testSHA2
			f.attempts["15:2"] = encodeTestJSON(t, attempt)
			artifact := artifactMap(150, "snapshot", false, "2026-12-29T10:05:00Z", 15)
			artifact["workflow_run"].(map[string]any)["head_sha"] = testSHA2
			f.artifacts["15"] = artifactsBody(t, artifact)
			job := jobMap(1501, 15, 2, "report", "2026-12-29T10:02:00Z", "2026-12-29T10:06:00Z")
			job["head_sha"] = testSHA2
			f.jobs["15:2"] = jobsBody(t, job)
		},
		"job id": func(f *fakeGitHub) {
			f.jobs["15:2"] = jobsBody(t, jobMap(1599, 15, 2, "report", "2026-12-29T10:02:00Z", "2026-12-29T10:06:00Z"))
		},
		"job window": func(f *fakeGitHub) {
			f.jobs["15:2"] = jobsBody(t, jobMap(1501, 15, 2, "report", "2026-12-29T10:02:00Z", "2026-12-29T10:07:00Z"))
		},
		"run attempt": func(f *fakeGitHub) {
			run := trustedRunJSON(15, 3, "push", "success", "main", ".github/workflows/report.yml", "2026-12-29T10:00:00Z")
			f.runsByID["15"] = encodeTestJSON(t, run)
		},
	} {
		t.Run("changed/"+name, func(t *testing.T) {
			changed := foundFixture(t)
			mutate(changed)
			if _, err := Verify(context.Background(), baseOptions(changed), selectionForVerify(t, foundFixture(t))); err == nil {
				t.Fatal("expected provenance change failure")
			}
		})
	}

	// Invalid expected selection or mismatched verification options fail closed.
	expected := selectionForVerify(t, foundFixture(t))
	badOpts := baseOptions(fake)
	badOpts.CurrentRunID = 0
	if _, err := Verify(context.Background(), badOpts, expected); err == nil {
		t.Fatal("invalid verify options should fail")
	}
	for name, mutate := range map[string]func(*Selection){
		"status":             func(s *Selection) { s.Status = StatusNone },
		"run id":             func(s *Selection) { s.RunID = 0 },
		"attempt":            func(s *Selection) { s.Attempt = 0 },
		"artifact id":        func(s *Selection) { s.ArtifactID = 0 },
		"head sha":           func(s *Selection) { s.HeadSHA = "bad" },
		"created at":         func(s *Selection) { s.CreatedAt = "bad" },
		"publication job":    func(s *Selection) { s.PublicationJob = "" },
		"publication job id": func(s *Selection) { s.PublicationJobID = 0 },
		"publication start":  func(s *Selection) { s.PublicationStartedAt = "bad" },
		"publication end":    func(s *Selection) { s.PublicationCompletedAt = "bad" },
	} {
		t.Run("invalid/"+name, func(t *testing.T) {
			invalid := expected
			mutate(&invalid)
			if _, err := Verify(context.Background(), baseOptions(foundFixture(t)), invalid); err == nil {
				t.Fatal("invalid expected selection should fail")
			}
		})
	}
	for name, mutate := range map[string]func(*Options){
		"artifact": func(o *Options) { o.ArtifactName = "other" },
		"workflow": func(o *Options) { o.WorkflowPath = ".github/workflows/other.yml" },
		"branch":   func(o *Options) { o.Branch = "other" },
	} {
		t.Run("mismatch/"+name, func(t *testing.T) {
			mismatch := baseOptions(foundFixture(t))
			mutate(&mismatch)
			if _, err := Verify(context.Background(), mismatch, expected); !errors.Is(err, ErrProvenanceChanged) {
				t.Fatalf("expected provenance mismatch, got %v", err)
			}
		})
	}
	failing := foundFixture(t)
	failing.artifactErr = errors.New("HTTP 500")
	if _, err := Verify(context.Background(), baseOptions(failing), expected); err == nil {
		t.Fatal("verify read failure should fail closed")
	}
}

func selectionForVerify(t *testing.T, fake *fakeGitHub) Selection {
	t.Helper()
	selection, err := Resolve(context.Background(), baseOptions(fake))
	if err != nil {
		t.Fatal(err)
	}
	return selection
}
