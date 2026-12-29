// Command ci-dogfood generates repository-specific dogfooding reports for
// peterjokumsen/ci-reporting. It is intentionally separate from the generic
// ci-report CLI and its public report contracts.
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/peterjokumsen/ci-reporting/internal/dogfood"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "dashboard":
		runDashboard(os.Args[2:])
	case "visual":
		runVisual(os.Args[2:])
	case "compare":
		runCompare(os.Args[2:])
	case "version", "--version", "-version":
		fmt.Println("ci-dogfood dev")
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "Usage: ci-dogfood dashboard|visual|compare [options]")
}

func runDashboard(args []string) {
	fs := flag.NewFlagSet("dashboard", flag.ExitOnError)
	evidence := fs.String("evidence", "", "evidence directory")
	manifestPath := fs.String("manifest", "", "screenshot manifest.json")
	output := fs.String("output", "dashboard.json", "dashboard.json output path")
	repository := fs.String("repository", os.Getenv("GITHUB_REPOSITORY"), "GitHub repository owner/name")
	lane := fs.String("lane", "source", "reporting lane (source or released)")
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
	report, err := dogfood.GenerateDashboard(dogfood.DashboardOptions{
		EvidenceDir:  *evidence,
		ManifestPath: *manifestPath,
		OutputPath:   *output,
		Repository:   *repository,
		Lane:         *lane,
		ReleaseTag:   *releaseTag,
		GeneratedAt:  timestamp,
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
	expectedCoverage := fs.String("expected-coverage", "", "expected coverage JSON")
	screenshots := fs.String("screenshots", "", "captured screenshot directory")
	contextPath := fs.String("context", "", "workflow context JSON")
	jobsPath := fs.String("jobs", "", "jobs evidence JSON")
	captureResult := fs.String("capture-result", "", "capture job result (success/failure/skipped/cancelled)")
	compareResult := fs.String("compare-result", "", "comparison command result (success/failure/skipped)")
	scope := fs.String("scope", "full", "visual capture scope (full or affected)")
	metadataOutput := fs.String("metadata-output", "", "generic report metadata output path")
	evidenceOutput := fs.String("evidence-output", "", "visual evidence JSON output path")
	fs.Parse(args)
	evidence, _, err := dogfood.GenerateVisualMetadata(dogfood.VisualOptions{
		BaselineSelectionPath: *baselineSelection,
		ExpectedCoveragePath:  *expectedCoverage,
		ScreenshotsDir:        *screenshots,
		ContextPath:           *contextPath,
		JobsPath:              *jobsPath,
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

func runCompare(args []string) {
	fs := flag.NewFlagSet("compare", flag.ExitOnError)
	current := fs.String("current", "dist/.playwright/screenshots", "current screenshots dir")
	baseline := fs.String("baseline", "", "baseline screenshots dir")
	output := fs.String("output", "dist/.playwright/visual-diff", "visual diff output dir")
	results := fs.String("results", "", "visual diff results JSON output path")
	baselineLabel := fs.String("baseline-label", "", "baseline label")
	fs.Parse(args)
	err := dogfood.RunCompare(dogfood.CompareOptions{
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
