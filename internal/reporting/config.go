package reporting

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
)

// ConfigSchemaVersion is the version of the generic reporting configuration.
const ConfigSchemaVersion = 1

const defaultMaxArtifactBytes = 256 * 1024 * 1024

// Config describes optional reporting adapters and metadata. An empty config
// produces a basic dashboard from GitHub Actions run, job and check evidence.
type Config struct {
	SchemaVersion    int               `json:"schemaVersion,omitempty"`
	Gate             *GateConfig       `json:"gate,omitempty"`
	Artifacts        []ArtifactMapping `json:"artifacts,omitempty"`
	Tests            []TestAdapter     `json:"tests,omitempty"`
	Coverage         []CoverageAdapter `json:"coverage,omitempty"`
	Sonar            *SonarConfig      `json:"sonar,omitempty"`
	Visual           *VisualConfig     `json:"visual,omitempty"`
	Links            []LinkConfig      `json:"links,omitempty"`
	Extension        map[string]any    `json:"extension,omitempty"`
	Producer         *ProducerConfig   `json:"producer,omitempty"`
	Nx               *NxConfig         `json:"nx,omitempty"`
	MaxArtifactBytes int64             `json:"maxArtifactBytes,omitempty"`
	TrustedBranch    string            `json:"trustedBranch,omitempty"`
}

// GateConfig declares explicit gate semantics. When omitted, the source
// workflow run conclusion is the authoritative gate.
type GateConfig struct {
	Job          string        `json:"job,omitempty"`
	Producer     string        `json:"producer,omitempty"`
	RequiredJobs []RequiredJob `json:"requiredJobs,omitempty"`
}

// RequiredJob describes one required job in the gate/check matrix.
type RequiredJob struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
}

// UnmarshalJSON accepts either a job name string or an object.
func (job *RequiredJob) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && trimmed[0] == '"' {
		var name string
		if err := json.Unmarshal(trimmed, &name); err != nil {
			return err
		}
		job.ID = strings.TrimSpace(name)
		return nil
	}
	type alias RequiredJob
	var decoded alias
	if err := json.Unmarshal(trimmed, &decoded); err != nil {
		return err
	}
	*job = RequiredJob(decoded)
	return nil
}

// ArtifactMapping selects a source-run artifact and an evidence destination.
// Use Path for directory artifacts or File/Target for one named file.
type ArtifactMapping struct {
	Name   string `json:"name"`
	Path   string `json:"path,omitempty"`
	File   string `json:"file,omitempty"`
	Target string `json:"target,omitempty"`
}

// TestAdapter maps one test result file to a dashboard test record.
type TestAdapter struct {
	ID            string `json:"id"`
	Label         string `json:"label"`
	Platform      string `json:"platform"`
	Producer      string `json:"producer,omitempty"`
	Job           string `json:"job"`
	Adapter       string `json:"adapter"`
	Path          string `json:"path"`
	DiagnosticKey string `json:"diagnosticKey,omitempty"`
}

// CoverageAdapter maps one coverage file to a dashboard coverage group.
type CoverageAdapter struct {
	ID            string `json:"id"`
	Label         string `json:"label"`
	Job           string `json:"job"`
	Adapter       string `json:"adapter"`
	Path          string `json:"path"`
	Source        string `json:"source,omitempty"`
	ReportName    string `json:"reportName,omitempty"`
	DiagnosticKey string `json:"diagnosticKey,omitempty"`
}

// SonarConfig enables SonarCloud quality evidence and summary.
type SonarConfig struct {
	Provider   string `json:"provider"`
	Job        string `json:"job,omitempty"`
	ProjectKey string `json:"projectKey"`
}

// VisualConfig enables optional screenshot baseline selection and comparison.
type VisualConfig struct {
	Job                  string   `json:"job,omitempty"`
	ArtifactName         string   `json:"artifactName,omitempty"`
	ScreenshotsPath      string   `json:"screenshotsPath,omitempty"`
	ExpectedCoveragePath string   `json:"expectedCoveragePath,omitempty"`
	Workflows            []string `json:"workflows,omitempty"`
	Branch               string   `json:"branch,omitempty"`
	Scope                string   `json:"scope,omitempty"`
	MaxRuns              int      `json:"maxRuns,omitempty"`
}

