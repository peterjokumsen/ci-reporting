package sonarlocal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const maxCoverageReportBytes = 64 << 20

// CommandCoveragePreparer executes configured coverage commands and validates
// every declared report before any scanner submission.
type CommandCoveragePreparer struct{}

// ValidateCoverageEvidenceConfig verifies that prepared evidence exactly matches
// the declared coverage report scope in configuration.
func ValidateCoverageEvidenceConfig(config Config, reports []CoverageReport) error {
	specs := config.ReportSpecs()
	if len(specs) != len(reports) {
		return fmt.Errorf("prepared %d coverage reports, configuration declares %d", len(reports), len(specs))
	}
	expected := make(map[string]CoverageReportSpec, len(specs))
	for _, spec := range specs {
		key := spec.Language + "\x00" + spec.Format + "\x00" + spec.Path
		expected[key] = spec
	}
	seen := map[string]bool{}
	for _, report := range reports {
		key := report.Language + "\x00" + report.Format + "\x00" + report.Path
		if _, ok := expected[key]; !ok {
			return fmt.Errorf("coverage report %s %s (%s) is outside the configured scope", report.Language, report.Path, report.Format)
		}
		if seen[key] {
			return fmt.Errorf("duplicate coverage report %s %s", report.Language, report.Path)
		}
		seen[key] = true
	}
	if len(seen) != len(expected) {
		return errors.New("configured coverage report scope is incomplete")
	}
	return nil
}

// CompareCoverageEvidence deterministically compares expected report evidence
// against a fresh observation from the filesystem.
func CompareCoverageEvidence(expected, observed []CoverageReport) error {
	if len(expected) != len(observed) {
		return fmt.Errorf("coverage report count changed: expected %d, observed %d", len(expected), len(observed))
	}
	indexed := make(map[string]CoverageReport, len(observed))
	for _, report := range observed {
		key := report.Language + "\x00" + report.Format + "\x00" + report.Path
		if _, exists := indexed[key]; exists {
			return fmt.Errorf("duplicate observed coverage report %s %s", report.Language, report.Path)
		}
		indexed[key] = report
	}
	for _, want := range expected {
		key := want.Language + "\x00" + want.Format + "\x00" + want.Path
		got, ok := indexed[key]
		if !ok {
			return fmt.Errorf("coverage report %s %s (%s) is missing", want.Language, want.Path, want.Format)
		}
		if got.Status != CoverageStatusAvailable {
			return fmt.Errorf("coverage report %s %s is %s", want.Language, want.Path, got.Status)
		}
		if got.Bytes != want.Bytes || got.SHA256 != want.SHA256 {
			return fmt.Errorf("coverage report %s %s changed (bytes=%d digest=%s)", want.Language, want.Path, got.Bytes, got.SHA256)
		}
	}
	return nil
}

