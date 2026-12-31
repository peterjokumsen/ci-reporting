package release

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

type commandConfig struct {
	repo        string
	baseURL     string
	token       string
	event       string
	ref         string
	dispatchSHA string
	mainBranch  string
	clientTag   string
	clientID    string
	clientSHA   string
	inputTag    string
	inputID     string
	outputsFile string
	mode        string
	releaseID   string
	tag         string
	sha         string
	prerelease  bool
	assetsDir   string
}

// RunCLI executes a release lifecycle subcommand and returns a process exit
// code. Errors are reported to stderr without credentials.
func RunCLI(ctx context.Context, args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}
	var err error
	switch args[0] {
	case "plan":
		err = runPlan(ctx, args[1:], stdout, stderr, getenv)
	case "publish":
		err = runPublish(ctx, args[1:], stdout, stderr, getenv)
	case "verify":
		err = runVerify(ctx, args[1:], stdout, stderr, getenv)
	case "help", "-h", "--help":
		printUsage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "unknown release subcommand %q\n", args[0])
		printUsage(stderr)
		return 2
	}
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func printUsage(out io.Writer) {
	fmt.Fprintln(out, "Usage: ci-release plan|publish|verify [options]")
	fmt.Fprintln(out, "  plan     Resolve and validate a release target from the workflow event")
	fmt.Fprintln(out, "  publish  Reconcile, verify and publish a validated release")
	fmt.Fprintln(out, "  verify   Verify staged release assets offline without API access or publication")
}

func tokenFromEnv(getenv func(string) string) string {
	if token := strings.TrimSpace(getenv("GH_TOKEN")); token != "" {
		return token
	}
	return strings.TrimSpace(getenv("GITHUB_TOKEN"))
}

func baseURLFromEnv(getenv func(string) string) string {
	if value := strings.TrimSpace(getenv("GITHUB_API_URL")); value != "" {
		return value
	}
	return "https://api.github.com"
}

func newCommandClient(config commandConfig, getenv func(string) string) (*Client, error) {
	if strings.TrimSpace(config.repo) == "" {
		config.repo = strings.TrimSpace(getenv("GITHUB_REPOSITORY"))
	}
	token := tokenFromEnv(getenv)
	if token == "" {
		return nil, errors.New("GH_TOKEN or GITHUB_TOKEN is required for GitHub API access")
	}
	client, err := NewClient(config.repo, token)
	if err != nil {
		return nil, err
	}
	if baseURL := baseURLFromEnv(getenv); baseURL != "" {
		client.BaseURL = strings.TrimRight(baseURL, "/")
	}
	return client, nil
}

func envDefault(getenv func(string) string, key string) string {
	if getenv == nil {
		return ""
	}
	return strings.TrimSpace(getenv(key))
}

func runPlan(ctx context.Context, args []string, stdout, stderr io.Writer, getenv func(string) string) error {
	config := commandConfig{
		repo:        envDefault(getenv, "GITHUB_REPOSITORY"),
		event:       envDefault(getenv, "GITHUB_EVENT_NAME"),
		ref:         envDefault(getenv, "GITHUB_REF"),
		dispatchSHA: envDefault(getenv, "GITHUB_SHA"),
		mainBranch:  DefaultMainBranch,
		clientTag:   envDefault(getenv, "CLIENT_TAG"),
		clientID:    envDefault(getenv, "CLIENT_RELEASE_ID"),
		clientSHA:   envDefault(getenv, "CLIENT_SHA"),
		inputTag:    envDefault(getenv, "INPUT_VERSION"),
		inputID:     envDefault(getenv, "INPUT_RELEASE_ID"),
		outputsFile: envDefault(getenv, "GITHUB_OUTPUT"),
	}
	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&config.repo, "repo", config.repo, "GitHub repository (owner/name)")
	fs.StringVar(&config.event, "event", config.event, "Workflow event name")
	fs.StringVar(&config.ref, "ref", config.ref, "Workflow ref")
	fs.StringVar(&config.dispatchSHA, "dispatch-sha", config.dispatchSHA, "Dispatching workflow commit SHA")
	fs.StringVar(&config.mainBranch, "main-branch", config.mainBranch, "Protected main branch")
	fs.StringVar(&config.clientTag, "client-tag", config.clientTag, "repository_dispatch payload tag")
	fs.StringVar(&config.clientID, "client-release-id", config.clientID, "repository_dispatch payload release_id")
	fs.StringVar(&config.clientSHA, "client-sha", config.clientSHA, "repository_dispatch payload sha")
	fs.StringVar(&config.inputTag, "input-version", config.inputTag, "workflow_dispatch version input")
	fs.StringVar(&config.inputID, "input-release-id", config.inputID, "workflow_dispatch release_id input")
	fs.StringVar(&config.outputsFile, "outputs-file", config.outputsFile, "File to append GitHub Actions step outputs")
	if err := fs.Parse(args); err != nil {
		return err
	}
	client, err := newCommandClient(config, getenv)
	if err != nil {
		return err
	}
	req := ResolveRequest{
		Event:      config.event,
		Ref:        config.ref,
		MainBranch: config.mainBranch,
	}
	switch config.event {
	case EventRepositoryDispatch:
		req.Tag = config.clientTag
		req.ReleaseID = config.clientID
		req.ExpectedSHA = config.clientSHA
	case EventWorkflowDispatch:
		req.Tag = config.inputTag
		req.ReleaseID = config.inputID
		req.DispatchSHA = config.dispatchSHA
	}
	plan, err := Resolve(ctx, client, req)
	if err != nil {
		return err
	}
	if err := WriteGitHubOutputs(config.outputsFile, plan); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Resolved release plan: mode=%s release_id=%d tag=%s sha=%s prerelease=%t draft=%t asset_contract=%s\n",
		plan.Mode, plan.ReleaseID, plan.Tag, plan.SHA, plan.Prerelease, plan.Draft, plan.AssetContract)
	return nil
}

