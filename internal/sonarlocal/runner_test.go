package sonarlocal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeGit struct {
	candidate GitCandidate
	err       error
	calls     int
	onInspect func(call int, f *fakeGit)
}

func (f *fakeGit) Inspect(ctx context.Context, repoRoot string) (GitCandidate, error) {
	f.calls++
	if f.onInspect != nil {
		f.onInspect(f.calls, f)
	}
	return f.candidate, f.err
}

type fakeCoverage struct {
	evidence    CoverageEvidence
	err         error
	calls       int
	verifyCalls int
	verifyErr   error
	onVerify    func(call int, f *fakeCoverage)
}

func (f *fakeCoverage) Prepare(ctx context.Context, repoRoot string, config Config) (CoverageEvidence, error) {
	f.calls++
	return f.evidence, f.err
}

func (f *fakeCoverage) Verify(ctx context.Context, repoRoot string, evidence CoverageEvidence) error {
	f.verifyCalls++
	if f.onVerify != nil {
		f.onVerify(f.verifyCalls, f)
	}
	return f.verifyErr
}

type fakeLocker struct {
	err   error
	calls int
}

func (f *fakeLocker) Lock(ctx context.Context, repoRoot, target string) (func() error, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return func() error { return nil }, nil
}

type fakeSnapshotter struct {
	calls       int
	verifyCalls int
	removed     int
	root        string
	manifest    SnapshotManifest
	err         error
	verifyErr   error
	onVerify    func(call int, snapshot CandidateSnapshot, allowed []string)
}

func (f *fakeSnapshotter) Create(ctx context.Context, repoRoot, commitSHA string, reports []CoverageReport, config Config) (CandidateSnapshot, error) {
	f.calls++
	if f.err != nil {
		return CandidateSnapshot{}, f.err
	}
	root := f.root
	if root == "" {
		root = repoRoot
	}
	return CandidateSnapshot{Root: root, Manifest: f.manifest}, nil
}

func (f *fakeSnapshotter) Verify(ctx context.Context, repoRoot string, snapshot CandidateSnapshot, reports []CoverageReport, config Config, allowedGenerated []string) error {
	f.verifyCalls++
	if f.onVerify != nil {
		f.onVerify(f.verifyCalls, snapshot, allowedGenerated)
	}
	return f.verifyErr
}

func (f *fakeSnapshotter) Remove(ctx context.Context, repoRoot string, snapshot CandidateSnapshot) error {
	f.removed++
	return nil
}

type fakeTools struct {
	info  ToolInfo
	err   error
	calls int
}

func (f *fakeTools) Ensure(ctx context.Context, repoRoot string, config Config) (ToolInfo, error) {
	f.calls++
	if f.info.Path == "" && f.err == nil {
		f.info = ToolInfo{Path: "/fake/sonar-scanner", Version: config.Scanner.Version, Flavor: "linux-x64"}
	}
	return f.info, f.err
}

type fakeScanner struct {
	outcome ScanOutcome
	err     error
	calls   int
	last    ScanRequest
	onRun   func(request ScanRequest)
}

func (f *fakeScanner) Run(ctx context.Context, request ScanRequest) (ScanOutcome, error) {
	f.calls++
	f.last = request
	if f.onRun != nil {
		f.onRun(request)
	}
	return f.outcome, f.err
}

type fakeServer struct {
	org             OrganizationCapability
	orgErr          error
	project         ProjectCapability
	projectErr      error
	analysisMode    string
	analysisModeErr error
	branches        []BranchSummary
	branchesErr     error
	taskResponses   []TaskStatus
	taskErr         error
	taskCalls       int
	analyses        [][]AnalysisSummary
	analysesErr     error
	analysisCalls   int
	gate            Gate
	gateErr         error
	issues          []RawIssue
	issuesErr       error
	onIssues        func()
	calls           []string
}

func (f *fakeServer) record(name string) {
	f.calls = append(f.calls, name)
}

func (f *fakeServer) CheckOrganization(ctx context.Context, organization string) (OrganizationCapability, error) {
	f.record("organization")
	return f.org, f.orgErr
}

func (f *fakeServer) CheckProject(ctx context.Context, organization, projectKey string) (ProjectCapability, error) {
	f.record("project")
	return f.project, f.projectErr
}

func (f *fakeServer) CheckAnalysisMode(ctx context.Context, organization, projectKey string) (AnalysisModeEvidence, error) {
	f.record("analysis-mode")
	if f.analysisModeErr != nil {
		return AnalysisModeEvidence{}, f.analysisModeErr
	}
	mode := f.analysisMode
	if mode == "" {
		mode = AnalysisModeCI
	}
	return AnalysisModeEvidence{Mode: mode, SettingPresent: mode != CapabilityUnknown}, nil
}

func (f *fakeServer) ListBranches(ctx context.Context, organization, projectKey string) ([]BranchSummary, error) {
	f.record("branches")
	return f.branches, f.branchesErr
}

func (f *fakeServer) GetTask(ctx context.Context, taskID string) (TaskStatus, error) {
	f.record("task")
	index := f.taskCalls
	f.taskCalls++
	if f.taskErr != nil {
		return TaskStatus{}, f.taskErr
	}
	if len(f.taskResponses) == 0 {
		return TaskStatus{ID: taskID, Status: "SUCCESS", AnalysisID: "analysis-1", ComponentKey: f.project.Key}, nil
	}
	if index >= len(f.taskResponses) {
		index = len(f.taskResponses) - 1
	}
	response := f.taskResponses[index]
	if response.ID == "" {
		response.ID = taskID
	}
	if response.ComponentKey == "" {
		response.ComponentKey = f.project.Key
	}
	return response, nil
}

func (f *fakeServer) SearchAnalyses(ctx context.Context, organization, projectKey, branch string) ([]AnalysisSummary, error) {
	f.record("analyses")
	index := f.analysisCalls
	f.analysisCalls++
	if f.analysesErr != nil {
		return nil, f.analysesErr
	}
	if len(f.analyses) == 0 {
		return []AnalysisSummary{{Key: "analysis-1", Revision: testCandidateSHA}}, nil
	}
	if index >= len(f.analyses) {
		index = len(f.analyses) - 1
	}
	return f.analyses[index], nil
}