// LinkConfig adds a dashboard link.
type LinkConfig struct {
	Label string `json:"label"`
	URL   string `json:"url"`
	Kind  string `json:"kind"`
}

// ProducerConfig customizes the report producer record.
type ProducerConfig struct {
	ID    string `json:"id,omitempty"`
	Label string `json:"label,omitempty"`
}

// NxConfig customizes the explicit Nx not-applicable explanation.
type NxConfig struct {
	Reason          string `json:"reason,omitempty"`
	ExecutionReason string `json:"executionReason,omitempty"`
	CloudReason     string `json:"cloudReason,omitempty"`
}

const (
	AdapterGoTestJSON     = "go-test-json"
	AdapterVitestJSON     = "vitest-json"
	AdapterPlaywrightJSON = "playwright-json"
	AdapterGoCoverProfile = "go-coverprofile"
	AdapterLCOV           = "lcov"
	ProviderSonarCloud    = "sonarcloud"
)

var (
	repositoryPattern   = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	identifierPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
	artifactNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	sonarKeyPattern     = regexp.MustCompile(`^[A-Za-z0-9_.:-]+$`)
)

// DefaultConfig returns the basic zero-adapter configuration.
func DefaultConfig() Config {
	return Config{SchemaVersion: ConfigSchemaVersion}
}

// LoadConfig reads and validates a JSON reporting configuration file.
func LoadConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read report config: %w", err)
	}
	config, err := ParseConfig(data)
	if err != nil {
		return Config{}, fmt.Errorf("parse report config %s: %w", path, err)
	}
	return config, nil
}

// ParseConfig parses and validates JSON reporting configuration.
func ParseConfig(data []byte) (Config, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var config Config
	if err := decoder.Decode(&config); err != nil {
		return Config{}, err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return Config{}, errors.New("report config must contain one JSON object")
	}
	return NormalizeConfig(config)
}

// NormalizeConfig applies defaults and validates a reporting configuration.
func NormalizeConfig(config Config) (Config, error) {
	if config.SchemaVersion == 0 {
		config.SchemaVersion = ConfigSchemaVersion
	}
	if config.SchemaVersion != ConfigSchemaVersion {
		return Config{}, fmt.Errorf("report config schemaVersion must be %d (received %d)", ConfigSchemaVersion, config.SchemaVersion)
	}
	if config.MaxArtifactBytes < 0 {
		return Config{}, errors.New("report config maxArtifactBytes must not be negative")
	}
	if config.MaxArtifactBytes == 0 {
		config.MaxArtifactBytes = defaultMaxArtifactBytes
	}
	if config.TrustedBranch == "" {
		config.TrustedBranch = "main"
	}
	if err := validateGateConfig(config.Gate); err != nil {
		return Config{}, err
	}
	if err := validateArtifacts(config.Artifacts); err != nil {
		return Config{}, err
	}
	if err := validateTests(config.Tests); err != nil {
		return Config{}, err
	}
	if err := validateCoverage(config.Coverage); err != nil {
		return Config{}, err
	}
	if err := validateSonar(config.Sonar); err != nil {
		return Config{}, err
	}
	if err := validateVisual(config.Visual); err != nil {
		return Config{}, err
	}
	if err := validateLinks(config.Links); err != nil {
		return Config{}, err
	}
	return config, nil
}

func validateGateConfig(gate *GateConfig) error {
	if gate == nil {
		return nil
	}
	seen := map[string]bool{}
	for index := range gate.RequiredJobs {
		job := &gate.RequiredJobs[index]
		job.ID = strings.TrimSpace(job.ID)
		if job.ID == "" {
			return fmt.Errorf("report config gate.requiredJobs[%d].id is required", index)
		}
		if seen[job.ID] {
			return fmt.Errorf("report config gate.requiredJobs contains duplicate job %q", job.ID)
		}
		seen[job.ID] = true
		if strings.TrimSpace(job.Label) == "" {
			job.Label = job.ID
		}
	}
	gate.Job = strings.TrimSpace(gate.Job)
	gate.Producer = strings.TrimSpace(gate.Producer)
	if gate.Job != "" && len(gate.RequiredJobs) == 0 {
		return errors.New("report config gate.job requires at least one requiredJobs entry")
	}
	return nil
}

