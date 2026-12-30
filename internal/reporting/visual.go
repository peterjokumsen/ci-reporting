package reporting

import (
	"os"
	"strings"
)

type VisualEvidence struct {
	Status     string           `json:"status"`
	Scope      string           `json:"scope"`
	Reason     *string          `json:"reason"`
	Baseline   VisualBaseline   `json:"baseline"`
	Capture    VisualCapture    `json:"capture"`
	Comparison VisualComparison `json:"comparison"`
	Projects   []VisualProject  `json:"projects,omitempty"`
	Retention  *VisualRetention `json:"retention,omitempty"`
}

type manifestRun struct {
	RunID       any    `json:"runId"`
	Attempt     int    `json:"attempt"`
	RunURL      string `json:"runUrl"`
	Commit      string `json:"commit"`
	Branch      string `json:"branch"`
	PullRequest int    `json:"pullRequest"`
	CapturedAt  string `json:"capturedAt"`
	Status      string `json:"status"`
	Scope       string `json:"scope"`
}

type manifestBaseline struct {
	Label        string             `json:"label"`
	Reason       string             `json:"reason"`
	Workflow     string             `json:"workflow"`
	ArtifactName string             `json:"artifactName"`
	ArtifactID   int64              `json:"artifactId"`
	Run          *manifestRun       `json:"run"`
	Projects     []manifestBaseline `json:"projects"`
	App          string             `json:"app"`
	Status       string             `json:"status"`
}

type manifestProject struct {
	App     string `json:"app"`
	Capture struct {
		Status   string       `json:"status"`
		Scope    string       `json:"scope"`
		Complete *bool        `json:"complete"`
		Reason   string       `json:"reason"`
		Run      *manifestRun `json:"run"`
	} `json:"capture"`
	Evidence *struct {
		Run       *manifestRun `json:"run"`
		Retained  bool         `json:"retained"`
		Reason    string       `json:"reason"`
		Refreshed string       `json:"refreshed"`
	} `json:"evidence"`
	Baseline *manifestBaseline `json:"baseline"`
}

type manifestRetention struct {
	Status           string   `json:"status"`
	Reason           string   `json:"reason"`
	RetainedProjects []string `json:"retainedProjects"`
	RetiredProjects  []struct {
		App       string `json:"app"`
		RetiredAt string `json:"retiredAt"`
		Reason    string `json:"reason"`
	} `json:"retiredProjects"`
	ExpiredProjects []string     `json:"expiredProjects"`
	PrunedProjects  []string     `json:"prunedProjects"`
	MaxProjects     int          `json:"maxProjects"`
	MaxAgeDays      int          `json:"maxAgeDays"`
	SnapshotRun     *manifestRun `json:"snapshotRun"`
}

type manifestDocument struct {
	GeneratedAt string           `json:"generatedAt"`
	Baseline    manifestBaseline `json:"baseline"`
	Capture     struct {
		Status   string `json:"status"`
		Scope    string `json:"scope"`
		Complete *bool  `json:"complete"`
	} `json:"capture"`
	Comparison struct {
		Status   string `json:"status"`
		Complete *bool  `json:"complete"`
		Reason   string `json:"reason"`
	} `json:"comparison"`
	Projects  []manifestProject  `json:"projects"`
	Retention *manifestRetention `json:"retention"`
	Summary   struct {
		Changed     int `json:"changed"`
		New         int `json:"new"`
		Removed     int `json:"removed"`
		Unchanged   int `json:"unchanged"`
		NotCompared int `json:"notCompared"`
	} `json:"summary"`
}

