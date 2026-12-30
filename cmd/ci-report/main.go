package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/peterjokumsen/ci-reporting/internal/reporting"
	"github.com/peterjokumsen/ci-reporting/internal/screenshotreport"
	"github.com/peterjokumsen/ci-reporting/internal/snapshot"
	"github.com/peterjokumsen/ci-reporting/internal/version"
	"github.com/peterjokumsen/ci-reporting/internal/visualdiff"
)

const (
	expectedCoverageFlag = "expected-coverage"
	repositoryFlagUsage  = "GitHub repository owner/name"
)

type multiFlag []string

func (values *multiFlag) String() string {
	return strings.Join(*values, ",")
}

func (values *multiFlag) Set(value string) error {
	*values = append(*values, value)
	return nil
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "build":
		runBuild(os.Args[2:])
	case "assemble":
		runAssemble(os.Args[2:])
	case "baseline":
		runBaseline(os.Args[2:])
	case "compare":
		runCompare(os.Args[2:])
	case "collect":
		runCollect(os.Args[2:])
	case "dashboard":
		runDashboard(os.Args[2:])
	case "snapshot":
		runSnapshot(os.Args[2:])
	case "visual":
		runVisual(os.Args[2:])
	case "version", "--version", "-version":
		runVersion(os.Stdout)
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "Usage: ci-report build|assemble|baseline|compare|collect|dashboard|snapshot|visual|version [options]")
}

func runVersion(out io.Writer) {
	fmt.Fprintf(out, "ci-report %s\n", version.String())
}

