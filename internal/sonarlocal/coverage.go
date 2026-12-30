package sonarlocal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ScriptCoveragePreparer runs the shared CI coverage scripts and validates
// fresh nonempty reports before any scanner submission.
type ScriptCoveragePreparer struct{}

// Prepare generates Go and Angular coverage using the repository scripts.
func (ScriptCoveragePreparer) Prepare(ctx context.Context, repoRoot string, config Config) (CoverageEvidence, error) {
	type target struct {
		language string
		config   CoverageTarget
		validate func([]byte) error
	}
	targets := []target{
		{language: "go", config: config.Coverage.Go, validate: ParseGoCoverage},
		{language: "javascript", config: config.Coverage.Web, validate: ParseLCOV},
	}
	reports := make([]CoverageReport, 0, len(targets))
	var errs []error
	for _, item := range targets {
		report := CoverageReport{
			Language: item.language,
			Path:     item.config.ReportPath,
			Status:   CoverageStatusMissing,
		}
		absoluteReport := filepath.Join(repoRoot, filepath.FromSlash(item.config.ReportPath))
		if err := os.MkdirAll(filepath.Dir(absoluteReport), 0o755); err != nil {
			report.Status = CoverageStatusInvalid
			errs = append(errs, fmt.Errorf("%s coverage output directory: %w", item.language, err))
			reports = append(reports, report)
			continue
		}
		if err := os.Remove(absoluteReport); err != nil && !os.IsNotExist(err) {
			report.Status = CoverageStatusInvalid
			errs = append(errs, fmt.Errorf("%s coverage stale output removal: %w", item.language, err))
			reports = append(reports, report)
			continue
		}
		script := filepath.Join(repoRoot, filepath.FromSlash(item.config.Script))
		if _, err := os.Stat(script); err != nil {
			errs = append(errs, fmt.Errorf("%s coverage script %s unavailable: %w", item.language, item.config.Script, err))
			reports = append(reports, report)
			continue
		}
		bashPath, resolveErr := resolveCommand("bash")
		if resolveErr != nil {
			errs = append(errs, fmt.Errorf("%s coverage shell unavailable: %w", item.language, resolveErr))
			reports = append(reports, report)
			continue
		}
		start := time.Now()
		cmd := exec.CommandContext(ctx, bashPath, script, absoluteReport)
		cmd.Dir = repoRoot
		output, err := cmd.CombinedOutput()
		if err != nil {
			report.Status = CoverageStatusMissing
			errs = append(errs, fmt.Errorf("%s coverage preparation failed: %w: %s", item.language, err, tailString(string(output), 4000)))
			reports = append(reports, report)
			continue
		}
		info, statErr := os.Stat(absoluteReport)
		if statErr != nil || !info.Mode().IsRegular() {
			report.Status = CoverageStatusMissing
			errs = append(errs, fmt.Errorf("%s coverage report was not produced: %s", item.language, item.config.ReportPath))
			reports = append(reports, report)
			continue
		}
		report.Bytes = info.Size()
		if info.Size() == 0 {
			report.Status = CoverageStatusInvalid
			errs = append(errs, fmt.Errorf("%s coverage report is empty: %s", item.language, item.config.ReportPath))
			reports = append(reports, report)
			continue
		}
		if info.ModTime().Before(start) {
			report.Status = CoverageStatusStale
			errs = append(errs, fmt.Errorf("%s coverage report is stale: %s", item.language, item.config.ReportPath))
			reports = append(reports, report)
			continue
		}
		data, readErr := os.ReadFile(absoluteReport)
		if readErr != nil {
			report.Status = CoverageStatusInvalid
			errs = append(errs, fmt.Errorf("read %s coverage report: %w", item.language, readErr))
			reports = append(reports, report)
			continue
		}
		if validateErr := item.validate(data); validateErr != nil {
			report.Status = CoverageStatusInvalid
			errs = append(errs, fmt.Errorf("%s coverage report invalid: %w", item.language, validateErr))
			reports = append(reports, report)
			continue
		}
		report.Status = CoverageStatusAvailable
		report.Bytes = int64(len(data))
		report.SHA256 = DigestData(data)
		reports = append(reports, report)
	}
	return CoverageEvidence{Reports: reports}, errors.Join(errs...)
}

func tailString(value string, limit int) string {
	value = strings.TrimSpace(value)
	if limit <= 0 || len(value) <= limit {
		return value
	}
	return value[len(value)-limit:]
}
