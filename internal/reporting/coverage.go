package reporting

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
)

func (builder *dashboardBuilder) buildCoverage() Coverage {
	adapters := builder.config.Coverage
	if len(adapters) == 0 {
		reason := "No coverage adapters configured."
		return Coverage{Status: "not-applicable", Reason: &reason, Groups: []CoverageGroup{}}
	}
	groups := make([]CoverageGroup, 0, len(adapters))
	for _, adapter := range adapters {
		groups = append(groups, builder.coverageGroup(adapter))
	}
	available := 0
	for _, group := range groups {
		if group.Status == "available" {
			available++
		}
	}
	coverage := Coverage{Status: "unavailable", Reason: stringPtr("no coverage evidence available"), Groups: groups}
	switch {
	case available == len(groups):
		coverage.Status = "available"
		coverage.Reason = nil
	case available > 0:
		coverage.Status = "partial"
		coverage.Reason = stringPtr("one or more coverage groups are unavailable")
	}
	return coverage
}

func (builder *dashboardBuilder) coverageGroup(adapter CoverageAdapter) CoverageGroup {
	group := CoverageGroup{
		ID: adapter.ID, Label: adapter.Label, Status: "unavailable",
		Source: adapter.Source, Reports: []CoverageReport{},
	}
	var counts coverageCounts
	var err error
	switch adapter.Adapter {
	case AdapterGoCoverProfile:
		parsed, parseErr := parseGoCoverage(builder.evidence.file(adapter.Path))
		err = parseErr
		counts = coverageCounts{covered: parsed.covered, total: parsed.total}
	case AdapterLCOV:
		parsed, parseErr := parseLCOV(builder.evidence.file(adapter.Path))
		err = parseErr
		counts = parsed.asCoverageCounts()
	default:
		err = fmt.Errorf("unsupported coverage adapter %q", adapter.Adapter)
	}
	if err != nil {
		reason := adapter.Label + " coverage parsing failed: " + err.Error()
		group.Reason = &reason
		builder.addDiagnostic("warning", "invalid-"+adapter.DiagnosticKey+"-coverage", reason, stringPtr(adapter.Job), nil)
		return group
	}
	if counts.total == 0 {
		jobStatus, jobReason := builder.jobStatus(adapter.Job)
		reason := adapter.Label + " coverage artifact is unavailable"
		if jobStatus == "skipped" {
			reason = adapter.Job + " job was skipped, so no " + adapter.Label + " coverage was produced"
		} else if jobStatus == "cancelled" {
			reason = adapter.Job + " job was cancelled before " + adapter.Label + " coverage was produced"
		} else if jobReason != nil {
			reason = adapter.Label + " coverage artifact is unavailable: " + *jobReason
		}
		group.Status = coverageStatusForJob(jobStatus)
		group.Reason = &reason
		builder.addDiagnostic("warning", "missing-"+adapter.DiagnosticKey+"-coverage", reason, stringPtr(adapter.Job), nil)
		return group
	}
	totals := coverageTotals(counts.covered, counts.total, counts.branchesCovered, counts.branchesTotal, counts.includeBranches)
	group.Status = "available"
	group.Totals = &totals
	group.Reports = []CoverageReport{{Name: adapter.ReportName, CoverageTotals: totals}}
	return group
}

func coverageStatusForJob(jobStatus string) string {
	switch jobStatus {
	case "skipped":
		return "skipped"
	case "cancelled":
		return "cancelled"
	case "failure":
		return "failed"
	case "unknown":
		return "unknown"
	default:
		return "unavailable"
	}
}

func coverageTotals(covered, total, branchesCovered, branchesTotal int, includeBranches bool) CoverageTotals {
	linePercent := percentage(covered, total)
	totals := CoverageTotals{
		LinePercent:  &linePercent,
		LinesCovered: intPtr(covered),
		LinesTotal:   intPtr(total),
	}
	if includeBranches && branchesTotal > 0 {
		branchPercent := percentage(branchesCovered, branchesTotal)
		totals.BranchPercent = &branchPercent
		totals.BranchesCovered = intPtr(branchesCovered)
		totals.BranchesTotal = intPtr(branchesTotal)
	}
	return totals
}

