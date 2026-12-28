package dogfood

import (
	"strings"
)

type visualEvidence struct {
	Status     string           `json:"status"`
	Scope      string           `json:"scope"`
	Reason     *string          `json:"reason"`
	Baseline   VisualBaseline   `json:"baseline"`
	Capture    VisualCapture    `json:"capture"`
	Comparison VisualComparison `json:"comparison"`
}

type manifestDocument struct {
	GeneratedAt string `json:"generatedAt"`
	Baseline    struct {
		Label string `json:"label"`
		Run   *struct {
			RunID       any    `json:"runId"`
			RunURL      string `json:"runUrl"`
			Commit      string `json:"commit"`
			Branch      string `json:"branch"`
			PullRequest int    `json:"pullRequest"`
			CapturedAt  string `json:"capturedAt"`
			Status      string `json:"status"`
			Scope       string `json:"scope"`
		} `json:"run"`
	} `json:"baseline"`
	Capture struct {
		Status   string `json:"status"`
		Scope    string `json:"scope"`
		Complete *bool  `json:"complete"`
	} `json:"capture"`
	Comparison struct {
		Status   string `json:"status"`
		Complete *bool  `json:"complete"`
	} `json:"comparison"`
	Summary struct {
		Changed   int `json:"changed"`
		New       int `json:"new"`
		Removed   int `json:"removed"`
		Unchanged int `json:"unchanged"`
	} `json:"summary"`
}

func (builder *dashboardBuilder) buildVisual() Visual {
	visual := Visual{
		Status: "unavailable",
		Scope:  "unknown",
		Reason: stringPtr("visual report evidence is unavailable for this run"),
		Baseline: VisualBaseline{
			Status: "unavailable",
			Label:  "",
			Reason: stringPtr("visual baseline evidence is unavailable"),
		},
		Capture: VisualCapture{Status: "unknown", Scope: "unknown"},
		Comparison: VisualComparison{
			Status: "unknown",
			Reason: stringPtr("visual comparison evidence is unavailable"),
		},
	}
	var evidence visualEvidence
	evidenceFound, evidenceErr := readOptionalJSON(builder.evidence.file("visual-evidence.json"), &evidence)
	if evidenceErr != nil {
		builder.addDiagnostic("warning", "invalid-visual-evidence", "Visual evidence JSON could not be parsed: "+evidenceErr.Error(), stringPtr("e2e"), nil)
	}
	if evidenceFound {
		visual = Visual{
			Status:     evidence.Status,
			Scope:      evidence.Scope,
			Reason:     evidence.Reason,
			Baseline:   evidence.Baseline,
			Capture:    evidence.Capture,
			Comparison: evidence.Comparison,
		}
	}
	var manifest manifestDocument
	manifestFound, manifestErr := readOptionalJSON(builder.manifest, &manifest)
	if manifestErr != nil {
		builder.addDiagnostic("warning", "invalid-visual-manifest", "Screenshot manifest could not be parsed: "+manifestErr.Error(), stringPtr("e2e"), nil)
	}
	if manifestFound {
		if !evidenceFound {
			visual = visualFromManifest(manifest)
		}
		counts := &VisualCounts{
			Changed:   manifest.Summary.Changed,
			New:       manifest.Summary.New,
			Removed:   manifest.Summary.Removed,
			Unchanged: manifest.Summary.Unchanged,
		}
		visual.Counts = counts
		visual.Comparison.Counts = counts
		if visual.Scope == "" || visual.Scope == "unknown" {
			if manifest.Capture.Scope != "" {
				visual.Scope = manifest.Capture.Scope
			}
		}
	}
	if !manifestFound && !evidenceFound {
		jobStatus, jobReason := builder.jobStatus("e2e")
		switch jobStatus {
		case "success":
			visual.Capture = VisualCapture{Status: "unknown", Scope: "unknown"}
			visual.Reason = stringPtr("screenshot capture job succeeded but no visual manifest or evidence was published")
		case "failure":
			visual.Capture = VisualCapture{Status: "failed", Scope: "full", Complete: boolPtr(false)}
			visual.Reason = stringPtr("screenshot capture job failed and no visual evidence was published")
			if jobReason != nil {
				visual.Reason = jobReason
			}
		case "skipped":
			visual.Capture = VisualCapture{Status: "not-run", Scope: "full", Complete: boolPtr(false)}
			visual.Reason = stringPtr("screenshot capture job was skipped")
		case "cancelled":
			visual.Capture = VisualCapture{Status: "not-run", Scope: "full", Complete: boolPtr(false)}
			visual.Reason = stringPtr("screenshot capture job was cancelled")
		default:
			if strings.EqualFold(builder.evidence.Run.Conclusion, "cancelled") {
				visual.Capture = VisualCapture{Status: "not-run", Scope: "full", Complete: boolPtr(false)}
				visual.Reason = stringPtr("workflow run was cancelled before visual evidence completed")
				visual.Comparison.Status = "not-run"
				visual.Comparison.Complete = boolPtr(false)
				visual.Comparison.Comparable = boolPtr(false)
				visual.Comparison.Reason = visual.Reason
				builder.diagnoseVisual(visual)
				return visual
			}
			visual.Capture = VisualCapture{Status: "unknown", Scope: "unknown"}
		}
		visual.Comparison.Status = "not-run"
		visual.Comparison.Complete = boolPtr(false)
		visual.Comparison.Comparable = boolPtr(false)
		visual.Comparison.Reason = visual.Reason
		visual.Baseline.Status = "unavailable"
		visual.Baseline.Reason = stringPtr("visual baseline evidence is unavailable")
	}
	builder.diagnoseVisual(visual)
	return visual
}

