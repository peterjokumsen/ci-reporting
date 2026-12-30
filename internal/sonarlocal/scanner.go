package sonarlocal

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
)

// CommandScanner runs the verified SonarScanner executable with credentials
// supplied only via a minimal environment.
type CommandScanner struct{}

// Run executes one scanner invocation and parses its report-task metadata.
func (CommandScanner) Run(ctx context.Context, request ScanRequest) (ScanOutcome, error) {
	if request.MetadataPath != "" {
		if err := os.Remove(request.MetadataPath); err != nil && !os.IsNotExist(err) {
			return ScanOutcome{}, fmt.Errorf("remove stale scanner metadata: %w", err)
		}
	}
	cmd := exec.CommandContext(ctx, request.Executable, request.Args...)
	cmd.Dir = request.RepoRoot
	cmd.Env = scannerEnvironment(request.Token)
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	err := cmd.Run()
	outcome := ScanOutcome{OutputTail: tailString(output.String(), 4000)}
	if err != nil {
		return outcome, fmt.Errorf("scanner command failed: %w", err)
	}
	data, readErr := os.ReadFile(request.MetadataPath)
	if readErr != nil {
		return outcome, fmt.Errorf("read scanner report-task metadata: %w", readErr)
	}
	metadata, parseErr := ParseReportTask(data)
	if parseErr != nil {
		return outcome, parseErr
	}
	outcome.Metadata = metadata
	return outcome, nil
}

func scannerEnvironment(token string) []string {
	allowed := []string{
		"PATH", "HOME", "JAVA_HOME", "LANG", "LC_ALL", "TMPDIR", "TMP", "TEMP",
		"USER", "SYSTEMROOT", "USERPROFILE", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY",
		"http_proxy", "https_proxy", "no_proxy", "SSL_CERT_FILE",
	}
	env := make([]string, 0, len(allowed)+1)
	for _, key := range allowed {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	if token != "" {
		env = append(env, "SONAR_TOKEN="+token)
	}
	return env
}
