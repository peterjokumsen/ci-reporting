package sonarlocal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// GitInspector reads committed candidate and baseline provenance.
type GitInspector interface {
	Inspect(ctx context.Context, repoRoot string) (GitCandidate, error)
}

// GitCandidate is a deterministic snapshot of local Git provenance.
type GitCandidate struct {
	CommitSHA      string
	Branch         string
	Clean          bool
	BaselineBranch string
	BaselineSHA    string
}

// CoverageEvidence contains per-language report validation evidence.
type CoverageEvidence struct {
	Reports []CoverageReport
}

// CoveragePreparer prepares and validates fresh full-scope coverage reports.
type CoveragePreparer interface {
	Prepare(ctx context.Context, repoRoot string, config Config) (CoverageEvidence, error)
	Verify(ctx context.Context, repoRoot string, evidence CoverageEvidence) error
}

// ToolInfo identifies the verified invocation-owned scanner tool. Close
// releases the invocation copy and its cache lock and must be called after
// scanner execution.
type ToolInfo struct {
	Path    string
	Version string
	Flavor  string
	Cached  bool
	release func() error
}

// Close releases the invocation-owned scanner distribution and cache lock.
func (t ToolInfo) Close() error {
	if t.release == nil {
		return nil
	}
	return t.release()
}

// ToolProvider ensures the pinned scanner tool is available in the tool cache.
type ToolProvider interface {
	Ensure(ctx context.Context, repoRoot string, config Config) (ToolInfo, error)
}

// ScanRequest describes one scanner invocation.
type ScanRequest struct {
	RepoRoot     string
	Executable   string
	Args         []string
	Token        string
	MetadataPath string
}

// ScanOutcome contains parsed scanner metadata and bounded output tail.
type ScanOutcome struct {
	Metadata   ScannerMetadata
	OutputTail string
}

// ScannerRunner invokes the SonarScanner CLI.
type ScannerRunner interface {
	Run(ctx context.Context, request ScanRequest) (ScanOutcome, error)
}

// OrganizationCapability is the organization subscription/capability evidence.
type OrganizationCapability struct {
	Subscription string
}

// ProjectCapability is the validated existing Sonar project identity.
type ProjectCapability struct {
	Key          string
	Organization string
	Qualifier    string
	Visibility   string
}

// AnalysisModeEvidence is the explicit project analysis-mode observation.
type AnalysisModeEvidence struct {
	Mode           string
	SettingPresent bool
}

// BranchSummary is one existing Sonar project branch.
type BranchSummary struct {
	Name   string
	IsMain bool
}

// TaskStatus is one Compute Engine task observation.
type TaskStatus struct {
	ID           string
	Status       string
	AnalysisID   string
	ComponentKey string
	ErrorMessage string
}

// AnalysisSummary is one project analysis observation.
type AnalysisSummary struct {
	Key      string
	Revision string
}

// SonarServer is the bounded read-only SonarCloud API surface.
type SonarServer interface {
	CheckOrganization(ctx context.Context, organization string) (OrganizationCapability, error)
	CheckProject(ctx context.Context, organization, projectKey string) (ProjectCapability, error)
	CheckAnalysisMode(ctx context.Context, organization, projectKey string) (AnalysisModeEvidence, error)
	ListBranches(ctx context.Context, organization, projectKey string) ([]BranchSummary, error)
	GetTask(ctx context.Context, taskID string) (TaskStatus, error)
	SearchAnalyses(ctx context.Context, organization, projectKey, branch string) ([]AnalysisSummary, error)
	GetGate(ctx context.Context, organization, projectKey, analysisID string) (Gate, error)
	SearchIssues(ctx context.Context, organization, projectKey, branch string) ([]RawIssue, error)
}

// Request configures one runner invocation.
type Request struct {
	RepoRoot               string
	Config                 Config
	Submit                 bool
	Target                 string
	Token                  string
	CoverageTimeout        time.Duration
	ToolTimeout            time.Duration
	ScanTimeout            time.Duration
	TaskTimeout            time.Duration
	PollInterval           time.Duration
	MaxPollAttempts        int
	MaxAttributionAttempts int
	Random                 io.Reader
}

// Runner orchestrates Git, coverage, scanner, Sonar API and pure decisions.
type Runner struct {
	Git       GitInspector
	Coverage  CoveragePreparer
	Tools     ToolProvider
	Scanner   ScannerRunner
	Server    SonarServer
	Locker    TargetLocker
	Snapshot  WorkspaceSnapshotter
	Now       func() time.Time
	Sleep     func(context.Context, time.Duration) error
	RemoveAll func(string) error
}