func runPublish(ctx context.Context, args []string, stdout, stderr io.Writer, getenv func(string) string) error {
	config := commandConfig{
		repo:      envDefault(getenv, "GITHUB_REPOSITORY"),
		mode:      envDefault(getenv, "RELEASE_MODE"),
		releaseID: envDefault(getenv, "RELEASE_ID"),
		tag:       envDefault(getenv, "RELEASE_TAG"),
		sha:       envDefault(getenv, "RELEASE_SHA"),
		assetsDir: envDefault(getenv, "RELEASE_ASSETS_DIR"),
	}
	fs := flag.NewFlagSet("publish", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&config.repo, "repo", config.repo, "GitHub repository (owner/name)")
	fs.StringVar(&config.mode, "mode", config.mode, "Validated release plan mode")
	fs.StringVar(&config.releaseID, "release-id", config.releaseID, "Immutable release ID (empty for create-prerelease)")
	fs.StringVar(&config.tag, "tag", config.tag, "Exact release tag")
	fs.StringVar(&config.sha, "sha", config.sha, "Resolved release commit SHA")
	fs.BoolVar(&config.prerelease, "prerelease", strings.EqualFold(envDefault(getenv, "RELEASE_PRERELEASE"), "true"), "Whether the release is a prerelease")
	fs.StringVar(&config.assetsDir, "assets-dir", config.assetsDir, "Directory containing all verified release assets")
	fs.StringVar(&config.mainBranch, "main-branch", DefaultMainBranch, "Protected main branch")
	if err := fs.Parse(args); err != nil {
		return err
	}
	client, err := newCommandClient(config, getenv)
	if err != nil {
		return err
	}
	var releaseID int64
	if strings.TrimSpace(config.releaseID) != "" {
		releaseID, err = strconv.ParseInt(strings.TrimSpace(config.releaseID), 10, 64)
		if err != nil || releaseID <= 0 {
			return fmt.Errorf("release-id must be a positive integer (received %q)", config.releaseID)
		}
	}
	opts := PublishOptions{
		Mode:       strings.TrimSpace(config.mode),
		ReleaseID:  releaseID,
		Tag:        strings.TrimSpace(config.tag),
		SHA:        strings.TrimSpace(config.sha),
		Prerelease: config.prerelease,
		AssetsDir:  config.assetsDir,
		MainBranch: config.mainBranch,
		Out:        stdout,
	}
	return Publish(ctx, client, opts)
}

func runVerify(ctx context.Context, args []string, stdout, stderr io.Writer, getenv func(string) string) error {
	config := commandConfig{
		tag:       envDefault(getenv, "RELEASE_TAG"),
		assetsDir: envDefault(getenv, "RELEASE_ASSETS_DIR"),
	}
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&config.tag, "tag", config.tag, "Exact release tag")
	fs.StringVar(&config.assetsDir, "assets-dir", config.assetsDir, "Directory containing all staged release assets")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(config.assetsDir) == "" {
		return errors.New("verify requires an assets directory")
	}
	tag := strings.TrimSpace(config.tag)
	files, contract, err := loadLocalAssets(ctx, tag, config.assetsDir)
	if err != nil {
		return err
	}
	if err := VerifyLocalCLIExecution(ctx, tag, config.assetsDir); err != nil {
		return err
	}
	if contract == AssetContractStandalone {
		if err := VerifyLocalSonarLocalExecution(ctx, tag, config.assetsDir); err != nil {
			return err
		}
	}
	fmt.Fprintf(stdout, "Verified staged release assets for %s (%d files, isolated CLI execution); no remote mutation performed\n", tag, len(files))
	return nil
}

// WriteGitHubOutputs appends validated plan outputs for subsequent workflow
// steps. Values are validated semver/SHA/enums and cannot contain newlines.
func WriteGitHubOutputs(path string, plan Plan) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("opening GitHub output file: %w", err)
	}
	defer file.Close()
	releaseID := ""
	if plan.ReleaseID > 0 {
		releaseID = strconv.FormatInt(plan.ReleaseID, 10)
	}
	lines := []string{
		"mode=" + plan.Mode,
		"release_id=" + releaseID,
		"tag=" + plan.Tag,
		"sha=" + plan.SHA,
		"prerelease=" + strconv.FormatBool(plan.Prerelease),
		"draft=" + strconv.FormatBool(plan.Draft),
		"asset_contract=" + string(plan.AssetContract),
	}
	if _, err := file.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
		return fmt.Errorf("writing GitHub output file: %w", err)
	}
	return nil
}
