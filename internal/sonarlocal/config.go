// Package sonarlocal contains deterministic configuration, verification and
// orchestration logic for repository-local SonarCloud preflight tooling.
package sonarlocal

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	// ResultSchemaVersion is the single canonical local result contract version.
	ResultSchemaVersion = 1
	// DefaultConfigPath is the repository-relative language-agnostic local config.
	DefaultConfigPath = "sonar-local.json"
	// ProjectPropertiesPath is the canonical Sonar analysis configuration.
	ProjectPropertiesPath = "sonar-project.properties"
	// SupportedHostURL is the only supported analysis host.
	SupportedHostURL = "https://sonarcloud.io"

	// Pinned SonarScanner CLI metadata shared by the runner, CI pin tests and release packaging.
	ScannerVersion       = "8.5.0.16571"
	ScannerBinariesURL   = "https://binaries.sonarsource.com/Distribution/sonar-scanner-cli"
	ScannerAction        = "SonarSource/sonarqube-scan-action@df8fcbf68e4d0aa897a60b23717c13dec6bfe079"
	ScannerActionVersion = "v9.0.0"
)

var pinnedScannerSHA256 = map[string]string{
	"linux-x64":      "62a200079f5ed38682e59ce5fb507f75b7a3c8dd672cfaf647be15a2406422cd",
	"linux-aarch64":  "7f6e2d95375765edcf02f370185f5d5976da55b3f8f3ef594d46f207abefb9d8",
	"macosx-x64":     "16a55756b3d6470e3a4b1197ef297b2f83023eafceb6cb822cb50b89ec963592",
	"macosx-aarch64": "b4470a59d7705ac6283caf50664afc45f58a3226eb3e5eef3a782c371e63bd57",
	"windows-x64":    "501569a6da16807f2b456830a898ee9bfe3b44e55ce6a08571e4ec6cf2cddd82",
}

var (
	scannerVersionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$`)
	actionPinPattern      = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+@[0-9a-f]{40}$`)
	actionVersionPattern  = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)
	sha256Pattern         = regexp.MustCompile(`^[0-9a-f]{64}$`)
	projectKeyPattern     = regexp.MustCompile(`^[A-Za-z0-9_.:-]+$`)
	flavorPattern         = regexp.MustCompile(`^[a-z0-9]+-[a-z0-9]+$`)
	commandIDPattern      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
)

const whitespaceChars = " \t\r\n"

// Config is the validated repository-local Sonar configuration.
type Config struct {
	SchemaVersion int
	Scanner       ScannerConfig
	HostURL       string
	Organization  string
	ProjectKey    string
	Coverage      CoverageConfig
	Local         LocalConfig
	// Properties preserves the canonical sonar-project.properties entries.
	Properties map[string]string
}

// ScannerConfig pins the scanner distribution and matching CI action.
type ScannerConfig struct {
	Version       string
	BinariesURL   string
	Action        string
	ActionVersion string
	SHA256        map[string]string
}

// DefaultScannerConfig returns the embedded, centrally owned scanner pin.
func DefaultScannerConfig() ScannerConfig {
	sha := make(map[string]string, len(pinnedScannerSHA256))
	for flavor, digest := range pinnedScannerSHA256 {
		sha[flavor] = digest
	}
	return ScannerConfig{
		Version:       ScannerVersion,
		BinariesURL:   ScannerBinariesURL,
		Action:        ScannerAction,
		ActionVersion: ScannerActionVersion,
		SHA256:        sha,
	}
}

// CoverageConfig declares language-agnostic coverage preparation commands.
type CoverageConfig struct {
	Commands []CoverageCommand
}

// CoverageCommand is one explicit argv command and its expected reports.
type CoverageCommand struct {
	ID               string
	Argv             []string
	WorkingDirectory string
	Reports          []CoverageReportSpec
}

// CoverageReportSpec declares one report path, format and language.
type CoverageReportSpec struct {
	Path     string
	Format   string
	Language string
}

// LocalConfig contains isolation and output defaults for local preflight.
type LocalConfig struct {
	TargetNamespacePrefix string
	DefaultResultPath     string
	ToolCacheDir          string
}

