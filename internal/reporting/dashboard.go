package reporting

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	DashboardSchemaVersion = 1
	DashboardKind          = "ci-dashboard-report"
)

// DashboardOptions configures generating the public dashboard document.
type DashboardOptions struct {
	EvidenceDir  string
	ManifestPath string
	OutputPath   string
	Repository   string
	Lane         string
	ReleaseTag   string
	GeneratedAt  time.Time
	Config       *Config
	Extension    map[string]any
}

// GenerateDashboard reads real CI evidence and writes a validated-shape
// dashboard.json. It never turns missing evidence into success or zero counts.
func GenerateDashboard(opts DashboardOptions) (DashboardReport, error) {
	evidence, err := LoadEvidence(opts.EvidenceDir)
	if err != nil {
		return DashboardReport{}, err
	}
	repository := strings.TrimSpace(opts.Repository)
	if repository == "" {
		repository = strings.TrimSpace(evidence.Context.Repository)
	}
	if repository == "" {
		return DashboardReport{}, errors.New("repository is required")
	}
	generatedAt := opts.GeneratedAt
	if generatedAt.IsZero() {
		generatedAt = time.Now().UTC()
	}
	lane := strings.TrimSpace(opts.Lane)
	if lane == "" {
		lane = strings.TrimSpace(evidence.Context.Lane)
	}
	if lane == "" {
		lane = "source"
	}
	releaseTag := strings.TrimSpace(opts.ReleaseTag)
	if releaseTag == "" {
		releaseTag = strings.TrimSpace(evidence.Context.ReleaseTag)
	}
	manifestPath := strings.TrimSpace(opts.ManifestPath)
	if manifestPath == "" {
		manifestPath = evidence.file("manifest.json")
	}
	config := DefaultConfig()
	if opts.Config != nil {
		config = *opts.Config
	}
	config, err = NormalizeConfig(config)
	if err != nil {
		return DashboardReport{}, err
	}
	builder := &dashboardBuilder{
		evidence: evidence,
		config:   config,
		lane:     lane,
		release:  releaseTag,
		manifest: manifestPath,
	}
	report, err := builder.build(repository, generatedAt)
	if err != nil {
		return DashboardReport{}, err
	}
	if strings.TrimSpace(opts.OutputPath) != "" {
		if err := writeDashboardDocument(opts.OutputPath, report, config.Extension, opts.Extension); err != nil {
			return DashboardReport{}, err
		}
	}
	return report, nil
}

type dashboardBuilder struct {
	evidence *Evidence
	config   Config
	lane     string
	release  string
	manifest string
	problems []Diagnostic
	missing  bool
}

func (builder *dashboardBuilder) build(repository string, generatedAt time.Time) (DashboardReport, error) {
	run := builder.evidence.Run
	gate := builder.buildGate()
	checks := builder.buildChecks()
	runProvenance := builder.runProvenance()
	tests := builder.buildTests()
	coverage := builder.buildCoverage()
	sonar := builder.buildSonar()
	visual := builder.buildVisual()
	timings := builder.buildTimings()
	links := builder.buildLinks(sonar)
	producers := builder.buildProducers(checks)
	status := normalizedRunStatus(run)
	reportingStatus := builder.reportingStatus(status)
	if builder.lane != "" {
		builder.addDiagnostic("info", "reporting-lane", laneMessage(builder.lane, builder.release), nil, nil)
	}
	if builder.evidence.Run.Attempt > 1 {
		builder.addDiagnostic("info", "run-retry", fmt.Sprintf("This report describes attempt %d of run %d.", run.Attempt, run.ID), nil, stringPtr(run.URL))
	}
	if builder.evidence.HasContext && builder.evidence.Context.Fork {
		builder.addDiagnostic("info", "fork-pull-request", "This report describes a pull request from a fork repository; source evidence remains untrusted data.", nil, stringPtr(run.URL))
	}
	return DashboardReport{
		SchemaVersion:   DashboardSchemaVersion,
		Kind:            DashboardKind,
		GeneratedAt:     generatedAt.UTC().Format(time.RFC3339),
		Repository:      repository,
		Status:          status,
		ReportingStatus: reportingStatus,
		NoAffected:      nil,
		Run:             runProvenance,
		Candidate:       builder.candidate(),
		Scope:           builder.scope(),
		Gate:            gate,
		Checks:          checks,
		Nx:              notApplicableNx(builder.config.Nx),
		Tests:           tests,
		Coverage:        coverage,
		Sonar:           sonar,
		Visual:          visual,
		Timings:         timings,
		Diagnostics:     builder.problems,
		Links:           links,
		Producers:       producers,
	}, nil
}