func validateArtifacts(artifacts []ArtifactMapping) error {
	seen := map[string]bool{}
	for index := range artifacts {
		if err := normalizeArtifactMapping(&artifacts[index], index, seen); err != nil {
			return err
		}
	}
	return nil
}

func normalizeArtifactMapping(artifact *ArtifactMapping, index int, seen map[string]bool) error {
	artifact.Name = strings.TrimSpace(artifact.Name)
	if !artifactNamePattern.MatchString(artifact.Name) {
		return fmt.Errorf("report config artifacts[%d].name is invalid: %q", index, artifact.Name)
	}
	if seen[artifact.Name] {
		return fmt.Errorf("report config artifacts contains duplicate artifact %q", artifact.Name)
	}
	seen[artifact.Name] = true
	artifact.Path = strings.TrimSpace(artifact.Path)
	artifact.File = strings.TrimSpace(artifact.File)
	artifact.Target = strings.TrimSpace(artifact.Target)
	if artifact.File != "" {
		return validateArtifactFileMapping(artifact)
	}
	return validateArtifactDirectoryMapping(artifact)
}

func validateArtifactFileMapping(artifact *ArtifactMapping) error {
	if artifact.Path != "" {
		return fmt.Errorf("report config artifact %q must use either path or file, not both", artifact.Name)
	}
	if !safeConfigPath(artifact.File) {
		return fmt.Errorf("report config artifact %q has invalid file path %q", artifact.Name, artifact.File)
	}
	if artifact.Target == "" {
		artifact.Target = artifact.File
	}
	if !safeConfigPath(artifact.Target) {
		return fmt.Errorf("report config artifact %q has invalid target path %q", artifact.Name, artifact.Target)
	}
	return nil
}

func validateArtifactDirectoryMapping(artifact *ArtifactMapping) error {
	if artifact.Target != "" {
		return fmt.Errorf("report config artifact %q target requires file", artifact.Name)
	}
	if !safeConfigPath(artifact.Path) {
		return fmt.Errorf("report config artifact %q requires a safe relative path", artifact.Name)
	}
	return nil
}

func validateTests(adapters []TestAdapter) error {
	seen := map[string]bool{}
	for index := range adapters {
		if err := normalizeTestAdapter(&adapters[index], index, seen); err != nil {
			return err
		}
	}
	return nil
}

func normalizeTestAdapter(adapter *TestAdapter, index int, seen map[string]bool) error {
	trimTestAdapter(adapter)
	if err := checkAdapterID(adapter.ID, "tests", index, seen); err != nil {
		return err
	}
	if err := requireTestFields(adapter, index); err != nil {
		return err
	}
	if err := validateTestAdapterType(adapter, index); err != nil {
		return err
	}
	if strings.TrimSpace(adapter.DiagnosticKey) == "" {
		adapter.DiagnosticKey = adapter.ID
	}
	return nil
}

func trimTestAdapter(adapter *TestAdapter) {
	adapter.ID = strings.TrimSpace(adapter.ID)
	adapter.Label = strings.TrimSpace(adapter.Label)
	adapter.Platform = strings.TrimSpace(adapter.Platform)
	adapter.Producer = strings.TrimSpace(adapter.Producer)
	adapter.Job = strings.TrimSpace(adapter.Job)
	adapter.Adapter = strings.TrimSpace(adapter.Adapter)
	adapter.Path = strings.TrimSpace(adapter.Path)
}

func requireTestFields(adapter *TestAdapter, index int) error {
	if adapter.Label == "" || adapter.Platform == "" || adapter.Job == "" {
		return fmt.Errorf("report config tests[%d] requires label, platform and job", index)
	}
	if adapter.Producer == "" {
		adapter.Producer = adapter.Job
	}
	return nil
}