type configDocument struct {
	SchemaVersion int    `json:"schemaVersion"`
	HostURL       string `json:"hostUrl"`
	Coverage      struct {
		Commands []struct {
			ID               string   `json:"id"`
			Argv             []string `json:"argv"`
			WorkingDirectory string   `json:"workingDirectory"`
			Reports          []struct {
				Path     string `json:"path"`
				Format   string `json:"format"`
				Language string `json:"language"`
			} `json:"reports"`
		} `json:"commands"`
	} `json:"coverage"`
	Local struct {
		TargetNamespacePrefix string `json:"targetNamespacePrefix"`
		DefaultResultPath     string `json:"defaultResultPath"`
		ToolCacheDir          string `json:"toolCacheDir"`
	} `json:"local"`
}

// LoadConfig loads and validates the default repository config and canonical
// analysis properties from repoRoot.
func LoadConfig(repoRoot string) (Config, error) {
	return LoadConfigAt(repoRoot, DefaultConfigPath)
}

// LoadConfigAt loads and validates an explicitly named repository-relative
// config file together with the canonical analysis properties.
func LoadConfigAt(repoRoot, configPath string) (Config, error) {
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		return Config{}, fmt.Errorf("resolve repository root: %w", err)
	}
	if configPath == "" {
		configPath = DefaultConfigPath
	}
	if err := validateRelativePath("config path", configPath); err != nil {
		return Config{}, err
	}
	if err := validateSafeRepositoryPath("config path", configPath); err != nil {
		return Config{}, err
	}
	configData, err := ReadRepositoryFile(root, configPath)
	if err != nil {
		return Config{}, fmt.Errorf("read %s: %w", configPath, err)
	}
	propertiesData, err := ReadRepositoryFile(root, ProjectPropertiesPath)
	if err != nil {
		return Config{}, fmt.Errorf("read %s: %w", ProjectPropertiesPath, err)
	}
	properties, err := ParseProjectProperties(string(propertiesData))
	if err != nil {
		return Config{}, err
	}
	return ParseConfig(configData, properties)
}

// ParseConfig parses and validates repository configuration JSON against the
// canonical Sonar project properties.
func ParseConfig(configData []byte, properties map[string]string) (Config, error) {
	decoder := json.NewDecoder(bytes.NewReader(configData))
	decoder.DisallowUnknownFields()
	var document configDocument
	if err := decoder.Decode(&document); err != nil {
		return Config{}, fmt.Errorf("parse %s: %w", DefaultConfigPath, err)
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return Config{}, fmt.Errorf("parse %s: unexpected trailing content", DefaultConfigPath)
	}
	coverage := CoverageConfig{Commands: make([]CoverageCommand, 0, len(document.Coverage.Commands))}
	for _, command := range document.Coverage.Commands {
		reports := make([]CoverageReportSpec, 0, len(command.Reports))
		for _, report := range command.Reports {
			reports = append(reports, CoverageReportSpec{
				Path:     report.Path,
				Format:   report.Format,
				Language: report.Language,
			})
		}
		coverage.Commands = append(coverage.Commands, CoverageCommand{
			ID:               command.ID,
			Argv:             append([]string(nil), command.Argv...),
			WorkingDirectory: command.WorkingDirectory,
			Reports:          reports,
		})
	}
	config := Config{
		SchemaVersion: document.SchemaVersion,
		Scanner:       DefaultScannerConfig(),
		HostURL:       document.HostURL,
		Organization:  strings.TrimSpace(properties["sonar.organization"]),
		ProjectKey:    strings.TrimSpace(properties["sonar.projectKey"]),
		Coverage:      coverage,
		Local: LocalConfig{
			TargetNamespacePrefix: document.Local.TargetNamespacePrefix,
			DefaultResultPath:     document.Local.DefaultResultPath,
			ToolCacheDir:          document.Local.ToolCacheDir,
		},
		Properties: properties,
	}
	if err := config.Validate(); err != nil {
		return Config{}, err
	}
	return config, nil
}

// ParseProjectProperties parses a minimal sonar-project.properties file. It
// rejects malformed lines rather than silently ignoring configuration drift.
func ParseProjectProperties(content string) (map[string]string, error) {
	properties := map[string]string{}
	scanner := bufio.NewScanner(strings.NewReader(content))
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "!") {
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found {
			return nil, fmt.Errorf("%s line %d: expected key=value", ProjectPropertiesPath, lineNumber)
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "" {
			return nil, fmt.Errorf("%s line %d: empty property key", ProjectPropertiesPath, lineNumber)
		}
		if _, exists := properties[key]; exists {
			return nil, fmt.Errorf("%s line %d: duplicate property %s", ProjectPropertiesPath, lineNumber, key)
		}
		properties[key] = value
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read %s: %w", ProjectPropertiesPath, err)
	}
	return properties, nil
}

