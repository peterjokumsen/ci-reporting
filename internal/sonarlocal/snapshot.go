package sonarlocal

import (
	"bufio"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// CandidateSnapshot is an immutable worktree of the exact committed candidate.
type CandidateSnapshot struct {
	Root string
}

// WorkspaceSnapshotter creates and removes isolated candidate worktrees used
// for scanner execution so ignored/untracked files cannot leak into analysis.
type WorkspaceSnapshotter interface {
	Create(ctx context.Context, repoRoot, commitSHA string, reports []CoverageReport, config Config) (CandidateSnapshot, error)
	Remove(ctx context.Context, repoRoot string, snapshot CandidateSnapshot) error
}

// GitWorktreeSnapshotter creates temporary detached Git worktrees at the exact
// candidate commit and copies normalized, validated coverage evidence into them.
type GitWorktreeSnapshotter struct{}

const snapshotParentRelative = "dist/sonar-local/snapshots"

var (
	goCoverageRecordPattern = regexp.MustCompile(`^(.+):([0-9]+\.[0-9]+,[0-9]+\.[0-9]+ [0-9]+ [0-9]+)$`)
	modulePathPattern       = regexp.MustCompile(`^module\s+([^\s]+)\s*$`)
)

// Create adds a detached worktree at commitSHA and copies declared coverage
// reports into it after normalizing/validating their source paths against the
// committed snapshot. The worktree contains only committed files plus evidence.
func (GitWorktreeSnapshotter) Create(ctx context.Context, repoRoot, commitSHA string, reports []CoverageReport, config Config) (CandidateSnapshot, error) {
	sha, ok := NormalizeSHA(commitSHA)
	if !ok {
		return CandidateSnapshot{}, errors.New("candidate commit SHA is invalid")
	}
	parent := filepath.Join(repoRoot, filepath.FromSlash(snapshotParentRelative))
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return CandidateSnapshot{}, fmt.Errorf("create snapshot parent: %w", err)
	}
	dir, err := os.MkdirTemp(parent, "candidate-")
	if err != nil {
		return CandidateSnapshot{}, fmt.Errorf("create snapshot directory: %w", err)
	}
	if err := os.Remove(dir); err != nil {
		return CandidateSnapshot{}, fmt.Errorf("prepare snapshot directory: %w", err)
	}
	if err := runSnapshotGit(ctx, repoRoot, "worktree", "add", "--detach", "--quiet", dir, sha); err != nil {
		_ = os.RemoveAll(dir)
		return CandidateSnapshot{}, fmt.Errorf("create candidate worktree: %w", err)
	}
	snapshot := CandidateSnapshot{Root: dir}
	cleanup := true
	defer func() {
		if cleanup {
			_ = (GitWorktreeSnapshotter{}).Remove(context.Background(), repoRoot, snapshot)
		}
	}()
	head, err := gitOutput(ctx, dir, gitRevParseCommand, gitVerifyFlag, "HEAD")
	if err != nil {
		return CandidateSnapshot{}, fmt.Errorf("verify candidate worktree HEAD: %w", err)
	}
	normalizedHead, ok := NormalizeSHA(head)
	if !ok || normalizedHead != sha {
		return CandidateSnapshot{}, fmt.Errorf("candidate worktree HEAD %q does not match %s", strings.TrimSpace(head), sha)
	}
	modulePath := readModulePath(filepath.Join(dir, "go.mod"))
	for _, report := range reports {
		if report.Status != CoverageStatusAvailable {
			return CandidateSnapshot{}, fmt.Errorf("coverage report %s is %s", report.Language, report.Status)
		}
		if err := validateRelativePath("coverage report path", report.Path); err != nil {
			return CandidateSnapshot{}, err
		}
		if err := ValidateCoverageLanguageFormat(report.Language, report.Format); err != nil {
			return CandidateSnapshot{}, err
		}
		source := filepath.Join(repoRoot, filepath.FromSlash(report.Path))
		data, err := os.ReadFile(source)
		if err != nil {
			return CandidateSnapshot{}, fmt.Errorf("read coverage report %s: %w", report.Path, err)
		}
		if int64(len(data)) != report.Bytes || DigestData(data) != report.SHA256 {
			return CandidateSnapshot{}, fmt.Errorf("coverage report %s changed before snapshot", report.Path)
		}
		workingDir, err := coverageCommandWorkingDirectory(config, report)
		if err != nil {
			return CandidateSnapshot{}, err
		}
		normalized, err := normalizeCoverageReportForSnapshot(data, report.Format, dir, repoRoot, workingDir, modulePath)
		if err != nil {
			return CandidateSnapshot{}, fmt.Errorf("normalize coverage report %s: %w", report.Path, err)
		}
		target := filepath.Join(dir, filepath.FromSlash(report.Path))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return CandidateSnapshot{}, fmt.Errorf("create snapshot coverage directory: %w", err)
		}
		if err := os.WriteFile(target, normalized, 0o644); err != nil {
			return CandidateSnapshot{}, fmt.Errorf("write snapshot coverage report %s: %w", report.Path, err)
		}
	}
	cleanup = false
	return snapshot, nil
}