// Verify re-reads every declared coverage report and checks that the bytes,
// format, content and digest still match the prepared evidence.
func (CommandCoveragePreparer) Verify(ctx context.Context, repoRoot string, evidence CoverageEvidence) error {
	if len(evidence.Reports) == 0 {
		return errors.New("no coverage evidence to verify")
	}
	observed := make([]CoverageReport, 0, len(evidence.Reports))
	for _, expected := range evidence.Reports {
		report := CoverageReport{
			Language: expected.Language,
			Format:   expected.Format,
			Path:     expected.Path,
			Status:   CoverageStatusMissing,
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := validateRelativePath("coverage report path", expected.Path); err != nil {
			report.Status = CoverageStatusInvalid
			observed = append(observed, report)
			continue
		}
		if err := ValidateCoverageLanguageFormat(expected.Language, expected.Format); err != nil {
			report.Status = CoverageStatusInvalid
			observed = append(observed, report)
			continue
		}
		data, status := readValidatedReport(repoRoot, expected.Path, expected.Format)
		report.Status = status
		if status == CoverageStatusAvailable {
			report.Bytes = int64(len(data))
			report.SHA256 = DigestData(data)
		}
		observed = append(observed, report)
	}
	return CompareCoverageEvidence(evidence.Reports, observed)
}

// Prepare runs every configured coverage command with sanitized environment,
// removes old reports first and validates fresh nonempty report evidence.
func (CommandCoveragePreparer) Prepare(ctx context.Context, repoRoot string, config Config) (CoverageEvidence, error) {
	specs := config.ReportSpecs()
	reports := make([]CoverageReport, len(specs))
	reportIndex := make(map[string]int, len(specs))
	for index, spec := range specs {
		reports[index] = CoverageReport{
			Language: spec.Language,
			Format:   spec.Format,
			Path:     spec.Path,
			Status:   CoverageStatusMissing,
		}
		reportIndex[spec.Path] = index
	}
	var errs []error
	removalFailed := map[string]error{}
	for _, spec := range specs {
		if err := removeStaleReport(repoRoot, spec.Path); err != nil {
			removalFailed[spec.Path] = err
			reports[reportIndex[spec.Path]].Status = CoverageStatusInvalid
			errs = append(errs, fmt.Errorf("%s coverage stale output removal: %w", spec.Path, err))
		}
	}
	for _, command := range config.Coverage.Commands {
		if err := ctx.Err(); err != nil {
			errs = append(errs, err)
			break
		}
		workingDir, err := resolveWorkingDirectory(repoRoot, command.WorkingDirectory)
		if err != nil {
			errs = append(errs, fmt.Errorf("coverage command %s working directory: %w", command.ID, err))
			continue
		}
		executable, err := resolveConfiguredExecutable(repoRoot, workingDir, command.Argv[0])
		if err != nil {
			errs = append(errs, fmt.Errorf("coverage command %s executable: %w", command.ID, err))
			continue
		}
		start := time.Now()
		cmd := exec.CommandContext(ctx, executable, command.Argv[1:]...)
		cmd.Dir = workingDir
		cmd.Env = nonSecretEnvironment()
		output := &tailBuffer{max: 64 << 10}
		cmd.Stdout = output
		cmd.Stderr = output
		runErr := cmd.Run()
		if runErr != nil {
			for _, spec := range command.Reports {
				if removalFailed[spec.Path] == nil {
					reports[reportIndex[spec.Path]].Status = CoverageStatusMissing
				}
			}
			detail := tailString(output.String(), 4000)
			if detail != "" {
				errs = append(errs, fmt.Errorf("coverage command %s failed: %w: %s", command.ID, runErr, detail))
			} else {
				errs = append(errs, fmt.Errorf("coverage command %s failed: %w", command.ID, runErr))
			}
			continue
		}
		for _, spec := range command.Reports {
			index := reportIndex[spec.Path]
			if removalFailed[spec.Path] != nil {
				continue
			}
			report := &reports[index]
			data, status, reportErr := readReportAfterCommand(repoRoot, spec, start)
			report.Status = status
			if reportErr != nil {
				errs = append(errs, reportErr)
				continue
			}
			report.Status = CoverageStatusAvailable
			report.Bytes = int64(len(data))
			report.SHA256 = DigestData(data)
		}
	}
	return CoverageEvidence{Reports: reports}, errors.Join(errs...)
}

func removeStaleReport(repoRoot, relative string) error {
	if err := validateRelativePath("coverage report path", relative); err != nil {
		return err
	}
	target := filepath.Join(repoRoot, filepath.FromSlash(relative))
	info, err := os.Lstat(target)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("existing report path is not a regular file")
	}
	if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func readReportAfterCommand(repoRoot string, spec CoverageReportSpec, start time.Time) ([]byte, string, error) {
	absolute := filepath.Join(repoRoot, filepath.FromSlash(spec.Path))
	info, err := os.Lstat(absolute)
	if err != nil || !info.Mode().IsRegular() {
		return nil, CoverageStatusMissing, fmt.Errorf("%s coverage report was not produced: %s", spec.Language, spec.Path)
	}
	if info.Size() == 0 {
		return nil, CoverageStatusInvalid, fmt.Errorf("%s coverage report is empty: %s", spec.Language, spec.Path)
	}
	if info.ModTime().Before(start) {
		return nil, CoverageStatusStale, fmt.Errorf("%s coverage report is stale: %s", spec.Language, spec.Path)
	}
	data, status := readValidatedReport(repoRoot, spec.Path, spec.Format)
	if status != CoverageStatusAvailable {
		if status == CoverageStatusInvalid {
			return nil, status, fmt.Errorf("%s coverage report invalid or unsafe: %s", spec.Language, spec.Path)
		}
		return nil, status, fmt.Errorf("%s coverage report unavailable: %s", spec.Language, spec.Path)
	}
	return data, status, nil
}

func readValidatedReport(repoRoot, relative, format string) ([]byte, string) {
	resolved, err := resolveExistingRepoPath(repoRoot, relative)
	if err != nil {
		return nil, CoverageStatusInvalid
	}
	info, err := os.Lstat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return nil, CoverageStatusMissing
	}
	if info.Size() == 0 {
		return nil, CoverageStatusInvalid
	}
	if info.Size() > maxCoverageReportBytes {
		return nil, CoverageStatusInvalid
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return nil, CoverageStatusInvalid
	}
	if err := ValidateCoverageReportData(format, data); err != nil {
		return nil, CoverageStatusInvalid
	}
	return data, CoverageStatusAvailable
}

