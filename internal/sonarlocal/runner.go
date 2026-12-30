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
}

// ToolInfo identifies the verified cached scanner tool.
type ToolInfo struct {
	Path    string
	Version string
	Flavor  string
	Cached  bool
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

// Run executes read-only preflight by default and isolated cloud analysis only
// when Submit is explicitly requested.
func (r Runner) Run(ctx context.Context, request Request) Result {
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
	sanitize := func(value string) string { return RedactSecrets(value, token) }
	root, err := filepath.Abs(request.RepoRoot)
	if err != nil {
		result.RecordFailure(StatusInvalid, "error", "repo-root-invalid", "Repository root is invalid.")
		result.Finalize()
		return result
	}

	if r.Git == nil || r.Coverage == nil || r.Tools == nil || r.Scanner == nil || r.Server == nil {
		result.RecordFailure(StatusInvalid, "error", "runner-incomplete", "Local Sonar runner adapters are not configured.")
		result.Finalize()
		return result
	}

	candidate, err := r.Git.Inspect(ctx, root)
	if err != nil {
		result.RecordFailure(StatusUnavailable, "error", "git-unavailable", "Git provenance could not be read: "+sanitize(err.Error()))
		result.Finalize()
		return result
	}
	cleanSHA, shaOK := NormalizeSHA(candidate.CommitSHA)
	baselineSHA, baselineOK := NormalizeSHA(candidate.BaselineSHA)
	result.Candidate = Candidate{
		CommitSHA: strings.TrimSpace(candidate.CommitSHA),
		Branch:    strings.TrimSpace(candidate.Branch),
		Clean:     candidate.Clean,
		Baseline: Baseline{
			Branch:    strings.TrimSpace(candidate.BaselineBranch),
			CommitSHA: strings.TrimSpace(candidate.BaselineSHA),
		},
	}
	if !candidate.Clean {
		result.RecordFailure(StatusBlocked, "error", "dirty-candidate", "Working tree is not clean; commit or remove local changes before continuing.")
		result.Finalize()
		return result
	}
	if !shaOK || !baselineOK || result.Candidate.Branch == "" || result.Candidate.Baseline.Branch == "" {
		result.RecordFailure(StatusBlocked, "error", "candidate-invalid", "Candidate commit, branch or reference baseline is missing or invalid.")
		result.Finalize()
		return result
	}
	result.Candidate.CommitSHA = cleanSHA
	result.Candidate.Baseline.CommitSHA = baselineSHA

	target := strings.TrimSpace(request.Target)
	if target == "" && !request.Submit {
		proposed, proposeErr := ProposeTarget(request.Config.Local.TargetNamespacePrefix, cleanSHA, request.Random)
		if proposeErr != nil {
			result.RecordFailure(StatusUnavailable, "error", "target-generation-failed", "Isolated target could not be generated: "+sanitize(proposeErr.Error()))
			result.Finalize()
			return result
		}
		target = proposed
	}
	if target == "" {
		result.RecordFailure(StatusBlocked, "error", "target-required", "Explicit isolated target is required for cloud submission (--target).")
		result.Finalize()
		return result
	}
	if err := ValidateTarget(request.Config.Local.TargetNamespacePrefix, target, cleanSHA); err != nil {
		result.RecordFailure(StatusBlocked, "error", "target-invalid", "Isolated target validation failed: "+sanitize(err.Error()))
		result.Finalize()
		return result
	}
	result.Project.TargetBranch = target

	if request.Submit && token == "" {
		result.RecordFailure(StatusBlocked, "error", "auth-missing", "SONAR_TOKEN must be provided through the environment for explicit cloud submission; credentials are never accepted as CLI arguments.")
		result.Finalize()
		return result
	}
	if !request.Submit && token == "" {
		result.AddDiagnostic("warning", "auth-missing", "SONAR_TOKEN is not set; this read-only preflight cannot authorize cloud submission.")
	}

	coverageTimeout := defaultDuration(request.CoverageTimeout, 10*time.Minute)
	coverageCtx, cancelCoverage := context.WithTimeout(ctx, coverageTimeout)
	evidence, coverageErr := r.Coverage.Prepare(coverageCtx, root, request.Config)
	cancelCoverage()
	if evidence.Reports == nil {
		evidence.Reports = []CoverageReport{}
	}
	result.Scope.Reports = evidence.Reports
	result.Scope.Coverage = ComputeCoverageStatus(evidence.Reports)
	if coverageErr != nil || result.Scope.Coverage != CoverageFull {
		message := "Fresh full-scope Go and Angular coverage reports are required; partial or affected-only coverage is not full parity."
		if coverageErr != nil {
			message += " " + sanitize(coverageErr.Error())
		}
		result.RecordFailure(StatusUnavailable, "error", "coverage-unavailable", message)
		result.Finalize()
		return result
	}
	for _, report := range result.Scope.Reports {
		if err := ValidateCoverageDigest(report); err != nil {
			result.RecordFailure(StatusUnavailable, "error", "coverage-invalid", sanitize(err.Error()))
			result.Finalize()
			return result
		}
	}

	if !request.Submit {
		result.Finalize()
		return result
	}

	if organization, apiErr := r.Server.CheckOrganization(ctx, request.Config.Organization); apiErr != nil {
		r.recordAPIFailure(&result, "organization-capability", apiErr, sanitize)
		result.Finalize()
		return result
	} else {
		subscription := strings.ToUpper(strings.TrimSpace(organization.Subscription))
		if subscription != PlanTeam && subscription != PlanEnterprise {
			plan := subscription
			if plan == "" {
				plan = "UNKNOWN"
			}
			result.RecordFailure(StatusBlocked, "error", "plan-isolation-unavailable",
				fmt.Sprintf("Current SonarCloud plan %s cannot isolate local branch analysis; blocked. Use IDE Connected Mode instead.", plan))
			result.Finalize()
			return result
		}
	}

	project, apiErr := r.Server.CheckProject(ctx, request.Config.Organization, request.Config.ProjectKey)
	if apiErr != nil {
		r.recordAPIFailure(&result, "project-validation", apiErr, sanitize)
		result.Finalize()
		return result
	}
	if project.Key != request.Config.ProjectKey || project.Organization != request.Config.Organization || project.Qualifier != "TRK" {
		result.RecordFailure(StatusBlocked, "error", "project-mismatch",
			"Sonar host/project validation failed: existing project identity does not match the configured project.")
		result.Finalize()
		return result
	}

	branches, apiErr := r.Server.ListBranches(ctx, request.Config.Organization, request.Config.ProjectKey)
	if apiErr != nil {
		r.recordAPIFailure(&result, "branch-list", apiErr, sanitize)
		result.Finalize()
		return result
	}
	for _, branch := range branches {
		if branch.Name == target {
			result.RecordFailure(StatusBlocked, "error", "target-collision",
				"Isolated target branch collision: target already exists on the Sonar project; use a fresh unique target.")
			result.Finalize()
			return result
		}
	}

	toolTimeout := defaultDuration(request.ToolTimeout, 5*time.Minute)
	toolCtx, cancelTool := context.WithTimeout(ctx, toolTimeout)
	tool, toolErr := r.Tools.Ensure(toolCtx, root, request.Config)
	cancelTool()
	if toolErr != nil {
		result.RecordFailure(StatusUnavailable, "error", "tool-unavailable", "Pinned SonarScanner tool could not be prepared: "+sanitize(toolErr.Error()))
		result.Finalize()
		return result
	}
	if tool.Path == "" {
		result.RecordFailure(StatusUnavailable, "error", "tool-unavailable", "Pinned SonarScanner tool path is empty.")
		result.Finalize()
		return result
	}

	workDir := filepath.Join(root, "dist", "sonar-local", "runs", target)
	removeAll := r.RemoveAll
	if removeAll == nil {
		removeAll = os.RemoveAll
	}
	_ = removeAll(workDir)
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		result.RecordFailure(StatusUnavailable, "error", "workdir-unavailable", "Scanner working directory could not be created: "+sanitize(err.Error()))
		result.Finalize()
		return result
	}
	defer func() { _ = removeAll(workDir) }()
	metadataPath := filepath.Join(workDir, "report-task.txt")
	args, err := request.Config.ScannerArgs(root, target, result.Candidate.Baseline.Branch, workDir, metadataPath)
	if err != nil {
		result.RecordFailure(StatusInvalid, "error", "scanner-args-invalid", sanitize(err.Error()))
		result.Finalize()
		return result
	}

	result.Submission.UploadAttempted = true
	scanTimeout := defaultDuration(request.ScanTimeout, 10*time.Minute)
	scanCtx, cancelScan := context.WithTimeout(ctx, scanTimeout)
	outcome, scanErr := r.Scanner.Run(scanCtx, ScanRequest{
		RepoRoot:     root,
		Executable:   tool.Path,
		Args:         args,
		Token:        token,
		MetadataPath: metadataPath,
	})
	cancelScan()
	if scanErr != nil {
		message := "SonarScanner failed: " + sanitize(scanErr.Error())
		if strings.TrimSpace(outcome.OutputTail) != "" {
			message += " output=" + sanitize(outcome.OutputTail)
		}
		result.RecordFailure(StatusUnavailable, "error", "scanner-failed", strings.TrimSpace(message))
		result.Finalize()
		return result
	}
	if err := ValidateScannerMetadata(outcome.Metadata, request.Config, target); err != nil {
		result.RecordFailure(StatusUnavailable, "error", "scanner-metadata-invalid", "Scanner metadata validation failed: "+sanitize(err.Error()))
		result.Finalize()
		return result
	}

	task, taskErr := r.waitForTask(ctx, request, outcome.Metadata.CETaskID, sanitize)
	if taskErr != nil {
		if task.ID != "" || task.Status != "" {
			result.Task = &TaskEvidence{ID: task.ID, Status: task.Status, AnalysisID: task.AnalysisID}
		}
		if errors.Is(taskErr, context.DeadlineExceeded) || errors.Is(taskErr, context.Canceled) {
			result.RecordFailure(StatusUnavailable, "error", "task-timeout", "Timed out waiting for the exact submitted Compute Engine task; no success is claimed.")
		} else if errors.Is(taskErr, ErrAuthentication) {
			result.RecordFailure(StatusBlocked, "error", "auth-rejected", sanitize(taskErr.Error()))
		} else {
			result.RecordFailure(StatusUnavailable, "error", "task-failed", sanitize(taskErr.Error()))
		}
		result.Finalize()
		return result
	}
	result.Task = &TaskEvidence{ID: task.ID, Status: task.Status, AnalysisID: task.AnalysisID}

	if analysisErr := r.verifyAnalysis(ctx, request, target, task.AnalysisID, result.Candidate.CommitSHA, sanitize); analysisErr != nil {
		if errors.Is(analysisErr, ErrAuthentication) {
			result.RecordFailure(StatusBlocked, "error", "auth-rejected", sanitize(analysisErr.Error()))
		} else {
			result.RecordFailure(StatusUnavailable, "error", "analysis-attribution", sanitize(analysisErr.Error()))
		}
		result.Finalize()
		return result
	}

	gate, apiErr := r.Server.GetGate(ctx, request.Config.Organization, request.Config.ProjectKey, task.AnalysisID)
	if apiErr != nil {
		r.recordAPIFailure(&result, "gate-evidence", apiErr, sanitize)
		result.Finalize()
		return result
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
		result.Gate = Gate{Status: GateUnknown, RawStatus: gate.RawStatus, Conditions: gate.Conditions}
		result.RecordFailure(StatusUnavailable, "error", "gate-status-unknown", "Quality gate status is unknown or unavailable; no success is claimed.")
		result.Finalize()
		return result
	}
	result.Gate = Gate{Status: normalizedGate, RawStatus: gate.RawStatus, Conditions: gate.Conditions}

	issues, apiErr := r.Server.SearchIssues(ctx, request.Config.Organization, request.Config.ProjectKey, target)
	if apiErr != nil {
		result.FindingsStatus = FindingsUnavailable
		r.recordAPIFailure(&result, "findings-evidence", apiErr, sanitize)
		result.Finalize()
		return result
	}
	findings, normalizeErr := NormalizeFindings(issues, request.Config, target)
	if normalizeErr != nil {
		result.FindingsStatus = FindingsUnavailable
		result.RecordFailure(StatusUnavailable, "error", "findings-invalid", "Actionable findings evidence is invalid or incompletely attributed: "+sanitize(normalizeErr.Error()))
		result.Finalize()
		return result
	}
	result.Findings = findings
	result.FindingsTotal = len(findings)
	result.FindingsStatus = FindingsAvailable

	if result.Gate.Status == GateFailed || result.Gate.Status == GateWarning {
		result.RecordFailure(StatusGateFailed, "error", "gate-failed",
			fmt.Sprintf("Quality gate status %s is not passing for exact analysis %s.", result.Gate.RawStatus, task.AnalysisID))
	}
	if len(result.Findings) > 0 {
		result.RecordFailure(StatusFindings, "error", "findings-present",
			fmt.Sprintf("%d actionable analyzer finding(s) were reported for target %s.", len(result.Findings), target))
	}
	result.Finalize()
	return result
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
			if errors.Is(err, ErrAuthentication) {
				return last, err
			}
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
				return last, context.DeadlineExceeded
			}
			return last, fmt.Errorf("get Compute Engine task %s: %s", taskID, sanitize(err.Error()))
		}
		last = task
		if task.ID != "" && task.ID != taskID {
			return task, fmt.Errorf("Compute Engine task id %q does not match submitted task %q", task.ID, taskID)
		}
		if task.ComponentKey != "" && task.ComponentKey != request.Config.ProjectKey {
			return task, fmt.Errorf("Compute Engine task project %q does not match %q", task.ComponentKey, request.Config.ProjectKey)
		}
		status := strings.ToUpper(strings.TrimSpace(task.Status))
		switch status {
		case "PENDING", "IN_PROGRESS", "QUEUED":
			if attempt == attempts-1 {
				return task, fmt.Errorf("Compute Engine task %s remained %s after %d attempts", taskID, status, attempts)
			}
			if err := sleep(taskCtx, interval); err != nil {
				return task, context.DeadlineExceeded
			}
		case "SUCCESS":
			if task.ComponentKey != request.Config.ProjectKey {
				return task, fmt.Errorf("Compute Engine task project %q does not match %q", task.ComponentKey, request.Config.ProjectKey)
			}
			if strings.TrimSpace(task.AnalysisID) == "" {
				return task, fmt.Errorf("Compute Engine task %s succeeded without an analysis id", taskID)
			}
			if task.ErrorMessage != "" {
				return task, fmt.Errorf("Compute Engine task %s returned unexpected error: %s", taskID, sanitize(task.ErrorMessage))
			}
			task.Status = "SUCCESS"
			return task, nil
		case "FAILED", "CANCELED":
			message := strings.TrimSpace(task.ErrorMessage)
			if message == "" {
				message = "no error message provided"
			}
			return task, fmt.Errorf("Compute Engine task %s ended %s: %s", taskID, status, sanitize(message))
		default:
			return task, fmt.Errorf("Compute Engine task %s has unknown status %q", taskID, task.Status)
		}
	}
	return last, fmt.Errorf("Compute Engine task %s did not complete within %d attempts", taskID, attempts)
}

