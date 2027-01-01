package release

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	testReleaseID int64  = 500898224
	testSHA       string = "6f56319f224877e3b26329c3cdcaf08f4ea29a9d"
	testOtherSHA  string = "1111111111111111111111111111111111111111"
	testTagObjSHA string = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

func TestResolveRepositoryDispatchUsesReleaseIDForDraft(t *testing.T) {
	t.Parallel()
	m := newMockGitHub(t)
	setupValidRelease(m, testReleaseID, "v0.1.0", testSHA, true)
	client := newTestClient(t, m, nil)

	plan := mustPlan(t, client, ResolveRequest{
		Event:       EventRepositoryDispatch,
		Tag:         "v0.1.0",
		ReleaseID:   "500898224",
		ExpectedSHA: testSHA,
	})
	if plan.Mode != ModePublishExisting || plan.ReleaseID != testReleaseID || plan.Tag != "v0.1.0" || plan.SHA != testSHA || plan.Prerelease || !plan.Draft {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	requests := m.requestsSnapshot()
	paths := requestPaths(requests)
	foundByID := false
	for _, path := range paths {
		if strings.Contains(path, "/releases/tags/") {
			t.Errorf("draft lookup must not call release-by-tag endpoint: %v", paths)
		}
		if path == "GET /repos/"+testRepo+"/releases/500898224" {
			foundByID = true
		}
	}
	if !foundByID {
		t.Fatalf("expected release lookup by ID, got requests: %v", paths)
	}
}

func TestResolveRepositoryDispatchRejectsInconsistentState(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		setup   func(*mockGitHub)
		request ResolveRequest
		want    string
	}{
		{
			name:    "wrong expected sha",
			request: ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: testOtherSHA},
			want:    "expected",
		},
		{
			name:    "release tag mismatch",
			request: ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.1", ReleaseID: "500898224", ExpectedSHA: testSHA},
			want:    "does not match expected tag",
		},
		{
			name:    "invalid tag",
			request: ResolveRequest{Event: EventRepositoryDispatch, Tag: "latest", ReleaseID: "500898224", ExpectedSHA: testSHA},
			want:    "invalid release tag",
		},
		{
			name:    "invalid sha",
			request: ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: "abc"},
			want:    "valid 40-character lowercase commit SHA",
		},
		{
			name:    "missing release id",
			request: ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ExpectedSHA: testSHA},
			want:    "requires a positive release_id",
		},
		{
			name:    "invalid release id",
			request: ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "abc", ExpectedSHA: testSHA},
			want:    "release_id must be a positive integer",
		},
		{
			name:    "prerelease tag on stable dispatch",
			request: ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0-rc.1", ReleaseID: "500898224", ExpectedSHA: testSHA},
			want:    "only supports stable release tags",
		},
		{
			name:    "missing release",
			setup:   func(_ *mockGitHub) {},
			request: ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "999", ExpectedSHA: testSHA},
			want:    "release ID 999 was not found",
		},
		{
			name: "wrong release prerelease flag",
			setup: func(m *mockGitHub) {
				m.releases[testReleaseID].Prerelease = true
			},
			request: ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: testSHA},
			want:    "prerelease flag true is inconsistent",
		},
		{
			name: "wrong target commit",
			setup: func(m *mockGitHub) {
				m.releases[testReleaseID].TargetCommitish = testOtherSHA
			},
			request: ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: testSHA},
			want:    "target commit",
		},
		{
			name: "branch target commitish rejected",
			setup: func(m *mockGitHub) {
				m.releases[testReleaseID].TargetCommitish = "main"
			},
			request: ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: testSHA},
			want:    "target commit",
		},
		{
			name: "missing target commitish",
			setup: func(m *mockGitHub) {
				m.releases[testReleaseID].TargetCommitish = ""
			},
			request: ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: testSHA},
			want:    "has no target commitish",
		},
		{
			name: "missing git tag",
			setup: func(m *mockGitHub) {
				delete(m.tags, "v0.1.0")
			},
			request: ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: testSHA},
			want:    "git tag does not exist",
		},
		{
			name: "commit diverged from main",
			setup: func(m *mockGitHub) {
				m.setCompare(testSHA, "main", "diverged")
			},
			request: ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: testSHA},
			want:    "is not contained on main",
		},
		{
			name: "missing ci-success",
			setup: func(m *mockGitHub) {
				m.checks[testSHA] = nil
			},
			request: ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: testSHA},
			want:    "has no ci-success check run",
		},
		{
			name: "failed ci-success",
			setup: func(m *mockGitHub) {
				m.checks[testSHA] = nil
				m.addCheckRun(testSHA, "ci-success", testSHA, "completed", "failure", "github-actions")
			},
			request: ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: testSHA},
			want:    "has no successful completed ci-success",
		},
		{
			name: "ci-success for wrong head sha",
			setup: func(m *mockGitHub) {
				m.checks[testSHA] = nil
				m.addCheckRun(testSHA, "ci-success", testOtherSHA, "completed", "success", "github-actions")
			},
			request: ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: testSHA},
			want:    "no ci-success check run from github-actions for the exact commit",
		},
		{
			name: "ci-success from wrong app",
			setup: func(m *mockGitHub) {
				m.checks[testSHA] = nil
				m.addCheckRun(testSHA, "ci-success", testSHA, "completed", "success", "other-app")
			},
			request: ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: testSHA},
			want:    "no ci-success check run from github-actions for the exact commit",
		},
		{
			name:    "unsupported event",
			request: ResolveRequest{Event: "push", Tag: "v0.1.0"},
			want:    "unsupported release event",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := newMockGitHub(t)
			setupValidRelease(m, testReleaseID, "v0.1.0", testSHA, true)
			if tc.setup != nil {
				tc.setup(m)
			}
			client := newTestClient(t, m, nil)
			_, err := Resolve(t.Context(), client, tc.request)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Resolve error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestResolveTagSupportsAnnotatedTagsAndRejectsNonCommits(t *testing.T) {
	t.Parallel()
	t.Run("annotated tag", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidRelease(m, testReleaseID, "v0.1.0", testSHA, true)
		delete(m.tags, "v0.1.0")
		m.setAnnotatedTag("v0.1.0", testTagObjSHA, testSHA)
		client := newTestClient(t, m, nil)
		plan := mustPlan(t, client, ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: testSHA})
		if plan.SHA != testSHA {
			t.Fatalf("plan SHA = %s, want %s", plan.SHA, testSHA)
		}
	})
	t.Run("tag points at blob", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidRelease(m, testReleaseID, "v0.1.0", testSHA, true)
		delete(m.tags, "v0.1.0")
		m.setAnnotatedTag("v0.1.0", testTagObjSHA, testSHA)
		m.setTagObjectDetails(testTagObjSHA, "blob", testSHA)
		client := newTestClient(t, m, nil)
		_, err := Resolve(t.Context(), client, ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: testSHA})
		if err == nil || !strings.Contains(err.Error(), "not a commit") {
			t.Fatalf("Resolve error = %v, want non-commit rejection", err)
		}
	})
}

