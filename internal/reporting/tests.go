package reporting

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

const (
	invalidDiagnosticPrefix     = "invalid-"
	testResultsSuffix           = "-test-results"
	testsFailedDiagnosticSuffix = "-tests-failed"
	jobFailedParityReason       = " job failed despite all parsed tests passing"
)

type testCounts struct {
	total   int
	passed  int
	failed  int
	skipped int
}

func (counts testCounts) record(id, label, platform, producer, status string, reason *string) TestRecord {
	record := TestRecord{
		ID:       id,
		Label:    label,
		Platform: platform,
		Producer: producer,
		Status:   status,
		Reason:   reason,
	}
	if counts.total > 0 {
		record.Total = intPtr(counts.total)
		record.Passed = intPtr(counts.passed)
		record.Failed = intPtr(counts.failed)
		record.Skipped = intPtr(counts.skipped)
	}
	return record
}

func (builder *dashboardBuilder) buildTests() []TestRecord {
	records := make([]TestRecord, 0, len(builder.config.Tests))
	for _, adapter := range builder.config.Tests {
		records = append(records, builder.testRecord(adapter))
	}
	return records
}

func (builder *dashboardBuilder) testRecord(adapter TestAdapter) TestRecord {
	jobStatus, jobReason := builder.jobStatus(adapter.Job)
	if jobStatus == "skipped" || jobStatus == "cancelled" {
		return missingTestRecord(adapter.ID, adapter.Label, adapter.Platform, adapter.Producer, jobStatus, jobReason, true)
	}
	switch adapter.Adapter {
	case AdapterGoTestJSON:
		return builder.goTests(adapter, jobStatus, jobReason)
	case AdapterVitestJSON:
		return builder.webTests(adapter, jobStatus, jobReason)
	case AdapterPlaywrightJSON:
		return builder.e2eTests(adapter, jobStatus, jobReason)
	default:
		return missingTestRecord(adapter.ID, adapter.Label, adapter.Platform, adapter.Producer, "unavailable", stringPtr("unsupported test adapter"), true)
	}
}

func (builder *dashboardBuilder) jobStatus(name string) (string, *string) {
	job, found := builder.evidence.findJob(name)
	if !found {
		reason := "job record unavailable for this run attempt"
		if !builder.evidence.HasJobs {
			reason = "job evidence unavailable for this run attempt"
		}
		return "unknown", &reason
	}
	status := normalizeJobStatus(job)
	if status == "success" {
		return status, nil
	}
	return status, jobReason(job, status)
}

func missingTestRecord(id, label, platform, producer, jobStatus string, jobReason *string, missingFile bool) TestRecord {
	record := TestRecord{
		ID: id, Label: label, Platform: platform, Producer: producer,
		Status: jobStatus,
		Reason: jobReason,
	}
	switch jobStatus {
	case "skipped":
		record.Status = "skipped"
		record.Reason = stringPtr("test job was skipped, so no test evidence exists")
	case "cancelled":
		record.Status = "cancelled"
		record.Reason = stringPtr("test job was cancelled before test evidence was available")
	case "success":
		record.Status = "unavailable"
		record.Reason = stringPtr("test job succeeded but its machine-readable result artifact is missing")
		missingFile = true
	case "failure":
		record.Status = "failed"
		if missingFile {
			record.Reason = stringPtr("test job failed without publishing machine-readable test results")
		}
	}
	if missingFile && jobStatus == "failure" {
		record.Reason = stringPtr("test job failed and machine-readable test results are unavailable")
	}
	return record
}

func (builder *dashboardBuilder) goTests(adapter TestAdapter, jobStatus string, jobReason *string) TestRecord {
	path := builder.evidence.file(adapter.Path)
	counts, status, reason, err := parseGoTestJSON(path)
	if err != nil {
		builder.addDiagnostic("warning", invalidDiagnosticPrefix+adapter.DiagnosticKey+testResultsSuffix, adapter.Label+" JSON evidence could not be parsed: "+err.Error(), stringPtr(adapter.Job), nil)
		return missingTestRecord(adapter.ID, adapter.Label, adapter.Platform, adapter.Producer, jobStatus, jobReason, true)
	}
	if status == "" {
		return missingTestRecord(adapter.ID, adapter.Label, adapter.Platform, adapter.Producer, jobStatus, jobReason, true)
	}
	if jobStatus == "failure" && status == "passed" {
		status = "failed"
		reason = stringPtr(adapter.Label + jobFailedParityReason)
	}
	if status == "failed" {
		builder.addDiagnostic("error", adapter.DiagnosticKey+testsFailedDiagnosticSuffix, adapter.Label+" reported failing tests.", stringPtr(adapter.Job), nil)
	} else if status != "passed" {
		builder.addDiagnostic("warning", adapter.DiagnosticKey+"-tests-"+status, adapter.Label+" evidence is incomplete.", stringPtr(adapter.Job), nil)
	}
	return counts.record(adapter.ID, adapter.Label, adapter.Platform, adapter.Producer, status, reason)
}