// Remove deletes the candidate worktree and prunes stale worktree metadata.
func (GitWorktreeSnapshotter) Remove(ctx context.Context, repoRoot string, snapshot CandidateSnapshot) error {
	if snapshot.Root == "" {
		return nil
	}
	removeErr := runSnapshotGit(ctx, repoRoot, "worktree", "remove", "--force", snapshot.Root)
	if removeErr != nil {
		_ = os.RemoveAll(snapshot.Root)
	}
	pruneErr := runSnapshotGit(ctx, repoRoot, "worktree", "prune")
	if removeErr != nil {
		return removeErr
	}
	return pruneErr
}

func runSnapshotGit(ctx context.Context, repoRoot string, args ...string) error {
	gitPath, err := resolveCommand("git")
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, gitPath, append([]string{"-C", repoRoot}, args...)...)
	cmd.Env = nonSecretEnvironment()
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = strings.TrimSpace(stdout.String())
		}
		return fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, message)
	}
	return nil
}

func coverageCommandWorkingDirectory(config Config, report CoverageReport) (string, error) {
	for _, command := range config.Coverage.Commands {
		for _, spec := range command.Reports {
			if spec.Path == report.Path && spec.Format == report.Format && spec.Language == report.Language {
				return command.WorkingDirectory, nil
			}
		}
	}
	return "", fmt.Errorf("coverage report %s is not declared in configuration", report.Path)
}

func readModulePath(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if match := modulePathPattern.FindStringSubmatch(line); match != nil {
			return strings.Trim(match[1], `"`)
		}
	}
	return ""
}

func normalizeCoverageReportForSnapshot(data []byte, format, snapshotRoot, originalRoot, workingDir, modulePath string) ([]byte, error) {
	var normalized []byte
	var err error
	switch format {
	case FormatGoCoverprofile:
		normalized, err = normalizeGoCoverageSnapshot(data, snapshotRoot, originalRoot, workingDir, modulePath)
	case FormatLCOV:
		normalized, err = normalizeLCOVSnapshot(data, snapshotRoot, originalRoot, workingDir, modulePath)
	case FormatCobertura:
		normalized, err = normalizeCoberturaSnapshot(data, snapshotRoot, originalRoot, workingDir, modulePath)
	default:
		return nil, fmt.Errorf("unsupported coverage format %q", format)
	}
	if err != nil {
		return nil, err
	}
	if err := ValidateCoverageReportData(format, normalized); err != nil {
		return nil, fmt.Errorf("normalized report is invalid: %w", err)
	}
	return normalized, nil
}

func normalizeGoCoverageSnapshot(data []byte, snapshotRoot, originalRoot, workingDir, modulePath string) ([]byte, error) {
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		if index == 0 || trimmed == "" {
			continue
		}
		match := goCoverageRecordPattern.FindStringSubmatch(trimmed)
		if match == nil {
			return nil, fmt.Errorf("invalid Go coverage record %q", trimmed)
		}
		normalizedPath, err := normalizeGoSourcePath(snapshotRoot, originalRoot, workingDir, modulePath, match[1])
		if err != nil {
			return nil, err
		}
		lines[index] = normalizedPath + ":" + match[2]
	}
	output := strings.Join(lines, "\n")
	if strings.HasSuffix(string(data), "\n") && !strings.HasSuffix(output, "\n") {
		output += "\n"
	}
	return []byte(output), nil
}

