package sonarlocal

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	// ContractName identifies the versioned local result document.
	ContractName = "sonar-local-result"

	ModePreflight = "preflight"
	ModeSubmit    = "submit"

	StatusPassed      = "passed"
	StatusInvalid     = "invalid"
	StatusBlocked     = "blocked"
	StatusUnavailable = "unavailable"
	StatusGateFailed  = "gate-failed"
	StatusFindings    = "findings"

	ExitSuccess     = 0
	ExitInvalid     = 1
	ExitBlocked     = 2
	ExitUnavailable = 3
	ExitGateFailed  = 4
	ExitFindings    = 5

	CoverageFull        = "full"
	CoveragePartial     = "partial"
	CoverageUnavailable = "unavailable"

	CoverageStatusAvailable = "available"
	CoverageStatusMissing   = "missing"
	CoverageStatusInvalid   = "invalid"
	CoverageStatusStale     = "stale"

	GateNotEvaluated = "not-evaluated"
	GatePassed       = "passed"
	GateFailed       = "failed"
	GateWarning      = "warning"
	GateUnknown      = "unknown"

	FindingsNotEvaluated = "not-evaluated"
	FindingsAvailable    = "available"
	FindingsUnavailable  = "unavailable"

	PlanTeam       = "TEAM"
	PlanEnterprise = "ENTERPRISE"

	LocalAnalysisUploadNotice = "Cloud submission uploads repository source files and coverage/analysis data to SonarCloud; run only with explicit authorization."
)

// DefaultLimitations states the advisory contract and isolation limitations.
var DefaultLimitations = []string{
	"Advisory local preflight only: required CI jobs and exact-head SonarCloud checks remain the authoritative merge evidence.",
	"Isolated branch analysis differs from pull-request analysis and does not establish PR decoration, new-code or coverage parity.",
	"Coverage is generated for the declared full repository scope; partial or affected-only coverage is never reported as full parity.",
	"A local analysis never creates projects, changes settings, deletes branches/analyses or changes authentication.",
}

// Result is the versioned machine-readable local Sonar result contract.
type Result struct {
	SchemaVersion  int           `json:"schemaVersion"`
	Contract       string        `json:"contract"`
	Mode           string        `json:"mode"`
	Status         string        `json:"status"`
	ExitCode       int           `json:"exitCode"`
	Advisory       bool          `json:"advisory"`
	GeneratedAt    string        `json:"generatedAt"`
	Candidate      Candidate     `json:"candidate"`
	Project        Project       `json:"project"`
	Submission     Submission    `json:"submission"`
	Scope          Scope         `json:"scope"`
	Task           *TaskEvidence `json:"task"`
	Gate           Gate          `json:"gate"`
	FindingsStatus string        `json:"findingsStatus"`
	FindingsTotal  int           `json:"findingsTotal"`
	Findings       []Finding     `json:"findings"`
	Diagnostics    []Diagnostic  `json:"diagnostics"`
	Limitations    []string      `json:"limitations"`
}

// Candidate identifies the clean committed local candidate and reference baseline.
type Candidate struct {
	CommitSHA string   `json:"commitSha"`
	Branch    string   `json:"branch"`
	Clean     bool     `json:"clean"`
	Baseline  Baseline `json:"baseline"`
}

// Baseline is the resolved reference branch and commit.
type Baseline struct {
	Branch    string `json:"branch"`
	CommitSHA string `json:"commitSha"`
}

// Project identifies the validated Sonar project and isolated target branch.
type Project struct {
	Key             string `json:"key"`
	Organization    string `json:"organization"`
	HostURL         string `json:"hostUrl"`
	TargetBranch    string `json:"targetBranch"`
	NamespacePrefix string `json:"namespacePrefix"`
}

// Submission reports whether cloud upload was requested/attempted and whether
// developer credentials were configured. It never contains credential values.
type Submission struct {
	Requested       bool `json:"requested"`
	UploadAttempted bool `json:"uploadAttempted"`
	AuthConfigured  bool `json:"authConfigured"`
}

// Scope records coverage scope and per-report freshness evidence.
type Scope struct {
	Coverage string           `json:"coverage"`
	Reports  []CoverageReport `json:"reports"`
}