func (f *fakeServer) GetGate(ctx context.Context, organization, projectKey, analysisID string) (Gate, error) {
	f.record("gate")
	if f.gateErr != nil {
		return Gate{}, f.gateErr
	}
	gate := f.gate
	if gate.RawStatus == "" && gate.Status == "" {
		gate.RawStatus = "OK"
	}
	if gate.Conditions == nil {
		gate.Conditions = []GateCondition{}
	}
	return gate, nil
}

func (f *fakeServer) SearchIssues(ctx context.Context, organization, projectKey, branch string) ([]RawIssue, error) {
	f.record("issues")
	if f.onIssues != nil {
		f.onIssues()
	}
	return f.issues, f.issuesErr
}

func testConfig(t *testing.T) Config {
	t.Helper()
	config, err := LoadConfig(repoRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	return config
}

func cleanCandidate() GitCandidate {
	return GitCandidate{
		CommitSHA:      testCandidateSHA,
		Branch:         "feat/147-local-sonar-preflight",
		Clean:          true,
		BaselineBranch: "main",
		BaselineSHA:    "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
	}
}

func validCoverageEvidence() CoverageEvidence {
	return CoverageEvidence{Reports: []CoverageReport{
		{Language: LanguageGo, Format: FormatGoCoverprofile, Path: "coverage/go/coverage.out", Status: CoverageStatusAvailable, Bytes: 10, SHA256: strings.Repeat("a", 64)},
		{Language: LanguageJavaScript, Format: FormatLCOV, Path: "coverage/web/coverage-web.info", Status: CoverageStatusAvailable, Bytes: 10, SHA256: strings.Repeat("b", 64)},
	}}
}

const testTarget = "local-aaaaaaaaaaaa-0123456789abcdef"

func successScannerOutcome(config Config) ScanOutcome {
	return ScanOutcome{Metadata: ScannerMetadata{
		ProjectKey:   config.ProjectKey,
		ServerURL:    "https://sonarcloud.io",
		DashboardURL: "https://sonarcloud.io/dashboard?id=" + config.ProjectKey + "&branch=" + testTarget,
		CETaskID:     "AY1234567890",
		CETaskURL:    "https://sonarcloud.io/api/ce/task?id=AY1234567890",
	}}
}

type scenario struct {
	git      *fakeGit
	coverage *fakeCoverage
	tools    *fakeTools
	scanner  *fakeScanner
	server   *fakeServer
	locker   *fakeLocker
	snapshot *fakeSnapshotter
	runner   Runner
	config   Config
}

func newScenario(t *testing.T) *scenario {
	t.Helper()
	config := testConfig(t)
	s := &scenario{
		git:      &fakeGit{candidate: cleanCandidate()},
		coverage: &fakeCoverage{evidence: validCoverageEvidence()},
		tools:    &fakeTools{},
		scanner:  &fakeScanner{outcome: successScannerOutcome(config)},
		locker:   &fakeLocker{},
		snapshot: &fakeSnapshotter{},
		server: &fakeServer{
			org:      OrganizationCapability{Subscription: PlanTeam},
			project:  ProjectCapability{Key: config.ProjectKey, Organization: config.Organization, Qualifier: "TRK", Visibility: VisibilityPrivate},
			branches: []BranchSummary{{Name: "main", IsMain: true}},
		},
		config: config,
	}
	s.runner = Runner{
		Git:       s.git,
		Coverage:  s.coverage,
		Tools:     s.tools,
		Scanner:   s.scanner,
		Server:    s.server,
		Locker:    s.locker,
		Snapshot:  s.snapshot,
		Now:       func() time.Time { return time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC) },
		Sleep:     func(context.Context, time.Duration) error { return nil },
		RemoveAll: func(string) error { return nil },
	}
	return s
}

func (s *scenario) request(submit bool, token string) Request {
	return Request{
		RepoRoot:        repoRootForTest(),
		Config:          s.config,
		Submit:          submit,
		Target:          "",
		Token:           token,
		CoverageTimeout: time.Second,
		ToolTimeout:     time.Second,
		ScanTimeout:     time.Second,
		TaskTimeout:     time.Second,
		PollInterval:    time.Nanosecond,
		MaxPollAttempts: 3,
		Random:          strings.NewReader("12345678"),
	}
}

func repoRootForTest() string {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		panic(err)
	}
	return root
}

func checkResult(t *testing.T, schemaResult Result) {
	t.Helper()
	validateResultAgainstSchema(t, compileResultSchema(t), schemaResult)
}

func TestRunnerClosesScannerToolAfterSuccessAndFailure(t *testing.T) {
	for _, tc := range []struct {
		name       string
		scannerErr error
		wantStatus string
	}{
		{name: "success", wantStatus: StatusPassed},
		{name: "scanner failure", scannerErr: errors.New("scanner failed"), wantStatus: StatusUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScenario(t)
			released := 0
			s.tools.info = ToolInfo{
				Path:    "/fake/sonar-scanner",
				Version: s.config.Scanner.Version,
				Flavor:  "linux-x64",
				release: func() error {
					released++
					return nil
				},
			}
			s.scanner.err = tc.scannerErr
			request := s.request(true, "secret-token")
			request.Target = testTarget
			result := s.runner.Run(context.Background(), request)
			if result.Status != tc.wantStatus {
				t.Fatalf("result status = %s, want %s: %+v", result.Status, tc.wantStatus, result)
			}
			if released != 1 {
				t.Fatalf("ToolInfo.Close calls = %d, want 1", released)
			}
		})
	}
}

