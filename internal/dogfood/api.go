package dogfood

import (
	"time"

	"github.com/peterjokumsen/ci-reporting/internal/reporting"
	"github.com/peterjokumsen/ci-reporting/internal/screenshotreport"
)

// DashboardOptions preserves the ci-dogfood dashboard command interface.
type DashboardOptions struct {
	EvidenceDir  string
	ManifestPath string
	OutputPath   string
	Repository   string
	Lane         string
	ReleaseTag   string
	GeneratedAt  time.Time
}

// GenerateDashboard generates the repository-configured dashboard.
func GenerateDashboard(opts DashboardOptions) (reporting.DashboardReport, error) {
	config := Config()
	return reporting.GenerateDashboard(reporting.DashboardOptions{
		EvidenceDir:  opts.EvidenceDir,
		ManifestPath: opts.ManifestPath,
		OutputPath:   opts.OutputPath,
		Repository:   opts.Repository,
		Lane:         opts.Lane,
		ReleaseTag:   opts.ReleaseTag,
		GeneratedAt:  opts.GeneratedAt,
		Config:       &config,
	})
}

// VisualOptions preserves the ci-dogfood visual command interface.
type VisualOptions = reporting.VisualOptions

// GenerateVisualMetadata derives repository-configured visual metadata.
func GenerateVisualMetadata(opts VisualOptions) (reporting.VisualEvidence, screenshotreport.ReportMetadata, error) {
	if opts.CaptureJob == "" {
		opts.CaptureJob = "e2e"
	}
	return reporting.GenerateVisualMetadata(opts)
}