func laneMessage(lane, release string) string {
	if lane == "released" && release != "" {
		return "Generated from the checksum-verified released ci-report assets " + release + "."
	}
	if lane == "released" {
		return "Generated from checksum-verified released ci-report assets."
	}
	if lane == "source" {
		return "Generated from candidate source built from the tested commit."
	}
	return "Generated from CI evidence for lane " + lane + "."
}

func (builder *dashboardBuilder) addDiagnostic(severity, code, message string, checkID, url *string) {
	if len(builder.problems) >= 100 {
		return
	}
	builder.problems = append(builder.problems, Diagnostic{
		Severity: severity,
		Code:     code,
		Message:  message,
		CheckID:  checkID,
		URL:      url,
	})
	if severity == "error" || severity == "warning" {
		builder.missing = true
	}
}

func (builder *dashboardBuilder) reportingStatus(status string) string {
	switch status {
	case "cancelled", "skipped":
		return "incomplete"
	}
	if builder.missing {
		return "partial"
	}
	return "complete"
}

func normalizedRunStatus(run Run) string {
	if strings.EqualFold(run.Status, "completed") {
		return normalizeConclusion(run.Conclusion)
	}
	if strings.TrimSpace(run.Status) == "" {
		return "unknown"
	}
	return strings.ToLower(strings.TrimSpace(run.Status))
}

func normalizeConclusion(conclusion string) string {
	switch strings.ToLower(strings.TrimSpace(conclusion)) {
	case "success":
		return "success"
	case "failure", "timed_out", "startup_failure":
		return "failure"
	case "cancelled":
		return "cancelled"
	case "skipped":
		return "skipped"
	case "neutral":
		return "skipped"
	case "":
		return "unknown"
	default:
		return strings.ToLower(strings.TrimSpace(conclusion))
	}
}

func normalizeJobStatus(job Job) string {
	if !strings.EqualFold(job.Status, "completed") {
		if strings.TrimSpace(job.Status) == "" {
			return "unknown"
		}
		return "unknown"
	}
	conclusion := normalizeConclusion(job.Conclusion)
	switch conclusion {
	case "success":
		return "success"
	case "failure":
		return "failure"
	case "cancelled":
		return "cancelled"
	case "skipped":
		return "skipped"
	default:
		return conclusion
	}
}

func (builder *dashboardBuilder) requiredJobs() []RequiredJob {
	if builder.config.Gate == nil {
		return nil
	}
	return builder.config.Gate.RequiredJobs
}

