// Package sonarlocal contains deterministic configuration, verification and
// orchestration logic for repository-local SonarCloud preflight tooling.
package sonarlocal

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	// ResultSchemaVersion is the local result contract version.
	ResultSchemaVersion = 1
	// DefaultConfigPath is the repository-relative pinned scanner configuration.
	DefaultConfigPath = "config/sonar-scanner.json"
	// ProjectPropertiesPath is the canonical Sonar analysis configuration.
	ProjectPropertiesPath = "sonar-project.properties"
	// SupportedHostURL is the only supported analysis host.
	SupportedHostURL = "https://sonarcloud.io"
)

var (
	scannerVersionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$`)
	actionPinPattern      = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+@[0-9a-f]{40}$`)
	actionVersionPattern  = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)
	sha256Pattern         = regexp.MustCompile(`^[0-9a-f]{64}$`)
	projectKeyPattern     = regexp.MustCompile(`^[A-Za-z0-9_.:-]+$`)
	flavorPattern         = regexp.MustCompile(`^[a-z0-9]+-[a-z0-9]+$`)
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

// CoverageConfig points to the shared preparation scripts and report paths.
type CoverageConfig struct {
	Go  CoverageTarget
	Web CoverageTarget
}

// CoverageTarget describes one language's shared command, CI output and
// canonical analysis report path.
type CoverageTarget struct {
	Script       string
	CIOutputPath string
	ReportPath   string
}

// LocalConfig contains isolation and output defaults for local preflight.
type LocalConfig struct {
	TargetNamespacePrefix string
	ResultSchemaVersion   int
	DefaultResultPath     string
	ToolCacheDir          string
}

type configDocument struct {
	SchemaVersion int `json:"schemaVersion"`
	Scanner       struct {
		Version       string            `json:"version"`
		BinariesURL   string            `json:"binariesUrl"`
		Action        string            `json:"action"`
		ActionVersion string            `json:"actionVersion"`
		SHA256        map[string]string `json:"sha256"`
	} `json:"scanner"`
	HostURL  string `json:"hostUrl"`
	Coverage struct {
		Go struct {
			Script       string `json:"script"`
			CIOutputPath string `json:"ciOutputPath"`
		} `json:"go"`
		Web struct {
			Script       string `json:"script"`
			CIOutputPath string `json:"ciOutputPath"`
		} `json:"web"`
	} `json:"coverage"`
	Local struct {
		TargetNamespacePrefix string `json:"targetNamespacePrefix"`
		ResultSchemaVersion   int    `json:"resultSchemaVersion"`
		DefaultResultPath     string `json:"defaultResultPath"`
		ToolCacheDir          string `json:"toolCacheDir"`
	} `json:"local"`
}

// LoadConfig loads and validates the repository config and canonical analysis
// properties from repoRoot.
func LoadConfig(repoRoot string) (Config, error) {
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		return Config{}, fmt.Errorf("resolve repository root: %w", err)
	}
	configData, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(DefaultConfigPath)))
	if err != nil {
		return Config{}, fmt.Errorf("read %s: %w", DefaultConfigPath, err)
	}
	propertiesData, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(ProjectPropertiesPath)))
	if err != nil {
		return Config{}, fmt.Errorf("read %s: %w", ProjectPropertiesPath, err)
	}
	properties, err := ParseProjectProperties(string(propertiesData))
	if err != nil {
		return Config{}, err
	}
	config, err := ParseConfig(configData, properties)
	if err != nil {
		return Config{}, err
	}
	return config, nil
}

// ParseConfig parses and validates scanner configuration JSON against the
// canonical Sonar project properties.
func ParseConfig(configData []byte, properties map[string]string) (Config, error) {
	decoder := json.NewDecoder(bytes.NewReader(configData))
	decoder.DisallowUnknownFields()
	var document configDocument
	if err := decoder.Decode(&document); err != nil {
		return Config{}, fmt.Errorf("parse %s: %w", DefaultConfigPath, err)
	}
	if decoder.More() {
		return Config{}, fmt.Errorf("parse %s: unexpected trailing content", DefaultConfigPath)
	}
	config := Config{
		SchemaVersion: document.SchemaVersion,
		Scanner: ScannerConfig{
			Version:       document.Scanner.Version,
			BinariesURL:   document.Scanner.BinariesURL,
			Action:        document.Scanner.Action,
			ActionVersion: document.Scanner.ActionVersion,
			SHA256:        document.Scanner.SHA256,
		},
		HostURL:      document.HostURL,
		Organization: strings.TrimSpace(properties["sonar.organization"]),
		ProjectKey:   strings.TrimSpace(properties["sonar.projectKey"]),
		Coverage: CoverageConfig{
			Go: CoverageTarget{
				Script:       document.Coverage.Go.Script,
				CIOutputPath: document.Coverage.Go.CIOutputPath,
				ReportPath:   strings.TrimSpace(properties["sonar.go.coverage.reportPaths"]),
			},
			Web: CoverageTarget{
				Script:       document.Coverage.Web.Script,
				CIOutputPath: document.Coverage.Web.CIOutputPath,
				ReportPath:   strings.TrimSpace(properties["sonar.javascript.lcov.reportPaths"]),
			},
		},
		Local: LocalConfig{
			TargetNamespacePrefix: document.Local.TargetNamespacePrefix,
			ResultSchemaVersion:   document.Local.ResultSchemaVersion,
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
	return validateLocalConfig(c.Local)
}

func validateScannerConfig(scanner ScannerConfig) error {
	if !scannerVersionPattern.MatchString(scanner.Version) {
		return fmt.Errorf("scanner.version %q is not a pinned four-part version", scanner.Version)
	}
	if scanner.BinariesURL != "https://binaries.sonarsource.com/Distribution/sonar-scanner-cli" {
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
	paths := []struct {
		name  string
		value string
	}{
		{"coverage.go.script", coverage.Go.Script},
		{"coverage.web.script", coverage.Web.Script},
		{"coverage.go.ciOutputPath", coverage.Go.CIOutputPath},
		{"coverage.web.ciOutputPath", coverage.Web.CIOutputPath},
		{"sonar.go.coverage.reportPaths", coverage.Go.ReportPath},
		{"sonar.javascript.lcov.reportPaths", coverage.Web.ReportPath},
	}
	for _, item := range paths {
		if err := validateRelativePath(item.name, item.value); err != nil {
			return err
		}
	}
	return nil
}

func validateLocalConfig(local LocalConfig) error {
	if local.TargetNamespacePrefix == "" || !strings.HasSuffix(local.TargetNamespacePrefix, "-") ||
		strings.ContainsAny(local.TargetNamespacePrefix, whitespaceChars) {
		return errors.New("local.targetNamespacePrefix must be a nonempty dash-suffixed namespace")
	}
	if local.ResultSchemaVersion != ResultSchemaVersion {
		return fmt.Errorf("local.resultSchemaVersion must be %d", ResultSchemaVersion)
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
	}
	return nil
}

func validateRelativePath(name, value string) error {
	if value == "" {
		return fmt.Errorf("%s is required", name)
	}
	if filepath.IsAbs(value) || strings.HasPrefix(value, "/") || strings.Contains(value, "\\") {
		return fmt.Errorf("%s must be a repository-relative forward-slash path", name)
	}
	cleaned := filepath.ToSlash(filepath.Clean(filepath.FromSlash(value)))
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || cleaned != value {
		return fmt.Errorf("%s must be a clean repository-relative path", name)
	}
	return nil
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