func TestRunnerScannerWorkdirAndToolLifecycleFailureBranches(t *testing.T) {
	t.Run("empty tool path closes tool", func(t *testing.T) {
		s := newScenario(t)
		released := 0
		tools := &emptyPathTools{release: func() error { released++; return nil }}
		s.runner.Tools = tools
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "tool-unavailable", "error") {
			t.Fatalf("empty tool path result: %+v", result)
		}
		if released != 1 {
			t.Fatalf("empty path tool release calls = %d", released)
		}
		checkResult(t, result)
	})
	t.Run("nil removeAll and workdir creation failure", func(t *testing.T) {
		s := newScenario(t)
		s.runner.RemoveAll = nil
		request := s.request(true, "secret-token")
		request.Target = testTarget
		request.RepoRoot = t.TempDir()
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusPassed {
			t.Fatalf("nil RemoveAll submission failed: %+v", result)
		}
		checkResult(t, result)

		blocked := newScenario(t)
		blocked.runner.RemoveAll = func(string) error { return nil }
		fileRoot := filepath.Join(t.TempDir(), "not-a-directory")
		if err := os.WriteFile(fileRoot, []byte("file"), 0o644); err != nil {
			t.Fatal(err)
		}
		blockedRequest := blocked.request(true, "secret-token")
		blockedRequest.Target = testTarget
		blockedRequest.RepoRoot = fileRoot
		blockedResult := blocked.runner.Run(context.Background(), blockedRequest)
		if blockedResult.Status != StatusUnavailable || !hasDiagnostic(blockedResult, "workdir-unavailable", "error") {
			t.Fatalf("workdir failure result: %+v", blockedResult)
		}
		checkResult(t, blockedResult)
	})
}

type emptyPathTools struct {
	release func() error
}

func (t *emptyPathTools) Ensure(context.Context, string, Config) (ToolInfo, error) {
	return ToolInfo{release: t.release}, nil
}

func TestRunnerPreflightPassesWithoutCloudSubmission(t *testing.T) {
	s := newScenario(t)
	request := s.request(false, "")
	result := s.runner.Run(context.Background(), request)
	if result.Status != StatusPassed || result.ExitCode != ExitSuccess {
		t.Fatalf("preflight failed: %+v", result)
	}
	if result.Mode != ModePreflight || result.Advisory != true || !result.Candidate.Clean || result.Candidate.CommitSHA != testCandidateSHA {
		t.Fatalf("unexpected preflight candidate: %+v", result)
	}
	if !strings.HasPrefix(result.Project.TargetBranch, "local-aaaaaaaaaaaa-") {
		t.Fatalf("preflight did not propose reserved target: %q", result.Project.TargetBranch)
	}
	if result.Scope.Coverage != CoverageFull || len(result.Scope.Reports) != 2 {
		t.Fatalf("unexpected coverage scope: %+v", result.Scope)
	}
	if result.Task != nil || result.Gate.Status != GateNotEvaluated || result.FindingsStatus != FindingsNotEvaluated || len(result.Findings) != 0 {
		t.Fatalf("preflight must not claim cloud evidence: %+v", result)
	}
	if result.Submission.Requested || result.Submission.UploadAttempted || result.Submission.AuthConfigured {
		t.Fatalf("unexpected submission state: %+v", result.Submission)
	}
	if len(s.server.calls) != 0 || s.tools.calls != 0 || s.scanner.calls != 0 {
		t.Fatalf("preflight touched cloud/tool/scanner: server=%v tools=%d scanner=%d", s.server.calls, s.tools.calls, s.scanner.calls)
	}
	if !hasDiagnostic(result, "auth-missing", "warning") {
		t.Fatalf("preflight without token should warn: %+v", result.Diagnostics)
	}
	checkResult(t, result)
}

func hasDiagnostic(result Result, code, severity string) bool {
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.Code == code && (severity == "" || diagnostic.Severity == severity) {
			return true
		}
	}
	return false
}

func TestRunnerPreflightBlocksDirtyCandidateBeforeCoverage(t *testing.T) {
	s := newScenario(t)
	s.git.candidate.Clean = false
	result := s.runner.Run(context.Background(), s.request(false, ""))
	if result.Status != StatusBlocked || result.ExitCode != ExitBlocked || !hasDiagnostic(result, "dirty-candidate", "error") {
		t.Fatalf("dirty candidate result: %+v", result)
	}
	if s.coverage.calls != 0 || s.scanner.calls != 0 {
		t.Fatal("dirty candidate must fail before coverage/scanner")
	}
	checkResult(t, result)
}

func TestRunnerSubmitRequiresTokenAndValidTarget(t *testing.T) {
	t.Run("missing token", func(t *testing.T) {
		s := newScenario(t)
		request := s.request(true, "")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusBlocked || result.ExitCode != ExitBlocked || !hasDiagnostic(result, "auth-missing", "error") {
			t.Fatalf("missing token result: %+v", result)
		}
		if s.coverage.calls != 0 || s.scanner.calls != 0 || len(s.server.calls) != 0 {
			t.Fatal("missing token must fail before coverage/cloud submission")
		}
		checkResult(t, result)
	})
	for _, tc := range []struct {
		name   string
		target string
		code   string
	}{
		{name: "missing target", target: "", code: "target-required"},
		{name: "official main", target: "main", code: "target-invalid"},
		{name: "wrong candidate sha", target: "local-bbbbbbbbbbbb-0123456789abcdef", code: "target-invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScenario(t)
			request := s.request(true, "secret-token")
			request.Target = tc.target
			result := s.runner.Run(context.Background(), request)
			if result.Status != StatusBlocked || result.ExitCode != ExitBlocked || !hasDiagnostic(result, tc.code, "error") {
				t.Fatalf("target failure result: %+v", result)
			}
			if s.coverage.calls != 0 || s.scanner.calls != 0 {
				t.Fatal("invalid target must fail before coverage/scanner")
			}
			checkResult(t, result)
		})
	}
}

func TestRunnerPartialAndMissingCoverageFailClosed(t *testing.T) {
	for _, tc := range []struct {
		name     string
		evidence CoverageEvidence
		err      error
	}{
		{name: "partial reports", evidence: CoverageEvidence{Reports: []CoverageReport{
			{Language: LanguageGo, Format: FormatGoCoverprofile, Path: "coverage/go/coverage.out", Status: CoverageStatusAvailable, Bytes: 10, SHA256: strings.Repeat("a", 64)},
			{Language: LanguageJavaScript, Format: FormatLCOV, Path: "coverage/web/coverage-web.info", Status: CoverageStatusMissing},
		}}, err: errors.New("angular report missing")},
		{name: "missing all", evidence: CoverageEvidence{}, err: errors.New("both scripts failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScenario(t)
			s.coverage.evidence = tc.evidence
			s.coverage.err = tc.err
			request := s.request(true, "secret-token")
			request.Target = testTarget
			result := s.runner.Run(context.Background(), request)
			if result.Status != StatusUnavailable || result.ExitCode != ExitUnavailable || !hasDiagnostic(result, "coverage-unavailable", "error") {
				t.Fatalf("coverage result: %+v", result)
			}
			if result.Scope.Coverage == CoverageFull {
				t.Fatalf("partial coverage claimed full: %+v", result.Scope)
			}
			if len(s.server.calls) != 0 || s.tools.calls != 0 || s.scanner.calls != 0 {
				t.Fatal("incomplete coverage must fail before cloud submission")
			}
			checkResult(t, result)
		})
	}
}

