package main

import (
	"context"
	"os"

	"github.com/peterjokumsen/ci-reporting/internal/release"
)

func run(args []string) int {
	return release.RunCLI(context.Background(), args, os.Stdout, os.Stderr, os.Getenv)
}

func main() {
	os.Exit(run(os.Args[1:]))
}