func sleepContext(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

const (
	diagnosticAuthRejected     = "auth-rejected"
	diagnosticRunnerIncomplete = "runner-incomplete"
)

// Run executes read-only preflight by default and isolated cloud analysis only
// when Submit is explicitly requested.
func (r Runner) Run(ctx context.Context, request Request) Result {
	state := r.newRunState(request)
	defer state.cleanup()
	if result, done := state.initialize(); done {
		return result
	}
	if result, done := state.resolveCandidate(ctx); done {
		return result
	}
	if result, done := state.resolveTarget(); done {
		return result
	}
	if result, done := state.prepareCoverage(ctx); done {
		return result
	}
	if result, done := state.revalidateProvenance(ctx); done {
		return result
	}
	if !request.Submit {
		return state.finish()
	}
	if result, done := state.validatePlan(ctx); done {
		return result
	}
	if result, done := state.validateProject(ctx); done {
		return result
	}
	if result, done := state.validateAnalysisMode(ctx); done {
		return result
	}
	if result, done := state.validateTargetAvailability(ctx); done {
		return result
	}
	return state.submit(ctx)
}

type runState struct {
	runner          Runner
	request         Request
	result          Result
	root            string
	token           string
	target          string
	taskID          string
	sanitize        func(string) string
	candidate       GitCandidate
	coverage        CoverageEvidence
	capability      CapabilityEvidence
	releaseLock     func() error
	snapshot        CandidateSnapshot
	snapshotOpen    bool
	snapshotWorkDir string
	scannerTool     *ToolInfo
}

func (s *runState) releaseScannerTool() {
	if s.scannerTool != nil {
		_ = s.scannerTool.Close()
		s.scannerTool = nil
	}
}

func (s *runState) cleanup() {
	if s.snapshotOpen && s.runner.Snapshot != nil {
		_ = s.runner.Snapshot.Remove(context.Background(), s.root, s.snapshot)
		s.snapshotOpen = false
	}
	if s.releaseLock != nil {
		_ = s.releaseLock()
		s.releaseLock = nil
	}
}

func normalizeCandidate(candidate GitCandidate) GitCandidate {
	normalized := GitCandidate{
		CommitSHA:      strings.TrimSpace(candidate.CommitSHA),
		Branch:         strings.TrimSpace(candidate.Branch),
		Clean:          candidate.Clean,
		BaselineBranch: strings.TrimSpace(candidate.BaselineBranch),
		BaselineSHA:    strings.TrimSpace(candidate.BaselineSHA),
	}
	if sha, ok := NormalizeSHA(normalized.CommitSHA); ok {
		normalized.CommitSHA = sha
	}
	if sha, ok := NormalizeSHA(normalized.BaselineSHA); ok {
		normalized.BaselineSHA = sha
	}
	return normalized
}

// CompareGitCandidate deterministically verifies that candidate provenance did not change.
func CompareGitCandidate(expected, actual GitCandidate) error {
	want := normalizeCandidate(expected)
	got := normalizeCandidate(actual)
	if want.CommitSHA == "" || want.Branch == "" || want.BaselineBranch == "" || want.BaselineSHA == "" {
		return errors.New("expected candidate provenance is incomplete")
	}
	if !want.Clean {
		return errors.New("expected candidate was not clean")
	}
	if got.CommitSHA != want.CommitSHA {
		return fmt.Errorf("candidate HEAD changed from %s to %s", want.CommitSHA, got.CommitSHA)
	}
	if got.Branch != want.Branch {
		return fmt.Errorf("candidate branch changed from %q to %q", want.Branch, got.Branch)
	}
	if !got.Clean {
		return errors.New("candidate working tree became dirty")
	}
	if got.BaselineBranch != want.BaselineBranch || got.BaselineSHA != want.BaselineSHA {
		return fmt.Errorf("candidate baseline changed from %s/%s to %s/%s", want.BaselineBranch, want.BaselineSHA, got.BaselineBranch, got.BaselineSHA)
	}
	return nil
}

func (r Runner) newRunState(request Request) *runState {
	now := time.Now
	if r.Now != nil {
		now = r.Now
	}
	mode := ModePreflight
	if request.Submit {
		mode = ModeSubmit
	}
	result := NewResult(mode, now().UTC().Format(time.RFC3339))
	result.Project = Project{
		Key:             request.Config.ProjectKey,
		Organization:    request.Config.Organization,
		HostURL:         request.Config.HostURL,
		NamespacePrefix: request.Config.Local.TargetNamespacePrefix,
	}
	token := strings.TrimSpace(request.Token)
	result.Submission = Submission{
		Requested:      request.Submit,
		AuthConfigured: token != "",
	}
	capability := result.Capability
	return &runState{
		runner:     r,
		request:    request,
		result:     result,
		token:      token,
		sanitize:   func(value string) string { return RedactSecrets(value, token) },
		capability: capability,
	}
}

func (s *runState) fail(status, code, message string) Result {
	s.result.RecordFailure(status, "error", code, message)
	return s.finish()
}

func (s *runState) finish() Result {
	s.result.Finalize()
	return s.result
}

func (s *runState) initialize() (Result, bool) {
	root, err := filepath.Abs(s.request.RepoRoot)
	if err != nil {
		return s.fail(StatusInvalid, "repo-root-invalid", "Repository root is invalid."), true
	}
	s.root = root
	if s.runner.Git == nil || s.runner.Coverage == nil || s.runner.Tools == nil || s.runner.Scanner == nil || s.runner.Server == nil {
		return s.fail(StatusInvalid, diagnosticRunnerIncomplete, "Local Sonar runner adapters are not configured."), true
	}
	if s.request.Submit && s.runner.Snapshot == nil {
		return s.fail(StatusInvalid, diagnosticRunnerIncomplete, "Isolated candidate snapshot adapter is required for cloud submission."), true
	}
	return Result{}, false
}

func (s *runState) resolveCandidate(ctx context.Context) (Result, bool) {
	candidate, err := s.runner.Git.Inspect(ctx, s.root)
	if err != nil {
		return s.fail(StatusUnavailable, "git-unavailable", "Git provenance could not be read: "+s.sanitize(err.Error())), true
	}
	cleanSHA, shaOK := NormalizeSHA(candidate.CommitSHA)
	baselineSHA, baselineOK := NormalizeSHA(candidate.BaselineSHA)
	s.result.Candidate = Candidate{
		CommitSHA: strings.TrimSpace(candidate.CommitSHA),
		Branch:    strings.TrimSpace(candidate.Branch),
		Clean:     candidate.Clean,
		Baseline: Baseline{
			Branch:    strings.TrimSpace(candidate.BaselineBranch),
			CommitSHA: strings.TrimSpace(candidate.BaselineSHA),
		},
	}
	if !candidate.Clean {
		return s.fail(StatusBlocked, "dirty-candidate", "Working tree is not clean; commit or remove local changes before continuing."), true
	}
	if !shaOK || !baselineOK || s.result.Candidate.Branch == "" || s.result.Candidate.Baseline.Branch == "" {
		return s.fail(StatusBlocked, "candidate-invalid", "Candidate commit, branch or reference baseline is missing or invalid."), true
	}
	s.result.Candidate.CommitSHA = cleanSHA
	s.result.Candidate.Baseline.CommitSHA = baselineSHA
	s.candidate = normalizeCandidate(GitCandidate{
		CommitSHA:      cleanSHA,
		Branch:         s.result.Candidate.Branch,
		Clean:          true,
		BaselineBranch: s.result.Candidate.Baseline.Branch,
		BaselineSHA:    baselineSHA,
	})
	return Result{}, false
}

func (s *runState) resolveTarget() (Result, bool) {
	target := strings.TrimSpace(s.request.Target)
	if target == "" && !s.request.Submit {
		proposed, err := ProposeTarget(s.request.Config.Local.TargetNamespacePrefix, s.result.Candidate.CommitSHA, s.request.Random)
		if err != nil {
			return s.fail(StatusUnavailable, "target-generation-failed", "Isolated target could not be generated: "+s.sanitize(err.Error())), true
		}
		target = proposed
	}
	if target == "" {
		return s.fail(StatusBlocked, "target-required", "Explicit isolated target is required for cloud submission (--target)."), true
	}
	if err := ValidateTarget(s.request.Config.Local.TargetNamespacePrefix, target, s.result.Candidate.CommitSHA); err != nil {
		return s.fail(StatusBlocked, "target-invalid", "Isolated target validation failed: "+s.sanitize(err.Error())), true
	}
	s.target = target
	s.result.Project.TargetBranch = target
	return Result{}, false
}

func (s *runState) prepareCoverage(ctx context.Context) (Result, bool) {
	if s.request.Submit && s.token == "" {
		return s.fail(StatusBlocked, "auth-missing", "SONAR_TOKEN must be provided through the environment for explicit cloud submission; credentials are never accepted as CLI arguments."), true
	}
	if !s.request.Submit && s.token == "" {
		s.result.AddDiagnostic("warning", "auth-missing", "SONAR_TOKEN is not set; this read-only preflight cannot authorize cloud submission.")
	}
	coverageTimeout := defaultDuration(s.request.CoverageTimeout, 10*time.Minute)
	coverageCtx, cancelCoverage := context.WithTimeout(ctx, coverageTimeout)
	evidence, coverageErr := s.runner.Coverage.Prepare(coverageCtx, s.root, s.request.Config)
	cancelCoverage()
	if evidence.Reports == nil {
		evidence.Reports = []CoverageReport{}
	}
	s.result.Scope.Reports = evidence.Reports
	s.result.Scope.Coverage = ComputeCoverageStatus(evidence.Reports)
	if coverageErr == nil {
		if scopeErr := ValidateCoverageEvidenceConfig(s.request.Config, evidence.Reports); scopeErr != nil {
			coverageErr = scopeErr
		}
	}
	if coverageErr != nil || s.result.Scope.Coverage != CoverageFull {
		message := "Fresh full-scope coverage reports for every configured command are required; partial or affected-only coverage is not full parity."
		if coverageErr != nil {
			message += " " + s.sanitize(coverageErr.Error())
		}
		return s.fail(StatusUnavailable, "coverage-unavailable", message), true
	}
	for _, report := range s.result.Scope.Reports {
		if err := ValidateCoverageDigest(report); err != nil {
			return s.fail(StatusUnavailable, "coverage-invalid", s.sanitize(err.Error())), true
		}
	}
	s.coverage = CoverageEvidence{Reports: append([]CoverageReport(nil), s.result.Scope.Reports...)}
	return Result{}, false
}

func (s *runState) revalidateProvenance(ctx context.Context) (Result, bool) {
	candidate, err := s.runner.Git.Inspect(ctx, s.root)
	if err != nil {
		return s.fail(StatusUnavailable, "candidate-recheck-failed", "Candidate provenance could not be revalidated: "+s.sanitize(err.Error())), true
	}
	if err := CompareGitCandidate(s.candidate, candidate); err != nil {
		return s.fail(StatusUnavailable, "candidate-changed", "Candidate changed during execution; fail closed without claiming success: "+s.sanitize(err.Error())), true
	}
	if err := s.runner.Coverage.Verify(ctx, s.root, s.coverage); err != nil {
		return s.fail(StatusUnavailable, "coverage-changed", "Coverage evidence changed or became invalid during execution; fail closed: "+s.sanitize(err.Error())), true
	}
	if s.snapshotOpen {
		allowedGenerated := []string{}
		if s.snapshotWorkDir != "" {
			allowedGenerated = append(allowedGenerated, s.snapshotWorkDir)
		}
		if err := s.runner.Snapshot.Verify(ctx, s.root, s.snapshot, s.coverage.Reports, s.request.Config, allowedGenerated); err != nil {
			return s.fail(StatusUnavailable, "snapshot-changed", "Isolated candidate snapshot changed or became invalid during execution; fail closed: "+s.sanitize(err.Error())), true
		}
	}
	return Result{}, false
}

func (s *runState) recordCapability(evidence CapabilityEvidence) {
	s.capability = evidence
	s.result.Capability = evidence
}

func (s *runState) validatePlan(ctx context.Context) (Result, bool) {
	organization, err := s.runner.Server.CheckOrganization(ctx, s.request.Config.Organization)
	if err != nil {
		return s.apiFailure("organization-capability", err), true
	}
	evidence := s.capability
	evidence.Plan = NormalizePlan(organization.Subscription)
	s.recordCapability(evidence)
	if evidence.Plan == PlanPaid || evidence.Plan == PlanTeam || evidence.Plan == PlanEnterprise || evidence.Plan == PlanOSS {
		return Result{}, false
	}
	decision := EvaluateCapability(evidence)
	s.recordCapability(decision.Evidence)
	return s.fail(StatusBlocked, decision.Code, decision.Message), true
}

func (s *runState) validateProject(ctx context.Context) (Result, bool) {
	project, err := s.runner.Server.CheckProject(ctx, s.request.Config.Organization, s.request.Config.ProjectKey)
	if err != nil {
		return s.apiFailure("project-validation", err), true
	}
	evidence := s.capability
	evidence.ProjectVisibility = NormalizeVisibility(project.Visibility)
	s.recordCapability(evidence)
	if project.Key != s.request.Config.ProjectKey || project.Organization != s.request.Config.Organization || project.Qualifier != "TRK" {
		return s.fail(StatusBlocked, "project-mismatch",
			"Sonar host/project validation failed: existing project identity does not match the configured project."), true
	}
	if evidence.ProjectVisibility == CapabilityUnknown {
		decision := EvaluateCapability(evidence)
		s.recordCapability(decision.Evidence)
		return s.fail(StatusBlocked, decision.Code, decision.Message), true
	}
	if evidence.Plan == PlanOSS && evidence.ProjectVisibility != VisibilityPublic {
		decision := EvaluateCapability(evidence)
		s.recordCapability(decision.Evidence)
		return s.fail(StatusBlocked, decision.Code, decision.Message), true
	}
	return Result{}, false
}

func (s *runState) validateAnalysisMode(ctx context.Context) (Result, bool) {
	modeEvidence, err := s.runner.Server.CheckAnalysisMode(ctx, s.request.Config.Organization, s.request.Config.ProjectKey)
	evidence := s.capability
	if err != nil {
		evidence.AnalysisMode = CapabilityUnknown
		evidence.BranchAnalysis = CapabilityUnknown
		s.recordCapability(evidence)
		return s.apiFailure("analysis-mode", err), true
	}
	evidence.AnalysisMode = NormalizeAnalysisMode(modeEvidence.Mode)
	decision := EvaluateCapability(evidence)
	s.recordCapability(decision.Evidence)
	if !decision.Allowed {
		return s.fail(StatusBlocked, decision.Code, decision.Message), true
	}
	return Result{}, false
}

func (s *runState) validateTargetAvailability(ctx context.Context) (Result, bool) {
	if s.releaseLock == nil {
		locker := s.runner.Locker
		if locker == nil {
			locker = FileTargetLock{}
		}
		release, err := locker.Lock(ctx, s.root, s.target)
		if err != nil {
			if errors.Is(err, ErrTargetLocked) {
				return s.fail(StatusBlocked, "target-in-use",
					"Isolated target is already in use by another local submission; use a fresh unique target."), true
			}
			return s.fail(StatusUnavailable, "target-lock-failed", "Isolated target could not be locked: "+s.sanitize(err.Error())), true
		}
		s.releaseLock = release
	}
	branches, err := s.runner.Server.ListBranches(ctx, s.request.Config.Organization, s.request.Config.ProjectKey)
	if err != nil {
		return s.apiFailure("branch-list", err), true
	}
	if err := ValidateBranchList(branches); err != nil {
		return s.fail(StatusUnavailable, "branch-list-invalid", "Sonar project branch list is malformed; target collision check cannot be trusted: "+s.sanitize(err.Error())), true
	}
	for _, branch := range branches {
		if branch.Name == s.target {
			return s.fail(StatusBlocked, "target-collision",
				"Isolated target branch collision: target already exists on the Sonar project; use a fresh unique target."), true
		}
	}
	return Result{}, false
}

func (s *runState) submit(ctx context.Context) Result {
	if result, done := s.prepareScanner(ctx); done {
		return result
	}
	if result, done := s.waitTask(ctx); done {
		return result
	}
	if result, done := s.verifyAnalysisAndGate(ctx); done {
		return result
	}
	if result, done := s.collectFindings(ctx); done {
		return result
	}
	s.finalizeVerdict()
	return s.finish()
}

func (s *runState) prepareScanner(ctx context.Context) (Result, bool) {
	defer s.releaseScannerTool()
	if result, done := s.ensureScannerTool(ctx); done {
		return result, true
	}
	if result, done := s.revalidateProvenance(ctx); done {
		return result, true
	}
	if result, done := s.validateTargetAvailability(ctx); done {
		return result, true
	}
	if result, done := s.createScannerSnapshot(ctx); done {
		return result, true
	}
	return s.executeScanner(ctx)
}

func (s *runState) ensureScannerTool(ctx context.Context) (Result, bool) {
	toolTimeout := defaultDuration(s.request.ToolTimeout, 5*time.Minute)
	toolCtx, cancelTool := context.WithTimeout(ctx, toolTimeout)
	tool, toolErr := s.runner.Tools.Ensure(toolCtx, s.root, s.request.Config)
	cancelTool()
	if toolErr != nil {
		return s.fail(StatusUnavailable, "tool-unavailable", "Pinned SonarScanner tool could not be prepared: "+s.sanitize(toolErr.Error())), true
	}
	if tool.Path == "" {
		_ = tool.Close()
		return s.fail(StatusUnavailable, "tool-unavailable", "Pinned SonarScanner tool path is empty."), true
	}
	s.scannerTool = &tool
	return Result{}, false
}

func (s *runState) createScannerSnapshot(ctx context.Context) (Result, bool) {
	if s.runner.Snapshot == nil {
		return s.fail(StatusInvalid, diagnosticRunnerIncomplete, "Isolated candidate snapshot adapter is required for cloud submission."), true
	}
	snapshot, snapshotErr := s.runner.Snapshot.Create(ctx, s.root, s.result.Candidate.CommitSHA, s.coverage.Reports, s.request.Config)
	if snapshotErr != nil {
		return s.fail(StatusUnavailable, "snapshot-unavailable", "Isolated candidate snapshot could not be prepared: "+s.sanitize(snapshotErr.Error())), true
	}
	s.snapshot = snapshot
	s.snapshotOpen = true
	if result, done := s.revalidateProvenance(ctx); done {
		return result, true
	}
	return Result{}, false
}

func (s *runState) executeScanner(ctx context.Context) (Result, bool) {
	scanRoot := s.snapshot.Root
	workDirRelative := filepath.ToSlash(filepath.Join("dist", "sonar-local", "runs", s.target))
	if snapshotWorkDirConflict(s.snapshot, workDirRelative) {
		return s.fail(StatusBlocked, "workdir-conflict", "Scanner working directory conflicts with committed or prepared snapshot evidence."), true
	}
	if err := prepareSnapshotWorkDir(scanRoot, workDirRelative, s.runner.RemoveAll); err != nil {
		return s.fail(StatusUnavailable, "workdir-unavailable", "Scanner working directory could not be created: "+s.sanitize(err.Error())), true
	}
	s.snapshotWorkDir = workDirRelative
	defer func() {
		_ = removeSnapshotWorkDir(scanRoot, workDirRelative, s.runner.RemoveAll)
		s.snapshotWorkDir = ""
	}()
	if result, done := s.revalidateProvenance(ctx); done {
		return result, true
	}
	request, err := s.scannerRequest(scanRoot, workDirRelative)
	if err != nil {
		return s.fail(StatusInvalid, "scanner-args-invalid", s.sanitize(err.Error())), true
	}
	s.result.Submission.UploadAttempted = true
	outcome, scanErr := s.runScanner(ctx, request)
	if scanErr != nil {
		return s.fail(StatusUnavailable, "scanner-failed", s.scannerFailureMessage(scanErr, outcome.OutputTail)), true
	}
	if result, done := s.revalidateProvenance(ctx); done {
		return result, true
	}
	if err := ValidateScannerMetadata(outcome.Metadata, s.request.Config, s.target); err != nil {
		return s.fail(StatusUnavailable, "scanner-metadata-invalid", "Scanner metadata validation failed: "+s.sanitize(err.Error())), true
	}
	s.taskID = outcome.Metadata.CETaskID
	return Result{}, false
}

func (s *runState) scannerRequest(scanRoot, workDirRelative string) (ScanRequest, error) {
	workDir := filepath.Join(scanRoot, filepath.FromSlash(workDirRelative))
	metadataPath := filepath.Join(workDir, "report-task.txt")
	args, err := s.request.Config.ScannerArgs(scanRoot, s.target, s.result.Candidate.Baseline.Branch, workDir, metadataPath)
	if err != nil {
		return ScanRequest{}, err
	}
	return ScanRequest{
		RepoRoot:     scanRoot,
		Executable:   s.scannerTool.Path,
		Args:         args,
		Token:        s.token,
		MetadataPath: metadataPath,
	}, nil
}

func (s *runState) runScanner(ctx context.Context, request ScanRequest) (ScanOutcome, error) {
	scanTimeout := defaultDuration(s.request.ScanTimeout, 10*time.Minute)
	scanCtx, cancelScan := context.WithTimeout(ctx, scanTimeout)
	defer cancelScan()
	return s.runner.Scanner.Run(scanCtx, request)
}

func (s *runState) scannerFailureMessage(scanErr error, outputTail string) string {
	message := "SonarScanner failed: " + s.sanitize(scanErr.Error())
	if strings.TrimSpace(outputTail) != "" {
		message += " output=" + s.sanitize(outputTail)
	}
	return strings.TrimSpace(message)
}

func (s *runState) waitTask(ctx context.Context) (Result, bool) {
	task, taskErr := s.runner.waitForTask(ctx, s.request, s.taskID, s.sanitize)
	if taskErr == nil {
		s.setTaskEvidence(task)
		return Result{}, false
	}
	if task.ID != "" || task.Status != "" {
		s.setTaskEvidence(task)
	}
	if errors.Is(taskErr, context.DeadlineExceeded) || errors.Is(taskErr, context.Canceled) {
		return s.fail(StatusUnavailable, "task-timeout", "Timed out waiting for the exact submitted Compute Engine task; no success is claimed."), true
	}
	if errors.Is(taskErr, ErrAuthentication) {
		return s.fail(StatusBlocked, diagnosticAuthRejected, s.sanitize(taskErr.Error())), true
	}
	return s.fail(StatusUnavailable, "task-failed", s.sanitize(taskErr.Error())), true
}

func (s *runState) setTaskEvidence(task TaskStatus) {
	s.result.Task = &TaskEvidence{ID: task.ID, Status: task.Status, AnalysisID: task.AnalysisID}
}

func (s *runState) verifyAnalysisAndGate(ctx context.Context) (Result, bool) {
	_, analysisErr := s.runner.verifyAnalysis(ctx, s.request, s.target, s.result.Task.AnalysisID, s.result.Candidate.CommitSHA, s.sanitize)
	if analysisErr != nil {
		if errors.Is(analysisErr, ErrAuthentication) {
			return s.fail(StatusBlocked, diagnosticAuthRejected, s.sanitize(analysisErr.Error())), true
		}
		return s.fail(StatusUnavailable, "analysis-attribution", s.sanitize(analysisErr.Error())), true
	}
	if s.result.Task != nil {
		s.result.Task.Revision = s.result.Candidate.CommitSHA
	}
	gate, err := s.runner.Server.GetGate(ctx, s.request.Config.Organization, s.request.Config.ProjectKey, s.result.Task.AnalysisID)
	if err != nil {
		return s.apiFailure("gate-evidence", err), true
	}
	normalizedGate, gateErr := NormalizeGateStatus(gate.RawStatus)
	if gate.Status != "" && gate.RawStatus == "" {
		normalizedGate, gateErr = NormalizeGateStatus(gate.Status)
		gate.RawStatus = gate.Status
	}
	if gate.Conditions == nil {
		gate.Conditions = []GateCondition{}
	}
	if gateErr != nil {
		s.result.Gate = Gate{Status: GateUnknown, RawStatus: gate.RawStatus, Conditions: gate.Conditions}
		return s.fail(StatusUnavailable, "gate-status-unknown", "Quality gate status is unknown or unavailable; no success is claimed."), true
	}
	s.result.Gate = Gate{Status: normalizedGate, RawStatus: gate.RawStatus, Conditions: gate.Conditions}
	return Result{}, false
}

func (s *runState) collectFindings(ctx context.Context) (Result, bool) {
	s.result.FindingsStatus = FindingsUnavailable
	if result, done := s.verifyFindingsAttribution(ctx); done {
		return result, true
	}
	issues, err := s.runner.Server.SearchIssues(ctx, s.request.Config.Organization, s.request.Config.ProjectKey, s.target)
	if err != nil {
		return s.apiFailure("findings-evidence", err), true
	}
	if result, done := s.verifyFindingsAttribution(ctx); done {
		return result, true
	}
	findings, normalizeErr := NormalizeFindings(issues, s.request.Config, s.target)
	if normalizeErr != nil {
		return s.fail(StatusUnavailable, "findings-invalid", "Actionable findings evidence is invalid or incompletely attributed: "+s.sanitize(normalizeErr.Error())), true
	}
	if result, done := s.revalidateProvenance(ctx); done {
		return result, true
	}
	s.result.Findings = findings
	s.result.FindingsTotal = len(findings)
	s.result.FindingsStatus = FindingsAvailable
	return Result{}, false
}

func (s *runState) verifyFindingsAttribution(ctx context.Context) (Result, bool) {
	if _, err := s.runner.verifyAnalysis(ctx, s.request, s.target, s.result.Task.AnalysisID, s.result.Candidate.CommitSHA, s.sanitize); err != nil {
		if errors.Is(err, ErrAuthentication) {
			return s.fail(StatusBlocked, diagnosticAuthRejected, s.sanitize(err.Error())), true
		}
		return s.fail(StatusUnavailable, "analysis-attribution", "Findings attribution could not be verified: "+s.sanitize(err.Error())), true
	}
	return s.revalidateProvenance(ctx)
}

func (s *runState) finalizeVerdict() {
	if s.result.Gate.Status == GateFailed || s.result.Gate.Status == GateWarning {
		s.result.RecordFailure(StatusGateFailed, "error", "gate-failed",
			fmt.Sprintf("Quality gate status %s is not passing for exact analysis %s.", s.result.Gate.RawStatus, s.result.Task.AnalysisID))
	}
	if len(s.result.Findings) > 0 {
		s.result.RecordFailure(StatusFindings, "error", "findings-present",
			fmt.Sprintf("%d actionable analyzer finding(s) were reported for target %s.", len(s.result.Findings), s.target))
	}
}

func (s *runState) apiFailure(operation string, err error) Result {
	if errors.Is(err, ErrAuthentication) {
		return s.fail(StatusBlocked, diagnosticAuthRejected, operation+": "+s.sanitize(err.Error()))
	}
	return s.fail(StatusUnavailable, "api-unavailable", operation+": "+s.sanitize(err.Error()))
}

func (r Runner) waitForTask(ctx context.Context, request Request, taskID string, sanitize func(string) string) (TaskStatus, error) {
	timeout := defaultDuration(request.TaskTimeout, 5*time.Minute)
	taskCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	attempts := request.MaxPollAttempts
	if attempts <= 0 {
		attempts = 100
	}
	interval := request.PollInterval
	if interval <= 0 {
		interval = 3 * time.Second
	}
	sleep := r.Sleep
	if sleep == nil {
		sleep = sleepContext
	}
	var last TaskStatus
	for attempt := 0; attempt < attempts; attempt++ {
		task, err := r.Server.GetTask(taskCtx, taskID)
		if err != nil {
			return last, classifyTaskRequestError(taskID, err, sanitize)
		}
		last = task
		if err := validateTaskIdentity(task, taskID, request.Config.ProjectKey); err != nil {
			return task, err
		}
		terminal, statusErr := evaluateTaskStatus(task, taskID, request.Config.ProjectKey, sanitize)
		if statusErr != nil {
			return task, statusErr
		}
		if terminal {
			task.Status = "SUCCESS"
			return task, nil
		}
		if attempt == attempts-1 {
			return task, fmt.Errorf("Compute Engine task %s remained %s after %d attempts", taskID, strings.ToUpper(strings.TrimSpace(task.Status)), attempts)
		}
		if err := sleep(taskCtx, interval); err != nil {
			return task, context.DeadlineExceeded
		}
	}
	return last, fmt.Errorf("Compute Engine task %s did not complete within %d attempts", taskID, attempts)
}

func classifyTaskRequestError(taskID string, err error, sanitize func(string) string) error {
	if errors.Is(err, ErrAuthentication) {
		return err
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return context.DeadlineExceeded
	}
	return fmt.Errorf("get Compute Engine task %s: %s", taskID, sanitize(err.Error()))
}

func validateTaskIdentity(task TaskStatus, taskID, projectKey string) error {
	if task.ID != "" && task.ID != taskID {
		return fmt.Errorf("Compute Engine task id %q does not match submitted task %q", task.ID, taskID)
	}
	if task.ComponentKey != "" && task.ComponentKey != projectKey {
		return fmt.Errorf("Compute Engine task project %q does not match %q", task.ComponentKey, projectKey)
	}
	return nil
}

func evaluateTaskStatus(task TaskStatus, taskID, projectKey string, sanitize func(string) string) (bool, error) {
	status := strings.ToUpper(strings.TrimSpace(task.Status))
	switch status {
	case "PENDING", "IN_PROGRESS", "QUEUED":
		return false, nil
	case "SUCCESS":
		if task.ComponentKey != projectKey {
			return false, fmt.Errorf("Compute Engine task project %q does not match %q", task.ComponentKey, projectKey)
		}
		if strings.TrimSpace(task.AnalysisID) == "" {
			return false, fmt.Errorf("Compute Engine task %s succeeded without an analysis id", taskID)
		}
		if task.ErrorMessage != "" {
			return false, fmt.Errorf("Compute Engine task %s returned unexpected error: %s", taskID, sanitize(task.ErrorMessage))
		}
		return true, nil
	case "FAILED", "CANCELED":
		message := strings.TrimSpace(task.ErrorMessage)
		if message == "" {
			message = "no error message provided"
		}
		return false, fmt.Errorf("Compute Engine task %s ended %s: %s", taskID, status, sanitize(message))
	default:
		return false, fmt.Errorf("Compute Engine task %s has unknown status %q", taskID, task.Status)
	}
}

func (r Runner) verifyAnalysis(ctx context.Context, request Request, target, analysisID, candidateSHA string, sanitize func(string) string) (AnalysisSummary, error) {
	attempts := request.MaxAttributionAttempts
	if attempts <= 0 {
		attempts = 5
	}
	interval := request.PollInterval
	if interval <= 0 {
		interval = 3 * time.Second
	}
	sleep := r.Sleep
	if sleep == nil {
		sleep = sleepContext
	}
	for attempt := 0; attempt < attempts; attempt++ {
		analyses, err := r.Server.SearchAnalyses(ctx, request.Config.Organization, request.Config.ProjectKey, target)
		if err != nil {
			if errors.Is(err, ErrAuthentication) {
				return AnalysisSummary{}, err
			}
			return AnalysisSummary{}, fmt.Errorf("read project analyses: %s", sanitize(err.Error()))
		}
		if len(analyses) > 0 {
			return validateIsolatedAnalysis(analyses, analysisID, candidateSHA)
		}
		if attempt == attempts-1 {
			return AnalysisSummary{}, fmt.Errorf("analysis %s was not attributed to the isolated target", analysisID)
		}
		if err := sleep(ctx, interval); err != nil {
			return AnalysisSummary{}, context.DeadlineExceeded
		}
	}
	return AnalysisSummary{}, fmt.Errorf("analysis %s could not be attributed", analysisID)
}

func validateIsolatedAnalysis(analyses []AnalysisSummary, analysisID, candidateSHA string) (AnalysisSummary, error) {
	if len(analyses) != 1 {
		return AnalysisSummary{}, fmt.Errorf("isolated target has %d analyses; expected exactly the submitted analysis %s (stale/racing analysis rejected)", len(analyses), analysisID)
	}
	analysis := analyses[0]
	if strings.TrimSpace(analysis.Key) != analysisID {
		return AnalysisSummary{}, fmt.Errorf("latest analysis %q does not match submitted analysis %q (stale/racing analysis rejected)", analysis.Key, analysisID)
	}
	revision, ok := NormalizeSHA(analysis.Revision)
	if !ok || revision != candidateSHA {
		return AnalysisSummary{}, fmt.Errorf("analysis %s revision %q does not match candidate commit %s", analysisID, analysis.Revision, candidateSHA)
	}
	analysis.Revision = revision
	return analysis, nil
}

func snapshotWorkDirConflict(snapshot CandidateSnapshot, relative string) bool {
	for _, source := range snapshot.Manifest.Sources {
		if snapshotPathsOverlap(relative, source.Path) {
			return true
		}
	}
	for _, report := range snapshot.Manifest.Reports {
		if snapshotPathsOverlap(relative, report.Path) {
			return true
		}
	}
	return false
}

func snapshotPathsOverlap(left, right string) bool {
	left = filepath.ToSlash(filepath.Clean(filepath.FromSlash(left)))
	right = filepath.ToSlash(filepath.Clean(filepath.FromSlash(right)))
	return left == right || strings.HasPrefix(left, right+"/") || strings.HasPrefix(right, left+"/")
}

func prepareSnapshotWorkDir(scanRoot, relative string, removeAll func(string) error) error {
	if removeAll != nil {
		return os.MkdirAll(filepath.Join(scanRoot, filepath.FromSlash(relative)), 0o755)
	}
	fsRoot, err := openRepoFS(scanRoot)
	if err != nil {
		return err
	}
	defer func() { _ = fsRoot.Close() }()
	return fsRoot.mkdirAll("scanner working directory", relative)
}

func removeSnapshotWorkDir(scanRoot, relative string, removeAll func(string) error) error {
	if removeAll != nil {
		return removeAll(filepath.Join(scanRoot, filepath.FromSlash(relative)))
	}
	fsRoot, err := openRepoFS(scanRoot)
	if err != nil {
		return err
	}
	defer func() { _ = fsRoot.Close() }()
	if err := fsRoot.removeAll("scanner working directory", relative); err != nil {
		return err
	}
	parent := filepath.ToSlash(filepath.Dir(filepath.FromSlash(relative)))
	for parent != "." && parent != "/" && parent != "" {
		clean, err := cleanRepoRelativePath("scanner working directory parent", parent)
		if err != nil {
			break
		}
		if err := fsRoot.root.Remove(clean); err != nil {
			break
		}
		parent = filepath.ToSlash(filepath.Dir(filepath.FromSlash(parent)))
	}
	return nil
}

func defaultDuration(value, fallback time.Duration) time.Duration {
	if value <= 0 {
		return fallback
	}
	return value
}

var (
	tokenAssignmentPattern = regexp.MustCompile(`(?i)\b(token|password|login)\s*[=:]\s*[^\s&"']+`)
	authorizationPattern   = regexp.MustCompile(`(?i)(authorization\s*[:=]\s*)(?:bearer\s+)?[^\s,;]+`)
)

// RedactSecrets removes developer credential values and common token patterns
// from diagnostics before any result output.
func RedactSecrets(value, token string) string {
	if strings.TrimSpace(token) != "" {
		value = strings.ReplaceAll(value, token, "[redacted]")
	}
	value = tokenAssignmentPattern.ReplaceAllString(value, "${1}=[redacted]")
	value = authorizationPattern.ReplaceAllString(value, "${1}[redacted]")
	return value
}
