package reporting

import "testing"

func TestResolveReportStateTable(t *testing.T) {
	cases := []struct {
		name  string
		run   Run
		diags []Diagnostic
		want  string
	}{
		{name: "success complete", run: Run{Status: "completed", Conclusion: "success"}, want: "complete"},
		{name: "failure with partial evidence", run: Run{Status: "completed", Conclusion: "failure"}, diags: []Diagnostic{{Severity: "error", Code: "missing", Message: "x"}}, want: "partial"},
		{name: "cancelled incomplete", run: Run{Status: "completed", Conclusion: "cancelled"}, want: "incomplete"},
		{name: "skipped incomplete", run: Run{Status: "completed", Conclusion: "skipped"}, want: "incomplete"},
		{name: "no affected success complete", run: Run{Status: "completed", Conclusion: "success"}, diags: []Diagnostic{{Severity: "info", Code: "no-affected", Message: "none"}}, want: "complete"},
		{name: "rerun attempt complete", run: Run{Status: "completed", Conclusion: "success", Attempt: 2}, diags: []Diagnostic{{Severity: "info", Code: "run-retry", Message: "attempt 2"}}, want: "complete"},
		{name: "missing optional artifact partial", run: Run{Status: "completed", Conclusion: "success"}, diags: []Diagnostic{{Severity: "warning", Code: "missing-go-coverage", Message: "expired"}}, want: "partial"},
		{name: "malformed optional evidence partial", run: Run{Status: "completed", Conclusion: "success"}, diags: []Diagnostic{{Severity: "warning", Code: "invalid-go-test-results", Message: "bad json"}}, want: "partial"},
		{name: "unknown source with complete evidence", run: Run{Status: "in_progress"}, want: "complete"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			state := ResolveReportState(testCase.run, testCase.diags)
			if state.EvidenceCompleteness != testCase.want {
				t.Fatalf("state = %+v, want completeness %s", state, testCase.want)
			}
			if state.ReportGeneration != ReportGenerationBuilt {
				t.Fatalf("report generation = %s", state.ReportGeneration)
			}
		})
	}
}

func TestReportingStatusForStateHandlesBoundedDiagnosticsMissingFlag(t *testing.T) {
	if got := reportingStatusForState(EvidenceCompletenessComplete, true); got != EvidenceCompletenessPartial {
		t.Fatalf("missing complete -> %s", got)
	}
	if got := reportingStatusForState(EvidenceCompletenessIncomplete, true); got != EvidenceCompletenessIncomplete {
		t.Fatalf("missing incomplete -> %s", got)
	}
	if got := reportingStatusForState(EvidenceCompletenessComplete, false); got != EvidenceCompletenessComplete {
		t.Fatalf("present complete -> %s", got)
	}
}