func TestRunnerSubmitPlanProjectAndTargetChecksBlockBeforeScanner(t *testing.T) {
	t.Run("free plan isolation blocked", func(t *testing.T) {
		s := newScenario(t)
		s.server.org.Subscription = "FREE"
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusBlocked || result.ExitCode != ExitBlocked || !hasDiagnostic(result, "plan-isolation-unavailable", "error") {
			t.Fatalf("plan result: %+v", result)
		}
		if !strings.Contains(diagnosticText(result), "IDE Connected Mode") {
			t.Fatalf("plan block must direct to IDE Connected Mode: %+v", result.Diagnostics)
		}
		if s.tools.calls != 0 || s.scanner.calls != 0 || result.Submission.UploadAttempted {
			t.Fatal("blocked plan must not upload")
		}
		checkResult(t, result)
	})
	t.Run("wrong project", func(t *testing.T) {
		s := newScenario(t)
		s.server.project.Organization = "other-org"
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusBlocked || !hasDiagnostic(result, "project-mismatch", "error") {
			t.Fatalf("project result: %+v", result)
		}
		if s.tools.calls != 0 || s.scanner.calls != 0 {
			t.Fatal("wrong project must not run scanner")
		}
		checkResult(t, result)
	})
	t.Run("target collision", func(t *testing.T) {
		s := newScenario(t)
		s.server.branches = []BranchSummary{{Name: testTarget}, {Name: "main", IsMain: true}}
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusBlocked || !hasDiagnostic(result, "target-collision", "error") {
			t.Fatalf("collision result: %+v", result)
		}
		if s.tools.calls != 0 || s.scanner.calls != 0 {
			t.Fatal("collision must not run scanner")
		}
		checkResult(t, result)
	})
}

func diagnosticText(result Result) string {
	var builder strings.Builder
	for _, diagnostic := range result.Diagnostics {
		builder.WriteString(diagnostic.Message)
		builder.WriteString("\n")
	}
	return builder.String()
}

func TestRunnerSubmitUnavailableEvidenceAndCredentialRedaction(t *testing.T) {
	token := "super-secret-developer-token"
	t.Run("api failure redacts token", func(t *testing.T) {
		s := newScenario(t)
		s.server.orgErr = errors.New("network failed with token=" + token)
		request := s.request(true, token)
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "api-unavailable", "error") {
			t.Fatalf("api failure result: %+v", result)
		}
		assertNoSecret(t, result, token)
		checkResult(t, result)
	})
	t.Run("auth rejection blocked", func(t *testing.T) {
		s := newScenario(t)
		s.server.orgErr = fmt.Errorf("%w: bad credentials %s", ErrAuthentication, token)
		request := s.request(true, token)
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusBlocked || !hasDiagnostic(result, "auth-rejected", "error") {
			t.Fatalf("auth rejection result: %+v", result)
		}
		assertNoSecret(t, result, token)
		checkResult(t, result)
	})
	t.Run("tool failure", func(t *testing.T) {
		s := newScenario(t)
		s.tools.err = fmt.Errorf("download failed token=%s", token)
		request := s.request(true, token)
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "tool-unavailable", "error") {
			t.Fatalf("tool failure result: %+v", result)
		}
		if s.scanner.calls != 0 {
			t.Fatal("tool failure must not run scanner")
		}
		assertNoSecret(t, result, token)
		checkResult(t, result)
	})
	t.Run("scanner failure", func(t *testing.T) {
		s := newScenario(t)
		s.scanner.err = errors.New("scanner failed token=" + token)
		s.scanner.outcome = ScanOutcome{OutputTail: "output " + token}
		request := s.request(true, token)
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "scanner-failed", "error") {
			t.Fatalf("scanner failure result: %+v", result)
		}
		if !result.Submission.UploadAttempted {
			t.Fatal("upload attempt should be recorded before scanner failure")
		}
		assertNoSecret(t, result, token)
		checkResult(t, result)
	})
	t.Run("scanner metadata mismatch", func(t *testing.T) {
		s := newScenario(t)
		s.scanner.outcome.Metadata.ProjectKey = "other-project"
		request := s.request(true, token)
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "scanner-metadata-invalid", "error") {
			t.Fatalf("metadata result: %+v", result)
		}
		if s.server.taskCalls != 0 {
			t.Fatal("metadata mismatch must not query task")
		}
		checkResult(t, result)
	})
	t.Run("unknown gate status", func(t *testing.T) {
		s := newScenario(t)
		s.server.gate = Gate{Status: "BOGUS"}
		request := s.request(true, token)
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "gate-status-unknown", "error") {
			t.Fatalf("unknown gate result: %+v", result)
		}
		checkResult(t, result)
	})
	t.Run("findings transport failure", func(t *testing.T) {
		s := newScenario(t)
		s.server.issuesErr = errors.New("issues timeout")
		request := s.request(true, token)
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusUnavailable || result.FindingsStatus != FindingsUnavailable || !hasDiagnostic(result, "api-unavailable", "error") {
			t.Fatalf("findings failure result: %+v", result)
		}
		checkResult(t, result)
	})
}

func assertNoSecret(t *testing.T, result Result, secret string) {
	t.Helper()
	data, err := result.MarshalJSONBytes()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), secret) {
		t.Fatalf("result leaked credential: %s", data)
	}
}