func (builder *dashboardBuilder) buildGate() Gate {
	run := builder.evidence.Run
	gate := Gate{Status: "unknown", Authoritative: false, Required: true, FailedJobs: []string{}, Results: []GateResult{}}
	if !builder.evidence.HasJobs {
		builder.addDiagnostic("error", "missing-jobs-evidence", "Job results for this run attempt were unavailable; required gate outcomes are unknown.", nil, stringPtr(run.URL))
	}
	requiredJobs := builder.requiredJobs()
	if len(requiredJobs) == 0 && (builder.config.Gate == nil || builder.config.Gate.Job == "") {
		gate.Status = normalizedRunStatus(run)
		gate.Authoritative = strings.EqualFold(run.Status, "completed")
		gate.Required = true
		gateName := strings.TrimSpace(run.Name)
		if gateName == "" {
			gateName = "workflow"
		}
		reason := "Derived from the source workflow run conclusion; no explicit required jobs were configured."
		gate.Results = append(gate.Results, GateResult{
			Job: gateName, Result: gate.Status, Status: gate.Status, Required: true, Reason: &reason,
		})
		builder.addDiagnostic(
			"info",
			"gate-default-run-conclusion",
			"No required jobs or gate job were configured; the source workflow run conclusion is used as the gate.",
			nil,
			stringPtr(run.URL),
		)
		return gate
	}
	for _, required := range requiredJobs {
		result := builder.gateJobResult(required, run.URL)
		gate.Results = append(gate.Results, result)
		if result.Status == "failure" || result.Status == "cancelled" {
			gate.FailedJobs = append(gate.FailedJobs, required.ID)
		}
	}
	if builder.config.Gate != nil && builder.config.Gate.Job != "" {
		builder.applyGateAuthority(&gate, builder.config.Gate.Job)
	} else {
		applyAggregateGate(&gate, builder.evidence.HasJobs)
	}
	builder.inferGateStatus(&gate, run)
	return gate
}

func applyAggregateGate(gate *Gate, authoritative bool) {
	gate.Authoritative = authoritative
	statuses := map[string]int{}
	for _, result := range gate.Results {
		statuses[result.Status]++
	}
	switch {
	case statuses["failure"] > 0:
		gate.Status = "failure"
	case statuses["cancelled"] > 0:
		gate.Status = "cancelled"
	case statuses["unknown"] > 0 || statuses["not-run"] > 0 || statuses[""] > 0:
		gate.Status = "unknown"
	case statuses["skipped"] == len(gate.Results) && len(gate.Results) > 0:
		gate.Status = "skipped"
	case statuses["success"] == len(gate.Results) && len(gate.Results) > 0:
		gate.Status = "success"
	default:
		gate.Status = "unknown"
	}
}

func (builder *dashboardBuilder) gateJobResult(required RequiredJob, runURL string) GateResult {
	result := GateResult{Job: required.ID, Required: true}
	job, found := builder.evidence.findJob(required.ID)
	if !found {
		result.Result = statusNotRun
		result.Status = statusNotRun
		result.Reason = stringPtr("no job record for this run attempt")
		if builder.evidence.HasJobs {
			builder.addDiagnostic("warning", "missing-job-"+required.ID, fmt.Sprintf("Required job %s is missing from the run attempt evidence.", required.ID), stringPtr(required.ID), stringPtr(runURL))
		}
		return result
	}
	result.Result = normalizeJobStatus(job)
	result.Status = result.Result
	result.Reason = jobReason(job, result.Status)
	return result
}

func (builder *dashboardBuilder) applyGateAuthority(gate *Gate, gateJobName string) {
	if gateJob, found := builder.evidence.findJob(gateJobName); found {
		builder.applyGateJob(gate, gateJob, gateJobName)
		return
	}
	if !builder.evidence.HasChecks {
		return
	}
	check, job, problem := builder.findLooseCheck(gateJobName)
	if problem != "" {
		builder.addDiagnostic(
			"warning",
			"gate-check-attribution-unavailable",
			problem,
			stringPtr(gateJobName),
			stringPtr(builder.evidence.Run.URL),
		)
		gate.Status = "unknown"
		gate.Authoritative = false
		return
	}
	checkStatus := completedCheckStatus(check)
	jobStatus := normalizeJobStatus(job)
	if checkStatus != jobStatus {
		builder.addDiagnostic(
			"warning",
			"gate-check-mismatch",
			fmt.Sprintf("%s job status %s differs from check-run status %s.", gateJobName, jobStatus, checkStatus),
			stringPtr(gateJobName),
			stringPtr(check.DetailsURL),
		)
	}
	gate.Status = checkStatus
	gate.Authoritative = true
	if gate.Status == "failure" || gate.Status == "cancelled" {
		gate.FailedJobs = appendUnique(gate.FailedJobs, gateJobName)
	}
}

