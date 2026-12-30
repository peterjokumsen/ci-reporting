package reporting

// Source, report-generation and evidence-completeness states are intentionally
// separate. A failed/cancelled source CI run can still produce a complete or
// partial report; no state implies the consumer CI gate passed when it did not.
const (
	SourceStatusSuccess   = "success"
	SourceStatusFailure   = "failure"
	SourceStatusCancelled = "cancelled"
	SourceStatusSkipped   = "skipped"
	SourceStatusUnknown   = "unknown"

	ReportGenerationBuilt       = "built"
	ReportGenerationPartial     = "partial"
	ReportGenerationUnavailable = "unavailable"
	ReportGenerationNotRun      = "not-run"
	ReportGenerationFailed      = "failed"

	EvidenceCompletenessComplete   = "complete"
	EvidenceCompletenessPartial    = "partial"
	EvidenceCompletenessIncomplete = "incomplete"
)

// ReportState is the validated-state projection for one generated dashboard.
type ReportState struct {
	SourceStatus         string
	ReportGeneration     string
	EvidenceCompleteness string
}

// ResolveReportState derives report generation and evidence completeness from
// the source run conclusion and recorded diagnostics. Missing/unavailable
// evidence is never converted to zero or success.
func ResolveReportState(run Run, diagnostics []Diagnostic) ReportState {
	source := normalizedRunStatus(run)
	completeness := ResolveEvidenceCompleteness(source, diagnostics)
	return ReportState{
		SourceStatus:         source,
		ReportGeneration:     ReportGenerationBuilt,
		EvidenceCompleteness: completeness,
	}
}

func reportingStatusForState(completeness string, missing bool) string {
	if missing && completeness == EvidenceCompletenessComplete {
		return EvidenceCompletenessPartial
	}
	return completeness
}

// ResolveEvidenceCompleteness maps diagnostics and source conclusion to the
// public dashboard reportingStatus value.
func ResolveEvidenceCompleteness(sourceStatus string, diagnostics []Diagnostic) string {
	if sourceStatus == SourceStatusCancelled || sourceStatus == SourceStatusSkipped {
		return EvidenceCompletenessIncomplete
	}
	for _, diagnostic := range diagnostics {
		if diagnostic.Severity == "error" || diagnostic.Severity == "warning" {
			return EvidenceCompletenessPartial
		}
	}
	return EvidenceCompletenessComplete
}