func TestRunnerSubmitExactTaskPollingAndPass(t *testing.T) {
	s := newScenario(t)
	token := "secret-token"
	s.server.taskResponses = []TaskStatus{
		{ID: "AY1234567890", Status: "PENDING", ComponentKey: s.config.ProjectKey},
		{ID: "AY1234567890", Status: "IN_PROGRESS", ComponentKey: s.config.ProjectKey},
		{ID: "AY1234567890", Status: "SUCCESS", AnalysisID: "analysis-1", ComponentKey: s.config.ProjectKey},
	}
	s.server.analyses = [][]AnalysisSummary{{{Key: "analysis-1", Revision: testCandidateSHA}}}
	s.server.gate = Gate{RawStatus: "OK", Conditions: []GateCondition{{MetricKey: "new_coverage", Status: "OK", ActualValue: "90", ErrorThreshold: "80", Comparator: "LT"}}}
	s.server.issues = []RawIssue{}
	request := s.request(true, token)
	request.Target = testTarget
	result := s.runner.Run(context.Background(), request)
	if result.Status != StatusPassed || result.ExitCode != ExitSuccess {
		t.Fatalf("submit pass result: %+v", result)
	}
	if result.Task == nil || result.Task.ID != "AY1234567890" || result.Task.AnalysisID != "analysis-1" || result.Task.Status != "SUCCESS" || result.Task.Revision != testCandidateSHA {
		t.Fatalf("unexpected task evidence: %+v", result.Task)
	}
	if result.Gate.Status != GatePassed || result.Gate.RawStatus != "OK" || len(result.Gate.Conditions) != 1 {
		t.Fatalf("unexpected gate evidence: %+v", result.Gate)
	}
	if result.FindingsStatus != FindingsAvailable || result.FindingsTotal != 0 || len(result.Findings) != 0 {
		t.Fatalf("unexpected findings evidence: %+v", result)
	}
	if !result.Submission.Requested || !result.Submission.UploadAttempted || !result.Submission.AuthConfigured {
		t.Fatalf("unexpected submission evidence: %+v", result.Submission)
	}
	if s.server.taskCalls != 3 {
		t.Fatalf("task polls = %d, want 3", s.server.taskCalls)
	}
	if s.scanner.last.Token != token {
		t.Fatal("scanner adapter did not receive token for environment-only handling")
	}
	for _, arg := range append([]string{s.scanner.last.Executable}, s.scanner.last.Args...) {
		if strings.Contains(arg, token) || strings.Contains(strings.ToLower(arg), "sonar.token") || strings.Contains(strings.ToLower(arg), "pullrequest") {
			t.Fatalf("unsafe scanner argument %q", arg)
		}
	}
	if !strings.Contains(strings.Join(s.scanner.last.Args, "\n"), "-Dsonar.branch.name="+testTarget) ||
		!strings.Contains(strings.Join(s.scanner.last.Args, "\n"), "-Dsonar.branch.target=main") {
		t.Fatalf("scanner args missing isolated target/baseline: %v", s.scanner.last.Args)
	}
	assertNoSecret(t, result, token)
	checkResult(t, result)
}

func TestRunnerSubmitTaskFailuresAndTimeout(t *testing.T) {
	token := "secret-token"
	t.Run("failed task", func(t *testing.T) {
		s := newScenario(t)
		s.server.taskResponses = []TaskStatus{{ID: "AY1234567890", Status: "FAILED", ComponentKey: s.config.ProjectKey, ErrorMessage: "processing failed token=" + token}}
		request := s.request(true, token)
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "task-failed", "error") {
			t.Fatalf("failed task result: %+v", result)
		}
		if result.Task == nil || result.Task.Status != "FAILED" {
			t.Fatalf("task evidence missing: %+v", result.Task)
		}
		if s.server.analysisCalls != 0 {
			t.Fatal("failed task must not verify analysis")
		}
		assertNoSecret(t, result, token)
		checkResult(t, result)
	})
	t.Run("timeout", func(t *testing.T) {
		s := newScenario(t)
		s.server.taskResponses = []TaskStatus{{ID: "AY1234567890", Status: "IN_PROGRESS", ComponentKey: s.config.ProjectKey}}
		request := s.request(true, token)
		request.Target = testTarget
		request.MaxPollAttempts = 2
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "task-failed", "error") {
			t.Fatalf("task timeout result: %+v", result)
		}
		if s.server.taskCalls != 2 {
			t.Fatalf("task polls = %d, want 2", s.server.taskCalls)
		}
		checkResult(t, result)
	})
	t.Run("unknown status", func(t *testing.T) {
		s := newScenario(t)
		s.server.taskResponses = []TaskStatus{{ID: "AY1234567890", Status: "BOGUS", ComponentKey: s.config.ProjectKey}}
		request := s.request(true, token)
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "task-failed", "error") {
			t.Fatalf("unknown task status result: %+v", result)
		}
		checkResult(t, result)
	})
}

