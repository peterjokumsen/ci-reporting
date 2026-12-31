package sonarlocal

import (
	"context"
	"os"
	"os/exec"
	"strings"
)

const gitConfigFalse = "false"

// newProvenanceGitCommand builds a Git command for provenance-sensitive reads
// and writes. Replacement objects are disabled at both the command-line and
// environment layers, and untrusted Git environment overrides and hooks or
// fsmonitor config are suppressed.
func newProvenanceGitCommand(ctx context.Context, repoRoot string, args ...string) (*exec.Cmd, error) {
	gitPath, err := resolveCommand("git")
	if err != nil {
		return nil, err
	}
	commandArgs := []string{
		"--no-replace-objects",
		"-c", "core.useReplaceRefs=" + gitConfigFalse,
		"-c", "core.fsmonitor=" + gitConfigFalse,
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.autocrlf=" + gitConfigFalse,
		"-c", "core.safecrlf=" + gitConfigFalse,
		"-c", "core.worktree=",
		"-C", repoRoot,
	}
	commandArgs = append(commandArgs, args...)
	cmd := exec.CommandContext(ctx, gitPath, commandArgs...)
	cmd.Env = provenanceGitEnvironment()
	return cmd, nil
}

func provenanceGitEnvironment() []string {
	env := safeSubprocessEnvironment()
	filtered := make([]string, 0, len(env)+2)
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(strings.ToUpper(key), "GIT_") {
			continue
		}
		filtered = append(filtered, entry)
	}
	filtered = append(filtered, "GIT_NO_REPLACE_OBJECTS=1", "GIT_OPTIONAL_LOCKS=0")
	return filtered
}
