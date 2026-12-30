package sonarlocal

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

const (
	gitRevParseCommand = "rev-parse"
	gitVerifyFlag      = "--verify"
)

// CommandGitInspector reads Git provenance using bounded local git commands.
type CommandGitInspector struct{}

// Inspect returns the clean committed candidate and resolved reference baseline.
func (CommandGitInspector) Inspect(ctx context.Context, repoRoot string) (GitCandidate, error) {
	status, err := gitOutput(ctx, repoRoot, "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil {
		return GitCandidate{}, err
	}
	head, err := gitOutput(ctx, repoRoot, gitRevParseCommand, gitVerifyFlag, "HEAD")
	if err != nil {
		return GitCandidate{}, err
	}
	branch, err := gitOutput(ctx, repoRoot, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		branch, err = gitOutput(ctx, repoRoot, gitRevParseCommand, "--abbrev-ref", "HEAD")
		if err != nil {
			return GitCandidate{}, err
		}
	}
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return GitCandidate{}, fmt.Errorf("git branch could not be resolved")
	}
	baselineBranch, baselineSHA, err := resolveBaseline(ctx, repoRoot)
	if err != nil {
		return GitCandidate{}, err
	}
	return GitCandidate{
		CommitSHA:      strings.TrimSpace(head),
		Branch:         branch,
		Clean:          strings.TrimSpace(status) == "",
		BaselineBranch: baselineBranch,
		BaselineSHA:    baselineSHA,
	}, nil
}

func resolveBaseline(ctx context.Context, repoRoot string) (string, string, error) {
	if ref, err := gitOutput(ctx, repoRoot, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		ref = strings.TrimSpace(ref)
		if strings.HasPrefix(ref, "origin/") {
			name := strings.TrimPrefix(ref, "origin/")
			sha, shaErr := gitOutput(ctx, repoRoot, gitRevParseCommand, gitVerifyFlag, "refs/remotes/origin/"+name)
			if shaErr == nil {
				return name, strings.TrimSpace(sha), nil
			}
		}
	}
	for _, name := range []string{"main", "master"} {
		if sha, err := gitOutput(ctx, repoRoot, gitRevParseCommand, gitVerifyFlag, "refs/heads/"+name); err == nil {
			return name, strings.TrimSpace(sha), nil
		}
	}
	return "", "", fmt.Errorf("reference baseline branch (origin/HEAD, main or master) could not be resolved")
}

func gitOutput(ctx context.Context, repoRoot string, args ...string) (string, error) {
	gitPath, err := resolveCommand("git")
	if err != nil {
		return "", err
	}
	commandArgs := append([]string{"-C", repoRoot}, args...)
	cmd := exec.CommandContext(ctx, gitPath, commandArgs...)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = strings.TrimSpace(stdout.String())
		}
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, message)
	}
	return stdout.String(), nil
}
