package reporting

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type fakeCollectGitHub struct {
	t             *testing.T
	dir           string
	run           map[string]any
	latestRun     map[string]any
	jobs          []map[string]any
	artifacts     []map[string]any
	checks        []map[string]any
	artifactTrees map[string]string
	calls         []string
	failURL       string
}

func newFakeCollectGitHub(t *testing.T, dir string) *fakeCollectGitHub {
	t.Helper()
	fake := &fakeCollectGitHub{
		t: t, dir: dir,
		artifactTrees: map[string]string{},
		run: map[string]any{
			"id": 900, "run_attempt": 2,
			"html_url": "https://github.com/acme/widgets/actions/runs/900",
			"event":    "pull_request", "name": "ci", "display_title": "PR change",
			"status": "completed", "conclusion": "success",
			"head_sha": strings.Repeat("a", 40), "head_branch": "feat/change",
			"run_started_at": "2026-12-28T10:00:00Z", "updated_at": "2026-12-28T10:02:00Z",
			"pull_requests": []any{map[string]any{
				"number": 61,
				"head":   map[string]any{"ref": "feat/change", "sha": strings.Repeat("a", 40)},
				"base":   map[string]any{"ref": "main", "sha": strings.Repeat("b", 40)},
			}},
		},
		latestRun: map[string]any{"id": 900, "run_attempt": 2},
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
	files := map[string]map[string]string{
		"coverage":         {"coverage.out": "mode: atomic\nexample/a.go:1.1,2.1 1 1\n"},
		"shots":            {"viewer/desktop/state.png": "png"},
		"missing-file":     {"other.txt": "x"},
		"expired-artifact": {"value.txt": "expired"},
		"old-artifact":     {"value.txt": "old"},
	}
	for name, entries := range files {
		root := filepath.Join(dir, "trees", name)
		for relative, content := range entries {
			path := filepath.Join(root, filepath.FromSlash(relative))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		fake.artifactTrees[name] = root
	}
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

func queryPage(args string) int {
	parsed, err := url.Parse("https://example.test/?" + strings.SplitN(args, "?", 2)[1])
	if err != nil {
		return 1
	}
	page, err := strconv.Atoi(parsed.Query().Get("page"))
	if err != nil || page < 1 {
		return 1
	}
	return page
}

func copyTreeForTest(source, destination string) error {
	return filepath.WalkDir(source, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(source, path)
		target := filepath.Join(destination, relative)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		}
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

func (fake *fakeCollectGitHub) handle(ctx context.Context, args ...string) ([]byte, error) {
	fake.calls = append(fake.calls, strings.Join(args, " "))
	if fake.failURL != "" && strings.Contains(strings.Join(args, " "), fake.failURL) {
		return nil, fmt.Errorf("gh: HTTP 500 ghp_secretvalue")
	}
	if args[0] == "api" {
		endpoint := args[1]
		switch {
		case strings.Contains(endpoint, "/jobs?"):
			return pageJSON(fake.t, fake.jobs, "jobs", "total_count", queryPage(endpoint)), nil
		case strings.Contains(endpoint, "/artifacts?"):
			return pageJSON(fake.t, fake.artifacts, "artifacts", "total_count", queryPage(endpoint)), nil
		case strings.Contains(endpoint, "/check-runs?"):
			return pageJSON(fake.t, fake.checks, "check_runs", "total_count", queryPage(endpoint)), nil
		case strings.HasSuffix(endpoint, "/actions/runs/900"):
			return json.Marshal(fake.latestRun)
		case strings.Contains(endpoint, "/actions/runs/900/attempts/2"):
			return json.Marshal(fake.run)
		default:
			return nil, fmt.Errorf("unexpected api endpoint %s", endpoint)
		}
	}
	if args[0] == "run" && args[1] == "download" {
		name, target := "", ""
		for index := 0; index < len(args); index++ {
			switch args[index] {
			case "--name":
				name = args[index+1]
			case "--dir":
				target = args[index+1]
			}
		}
		source, ok := fake.artifactTrees[name]
		if !ok {
			return nil, fmt.Errorf("artifact %s unavailable", name)
		}
		if err := copyTreeForTest(source, target); err != nil {
			return nil, err
		}
		return nil, nil
	}
	return nil, fmt.Errorf("unexpected gh args %v", args)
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
	fake := newFakeCollectGitHub(t, root)
	output := filepath.Join(root, "evidence")
	result, err := Collect(context.Background(), CollectOptions{
		Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
		OutputDir: output, Config: testCollectConfig(), Runner: fake.handle,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Run.ID != 900 || result.Run.Attempt != 2 || result.Context.PullRequest == nil || *result.Context.PullRequest != 61 {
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
	if contextValue.BaseRef != "main" || contextValue.BaseSHA != strings.Repeat("b", 40) || contextValue.Lane != "source" {
		t.Fatalf("context = %+v", contextValue)
	}
}

func TestCollectResolvesLatestAttemptAndPaginates(t *testing.T) {
	root := t.TempDir()
	fake := newFakeCollectGitHub(t, root)
	fake.checks = make([]map[string]any, 101)
	for index := range fake.checks {
		fake.checks[index] = map[string]any{"id": index + 1, "name": fmt.Sprintf("check-%d", index), "status": "completed", "conclusion": "success"}
	}
	fake.jobs = make([]map[string]any, 101)
	for index := range fake.jobs {
		fake.jobs[index] = map[string]any{"id": index + 1, "name": fmt.Sprintf("job-%d", index), "status": "completed", "conclusion": "success"}
	}
	fake.artifacts = make([]map[string]any, 101)
	for index := range fake.artifacts {
		fake.artifacts[index] = map[string]any{"id": index + 1, "name": fmt.Sprintf("artifact-%d", index), "expired": false, "created_at": "2026-12-28T10:00:30Z"}
	}
	output := filepath.Join(root, "evidence")
	if _, err := Collect(context.Background(), CollectOptions{
		Repository: "acme/widgets", RunID: 900, OutputDir: output, Runner: fake.handle,
	}); err != nil {
		t.Fatal(err)
	}
	foundLatest := false
	for _, call := range fake.calls {
		if strings.Contains(call, "actions/runs/900") && !strings.Contains(call, "attempts") && !strings.Contains(call, "jobs") && !strings.Contains(call, "artifacts") {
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
	for _, endpoint := range []string{"attempts/2", "/jobs?", "/artifacts?", "/check-runs?"} {
		t.Run(endpoint, func(t *testing.T) {
			root := t.TempDir()
			fake := newFakeCollectGitHub(t, root)
			fake.failURL = endpoint
			_, err := Collect(context.Background(), CollectOptions{
				Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
				OutputDir: filepath.Join(root, "evidence"), Runner: fake.handle,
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
			root := t.TempDir()
			fake := newFakeCollectGitHub(t, root)
			if testCase.mutate != nil {
				testCase.mutate(fake)
			}
			opts := CollectOptions{
				Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
				OutputDir: filepath.Join(root, "evidence"), Runner: fake.handle,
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
	root := t.TempDir()
	fake := newFakeCollectGitHub(t, root)
	pr := 61
	output := filepath.Join(root, "evidence")
	if _, err := Collect(context.Background(), CollectOptions{
		Repository: "acme/widgets", RunID: 900, RunAttempt: 2, OutputDir: output, Runner: fake.handle,
		Context: Context{
			Event: "pull_request", Ref: "feat/change", HeadSHA: strings.Repeat("a", 40),
			BaseRef: "main", BaseSHA: strings.Repeat("B", 40), PullRequest: &pr,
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

	pushRoot := t.TempDir()
	pushFake := newFakeCollectGitHub(t, pushRoot)
	delete(pushFake.run, "pull_requests")
	pushFake.run["event"] = "push"
	pushFake.run["head_branch"] = "main"
	pushOutput := filepath.Join(pushRoot, "evidence")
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
	if err := json.Unmarshal(raw, &contextValue); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &pushContext); err != nil {
		t.Fatal(err)
	}
	if pushContext.BaseRef != "main" || pushContext.BaseSHA != strings.Repeat("a", 40) || pushContext.PullRequest != nil {
		t.Fatalf("push context = %+v", pushContext)
	}
}

func TestCollectRejectsUntrustedArtifactShapesAndOversize(t *testing.T) {
	t.Run("symlink", func(t *testing.T) {
		root := t.TempDir()
		fake := newFakeCollectGitHub(t, root)
		source := filepath.Join(root, "trees", "shots", "link.txt")
		if err := os.Symlink("/etc/hostname", source); err != nil {
			t.Fatal(err)
		}
		config := &Config{Artifacts: []ArtifactMapping{{Name: "shots", Path: "screenshots"}}}
		_, err := Collect(context.Background(), CollectOptions{
			Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
			OutputDir: filepath.Join(root, "evidence"), Config: config, Runner: fake.handle,
		})
		if err == nil || !strings.Contains(err.Error(), "symbolic link") {
			t.Fatalf("expected symlink rejection, got %v", err)
		}
	})
	t.Run("size metadata", func(t *testing.T) {
		root := t.TempDir()
		fake := newFakeCollectGitHub(t, root)
		config := &Config{MaxArtifactBytes: 5, Artifacts: []ArtifactMapping{{Name: "coverage", File: "coverage.out"}}}
		_, err := Collect(context.Background(), CollectOptions{
			Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
			OutputDir: filepath.Join(root, "evidence"), Config: config, Runner: fake.handle,
		})
		if err == nil || !strings.Contains(err.Error(), "exceeds configured limit") {
			t.Fatalf("expected size rejection, got %v", err)
		}
	})
	t.Run("ambiguous file", func(t *testing.T) {
		root := t.TempDir()
		fake := newFakeCollectGitHub(t, root)
		source := filepath.Join(root, "trees", "coverage", "nested", "coverage.out")
		if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(source, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		config := &Config{Artifacts: []ArtifactMapping{{Name: "coverage", File: "coverage.out"}}}
		_, err := Collect(context.Background(), CollectOptions{
			Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
			OutputDir: filepath.Join(root, "evidence"), Config: config, Runner: fake.handle,
		})
		if err == nil || !strings.Contains(err.Error(), "expected at most one") {
			t.Fatalf("expected ambiguous file rejection, got %v", err)
		}
	})
	t.Run("missing attempt start", func(t *testing.T) {
		root := t.TempDir()
		fake := newFakeCollectGitHub(t, root)
		delete(fake.run, "run_started_at")
		_, err := Collect(context.Background(), CollectOptions{
			Repository: "acme/widgets", RunID: 900, RunAttempt: 2,
			OutputDir: filepath.Join(root, "evidence"), Runner: fake.handle,
		})
		if err == nil || !strings.Contains(err.Error(), "run_started_at") {
			t.Fatalf("expected attempt scoping failure, got %v", err)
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
		root := t.TempDir()
		fake := newFakeCollectGitHub(t, root)
		queries = nil
		output := filepath.Join(root, "evidence")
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
		root := t.TempDir()
		fake := newFakeCollectGitHub(t, root)
		delete(fake.run, "pull_requests")
		fake.run["event"] = "push"
		fake.run["head_branch"] = "main"
		queries = nil
		output := filepath.Join(root, "evidence")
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
				root := t.TempDir()
				fake := newFakeCollectGitHub(t, root)
				targetURL := "http://127.0.0.1:1"
				var client *http.Client
				if handler != nil {
					failureServer := httptest.NewServer(handler)
					defer failureServer.Close()
					targetURL = failureServer.URL
					client = failureServer.Client()
				}
				output := filepath.Join(root, "evidence")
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
