package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/peterjokumsen/ci-reporting/internal/screenshotreport"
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
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "Usage: ci-report build|assemble|baseline [options]")
}

func runBuild(args []string) {
	fs := flag.NewFlagSet("build", flag.ExitOnError)
	current := fs.String("current", "dist/.playwright/screenshots", "current screenshots dir")
	diffDir := fs.String("diff-dir", "", "visual diff dir")
	results := fs.String("results", "", "visual diff results json")
	appDir := fs.String("app-dir", "", "report viewer app dir")
	output := fs.String("output", "dist/ci-report/report", "report output dir")
	baselineLabel := fs.String("baseline-label", "", "baseline label")
	fs.Parse(args)
	_, err := screenshotreport.BuildWebReport(screenshotreport.BuildOptions{
		Current:       *current,
		DiffDir:       *diffDir,
		Results:       *results,
		AppDir:        *appDir,
		Output:        *output,
		BaselineLabel: *baselineLabel,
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
	kind := fs.String("kind", "pr", "report kind")
	fs.Parse(args)
	err := screenshotreport.AssembleSite(screenshotreport.AssembleOptions{
		Report: *report,
		Output: *output,
		Kind:   *kind,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func runBaseline(args []string) {
	fs := flag.NewFlagSet("baseline", flag.ExitOnError)
	fs.Parse(args)
	fmt.Fprintln(os.Stderr, "baseline requires --workflows and GitHub token; see docs")
	os.Exit(2)
	_ = context.Background()
}
