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

type sonarGateDocument struct {
	ProjectStatus struct {
		Status string `json:"status"`
	} `json:"projectStatus"`
}

type sonarAnalysesDocument struct {
	Analyses []struct {
		Key      string `json:"key"`
		Revision string `json:"revision"`
	} `json:"analyses"`
}

type sonarPullRequest struct {
	Key    string `json:"key"`
	Status struct {
		QualityGateStatus string `json:"qualityGateStatus"`
	} `json:"status"`
	Commit struct {
		SHA string `json:"sha"`
	} `json:"commit"`
	AnalysisDate string `json:"analysisDate"`
}

type sonarPullRequestsDocument struct {
	PullRequests []sonarPullRequest `json:"pullRequests"`
}

func (builder *dashboardBuilder) buildSonar() Sonar {
	sonar := Sonar{Status: "unavailable", Reason: stringPtr("SonarCloud evidence is unavailable"), ProjectKey: "peterjokumsen_ci-reporting"}
	jobStatus, jobReason := builder.jobStatus("sonar")
	if jobStatus != "success" {
		reason := "sonar job did not succeed, so SonarCloud evidence was not accepted"
		if jobStatus == "skipped" {
			reason = "sonar job was skipped, so SonarCloud evidence was not produced"
		} else if jobStatus == "cancelled" {
			reason = "sonar job was cancelled before SonarCloud evidence was produced"
		} else if jobReason != nil {
			reason = "SonarCloud evidence is unavailable: " + *jobReason
		}
		sonar.Status = coverageStatusForJob(jobStatus)
		sonar.Reason = &reason
		builder.addDiagnostic("warning", sonarMissingEvidence, reason, stringPtr("sonar"), nil)
		return sonar
	}
	if pr := builder.evidence.findPRNumber(); pr != nil {
		return builder.buildPullRequestSonar(sonar, *pr)
	}
	return builder.buildBranchSonar(sonar)
}

func (builder *dashboardBuilder) buildPullRequestSonar(sonar Sonar, pr int) Sonar {
	var pullRequests sonarPullRequestsDocument
	found, err := readOptionalJSON(builder.evidence.file("sonar-pull-requests.json"), &pullRequests)
	if err != nil {
		reason := "SonarCloud pull request evidence could not be parsed"
		sonar.Reason = &reason
		builder.addDiagnostic("warning", sonarInvalidEvidence, reason, stringPtr("sonar"), nil)
		return sonar
	}
	prKey := strconv.Itoa(pr)
	var matched *sonarPullRequest
	for index := range pullRequests.PullRequests {
		entry := &pullRequests.PullRequests[index]
		if entry.Key == prKey {
			matched = entry
			break
		}
	}
	if !found || matched == nil {
		reason := "SonarCloud pull request analysis evidence was not found for this candidate"
		sonar.Reason = &reason
		builder.addDiagnostic("warning", sonarMissingEvidence, reason, stringPtr("sonar"), nil)
		return sonar
	}
	gateRaw := strings.TrimSpace(matched.Status.QualityGateStatus)
	if gateRaw == "" {
		reason := "SonarCloud pull request quality gate status is unavailable"
		sonar.Reason = &reason
		builder.addDiagnostic("warning", sonarMissingEvidence, reason, stringPtr("sonar"), nil)
		return sonar
	}
	headSHA := strings.TrimSpace(builder.evidence.Run.HeadSHA)
	if headSHA == "" || !strings.EqualFold(strings.TrimSpace(matched.Commit.SHA), headSHA) {
		reason := "SonarCloud pull request analysis commit does not match the source commit"
		sonar.Reason = &reason
		builder.addDiagnostic("warning", sonarEvidenceMismatch, reason, stringPtr("sonar"), nil)
		return sonar
	}
	sonar.Status = "available"
	sonar.GateStatus = normalizeSonarGateStatus(gateRaw)
	sonar.AnalysisID = builder.matchingAnalysisID(headSHA, false)
	sonar.DashboardURL = "https://sonarcloud.io/dashboard?id=" + sonar.ProjectKey + "&pullRequest=" + prKey
	sonar.Reason = nil
	if sonar.GateStatus == "failed" {
		builder.addDiagnostic("error", sonarGateFailedCode, "SonarCloud quality gate failed for this analysis.", stringPtr("sonar"), &sonar.DashboardURL)
	}
	return sonar
}

func (builder *dashboardBuilder) buildBranchSonar(sonar Sonar) Sonar {
	var gate sonarGateDocument
	gateFound, gateErr := readOptionalJSON(builder.evidence.file("sonar-gate.json"), &gate)
	if gateErr != nil {
		reason := "SonarCloud quality gate evidence could not be parsed"
		sonar.Reason = &reason
		builder.addDiagnostic("warning", sonarInvalidEvidence, reason, stringPtr("sonar"), nil)
		return sonar
	}
	headSHA := strings.TrimSpace(builder.evidence.Run.HeadSHA)
	analysisID := builder.matchingAnalysisID(headSHA, true)
	if !gateFound || strings.TrimSpace(gate.ProjectStatus.Status) == "" || analysisID == "" {
		reason := "SonarCloud analysis or quality gate evidence matching this commit is unavailable"
		sonar.Reason = &reason
		builder.addDiagnostic("warning", sonarMissingEvidence, reason, stringPtr("sonar"), nil)
		return sonar
	}
	sonar.Status = "available"
	sonar.GateStatus = normalizeSonarGateStatus(gate.ProjectStatus.Status)
	sonar.AnalysisID = analysisID
	sonar.DashboardURL = "https://sonarcloud.io/dashboard?id=" + sonar.ProjectKey + "&analysisId=" + analysisID
	sonar.Reason = nil
	if sonar.GateStatus == "failed" {
		builder.addDiagnostic("error", sonarGateFailedCode, "SonarCloud quality gate failed for this analysis.", stringPtr("sonar"), &sonar.DashboardURL)
	}
	return sonar
}

func (builder *dashboardBuilder) matchingAnalysisID(headSHA string, required bool) string {
	var analyses sonarAnalysesDocument
	found, err := readOptionalJSON(builder.evidence.file("sonar-analyses.json"), &analyses)
	if err != nil || !found || headSHA == "" {
		if required {
			builder.addDiagnostic("warning", sonarInvalidEvidence, "SonarCloud analysis evidence is unavailable or invalid.", stringPtr("sonar"), nil)
		}
		return ""
	}
	for _, analysis := range analyses.Analyses {
		key := strings.TrimSpace(analysis.Key)
		if key == "" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(analysis.Revision), headSHA) {
			return key
		}
	}
	if required {
		builder.addDiagnostic("warning", sonarEvidenceMismatch, "SonarCloud analysis revision does not match the source commit.", stringPtr("sonar"), nil)
	}
	return ""
}

func normalizeSonarGateStatus(value string) string {
	gateStatus := strings.ToLower(strings.TrimSpace(value))
	switch gateStatus {
	case "ok":
		return "passed"
	case "error":
		return "failed"
	case "warn":
		return "warning"
	default:
		if gateStatus == "" {
			return "unknown"
		}
		return gateStatus
	}
}