func validateTestAdapterType(adapter *TestAdapter, index int) error {
	switch adapter.Adapter {
	case AdapterGoTestJSON, AdapterVitestJSON, AdapterPlaywrightJSON:
	default:
		return fmt.Errorf("report config tests[%d].adapter is unsupported: %q", index, adapter.Adapter)
	}
	if !safeConfigPath(adapter.Path) {
		return fmt.Errorf("report config tests[%d].path must be a safe relative path", index)
	}
	return nil
}

func validateCoverage(adapters []CoverageAdapter) error {
	seen := map[string]bool{}
	for index := range adapters {
		if err := normalizeCoverageAdapter(&adapters[index], index, seen); err != nil {
			return err
		}
	}
	return nil
}

func normalizeCoverageAdapter(adapter *CoverageAdapter, index int, seen map[string]bool) error {
	trimCoverageAdapter(adapter)
	if err := checkAdapterID(adapter.ID, "coverage", index, seen); err != nil {
		return err
	}
	if err := validateCoverageAdapterType(adapter, index); err != nil {
		return err
	}
	applyCoverageDefaults(adapter)
	return nil
}

func trimCoverageAdapter(adapter *CoverageAdapter) {
	adapter.ID = strings.TrimSpace(adapter.ID)
	adapter.Label = strings.TrimSpace(adapter.Label)
	adapter.Job = strings.TrimSpace(adapter.Job)
	adapter.Adapter = strings.TrimSpace(adapter.Adapter)
	adapter.Path = strings.TrimSpace(adapter.Path)
	adapter.Source = strings.TrimSpace(adapter.Source)
	adapter.ReportName = strings.TrimSpace(adapter.ReportName)
}

func validateCoverageAdapterType(adapter *CoverageAdapter, index int) error {
	if adapter.Label == "" || adapter.Job == "" {
		return fmt.Errorf("report config coverage[%d] requires label and job", index)
	}
	switch adapter.Adapter {
	case AdapterGoCoverProfile, AdapterLCOV:
	default:
		return fmt.Errorf("report config coverage[%d].adapter is unsupported: %q", index, adapter.Adapter)
	}
	if !safeConfigPath(adapter.Path) {
		return fmt.Errorf("report config coverage[%d].path must be a safe relative path", index)
	}
	return nil
}

func applyCoverageDefaults(adapter *CoverageAdapter) {
	if adapter.Source == "" {
		adapter.Source = adapter.Path
	}
	if adapter.ReportName == "" {
		adapter.ReportName = adapter.Label
	}
	if strings.TrimSpace(adapter.DiagnosticKey) == "" {
		adapter.DiagnosticKey = adapter.ID
	}
}

func checkAdapterID(id, section string, index int, seen map[string]bool) error {
	if !identifierPattern.MatchString(id) {
		return fmt.Errorf("report config %s[%d].id is invalid: %q", section, index, id)
	}
	if seen[id] {
		return fmt.Errorf("report config %s contains duplicate id %q", section, id)
	}
	seen[id] = true
	return nil
}

func validateSonar(sonar *SonarConfig) error {
	if sonar == nil {
		return nil
	}
	sonar.Provider = strings.TrimSpace(sonar.Provider)
	sonar.Job = strings.TrimSpace(sonar.Job)
	sonar.ProjectKey = strings.TrimSpace(sonar.ProjectKey)
	if sonar.Provider != ProviderSonarCloud {
		return fmt.Errorf("report config sonar.provider must be %s", ProviderSonarCloud)
	}
	if !sonarKeyPattern.MatchString(sonar.ProjectKey) {
		return fmt.Errorf("report config sonar.projectKey is invalid: %q", sonar.ProjectKey)
	}
	if sonar.Job == "" {
		sonar.Job = "sonar"
	}
	return nil
}

func validateVisual(visual *VisualConfig) error {
	if visual == nil {
		return nil
	}
	normalizeVisualJob(visual)
	if err := validateVisualArtifactAndPaths(visual); err != nil {
		return err
	}
	if err := validateVisualScope(visual); err != nil {
		return err
	}
	if err := validateVisualMaxRuns(visual); err != nil {
		return err
	}
	return validateVisualWorkflows(visual)
}