func (builder *dashboardBuilder) applyGateJob(gate *Gate, gateJob Job, gateJobName string) {
	gate.Status = normalizeJobStatus(gateJob)
	gate.Authoritative = strings.EqualFold(gateJob.Status, "completed")
	check, found := builder.findCheckForJob(gateJob)
	if !found {
		return
	}
	checkStatus := completedCheckStatus(check)
	if checkStatus != gate.Status {
		builder.addDiagnostic(
			"warning",
			"gate-check-mismatch",
			fmt.Sprintf("%s job status %s differs from check-run status %s.", gateJobName, gate.Status, checkStatus),
			stringPtr(gateJobName),
			stringPtr(check.DetailsURL),
		)
	}
	gate.Status = checkStatus
}

func completedCheckStatus(check CheckRun) string {
	status := normalizeConclusion(check.Conclusion)
	if !strings.EqualFold(check.Status, "completed") || status == "unknown" {
		return "unknown"
	}
	return status
}

func (builder *dashboardBuilder) inferGateStatus(gate *Gate, run Run) {
	if gate.Status != "unknown" {
		return
	}
	if strings.EqualFold(run.Conclusion, "cancelled") {
		gate.Status = "cancelled"
		return
	}
	if strings.EqualFold(run.Conclusion, "failure") && strings.EqualFold(run.Status, "completed") {
		gate.Status = "failure"
		builder.addDiagnostic(
			"warning",
			"gate-status-inferred",
			"Required gate job evidence was unavailable; gate failure was recorded from the workflow run conclusion.",
			nil,
			stringPtr(run.URL),
		)
	}
}

func jobReason(job Job, status string) *string {
	switch status {
	case "success":
		return nil
	case "skipped":
		return stringPtr("job skipped by GitHub Actions")
	case "cancelled":
		return stringPtr("job cancelled")
	case "failure":
		conclusion := strings.ToLower(strings.TrimSpace(job.Conclusion))
		if conclusion == "" {
			conclusion = "failure"
		}
		return stringPtr("job conclusion: " + conclusion)
	default:
		if status == "" {
			return stringPtr("job outcome unknown")
		}
		return stringPtr("job status: " + status)
	}
}

func (builder *dashboardBuilder) checkMatchesCommit(check CheckRun) bool {
	if strings.TrimSpace(check.HeadSHA) == "" || strings.TrimSpace(builder.evidence.Run.HeadSHA) == "" {
		return false
	}
	return strings.EqualFold(check.HeadSHA, builder.evidence.Run.HeadSHA)
}

func checkRunJobDetails(detailsURL string) (int64, int64, bool) {
	parsed, err := url.Parse(strings.TrimSpace(detailsURL))
	if err != nil {
		return 0, 0, false
	}
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	for index := 0; index+4 < len(segments); index++ {
		if segments[index] != "actions" || segments[index+1] != "runs" || segments[index+3] != "job" {
			continue
		}
		runID, runErr := strconv.ParseInt(segments[index+2], 10, 64)
		jobID, jobErr := strconv.ParseInt(segments[index+4], 10, 64)
		if runErr == nil && jobErr == nil && runID > 0 && jobID > 0 {
			return runID, jobID, true
		}
	}
	return 0, 0, false
}

func (builder *dashboardBuilder) findCheckForJob(job Job) (CheckRun, bool) {
	for _, check := range builder.evidence.CheckRuns {
		if check.Name != job.Name || !builder.checkMatchesCommit(check) {
			continue
		}
		runID, jobID, ok := checkRunJobDetails(check.DetailsURL)
		if !ok || runID != builder.evidence.Run.ID || jobID != job.ID {
			continue
		}
		return check, true
	}
	return CheckRun{}, false
}