func TestResolveWorkflowDispatchDiscoveryAndCreation(t *testing.T) {
	t.Parallel()
	t.Run("paginated exact tag discovery resumes draft on original tag commit", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		for id := int64(1); id <= 100; id++ {
			m.addRelease(id, "v9."+strings.Repeat("0", 1)+".0", true, false, testSHA, "")
		}
		m.addRelease(500, "v0.1.0", true, false, testSHA, "notes")
		m.setLightweightTag("v0.1.0", testSHA)
		m.setCompare(testSHA, "main", "ahead")
		m.addCheckRun(testSHA, "ci-success", testSHA, "completed", "success", "github-actions")
		client := newTestClient(t, m, nil)
		plan := mustPlan(t, client, ResolveRequest{
			Event:       EventWorkflowDispatch,
			Ref:         "refs/heads/main",
			DispatchSHA: testOtherSHA,
			Tag:         "v0.1.0",
		})
		if plan.Mode != ModePublishExisting || plan.ReleaseID != 500 || plan.SHA != testSHA {
			t.Fatalf("unexpected plan: %+v", plan)
		}
		sawPageTwo := false
		for _, req := range m.requestsSnapshot() {
			if req.Path == "/repos/"+testRepo+"/releases" && req.Query.Get("page") == "2" {
				sawPageTwo = true
			}
		}
		if !sawPageTwo {
			t.Fatal("expected paginated release discovery to fetch page 2")
		}
	})
	t.Run("duplicate exact tag releases rejected", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		m.addRelease(1, "v0.1.0", true, false, testSHA, "")
		m.addRelease(2, "v0.1.0", true, false, testSHA, "")
		client := newTestClient(t, m, nil)
		_, err := Resolve(t.Context(), client, ResolveRequest{Event: EventWorkflowDispatch, Ref: "refs/heads/main", DispatchSHA: testOtherSHA, Tag: "v0.1.0"})
		if err == nil || !strings.Contains(err.Error(), "multiple releases match tag v0.1.0") {
			t.Fatalf("Resolve error = %v, want duplicate tag rejection", err)
		}
	})
	t.Run("explicit release id resolves without listing", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidRelease(m, testReleaseID, "v0.1.0", testSHA, true)
		client := newTestClient(t, m, nil)
		plan := mustPlan(t, client, ResolveRequest{Event: EventWorkflowDispatch, Ref: "refs/heads/main", DispatchSHA: testOtherSHA, Tag: "v0.1.0", ReleaseID: "500898224"})
		if plan.ReleaseID != testReleaseID || plan.Mode != ModePublishExisting {
			t.Fatalf("unexpected plan: %+v", plan)
		}
		for _, req := range m.requestsSnapshot() {
			if req.Path == "/repos/"+testRepo+"/releases" {
				t.Fatalf("explicit release_id should not list releases: %+v", req)
			}
		}
	})
	t.Run("published release verifies idempotently", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidRelease(m, testReleaseID, "v0.1.0", testSHA, false)
		m.addCheckRun(testSHA, "ci-success", testSHA, "completed", "success", "github-actions")
		client := newTestClient(t, m, nil)
		plan := mustPlan(t, client, ResolveRequest{Event: EventWorkflowDispatch, Ref: "refs/heads/main", DispatchSHA: testOtherSHA, Tag: "v0.1.0"})
		if plan.Mode != ModeVerifyPublished || plan.Draft {
			t.Fatalf("unexpected plan: %+v", plan)
		}
	})
	t.Run("ref outside main rejected before API calls", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		client := newTestClient(t, m, nil)
		_, err := Resolve(t.Context(), client, ResolveRequest{Event: EventWorkflowDispatch, Ref: "refs/heads/feature", Tag: "v0.1.0"})
		if err == nil || !strings.Contains(err.Error(), "refs/heads/main") {
			t.Fatalf("Resolve error = %v, want main ref rejection", err)
		}
		if len(m.requestsSnapshot()) != 0 {
			t.Fatalf("invalid dispatch should not call API: %v", requestPaths(m.requestsSnapshot()))
		}
	})
	t.Run("new prerelease uses dispatch commit with CI evidence", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		m.setCompare(testOtherSHA, "main", "identical")
		m.addCheckRun(testOtherSHA, "ci-success", testOtherSHA, "completed", "success", "github-actions")
		client := newTestClient(t, m, nil)
		plan := mustPlan(t, client, ResolveRequest{Event: EventWorkflowDispatch, Ref: "refs/heads/main", DispatchSHA: testOtherSHA, Tag: "v0.2.0-rc.1"})
		if plan.Mode != ModeCreatePrerelease || plan.ReleaseID != 0 || plan.SHA != testOtherSHA || !plan.Prerelease || !plan.Draft {
			t.Fatalf("unexpected plan: %+v", plan)
		}
	})
	t.Run("new stable release rejected", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		client := newTestClient(t, m, nil)
		_, err := Resolve(t.Context(), client, ResolveRequest{Event: EventWorkflowDispatch, Ref: "refs/heads/main", DispatchSHA: testOtherSHA, Tag: "v0.2.0"})
		if err == nil || !strings.Contains(err.Error(), "cannot create a new stable release") {
			t.Fatalf("Resolve error = %v, want stable creation rejection", err)
		}
	})
	t.Run("existing tag without release rejected", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		m.setLightweightTag("v0.2.0-rc.1", testOtherSHA)
		client := newTestClient(t, m, nil)
		_, err := Resolve(t.Context(), client, ResolveRequest{Event: EventWorkflowDispatch, Ref: "refs/heads/main", DispatchSHA: testOtherSHA, Tag: "v0.2.0-rc.1"})
		if err == nil || !strings.Contains(err.Error(), "exists but has no GitHub release") {
			t.Fatalf("Resolve error = %v, want orphan tag rejection", err)
		}
	})
	t.Run("explicit missing release id does not create new release", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		client := newTestClient(t, m, nil)
		_, err := Resolve(t.Context(), client, ResolveRequest{Event: EventWorkflowDispatch, Ref: "refs/heads/main", DispatchSHA: testOtherSHA, Tag: "v0.2.0-rc.1", ReleaseID: "999"})
		if err == nil || !strings.Contains(err.Error(), "release ID 999 was not found") {
			t.Fatalf("Resolve error = %v, want missing release id error", err)
		}
	})
	t.Run("new prerelease requires CI on exact dispatch commit", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		m.setCompare(testOtherSHA, "main", "ahead")
		client := newTestClient(t, m, nil)
		_, err := Resolve(t.Context(), client, ResolveRequest{Event: EventWorkflowDispatch, Ref: "refs/heads/main", DispatchSHA: testOtherSHA, Tag: "v0.2.0-rc.1"})
		if err == nil || !strings.Contains(err.Error(), "no ci-success check run") {
			t.Fatalf("Resolve error = %v, want missing CI error", err)
		}
	})
}