func normalizeVisualJob(visual *VisualConfig) {
	visual.Job = strings.TrimSpace(visual.Job)
	if visual.Job == "" {
		visual.Job = "e2e"
	}
}

func validateVisualArtifactAndPaths(visual *VisualConfig) error {
	visual.ArtifactName = strings.TrimSpace(visual.ArtifactName)
	if !artifactNamePattern.MatchString(visual.ArtifactName) {
		return fmt.Errorf("report config visual.artifactName is required and must be valid: %q", visual.ArtifactName)
	}
	visual.ScreenshotsPath = strings.TrimSpace(visual.ScreenshotsPath)
	if visual.ScreenshotsPath == "" {
		visual.ScreenshotsPath = visual.ArtifactName
	}
	if !safeConfigPath(visual.ScreenshotsPath) {
		return errors.New("report config visual.screenshotsPath must be a safe relative path")
	}
	visual.ExpectedCoveragePath = strings.TrimSpace(visual.ExpectedCoveragePath)
	if visual.ExpectedCoveragePath != "" && !safeConfigPath(visual.ExpectedCoveragePath) {
		return errors.New("report config visual.expectedCoveragePath must be a safe relative path")
	}
	return nil
}

func validateVisualScope(visual *VisualConfig) error {
	if visual.Branch == "" {
		visual.Branch = "main"
	}
	visual.Scope = strings.TrimSpace(visual.Scope)
	if visual.Scope == "" {
		visual.Scope = "full"
	}
	if visual.Scope != "full" && visual.Scope != "affected" {
		return fmt.Errorf("report config visual.scope must be full or affected (received: %q)", visual.Scope)
	}
	return nil
}

func validateVisualMaxRuns(visual *VisualConfig) error {
	if visual.MaxRuns == 0 {
		visual.MaxRuns = 30
	}
	if visual.MaxRuns < 1 || visual.MaxRuns > 100 {
		return errors.New("report config visual.maxRuns must be between 1 and 100")
	}
	return nil
}

func validateVisualWorkflows(visual *VisualConfig) error {
	if len(visual.Workflows) == 0 {
		return errors.New("report config visual.workflows must contain at least one workflow file name")
	}
	for index := range visual.Workflows {
		visual.Workflows[index] = strings.TrimSpace(visual.Workflows[index])
		if visual.Workflows[index] == "" {
			return errors.New("report config visual.workflows must not contain empty entries")
		}
	}
	return nil
}

func validateLinks(links []LinkConfig) error {
	allowed := map[string]bool{
		"run": true, "job": true, "artifact": true, "cloud": true,
		"report": true, "docs": true, "check": true, "pages": true,
	}
	for index := range links {
		link := &links[index]
		link.Label = strings.TrimSpace(link.Label)
		link.URL = strings.TrimSpace(link.URL)
		link.Kind = strings.TrimSpace(link.Kind)
		if link.Label == "" || link.URL == "" {
			return fmt.Errorf("report config links[%d] requires label and url", index)
		}
		parsed, err := url.Parse(link.URL)
		if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
			return fmt.Errorf("report config links[%d].url must be an http(s) URL", index)
		}
		if !allowed[link.Kind] {
			return fmt.Errorf("report config links[%d].kind is unsupported: %q", index, link.Kind)
		}
	}
	return nil
}

func safeConfigPath(value string) bool {
	if value == "" || strings.Contains(value, "\\") || strings.Contains(value, ":") {
		return false
	}
	if strings.HasPrefix(value, "/") || path.IsAbs(value) {
		return false
	}
	cleaned := path.Clean(value)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return false
	}
	for _, segment := range strings.Split(cleaned, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

func (config Config) producerID() string {
	if config.Producer != nil && strings.TrimSpace(config.Producer.ID) != "" {
		return strings.TrimSpace(config.Producer.ID)
	}
	return "ci-report"
}

func (config Config) producerLabel() string {
	if config.Producer != nil && strings.TrimSpace(config.Producer.Label) != "" {
		return strings.TrimSpace(config.Producer.Label)
	}
	return "CI report producer"
}