func visualFromManifest(manifest manifestDocument) Visual {
	baselineStatus := "valid"
	var baselineReason *string
	label := strings.TrimSpace(manifest.Baseline.Label)
	switch {
	case label == "":
		baselineStatus = "unavailable"
		baselineReason = stringPtr("baseline label is unavailable")
	case strings.HasPrefix(label, "none "):
		baselineStatus = "awaiting"
		baselineReason = stringPtr("no trusted main baseline was available")
	case strings.HasPrefix(label, "unavailable "):
		baselineStatus = "unavailable"
		baselineReason = stringPtr("trusted main baseline artifact was unavailable")
	}
	var provenance *VisualProvenance
	if manifest.Baseline.Run != nil {
		run := manifest.Baseline.Run
		provenance = &VisualProvenance{
			RunURL: run.RunURL,
			Commit: run.Commit,
			Branch: run.Branch,
			Status: optionalString(run.Status),
			Scope:  optionalString(run.Scope),
		}
		if run.RunID != nil {
			switch value := run.RunID.(type) {
			case float64:
				if value >= 0 {
					provenance.RunID = int64Ptr(int64(value))
				}
			case int:
				if value >= 0 {
					provenance.RunID = int64Ptr(int64(value))
				}
			case int64:
				if value >= 0 {
					provenance.RunID = int64Ptr(value)
				}
			case string:
				if parsed, ok := parseNonNegativeInt(value); ok {
					provenance.RunID = int64Ptr(parsed)
				}
			}
		}
		if run.PullRequest > 0 {
			provenance.PullRequest = intPtr(run.PullRequest)
		}
		if run.CapturedAt != "" {
			provenance.CapturedAt = optionalString(run.CapturedAt)
		}
	}
	captureStatus := manifest.Capture.Status
	if captureStatus == "" {
		captureStatus = "unknown"
	}
	scope := manifest.Capture.Scope
	if scope == "" {
		scope = "unknown"
	}
	comparisonStatus := manifest.Comparison.Status
	if comparisonStatus == "" {
		comparisonStatus = "unknown"
	}
	comparable := comparisonStatus == "compared" && manifest.Comparison.Complete != nil && *manifest.Comparison.Complete
	status := comparisonStatus
	if status == "unknown" || status == "" {
		status = captureStatus
	}
	return Visual{
		Status: status,
		Scope:  scope,
		Baseline: VisualBaseline{
			Status:     baselineStatus,
			Label:      label,
			Reason:     baselineReason,
			Provenance: provenance,
		},
		Capture: VisualCapture{Status: captureStatus, Scope: scope, Complete: manifest.Capture.Complete},
		Comparison: VisualComparison{
			Status:     comparisonStatus,
			Complete:   manifest.Comparison.Complete,
			Comparable: boolPtr(comparable),
		},
	}
}

func parseNonNegativeInt(value string) (int64, bool) {
	var parsed int64
	for _, char := range value {
		if char < '0' || char > '9' {
			return 0, false
		}
		parsed = parsed*10 + int64(char-'0')
	}
	return parsed, len(value) > 0
}

func optionalString(value string) *string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return &value
}

func (builder *dashboardBuilder) diagnoseVisual(visual Visual) {
	if visual.Baseline.Status != "valid" {
		severity := "warning"
		code := "visual-baseline-" + visual.Baseline.Status
		message := "Visual baseline is not a valid trusted main screenshot baseline."
		if visual.Baseline.Reason != nil {
			message += " " + *visual.Baseline.Reason
		}
		builder.addDiagnostic(severity, code, message, stringPtr("e2e"), nil)
	}
	captureStatus := visual.Capture.Status
	if captureStatus != "succeeded" {
		severity := "warning"
		if captureStatus == "failed" {
			severity = "error"
		}
		builder.addDiagnostic(severity, "visual-capture-"+captureStatus, "Visual screenshot capture outcome is "+captureStatus+".", stringPtr("e2e"), nil)
	}
	if visual.Comparison.Status != "compared" {
		severity := "warning"
		if visual.Comparison.Status == "failed" {
			severity = "error"
		}
		message := "Visual comparison outcome is " + visual.Comparison.Status + "."
		if visual.Comparison.Reason != nil {
			message += " " + *visual.Comparison.Reason
		}
		builder.addDiagnostic(severity, "visual-comparison-"+visual.Comparison.Status, message, stringPtr("e2e"), nil)
	}
}