func TestRunnerSubmitStaleAndRacingAnalysisRejected(t *testing.T) {
	for _, tc := range []struct {
		name     string
		analyses [][]AnalysisSummary
	}{
		{name: "wrong revision", analyses: [][]AnalysisSummary{{{Key: "analysis-1", Revision: "cccccccccccccccccccccccccccccccccccccccc"}}}},
		{name: "racing multiple analyses", analyses: [][]AnalysisSummary{{{Key: "analysis-1", Revision: testCandidateSHA}, {Key: "analysis-2", Revision: testCandidateSHA}}}},
		{name: "wrong analysis id", analyses: [][]AnalysisSummary{{{Key: "analysis-other", Revision: testCandidateSHA}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScenario(t)
			s.server.analyses = tc.analyses
			request := s.request(true, "secret-token")
			request.Target = testTarget
			result := s.runner.Run(context.Background(), request)
			if result.Status != StatusUnavailable || !hasDiagnostic(result, "analysis-attribution", "error") {
				t.Fatalf("analysis attribution result: %+v", result)
			}
			if s.server.gateCalls() != 0 {
				t.Fatal("stale analysis must not query gate")
			}
			checkResult(t, result)
		})
	}
	t.Run("eventually indexed", func(t *testing.T) {
		s := newScenario(t)
		s.server.analyses = [][]AnalysisSummary{{}, {{Key: "analysis-1", Revision: testCandidateSHA}}}
		request := s.request(true, "secret-token")
		request.Target = testTarget
		request.MaxAttributionAttempts = 2
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusPassed {
			t.Fatalf("delayed attribution should pass: %+v", result)
		}
		checkResult(t, result)
	})
}

func (f *fakeServer) gateCalls() int {
	count := 0
	for _, call := range f.calls {
		if call == "gate" {
			count++
		}
	}
	return count
}

func TestRunnerSubmitGateFindingsAndPriority(t *testing.T) {
	issue := RawIssue{
		Key: "issue-1", Rule: "go:S1", Type: "CODE_SMELL", Severity: "MAJOR",
		Component: "peterjokumsen_ci-reporting:internal/a.go", Project: "peterjokumsen_ci-reporting",
		Line: 10, Message: "Fix issue",
	}
	t.Run("gate failed", func(t *testing.T) {
		s := newScenario(t)
		s.server.gate = Gate{RawStatus: "ERROR"}
		s.server.issues = []RawIssue{issue}
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusGateFailed || result.ExitCode != ExitGateFailed {
			t.Fatalf("gate failed result: %+v", result)
		}
		if result.Gate.Status != GateFailed || result.FindingsTotal != 1 {
			t.Fatalf("gate/findings evidence: %+v", result)
		}
		if !hasDiagnostic(result, "gate-failed", "error") || !hasDiagnostic(result, "findings-present", "error") {
			t.Fatalf("gate failed diagnostics: %+v", result.Diagnostics)
		}
		checkResult(t, result)
	})
	t.Run("findings only", func(t *testing.T) {
		s := newScenario(t)
		s.server.gate = Gate{RawStatus: "OK"}
		s.server.issues = []RawIssue{issue}
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusFindings || result.ExitCode != ExitFindings {
			t.Fatalf("findings result: %+v", result)
		}
		if result.FindingsStatus != FindingsAvailable || result.FindingsTotal != 1 || len(result.Findings) != 1 {
			t.Fatalf("findings evidence: %+v", result)
		}
		if result.Findings[0].Rule != "go:S1" || result.Findings[0].Severity != "MAJOR" || result.Findings[0].File != "internal/a.go" || result.Findings[0].Line == nil || *result.Findings[0].Line != 10 || result.Findings[0].Message != "Fix issue" || result.Findings[0].Link == "" {
			t.Fatalf("finding fields incomplete: %+v", result.Findings[0])
		}
		checkResult(t, result)
	})
	t.Run("warning gate is not success", func(t *testing.T) {
		s := newScenario(t)
		s.server.gate = Gate{RawStatus: "WARN"}
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusGateFailed || result.Gate.Status != GateWarning {
			t.Fatalf("warning gate result: %+v", result)
		}
		checkResult(t, result)
	})
	t.Run("invalid findings fail closed", func(t *testing.T) {
		s := newScenario(t)
		s.server.issues = []RawIssue{{Key: "bad", Rule: "r", Type: "BUG", Severity: "MAJOR", Component: "other:a", Project: "peterjokumsen_ci-reporting", Message: "m"}}
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusUnavailable || result.FindingsStatus != FindingsUnavailable || !hasDiagnostic(result, "findings-invalid", "error") {
			t.Fatalf("invalid findings result: %+v", result)
		}
		checkResult(t, result)
	})
}

func TestRunnerSubmitRequiresSnapshotAdapterAndFailsClosedOnDrift(t *testing.T) {
	t.Run("missing snapshot adapter", func(t *testing.T) {
		s := newScenario(t)
		s.runner.Snapshot = nil
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusInvalid || !hasDiagnostic(result, "runner-incomplete", "error") {
			t.Fatalf("missing snapshot result: %+v", result)
		}
		if s.coverage.calls != 0 || s.scanner.calls != 0 || s.snapshot.calls != 0 {
			t.Fatalf("missing snapshot must fail before coverage/scanner: coverage=%d scanner=%d snapshot=%d", s.coverage.calls, s.scanner.calls, s.snapshot.calls)
		}
		checkResult(t, result)
	})
	t.Run("snapshot verification drift", func(t *testing.T) {
		s := newScenario(t)
		s.snapshot.verifyErr = errors.New("snapshot source changed")
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "snapshot-changed", "error") {
			t.Fatalf("snapshot drift result: %+v", result)
		}
		if s.scanner.calls != 0 || s.snapshot.removed != 1 {
			t.Fatalf("snapshot drift must not scan and must clean up: scanner=%d removed=%d", s.scanner.calls, s.snapshot.removed)
		}
		checkResult(t, result)
	})
	t.Run("snapshot mutation detected after scan during findings attribution", func(t *testing.T) {
		s := newScenario(t)
		var verifyAllowed [][]string
		s.snapshot.onVerify = func(call int, snapshot CandidateSnapshot, allowed []string) {
			verifyAllowed = append(verifyAllowed, append([]string(nil), allowed...))
			if call >= 3 {
				s.snapshot.verifyErr = errors.New("normalized coverage changed")
			}
		}
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "snapshot-changed", "error") {
			t.Fatalf("post-scan snapshot mutation result: %+v", result)
		}
		if s.scanner.calls != 1 || s.snapshot.removed != 1 {
			t.Fatalf("scanner=%d removed=%d", s.scanner.calls, s.snapshot.removed)
		}
		if len(verifyAllowed) < 3 || len(verifyAllowed[0]) != 0 || len(verifyAllowed[1]) == 0 {
			t.Fatalf("snapshot verification checkpoints missing: %+v", verifyAllowed)
		}
		checkResult(t, result)
	})
}

func TestRunnerFailuresBeforeGitAndInvalidAdapters(t *testing.T) {
	t.Run("git failure", func(t *testing.T) {
		s := newScenario(t)
		s.git.err = errors.New("not a git repo")
		result := s.runner.Run(context.Background(), s.request(false, ""))
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "git-unavailable", "error") {
			t.Fatalf("git failure result: %+v", result)
		}
		checkResult(t, result)
	})
	t.Run("missing adapter", func(t *testing.T) {
		runner := Runner{}
		result := runner.Run(context.Background(), Request{RepoRoot: repoRootForTest(), Config: testConfig(t)})
		if result.Status != StatusInvalid || !hasDiagnostic(result, "runner-incomplete", "error") {
			t.Fatalf("incomplete runner result: %+v", result)
		}
		checkResult(t, result)
	})
	t.Run("random failure", func(t *testing.T) {
		s := newScenario(t)
		request := s.request(false, "")
		request.Random = failingReader{}
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "target-generation-failed", "error") {
			t.Fatalf("target generation failure result: %+v", result)
		}
		checkResult(t, result)
	})
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) {
	return 0, errors.New("random source unavailable")
}