// CoverageReport records one declared coverage report.
type CoverageReport struct {
	Language string `json:"language"`
	Path     string `json:"path"`
	Status   string `json:"status"`
	Bytes    int64  `json:"bytes"`
	SHA256   string `json:"sha256"`
}

// TaskEvidence records the exact Compute Engine task and analysis ID.
type TaskEvidence struct {
	ID         string `json:"id"`
	Status     string `json:"status"`
	AnalysisID string `json:"analysisId"`
}

// Gate records exact-analysis quality gate evidence.
type Gate struct {
	Status     string          `json:"status"`
	RawStatus  string          `json:"rawStatus"`
	Conditions []GateCondition `json:"conditions"`
}

// GateCondition is one quality gate condition from the exact analysis.
type GateCondition struct {
	MetricKey      string `json:"metricKey"`
	Status         string `json:"status"`
	ActualValue    string `json:"actualValue"`
	ErrorThreshold string `json:"errorThreshold"`
	Comparator     string `json:"comparator"`
}

// Finding is a normalized actionable analyzer finding.
type Finding struct {
	Key      string   `json:"key"`
	Rule     string   `json:"rule"`
	Type     string   `json:"type"`
	Severity string   `json:"severity"`
	Impacts  []Impact `json:"impacts,omitempty"`
	File     string   `json:"file"`
	Line     *int     `json:"line"`
	Message  string   `json:"message"`
	Link     string   `json:"link"`
}

// Impact is a Sonar software quality impact entry.
type Impact struct {
	SoftwareQuality string `json:"softwareQuality"`
	Severity        string `json:"severity"`
}

// Diagnostic is a bounded, credential-free explanation of the result.
type Diagnostic struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

// NewResult initializes a conservative result document.
func NewResult(mode, generatedAt string) Result {
	return Result{
		SchemaVersion:  ResultSchemaVersion,
		Contract:       ContractName,
		Mode:           mode,
		Status:         StatusPassed,
		ExitCode:       ExitSuccess,
		Advisory:       true,
		GeneratedAt:    generatedAt,
		Candidate:      Candidate{Baseline: Baseline{}},
		Project:        Project{},
		Submission:     Submission{},
		Scope:          Scope{Coverage: CoverageUnavailable, Reports: []CoverageReport{}},
		Task:           nil,
		Gate:           Gate{Status: GateNotEvaluated, Conditions: []GateCondition{}},
		FindingsStatus: FindingsNotEvaluated,
		FindingsTotal:  0,
		Findings:       []Finding{},
		Diagnostics:    []Diagnostic{},
		Limitations:    append([]string(nil), DefaultLimitations...),
	}
}

// AddDiagnostic appends a bounded credential-free diagnostic.
func (r *Result) AddDiagnostic(severity, code, message string) {
	if len(r.Diagnostics) >= 100 {
		return
	}
	r.Diagnostics = append(r.Diagnostics, Diagnostic{Code: code, Severity: severity, Message: message})
}

// RecordFailure sets the result status using deterministic precedence while
// preserving any higher-priority failure status.
func (r *Result) RecordFailure(status, severity, code, message string) {
	if statusRank(status) < statusRank(r.Status) {
		r.Status = status
	}
	if severity == "" {
		severity = "error"
	}
	r.AddDiagnostic(severity, code, message)
	r.ExitCode = ExitCodeForStatus(r.Status)
}

// Finalize computes the stable exit code from the current result status.
func (r *Result) Finalize() {
	r.ExitCode = ExitCodeForStatus(r.Status)
	if r.Findings == nil {
		r.Findings = []Finding{}
	}
	if r.Diagnostics == nil {
		r.Diagnostics = []Diagnostic{}
	}
	if r.Scope.Reports == nil {
		r.Scope.Reports = []CoverageReport{}
	}
	if r.Gate.Conditions == nil {
		r.Gate.Conditions = []GateCondition{}
	}
}

// ExitCodeForStatus maps result statuses to stable nonzero exit codes.
func ExitCodeForStatus(status string) int {
	switch status {
	case StatusPassed:
		return ExitSuccess
	case StatusInvalid:
		return ExitInvalid
	case StatusBlocked:
		return ExitBlocked
	case StatusUnavailable:
		return ExitUnavailable
	case StatusGateFailed:
		return ExitGateFailed
	case StatusFindings:
		return ExitFindings
	default:
		return ExitUnavailable
	}
}

