package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/peterjokumsen/ci-reporting/internal/sonarlocal"
	"github.com/peterjokumsen/ci-reporting/internal/version"
)

func main() {
	os.Exit(runCLI(os.Args[1:], os.Stdout, os.Stderr, os.Getenv))
}

func runCLI(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	flags := flag.NewFlagSet("sonar-local", flag.ContinueOnError)
	flags.SetOutput(stderr)
	submit := flags.Bool("submit", false, "Explicitly upload source and coverage/analysis data to an isolated SonarCloud branch target (requires SONAR_TOKEN and --target)")
	target := flags.String("target", "", "Explicit isolated local target branch (required with --submit; preflight proposes one when omitted)")
	repoRootFlag := flags.String("repo-root", ".", "Repository root to analyze")
	configFlag := flags.String("config", sonarlocal.DefaultConfigPath, "Repository-relative local Sonar configuration path")
	resultFlag := flags.String("result", "", "Result JSON path relative to the repository root (default from config)")
	versionFlag := flags.Bool("version", false, "Print version and exit")
	scanTimeout := flags.Duration("scan-timeout", 10*time.Minute, "Maximum scanner execution time")
	taskTimeout := flags.Duration("task-timeout", 5*time.Minute, "Maximum wait for the exact Compute Engine task")
	pollInterval := flags.Duration("poll-interval", 3*time.Second, "Compute Engine task poll interval")
	maxPollAttempts := flags.Int("max-poll-attempts", 100, "Maximum Compute Engine task status polls")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: sonar-local [options]")
		fmt.Fprintln(stderr, "Default mode is read-only local preflight. --submit is explicit authorization to upload repository source and coverage/analysis data to SonarCloud.")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return sonarlocal.ExitSuccess
		}
		return sonarlocal.ExitInvalid
	}
	if flags.NArg() != 0 {
		fmt.Fprintf(stderr, "sonar-local: unexpected positional arguments: %s\n", strings.Join(flags.Args(), " "))
		return sonarlocal.ExitInvalid
	}
	if *versionFlag {
		fmt.Fprintln(stdout, "sonar-local "+version.String())
		return sonarlocal.ExitSuccess
	}
	mode := sonarlocal.ModePreflight
	if *submit {
		mode = sonarlocal.ModeSubmit
	}
	root, err := filepath.Abs(*repoRootFlag)
	if err != nil {
		fmt.Fprintf(stderr, "sonar-local: resolve repository root: %v\n", err)
		return sonarlocal.ExitInvalid
	}
	config, configErr := sonarlocal.LoadConfigAt(root, *configFlag)
	resultPath := *resultFlag
	if resultPath == "" {
		if configErr == nil {
			resultPath = config.Local.DefaultResultPath
		} else {
			resultPath = "dist/sonar-local/result.json"
		}
	}
	if configErr != nil {
		result := sonarlocal.NewResult(mode, time.Now().UTC().Format(time.RFC3339))
		result.RecordFailure(sonarlocal.StatusInvalid, "error", "config-invalid", "Local Sonar configuration is invalid: "+configErr.Error())
		result.Finalize()
		code := writeAndPrintResult(root, resultPath, result, stdout, stderr)
		fmt.Fprintf(stderr, "sonar-local: %v\n", configErr)
		return code
	}
	token := strings.TrimSpace(getenv("SONAR_TOKEN"))
	client, err := sonarlocal.NewHTTPClient(sonarlocal.HTTPOptions{
		BaseURL: config.HostURL,
		Token:   token,
	})
	if err != nil {
		result := sonarlocal.NewResult(mode, time.Now().UTC().Format(time.RFC3339))
		result.RecordFailure(sonarlocal.StatusInvalid, "error", "config-invalid", "Sonar API client configuration is invalid: "+err.Error())
		result.Finalize()
		code := writeAndPrintResult(root, resultPath, result, stdout, stderr)
		fmt.Fprintf(stderr, "sonar-local: %v\n", err)
		return code
	}
	runner := sonarlocal.Runner{
		Git:      sonarlocal.CommandGitInspector{},
		Coverage: sonarlocal.CommandCoveragePreparer{},
		Tools:    sonarlocal.HTTPToolCache{HTTPClient: &http.Client{Timeout: 2 * time.Minute}},
		Scanner:  sonarlocal.CommandScanner{},
		Server:   client,
	}
	result := runner.Run(context.Background(), sonarlocal.Request{
		RepoRoot:        root,
		Config:          config,
		Submit:          *submit,
		Target:          *target,
		Token:           token,
		ScanTimeout:     *scanTimeout,
		TaskTimeout:     *taskTimeout,
		PollInterval:    *pollInterval,
		MaxPollAttempts: *maxPollAttempts,
	})
	return writeAndPrintResult(root, resultPath, result, stdout, stderr)
}

func writeAndPrintResult(root, resultPath string, result sonarlocal.Result, stdout, stderr io.Writer) int {
	data, err := result.MarshalJSONBytes()
	if err != nil {
		fmt.Fprintf(stderr, "sonar-local: marshal result: %v\n", err)
		return sonarlocal.ExitUnavailable
	}
	if _, err := stdout.Write(data); err != nil {
		fmt.Fprintf(stderr, "sonar-local: write result stdout: %v\n", err)
		return sonarlocal.ExitUnavailable
	}
	absolute := resultPath
	if !filepath.IsAbs(absolute) {
		absolute = filepath.Join(root, resultPath)
	}
	if err := writeAtomic(absolute, data); err != nil {
		fmt.Fprintf(stderr, "sonar-local: write result file: %v\n", err)
		return sonarlocal.ExitUnavailable
	}
	return result.ExitCode
}

func writeAtomic(path string, data []byte) error {
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return err
	}
	file, err := os.CreateTemp(directory, ".sonar-local-result-*")
	if err != nil {
		return err
	}
	tempPath := file.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tempPath)
		}
	}()
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Chmod(0o644); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