func TestResolveDistinguishesErrorsAndRetriesTransientFailures(t *testing.T) {
	t.Parallel()
	releasePath := "/repos/" + testRepo + "/releases/500898224"

	t.Run("permission error is not retried and does not leak token", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		m.addFault("GET", releasePath, 403, `{"message":"Resource not accessible by integration"}`)
		client := newTestClient(t, m, &bytes.Buffer{})
		_, err := Resolve(context.Background(), client, ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: testSHA})
		if err == nil || !strings.Contains(err.Error(), "authentication or authorization failed") || !strings.Contains(err.Error(), "HTTP 403") {
			t.Fatalf("Resolve error = %v, want permission classification", err)
		}
		if strings.Contains(err.Error(), "test-secret-token-value") {
			t.Fatal("error leaked API token")
		}
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Kind != KindPermission {
			t.Fatalf("expected APIError permission kind, got %#v", err)
		}
		if len(m.requestsSnapshot()) != 1 {
			t.Fatalf("permission error must not retry: %v", requestPaths(m.requestsSnapshot()))
		}
	})

	t.Run("transient read retries then succeeds", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidRelease(m, testReleaseID, "v0.1.0", testSHA, true)
		m.addFault("GET", releasePath, 500, `{"message":"internal error"}`)
		var log bytes.Buffer
		client := newTestClient(t, m, &log)
		sleeps := 0
		client.Sleep = func(_ context.Context, _ time.Duration) error { sleeps++; return nil }
		plan := mustPlan(t, client, ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: testSHA})
		if plan.ReleaseID != testReleaseID {
			t.Fatalf("unexpected plan: %+v", plan)
		}
		count := 0
		for _, req := range m.requestsSnapshot() {
			if req.Path == releasePath {
				count++
			}
		}
		if count != 2 || sleeps != 1 {
			t.Fatalf("expected one retry (requests=%d sleeps=%d)", count, sleeps)
		}
		if !strings.Contains(log.String(), "Transient release API error") {
			t.Fatalf("expected retry log, got %q", log.String())
		}
	})

	t.Run("transient retries are bounded", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidRelease(m, testReleaseID, "v0.1.0", testSHA, true)
		for range 3 {
			m.addFault("GET", releasePath, 502, `{"message":"bad gateway"}`)
		}
		client := newTestClient(t, m, nil)
		client.MaxAttempts = 3
		_, err := Resolve(context.Background(), client, ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: testSHA})
		if err == nil || !strings.Contains(err.Error(), "transient GitHub API failure") || !strings.Contains(err.Error(), "after 3 attempts") {
			t.Fatalf("Resolve error = %v, want bounded transient failure", err)
		}
		count := 0
		for _, req := range m.requestsSnapshot() {
			if req.Path == releasePath {
				count++
			}
		}
		if count != 3 {
			t.Fatalf("expected 3 attempts, got %d", count)
		}
	})

	t.Run("rate limit 403 retries", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidRelease(m, testReleaseID, "v0.1.0", testSHA, true)
		m.addFaultWithHeaders("GET", releasePath, 403, `{"message":"API rate limit exceeded"}`, map[string]string{"X-RateLimit-Remaining": "0"})
		client := newTestClient(t, m, nil)
		plan := mustPlan(t, client, ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: testSHA})
		if plan.ReleaseID != testReleaseID {
			t.Fatalf("unexpected plan: %+v", plan)
		}
		count := 0
		for _, req := range m.requestsSnapshot() {
			if req.Path == releasePath {
				count++
			}
		}
		if count != 2 {
			t.Fatalf("rate limit should retry once, got %d requests", count)
		}
	})

	t.Run("validation 422 is permanent", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		m.addFault("GET", releasePath, 422, `{"message":"Validation Failed"}`)
		client := newTestClient(t, m, nil)
		_, err := Resolve(context.Background(), client, ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: testSHA})
		if err == nil || !strings.Contains(err.Error(), "HTTP 422") {
			t.Fatalf("Resolve error = %v, want permanent failure", err)
		}
		if len(m.requestsSnapshot()) != 1 {
			t.Fatalf("422 must not retry: %v", requestPaths(m.requestsSnapshot()))
		}
	})
}