func runBuild(args []string) {
	fs := flag.NewFlagSet("build", flag.ExitOnError)
	current := fs.String("current", "dist/.playwright/screenshots", "current screenshots dir")
	diffDir := fs.String("diff-dir", "", "visual diff dir")
	results := fs.String("results", "", "visual diff results json")
	appDir := fs.String("app-dir", "", "report viewer app dir")
	output := fs.String("output", "dist/ci-report/report", "report output dir")
	baselineLabel := fs.String("baseline-label", "", "baseline label")
	expectedCoverage := fs.String(expectedCoverageFlag, "", "expected coverage scenarios JSON file")
	metadataPath := fs.String("metadata", "", "report provenance metadata JSON file")
	fs.Parse(args)
	var expected []screenshotreport.ExpectedScenario
	if *expectedCoverage != "" {
		var err error
		expected, err = screenshotreport.LoadExpectedCoverage(*expectedCoverage)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	var metadata *screenshotreport.ReportMetadata
	if *metadataPath != "" {
		var err error
		metadata, err = screenshotreport.LoadReportMetadata(*metadataPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	_, err := screenshotreport.BuildWebReport(screenshotreport.BuildOptions{
		Current:       *current,
		DiffDir:       *diffDir,
		Results:       *results,
		AppDir:        *appDir,
		Output:        *output,
		BaselineLabel: *baselineLabel,
		Expected:      expected,
		Metadata:      metadata,
		Out:           os.Stdout,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func runAssemble(args []string) {
	fs := flag.NewFlagSet("assemble", flag.ExitOnError)
	report := fs.String("report", "", "report dir")
	output := fs.String("output", "dist/ci-report/site", "site output dir")
	site := fs.String("site", "", "existing site snapshot dir")
	kind := fs.String("kind", "pr", "report kind")
	prNumber := fs.Int("pr-number", 0, "pull request number (required for pr kind)")
	maxPRs := fs.Int("max-prs", screenshotreport.DefaultMaxPRs, "max PR reports to retain")
	runURL := fs.String("run-url", "", "source workflow run URL")
	updatedAt := fs.String("updated-at", "", "report update timestamp (RFC3339)")
	retainVisual := fs.Bool("retain-visual", false, "retain latest valid visual evidence per project for nightly reports")
	retireProjects := multiFlag{}
	fs.Var(&retireProjects, "retire-project", "project/app identity to retire explicitly (repeatable)")
	maxRetainedProjects := fs.Int("max-retained-projects", screenshotreport.DefaultMaxProjects, "maximum retained visual projects in nightly reports (1-1000)")
	maxRetainedAgeDays := fs.Int("max-retained-age-days", screenshotreport.DefaultMaxAgeDays, "maximum age in days of retained visual evidence (1-3650)")
	snapshotUnavailableReason := fs.String("snapshot-unavailable-reason", "", "diagnostic reason when the trusted snapshot could not be restored")
	fs.Parse(args)
	var updated time.Time
	if *updatedAt != "" {
		parsed, err := time.Parse(time.RFC3339, *updatedAt)
		if err != nil {
			fmt.Fprintf(os.Stderr, "invalid --updated-at: %v\n", err)
			os.Exit(1)
		}
		updated = parsed
	}
	err := screenshotreport.AssembleSite(screenshotreport.AssembleOptions{
		Site:                      *site,
		Report:                    *report,
		Output:                    *output,
		Kind:                      *kind,
		PRNumber:                  *prNumber,
		MaxPRs:                    *maxPRs,
		UpdatedAt:                 updated,
		RunURL:                    *runURL,
		RetainVisual:              *retainVisual,
		RetireProjects:            []string(retireProjects),
		MaxRetainedProjects:       *maxRetainedProjects,
		MaxRetainedAgeDays:        *maxRetainedAgeDays,
		SnapshotUnavailableReason: *snapshotUnavailableReason,
		Out:                       os.Stdout,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func runCompare(args []string) {
	fs := flag.NewFlagSet("compare", flag.ExitOnError)
	current := fs.String("current", "dist/.playwright/screenshots", "current screenshots dir")
	baseline := fs.String("baseline", "", "baseline screenshots dir")
	output := fs.String("output", "dist/.playwright/visual-diff", "visual diff output dir")
	results := fs.String("results", "", "visual diff results JSON output path")
	baselineLabel := fs.String("baseline-label", "", "baseline label")
	baselineProjects := fs.String("baseline-projects", "", "comma-separated project/app identities with a compatible baseline")
	baselineSelection := fs.String("baseline-selection", "", "baseline selection JSON from ci-report baseline for explicit per-project availability")
	expectedCoverage := fs.String(expectedCoverageFlag, "", "expected screenshot coverage JSON for incomplete-capture suppression")
	fs.Parse(args)
	var projects []string
	if strings.TrimSpace(*baselineProjects) != "" {
		projects = strings.Split(*baselineProjects, ",")
		for i := range projects {
			projects[i] = strings.TrimSpace(projects[i])
		}
	}
	var expected []visualdiff.ExpectedScenario
	if strings.TrimSpace(*expectedCoverage) != "" {
		scenarios, err := screenshotreport.LoadExpectedCoverage(*expectedCoverage)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		for _, scenario := range scenarios {
			expected = append(expected, visualdiff.ExpectedScenario{
				Platform: scenario.Platform, App: scenario.App, Device: scenario.Device,
				State: scenario.State, Outcome: scenario.Outcome,
			})
		}
	}
	var baselineStatus, baselineReason string
	var baselineStates []visualdiff.BaselineProjectState
	if strings.TrimSpace(*baselineSelection) != "" {
		selection, err := screenshotreport.LoadBaselineSelection(*baselineSelection)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		baselineStatus = selection.Status
		baselineReason = selection.Reason
		for _, project := range selection.Projects {
			baselineStates = append(baselineStates, visualdiff.BaselineProjectState{
				App: project.App, Status: project.Status, Reason: project.Reason,
			})
		}
		if *baselineLabel == "" {
			*baselineLabel = selection.Label
		}
	}
	err := visualdiff.Compare(visualdiff.CompareOptions{
		Current:               *current,
		Baseline:              *baseline,
		Output:                *output,
		Results:               *results,
		BaselineLabel:         *baselineLabel,
		BaselineProjects:      projects,
		BaselineStatus:        baselineStatus,
		BaselineReason:        baselineReason,
		BaselineProjectStates: baselineStates,
		ExpectedCoverage:      expected,
		Out:                   os.Stdout,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func runBaseline(args []string) {
	fs := flag.NewFlagSet("baseline", flag.ExitOnError)
	workflowsFlag := fs.String("workflows", "", "comma-separated workflow file names")
	token := fs.String("token", "", "GitHub token (or set GH_TOKEN/GITHUB_TOKEN)")
	branch := fs.String("branch", "main", "branch to query")
	artifactName := fs.String("artifact-name", "web-screenshots", "artifact name to download")
	destination := fs.String("destination", "", "destination directory for baseline")
	repository := fs.String("repository", "", "owner/repo")
	excludeRunID := fs.Int64("exclude-run-id", 0, "run id to skip (current run)")
	sourceRunID := fs.Int64("source-run-id", 0, "source workflow run id being reported (newer baseline runs are excluded)")
	sourceCreatedAt := fs.String("source-created-at", "", "source workflow run creation timestamp (RFC3339) used to exclude newer baseline runs")
	maxRuns := fs.Int("max-runs", 30, "max runs per workflow to inspect")
	current := fs.String("current", "", "current screenshots dir used to scope compatible per-project baseline selection")
	projectsFlag := fs.String("projects", "", "comma-separated project/app identities for compatible baseline selection")
	expectedCoveragePath := fs.String(expectedCoverageFlag, "", "expected screenshot coverage JSON used to validate historical baseline completeness")
	output := fs.String("output", "", "write selection JSON to path")
	fs.Parse(args)

	if *workflowsFlag == "" {
		fmt.Fprintln(os.Stderr, "baseline requires --workflows")
		os.Exit(2)
	}
	if *destination == "" {
		fmt.Fprintln(os.Stderr, "baseline requires --destination")
		os.Exit(2)
	}
	if *repository == "" {
		fmt.Fprintln(os.Stderr, "baseline requires --repository")
		os.Exit(2)
	}
	if *token != "" {
		os.Setenv("GH_TOKEN", *token)
	}

	workflows := strings.Split(*workflowsFlag, ",")
	for i := range workflows {
		workflows[i] = strings.TrimSpace(workflows[i])
	}
	var projects []string
	if strings.TrimSpace(*projectsFlag) != "" {
		projects = strings.Split(*projectsFlag, ",")
		for i := range projects {
			projects[i] = strings.TrimSpace(projects[i])
		}
	} else if *current != "" {
		projects = []string{}
	}
	var expected []screenshotreport.ExpectedScenario
	if strings.TrimSpace(*expectedCoveragePath) != "" {
		loaded, err := screenshotreport.LoadExpectedCoverage(*expectedCoveragePath)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		expected = loaded
	}

	sel, err := screenshotreport.SelectBaseline(context.Background(), screenshotreport.BaselineOptions{
		Workflows:       workflows,
		Branch:          *branch,
		ArtifactName:    *artifactName,
		Destination:     *destination,
		Repository:      *repository,
		ExcludeRunID:    *excludeRunID,
		SourceRunID:     *sourceRunID,
		SourceCreatedAt: *sourceCreatedAt,
		MaxRuns:         *maxRuns,
		Current:         *current,
		Projects:        projects,
		Expected:        expected,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if *output != "" {
		if err := screenshotreport.WriteBaselineSelection(*output, sel); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	fmt.Printf("baseline: %s (%s)\n", sel.Status, sel.Label)
}

func runSnapshot(args []string) {
	fs := flag.NewFlagSet("snapshot", flag.ExitOnError)
	repository := fs.String("repository", "", repositoryFlagUsage)
	currentRunID := fs.Int64("current-run-id", 0, "current report workflow run id to exclude")
	runID := fs.Int64("run-id", 0, "explicit trusted snapshot run id (skip bounded discovery)")
	artifactName := fs.String("artifact-name", "", "trusted snapshot artifact name")
	workflowPath := fs.String("workflow-path", "", "caller workflow path (.github/workflows/...)")
	branch := fs.String("branch", "main", "trusted branch")
	publicationJob := fs.String("publication-job", snapshot.DefaultPublicationJob, "publication job name (exact or reusable-workflow suffix)")
	maxPages := fs.Int("max-pages", snapshot.DefaultMaxLookback, "maximum workflow run pages to inspect")
	verifySelection := fs.String("verify-selection", "", "revalidate an exact previously verified selection JSON before download")
	output := fs.String("output", "", "write selection JSON to path")
	fs.Parse(args)
	if *repository == "" || *artifactName == "" || *workflowPath == "" {
		fmt.Fprintln(os.Stderr, "snapshot requires --repository, --artifact-name and --workflow-path")
		os.Exit(2)
	}
	options := snapshot.Options{
		Repository:     *repository,
		CurrentRunID:   *currentRunID,
		RunID:          *runID,
		ArtifactName:   *artifactName,
		WorkflowPath:   *workflowPath,
		Branch:         *branch,
		PublicationJob: *publicationJob,
		MaxPages:       *maxPages,
	}
	var selection snapshot.Selection
	var err error
	if strings.TrimSpace(*verifySelection) != "" {
		if *runID > 0 {
			fmt.Fprintln(os.Stderr, "snapshot --verify-selection cannot be combined with --run-id")
			os.Exit(2)
		}
		data, readErr := os.ReadFile(*verifySelection)
		if readErr != nil {
			fmt.Fprintln(os.Stderr, readErr)
			os.Exit(1)
		}
		var expected snapshot.Selection
		if err = json.Unmarshal(data, &expected); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		selection, err = snapshot.Verify(context.Background(), options, expected)
	} else {
		selection, err = snapshot.Resolve(context.Background(), options)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if *output != "" {
		data, err := json.MarshalIndent(selection, "", "  ")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		data = append(data, '\n')
		if err := os.WriteFile(*output, data, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	} else {
		data, _ := json.Marshal(selection)
		fmt.Println(string(data))
	}
	fmt.Printf("snapshot: %s (%s)\n", selection.Status, selection.Reason)
}

func loadReportConfig(path string) *reporting.Config {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	config, err := reporting.LoadConfig(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	return &config
}

func runCollect(args []string) {
	fs := flag.NewFlagSet("collect", flag.ExitOnError)
	repository := fs.String("repository", os.Getenv("GITHUB_REPOSITORY"), repositoryFlagUsage)
	runID := fs.Int64("run-id", 0, "source workflow run id")
	runAttempt := fs.Int("run-attempt", 0, "source workflow run attempt (defaults to latest attempt)")
	outputDir := fs.String("output-dir", "evidence", "evidence output directory")
	configPath := fs.String("config", "", "reporting config JSON file")
	event := fs.String("event", "", "source run event override (validated against run metadata)")
	ref := fs.String("ref", "", "source run branch override (validated against run metadata)")
	headSHA := fs.String("head-sha", "", "source commit SHA override (validated against run metadata)")
	baseRef := fs.String("base-ref", "", "base branch override")
	baseSHA := fs.String("base-sha", "", "base commit SHA override")
	pullRequest := fs.Int("pull-request", 0, "pull request number override")
	runURL := fs.String("run-url", "", "source run URL override")
	conclusion := fs.String("conclusion", "", "source run conclusion override")
	workflow := fs.String("workflow", "", "source workflow name override")
	lane := fs.String("lane", "", "reporting lane")
	releaseTag := fs.String("release-tag", "", "release tag for released lane")
	fs.Parse(args)
	config := loadReportConfig(*configPath)
	var pr *int
	if *pullRequest != 0 {
		value := *pullRequest
		pr = &value
	}
	result, err := reporting.Collect(context.Background(), reporting.CollectOptions{
		Repository: *repository,
		RunID:      *runID,
		RunAttempt: *runAttempt,
		OutputDir:  *outputDir,
		Config:     config,
		Context: reporting.Context{
			Event: *event, Ref: *ref, HeadSHA: *headSHA,
			BaseRef: *baseRef, BaseSHA: *baseSHA, PullRequest: pr,
			RunURL: *runURL, Conclusion: *conclusion, Workflow: *workflow,
			Lane: *lane, ReleaseTag: *releaseTag,
		},
		Out: os.Stdout,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("collected run #%d attempt %d into %s\n", result.Run.ID, result.Run.Attempt, *outputDir)
}

func runDashboard(args []string) {
	fs := flag.NewFlagSet("dashboard", flag.ExitOnError)
	evidence := fs.String("evidence", "evidence", "evidence directory")
	manifestPath := fs.String("manifest", "", "screenshot manifest.json")
	output := fs.String("output", "dashboard.json", "dashboard.json output path")
	configPath := fs.String("config", "", "reporting config JSON file")
	extensionPath := fs.String("extension", "", "extra dashboard JSON object file")
	repository := fs.String("repository", os.Getenv("GITHUB_REPOSITORY"), repositoryFlagUsage)
	lane := fs.String("lane", "source", "reporting lane")
	releaseTag := fs.String("release-tag", "", "verified release tag for released lane")
	generatedAt := fs.String("generated-at", "", "RFC3339 generation timestamp (defaults to now)")
	fs.Parse(args)
	var timestamp time.Time
	if strings.TrimSpace(*generatedAt) != "" {
		parsed, err := time.Parse(time.RFC3339, *generatedAt)
		if err != nil {
			fmt.Fprintf(os.Stderr, "invalid --generated-at: %v\n", err)
			os.Exit(1)
		}
		timestamp = parsed
	}
	var extension map[string]any
	if *extensionPath != "" {
		data, err := os.ReadFile(*extensionPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := json.Unmarshal(data, &extension); err != nil {
			fmt.Fprintf(os.Stderr, "invalid --extension: %v\n", err)
			os.Exit(1)
		}
		if extension == nil {
			fmt.Fprintln(os.Stderr, "invalid --extension: expected a JSON object")
			os.Exit(1)
		}
	}
	config := loadReportConfig(*configPath)
	report, err := reporting.GenerateDashboard(reporting.DashboardOptions{
		EvidenceDir:  *evidence,
		ManifestPath: *manifestPath,
		OutputPath:   *output,
		Repository:   *repository,
		Lane:         *lane,
		ReleaseTag:   *releaseTag,
		GeneratedAt:  timestamp,
		Config:       config,
		Extension:    extension,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("dashboard: %s (status=%s reportingStatus=%s)\n", *output, report.Status, report.ReportingStatus)
}

func runVisual(args []string) {
	fs := flag.NewFlagSet("visual", flag.ExitOnError)
	baselineSelection := fs.String("baseline-selection", "", "baseline selection JSON from ci-report baseline")
	expectedCoverage := fs.String(expectedCoverageFlag, "", "expected coverage JSON")
	screenshots := fs.String("screenshots", "", "captured screenshot directory")
	contextPath := fs.String("context", "", "workflow context JSON")
	jobsPath := fs.String("jobs", "", "jobs evidence JSON")
	captureJob := fs.String("capture-job", "e2e", "screenshot capture job name")
	captureResult := fs.String("capture-result", "", "capture job result (success/failure/skipped/cancelled)")
	compareResult := fs.String("compare-result", "", "comparison command result (success/failure/skipped)")
	scope := fs.String("scope", "full", "visual capture scope (full or affected)")
	metadataOutput := fs.String("metadata-output", "", "generic report metadata output path")
	evidenceOutput := fs.String("evidence-output", "", "visual evidence JSON output path")
	fs.Parse(args)
	evidence, _, err := reporting.GenerateVisualMetadata(reporting.VisualOptions{
		BaselineSelectionPath: *baselineSelection,
		ExpectedCoveragePath:  *expectedCoverage,
		ScreenshotsDir:        *screenshots,
		ContextPath:           *contextPath,
		JobsPath:              *jobsPath,
		CaptureJob:            *captureJob,
		CaptureResult:         *captureResult,
		CompareResult:         *compareResult,
		Scope:                 *scope,
		MetadataOutputPath:    *metadataOutput,
		EvidenceOutputPath:    *evidenceOutput,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("visual: status=%s baseline=%s capture=%s comparison=%s\n", evidence.Status, evidence.Baseline.Status, evidence.Capture.Status, evidence.Comparison.Status)
}