// Validate verifies all pinned values and security-relevant invariants.
func (c Config) Validate() error {
	if c.SchemaVersion != 1 {
		return fmt.Errorf("unsupported %s schemaVersion %d", DefaultConfigPath, c.SchemaVersion)
	}
	if err := validateScannerConfig(c.Scanner); err != nil {
		return err
	}
	if err := validateProjectConfig(c); err != nil {
		return err
	}
	if err := validateCoverageConfig(c.Coverage); err != nil {
		return err
	}
	if err := validateCoveragePropertyScope(c); err != nil {
		return err
	}
	return validateLocalConfig(c.Local)
}

func validateScannerConfig(scanner ScannerConfig) error {
	if !scannerVersionPattern.MatchString(scanner.Version) {
		return fmt.Errorf("scanner.version %q is not a pinned four-part version", scanner.Version)
	}
	if scanner.BinariesURL != ScannerBinariesURL {
		return errors.New("scanner.binariesUrl must be the official SonarScanner CLI distribution")
	}
	if !actionPinPattern.MatchString(scanner.Action) {
		return fmt.Errorf("scanner.action %q must be pinned to a full commit SHA", scanner.Action)
	}
	if !actionVersionPattern.MatchString(scanner.ActionVersion) {
		return fmt.Errorf("scanner.actionVersion %q must be a semantic version tag", scanner.ActionVersion)
	}
	if len(scanner.SHA256) == 0 {
		return errors.New("scanner.sha256 must pin at least one platform checksum")
	}
	for flavor, digest := range scanner.SHA256 {
		if !flavorPattern.MatchString(flavor) {
			return fmt.Errorf("scanner.sha256 contains invalid platform flavor %q", flavor)
		}
		if !sha256Pattern.MatchString(digest) {
			return fmt.Errorf("scanner.sha256[%s] must be a lowercase SHA-256 digest", flavor)
		}
	}
	return nil
}

func validateProjectConfig(c Config) error {
	if c.HostURL != SupportedHostURL {
		return fmt.Errorf("hostUrl must be %s", SupportedHostURL)
	}
	if !projectKeyPattern.MatchString(c.Organization) {
		return fmt.Errorf("sonar.organization %q is invalid", c.Organization)
	}
	if !projectKeyPattern.MatchString(c.ProjectKey) {
		return fmt.Errorf("sonar.projectKey %q is invalid", c.ProjectKey)
	}
	return nil
}

func validateCoverageConfig(coverage CoverageConfig) error {
	if len(coverage.Commands) == 0 {
		return errors.New("coverage.commands must declare at least one coverage command")
	}
	if len(coverage.Commands) > 50 {
		return errors.New("coverage.commands exceeds the 50-command limit")
	}
	ids := map[string]bool{}
	reportPaths := map[string]bool{}
	for index, command := range coverage.Commands {
		prefix := fmt.Sprintf("coverage.commands[%d]", index)
		if err := validateCoverageCommand(command, prefix, ids, reportPaths); err != nil {
			return err
		}
	}
	return nil
}

func validateCoverageCommand(command CoverageCommand, prefix string, ids, reportPaths map[string]bool) error {
	if !commandIDPattern.MatchString(command.ID) {
		return fmt.Errorf("%s.id %q is invalid", prefix, command.ID)
	}
	if ids[command.ID] {
		return fmt.Errorf("%s.id %q is duplicated", prefix, command.ID)
	}
	ids[command.ID] = true
	if err := validateCoverageArgv(prefix, command.Argv); err != nil {
		return err
	}
	if err := validateRelativePath(prefix+".workingDirectory", command.WorkingDirectory); err != nil {
		return err
	}
	if err := validateSafeRepositoryPath(prefix+".workingDirectory", command.WorkingDirectory); err != nil {
		return err
	}
	return validateCoverageReports(prefix, command.Reports, reportPaths)
}