func (r Runner) verifyAnalysis(ctx context.Context, request Request, target, analysisID, candidateSHA string, sanitize func(string) string) error {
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
				return err
			}
			return fmt.Errorf("read project analyses: %s", sanitize(err.Error()))
		}
		if len(analyses) == 0 {
			if attempt == attempts-1 {
				return fmt.Errorf("analysis %s was not attributed to the isolated target", analysisID)
			}
			if err := sleep(ctx, interval); err != nil {
				return context.DeadlineExceeded
			}
			continue
		}
		if len(analyses) != 1 {
			return fmt.Errorf("isolated target has %d analyses; expected exactly the submitted analysis %s (stale/racing analysis rejected)", len(analyses), analysisID)
		}
		analysis := analyses[0]
		if strings.TrimSpace(analysis.Key) != analysisID {
			return fmt.Errorf("latest analysis %q does not match submitted analysis %q (stale/racing analysis rejected)", analysis.Key, analysisID)
		}
		revision, ok := NormalizeSHA(analysis.Revision)
		if !ok || revision != candidateSHA {
			return fmt.Errorf("analysis %s revision %q does not match candidate commit %s", analysisID, analysis.Revision, candidateSHA)
		}
		return nil
	}
	return fmt.Errorf("analysis %s could not be attributed", analysisID)
}

func (r Runner) recordAPIFailure(result *Result, operation string, err error, sanitize func(string) string) {
	if errors.Is(err, ErrAuthentication) {
		result.RecordFailure(StatusBlocked, "error", "auth-rejected", operation+": "+sanitize(err.Error()))
		return
	}
	result.RecordFailure(StatusUnavailable, "error", "api-unavailable", operation+": "+sanitize(err.Error()))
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