func defaultVisual() Visual {
	return Visual{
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
}

func (builder *dashboardBuilder) visualJob() string {
	if builder.config.Visual != nil && builder.config.Visual.Job != "" {
		return builder.config.Visual.Job
	}
	return "visual"
}

func (builder *dashboardBuilder) hasVisualEvidence() bool {
	info, err := os.Stat(builder.evidence.file("visual-evidence.json"))
	return err == nil && info.Mode().IsRegular()
}

func notConfiguredVisual() Visual {
	reason := "Visual comparison is not configured."
	comparisonReason := "Visual comparison is not configured."
	return Visual{
		Status: "not-applicable",
		Scope:  "unknown",
		Reason: stringPtr(reason),
		Baseline: VisualBaseline{
			Status: "unavailable",
			Label:  "",
			Reason: stringPtr(reason),
		},
		Capture: VisualCapture{Status: statusNotRun, Scope: "unknown", Complete: boolPtr(false)},
		Comparison: VisualComparison{
			Status: statusNotRun, Complete: boolPtr(false), Comparable: boolPtr(false),
			Reason: &comparisonReason,
		},
	}
}

func (builder *dashboardBuilder) buildVisual() Visual {
	if builder.config.Visual == nil && !builder.hasVisualEvidence() {
		return notConfiguredVisual()
	}
	visual := defaultVisual()
	evidence, evidenceFound := builder.loadVisualEvidence()
	manifest, manifestFound := builder.loadVisualManifest()
	if evidenceFound {
		visual = visualFromEvidence(evidence)
	}
	if manifestFound {
		if !evidenceFound {
			visual = visualFromManifest(manifest)
		}
		applyVisualCounts(&visual, manifest)
		applyManifestProjects(&visual, manifest)
	}
	if !manifestFound && !evidenceFound {
		visual = builder.visualWithoutEvidence()
	}
	builder.diagnoseVisual(visual)
	return visual
}

func (builder *dashboardBuilder) loadVisualEvidence() (VisualEvidence, bool) {
	var evidence VisualEvidence
	found, err := readOptionalJSON(builder.evidence.file("visual-evidence.json"), &evidence)
	if err != nil {
		builder.addDiagnostic("warning", "invalid-visual-evidence", "Visual evidence JSON could not be parsed: "+err.Error(), stringPtr(builder.visualJob()), nil)
	}
	return evidence, found
}

func (builder *dashboardBuilder) loadVisualManifest() (manifestDocument, bool) {
	var manifest manifestDocument
	found, err := readOptionalJSON(builder.manifest, &manifest)
	if err != nil {
		builder.addDiagnostic("warning", "invalid-visual-manifest", "Screenshot manifest could not be parsed: "+err.Error(), stringPtr(builder.visualJob()), nil)
	}
	return manifest, found
}

func visualFromEvidence(evidence VisualEvidence) Visual {
	return Visual{
		Status:     evidence.Status,
		Scope:      evidence.Scope,
		Reason:     evidence.Reason,
		Baseline:   evidence.Baseline,
		Capture:    evidence.Capture,
		Comparison: evidence.Comparison,
		Projects:   evidence.Projects,
		Retention:  evidence.Retention,
	}
}

func applyVisualCounts(visual *Visual, manifest manifestDocument) {
	counts := &VisualCounts{
		Changed:     manifest.Summary.Changed,
		New:         manifest.Summary.New,
		Removed:     manifest.Summary.Removed,
		Unchanged:   manifest.Summary.Unchanged,
		NotCompared: manifest.Summary.NotCompared,
	}
	visual.Counts = counts
	visual.Comparison.Counts = counts
	if (visual.Scope == "" || visual.Scope == "unknown") && manifest.Capture.Scope != "" {
		visual.Scope = manifest.Capture.Scope
	}
}

func applyManifestProjects(visual *Visual, manifest manifestDocument) {
	if len(manifest.Baseline.Projects) > 0 {
		visual.Baseline.Projects = mapManifestBaselineProjects(manifest.Baseline.Projects)
	}
	if len(manifest.Projects) > 0 {
		visual.Projects = mapManifestProjects(manifest.Projects)
	}
	if manifest.Retention != nil {
		visual.Retention = mapManifestRetention(manifest.Retention)
	}
}

func mapManifestBaselineProjects(projects []manifestBaseline) []VisualBaselineProject {
	mapped := make([]VisualBaselineProject, 0, len(projects))
	for _, project := range projects {
		mapped = append(mapped, mapManifestBaselineProject(project))
	}
	return mapped
}

func mapManifestBaselineProject(project manifestBaseline) VisualBaselineProject {
	status, reason := baselineStatusForLabel(project.Label, project.Reason)
	if project.Status != "" {
		status = mapBaselineStatus(project.Status)
		reason = baselineReasonForMappedStatus(status, reason)
	}
	mapped := VisualBaselineProject{
		App:          project.App,
		Status:       status,
		Label:        project.Label,
		Reason:       reason,
		Workflow:     project.Workflow,
		ArtifactName: project.ArtifactName,
		Provenance:   provenanceFromManifestRun(project.Run),
	}
	if project.ArtifactID > 0 {
		mapped.ArtifactID = int64Ptr(project.ArtifactID)
	}
	return mapped
}

func mapManifestProjects(projects []manifestProject) []VisualProject {
	mapped := make([]VisualProject, 0, len(projects))
	for _, project := range projects {
		mapped = append(mapped, mapManifestProject(project))
	}
	return mapped
}

func mapManifestProject(project manifestProject) VisualProject {
	mapped := VisualProject{
		App: project.App,
		Capture: VisualProjectCapture{
			App:        project.App,
			Status:     nonEmptyValue(project.Capture.Status, "unknown"),
			Scope:      project.Capture.Scope,
			Complete:   project.Capture.Complete,
			Reason:     optionalString(project.Capture.Reason),
			Provenance: provenanceFromManifestRun(project.Capture.Run),
		},
	}
	if project.Evidence != nil {
		mapped.Evidence = &VisualProjectEvidence{
			Retained:   project.Evidence.Retained,
			Reason:     optionalString(project.Evidence.Reason),
			Refreshed:  optionalString(project.Evidence.Refreshed),
			Provenance: provenanceFromManifestRun(project.Evidence.Run),
		}
	}
	if project.Baseline != nil {
		baseline := mapManifestBaselineProject(*project.Baseline)
		mapped.Baseline = &VisualBaseline{
			Status:     baseline.Status,
			Label:      baseline.Label,
			Reason:     baseline.Reason,
			Provenance: baseline.Provenance,
		}
	}
	return mapped
}

func mapManifestRetention(retention *manifestRetention) *VisualRetention {
	mapped := &VisualRetention{
		Status:             retention.Status,
		Reason:             optionalString(retention.Reason),
		RetainedProjects:   nonNilStrings(retention.RetainedProjects),
		ExpiredProjects:    nonNilStrings(retention.ExpiredProjects),
		PrunedProjects:     nonNilStrings(retention.PrunedProjects),
		RetiredProjects:    []VisualRetiredProject{},
		SnapshotProvenance: provenanceFromManifestRun(retention.SnapshotRun),
	}
	if retention.MaxProjects > 0 {
		mapped.MaxProjects = intPtr(retention.MaxProjects)
	}
	if retention.MaxAgeDays > 0 {
		mapped.MaxAgeDays = intPtr(retention.MaxAgeDays)
	}
	for _, retired := range retention.RetiredProjects {
		mapped.RetiredProjects = append(mapped.RetiredProjects, VisualRetiredProject{
			App:       retired.App,
			RetiredAt: retired.RetiredAt,
			Reason:    optionalString(retired.Reason),
		})
	}
	return mapped
}

func nonNilStrings(values []string) []string {
	if len(values) == 0 {
		return []string{}
	}
	return append([]string{}, values...)
}

func baselineReasonForMappedStatus(status string, reason *string) *string {
	if status == "valid" {
		return nil
	}
	return reason
}

func nonEmptyValue(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func (builder *dashboardBuilder) visualWithoutEvidence() Visual {
	visual := defaultVisual()
	jobStatus, jobReason := builder.jobStatus(builder.visualJob())
	if jobStatus == "unknown" && strings.EqualFold(builder.evidence.Run.Conclusion, "cancelled") {
		visual.Capture = VisualCapture{Status: statusNotRun, Scope: "full", Complete: boolPtr(false)}
		visual.Reason = stringPtr("workflow run was cancelled before visual evidence completed")
		setVisualNotRun(&visual)
		return visual
	}
	capture, reason := missingCaptureForJob(jobStatus, jobReason)
	visual.Capture = capture
	visual.Reason = stringPtr(reason)
	setVisualNotRun(&visual)
	visual.Baseline.Status = "unavailable"
	visual.Baseline.Reason = stringPtr("visual baseline evidence is unavailable")
	return visual
}

func setVisualNotRun(visual *Visual) {
	visual.Comparison.Status = statusNotRun
	visual.Comparison.Complete = boolPtr(false)
	visual.Comparison.Comparable = boolPtr(false)
	visual.Comparison.Reason = visual.Reason
}

func missingCaptureForJob(jobStatus string, jobReason *string) (VisualCapture, string) {
	switch jobStatus {
	case "success":
		return VisualCapture{Status: "unknown", Scope: "unknown"}, "screenshot capture job succeeded but no visual manifest or evidence was published"
	case "failure":
		reason := "screenshot capture job failed and no visual evidence was published"
		if jobReason != nil {
			reason = *jobReason
		}
		return VisualCapture{Status: "failed", Scope: "full", Complete: boolPtr(false)}, reason
	case "skipped":
		return VisualCapture{Status: statusNotRun, Scope: "full", Complete: boolPtr(false)}, "screenshot capture job was skipped"
	case "cancelled":
		return VisualCapture{Status: statusNotRun, Scope: "full", Complete: boolPtr(false)}, "screenshot capture job was cancelled"
	default:
		return VisualCapture{Status: "unknown", Scope: "unknown"}, "visual report evidence is unavailable for this run"
	}
}

func visualFromManifest(manifest manifestDocument) Visual {
	label := strings.TrimSpace(manifest.Baseline.Label)
	baselineStatus, baselineReason := baselineStatusForLabel(label, manifest.Baseline.Reason)
	provenance := provenanceFromManifestRun(manifest.Baseline.Run)
	captureStatus, scope := manifestCaptureDefaults(manifest)
	comparisonStatus := manifestComparisonStatus(manifest)
	isComparable := comparisonStatus == "compared" && manifest.Comparison.Complete != nil && *manifest.Comparison.Complete
	status := comparisonStatus
	if status == "unknown" {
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
			Comparable: boolPtr(isComparable),
			Reason:     optionalString(manifest.Comparison.Reason),
		},
	}
}

func baselineStatusForLabel(label, reason string) (string, *string) {
	reason = strings.TrimSpace(reason)
	switch {
	case label == "":
		return "unavailable", stringPtr(nonEmptyReason(reason, "baseline label is unavailable"))
	case strings.HasPrefix(label, "none "):
		return "awaiting", stringPtr(nonEmptyReason(reason, "no trusted main baseline was available"))
	case strings.HasPrefix(label, "unavailable "):
		return "unavailable", stringPtr(nonEmptyReason(reason, "trusted main baseline artifact was unavailable"))
	default:
		return "valid", nil
	}
}

func provenanceFromManifestRun(run *manifestRun) *VisualProvenance {
	if run == nil {
		return nil
	}
	provenance := &VisualProvenance{
		RunID:      parseManifestRunID(run.RunID),
		RunURL:     run.RunURL,
		Commit:     run.Commit,
		Branch:     run.Branch,
		Status:     optionalString(run.Status),
		Scope:      optionalString(run.Scope),
		CapturedAt: optionalString(run.CapturedAt),
	}
	if run.Attempt > 0 {
		provenance.Attempt = intPtr(run.Attempt)
	}
	if run.PullRequest > 0 {
		provenance.PullRequest = intPtr(run.PullRequest)
	}
	return provenance
}

func parseManifestRunID(value any) *int64 {
	switch typed := value.(type) {
	case float64:
		if typed >= 0 {
			return int64Ptr(int64(typed))
		}
	case int:
		if typed >= 0 {
			return int64Ptr(int64(typed))
		}
	case int64:
		if typed >= 0 {
			return int64Ptr(typed)
		}
	case string:
		if parsed, ok := parseNonNegativeInt(typed); ok {
			return int64Ptr(parsed)
		}
	}
	return nil
}

func manifestCaptureDefaults(manifest manifestDocument) (string, string) {
	captureStatus := manifest.Capture.Status
	if captureStatus == "" {
		captureStatus = "unknown"
	}
	scope := manifest.Capture.Scope
	if scope == "" {
		scope = "unknown"
	}
	return captureStatus, scope
}

func manifestComparisonStatus(manifest manifestDocument) string {
	if manifest.Comparison.Status == "" {
		return "unknown"
	}
	return manifest.Comparison.Status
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
		builder.addDiagnostic(severity, code, message, stringPtr(builder.visualJob()), nil)
	}
	captureStatus := visual.Capture.Status
	if captureStatus != "succeeded" {
		severity := "warning"
		if captureStatus == "failed" {
			severity = "error"
		}
		builder.addDiagnostic(severity, "visual-capture-"+captureStatus, "Visual screenshot capture outcome is "+captureStatus+".", stringPtr(builder.visualJob()), nil)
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
		builder.addDiagnostic(severity, "visual-comparison-"+visual.Comparison.Status, message, stringPtr(builder.visualJob()), nil)
	}
}
