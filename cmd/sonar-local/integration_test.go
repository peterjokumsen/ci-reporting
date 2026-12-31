package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peterjokumsen/ci-reporting/internal/sonarlocal"
)

type integrationServer struct {
	projectKey string
	org        string
	sha        string
	gate       string
	issues     []sonarlocal.RawIssue
	taskCalls  int
	calls      []string
}

func (s *integrationServer) record(name string) { s.calls = append(s.calls, name) }

func (s *integrationServer) CheckOrganization(ctx context.Context, organization string) (sonarlocal.OrganizationCapability, error) {
	s.record("organization")
	return sonarlocal.OrganizationCapability{Subscription: sonarlocal.PlanTeam}, nil
}

func (s *integrationServer) CheckProject(ctx context.Context, organization, projectKey string) (sonarlocal.ProjectCapability, error) {
	s.record("project")
	return sonarlocal.ProjectCapability{Key: s.projectKey, Organization: s.org, Qualifier: "TRK", Visibility: sonarlocal.VisibilityPublic}, nil
}

func (s *integrationServer) CheckAnalysisMode(ctx context.Context, organization, projectKey string) (sonarlocal.AnalysisModeEvidence, error) {
	s.record("analysis-mode")
	return sonarlocal.AnalysisModeEvidence{Mode: sonarlocal.AnalysisModeCI, SettingPresent: true}, nil
}

func (s *integrationServer) ListBranches(ctx context.Context, organization, projectKey string) ([]sonarlocal.BranchSummary, error) {
	s.record("branches")
	return []sonarlocal.BranchSummary{{Name: "main", IsMain: true}}, nil
}

func (s *integrationServer) GetTask(ctx context.Context, taskID string) (sonarlocal.TaskStatus, error) {
	s.record("task")
	s.taskCalls++
	return sonarlocal.TaskStatus{ID: taskID, Status: "SUCCESS", AnalysisID: "analysis-1", ComponentKey: s.projectKey}, nil
}

func (s *integrationServer) SearchAnalyses(ctx context.Context, organization, projectKey, branch string) ([]sonarlocal.AnalysisSummary, error) {
	s.record("analyses")
	return []sonarlocal.AnalysisSummary{{Key: "analysis-1", Revision: s.sha}}, nil
}

func (s *integrationServer) GetGate(ctx context.Context, organization, projectKey, analysisID string) (sonarlocal.Gate, error) {
	s.record("gate")
	status := s.gate
	if status == "" {
		status = "OK"
	}
	return sonarlocal.Gate{RawStatus: status, Conditions: []sonarlocal.GateCondition{}}, nil
}

func (s *integrationServer) SearchIssues(ctx context.Context, organization, projectKey, branch string) ([]sonarlocal.RawIssue, error) {
	s.record("issues")
	return s.issues, nil
}

type integrationTools struct {
	path  string
	calls int
}

func (t *integrationTools) Ensure(ctx context.Context, repoRoot string, config sonarlocal.Config) (sonarlocal.ToolInfo, error) {
	t.calls++
	return sonarlocal.ToolInfo{Path: t.path, Version: config.Scanner.Version, Flavor: "linux-x64", Cached: true}, nil
}

type integrationScanner struct {
	requests []sonarlocal.ScanRequest
	run      func(sonarlocal.ScanRequest) (sonarlocal.ScanOutcome, error)
}

func (s *integrationScanner) Run(ctx context.Context, request sonarlocal.ScanRequest) (sonarlocal.ScanOutcome, error) {
	s.requests = append(s.requests, request)
	if s.run != nil {
		return s.run(request)
	}
	metadata := sonarlocal.ScannerMetadata{
		ProjectKey: "integration_proj",
		ServerURL:  "https://sonarcloud.io",
		CETaskID:   "AY1234567890",
	}
	if err := os.WriteFile(request.MetadataPath, []byte("projectKey=integration_proj\nserverUrl=https://sonarcloud.io\nceTaskId=AY1234567890\n"), 0o644); err != nil {
		return sonarlocal.ScanOutcome{}, err
	}
	return sonarlocal.ScanOutcome{Metadata: metadata}, nil
}

