package dogfood

import (
	"io"

	"github.com/peterjokumsen/ci-reporting/internal/visualdiff"
)

// CompareOptions configures repository consumer-side screenshot comparison.
// The comparison implementation lives in the generic visualdiff package; this
// wrapper keeps released-lane orchestration on the repository tooling rather
// than requiring unreleased CLI subcommands.
type CompareOptions struct {
	Current       string
	Baseline      string
	Output        string
	Results       string
	BaselineLabel string
	Out           io.Writer
}

func RunCompare(opts CompareOptions) error {
	return visualdiff.Compare(visualdiff.CompareOptions{
		Current:       opts.Current,
		Baseline:      opts.Baseline,
		Output:        opts.Output,
		Results:       opts.Results,
		BaselineLabel: opts.BaselineLabel,
		Out:           opts.Out,
	})
}