type goTestEvent struct {
	Action  string `json:"Action"`
	Package string `json:"Package"`
	Test    string `json:"Test"`
}

type goTestResult struct {
	action string
	failed bool
}

func parseGoTestJSON(path string) (testCounts, string, *string, error) {
	file, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return testCounts{}, "", nil, nil
		}
		return testCounts{}, "", nil, err
	}
	defer file.Close()
	results, packageFailed, err := parseGoTestEvents(file)
	if err != nil {
		return testCounts{}, "", nil, err
	}
	return summarizeGoTestResults(results, packageFailed)
}

func parseGoTestEvents(reader io.Reader) (map[string]*goTestResult, bool, error) {
	results := map[string]*goTestResult{}
	packageFailed := false
	lineNumber := 0
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		lineNumber++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var event goTestEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			return nil, false, fmt.Errorf("line %d: %w", lineNumber, err)
		}
		recordGoTestEvent(event, results, &packageFailed)
	}
	if err := scanner.Err(); err != nil {
		return nil, false, err
	}
	return results, packageFailed, nil
}

func recordGoTestEvent(event goTestEvent, results map[string]*goTestResult, packageFailed *bool) {
	if event.Test == "" {
		if event.Action == "fail" {
			*packageFailed = true
		}
		return
	}
	if strings.Contains(event.Test, "/") {
		return
	}
	if event.Action != "pass" && event.Action != "fail" && event.Action != "skip" {
		return
	}
	key := event.Package + "\x00" + event.Test
	current := results[key]
	if current == nil {
		current = &goTestResult{}
		results[key] = current
	}
	current.action = event.Action
	if event.Action == "fail" {
		current.failed = true
	}
}

func summarizeGoTestResults(results map[string]*goTestResult, packageFailed bool) (testCounts, string, *string, error) {
	if len(results) == 0 {
		if packageFailed {
			reason := "Go test packages failed before emitting individual test results"
			return testCounts{}, "failed", &reason, nil
		}
		return testCounts{}, "", nil, nil
	}
	var counts testCounts
	for _, item := range results {
		addGoTestResult(&counts, item)
	}
	if counts.failed > 0 || packageFailed {
		reason := fmt.Sprintf("%d Go test(s) failed.", counts.failed)
		if counts.failed == 0 {
			reason = "Go test package failed."
		}
		return counts, "failed", &reason, nil
	}
	return counts, "passed", nil, nil
}

func addGoTestResult(counts *testCounts, item *goTestResult) {
	counts.total++
	switch {
	case item.failed || item.action == "fail":
		counts.failed++
	case item.action == "skip":
		counts.skipped++
	default:
		counts.passed++
	}
}

type vitestJSON struct {
	Total   int `json:"numTotalTests"`
	Passed  int `json:"numPassedTests"`
	Failed  int `json:"numFailedTests"`
	Pending int `json:"numPendingTests"`
	Todo    int `json:"numTodoTests"`
}

func (builder *dashboardBuilder) webTests(adapter TestAdapter, jobStatus string, jobReason *string) TestRecord {
	var report vitestJSON
	found, err := readOptionalJSON(builder.evidence.file(adapter.Path), &report)
	if err != nil {
		builder.addDiagnostic("warning", invalidDiagnosticPrefix+adapter.DiagnosticKey+testResultsSuffix, adapter.Label+" test JSON evidence could not be parsed: "+err.Error(), stringPtr(adapter.Job), nil)
		return missingTestRecord(adapter.ID, adapter.Label, adapter.Platform, adapter.Producer, jobStatus, jobReason, true)
	}
	if !found || report.Total == 0 {
		if found && report.Total == 0 && report.Failed == 0 {
			builder.addDiagnostic("warning", "empty-"+adapter.DiagnosticKey+testResultsSuffix, adapter.Label+" test JSON evidence contained no tests.", stringPtr(adapter.Job), nil)
		}
		return missingTestRecord(adapter.ID, adapter.Label, adapter.Platform, adapter.Producer, jobStatus, jobReason, true)
	}
	counts := testCounts{total: report.Total, passed: report.Passed, failed: report.Failed, skipped: report.Pending + report.Todo}
	status := "passed"
	var reason *string
	if report.Failed > 0 {
		status = "failed"
		reason = stringPtr(fmt.Sprintf("%d %s test(s) failed.", report.Failed, adapter.Label))
		builder.addDiagnostic("error", adapter.DiagnosticKey+testsFailedDiagnosticSuffix, adapter.Label+" reported failing tests.", stringPtr(adapter.Job), nil)
	} else if jobStatus == "failure" {
		status = "failed"
		reason = stringPtr(adapter.Label + jobFailedParityReason)
	} else if jobStatus != "success" && jobStatus != "unknown" {
		status = jobStatus
		reason = jobReason
	}
	return counts.record(adapter.ID, adapter.Label, adapter.Platform, adapter.Producer, status, reason)
}

