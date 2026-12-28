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
	case "version", "--version", "-version":
		fmt.Println("ci-dogfood dev")
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "Usage: ci-dogfood dashboard [options]")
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