func (builder *dashboardBuilder) looseCheckCandidate(check CheckRun, name string) (Job, bool) {
	if check.ID <= 0 || check.Name != name || !builder.checkMatchesCommit(check) {
		return Job{}, false
	}
	runID, jobID, ok := checkRunJobDetails(check.DetailsURL)
	if !ok || runID != builder.evidence.Run.ID || jobID <= 0 {
		return Job{}, false
	}
	job, found := builder.evidence.findJobByID(jobID)
	if !found || job.RunID != builder.evidence.Run.ID || job.Attempt != builder.evidence.Run.Attempt {
		return Job{}, false
	}
	checkStatus := completedCheckStatus(check)
	if !strings.EqualFold(check.Status, "completed") || checkStatus == "unknown" {
		return Job{}, false
	}
	return job, true
}

func (builder *dashboardBuilder) findLooseCheck(name string) (CheckRun, Job, string) {
	if !builder.evidence.HasJobs || len(builder.evidence.Jobs) == 0 {
		return CheckRun{}, Job{}, "source run attempt job evidence is unavailable; check attribution cannot be established"
	}
	if builder.evidence.Run.Attempt <= 0 {
		return CheckRun{}, Job{}, "source run attempt is invalid; check attribution cannot be established"
	}
	var matchedCheck CheckRun
	var matchedJob Job
	matches := 0
	for _, check := range builder.evidence.CheckRuns {
		job, ok := builder.looseCheckCandidate(check, name)
		if !ok {
			continue
		}
		if matches == 1 {
			return CheckRun{}, Job{}, "ambiguous check attribution: multiple completed checks match the exact source run attempt"
		}
		matchedCheck = check
		matchedJob = job
		matches++
	}
	if matches == 0 {
		return CheckRun{}, Job{}, "no completed check run is positively attributed to the exact source run attempt"
	}
	return matchedCheck, matchedJob, ""
}

