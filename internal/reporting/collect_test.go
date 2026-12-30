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
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peterjokumsen/ci-reporting/internal/artifact"
	"github.com/peterjokumsen/ci-reporting/internal/ghapi"
	"github.com/peterjokumsen/ci-reporting/internal/runattempt"
)

type zipEntry struct {
	name    string
	content string
	mode    os.FileMode
}

func buildZip(t *testing.T, entries []zipEntry) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, entry := range entries {
		header := &zip.FileHeader{Name: entry.name, Method: zip.Deflate}
		mode := entry.mode
		if mode == 0 {
			mode = 0o644
		}
		header.SetMode(mode)
		file, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(entry.content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

type fakeCollectGitHub struct {
	t                *testing.T
	run              map[string]any
	extraAttempts    map[int]map[string]any
	latestRun        map[string]any
	jobs             []map[string]any
	artifacts        []map[string]any
	checks           []map[string]any
	artifactZip      map[int64][]byte
	artifactZipError map[int64]error
	commitPulls      []map[string]any
	headPulls        []map[string]any
	calls            []string
	failURL          string
	onArtifacts      func()
	artifactPage     func(page int) ([]byte, error)
}

func newFakeCollectGitHub(t *testing.T) *fakeCollectGitHub {
	t.Helper()
	fake := &fakeCollectGitHub{
		t:                t,
		extraAttempts:    map[int]map[string]any{},
		artifactZip:      map[int64][]byte{},
		artifactZipError: map[int64]error{},
		run: map[string]any{
			"id": 900, "run_attempt": 2,
			"html_url": "https://github.com/acme/widgets/actions/runs/900",
			"event":    "pull_request", "name": "ci", "display_title": "PR change",
			"status": "completed", "conclusion": "success",
			"head_sha": strings.Repeat("a", 40), "head_branch": "feat/change",
			"run_started_at": "2026-12-28T10:00:00Z", "updated_at": "2026-12-28T10:02:00Z",
			"repository":      map[string]any{"full_name": "acme/widgets"},
			"head_repository": map[string]any{"full_name": "acme/widgets"},
			"pull_requests": []any{map[string]any{
				"number": 61,
				"head":   map[string]any{"ref": "feat/change", "sha": strings.Repeat("a", 40)},
				"base":   map[string]any{"ref": "main", "sha": strings.Repeat("b", 40)},
			}},
		},
		latestRun: map[string]any{
			"id": 900, "run_attempt": 2,
			"head_sha": strings.Repeat("a", 40), "status": "completed", "conclusion": "success",
			"run_started_at": "2026-12-28T10:00:00Z",
			"repository":     map[string]any{"full_name": "acme/widgets"},
		},
		jobs: []map[string]any{
			{"id": 1, "name": "lint", "status": "completed", "conclusion": "success", "started_at": "2026-12-28T10:00:00Z", "completed_at": "2026-12-28T10:00:10Z"},
			{"id": 2, "name": "test", "status": "completed", "conclusion": "success", "started_at": "2026-12-28T10:00:00Z", "completed_at": "2026-12-28T10:00:20Z"},
		},
		artifacts: []map[string]any{
			{"id": 10, "name": "coverage", "size_in_bytes": 10, "expired": false, "created_at": "2026-12-28T10:00:30Z"},
			{"id": 11, "name": "shots", "size_in_bytes": 10, "expired": false, "created_at": "2026-12-28T10:00:30Z"},
			{"id": 12, "name": "expired-artifact", "size_in_bytes": 10, "expired": true, "created_at": "2026-12-28T10:00:30Z"},
			{"id": 13, "name": "old-artifact", "size_in_bytes": 10, "expired": false, "created_at": "2026-12-28T09:59:00Z"},
			{"id": 14, "name": "missing-file", "size_in_bytes": 10, "expired": false, "created_at": "2026-12-28T10:00:30Z"},
			{"id": 15, "name": "oversize", "size_in_bytes": 100000, "expired": false, "created_at": "2026-12-28T10:00:30Z"},
		},
		checks: []map[string]any{
			{"id": 1, "name": "lint", "status": "completed", "conclusion": "success", "head_sha": strings.Repeat("a", 40)},
		},
	}
	fake.artifactZip[10] = buildZip(t, []zipEntry{{name: "coverage.out", content: "mode: atomic\nexample/a.go:1.1,2.1 1 1\n"}})
	fake.artifactZip[11] = buildZip(t, []zipEntry{{name: "viewer/desktop/state.png", content: "png"}})
	fake.artifactZip[13] = buildZip(t, []zipEntry{{name: "value.txt", content: "old"}})
	fake.artifactZip[14] = buildZip(t, []zipEntry{{name: "other.txt", content: "x"}})
	return fake
}

func pageJSON(t *testing.T, items []map[string]any, key, totalKey string, page int) []byte {
	t.Helper()
	start := (page - 1) * 100
	end := start + 100
	if start > len(items) {
		start = len(items)
	}
	if end > len(items) {
		end = len(items)
	}
	document := map[string]any{totalKey: len(items), key: items[start:end]}
	raw, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func queryPage(endpoint string) int {
	parsed, err := url.Parse("https://example.test/?" + strings.SplitN(endpoint, "?", 2)[1])
	if err != nil {
		return 1
	}
	page, err := strconv.Atoi(parsed.Query().Get("page"))
	if err != nil || page < 1 {
		return 1
	}
	return page
}

func attemptNumber(endpoint string) int {
	trimmed := strings.TrimSuffix(endpoint, "/")
	_, raw, found := strings.Cut(trimmed, "/attempts/")
	if !found {
		return 0
	}
	number, err := strconv.Atoi(raw)
	if err != nil {
		return 0
	}
	return number
}

func (fake *fakeCollectGitHub) handle(ctx context.Context, args ...string) ([]byte, error) {
	fake.calls = append(fake.calls, strings.Join(args, " "))
	if fake.failURL != "" && strings.Contains(strings.Join(args, " "), fake.failURL) {
		return nil, fmt.Errorf("gh: HTTP 500 ghp_secretvalue")
	}
	if args[0] != "api" {
		return nil, fmt.Errorf("unexpected gh args %v", args)
	}
	endpoint := args[1]
	switch {
	case strings.Contains(endpoint, "/jobs?"):
		return pageJSON(fake.t, fake.jobs, "jobs", "total_count", queryPage(endpoint)), nil
	case strings.Contains(endpoint, "/artifacts?") && !strings.Contains(endpoint, "/artifacts/"):
		if fake.onArtifacts != nil {
			fake.onArtifacts()
		}
		if fake.artifactPage != nil {
			return fake.artifactPage(queryPage(endpoint))
		}
		return pageJSON(fake.t, fake.artifacts, "artifacts", "total_count", queryPage(endpoint)), nil
	case strings.Contains(endpoint, "/actions/artifacts/"):
		return fake.handleArtifactDownload(endpoint)
	case strings.Contains(endpoint, "/check-runs?"):
		return pageJSON(fake.t, fake.checks, "check_runs", "total_count", queryPage(endpoint)), nil
	case strings.Contains(endpoint, "/pulls?") && strings.Contains(endpoint, "/commits/"):
		return json.Marshal(fake.commitPulls)
	case strings.Contains(endpoint, "/pulls?"):
		return json.Marshal(fake.headPulls)
	case strings.HasSuffix(endpoint, "/actions/runs/900"):
		return json.Marshal(fake.latestRun)
	case strings.Contains(endpoint, "/attempts/"):
		number := attemptNumber(endpoint)
		if number == 2 {
			return json.Marshal(fake.run)
		}
		if attempt, ok := fake.extraAttempts[number]; ok {
			return json.Marshal(attempt)
		}
		return nil, fmt.Errorf("unexpected attempt %d", number)
	default:
		return nil, fmt.Errorf("unexpected api endpoint %s", endpoint)
	}
}

func (fake *fakeCollectGitHub) handleArtifactDownload(endpoint string) ([]byte, error) {
	parts := strings.Split(strings.TrimSuffix(endpoint, "/"), "/")
	if len(parts) < 2 {
		return nil, fmt.Errorf("invalid artifact endpoint %s", endpoint)
	}
	id, err := strconv.ParseInt(parts[len(parts)-2], 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid artifact id in %s", endpoint)
	}
	if failure := fake.artifactZipError[id]; failure != nil {
		return nil, failure
	}
	data, ok := fake.artifactZip[id]
	if !ok {
		return nil, fmt.Errorf("artifact %d unavailable", id)
	}
	return data, nil
}

func cloneMap(t *testing.T, value map[string]any) map[string]any {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var clone map[string]any
	if err := json.Unmarshal(data, &clone); err != nil {
		t.Fatal(err)
	}
	return clone
}

func testCollectConfig() *Config {
	return &Config{
		SchemaVersion: 1,
		Artifacts: []ArtifactMapping{
			{Name: "coverage", File: "coverage.out", Target: "coverage.out"},
			{Name: "shots", Path: "screenshots"},
			{Name: "missing-artifact", Path: "missing"},
			{Name: "expired-artifact", Path: "expired"},
			{Name: "old-artifact", Path: "old"},
			{Name: "missing-file", File: "expected.txt", Target: "expected.txt"},
		},
	}
}

func TestCollectWritesAttemptScopedEvidenceAndArtifacts(t *testing.T) {
	root := t.TempDir()
	fake := newFakeCollectGitHub(t)
	output := filepath.Join(root, "evidence")
	result, err := Collect(context.Background(), CollectOptions{
		Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
		OutputDir: output, Config: testCollectConfig(), Runner: fake.handle,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Run.ID != 900 || result.Run.Attempt != 2 || result.Context.PullRequest == nil || *result.Context.PullRequest != 61 || result.Context.Fork {
		t.Fatalf("result = %+v", result)
	}
	for _, relative := range []string{"run.json", "jobs.json", "artifacts.json", "checks.json", "context.json", "coverage.out", "screenshots/viewer/desktop/state.png", "artifact-status.json"} {
		if _, err := os.Stat(filepath.Join(output, filepath.FromSlash(relative))); err != nil {
			t.Errorf("missing %s: %v", relative, err)
		}
	}
	for _, forbidden := range []string{"expired", "old", "expected.txt"} {
		if _, err := os.Stat(filepath.Join(output, forbidden)); !os.IsNotExist(err) {
			t.Errorf("unexpected %s should not be extracted", forbidden)
		}
	}
	raw, err := os.ReadFile(filepath.Join(output, "artifact-status.json"))
	if err != nil {
		t.Fatal(err)
	}
	var statuses artifactStatusDocument
	if err := json.Unmarshal(raw, &statuses); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"coverage": artifactStatusDownloaded, "shots": artifactStatusDownloaded,
		"missing-artifact": artifactStatusMissing, "expired-artifact": artifactStatusExpired,
		"old-artifact": artifactStatusMissing, "missing-file": artifactStatusMissingFile,
	}
	for _, status := range statuses.Artifacts {
		if want[status.Name] != status.Status {
			t.Errorf("artifact %s status = %s, want %s", status.Name, status.Status, want[status.Name])
		}
	}
	contextRaw, err := os.ReadFile(filepath.Join(output, "context.json"))
	if err != nil {
		t.Fatal(err)
	}
	var contextValue Context
	if err := json.Unmarshal(contextRaw, &contextValue); err != nil {
		t.Fatal(err)
	}
	if contextValue.BaseRef != "main" || contextValue.BaseSHA != strings.Repeat("b", 40) || contextValue.Lane != "source" || contextValue.Fork {
		t.Fatalf("context = %+v", contextValue)
	}
}

func TestCollectAttemptWindowExcludesOtherAttempts(t *testing.T) {
	fake := newFakeCollectGitHub(t)
	attemptTwoStart := fake.run["run_started_at"]
	attemptOne := cloneMap(t, fake.run)
	attemptOne["run_attempt"] = 1
	attemptOne["run_started_at"] = "2026-12-28T09:00:00Z"
	attemptOne["updated_at"] = "2026-12-28T09:30:00Z"
	fake.extraAttempts[1] = attemptOne
	fake.run["run_started_at"] = attemptTwoStart
	fake.artifacts = append(fake.artifacts,
		map[string]any{"id": 16, "name": "attempt-one-late", "size_in_bytes": 10, "expired": false, "created_at": "2026-12-28T09:59:00Z"},
		map[string]any{"id": 17, "name": "attempt-one-too-late", "size_in_bytes": 10, "expired": false, "created_at": "2026-12-28T10:00:00Z"},
	)
	root := t.TempDir()
	output := filepath.Join(root, "evidence")
	result, err := Collect(context.Background(), CollectOptions{
		Repository: "acme/widgets", RunID: 900, RunAttempt: 1, OutputDir: output, Runner: fake.handle,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Run.Attempt != 1 {
		t.Fatalf("attempt = %d", result.Run.Attempt)
	}
	raw, err := os.ReadFile(filepath.Join(output, "artifacts.json"))
	if err != nil {
		t.Fatal(err)
	}
	var document map[string][]Artifact
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, artifact := range document["artifacts"] {
		found[artifact.Name] = true
	}
	for _, want := range []string{"old-artifact", "attempt-one-late"} {
		if !found[want] {
			t.Errorf("historical attempt 1 missing artifact %s: %+v", want, found)
		}
	}
	for _, forbidden := range []string{"coverage", "shots", "attempt-one-too-late"} {
		if found[forbidden] {
			t.Errorf("historical attempt 1 included %s from another attempt: %+v", forbidden, found)
		}
	}
}

func TestCollectResolvesLatestAttemptAndPaginates(t *testing.T) {
	fake := newFakeCollectGitHub(t)
	fake.checks = make([]map[string]any, 101)
	for index := range fake.checks {
		fake.checks[index] = map[string]any{"id": index + 1, "name": fmt.Sprintf("check-%d", index), "status": "completed", "conclusion": "success", "head_sha": strings.Repeat("a", 40)}
	}
	fake.jobs = make([]map[string]any, 101)
	for index := range fake.jobs {
		fake.jobs[index] = map[string]any{"id": index + 1, "name": fmt.Sprintf("job-%d", index), "status": "completed", "conclusion": "success"}
	}
	fake.artifacts = make([]map[string]any, 101)
	for index := range fake.artifacts {
		fake.artifacts[index] = map[string]any{"id": index + 1, "name": fmt.Sprintf("artifact-%d", index), "expired": false, "created_at": "2026-12-28T10:00:30Z"}
	}
	root := t.TempDir()
	output := filepath.Join(root, "evidence")
	if _, err := Collect(context.Background(), CollectOptions{
		Repository: "acme/widgets", RunID: 900, OutputDir: output, Runner: fake.handle,
	}); err != nil {
		t.Fatal(err)
	}
	foundLatest := false
	for _, call := range fake.calls {
		if strings.HasSuffix(call, "actions/runs/900") {
			foundLatest = true
		}
	}
	if !foundLatest {
		t.Fatalf("latest attempt endpoint not called: %v", fake.calls)
	}
	for relative, key := range map[string]string{"jobs.json": "jobs", "artifacts.json": "artifacts", "checks.json": "check_runs"} {
		raw, err := os.ReadFile(filepath.Join(output, relative))
		if err != nil {
			t.Fatal(err)
		}
		var document map[string][]any
		if err := json.Unmarshal(raw, &document); err != nil {
			t.Fatal(err)
		}
		if len(document[key]) != 101 {
			t.Fatalf("%s contains %d entries, want 101", relative, len(document[key]))
		}
	}
}

func TestCollectFailsClosedOnAPIAndProvenanceErrors(t *testing.T) {
	for _, endpoint := range []string{"actions/runs/900", "attempts/2", "/jobs?", "/artifacts?", "/check-runs?"} {
		t.Run(endpoint, func(t *testing.T) {
			fake := newFakeCollectGitHub(t)
			fake.failURL = endpoint
			_, err := Collect(context.Background(), CollectOptions{
				Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
				OutputDir: filepath.Join(t.TempDir(), "evidence"), Runner: fake.handle,
			})
			if err == nil {
				t.Fatal("API failure should fail closed")
			}
			if strings.Contains(err.Error(), "ghp_") {
				t.Fatalf("error leaked token: %v", err)
			}
		})
	}
	cases := []struct {
		name   string
		mutate func(*fakeCollectGitHub)
		opts   func(*CollectOptions)
	}{
		{"run id mismatch", func(f *fakeCollectGitHub) { f.run["id"] = 901 }, nil},
		{"attempt mismatch", func(f *fakeCollectGitHub) { f.run["run_attempt"] = 1 }, nil},
		{"missing head sha", func(f *fakeCollectGitHub) { f.run["head_sha"] = "" }, nil},
		{"invalid head sha", func(f *fakeCollectGitHub) { f.run["head_sha"] = "abc" }, nil},
		{"repository mismatch", func(f *fakeCollectGitHub) { f.run["repository"] = map[string]any{"full_name": "other/repo"} }, nil},
		{"missing repository", func(f *fakeCollectGitHub) { delete(f.run, "repository") }, nil},
		{"missing head repository", func(f *fakeCollectGitHub) { delete(f.run, "head_repository") }, nil},
		{"missing event", func(f *fakeCollectGitHub) { f.run["event"] = "" }, nil},
		{"missing branch", func(f *fakeCollectGitHub) { f.run["head_branch"] = "" }, nil},
		{"missing status", func(f *fakeCollectGitHub) { f.run["status"] = "" }, nil},
		{"missing pull request provenance", func(f *fakeCollectGitHub) { f.run["pull_requests"] = []any{} }, nil},
		{"incomplete pull request provenance", func(f *fakeCollectGitHub) {
			f.run["pull_requests"] = []any{map[string]any{"number": 61, "base": map[string]any{"ref": "main"}}}
		}, nil},
		{"check commit mismatch", func(f *fakeCollectGitHub) {
			f.checks = []map[string]any{{"id": 1, "name": "lint", "head_sha": strings.Repeat("c", 40)}}
		}, nil},
		{"check missing commit", func(f *fakeCollectGitHub) {
			f.checks = []map[string]any{{"id": 1, "name": "lint"}}
		}, nil},
		{"requested attempt beyond latest", nil, func(o *CollectOptions) { o.RunAttempt = 3 }},
		{"artifact missing timestamp", func(f *fakeCollectGitHub) { f.artifacts[0]["created_at"] = "" }, nil},
		{"latest run mismatch", func(f *fakeCollectGitHub) { f.latestRun["id"] = 999 }, func(o *CollectOptions) { o.RunAttempt = 0 }},
		{"event override mismatch", nil, func(o *CollectOptions) { o.Context.Event = "push" }},
		{"ref override mismatch", nil, func(o *CollectOptions) { o.Context.Ref = "main" }},
		{"head sha override mismatch", nil, func(o *CollectOptions) { o.Context.HeadSHA = strings.Repeat("c", 40) }},
		{"run url override mismatch", nil, func(o *CollectOptions) { o.Context.RunURL = "https://github.com/acme/widgets/actions/runs/1" }},
		{"conclusion override mismatch", nil, func(o *CollectOptions) { o.Context.Conclusion = "failure" }},
		{"pull request override mismatch", nil, func(o *CollectOptions) { value := 62; o.Context.PullRequest = &value }},
		{"invalid pull request override", nil, func(o *CollectOptions) { value := 0; o.Context.PullRequest = &value }},
		{"base ref override mismatch", nil, func(o *CollectOptions) { o.Context.BaseRef = "develop" }},
		{"base sha override mismatch", nil, func(o *CollectOptions) { o.Context.BaseSHA = strings.Repeat("c", 40) }},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fake := newFakeCollectGitHub(t)
			if testCase.mutate != nil {
				testCase.mutate(fake)
			}
			opts := CollectOptions{
				Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
				OutputDir: filepath.Join(t.TempDir(), "evidence"), Runner: fake.handle,
			}
			if testCase.opts != nil {
				testCase.opts(&opts)
			}
			if _, err := Collect(context.Background(), opts); err == nil {
				t.Fatal("expected validation failure")
			}
		})
	}
	invalid := []CollectOptions{
		{Repository: "bad repo", RunID: 1, OutputDir: "x"},
		{Repository: "acme/widgets", RunID: 0, OutputDir: "x"},
		{Repository: "acme/widgets", RunID: 1, RunAttempt: -1, OutputDir: "x"},
		{Repository: "acme/widgets", RunID: 1, OutputDir: ""},
	}
	for _, opts := range invalid {
		if _, err := Collect(context.Background(), opts); err == nil {
			t.Errorf("expected option validation failure for %+v", opts)
		}
	}
}

func TestCollectValidatesOverridesAndPushProvenance(t *testing.T) {
	fake := newFakeCollectGitHub(t)
	pr := 61
	output := filepath.Join(t.TempDir(), "evidence")
	if _, err := Collect(context.Background(), CollectOptions{
		Repository: "acme/widgets", RunID: 900, RunAttempt: 2, OutputDir: output, Runner: fake.handle,
		Context: Context{
			Event: "pull_request", Ref: "feat/change", HeadSHA: strings.Repeat("a", 40),
			BaseRef: "main", BaseSHA: strings.Repeat("b", 40), PullRequest: &pr,
			RunURL: "https://github.com/acme/widgets/actions/runs/900", Conclusion: "success",
			Workflow: "custom", Lane: "released", ReleaseTag: "v0.1.0",
		},
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(output, "context.json"))
	if err != nil {
		t.Fatal(err)
	}
	var contextValue Context
	if err := json.Unmarshal(raw, &contextValue); err != nil {
		t.Fatal(err)
	}
	if contextValue.Workflow != "custom" || contextValue.Lane != "released" || contextValue.ReleaseTag != "v0.1.0" {
		t.Fatalf("context overrides = %+v", contextValue)
	}

	pushFake := newFakeCollectGitHub(t)
	delete(pushFake.run, "pull_requests")
	pushFake.run["event"] = "push"
	pushFake.run["head_branch"] = "main"
	pushOutput := filepath.Join(t.TempDir(), "evidence")
	if _, err := Collect(context.Background(), CollectOptions{
		Repository: "acme/widgets", RunID: 900, RunAttempt: 2, OutputDir: pushOutput, Runner: pushFake.handle,
	}); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(filepath.Join(pushOutput, "context.json"))
	if err != nil {
		t.Fatal(err)
	}
	var pushContext Context
	if err := json.Unmarshal(raw, &pushContext); err != nil {
		t.Fatal(err)
	}
	if pushContext.BaseRef != "main" || pushContext.BaseSHA != strings.Repeat("a", 40) || pushContext.PullRequest != nil {
		t.Fatalf("push context = %+v", pushContext)
	}
}

func TestCollectForkPullRequestIdentification(t *testing.T) {
	fake := newFakeCollectGitHub(t)
	fake.run["head_repository"] = map[string]any{"full_name": "fork/widgets", "fork": true}
	fake.run["repository"] = map[string]any{"full_name": "acme/widgets"}
	output := filepath.Join(t.TempDir(), "evidence")
	result, err := Collect(context.Background(), CollectOptions{
		Repository: "acme/widgets", RunID: 900, RunAttempt: 2, OutputDir: output, Runner: fake.handle,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Context.Fork || result.Context.HeadRepository != "fork/widgets" {
		t.Fatalf("fork context = %+v", result.Context)
	}
	if result.Context.Repository != "acme/widgets" || result.Context.BaseRef != "main" {
		t.Fatalf("base repository provenance was replaced by fork: %+v", result.Context)
	}
	raw, err := os.ReadFile(filepath.Join(output, "context.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"fork": true`) || !strings.Contains(string(raw), `"headRepository": "fork/widgets"`) {
		t.Fatalf("fork provenance not persisted: %s", raw)
	}
}

func forkPullRequestFixture(number int) map[string]any {
	return map[string]any{
		"number": number,
		"base": map[string]any{
			"ref":  "main",
			"sha":  strings.Repeat("b", 40),
			"repo": map[string]any{"full_name": "acme/widgets"},
		},
		"head": map[string]any{
			"ref":  "feat/change",
			"sha":  strings.Repeat("a", 40),
			"repo": map[string]any{"full_name": "fork/widgets", "fork": true},
		},
	}
}

func TestCollectForkPullRequestFallbackDiscovery(t *testing.T) {
	setupFork := func(t *testing.T) *fakeCollectGitHub {
		t.Helper()
		fake := newFakeCollectGitHub(t)
		fake.run["pull_requests"] = []any{}
		fake.run["head_repository"] = map[string]any{"full_name": "fork/widgets", "fork": true}
		fake.run["repository"] = map[string]any{"full_name": "acme/widgets"}
		return fake
	}
	collect := func(t *testing.T, fake *fakeCollectGitHub) (CollectResult, error) {
		t.Helper()
		return Collect(context.Background(), CollectOptions{
			Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
			OutputDir: filepath.Join(t.TempDir(), "evidence"), Runner: fake.handle,
		})
	}

	t.Run("commit association lookup", func(t *testing.T) {
		fake := setupFork(t)
		fake.commitPulls = []map[string]any{forkPullRequestFixture(77)}
		result, err := collect(t, fake)
		if err != nil {
			t.Fatal(err)
		}
		if result.Context.PullRequest == nil || *result.Context.PullRequest != 77 || !result.Context.Fork || result.Context.BaseSHA != strings.Repeat("b", 40) {
			t.Fatalf("discovered context = %+v", result.Context)
		}
	})

	t.Run("head branch fallback lookup", func(t *testing.T) {
		fake := setupFork(t)
		fake.headPulls = []map[string]any{forkPullRequestFixture(78)}
		result, err := collect(t, fake)
		if err != nil {
			t.Fatal(err)
		}
		if result.Context.PullRequest == nil || *result.Context.PullRequest != 78 {
			t.Fatalf("head-discovered context = %+v", result.Context)
		}
		foundHeadQuery := false
		for _, call := range fake.calls {
			if strings.Contains(call, "/pulls?") && strings.Contains(call, "head=fork%3Afeat%2Fchange") {
				foundHeadQuery = true
			}
		}
		if !foundHeadQuery {
			t.Fatalf("head fallback query not used: %+v", fake.calls)
		}
	})

	t.Run("ambiguous associations rejected", func(t *testing.T) {
		fake := setupFork(t)
		fake.commitPulls = []map[string]any{forkPullRequestFixture(77), forkPullRequestFixture(78)}
		if _, err := collect(t, fake); err == nil || !strings.Contains(err.Error(), "ambiguous") {
			t.Fatalf("expected ambiguous pull request failure, got %v", err)
		}
	})

	t.Run("no associations rejected", func(t *testing.T) {
		fake := setupFork(t)
		if _, err := collect(t, fake); err == nil || !strings.Contains(err.Error(), "missing") {
			t.Fatalf("expected missing pull request provenance failure, got %v", err)
		}
	})

	t.Run("discovery API failure fails closed", func(t *testing.T) {
		fake := setupFork(t)
		fake.failURL = "/pulls"
		if _, err := collect(t, fake); err == nil || !strings.Contains(err.Error(), "pull request") {
			t.Fatalf("expected discovery API failure, got %v", err)
		}
	})

	t.Run("override supplies complete provenance without discovery", func(t *testing.T) {
		fake := setupFork(t)
		number := 79
		result, err := Collect(context.Background(), CollectOptions{
			Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
			OutputDir: filepath.Join(t.TempDir(), "evidence"), Runner: fake.handle,
			Context: Context{PullRequest: &number, BaseRef: "main", BaseSHA: strings.Repeat("b", 40)},
		})
		if err != nil {
			t.Fatal(err)
		}
		if result.Context.PullRequest == nil || *result.Context.PullRequest != 79 {
			t.Fatalf("override context = %+v", result.Context)
		}
		for _, call := range fake.calls {
			if strings.Contains(call, "/pulls?") {
				t.Fatalf("complete override should not call discovery API: %s", call)
			}
		}
	})
}

func TestCollectRejectsUntrustedArtifactShapesAndOversize(t *testing.T) {
	t.Run("symlink", func(t *testing.T) {
		fake := newFakeCollectGitHub(t)
		fake.artifactZip[11] = buildZip(t, []zipEntry{{name: "link.txt", content: "/etc/hostname", mode: os.ModeSymlink | 0o777}})
		config := &Config{Artifacts: []ArtifactMapping{{Name: "shots", Path: "screenshots"}}}
		_, err := Collect(context.Background(), CollectOptions{
			Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
			OutputDir: filepath.Join(t.TempDir(), "evidence"), Config: config, Runner: fake.handle,
		})
		if !errors.Is(err, artifact.ErrIncompatible) || !strings.Contains(err.Error(), "symbolic link") {
			t.Fatalf("expected incompatible symlink rejection, got %v", err)
		}
	})
	t.Run("unsafe zip path", func(t *testing.T) {
		for _, name := range []string{"../escape.txt", "/absolute.txt", "dir\\file.txt"} {
			fake := newFakeCollectGitHub(t)
			fake.artifactZip[11] = buildZip(t, []zipEntry{{name: name, content: "x"}})
			config := &Config{Artifacts: []ArtifactMapping{{Name: "shots", Path: "screenshots"}}}
			_, err := Collect(context.Background(), CollectOptions{
				Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
				OutputDir: filepath.Join(t.TempDir(), "evidence"), Config: config, Runner: fake.handle,
			})
			if !errors.Is(err, artifact.ErrIncompatible) || !strings.Contains(err.Error(), "unsafe path") {
				t.Fatalf("expected incompatible unsafe path rejection for %q, got %v", name, err)
			}
		}
	})
	t.Run("size metadata", func(t *testing.T) {
		fake := newFakeCollectGitHub(t)
		config := &Config{MaxArtifactBytes: 5, Artifacts: []ArtifactMapping{{Name: "coverage", File: "coverage.out"}}}
		_, err := Collect(context.Background(), CollectOptions{
			Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
			OutputDir: filepath.Join(t.TempDir(), "evidence"), Config: config, Runner: fake.handle,
		})
		if !errors.Is(err, artifact.ErrIncompatible) || !strings.Contains(err.Error(), "exceeds configured limit") {
			t.Fatalf("expected incompatible size rejection, got %v", err)
		}
	})
	t.Run("uncompressed size", func(t *testing.T) {
		fake := newFakeCollectGitHub(t)
		fake.artifactZip[11] = buildZip(t, []zipEntry{{name: "big.bin", content: strings.Repeat("x", 20)}})
		config := &Config{MaxArtifactBytes: 10, Artifacts: []ArtifactMapping{{Name: "shots", Path: "screenshots"}}}
		_, err := Collect(context.Background(), CollectOptions{
			Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
			OutputDir: filepath.Join(t.TempDir(), "evidence"), Config: config, Runner: fake.handle,
		})
		if !errors.Is(err, artifact.ErrIncompatible) || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("expected incompatible uncompressed size rejection, got %v", err)
		}
	})
	t.Run("ambiguous artifacts", func(t *testing.T) {
		fake := newFakeCollectGitHub(t)
		fake.artifacts = append(fake.artifacts, map[string]any{"id": 18, "name": "coverage", "size_in_bytes": 10, "expired": false, "created_at": "2026-12-28T10:00:40Z"})
		fake.artifactZip[18] = fake.artifactZip[10]
		config := &Config{Artifacts: []ArtifactMapping{{Name: "coverage", File: "coverage.out"}}}
		_, err := Collect(context.Background(), CollectOptions{
			Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
			OutputDir: filepath.Join(t.TempDir(), "evidence"), Config: config, Runner: fake.handle,
		})
		if !errors.Is(err, artifact.ErrIncompatible) || !strings.Contains(err.Error(), "multiple non-expired artifacts") {
			t.Fatalf("expected incompatible ambiguous artifact rejection, got %v", err)
		}
	})
	t.Run("ambiguous file", func(t *testing.T) {
		fake := newFakeCollectGitHub(t)
		fake.artifactZip[10] = buildZip(t, []zipEntry{
			{name: "coverage.out", content: "a"},
			{name: "nested/coverage.out", content: "b"},
		})
		config := &Config{Artifacts: []ArtifactMapping{{Name: "coverage", File: "coverage.out"}}}
		_, err := Collect(context.Background(), CollectOptions{
			Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
			OutputDir: filepath.Join(t.TempDir(), "evidence"), Config: config, Runner: fake.handle,
		})
		if !errors.Is(err, artifact.ErrIncompatible) || !strings.Contains(err.Error(), "expected at most one") {
			t.Fatalf("expected incompatible ambiguous file rejection, got %v", err)
		}
	})
	t.Run("missing attempt start", func(t *testing.T) {
		fake := newFakeCollectGitHub(t)
		delete(fake.run, "run_started_at")
		_, err := Collect(context.Background(), CollectOptions{
			Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
			OutputDir: filepath.Join(t.TempDir(), "evidence"), Runner: fake.handle,
		})
		if err == nil || !strings.Contains(err.Error(), "run_started_at") {
			t.Fatalf("expected attempt scoping failure, got %v", err)
		}
	})
	t.Run("next attempt start invalid", func(t *testing.T) {
		fake := newFakeCollectGitHub(t)
		attemptOne := cloneMap(t, fake.run)
		attemptOne["run_attempt"] = 1
		attemptOne["run_started_at"] = "2026-12-28T09:00:00Z"
		fake.extraAttempts[1] = attemptOne
		fake.run["run_started_at"] = ""
		_, err := Collect(context.Background(), CollectOptions{
			Repository: "acme/widgets", RunID: 900, RunAttempt: 1,
			OutputDir: filepath.Join(t.TempDir(), "evidence"), Runner: fake.handle,
		})
		if err == nil || !strings.Contains(err.Error(), "next attempt") {
			t.Fatalf("expected next attempt start failure, got %v", err)
		}
	})
	t.Run("artifact download failure", func(t *testing.T) {
		fake := newFakeCollectGitHub(t)
		fake.artifactZipError[10] = fmt.Errorf("HTTP 500")
		config := &Config{Artifacts: []ArtifactMapping{{Name: "coverage", File: "coverage.out"}}}
		_, err := Collect(context.Background(), CollectOptions{
			Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
			OutputDir: filepath.Join(t.TempDir(), "evidence"), Config: config, Runner: fake.handle,
		})
		if !errors.Is(err, artifact.ErrDownload) || !strings.Contains(err.Error(), "download artifact coverage") {
			t.Fatalf("expected artifact download failure, got %v", err)
		}
	})
	t.Run("corrupt archive", func(t *testing.T) {
		fake := newFakeCollectGitHub(t)
		fake.artifactZip[10] = []byte("not-a-zip")
		config := &Config{Artifacts: []ArtifactMapping{{Name: "coverage", File: "coverage.out"}}}
		_, err := Collect(context.Background(), CollectOptions{
			Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
			OutputDir: filepath.Join(t.TempDir(), "evidence"), Config: config, Runner: fake.handle,
		})
		if !errors.Is(err, artifact.ErrIncompatible) || !strings.Contains(err.Error(), "open artifact archive") {
			t.Fatalf("expected incompatible archive error, got %v", err)
		}
	})
	t.Run("ambiguous attempt boundary", func(t *testing.T) {
		fake := newFakeCollectGitHub(t)
		attemptOne := cloneMap(t, fake.run)
		attemptOne["run_attempt"] = 1
		attemptOne["run_started_at"] = "2026-12-28T09:00:00Z"
		fake.extraAttempts[1] = attemptOne
		fake.run["run_started_at"] = "2026-12-28T09:00:00Z"
		_, err := Collect(context.Background(), CollectOptions{
			Repository: "acme/widgets", RunID: 900, RunAttempt: 1,
			OutputDir: filepath.Join(t.TempDir(), "evidence"), Runner: fake.handle,
		})
		if !errors.Is(err, runattempt.ErrAmbiguousBoundary) {
			t.Fatalf("expected ambiguous boundary error, got %v", err)
		}
	})
}

func TestCollectRevalidatesAttemptMetadataAfterEnumeration(t *testing.T) {
	fake := newFakeCollectGitHub(t)
	changed := false
	attemptThree := cloneMap(t, fake.run)
	attemptThree["run_attempt"] = 3
	attemptThree["run_started_at"] = "2026-12-28T11:00:00Z"
	fake.onArtifacts = func() {
		if changed {
			return
		}
		changed = true
		fake.latestRun["run_attempt"] = 3
		fake.extraAttempts[3] = attemptThree
	}
	_, err := Collect(context.Background(), CollectOptions{
		Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
		OutputDir: filepath.Join(t.TempDir(), "evidence"), Runner: fake.handle,
	})
	if !errors.Is(err, runattempt.ErrAttemptChanged) {
		t.Fatalf("expected concurrent rerun error, got %v", err)
	}
}

func TestCollectPropagatesLocalFilesystemFailure(t *testing.T) {
	root := t.TempDir()
	blockingFile := filepath.Join(root, "not-a-directory")
	if err := os.WriteFile(blockingFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	fake := newFakeCollectGitHub(t)
	_, err := Collect(context.Background(), CollectOptions{
		Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
		OutputDir: filepath.Join(blockingFile, "evidence"), Runner: fake.handle,
	})
	if !errors.Is(err, artifact.ErrFilesystem) {
		t.Fatalf("expected filesystem error, got %v", err)
	}
}

func TestCollectPreservesFailedRunReporting(t *testing.T) {
	fake := newFakeCollectGitHub(t)
	fake.run["conclusion"] = "failure"
	result, err := Collect(context.Background(), CollectOptions{
		Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
		OutputDir: filepath.Join(t.TempDir(), "evidence"), Runner: fake.handle,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Run.Conclusion != "failure" || result.Context.Conclusion != "failure" {
		t.Fatalf("failed run reporting changed: run=%+v context=%+v", result.Run, result.Context)
	}
}

func TestCollectRejectsIncompleteOrDuplicateArtifactEnumeration(t *testing.T) {
	t.Run("incomplete pagination", func(t *testing.T) {
		fake := newFakeCollectGitHub(t)
		fake.artifactPage = func(page int) ([]byte, error) {
			if page == 1 {
				items := make([]map[string]any, 0, 100)
				for index := range 100 {
					items = append(items, map[string]any{
						"id": index + 1, "name": fmt.Sprintf("artifact-%d", index), "expired": false,
						"created_at": "2026-12-28T10:00:30Z",
					})
				}
				return json.Marshal(map[string]any{"total_count": 150, "artifacts": items})
			}
			return []byte(`{"total_count":150,"artifacts":[]}`), nil
		}
		_, err := Collect(context.Background(), CollectOptions{
			Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
			OutputDir: filepath.Join(t.TempDir(), "evidence"), Runner: fake.handle,
		})
		if !errors.Is(err, ghapi.ErrIncomplete) {
			t.Fatalf("expected incomplete enumeration error, got %v", err)
		}
	})
	t.Run("duplicate artifact ids", func(t *testing.T) {
		fake := newFakeCollectGitHub(t)
		fake.artifacts = append(fake.artifacts, cloneMap(t, fake.artifacts[0]))
		_, err := Collect(context.Background(), CollectOptions{
			Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
			OutputDir: filepath.Join(t.TempDir(), "evidence"), Runner: fake.handle,
		})
		if !errors.Is(err, ghapi.ErrIncomplete) {
			t.Fatalf("expected duplicate enumeration error, got %v", err)
		}
	})
}

func TestCollectFetchesOptionalSonarEvidence(t *testing.T) {
	var queries []url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.Query())
		switch r.URL.Path {
		case "/api/qualitygates/project_status":
			io.WriteString(w, `{"projectStatus":{"status":"OK"}}`)
		case "/api/project_analyses/search":
			io.WriteString(w, `{"analyses":[]}`)
		case "/api/project_pull_requests/list":
			io.WriteString(w, `{"pullRequests":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	config := &Config{Sonar: &SonarConfig{Provider: ProviderSonarCloud, Job: "quality", ProjectKey: "acme_widgets"}}

	t.Run("pull request", func(t *testing.T) {
		fake := newFakeCollectGitHub(t)
		queries = nil
		output := filepath.Join(t.TempDir(), "evidence")
		var stdout strings.Builder
		if _, err := Collect(context.Background(), CollectOptions{
			Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
			OutputDir: output, Config: config, Runner: fake.handle,
			HTTPClient: server.Client(), SonarBaseURL: server.URL, Out: &stdout,
		}); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"sonar-gate.json", "sonar-analyses.json", "sonar-pull-requests.json"} {
			if _, err := os.Stat(filepath.Join(output, name)); err != nil {
				t.Errorf("missing %s: %v", name, err)
			}
		}
		if len(queries) != 3 {
			t.Fatalf("queries = %v", queries)
		}
		for _, query := range queries[:2] {
			if query.Get("pullRequest") != "61" {
				t.Errorf("query missing PR context: %v", query)
			}
		}
		if queries[0].Get("projectKey") != "acme_widgets" || queries[1].Get("project") != "acme_widgets" || queries[2].Get("project") != "acme_widgets" {
			t.Fatalf("sonar query parameters = %v", queries)
		}
	})

	t.Run("branch", func(t *testing.T) {
		fake := newFakeCollectGitHub(t)
		delete(fake.run, "pull_requests")
		fake.run["event"] = "push"
		fake.run["head_branch"] = "main"
		queries = nil
		output := filepath.Join(t.TempDir(), "evidence")
		if _, err := Collect(context.Background(), CollectOptions{
			Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
			OutputDir: output, Config: config, Runner: fake.handle,
			HTTPClient: server.Client(), SonarBaseURL: server.URL,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(output, "sonar-pull-requests.json")); !os.IsNotExist(err) {
			t.Fatal("branch run must not fetch pull request evidence")
		}
		if len(queries) != 2 {
			t.Fatalf("branch queries = %v", queries)
		}
		for _, query := range queries {
			if query.Get("branch") != "main" || query.Get("pullRequest") != "" {
				t.Errorf("branch query context = %v", query)
			}
		}
	})

	t.Run("failure and invalid json warn without fabricating files", func(t *testing.T) {
		for name, handler := range map[string]http.HandlerFunc{
			"http error":       func(w http.ResponseWriter, r *http.Request) { http.Error(w, "boom", http.StatusInternalServerError) },
			"invalid json":     func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "not-json") },
			"connection error": nil,
		} {
			t.Run(name, func(t *testing.T) {
				fake := newFakeCollectGitHub(t)
				targetURL := "http://127.0.0.1:1"
				var client *http.Client
				if handler != nil {
					failureServer := httptest.NewServer(handler)
					defer failureServer.Close()
					targetURL = failureServer.URL
					client = failureServer.Client()
				}
				output := filepath.Join(t.TempDir(), "evidence")
				var stdout strings.Builder
				if _, err := Collect(context.Background(), CollectOptions{
					Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
					OutputDir: output, Config: config, Runner: fake.handle,
					HTTPClient: client, SonarBaseURL: targetURL, Out: &stdout,
				}); err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(stdout.String(), "warning:") {
					t.Fatalf("expected warning output, got %q", stdout.String())
				}
				for _, file := range []string{"sonar-gate.json", "sonar-analyses.json", "sonar-pull-requests.json"} {
					if _, err := os.Stat(filepath.Join(output, file)); !os.IsNotExist(err) {
						t.Errorf("failed sonar fetch left %s behind", file)
					}
				}
			})
		}
	})
}

func TestCollectSonarRetriesOnlyTransientErrors(t *testing.T) {
	retrySleep := func(context.Context, time.Duration) error { return nil }
	config := &Config{Sonar: &SonarConfig{Provider: ProviderSonarCloud, Job: "quality", ProjectKey: "acme_widgets"}}

	t.Run("transient failure retries then succeeds", func(t *testing.T) {
		var mu sync.Mutex
		attempts := map[string]int{}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			attempts[r.URL.Path]++
			attempt := attempts[r.URL.Path]
			mu.Unlock()
			if r.URL.Path == "/api/qualitygates/project_status" && attempt == 1 {
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
				return
			}
			switch r.URL.Path {
			case "/api/qualitygates/project_status":
				io.WriteString(w, `{"projectStatus":{"status":"OK"}}`)
			case "/api/project_analyses/search":
				io.WriteString(w, `{"analyses":[]}`)
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()
		fake := newFakeCollectGitHub(t)
		delete(fake.run, "pull_requests")
		fake.run["event"] = "push"
		fake.run["head_branch"] = "main"
		output := filepath.Join(t.TempDir(), "evidence")
		var stdout strings.Builder
		if _, err := Collect(context.Background(), CollectOptions{
			Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
			OutputDir: output, Config: config, Runner: fake.handle,
			HTTPClient: server.Client(), SonarBaseURL: server.URL, Out: &stdout,
			retrySleep: retrySleep,
		}); err != nil {
			t.Fatal(err)
		}
		if attempts["/api/qualitygates/project_status"] != 2 || attempts["/api/project_analyses/search"] != 1 {
			t.Fatalf("attempts = %v", attempts)
		}
		if strings.Contains(stdout.String(), "warning:") {
			t.Fatalf("successful retry should not warn: %s", stdout.String())
		}
		if _, err := os.Stat(filepath.Join(output, "sonar-gate.json")); err != nil {
			t.Fatalf("sonar gate evidence missing: %v", err)
		}
	})

	t.Run("auth failure is explicit and not retried", func(t *testing.T) {
		attempts := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			attempts++
			http.Error(w, "bad credentials", http.StatusUnauthorized)
		}))
		defer server.Close()
		fake := newFakeCollectGitHub(t)
		delete(fake.run, "pull_requests")
		fake.run["event"] = "push"
		fake.run["head_branch"] = "main"
		output := filepath.Join(t.TempDir(), "evidence")
		var stdout strings.Builder
		if _, err := Collect(context.Background(), CollectOptions{
			Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
			OutputDir: output, Config: config, Runner: fake.handle,
			HTTPClient: server.Client(), SonarBaseURL: server.URL, Out: &stdout,
			retrySleep: retrySleep,
		}); err != nil {
			t.Fatal(err)
		}
		if attempts != 2 {
			t.Fatalf("auth failure should be requested once per endpoint (2 endpoints), got %d", attempts)
		}
		if !strings.Contains(stdout.String(), "non-retryable authentication") {
			t.Fatalf("expected explicit non-retryable auth diagnostic, got %s", stdout.String())
		}
		if _, err := os.Stat(filepath.Join(output, "sonar-gate.json")); !os.IsNotExist(err) {
			t.Fatal("auth failure must not fabricate sonar evidence")
		}
	})
}

type recoveryRoundTripFunc func(*http.Request) (*http.Response, error)

func (fn recoveryRoundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

type recoveryErrorReadCloser struct{}

func (recoveryErrorReadCloser) Read([]byte) (int, error) { return 0, errors.New("read failed") }
func (recoveryErrorReadCloser) Close() error             { return nil }

func TestFetchSonarErrorBranchesAndDefaultBase(t *testing.T) {
	config := &Config{Sonar: &SonarConfig{Provider: ProviderSonarCloud, Job: "quality", ProjectKey: "acme_widgets"}}
	validClient := &http.Client{Transport: recoveryRoundTripFunc(func(request *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
			Request:    request,
		}, nil
	})}
	outputDir := t.TempDir()
	if err := fetchSonarEvidence(context.Background(), CollectOptions{
		Config: config, HTTPClient: validClient,
	}, outputDir, Context{Ref: "main"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sonar-gate.json", "sonar-analyses.json"} {
		if _, err := os.Stat(filepath.Join(outputDir, name)); err != nil {
			t.Fatalf("default-base sonar evidence missing %s: %v", name, err)
		}
	}

	outputFile := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(outputFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := fetchSonarEvidence(context.Background(), CollectOptions{
		Config: config, HTTPClient: validClient,
	}, outputFile, Context{Ref: "main"}); err == nil {
		t.Fatal("write failure should be returned")
	}

	if _, ok := fetchSonarDocument(context.Background(), CollectOptions{
		Config: config, HTTPClient: validClient,
	}, "http://[::1"); ok {
		t.Fatal("invalid request URL must not produce evidence")
	}
	readErrorClient := &http.Client{Transport: recoveryRoundTripFunc(func(request *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       recoveryErrorReadCloser{},
			Request:    request,
		}, nil
	})}
	if _, ok := fetchSonarDocument(context.Background(), CollectOptions{
		Config: config, HTTPClient: readErrorClient,
	}, "http://example.test/sonar"); ok {
		t.Fatal("response read failure must not produce evidence")
	}
}