type playwrightStats struct {
	Expected   int `json:"expected"`
	Unexpected int `json:"unexpected"`
	Flaky      int `json:"flaky"`
	Skipped    int `json:"skipped"`
}

type playwrightReport struct {
	Stats  playwrightStats   `json:"stats"`
	Suites []playwrightSuite `json:"suites"`
}

type playwrightSuite struct {
	Title  string            `json:"title"`
	Specs  []playwrightSpec  `json:"specs"`
	Suites []playwrightSuite `json:"suites"`
}

type playwrightSpec struct {
	Title string           `json:"title"`
	Tests []playwrightTest `json:"tests"`
}

type playwrightTest struct {
	Status  string `json:"status"`
	Results []struct {
		Status string `json:"status"`
	} `json:"results"`
}

func (builder *dashboardBuilder) e2eTests(adapter TestAdapter, jobStatus string, jobReason *string) TestRecord {
	var report playwrightReport
	found, err := readOptionalJSON(builder.evidence.file(adapter.Path), &report)
	if err != nil {
		builder.addDiagnostic("warning", invalidDiagnosticPrefix+adapter.DiagnosticKey+"-results", adapter.Label+" JSON evidence could not be parsed: "+err.Error(), stringPtr(adapter.Job), nil)
		return missingTestRecord(adapter.ID, adapter.Label, adapter.Platform, adapter.Producer, jobStatus, jobReason, true)
	}
	if !found {
		return missingTestRecord(adapter.ID, adapter.Label, adapter.Platform, adapter.Producer, jobStatus, jobReason, true)
	}
	counts := playwrightCounts(&report)
	if counts.total == 0 {
		builder.addDiagnostic("warning", "empty-"+adapter.DiagnosticKey+"-results", adapter.Label+" JSON evidence contained no tests.", stringPtr(adapter.Job), nil)
		return missingTestRecord(adapter.ID, adapter.Label, adapter.Platform, adapter.Producer, jobStatus, jobReason, true)
	}
	status := "passed"
	var reason *string
	if counts.failed > 0 {
		status = "failed"
		reason = stringPtr(fmt.Sprintf("%d %s test(s) failed.", counts.failed, adapter.Label))
		builder.addDiagnostic("error", adapter.DiagnosticKey+testsFailedDiagnosticSuffix, adapter.Label+" reported failures.", stringPtr(adapter.Job), nil)
	} else if jobStatus == "failure" {
		status = "failed"
		reason = stringPtr(adapter.Label + jobFailedParityReason)
	} else if jobStatus != "success" && jobStatus != "unknown" {
		status = jobStatus
		reason = jobReason
	}
	return counts.record(adapter.ID, adapter.Label, adapter.Platform, adapter.Producer, status, reason)
}

func playwrightCounts(report *playwrightReport) testCounts {
	var counts testCounts
	countPlaywrightSuites(report.Suites, &counts)
	if counts.total > 0 {
		return counts
	}
	return playwrightStatsCounts(report.Stats)
}

func countPlaywrightSuites(suites []playwrightSuite, counts *testCounts) {
	for _, suite := range suites {
		for _, spec := range suite.Specs {
			for _, test := range spec.Tests {
				counts.total++
				addPlaywrightOutcome(counts, playwrightOutcome(test))
			}
		}
		countPlaywrightSuites(suite.Suites, counts)
	}
}

func addPlaywrightOutcome(counts *testCounts, outcome string) {
	switch outcome {
	case "passed":
		counts.passed++
	case "skipped":
		counts.skipped++
	default:
		counts.failed++
	}
}

func playwrightStatsCounts(stats playwrightStats) testCounts {
	total := stats.Expected + stats.Unexpected + stats.Flaky + stats.Skipped
	if total == 0 {
		return testCounts{}
	}
	return testCounts{
		total:   total,
		passed:  stats.Expected + stats.Flaky,
		failed:  stats.Unexpected,
		skipped: stats.Skipped,
	}
}

func playwrightOutcome(test playwrightTest) string {
	if len(test.Results) > 0 {
		status := strings.ToLower(strings.TrimSpace(test.Results[len(test.Results)-1].Status))
		switch status {
		case "passed", "expected":
			return "passed"
		case "skipped":
			return "skipped"
		case "failed", "timedout", "interrupted", "unexpected":
			return "failed"
		}
	}
	switch strings.ToLower(strings.TrimSpace(test.Status)) {
	case "expected", "flaky":
		return "passed"
	case "skipped":
		return "skipped"
	case "unexpected":
		return "failed"
	default:
		return "failed"
	}
}