func appendUnique(values []string, value string) []string {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

func (builder *dashboardBuilder) checkProducer() string {
	if builder.config.Gate != nil && builder.config.Gate.Producer != "" {
		return builder.config.Gate.Producer
	}
	if name := strings.TrimSpace(builder.evidence.Run.Name); name != "" {
		return name
	}
	return "workflow"
}

func (builder *dashboardBuilder) buildChecks() []Check {
	requiredJobs := builder.requiredJobs()
	if len(requiredJobs) == 0 {
		checks := make([]Check, 0, len(builder.evidence.Jobs))
		for _, job := range builder.evidence.Jobs {
			status := normalizeJobStatus(job)
			checks = append(checks, Check{
				ID:              job.Name,
				Label:           job.Name,
				Producer:        builder.checkProducer(),
				Required:        false,
				Status:          status,
				Reason:          jobReason(job, status),
				DurationSeconds: durationSeconds(job.StartedAt, job.CompletedAt),
			})
		}
		return checks
	}
	checks := make([]Check, 0, len(requiredJobs))
	for _, required := range requiredJobs {
		check := Check{ID: required.ID, Label: required.Label, Producer: builder.checkProducer(), Required: true, Status: statusNotRun, Reason: stringPtr("no job record for this run attempt")}
		if job, found := builder.evidence.findJob(required.ID); found {
			check.Status = normalizeJobStatus(job)
			check.Reason = jobReason(job, check.Status)
			check.DurationSeconds = durationSeconds(job.StartedAt, job.CompletedAt)
		} else if builder.evidence.HasJobs {
			builder.addDiagnostic("warning", "missing-job-"+required.ID, fmt.Sprintf("Required job %s is missing from the run attempt evidence.", required.ID), stringPtr(required.ID), stringPtr(builder.evidence.Run.URL))
		}
		checks = append(checks, check)
	}
	return checks
}

func (builder *dashboardBuilder) runProvenance() DashboardRun {
	run := builder.evidence.Run
	workflow := strings.TrimSpace(run.Name)
	if workflow == "" {
		workflow = "workflow"
	}
	title := strings.TrimSpace(run.DisplayTitle)
	if title == "" {
		title = workflow
	}
	event := strings.TrimSpace(run.Event)
	if event == "" {
		event = "unknown"
	}
	status := strings.TrimSpace(run.Status)
	if status == "" {
		status = "unknown"
	}
	return DashboardRun{
		ID:             run.ID,
		Attempt:        run.Attempt,
		URL:            run.URL,
		Event:          event,
		Workflow:       workflow,
		Status:         status,
		Conclusion:     run.Conclusion,
		Title:          title,
		ElapsedSeconds: runElapsedSeconds(run),
	}
}

func runElapsedSeconds(run Run) *float64 {
	started, ok := parseTime(run.RunStartedAt)
	if !ok {
		started, ok = parseTime(run.CreatedAt)
	}
	updated, okUpdated := parseTime(run.UpdatedAt)
	if !ok || !okUpdated || updated.Before(started) {
		return nil
	}
	elapsed := updated.Sub(started).Seconds()
	rounded := float64(int64(elapsed*10+0.5)) / 10
	return &rounded
}

func (builder *dashboardBuilder) candidate() Candidate {
	run := builder.evidence.Run
	candidate := Candidate{SHA: run.HeadSHA, Ref: run.HeadBranch}
	if builder.evidence.HasContext {
		applyCandidateContext(&candidate, builder.evidence.Context)
	}
	if candidate.PullRequest == nil {
		candidate.PullRequest = builder.evidence.findPRNumber()
	}
	if candidate.BaseRef == "" {
		applyPullRequestBase(&candidate, run.PullRequests)
	}
	if candidate.BaseRef == "" && run.Event == "push" {
		candidate.BaseRef = run.HeadBranch
	}
	if candidate.BaseSHA == "" && candidate.BaseRef != "" && candidate.BaseRef == run.HeadBranch {
		candidate.BaseSHA = candidate.SHA
	}
	return candidate
}

func applyCandidateContext(candidate *Candidate, ctx Context) {
	if ctx.HeadSHA != "" {
		candidate.SHA = ctx.HeadSHA
	}
	if ctx.Ref != "" {
		candidate.Ref = ctx.Ref
	}
	candidate.BaseRef = ctx.BaseRef
	candidate.BaseSHA = ctx.BaseSHA
	if ctx.PullRequest != nil && *ctx.PullRequest > 0 {
		value := *ctx.PullRequest
		candidate.PullRequest = &value
	}
}

func applyPullRequestBase(candidate *Candidate, pullRequests []RunPullRequest) {
	for _, pr := range pullRequests {
		if pr.Base.Ref == "" {
			continue
		}
		candidate.BaseRef = pr.Base.Ref
		if pr.Base.SHA != "" {
			candidate.BaseSHA = pr.Base.SHA
		}
		return
	}
}

func (builder *dashboardBuilder) scope() Scope {
	candidate := builder.candidate()
	head := candidate.SHA
	base := candidate.BaseSHA
	return Scope{
		Mode:             "full",
		Reason:           "repository-ci",
		ValidationMode:   "full",
		ValidationReason: "repository-ci",
		Base:             base,
		Head:             head,
		IncrementalBase:  base,
		CumulativeBase:   base,
		Incremental:      notApplicableScopeSide(base, head, "no-affected-task-graph"),
		Cumulative:       notApplicableScopeSide(base, head, "no-affected-task-graph"),
		Overlap:          ScopeOverlap{Available: false, OverlapProjectCount: nil, CumulativeOnlyProjectCount: nil, CumulativeOnlyProjects: []string{}},
	}
}

func notApplicableScopeSide(base, head, reason string) ScopeSide {
	return ScopeSide{
		Mode:                      "full",
		Base:                      base,
		Head:                      head,
		Reason:                    reason,
		Status:                    "not-applicable",
		PlanStatus:                "not-applicable",
		Targets:                   []string{},
		TaskCount:                 nil,
		AffectedProjects:          []string{},
		AffectedProjectCount:      nil,
		AffectedProjectsKnown:     false,
		AffectedProjectsTruncated: false,
	}
}

func (builder *dashboardBuilder) buildTimings() Timings {
	run := builder.evidence.Run
	timings := Timings{Status: "unavailable", Reason: stringPtr("job timing evidence unavailable"), Jobs: []TimingJob{}}
	timings.ElapsedSeconds = runElapsedSeconds(run)
	total := 0.0
	haveDuration := false
	for _, job := range builder.evidence.Jobs {
		duration := durationSeconds(job.StartedAt, job.CompletedAt)
		if duration != nil {
			total += *duration
			haveDuration = true
		}
		conclusion := strings.ToLower(strings.TrimSpace(job.Conclusion))
		if !strings.EqualFold(job.Status, "completed") {
			conclusion = strings.ToLower(strings.TrimSpace(job.Status))
		}
		timings.Jobs = append(timings.Jobs, TimingJob{
			ID:              int64Ptr(job.ID),
			Name:            job.Name,
			Conclusion:      conclusion,
			DurationSeconds: duration,
			URL:             job.URL,
		})
	}
	if haveDuration {
		rounded := float64(int64(total*10+0.5)) / 10
		timings.CompletedJobSeconds = &rounded
	}
	if timings.ElapsedSeconds != nil || timings.CompletedJobSeconds != nil {
		timings.Status = "available"
		timings.Reason = nil
	} else {
		builder.addDiagnostic("warning", "missing-timings", "GitHub Actions run and job timestamps were unavailable.", nil, stringPtr(run.URL))
	}
	return timings
}

func (builder *dashboardBuilder) buildLinks(sonar Sonar) []DashboardLink {
	links := []DashboardLink{}
	if builder.evidence.Run.URL != "" {
		links = append(links, DashboardLink{Label: "Workflow run", URL: builder.evidence.Run.URL, Kind: "run"})
		links = append(links, DashboardLink{Label: "Workflow run artifacts", URL: strings.TrimRight(builder.evidence.Run.URL, "/") + "#artifacts", Kind: "artifact"})
	}
	for _, job := range builder.evidence.Jobs {
		if job.URL != "" {
			links = append(links, DashboardLink{Label: "Job: " + job.Name, URL: job.URL, Kind: "job"})
		}
	}
	if sonar.DashboardURL != "" {
		links = append(links, DashboardLink{Label: "SonarCloud analysis", URL: sonar.DashboardURL, Kind: "cloud"})
	}
	for _, link := range builder.config.Links {
		links = append(links, DashboardLink{Label: link.Label, URL: link.URL, Kind: link.Kind})
	}
	return links
}

func (builder *dashboardBuilder) buildProducers(checks []Check) []Producer {
	producers := []Producer{}
	for _, check := range checks {
		producers = append(producers, Producer{Producer: check.Producer, Label: check.Label, Status: check.Status})
	}
	detail := builder.lane
	if builder.release != "" {
		detail = strings.TrimSpace(detail + " " + builder.release)
	}
	label := builder.config.producerLabel()
	if detail != "" {
		label += " (" + detail + ")"
	}
	producers = append(producers, Producer{Producer: builder.config.producerID(), Label: label, Status: "success"})
	return producers
}

func writeDashboardDocument(path string, report DashboardReport, extensions ...map[string]any) error {
	raw, err := json.Marshal(report)
	if err != nil {
		return err
	}
	var document map[string]any
	if err := json.Unmarshal(raw, &document); err != nil {
		return err
	}
	for _, extension := range extensions {
		for key, value := range extension {
			if _, reserved := document[key]; reserved {
				return fmt.Errorf("dashboard extension must not replace reserved field %q", key)
			}
			document[key] = value
		}
	}
	data, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func stringPtr(value string) *string  { return &value }
func intPtr(value int) *int           { return &value }
func int64Ptr(value int64) *int64     { return &value }
func boolPtr(value bool) *bool        { return &value }
func floatPtr(value float64) *float64 { return &value }
