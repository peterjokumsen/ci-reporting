package snapshot

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/peterjokumsen/ci-reporting/internal/ghapi"
)

func ghRunner(ctx context.Context, args ...string) ([]byte, error) {
	return ghapi.DefaultRetryCall(ctx, ghRunnerOnce, args...)
}

func ghRunnerOnce(ctx context.Context, args ...string) ([]byte, error) {
	executable, err := exec.LookPath("gh")
	if err != nil {
		return nil, err
	}
	command := exec.CommandContext(ctx, executable, args...)
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message != "" {
			return nil, fmt.Errorf("%w: %s", err, message)
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}