func validateCoverageArgv(prefix string, argv []string) error {
	if len(argv) == 0 || len(argv) > 64 {
		return fmt.Errorf("%s.argv must contain 1-64 arguments", prefix)
	}
	for argIndex, arg := range argv {
		if arg == "" || len(arg) > 4096 || strings.ContainsAny(arg, "\x00\r\n") {
			return fmt.Errorf("%s.argv[%d] is empty or contains unsafe characters", prefix, argIndex)
		}
	}
	return nil
}

func validateCoverageReports(prefix string, reports []CoverageReportSpec, reportPaths map[string]bool) error {
	if len(reports) == 0 || len(reports) > 32 {
		return fmt.Errorf("%s.reports must declare 1-32 reports", prefix)
	}
	for reportIndex, report := range reports {
		reportPrefix := fmt.Sprintf("%s.reports[%d]", prefix, reportIndex)
		if err := validateCoverageReportSpec(reportPrefix, report, reportPaths); err != nil {
			return err
		}
	}
	return nil
}

func validateCoverageReportSpec(reportPrefix string, report CoverageReportSpec, reportPaths map[string]bool) error {
	if err := validateRelativePath(reportPrefix+".path", report.Path); err != nil {
		return err
	}
	if err := validateSafeRepositoryPath(reportPrefix+".path", report.Path); err != nil {
		return err
	}
	if reportPaths[report.Path] {
		return fmt.Errorf("%s.path %q is declared more than once", reportPrefix, report.Path)
	}
	reportPaths[report.Path] = true
	if err := ValidateCoverageLanguageFormat(report.Language, report.Format); err != nil {
		return fmt.Errorf("%s: %w", reportPrefix, err)
	}
	return nil
}

var coverageReportProperties = []string{
	"sonar.go.coverage.reportPaths",
	"sonar.javascript.lcov.reportPaths",
	"sonar.python.coverage.reportPaths",
}

func validateCoveragePropertyScope(config Config) error {
	configured, err := configuredCoveragePaths(config)
	if err != nil {
		return err
	}
	for _, property := range coverageReportProperties {
		if err := validateCoverageProperty(config, property, configured[property]); err != nil {
			return err
		}
	}
	return nil
}

func configuredCoveragePaths(config Config) (map[string]map[string]bool, error) {
	configured := map[string]map[string]bool{}
	for _, command := range config.Coverage.Commands {
		for _, report := range command.Reports {
			property, ok := coveragePropertyForFormat(report.Format)
			if !ok {
				return nil, fmt.Errorf("coverage format %q has no supported Sonar report property", report.Format)
			}
			if configured[property] == nil {
				configured[property] = map[string]bool{}
			}
			configured[property][report.Path] = true
		}
	}
	return configured, nil
}

func validateCoverageProperty(config Config, property string, expected map[string]bool) error {
	raw, present := config.Properties[property]
	if !present {
		if len(expected) > 0 {
			return fmt.Errorf("scope mismatch: %s is required to match declared coverage reports", property)
		}
		return nil
	}
	declared, err := parsePropertyPathList(property, raw)
	if err != nil {
		return err
	}
	if len(expected) == 0 {
		return fmt.Errorf("scope mismatch: %s declares paths not present in %s", property, DefaultConfigPath)
	}
	for path := range declared {
		if !expected[path] {
			return fmt.Errorf("scope mismatch: %s includes %q which is not declared in %s", property, path, DefaultConfigPath)
		}
	}
	for path := range expected {
		if !declared[path] {
			return fmt.Errorf("scope mismatch: declared coverage report %q is missing from %s", path, property)
		}
	}
	return nil
}

func parsePropertyPathList(property, raw string) (map[string]bool, error) {
	paths := map[string]bool{}
	for _, item := range strings.Split(raw, ",") {
		path := strings.TrimSpace(item)
		if path == "" {
			return nil, fmt.Errorf("%s contains an empty coverage path", property)
		}
		if err := validateRelativePath(property, path); err != nil {
			return nil, err
		}
		if paths[path] {
			return nil, fmt.Errorf("%s contains duplicate coverage path %q", property, path)
		}
		paths[path] = true
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("%s must declare at least one coverage path", property)
	}
	return paths, nil
}

