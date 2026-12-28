package dogfood

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
)

func (builder *dashboardBuilder) buildCoverage() Coverage {
	groups := []CoverageGroup{
		builder.goCoverage(),
		builder.webCoverage(),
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

func (builder *dashboardBuilder) goCoverage() CoverageGroup {
	group := CoverageGroup{ID: "go", Label: "Go", Status: "unavailable", Source: "go-coverage/coverage.out", Reports: []CoverageReport{}}
	counts, err := parseGoCoverage(builder.evidence.file("coverage.out"))
	if err != nil {
		reason := "Go coverage parsing failed: " + err.Error()
		group.Reason = &reason
		builder.addDiagnostic("warning", "invalid-go-coverage", reason, stringPtr("build"), nil)
		return group
	}
	if counts.total == 0 {
		jobStatus, jobReason := builder.jobStatus("build")
		reason := "Go coverage artifact is unavailable"
		if jobStatus == "skipped" {
			reason = "build job was skipped, so no Go coverage was produced"
		} else if jobStatus == "cancelled" {
			reason = "build job was cancelled before Go coverage was produced"
		} else if jobReason != nil {
			reason = "Go coverage artifact is unavailable: " + *jobReason
		}
		group.Status = coverageStatusForJob(jobStatus)
		group.Reason = &reason
		builder.addDiagnostic("warning", "missing-go-coverage", reason, stringPtr("build"), nil)
		return group
	}
	totals := coverageTotals(counts.covered, counts.total, 0, 0, false)
	group.Status = "available"
	group.Totals = &totals
	group.Reports = []CoverageReport{{Name: "go test ./...", CoverageTotals: totals}}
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

func (builder *dashboardBuilder) webCoverage() CoverageGroup {
	group := CoverageGroup{ID: "web", Label: "Angular viewer", Status: "unavailable", Source: "web-coverage/lcov.info", Reports: []CoverageReport{}}
	counts, err := parseLCOV(builder.evidence.file("lcov.info"))
	if err != nil {
		reason := "Web coverage parsing failed: " + err.Error()
		group.Reason = &reason
		builder.addDiagnostic("warning", "invalid-web-coverage", reason, stringPtr("web"), nil)
		return group
	}
	if counts.linesTotal == 0 {
		jobStatus, jobReason := builder.jobStatus("web")
		reason := "Web coverage artifact is unavailable"
		if jobStatus == "skipped" {
			reason = "web job was skipped, so no web coverage was produced"
		} else if jobStatus == "cancelled" {
			reason = "web job was cancelled before web coverage was produced"
		} else if jobReason != nil {
			reason = "Web coverage artifact is unavailable: " + *jobReason
		}
		group.Status = coverageStatusForJob(jobStatus)
		group.Reason = &reason
		builder.addDiagnostic("warning", "missing-web-coverage", reason, stringPtr("web"), nil)
		return group
	}
	totals := coverageTotals(counts.linesCovered, counts.linesTotal, counts.branchesCovered, counts.branchesTotal, true)
	group.Status = "available"
	group.Totals = &totals
	group.Reports = []CoverageReport{{Name: "Angular unit tests", CoverageTotals: totals}}
	return group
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
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "mode:") {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) != 3 {
			return goCoverageCounts{}, fmt.Errorf("line %d: malformed coverage profile entry", lineNumber)
		}
		statements, err := strconv.Atoi(parts[1])
		if err != nil || statements < 0 {
			return goCoverageCounts{}, fmt.Errorf("line %d: invalid statement count", lineNumber)
		}
		count, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil || count < 0 {
			return goCoverageCounts{}, fmt.Errorf("line %d: invalid execution count", lineNumber)
		}
		counts.total += statements
		if count > 0 {
			counts.covered += statements
		}
	}
	if err := scanner.Err(); err != nil {
		return goCoverageCounts{}, err
	}
	return counts, nil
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

type sonarGateDocument struct {
	ProjectStatus struct {
		Status string `json:"status"`
	} `json:"projectStatus"`
}

type sonarAnalysesDocument struct {
	Analyses []struct {
		Key string `json:"key"`
	} `json:"analyses"`
}

func (builder *dashboardBuilder) buildSonar() Sonar {
	sonar := Sonar{Status: "unavailable", Reason: stringPtr("SonarCloud evidence is unavailable"), ProjectKey: "peterjokumsen_ci-reporting"}
	var gate sonarGateDocument
	gateFound, gateErr := readOptionalJSON(builder.evidence.file("sonar-gate.json"), &gate)
	var analyses sonarAnalysesDocument
	analysisFound, analysisErr := readOptionalJSON(builder.evidence.file("sonar-analyses.json"), &analyses)
	if gateErr != nil || analysisErr != nil {
		reason := "SonarCloud API evidence could not be parsed"
		sonar.Reason = &reason
		builder.addDiagnostic("warning", "invalid-sonar-evidence", reason, stringPtr("sonar"), nil)
		return sonar
	}
	if !gateFound || !analysisFound || strings.TrimSpace(gate.ProjectStatus.Status) == "" || len(analyses.Analyses) == 0 || strings.TrimSpace(analyses.Analyses[0].Key) == "" {
		jobStatus, jobReason := builder.jobStatus("sonar")
		reason := "SonarCloud analysis or quality gate evidence is unavailable"
		if jobStatus == "skipped" {
			reason = "sonar job was skipped, so SonarCloud evidence was not produced"
		} else if jobStatus == "cancelled" {
			reason = "sonar job was cancelled before SonarCloud evidence was produced"
		} else if jobReason != nil {
			reason = "SonarCloud evidence is unavailable: " + *jobReason
		}
		sonar.Status = coverageStatusForJob(jobStatus)
		sonar.Reason = &reason
		builder.addDiagnostic("warning", "missing-sonar-evidence", reason, stringPtr("sonar"), nil)
		return sonar
	}
	gateStatus := strings.ToLower(strings.TrimSpace(gate.ProjectStatus.Status))
	switch gateStatus {
	case "ok":
		gateStatus = "passed"
	case "error":
		gateStatus = "failed"
	case "warn":
		gateStatus = "warning"
	}
	analysisID := strings.TrimSpace(analyses.Analyses[0].Key)
	sonar.Status = "available"
	sonar.GateStatus = gateStatus
	sonar.AnalysisID = analysisID
	sonar.DashboardURL = "https://sonarcloud.io/dashboard?id=" + sonar.ProjectKey + "&analysisId=" + analysisID
	sonar.Reason = nil
	if gateStatus == "failed" {
		builder.addDiagnostic("error", "sonar-gate-failed", "SonarCloud quality gate failed for this analysis.", stringPtr("sonar"), &sonar.DashboardURL)
	}
	return sonar
}