func setupStandaloneCLIRepo(t *testing.T) (string, string) {
	t.Helper()
	repo := t.TempDir()
	write := func(relative, content string, mode os.FileMode) {
		t.Helper()
		target := filepath.Join(repo, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitignore", "coverage/\ndist/\n.cache/\nsecret.env\nresult.json\n", 0o644)
	write("go.mod", "module example.com/app\n\ngo 1.27\n", 0o644)
	write("src/main.go", "package main\n", 0o644)
	write("scripts/cov.sh", "#!/usr/bin/env bash\nset -euo pipefail\nmkdir -p coverage/go\nprintf 'mode: atomic\\nexample.com/app/src/main.go:1.1,2.2 1 1\\n' > coverage/go/coverage.out\n", 0o755)
	write("sonar-local.json", `{
  "schemaVersion": 1,
  "hostUrl": "https://sonarcloud.io",
  "coverage": {"commands": [
    {"id":"go","argv":["./scripts/cov.sh"],"workingDirectory":".","reports":[{"path":"coverage/go/coverage.out","format":"go-coverprofile","language":"go"}]}
  ]},
  "local":{"targetNamespacePrefix":"local-","defaultResultPath":"dist/sonar-local/result.json","toolCacheDir":".cache/sonar-scanner"}
}`, 0o644)
	write("sonar-project.properties", "sonar.projectKey=integration_proj\nsonar.organization=example-org\nsonar.go.coverage.reportPaths=coverage/go/coverage.out\n", 0o644)
	runGitCMD(t, repo, "init", "-q", "-b", "main")
	runGitCMD(t, repo, "add", ".")
	runGitCMD(t, repo, "commit", "-q", "-m", "base")
	runGitCMD(t, repo, "checkout", "-q", "-b", "feature")
	write("src/feature.go", "package main\n", 0o644)
	runGitCMD(t, repo, "add", "src/feature.go")
	runGitCMD(t, repo, "commit", "-q", "-m", "candidate")
	sha := runGitCMD(t, repo, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(repo, "secret.env"), []byte("PRIVATE=value\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return repo, sha
}

func runGitCMD(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func snapshotCandidates(t *testing.T, repo string) []string {
	t.Helper()
	parent := filepath.Join(repo, "dist", "sonar-local", "snapshots")
	entries, err := os.ReadDir(parent)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func worktreeList(t *testing.T, repo string) string {
	t.Helper()
	return runGitCMD(t, repo, "worktree", "list", "--porcelain")
}

func decodeCLIResult(t *testing.T, stdout []byte) sonarlocal.Result {
	t.Helper()
	var result sonarlocal.Result
	if err := json.Unmarshal(stdout, &result); err != nil {
		t.Fatalf("decode result: %v\n%s", err, stdout)
	}
	if err := result.Validate(); err != nil {
		t.Fatalf("invalid result: %v\n%s", err, stdout)
	}
	return result
}

func TestRunCLIIntegrationIsolatedSnapshotSuccessAndCleanup(t *testing.T) {
	repo, sha := setupStandaloneCLIRepo(t)
	server := &integrationServer{projectKey: "integration_proj", org: "example-org", sha: sha}
	tools := &integrationTools{path: "/fake/sonar-scanner"}
	type snapshotObservation struct {
		secretPresent bool
		sourcePresent bool
		normalized    string
		metadataOK    bool
	}
	var observed snapshotObservation
	scanner := &integrationScanner{}
	scanner.run = func(request sonarlocal.ScanRequest) (sonarlocal.ScanOutcome, error) {
		if _, err := os.Stat(filepath.Join(request.RepoRoot, "secret.env")); err == nil {
			observed.secretPresent = true
		}
		if _, err := os.Stat(filepath.Join(request.RepoRoot, "src", "main.go")); err == nil {
			observed.sourcePresent = true
		}
		data, err := os.ReadFile(filepath.Join(request.RepoRoot, "coverage", "go", "coverage.out"))
		if err != nil {
			return sonarlocal.ScanOutcome{}, err
		}
		observed.normalized = string(data)
		metadata := sonarlocal.ScannerMetadata{ProjectKey: "integration_proj", ServerURL: "https://sonarcloud.io", CETaskID: "AY1234567890"}
		if err := os.WriteFile(request.MetadataPath, []byte("projectKey=integration_proj\nserverUrl=https://sonarcloud.io\nceTaskId=AY1234567890\n"), 0o644); err != nil {
			return sonarlocal.ScanOutcome{}, err
		}
		observed.metadataOK = filepath.Dir(request.MetadataPath) == filepath.Join(request.RepoRoot, "dist", "sonar-local", "runs", "local-"+sha[:12]+"-0123456789abcdef")
		return sonarlocal.ScanOutcome{Metadata: metadata}, nil
	}
	runtime := defaultCLIRuntime()
	runtime.newServer = func(config sonarlocal.Config, token string) (sonarlocal.SonarServer, error) { return server, nil }
	runtime.tools = tools
	runtime.scanner = scanner
	target := "local-" + sha[:12] + "-0123456789abcdef"
	var stdout, stderr bytes.Buffer
	code := runCLIWithRuntime([]string{"--repo-root", repo, "--submit", "--target", target, "--result", "dist/sonar-local/result.json"}, &stdout, &stderr, func(string) string { return "developer-token" }, runtime)
	if code != sonarlocal.ExitSuccess {
		t.Fatalf("submit exit=%d stderr=%s stdout=%s", code, stderr.String(), stdout.String())
	}
	result := decodeCLIResult(t, stdout.Bytes())
	if result.Status != sonarlocal.StatusPassed || result.Mode != sonarlocal.ModeSubmit || !result.Submission.UploadAttempted {
		t.Fatalf("unexpected submit result: %+v", result)
	}
	if len(scanner.requests) != 1 {
		t.Fatalf("scanner calls = %d", len(scanner.requests))
	}
	request := scanner.requests[0]
	if request.RepoRoot == repo || request.RepoRoot == "" {
		t.Fatalf("scanner ran against original workspace: %q", request.RepoRoot)
	}
	snapshotRoot := request.RepoRoot
	if got := filepath.Base(snapshotRoot); !strings.HasPrefix(got, "candidate-") {
		t.Fatalf("scanner root is not an isolated snapshot: %q", snapshotRoot)
	}
	if observed.secretPresent {
		t.Fatal("snapshot leaked ignored/private file")
	}
	if !observed.sourcePresent {
		t.Fatal("snapshot missing committed source")
	}
	if !strings.Contains(observed.normalized, "example.com/app/src/main.go:") {
		t.Fatalf("unexpected normalized coverage: %s", observed.normalized)
	}
	if !observed.metadataOK {
		t.Fatal("scanner metadata path was not inside the invocation workdir")
	}
	if !strings.Contains(strings.Join(request.Args, "\n"), "-Dsonar.projectBaseDir="+snapshotRoot) {
		t.Fatalf("scanner args did not bind snapshot base dir: %v", request.Args)
	}
	if _, err := os.Stat(snapshotRoot); !os.IsNotExist(err) {
		t.Fatalf("snapshot root was not cleaned up: %v", err)
	}
	if _, err := os.Stat(snapshotRoot + ".owner"); !os.IsNotExist(err) {
		t.Fatalf("snapshot ownership marker was not cleaned up: %v", err)
	}
	if names := snapshotCandidates(t, repo); len(names) != 0 {
		t.Fatalf("snapshot directory not clean: %v", names)
	}
	if list := worktreeList(t, repo); strings.Contains(list, "candidate-") {
		t.Fatalf("worktree metadata not cleaned: %s", list)
	}
	if data, err := os.ReadFile(filepath.Join(repo, "secret.env")); err != nil || string(data) != "PRIVATE=value\n" {
		t.Fatalf("original ignored file changed: %q %v", data, err)
	}
	if server.taskCalls != 1 {
		t.Fatalf("task polls = %d", server.taskCalls)
	}
}

func TestRunCLIIntegrationSnapshotMutationFailsClosed(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, root string)
	}{
		{
			name: "committed source mutated",
			mutate: func(t *testing.T, root string) {
				if err := os.WriteFile(filepath.Join(root, "src", "main.go"), []byte("package tampered\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "normalized coverage mutated",
			mutate: func(t *testing.T, root string) {
				if err := os.WriteFile(filepath.Join(root, "coverage", "go", "coverage.out"), []byte("mode: atomic\nexample.com/app/src/other.go:1.1,2.2 1 1\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "configuration mutated",
			mutate: func(t *testing.T, root string) {
				path := filepath.Join(root, "sonar-local.json")
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "unexpected untracked file",
			mutate: func(t *testing.T, root string) {
				if err := os.WriteFile(filepath.Join(root, "tampered.txt"), []byte("unexpected\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, sha := setupStandaloneCLIRepo(t)
			server := &integrationServer{projectKey: "integration_proj", org: "example-org", sha: sha}
			tools := &integrationTools{path: "/fake/sonar-scanner"}
			scanner := &integrationScanner{}
			scanner.run = func(request sonarlocal.ScanRequest) (sonarlocal.ScanOutcome, error) {
				tc.mutate(t, request.RepoRoot)
				metadata := sonarlocal.ScannerMetadata{ProjectKey: "integration_proj", ServerURL: "https://sonarcloud.io", CETaskID: "AY1234567890"}
				if err := os.WriteFile(request.MetadataPath, []byte("projectKey=integration_proj\nserverUrl=https://sonarcloud.io\nceTaskId=AY1234567890\n"), 0o644); err != nil {
					return sonarlocal.ScanOutcome{}, err
				}
				return sonarlocal.ScanOutcome{Metadata: metadata}, nil
			}
			runtime := defaultCLIRuntime()
			runtime.newServer = func(config sonarlocal.Config, token string) (sonarlocal.SonarServer, error) { return server, nil }
			runtime.tools = tools
			runtime.scanner = scanner
			target := "local-" + sha[:12] + "-0123456789abcdef"
			var stdout, stderr bytes.Buffer
			code := runCLIWithRuntime([]string{"--repo-root", repo, "--submit", "--target", target, "--result", "dist/sonar-local/result.json"}, &stdout, &stderr, func(string) string { return "developer-token" }, runtime)
			if code != sonarlocal.ExitUnavailable {
				t.Fatalf("mutation exit=%d stderr=%s stdout=%s", code, stderr.String(), stdout.String())
			}
			result := decodeCLIResult(t, stdout.Bytes())
			if result.Status != sonarlocal.StatusUnavailable {
				t.Fatalf("mutation status = %+v", result)
			}
			found := false
			for _, diagnostic := range result.Diagnostics {
				if diagnostic.Code == "snapshot-changed" {
					found = true
				}
			}
			if !found {
				t.Fatalf("missing snapshot-changed diagnostic: %+v", result.Diagnostics)
			}
			if server.taskCalls != 0 {
				t.Fatal("mutation must fail before task attribution")
			}
			if len(scanner.requests) != 1 {
				t.Fatalf("scanner calls = %d", len(scanner.requests))
			}
			snapshotRoot := scanner.requests[0].RepoRoot
			if _, err := os.Stat(snapshotRoot); !os.IsNotExist(err) {
				t.Fatalf("mutated snapshot not cleaned: %v", err)
			}
			if _, err := os.Stat(snapshotRoot + ".owner"); !os.IsNotExist(err) {
				t.Fatalf("mutation snapshot marker not cleaned: %v", err)
			}
			if names := snapshotCandidates(t, repo); len(names) != 0 {
				t.Fatalf("snapshot directory not clean: %v", names)
			}
			if data, err := os.ReadFile(filepath.Join(repo, "src", "main.go")); err != nil || string(data) != "package main\n" {
				t.Fatalf("original source was mutated: %q %v", data, err)
			}
		})
	}
}

func TestRunCLIIntegrationSnapshotCleanupOnScannerFailure(t *testing.T) {
	repo, sha := setupStandaloneCLIRepo(t)
	server := &integrationServer{projectKey: "integration_proj", org: "example-org", sha: sha}
	tools := &integrationTools{path: "/fake/sonar-scanner"}
	scanner := &integrationScanner{}
	scanner.run = func(request sonarlocal.ScanRequest) (sonarlocal.ScanOutcome, error) {
		if err := os.WriteFile(filepath.Join(request.RepoRoot, "partial.tmp"), []byte("partial"), 0o644); err != nil {
			t.Fatal(err)
		}
		return sonarlocal.ScanOutcome{OutputTail: "scanner failed"}, errors.New("scanner failure")
	}
	runtime := defaultCLIRuntime()
	runtime.newServer = func(config sonarlocal.Config, token string) (sonarlocal.SonarServer, error) { return server, nil }
	runtime.tools = tools
	runtime.scanner = scanner
	target := "local-" + sha[:12] + "-0123456789abcdef"
	var stdout, stderr bytes.Buffer
	code := runCLIWithRuntime([]string{"--repo-root", repo, "--submit", "--target", target, "--result", "dist/sonar-local/result.json"}, &stdout, &stderr, func(string) string { return "developer-token" }, runtime)
	if code != sonarlocal.ExitUnavailable {
		t.Fatalf("scanner failure exit=%d stderr=%s", code, stderr.String())
	}
	result := decodeCLIResult(t, stdout.Bytes())
	if result.Status != sonarlocal.StatusUnavailable {
		t.Fatalf("scanner failure result: %+v", result)
	}
	if len(scanner.requests) != 1 {
		t.Fatalf("scanner calls = %d", len(scanner.requests))
	}
	snapshotRoot := scanner.requests[0].RepoRoot
	if _, err := os.Stat(snapshotRoot); !os.IsNotExist(err) {
		t.Fatalf("failed snapshot not cleaned: %v", err)
	}
	if names := snapshotCandidates(t, repo); len(names) != 0 {
		t.Fatalf("snapshot directory not clean: %v", names)
	}
	if list := worktreeList(t, repo); strings.Contains(list, "candidate-") {
		t.Fatalf("worktree metadata not cleaned: %s", list)
	}
}

func TestRunCLIIntegrationSnapshotIsolationFailureDoesNotEscape(t *testing.T) {
	repo, sha := setupStandaloneCLIRepo(t)
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "dist"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(repo, "dist", "sonar-local")); err != nil {
		t.Fatal(err)
	}
	server := &integrationServer{projectKey: "integration_proj", org: "example-org", sha: sha}
	tools := &integrationTools{path: "/fake/sonar-scanner"}
	scanner := &integrationScanner{}
	runtime := defaultCLIRuntime()
	runtime.newServer = func(config sonarlocal.Config, token string) (sonarlocal.SonarServer, error) { return server, nil }
	runtime.tools = tools
	runtime.scanner = scanner
	target := "local-" + sha[:12] + "-0123456789abcdef"
	var stdout, stderr bytes.Buffer
	code := runCLIWithRuntime([]string{"--repo-root", repo, "--submit", "--target", target, "--result", "result.json"}, &stdout, &stderr, func(string) string { return "developer-token" }, runtime)
	if code != sonarlocal.ExitUnavailable {
		t.Fatalf("isolation failure exit=%d stderr=%s stdout=%s", code, stderr.String(), stdout.String())
	}
	result := decodeCLIResult(t, stdout.Bytes())
	if result.Status != sonarlocal.StatusUnavailable {
		t.Fatalf("isolation failure result: %+v", result)
	}
	if len(scanner.requests) != 0 {
		t.Fatal("scanner must not run when snapshot isolation fails")
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatalf("snapshot escaped outside repository: entries=%v err=%v", entries, err)
	}
}