func statusRank(status string) int {
	switch status {
	case StatusInvalid:
		return 1
	case StatusBlocked:
		return 2
	case StatusUnavailable:
		return 3
	case StatusGateFailed:
		return 4
	case StatusFindings:
		return 5
	case StatusPassed:
		return 100
	default:
		return 0
	}
}

// Validate checks result invariants independent of external systems.
func (r Result) Validate() error {
	if r.SchemaVersion != ResultSchemaVersion {
		return fmt.Errorf("schemaVersion = %d, want %d", r.SchemaVersion, ResultSchemaVersion)
	}
	if r.Contract != ContractName {
		return fmt.Errorf("contract = %q", r.Contract)
	}
	if r.Mode != ModePreflight && r.Mode != ModeSubmit {
		return fmt.Errorf("mode = %q", r.Mode)
	}
	if _, ok := map[string]bool{
		StatusPassed: true, StatusInvalid: true, StatusBlocked: true,
		StatusUnavailable: true, StatusGateFailed: true, StatusFindings: true,
	}[r.Status]; !ok {
		return fmt.Errorf("status = %q", r.Status)
	}
	if r.ExitCode != ExitCodeForStatus(r.Status) {
		return fmt.Errorf("exitCode = %d, want %d for status %q", r.ExitCode, ExitCodeForStatus(r.Status), r.Status)
	}
	if !r.Advisory {
		return errors.New("advisory must be true")
	}
	if _, err := time.Parse(time.RFC3339, r.GeneratedAt); err != nil {
		return fmt.Errorf("generatedAt: %w", err)
	}
	if r.Scope.Coverage != CoverageFull && r.Scope.Coverage != CoveragePartial && r.Scope.Coverage != CoverageUnavailable {
		return fmt.Errorf("scope.coverage = %q", r.Scope.Coverage)
	}
	if r.FindingsStatus != FindingsNotEvaluated && r.FindingsStatus != FindingsAvailable && r.FindingsStatus != FindingsUnavailable {
		return fmt.Errorf("findingsStatus = %q", r.FindingsStatus)
	}
	if r.FindingsTotal != len(r.Findings) {
		return fmt.Errorf("findingsTotal = %d, findings = %d", r.FindingsTotal, len(r.Findings))
	}
	if len(r.Limitations) == 0 {
		return errors.New("limitations must disclose advisory semantics")
	}
	return nil
}

