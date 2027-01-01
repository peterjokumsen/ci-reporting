package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/peterjokumsen/ci-reporting/internal/citest"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "run":
		err = runShard(os.Args[2:])
	case "merge":
		err = mergeShards(os.Args[2:])
	case "prepare-packaging":
		err = preparePackaging(os.Args[2:])
	case "validate-partition":
		err = validatePartition(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "Usage: ci-test run|merge|prepare-packaging|validate-partition [options]")
}

func runShard(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	opts := citest.RunOptions{}
	fs.StringVar(&opts.Lane, "lane", "", "Go test lane")
	fs.StringVar(&opts.Shard, "shard", "", "Lane shard")
	fs.StringVar(&opts.RepoRoot, "repo-root", ".", "Repository root")
	fs.StringVar(&opts.OutputDir, "output-dir", "", "Shard output directory")
	fs.StringVar(&opts.HeadSHA, "head-sha", os.Getenv("GITHUB_SHA"), "Exact tested commit SHA")
	fs.StringVar(&opts.RunID, "run-id", os.Getenv("GITHUB_RUN_ID"), "GitHub run id")
	fs.StringVar(&opts.RunAttempt, "run-attempt", os.Getenv("GITHUB_RUN_ATTEMPT"), "GitHub run attempt")
	fs.StringVar(&opts.GoCommand, "go", "go", "Go command")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return citest.RunShard(opts)
}

func mergeShards(args []string) error {
	fs := flag.NewFlagSet("merge", flag.ContinueOnError)
	opts := citest.MergeOptions{}
	fs.StringVar(&opts.InputDir, "input-dir", "", "Downloaded shard artifact directory")
	fs.StringVar(&opts.CoveragePath, "coverage", "", "Merged coverage profile output")
	fs.StringVar(&opts.JSONPath, "json", "", "Merged go test JSON output")
	fs.StringVar(&opts.HeadSHA, "expected-sha", os.Getenv("GITHUB_SHA"), "Expected tested commit SHA")
	fs.StringVar(&opts.RunID, "expected-run-id", os.Getenv("GITHUB_RUN_ID"), "Expected GitHub run id")
	fs.StringVar(&opts.RunAttempt, "expected-run-attempt", os.Getenv("GITHUB_RUN_ATTEMPT"), "Expected GitHub run attempt")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return citest.MergeShards(opts)
}

func preparePackaging(args []string) error {
	fs := flag.NewFlagSet("prepare-packaging", flag.ContinueOnError)
	opts := citest.PreparePackagingOptions{}
	fs.StringVar(&opts.InputDir, "input-dir", "", "Downloaded packaging artifact directory")
	fs.StringVar(&opts.OutputDir, "output-dir", "", "Verified prebuilt packaging output directory")
	fs.StringVar(&opts.Tag, "tag", "v0.0.0-rehearsal", "Packaging rehearsal tag")
	fs.StringVar(&opts.HeadSHA, "expected-sha", os.Getenv("GITHUB_SHA"), "Expected tested commit SHA")
	fs.StringVar(&opts.RunID, "expected-run-id", os.Getenv("GITHUB_RUN_ID"), "Expected GitHub run id")
	fs.StringVar(&opts.RunAttempt, "expected-run-attempt", os.Getenv("GITHUB_RUN_ATTEMPT"), "Expected GitHub run attempt")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return citest.PreparePackagingInputs(opts)
}

func validatePartition(args []string) error {
	fs := flag.NewFlagSet("validate-partition", flag.ContinueOnError)
	root := fs.String("repo-root", ".", "Repository root")
	if err := fs.Parse(args); err != nil {
		return err
	}
	partition, err := citest.LoadPartition()
	if err != nil {
		return err
	}
	return partition.ValidateSource(*root)
}