func resolveExistingRepoPath(repoRoot, relative string) (string, error) {
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		return "", err
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	candidate := filepath.Join(root, filepath.FromSlash(relative))
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", err
	}
	if err := ensureWithinRoot(realRoot, resolved); err != nil {
		return "", err
	}
	return resolved, nil
}

func resolveWorkingDirectory(repoRoot, relative string) (string, error) {
	resolved, err := resolveExistingRepoPath(repoRoot, relative)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("working directory is not a directory")
	}
	return resolved, nil
}

func resolveConfiguredExecutable(repoRoot, workingDir, executable string) (string, error) {
	if strings.Contains(executable, "\\") || strings.HasPrefix(executable, "/") || filepath.IsAbs(executable) {
		return "", fmt.Errorf("executable %q must be a PATH command or repository-relative path", executable)
	}
	if !strings.Contains(executable, "/") {
		return resolveCommand(executable)
	}
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		return "", err
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	candidate := filepath.Join(workingDir, filepath.FromSlash(executable))
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", fmt.Errorf("executable %q is unavailable: %w", executable, err)
	}
	if err := ensureWithinRoot(realRoot, resolved); err != nil {
		return "", fmt.Errorf("executable %q: %w", executable, err)
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("executable %q is not a regular file", executable)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
		return "", fmt.Errorf("executable %q is not executable", executable)
	}
	return resolved, nil
}

func ensureWithinRoot(root, target string) error {
	relative, err := filepath.Rel(root, target)
	if err != nil {
		return err
	}
	if relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return fmt.Errorf("path %s escapes repository root", target)
	}
	return nil
}

// nonSecretEnvironment returns the current environment without credential-like
// variables so coverage build/test subprocesses never inherit unrelated secrets.
func nonSecretEnvironment() []string {
	env := os.Environ()
	filtered := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if isSensitiveEnvKey(key) {
			continue
		}
		filtered = append(filtered, entry)
	}
	return filtered
}

func isSensitiveEnvKey(key string) bool {
	upper := strings.ToUpper(key)
	for _, fragment := range []string{
		"TOKEN", "SECRET", "PASSWORD", "PASSWD", "CREDENTIAL",
		"PRIVATE_KEY", "API_KEY", "ACCESS_KEY",
	} {
		if strings.Contains(upper, fragment) {
			return true
		}
	}
	if strings.Contains(upper, "AUTH") && !strings.HasPrefix(upper, "GIT_AUTHOR") {
		return true
	}
	return false
}

func tailString(value string, limit int) string {
	value = strings.TrimSpace(value)
	if limit <= 0 || len(value) <= limit {
		return value
	}
	return value[len(value)-limit:]
}

type tailBuffer struct {
	max int
	buf []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if b.max <= 0 {
		return n, nil
	}
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.max {
		b.buf = append([]byte(nil), b.buf[len(b.buf)-b.max:]...)
	}
	return n, nil
}

func (b *tailBuffer) String() string {
	return string(b.buf)
}