// MarshalJSONBytes returns deterministic pretty JSON for the result.
func (r Result) MarshalJSONBytes() ([]byte, error) {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// ValidateTarget enforces the reserved isolated local target namespace.
func ValidateTarget(prefix, target, candidateSHA string) error {
	if prefix == "" || !strings.HasSuffix(prefix, "-") {
		return errors.New("target namespace prefix must be dash-suffixed")
	}
	if len(candidateSHA) < 12 || !regexp.MustCompile(`^[a-f0-9]{12,40}$`).MatchString(candidateSHA) {
		return errors.New("candidate commit SHA is invalid")
	}
	if target == "main" || target == "master" || strings.HasPrefix(target, "pull/") || strings.Contains(target, "pullrequest") {
		return errors.New("target must not be an official branch or pull-request target")
	}
	if !strings.HasPrefix(target, prefix) {
		return fmt.Errorf("target must use reserved namespace %q", prefix)
	}
	suffix := strings.TrimPrefix(target, prefix)
	match := regexp.MustCompile(`^([a-f0-9]{12})-([a-z0-9]{12,32})$`).FindStringSubmatch(suffix)
	if match == nil {
		return fmt.Errorf("target must match %s<sha12>-<unique-run-id>", prefix)
	}
	if match[1] != candidateSHA[:12] {
		return errors.New("target commit prefix does not match the candidate commit")
	}
	if match[2] == strings.Repeat("0", len(match[2])) {
		return errors.New("target unique run identifier must not be a placeholder")
	}
	return nil
}

// ProposeTarget generates a unique isolated target for the candidate SHA.
func ProposeTarget(prefix, candidateSHA string, random io.Reader) (string, error) {
	if len(candidateSHA) < 12 || !regexp.MustCompile(`^[a-f0-9]{12,40}$`).MatchString(candidateSHA) {
		return "", errors.New("candidate commit SHA is invalid")
	}
	if random == nil {
		random = rand.Reader
	}
	var buf [8]byte
	if _, err := io.ReadFull(random, buf[:]); err != nil {
		return "", fmt.Errorf("generate unique target run id: %w", err)
	}
	target := prefix + candidateSHA[:12] + "-" + hex.EncodeToString(buf[:])
	if err := ValidateTarget(prefix, target, candidateSHA); err != nil {
		return "", err
	}
	return target, nil
}

var (
	goCoverageLinePattern = regexp.MustCompile(`^.+:[0-9]+\.[0-9]+,[0-9]+\.[0-9]+ [0-9]+ [0-9]+$`)
	goCoverageModePattern = regexp.MustCompile(`^mode: (set|count|atomic)$`)
	shaPattern            = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// ParseGoCoverage validates a Go coverage profile and requires real records.
func ParseGoCoverage(data []byte) error {
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if len(lines) == 0 || !goCoverageModePattern.MatchString(strings.TrimSpace(lines[0])) {
		return errors.New("missing or invalid Go coverage mode header")
	}
	records := 0
	for index, line := range lines[1:] {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !goCoverageLinePattern.MatchString(line) {
			return fmt.Errorf("invalid Go coverage record on line %d", index+2)
		}
		records++
	}
	if records == 0 {
		return errors.New("Go coverage profile contains no records")
	}
	return nil
}

// ParseLCOV validates an LCOV report and requires at least one source and DA record.
func ParseLCOV(data []byte) error {
	sources, records, ends := 0, 0, 0
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case strings.HasPrefix(line, "SF:"):
			if strings.TrimSpace(strings.TrimPrefix(line, "SF:")) == "" {
				return errors.New("LCOV contains an empty SF source entry")
			}
			sources++
		case strings.HasPrefix(line, "DA:"):
			if strings.TrimSpace(strings.TrimPrefix(line, "DA:")) == "" {
				return errors.New("LCOV contains an empty DA record")
			}
			records++
		case line == "end_of_record":
			ends++
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read LCOV: %w", err)
	}
	if sources == 0 || records == 0 {
		return errors.New("LCOV report contains no source/line coverage records")
	}
	if ends == 0 || ends != sources {
		return errors.New("LCOV report is incomplete: mismatched end_of_record markers")
	}
	return nil
}

// DigestData returns the lowercase SHA-256 digest used in coverage evidence.
func DigestData(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ComputeCoverageStatus requires every declared language report to be fresh
// and valid before claiming full coverage.
func ComputeCoverageStatus(reports []CoverageReport) string {
	available := map[string]bool{}
	anyAvailable := false
	for _, report := range reports {
		if report.Status == CoverageStatusAvailable {
			available[report.Language] = true
			anyAvailable = true
		}
	}
	if available["go"] && available["javascript"] && len(reports) == 2 {
		return CoverageFull
	}
	if anyAvailable {
		return CoveragePartial
	}
	return CoverageUnavailable
}

// ScannerMetadata is the parsed report-task metadata emitted by the scanner.
type ScannerMetadata struct {
	ProjectKey   string
	ServerURL    string
	DashboardURL string
	CETaskID     string
	CETaskURL    string
}

// ParseReportTask parses the scanner's report-task metadata properties.
func ParseReportTask(data []byte) (ScannerMetadata, error) {
	properties := map[string]string{}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "!") {
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found {
			return ScannerMetadata{}, fmt.Errorf("invalid report-task line %q", line)
		}
		properties[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	if err := scanner.Err(); err != nil {
		return ScannerMetadata{}, fmt.Errorf("read report-task metadata: %w", err)
	}
	metadata := ScannerMetadata{
		ProjectKey:   properties["projectKey"],
		ServerURL:    properties["serverUrl"],
		DashboardURL: properties["dashboardUrl"],
		CETaskID:     properties["ceTaskId"],
		CETaskURL:    properties["ceTaskUrl"],
	}
	if metadata.ProjectKey == "" || metadata.ServerURL == "" || metadata.CETaskID == "" {
		return ScannerMetadata{}, errors.New("report-task metadata is missing project/server/task fields")
	}
	if !regexp.MustCompile(`^[A-Za-z0-9_-]+$`).MatchString(metadata.CETaskID) {
		return ScannerMetadata{}, errors.New("report-task metadata contains an invalid task ID")
	}
	return metadata, nil
}

// ValidateScannerMetadata verifies the scanner uploaded the expected project
// to the expected host with an exact task ID.
func ValidateScannerMetadata(metadata ScannerMetadata, config Config, target string) error {
	if metadata.ProjectKey != config.ProjectKey {
		return fmt.Errorf("scanner metadata projectKey %q does not match %q", metadata.ProjectKey, config.ProjectKey)
	}
	server, err := url.Parse(metadata.ServerURL)
	if err != nil || server.Scheme != "https" || server.Host != "sonarcloud.io" {
		return fmt.Errorf("scanner metadata serverUrl %q is not %s", metadata.ServerURL, config.HostURL)
	}
	if metadata.DashboardURL != "" {
		dashboard, err := url.Parse(metadata.DashboardURL)
		if err != nil || dashboard.Scheme != "https" || dashboard.Host != "sonarcloud.io" {
			return fmt.Errorf("scanner metadata dashboardUrl %q is invalid", metadata.DashboardURL)
		}
		if dashboard.Query().Get("id") != config.ProjectKey {
			return fmt.Errorf("scanner metadata dashboard project does not match %q", config.ProjectKey)
		}
		if branch := dashboard.Query().Get("branch"); branch != "" && branch != target {
			return fmt.Errorf("scanner metadata dashboard branch %q does not match target %q", branch, target)
		}
	}
	if metadata.CETaskID == "" {
		return errors.New("scanner metadata is missing ceTaskId")
	}
	return nil
}

// RawIssue is the subset of a Sonar issues/search issue needed by the contract.
type RawIssue struct {
	Key       string `json:"key"`
	Rule      string `json:"rule"`
	Type      string `json:"type"`
	Severity  string `json:"severity"`
	Component string `json:"component"`
	Project   string `json:"project"`
	Line      int    `json:"line"`
	Message   string `json:"message"`
	Impacts   []struct {
		SoftwareQuality string `json:"softwareQuality"`
		Severity        string `json:"severity"`
	} `json:"impacts"`
}

var allowedFindingTypes = map[string]bool{
	"BUG": true, "VULNERABILITY": true, "CODE_SMELL": true, "SECURITY_HOTSPOT": true,
}

// NormalizeFindings validates attribution and produces deterministic findings.
func NormalizeFindings(issues []RawIssue, config Config, target string) ([]Finding, error) {
	findings := make([]Finding, 0, len(issues))
	seen := make(map[string]bool, len(issues))
	for _, issue := range issues {
		finding, err := normalizeFinding(issue, config, target, seen)
		if err != nil {
			return nil, err
		}
		findings = append(findings, finding)
	}
	sort.Slice(findings, func(i, j int) bool { return findingLess(findings[i], findings[j]) })
	return findings, nil
}

func normalizeFinding(issue RawIssue, config Config, target string, seen map[string]bool) (Finding, error) {
	issueKey := strings.TrimSpace(issue.Key)
	if issueKey == "" {
		return Finding{}, errors.New("issue is missing key")
	}
	if seen[issueKey] {
		return Finding{}, fmt.Errorf("duplicate issue key %q", issueKey)
	}
	seen[issueKey] = true
	file, err := attributedIssueFile(issue, config)
	if err != nil {
		return Finding{}, err
	}
	rule, severity, message, line, err := issueFields(issueKey, issue)
	if err != nil {
		return Finding{}, err
	}
	return Finding{
		Key:      issueKey,
		Rule:     rule,
		Type:     issue.Type,
		Severity: severity,
		Impacts:  normalizeImpacts(issue.Impacts),
		File:     file,
		Line:     line,
		Message:  message,
		Link:     findingLink(config.HostURL, config.ProjectKey, target, issueKey),
	}, nil
}

func attributedIssueFile(issue RawIssue, config Config) (string, error) {
	issueKey := strings.TrimSpace(issue.Key)
	if issue.Project != config.ProjectKey {
		return "", fmt.Errorf("issue %s project %q does not match %q", issueKey, issue.Project, config.ProjectKey)
	}
	prefix := config.ProjectKey + ":"
	if !strings.HasPrefix(issue.Component, prefix) {
		return "", fmt.Errorf("issue %s component %q is outside project %q", issueKey, issue.Component, config.ProjectKey)
	}
	file := strings.TrimPrefix(issue.Component, prefix)
	if file == "" || strings.HasPrefix(file, "/") || strings.Contains(file, "\\") || hasParentSegment(file) {
		return "", fmt.Errorf("issue %s has unsafe component path %q", issueKey, issue.Component)
	}
	return file, nil
}

func issueFields(issueKey string, issue RawIssue) (string, string, string, *int, error) {
	rule := strings.TrimSpace(issue.Rule)
	severity := strings.TrimSpace(issue.Severity)
	message := strings.TrimSpace(issue.Message)
	if rule == "" || !allowedFindingTypes[issue.Type] || severity == "" || message == "" {
		return "", "", "", nil, fmt.Errorf("issue %s is missing rule/type/severity/message", issueKey)
	}
	if issue.Line < 0 {
		return "", "", "", nil, fmt.Errorf("issue %s has negative line %d", issueKey, issue.Line)
	}
	var line *int
	if issue.Line > 0 {
		value := issue.Line
		line = &value
	}
	return rule, severity, message, line, nil
}

func normalizeImpacts(raw []struct {
	SoftwareQuality string `json:"softwareQuality"`
	Severity        string `json:"severity"`
}) []Impact {
	var impacts []Impact
	for _, item := range raw {
		quality := strings.TrimSpace(item.SoftwareQuality)
		severity := strings.TrimSpace(item.Severity)
		if quality == "" || severity == "" {
			continue
		}
		impacts = append(impacts, Impact{SoftwareQuality: quality, Severity: severity})
	}
	return impacts
}

func findingLess(left, right Finding) bool {
	if left.File != right.File {
		return left.File < right.File
	}
	leftLine, rightLine := lineValue(left.Line), lineValue(right.Line)
	if leftLine != rightLine {
		return leftLine < rightLine
	}
	if left.Rule != right.Rule {
		return left.Rule < right.Rule
	}
	return left.Key < right.Key
}

func lineValue(line *int) int {
	if line == nil {
		return 0
	}
	return *line
}

func hasParentSegment(path string) bool {
	for _, segment := range strings.Split(path, "/") {
		if segment == ".." {
			return true
		}
	}
	return false
}

func findingLink(hostURL, projectKey, target, issueKey string) string {
	values := url.Values{}
	values.Set("id", projectKey)
	values.Set("branch", target)
	values.Set("issues", issueKey)
	return strings.TrimRight(hostURL, "/") + "/project/issues?" + values.Encode()
}

// NormalizeGateStatus maps Sonar's gate status; only OK is passing.
func NormalizeGateStatus(raw string) (string, error) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "OK":
		return GatePassed, nil
	case "ERROR":
		return GateFailed, nil
	case "WARN":
		return GateWarning, nil
	default:
		return GateUnknown, fmt.Errorf("unknown quality gate status %q", raw)
	}
}

// NormalizeSHA trims and validates a full Git commit SHA.
func NormalizeSHA(value string) (string, bool) {
	sha := strings.ToLower(strings.TrimSpace(value))
	if !regexp.MustCompile(`^[a-f0-9]{40}$`).MatchString(sha) {
		return "", false
	}
	return sha, true
}

// ValidateCoverageDigest verifies coverage report metadata integrity.
func ValidateCoverageDigest(report CoverageReport) error {
	if report.Status != CoverageStatusAvailable {
		return fmt.Errorf("coverage report %s is %s", report.Language, report.Status)
	}
	if report.Bytes <= 0 || !shaPattern.MatchString(report.SHA256) {
		return fmt.Errorf("coverage report %s has invalid size/digest", report.Language)
	}
	return nil
}
