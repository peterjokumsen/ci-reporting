package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/peterjokumsen/ci-reporting/internal/screenshotreport"
	"github.com/peterjokumsen/ci-reporting/internal/version"
	"github.com/peterjokumsen/ci-reporting/internal/visualdiff"
)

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
	case "version", "--version", "-version":
		runVersion(os.Stdout)
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "Usage: ci-report build|assemble|baseline|compare|version [options]")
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
	expectedCoverage := fs.String("expected-coverage", "", "expected coverage scenarios JSON file")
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
		Site:      *site,
		Report:    *report,
		Output:    *output,
		Kind:      *kind,
		PRNumber:  *prNumber,
		MaxPRs:    *maxPRs,
		UpdatedAt: updated,
		RunURL:    *runURL,
		Out:       os.Stdout,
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
	fs.Parse(args)
	err := visualdiff.Compare(visualdiff.CompareOptions{
		Current:       *current,
		Baseline:      *baseline,
		Output:        *output,
		Results:       *results,
		BaselineLabel: *baselineLabel,
		Out:           os.Stdout,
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
	maxRuns := fs.Int("max-runs", 30, "max runs per workflow to inspect")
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

	sel, err := screenshotreport.SelectBaseline(context.Background(), screenshotreport.BaselineOptions{
		Workflows:    workflows,
		Branch:       *branch,
		ArtifactName: *artifactName,
		Destination:  *destination,
		Repository:   *repository,
		ExcludeRunID: *excludeRunID,
		MaxRuns:      *maxRuns,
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
