package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/peterjokumsen/ci-reporting/internal/citest"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		usage()
		return 2
	}
	var err error
	switch args[0] {
	case "run":
		err = runShard(args[1:])
	case "merge":
		err = mergeShards(args[1:])
	case "prepare-packaging":
		err = preparePackaging(args[1:])
	case "select":
		err = selectArtifacts(args[1:])
	case "validate-partition":
		err = validatePartition(args[1:])
	default:
		usage()
		return 2
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

const (
	repoRootFlagName  = "repo-root"
	repoRootFlagUsage = "Repository root"
)

func usage() {
	fmt.Fprintln(os.Stderr, "Usage: ci-test run|merge|prepare-packaging|select|validate-partition [options]")
}

func runShard(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	opts := citest.RunOptions{}
	fs.StringVar(&opts.Lane, "lane", "", "Go test lane")
	fs.StringVar(&opts.Shard, "shard", "", "Lane shard")
	fs.StringVar(&opts.RepoRoot, repoRootFlagName, ".", repoRootFlagUsage)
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
	fs.StringVar(&opts.RepoRoot, repoRootFlagName, ".", repoRootFlagUsage)
	fs.StringVar(&opts.InputDir, "input-dir", "", "Downloaded shard artifact directory")
	fs.StringVar(&opts.SelectionPath, "selection", "", "Authoritative artifact selection manifest")
	fs.StringVar(&opts.CoveragePath, "coverage", "", "Merged coverage profile output")
	fs.StringVar(&opts.JSONPath, "json", "", "Merged go test JSON output")
	fs.StringVar(&opts.ExpectedHeadSHA, "expected-sha", os.Getenv("GITHUB_SHA"), "Expected tested commit SHA")
	fs.StringVar(&opts.ExpectedRunID, "expected-run-id", os.Getenv("GITHUB_RUN_ID"), "Expected GitHub run id")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return citest.MergeShards(opts)
}

func preparePackaging(args []string) error {
	fs := flag.NewFlagSet("prepare-packaging", flag.ContinueOnError)
	opts := citest.PreparePackagingOptions{}
	fs.StringVar(&opts.InputDir, "input-dir", "", "Downloaded packaging artifact directory")
	fs.StringVar(&opts.SelectionPath, "selection", "", "Authoritative artifact selection manifest")
	fs.StringVar(&opts.OutputDir, "output-dir", "", "Verified prebuilt packaging output directory")
	fs.StringVar(&opts.Tag, "tag", "v0.0.0-rehearsal", "Packaging rehearsal tag")
	fs.StringVar(&opts.ExpectedHeadSHA, "expected-sha", os.Getenv("GITHUB_SHA"), "Expected tested commit SHA")
	fs.StringVar(&opts.ExpectedRunID, "expected-run-id", os.Getenv("GITHUB_RUN_ID"), "Expected GitHub run id")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return citest.PreparePackagingInputs(opts)
}

func selectArtifacts(args []string) error {
	fs := flag.NewFlagSet("select", flag.ContinueOnError)
	opts := citest.SelectOptions{}
	fs.StringVar(&opts.Mode, "mode", "", "Selection mode (shards or packaging)")
	fs.StringVar(&opts.Repo, "repo", os.Getenv("GITHUB_REPOSITORY"), "GitHub repository owner/name")
	fs.StringVar(&opts.RepoRoot, repoRootFlagName, ".", repoRootFlagUsage)
	fs.StringVar(&opts.RunID, "run-id", os.Getenv("GITHUB_RUN_ID"), "GitHub run id")
	fs.StringVar(&opts.RunAttempt, "run-attempt", os.Getenv("GITHUB_RUN_ATTEMPT"), "GitHub run attempt")
	fs.StringVar(&opts.HeadSHA, "head-sha", os.Getenv("GITHUB_SHA"), "Exact tested commit SHA")
	fs.StringVar(&opts.OutputPath, "output", "", "Selection manifest output path")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	ids, err := citest.SelectArtifacts(ctx, opts, citest.DefaultGHAPIRunner(ctx))
	if err != nil {
		return err
	}
	fmt.Println(ids)
	return nil
}

func validatePartition(args []string) error {
	fs := flag.NewFlagSet("validate-partition", flag.ContinueOnError)
	root := fs.String(repoRootFlagName, ".", repoRootFlagUsage)
	if err := fs.Parse(args); err != nil {
		return err
	}
	plan, err := citest.LoadPlan(*root)
	if err != nil {
		return err
	}
	return plan.ValidateSource(*root)
}