func percentage(part, total int) float64 {
	if total <= 0 {
		return 0
	}
	return math.Round(float64(part)/float64(total)*10000) / 100
}

type coverageCounts struct {
	covered         int
	total           int
	branchesCovered int
	branchesTotal   int
	includeBranches bool
}

type goCoverageCounts struct {
	covered int
	total   int
}

func parseGoCoverage(path string) (goCoverageCounts, error) {
	file, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return goCoverageCounts{}, nil
		}
		return goCoverageCounts{}, err
	}
	defer file.Close()
	var counts goCoverageCounts
	scanner := bufio.NewScanner(file)
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "mode:") {
			continue
		}
		statements, executed, err := parseGoCoverageEntry(line, lineNumber)
		if err != nil {
			return goCoverageCounts{}, err
		}
		counts.total += statements
		if executed {
			counts.covered += statements
		}
	}
	if err := scanner.Err(); err != nil {
		return goCoverageCounts{}, err
	}
	return counts, nil
}

func parseGoCoverageEntry(line string, lineNumber int) (int, bool, error) {
	parts := strings.Fields(line)
	if len(parts) != 3 {
		return 0, false, fmt.Errorf("line %d: malformed coverage profile entry", lineNumber)
	}
	statements, err := strconv.Atoi(parts[1])
	if err != nil || statements < 0 {
		return 0, false, fmt.Errorf("line %d: invalid statement count", lineNumber)
	}
	count, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || count < 0 {
		return 0, false, fmt.Errorf("line %d: invalid execution count", lineNumber)
	}
	return statements, count > 0, nil
}

type lcovCounts struct {
	linesCovered    int
	linesTotal      int
	branchesCovered int
	branchesTotal   int
}

func parseLCOV(path string) (lcovCounts, error) {
	file, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return lcovCounts{}, nil
		}
		return lcovCounts{}, err
	}
	defer file.Close()
	var counts lcovCounts
	scanner := bufio.NewScanner(file)
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		line := strings.TrimSpace(scanner.Text())
		switch {
		case strings.HasPrefix(line, "LF:"):
			value, err := parseLCOVNumber(line[3:], lineNumber)
			if err != nil {
				return lcovCounts{}, err
			}
			counts.linesTotal += value
		case strings.HasPrefix(line, "LH:"):
			value, err := parseLCOVNumber(line[3:], lineNumber)
			if err != nil {
				return lcovCounts{}, err
			}
			counts.linesCovered += value
		case strings.HasPrefix(line, "BRF:"):
			value, err := parseLCOVNumber(line[4:], lineNumber)
			if err != nil {
				return lcovCounts{}, err
			}
			counts.branchesTotal += value
		case strings.HasPrefix(line, "BRH:"):
			value, err := parseLCOVNumber(line[4:], lineNumber)
			if err != nil {
				return lcovCounts{}, err
			}
			counts.branchesCovered += value
		case strings.HasPrefix(line, "{"):
			// Optional JSON coverage summary is not the LCOV evidence.
			return lcovCounts{}, fmt.Errorf("line %d: expected lcov.info, found JSON", lineNumber)
		}
	}
	if err := scanner.Err(); err != nil {
		return lcovCounts{}, err
	}
	return counts, nil
}

func parseLCOVNumber(value string, line int) (int, error) {
	number, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || number < 0 {
		return 0, fmt.Errorf("line %d: invalid lcov count %q", line, value)
	}
	return number, nil
}

func (counts lcovCounts) asCoverageCounts() coverageCounts {
	return coverageCounts{
		covered: counts.linesCovered, total: counts.linesTotal,
		branchesCovered: counts.branchesCovered, branchesTotal: counts.branchesTotal,
		includeBranches: true,
	}
}
