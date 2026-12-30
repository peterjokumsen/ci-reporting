package release

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/peterjokumsen/ci-reporting/internal/ghapi"
)

//go:embed assets/archive-verification.sh
var archiveVerificationScript []byte

func runArchiveScript(ctx context.Context, args ...string) ([]byte, error) {
	tempDir, err := os.MkdirTemp("", "ci-release-archive-script-*")
	if err != nil {
		return nil, fmt.Errorf("create archive verification temp directory: %w", err)
	}
	defer os.RemoveAll(tempDir)
	scriptPath := filepath.Join(tempDir, "archive-verification.sh")
	if err := os.WriteFile(scriptPath, archiveVerificationScript, 0o700); err != nil {
		return nil, fmt.Errorf("write archive verification helper: %w", err)
	}
	command := exec.CommandContext(ctx, "bash", append([]string{scriptPath}, args...)...)
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + tempDir, "TMPDIR=" + tempDir, "LC_ALL=C"}
	output, err := command.CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(ghapi.Redact(string(output)))
		if message == "" {
			message = err.Error()
		}
		return output, fmt.Errorf("archive verification failed: %s", message)
	}
	return output, nil
}

func verifyAssetFilesWithScript(ctx context.Context, tag, dir string) error {
	if out, err := runArchiveScript(ctx, "verify-release-dir", tag, dir); err != nil {
		return fmt.Errorf("%v (%s)", err, strings.TrimSpace(string(out)))
	}
	viewerDir, err := os.MkdirTemp("", "ci-release-viewer-*")
	if err != nil {
		return fmt.Errorf("create viewer verification directory: %w", err)
	}
	defer os.RemoveAll(viewerDir)
	if out, err := runArchiveScript(ctx, "extract-viewer", tag, dir, viewerDir); err != nil {
		return fmt.Errorf("viewer archive %s is invalid: %v (%s)", viewerArchiveName(tag), err, strings.TrimSpace(string(out)))
	}
	cliDir, err := os.MkdirTemp("", "ci-release-cli-*")
	if err != nil {
		return fmt.Errorf("create CLI verification directory: %w", err)
	}
	defer os.RemoveAll(cliDir)
	if out, err := runArchiveScript(ctx, "extract-cli", tag, dir, cliDir); err != nil {
		return fmt.Errorf("CLI archive %s is invalid: %v (%s)", cliArchiveName(tag), err, strings.TrimSpace(string(out)))
	}
	return nil
}