func TestCLIPlanWritesOutputsAndNeverPrintsToken(t *testing.T) {
	t.Parallel()
	m := newMockGitHub(t)
	setupValidRelease(m, testReleaseID, "v0.1.0", testSHA, true)
	outputs := filepath.Join(t.TempDir(), "github-output")
	env := map[string]string{
		"GH_TOKEN":          "super-secret-token",
		"GITHUB_API_URL":    m.server.URL,
		"GITHUB_REPOSITORY": testRepo,
		"GITHUB_EVENT_NAME": EventRepositoryDispatch,
		"GITHUB_REF":        "refs/heads/main",
		"GITHUB_SHA":        testOtherSHA,
		"CLIENT_TAG":        "v0.1.0",
		"CLIENT_RELEASE_ID": "500898224",
		"CLIENT_SHA":        testSHA,
		"GITHUB_OUTPUT":     outputs,
	}
	var stdout, stderr bytes.Buffer
	code := RunCLI(context.Background(), []string{"plan"}, &stdout, &stderr, func(key string) string { return env[key] })
	if code != 0 {
		t.Fatalf("plan exited %d: %s", code, stderr.String())
	}
	data, err := os.ReadFile(outputs)
	if err != nil {
		t.Fatal(err)
	}
	wantLines := []string{
		"mode=publish-existing",
		"release_id=500898224",
		"tag=v0.1.0",
		"sha=" + testSHA,
		"prerelease=false",
		"draft=true",
	}
	for _, line := range wantLines {
		if !strings.Contains(string(data), line+"\n") {
			t.Errorf("outputs missing %q: %q", line, string(data))
		}
	}
	if !strings.Contains(stdout.String(), "Resolved release plan") {
		t.Errorf("unexpected stdout: %s", stdout.String())
	}
	if strings.Contains(stdout.String()+stderr.String(), "super-secret-token") {
		t.Fatal("CLI leaked token")
	}

	envNoToken := map[string]string{}
	stdout.Reset()
	stderr.Reset()
	code = RunCLI(context.Background(), []string{"plan"}, &stdout, &stderr, func(key string) string { return envNoToken[key] })
	if code != 1 || !strings.Contains(stderr.String(), "GH_TOKEN or GITHUB_TOKEN is required") {
		t.Fatalf("missing token: code=%d stderr=%s", code, stderr.String())
	}

	if code := RunCLI(context.Background(), []string{"unknown"}, &stdout, &stderr, func(string) string { return "" }); code != 2 {
		t.Fatalf("unknown command code = %d, want 2", code)
	}
	if code := RunCLI(context.Background(), []string{"--help"}, &stdout, &stderr, func(string) string { return "" }); code != 0 {
		t.Fatalf("help code = %d, want 0", code)
	}
	if code := RunCLI(context.Background(), nil, &stdout, &stderr, func(string) string { return "" }); code != 2 {
		t.Fatalf("no args code = %d, want 2", code)
	}
}

func TestCLIPlanPermissionErrorDoesNotLeakToken(t *testing.T) {
	t.Parallel()
	m := newMockGitHub(t)
	m.addFault("GET", "/repos/"+testRepo+"/releases/500898224", 403, `{"message":"Resource not accessible"}`)
	env := map[string]string{
		"GH_TOKEN":          "another-super-secret",
		"GITHUB_API_URL":    m.server.URL,
		"GITHUB_REPOSITORY": testRepo,
		"GITHUB_EVENT_NAME": EventRepositoryDispatch,
		"CLIENT_TAG":        "v0.1.0",
		"CLIENT_RELEASE_ID": "500898224",
		"CLIENT_SHA":        testSHA,
	}
	var stdout, stderr bytes.Buffer
	code := RunCLI(context.Background(), []string{"plan"}, &stdout, &stderr, func(key string) string { return env[key] })
	if code != 1 {
		t.Fatalf("expected exit 1, got %d: %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "authentication or authorization failed") {
		t.Fatalf("unexpected stderr: %s", stderr.String())
	}
	if strings.Contains(stdout.String()+stderr.String(), "another-super-secret") {
		t.Fatal("CLI error leaked token")
	}
}