func coveragePropertyForFormat(format string) (string, bool) {
	switch format {
	case FormatGoCoverprofile:
		return "sonar.go.coverage.reportPaths", true
	case FormatLCOV:
		return "sonar.javascript.lcov.reportPaths", true
	case FormatCobertura:
		return "sonar.python.coverage.reportPaths", true
	default:
		return "", false
	}
}

func validateLocalConfig(local LocalConfig) error {
	if local.TargetNamespacePrefix == "" || !strings.HasSuffix(local.TargetNamespacePrefix, "-") ||
		strings.ContainsAny(local.TargetNamespacePrefix, whitespaceChars) {
		return errors.New("local.targetNamespacePrefix must be a nonempty dash-suffixed namespace")
	}
	for _, item := range []struct {
		name  string
		value string
	}{
		{"local.defaultResultPath", local.DefaultResultPath},
		{"local.toolCacheDir", local.ToolCacheDir},
	} {
		if err := validateRelativePath(item.name, item.value); err != nil {
			return err
		}
		if err := validateSafeRepositoryPath(item.name, item.value); err != nil {
			return err
		}
	}
	return nil
}

func validateSafeRepositoryPath(name, value string) error {
	for _, segment := range strings.Split(strings.ToLower(filepath.ToSlash(value)), "/") {
		if segment == ".git" {
			return fmt.Errorf("%s must not target .git", name)
		}
	}
	return nil
}

func validateRelativePath(name, value string) error {
	if value == "" {
		return fmt.Errorf("%s is required", name)
	}
	if filepath.IsAbs(value) || strings.HasPrefix(value, "/") || strings.Contains(value, "\\") || strings.ContainsRune(value, '\x00') {
		return fmt.Errorf("%s must be a repository-relative forward-slash path", name)
	}
	cleaned := filepath.ToSlash(filepath.Clean(filepath.FromSlash(value)))
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || cleaned != value {
		return fmt.Errorf("%s must be a clean repository-relative path", name)
	}
	return nil
}

// ReportSpecs returns every declared report in deterministic config order.
func (c Config) ReportSpecs() []CoverageReportSpec {
	var specs []CoverageReportSpec
	for _, command := range c.Coverage.Commands {
		specs = append(specs, command.Reports...)
	}
	return specs
}

// CoveragePropertyPaths returns declared report paths grouped by properties key
// for deterministic diagnostics and tests.
func (c Config) CoveragePropertyPaths() map[string][]string {
	result := map[string][]string{}
	for _, spec := range c.ReportSpecs() {
		property, _ := coveragePropertyForFormat(spec.Format)
		result[property] = append(result[property], spec.Path)
	}
	for property := range result {
		sort.Strings(result[property])
	}
	return result
}

// ScannerArgs builds the deterministic SonarScanner CLI arguments. Credentials
// are intentionally never accepted or emitted as arguments; the scanner reads
// SONAR_TOKEN from its environment.
func (c Config) ScannerArgs(repoRoot, targetBranch, baselineBranch, workingDir, metadataPath string) ([]string, error) {
	if strings.TrimSpace(repoRoot) == "" {
		return nil, errors.New("repository root is required")
	}
	if targetBranch == "" || strings.ContainsAny(targetBranch, whitespaceChars) {
		return nil, errors.New("isolated target branch is required")
	}
	if baselineBranch == "" || strings.ContainsAny(baselineBranch, whitespaceChars) {
		return nil, errors.New("baseline branch is required")
	}
	if workingDir == "" || metadataPath == "" {
		return nil, errors.New("scanner working directory and metadata path are required")
	}
	args := []string{
		"-Dsonar.host.url=" + c.HostURL,
		"-Dsonar.organization=" + c.Organization,
		"-Dsonar.projectKey=" + c.ProjectKey,
		"-Dsonar.projectBaseDir=" + repoRoot,
		"-Dsonar.working.directory=" + workingDir,
		"-Dsonar.scanner.metadataFilePath=" + metadataPath,
		"-Dsonar.branch.name=" + targetBranch,
		"-Dsonar.branch.target=" + baselineBranch,
	}
	for _, arg := range args {
		lower := strings.ToLower(arg)
		if strings.Contains(lower, "sonar.token") || strings.Contains(lower, "sonar.login") ||
			strings.Contains(lower, "sonar.password") || strings.Contains(lower, "pullrequest") {
			return nil, fmt.Errorf("refusing unsafe scanner argument %q", arg)
		}
	}
	return args, nil
}