func normalizeGoSourcePath(snapshotRoot, originalRoot, workingDir, modulePath, raw string) (string, error) {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	if raw == "" {
		return "", errors.New("empty Go coverage source path")
	}
	if modulePath != "" && strings.HasPrefix(raw, modulePath+"/") {
		relative := strings.TrimPrefix(raw, modulePath+"/")
		if err := validateSnapshotSourceExists(snapshotRoot, relative); err != nil {
			return "", err
		}
		return modulePath + "/" + filepath.ToSlash(filepath.Clean(filepath.FromSlash(relative))), nil
	}
	relative, err := resolveSnapshotSourcePath(snapshotRoot, originalRoot, workingDir, raw)
	if err != nil {
		return "", err
	}
	if modulePath != "" {
		return modulePath + "/" + relative, nil
	}
	return relative, nil
}

func normalizeLCOVSnapshot(data []byte, snapshotRoot, originalRoot, workingDir, modulePath string) ([]byte, error) {
	_ = modulePath
	var output strings.Builder
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "SF:") {
			raw := strings.TrimSpace(strings.TrimPrefix(trimmed, "SF:"))
			relative, err := resolveSnapshotSourcePath(snapshotRoot, originalRoot, workingDir, raw)
			if err != nil {
				return nil, err
			}
			output.WriteString("SF:" + relative + "\n")
			continue
		}
		output.WriteString(line + "\n")
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read LCOV report: %w", err)
	}
	return []byte(output.String()), nil
}

func normalizeCoberturaSnapshot(data []byte, snapshotRoot, originalRoot, workingDir, modulePath string) ([]byte, error) {
	_ = modulePath
	var output bytes.Buffer
	decoder := xml.NewDecoder(bytes.NewReader(data))
	encoder := xml.NewEncoder(&output)
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse Cobertura XML: %w", err)
		}
		if start, ok := token.(xml.StartElement); ok && start.Name.Local == "class" {
			for index := range start.Attr {
				if start.Attr[index].Name.Local != "filename" {
					continue
				}
				relative, err := resolveSnapshotSourcePath(snapshotRoot, originalRoot, workingDir, start.Attr[index].Value)
				if err != nil {
					return nil, err
				}
				start.Attr[index].Value = relative
				token = start
			}
		}
		if err := encoder.EncodeToken(token); err != nil {
			return nil, fmt.Errorf("encode Cobertura XML: %w", err)
		}
	}
	if err := encoder.Flush(); err != nil {
		return nil, fmt.Errorf("flush Cobertura XML: %w", err)
	}
	return output.Bytes(), nil
}

func resolveSnapshotSourcePath(snapshotRoot, originalRoot, workingDir, raw string) (string, error) {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	if raw == "" || strings.Contains(raw, "\x00") || strings.Contains(raw, "://") {
		return "", fmt.Errorf("coverage source path %q is invalid", raw)
	}
	var relative string
	if filepath.IsAbs(raw) || strings.HasPrefix(raw, "/") {
		absRoot, err := filepath.Abs(originalRoot)
		if err != nil {
			return "", err
		}
		rel, err := filepath.Rel(absRoot, filepath.Clean(filepath.FromSlash(raw)))
		if err != nil {
			return "", err
		}
		relative = filepath.ToSlash(rel)
	} else {
		relative = filepath.ToSlash(filepath.Clean(filepath.FromSlash(raw)))
	}
	if relative == "." || relative == ".." || strings.HasPrefix(relative, "../") || filepath.IsAbs(relative) {
		return "", fmt.Errorf("coverage source path %q escapes repository", raw)
	}
	candidates := []string{relative}
	if workingDir != "" && workingDir != "." {
		candidates = append([]string{filepath.ToSlash(filepath.Join(workingDir, relative))}, candidates...)
	}
	for _, candidate := range candidates {
		if err := validateSnapshotSourceExists(snapshotRoot, candidate); err == nil {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("coverage source path %q is not present in the committed snapshot", raw)
}

func validateSnapshotSourceExists(snapshotRoot, relative string) error {
	clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(relative)))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || filepath.IsAbs(clean) || strings.Contains(clean, "\\") {
		return fmt.Errorf("coverage source path %q is unsafe", relative)
	}
	target := filepath.Join(snapshotRoot, filepath.FromSlash(clean))
	info, err := os.Lstat(target)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("coverage source path %q is missing or not a committed regular file", relative)
	}
	return nil
}