func TestRunnerSubmitHandlesAPIAndTaskEvidenceEdgeCases(t *testing.T) {
	cases := []struct {
		name       string
		setup      func(*scenario)
		wantStatus string
		wantCode   string
	}{
		{
			name: "project api error",
			setup: func(s *scenario) {
				s.server.projectErr = errors.New("project api failed")
			},
			wantStatus: StatusUnavailable, wantCode: "api-unavailable",
		},
		{
			name: "branch api auth error",
			setup: func(s *scenario) {
				s.server.branchesErr = fmt.Errorf("%w: rejected", ErrAuthentication)
			},
			wantStatus: StatusBlocked, wantCode: "auth-rejected",
		},
		{
			name: "task api auth error",
			setup: func(s *scenario) {
				s.server.taskErr = fmt.Errorf("%w: rejected", ErrAuthentication)
			},
			wantStatus: StatusBlocked, wantCode: "auth-rejected",
		},
		{
			name: "task api generic error",
			setup: func(s *scenario) {
				s.server.taskErr = errors.New("task api failed")
			},
			wantStatus: StatusUnavailable, wantCode: "task-failed",
		},
		{
			name: "task component mismatch",
			setup: func(s *scenario) {
				s.server.taskResponses = []TaskStatus{{ID: "AY1234567890", Status: "SUCCESS", AnalysisID: "analysis-1", ComponentKey: "other"}}
			},
			wantStatus: StatusUnavailable, wantCode: "task-failed",
		},
		{
			name: "task id mismatch",
			setup: func(s *scenario) {
				s.server.taskResponses = []TaskStatus{{ID: "different", Status: "SUCCESS", AnalysisID: "analysis-1"}}
			},
			wantStatus: StatusUnavailable, wantCode: "task-failed",
		},
		{
			name: "task success missing analysis id",
			setup: func(s *scenario) {
				s.server.taskResponses = []TaskStatus{{ID: "AY1234567890", Status: "SUCCESS", AnalysisID: ""}}
			},
			wantStatus: StatusUnavailable, wantCode: "task-failed",
		},
		{
			name: "analysis api error",
			setup: func(s *scenario) {
				s.server.analysesErr = errors.New("analysis api failed")
			},
			wantStatus: StatusUnavailable, wantCode: "analysis-attribution",
		},
		{
			name: "analysis api auth error",
			setup: func(s *scenario) {
				s.server.analysesErr = fmt.Errorf("%w: rejected", ErrAuthentication)
			},
			wantStatus: StatusBlocked, wantCode: "auth-rejected",
		},
		{
			name: "gate api error",
			setup: func(s *scenario) {
				s.server.gateErr = errors.New("gate api failed")
			},
			wantStatus: StatusUnavailable, wantCode: "api-unavailable",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newScenario(t)
			tc.setup(s)
			request := s.request(true, "secret-token")
			request.Target = testTarget
			result := s.runner.Run(context.Background(), request)
			if result.Status != tc.wantStatus || !hasDiagnostic(result, tc.wantCode, "") {
				t.Fatalf("result status=%s diagnostics=%+v", result.Status, result.Diagnostics)
			}
			checkResult(t, result)
		})
	}
}

func TestRunnerRevalidatesCandidateAndCoverageAtSecurityCheckpoints(t *testing.T) {
	t.Run("candidate changes after coverage preparation", func(t *testing.T) {
		s := newScenario(t)
		s.git.onInspect = func(call int, f *fakeGit) {
			if call == 2 {
				f.candidate.CommitSHA = "cccccccccccccccccccccccccccccccccccccccc"
			}
		}
		result := s.runner.Run(context.Background(), s.request(false, ""))
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "candidate-changed", "error") {
			t.Fatalf("preflight candidate change result: %+v", result)
		}
		checkResult(t, result)
	})
	t.Run("candidate changes during tool setup", func(t *testing.T) {
		s := newScenario(t)
		s.git.onInspect = func(call int, f *fakeGit) {
			if call == 3 {
				f.candidate.Clean = false
			}
		}
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "candidate-changed", "error") {
			t.Fatalf("tool setup candidate change result: %+v", result)
		}
		if s.tools.calls != 1 || s.scanner.calls != 0 || result.Submission.UploadAttempted {
			t.Fatalf("changed candidate must not upload: tools=%d scanner=%d upload=%v", s.tools.calls, s.scanner.calls, result.Submission.UploadAttempted)
		}
		checkResult(t, result)
	})
	t.Run("candidate changes during scan", func(t *testing.T) {
		s := newScenario(t)
		s.scanner.onRun = func(ScanRequest) {
			s.git.candidate.Branch = "other-branch"
		}
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "candidate-changed", "error") {
			t.Fatalf("scan candidate change result: %+v", result)
		}
		if !result.Submission.UploadAttempted || s.server.taskCalls != 0 || s.snapshot.removed != 1 {
			t.Fatalf("changed candidate after scan must fail closed and clean snapshot: upload=%v taskCalls=%d removed=%d", result.Submission.UploadAttempted, s.server.taskCalls, s.snapshot.removed)
		}
		checkResult(t, result)
	})
	t.Run("coverage changes after preparation", func(t *testing.T) {
		s := newScenario(t)
		s.coverage.verifyErr = errors.New("digest mismatch")
		result := s.runner.Run(context.Background(), s.request(false, ""))
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "coverage-changed", "error") {
			t.Fatalf("preflight coverage change result: %+v", result)
		}
		checkResult(t, result)
	})
	t.Run("coverage replaced during scan", func(t *testing.T) {
		s := newScenario(t)
		s.scanner.onRun = func(ScanRequest) {
			s.coverage.verifyErr = errors.New("coverage replaced")
		}
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "coverage-changed", "error") {
			t.Fatalf("scan coverage change result: %+v", result)
		}
		if s.server.taskCalls != 0 {
			t.Fatal("changed coverage must not proceed to task attribution")
		}
		checkResult(t, result)
	})
	t.Run("snapshot failure blocks upload", func(t *testing.T) {
		s := newScenario(t)
		s.snapshot.err = errors.New("worktree failed")
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "snapshot-unavailable", "error") {
			t.Fatalf("snapshot failure result: %+v", result)
		}
		if result.Submission.UploadAttempted || s.scanner.calls != 0 {
			t.Fatal("snapshot failure must not attempt upload")
		}
		checkResult(t, result)
	})
	t.Run("scanner uses isolated snapshot and cleans up", func(t *testing.T) {
		s := newScenario(t)
		snapshotRoot := t.TempDir()
		s.snapshot.root = snapshotRoot
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusPassed {
			t.Fatalf("submit with snapshot failed: %+v", result)
		}
		if s.scanner.last.RepoRoot != snapshotRoot {
			t.Fatalf("scanner RepoRoot = %q, want snapshot %q", s.scanner.last.RepoRoot, snapshotRoot)
		}
		if !strings.Contains(strings.Join(s.scanner.last.Args, "\n"), "-Dsonar.projectBaseDir="+snapshotRoot) {
			t.Fatalf("scanner args did not use snapshot root: %v", s.scanner.last.Args)
		}
		if s.snapshot.calls != 1 || s.snapshot.removed != 1 {
			t.Fatalf("snapshot lifecycle calls=%d removed=%d", s.snapshot.calls, s.snapshot.removed)
		}
		checkResult(t, result)
	})
}

func TestRunnerIsolatedTargetLockAndBranchListValidation(t *testing.T) {
	t.Run("concurrent submission lock blocks upload", func(t *testing.T) {
		s := newScenario(t)
		s.locker.err = ErrTargetLocked
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusBlocked || !hasDiagnostic(result, "target-in-use", "error") {
			t.Fatalf("target lock conflict result: %+v", result)
		}
		if s.tools.calls != 0 || s.scanner.calls != 0 || result.Submission.UploadAttempted {
			t.Fatal("target lock conflict must not upload")
		}
		checkResult(t, result)
	})
	for _, tc := range []struct {
		name     string
		branches []BranchSummary
	}{
		{name: "missing branch list", branches: nil},
		{name: "empty branch list", branches: []BranchSummary{}},
		{name: "duplicate branches", branches: []BranchSummary{{Name: "main", IsMain: true}, {Name: "main", IsMain: false}}},
		{name: "no main branch", branches: []BranchSummary{{Name: "feature", IsMain: false}}},
		{name: "blank branch name", branches: []BranchSummary{{Name: " ", IsMain: true}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScenario(t)
			s.server.branches = tc.branches
			request := s.request(true, "secret-token")
			request.Target = testTarget
			result := s.runner.Run(context.Background(), request)
			if result.Status != StatusUnavailable || !hasDiagnostic(result, "branch-list-invalid", "error") {
				t.Fatalf("malformed branch list result: %+v", result)
			}
			if s.scanner.calls != 0 || result.Submission.UploadAttempted {
				t.Fatal("malformed branch list must not upload")
			}
			checkResult(t, result)
		})
	}
}

func TestRunnerPostFindingsAttributionRacesFailClosed(t *testing.T) {
	t.Run("analysis replaced during paginated retrieval", func(t *testing.T) {
		s := newScenario(t)
		s.server.analyses = [][]AnalysisSummary{
			{{Key: "analysis-1", Revision: testCandidateSHA}},
			{{Key: "analysis-1", Revision: testCandidateSHA}},
			{{Key: "analysis-2", Revision: testCandidateSHA}},
		}
		s.server.issues = []RawIssue{{Key: "issue-1", Rule: "go:S1", Type: "CODE_SMELL", Severity: "MAJOR", Component: s.config.ProjectKey + ":a.go", Project: s.config.ProjectKey, Message: "m"}}
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "analysis-attribution", "error") {
			t.Fatalf("post-findings analysis race result: %+v", result)
		}
		if result.FindingsStatus != FindingsUnavailable || result.FindingsTotal != 0 || len(result.Findings) != 0 {
			t.Fatalf("racing findings must not be published: %+v", result)
		}
		checkResult(t, result)
	})
	t.Run("candidate changes during findings retrieval", func(t *testing.T) {
		s := newScenario(t)
		s.server.onIssues = func() {
			s.git.candidate.CommitSHA = "cccccccccccccccccccccccccccccccccccccccc"
		}
		s.server.issues = []RawIssue{{Key: "issue-1", Rule: "go:S1", Type: "CODE_SMELL", Severity: "MAJOR", Component: s.config.ProjectKey + ":a.go", Project: s.config.ProjectKey, Message: "m"}}
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "candidate-changed", "error") {
			t.Fatalf("findings candidate race result: %+v", result)
		}
		if result.FindingsStatus != FindingsUnavailable || len(result.Findings) != 0 {
			t.Fatalf("racing findings must not be published: %+v", result)
		}
		checkResult(t, result)
	})
	t.Run("coverage changes during findings retrieval", func(t *testing.T) {
		s := newScenario(t)
		s.server.onIssues = func() {
			s.coverage.verifyErr = errors.New("coverage replaced")
		}
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "coverage-changed", "error") {
			t.Fatalf("findings coverage race result: %+v", result)
		}
		if result.FindingsStatus != FindingsUnavailable {
			t.Fatalf("coverage race findings status: %+v", result)
		}
		checkResult(t, result)
	})
	t.Run("snapshot changes during findings retrieval", func(t *testing.T) {
		s := newScenario(t)
		s.server.onIssues = func() {
			s.snapshot.verifyErr = errors.New("snapshot source changed")
		}
		s.server.issues = []RawIssue{{Key: "issue-1", Rule: "go:S1", Type: "CODE_SMELL", Severity: "MAJOR", Component: s.config.ProjectKey + ":a.go", Project: s.config.ProjectKey, Message: "m"}}
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "snapshot-changed", "error") {
			t.Fatalf("findings snapshot race result: %+v", result)
		}
		if result.FindingsStatus != FindingsUnavailable || len(result.Findings) != 0 {
			t.Fatalf("racing findings must not be published: %+v", result)
		}
		checkResult(t, result)
	})
}
