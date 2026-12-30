package screenshotreport

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"image/color"
)

type retentionProjectFixture struct {
	app          string
	entryStatus  string
	baselineRun  int64
	currentColor color.NRGBA
}

type retentionReportFixture struct {
	runID            int64
	attempt          int
	sha              string
	captureStatus    string
	captureScope     string
	captureComplete  bool
	projects         []retentionProjectFixture
	affectedProjects []string
}

func timeRFC(runID int64) string {
	return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(runID) * time.Minute).Format(time.RFC3339)
}

func writeRetentionReport(t *testing.T, dir string, fixture retentionReportFixture) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	runURL := fmt.Sprintf("https://github.com/example-org/example-app/actions/runs/%d", fixture.runID)
	currentRun := &RunProvenance{
		RunID:      fixture.runID,
		Attempt:    fixture.attempt,
		RunURL:     runURL,
		Commit:     fixture.sha,
		Branch:     "main",
		CapturedAt: timeRFC(fixture.runID),
		Status:     fixture.captureStatus,
		Scope:      fixture.captureScope,
	}
	complete := fixture.captureComplete
	manifest := Manifest{
		SchemaVersion: SchemaVersion,
		GeneratedAt:   timeRFC(fixture.runID),
		Current:       currentRun,
		Capture: &CaptureInfo{
			Status: fixture.captureStatus, Scope: fixture.captureScope, Complete: &complete,
			Run: currentRun,
		},
		Comparison: &ComparisonInfo{Status: "not-run", Complete: &complete},
		Entries:    []Entry{},
	}
	if fixture.captureStatus == "succeeded" {
		manifest.Comparison = &ComparisonInfo{Status: "compared", Complete: &complete}
	}
	for _, project := range fixture.projects {
		entry := Entry{
			Platform: PlatformWeb,
			App:      project.app,
			Device:   "desktop",
			State:    "ready",
			Status:   project.entryStatus,
			Images: Images{
				Current: fmt.Sprintf("images/current/%s/desktop/ready.png", project.app),
			},
		}
		writePNG(t, filepath.Join(dir, filepath.FromSlash(entry.Images.Current)), project.currentColor)
		switch project.entryStatus {
		case StatusChanged:
			entry.Images.Previous = fmt.Sprintf("images/previous/%s/desktop/ready.png", project.app)
			entry.Images.Diff = fmt.Sprintf("images/diff/%s/desktop/ready.png", project.app)
			entry.DiffPixels = 4
			entry.ComparisonPixels = 100
			writePNG(t, filepath.Join(dir, filepath.FromSlash(entry.Images.Previous)), testWhite)
			writePNG(t, filepath.Join(dir, filepath.FromSlash(entry.Images.Diff)), testBlack)
		case StatusNotCompared:
			entry.ComparisonStatus = "awaiting-baseline"
			entry.ComparisonReason = "no-prior-baseline"
		case StatusNew:
			// current only
		}
		manifest.Entries = append(manifest.Entries, entry)
		baseline := &Baseline{
			Label:        fmt.Sprintf("ci.yml run #%d", project.baselineRun),
			Workflow:     "ci.yml",
			ArtifactName: "shots",
			ArtifactID:   project.baselineRun,
			Run: &RunProvenance{
				RunID:      project.baselineRun,
				Attempt:    1,
				RunURL:     fmt.Sprintf("https://github.com/example-org/example-app/actions/runs/%d", project.baselineRun),
				Commit:     strings.Repeat("c", 40),
				Branch:     "main",
				CapturedAt: timeRFC(project.baselineRun),
				Status:     CaptureStatusSucceeded,
				Scope:      fixture.captureScope,
			},
		}
		if project.entryStatus == StatusNotCompared {
			baseline = &Baseline{
				Label:  fmt.Sprintf("none (no compatible baseline for %s)", project.app),
				Reason: BaselineReasonNoBaseline,
			}
		}
		manifest.Projects = append(manifest.Projects, ProjectVisual{
			App: project.app,
			Capture: ProjectCaptureInfo{
				Status: fixture.captureStatus, Scope: fixture.captureScope, Complete: &complete, Run: currentRun,
			},
			Evidence: &ProjectEvidence{Run: currentRun, Refreshed: "captured"},
			Baseline: baseline,
		})
		manifest.Expected = append(manifest.Expected, ExpectedScenario{
			Platform: PlatformWeb, App: project.app, Device: "desktop", State: "ready", Theme: "light",
		})
	}
	manifest.Summary = SummaryForEntries(manifest.Entries)
	if len(manifest.Projects) == 1 {
		manifest.Baseline = stripBaselineProjects(manifest.Projects[0].Baseline)
	} else if len(manifest.Projects) > 1 {
		projects := make([]ProjectBaseline, 0, len(manifest.Projects))
		for _, project := range manifest.Projects {
			status := BaselineStatusAvailable
			if project.Baseline != nil && project.Baseline.Run == nil &&
				strings.HasPrefix(project.Baseline.Label, "none ") {
				status = BaselineStatusAwaiting
			}
			projects = append(projects, ProjectBaseline{
				App: project.App, Status: status,
				Label: project.Baseline.Label, Reason: project.Baseline.Reason,
				Workflow:     project.Baseline.Workflow,
				ArtifactName: project.Baseline.ArtifactName, ArtifactID: project.Baseline.ArtifactID,
				Run: project.Baseline.Run,
			})
		}
		manifest.Baseline = &Baseline{Label: baselineScopedMixedLabel, Reason: "mixed-baselines", Projects: projects}
	} else {
		manifest.Baseline = &Baseline{Label: "unavailable (visual capture not run)", Reason: BaselineReasonNoBaseline}
	}
	if err := manifest.Validate(); err != nil {
		t.Fatalf("fixture manifest invalid: %v", err)
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ManifestFileName), append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	document := dashboardDocument("Retention fixture", fixture.sha, "success", "success")
	document["generatedAt"] = timeRFC(fixture.runID)
	run := document["run"].(map[string]any)
	run["id"] = fixture.runID
	run["attempt"] = fixture.attempt
	run["url"] = runURL
	candidate := document["candidate"].(map[string]any)
	candidate["sha"] = fixture.sha
	candidate["ref"] = "main"
	candidate["pullRequest"] = nil
	visual := document["visual"].(map[string]any)
	visual["status"] = fixture.captureStatus
	visual["scope"] = fixture.captureScope
	visual["capture"] = map[string]any{
		"status": fixture.captureStatus, "scope": fixture.captureScope, "complete": fixture.captureComplete,
	}
	scope := document["scope"].(map[string]any)
	if fixture.affectedProjects != nil {
		scope["mode"] = "affected"
		for _, key := range []string{"incremental", "cumulative"} {
			side := scope[key].(map[string]any)
			side["affectedProjects"] = append([]string{}, fixture.affectedProjects...)
			side["affectedProjectCount"] = len(fixture.affectedProjects)
			side["affectedProjectsKnown"] = true
		}
	} else {
		scope["mode"] = "full"
		scope["reason"] = "repository-ci"
		for _, key := range []string{"incremental", "cumulative"} {
			side := scope[key].(map[string]any)
			side["mode"] = "full"
			side["reason"] = "no-affected-task-graph"
			side["affectedProjects"] = []string{}
			side["affectedProjectCount"] = nil
			side["affectedProjectsKnown"] = false
		}
	}
	writeDashboardReport(t, dir, document)
}

func assembleRetention(t *testing.T, root, site string, report retentionReportFixture, mutate func(*AssembleOptions)) (string, AssembleOptions) {
	t.Helper()
	reportDir := filepath.Join(root, fmt.Sprintf("report-%d-%d", report.runID, report.attempt))
	writeRetentionReport(t, reportDir, report)
	output := filepath.Join(root, fmt.Sprintf("site-%d-%d", report.runID, report.attempt))
	if _, err := os.Stat(output); err == nil {
		_ = os.RemoveAll(output)
	}
	opts := AssembleOptions{
		Site: site, Report: reportDir, Output: output,
		Kind: "nightly", UpdatedAt: RetentionTestUpdatedAt(report.runID), RetainVisual: true,
	}
	if mutate != nil {
		mutate(&opts)
	}
	if err := AssembleSite(opts); err != nil {
		t.Fatalf("assemble run %d attempt %d failed: %v", report.runID, report.attempt, err)
	}
	return output, opts
}

func RetentionTestUpdatedAt(runID int64) time.Time {
	return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(runID) * time.Minute)
}

func loadManifestForTest(t *testing.T, site string) Manifest {
	t.Helper()
	manifest, err := LoadManifest(filepath.Join(site, "nightly", ManifestFileName))
	if err != nil {
		t.Fatal(err)
	}
	return manifest
}

func numericIDEquals(value any, want int64) bool {
	parsed, ok := runIDInt64(value)
	return ok && parsed == want
}

func assertProjectEvidence(t *testing.T, manifest Manifest, app string, retained bool, runID int64, reason string) ProjectVisual {
	t.Helper()
	for _, project := range manifest.Projects {
		if project.App != app {
			continue
		}
		if project.Evidence == nil {
			t.Fatalf("project %s missing evidence: %+v", app, project)
		}
		if project.Evidence.Retained != retained {
			t.Fatalf("project %s retained = %v, want %v", app, project.Evidence.Retained, retained)
		}
		if project.Evidence.Run == nil || !numericIDEquals(project.Evidence.Run.RunID, runID) {
			t.Fatalf("project %s evidence run = %+v, want %d", app, project.Evidence.Run, runID)
		}
		if reason != "" && project.Evidence.Reason != reason {
			t.Fatalf("project %s evidence reason = %q, want %q", app, project.Evidence.Reason, reason)
		}
		return project
	}
	t.Fatalf("project %s not found in %+v", app, manifest.Projects)
	return ProjectVisual{}
}

func dashboardJSONForTest(t *testing.T, site string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(site, "nightly", DashboardFileName))
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	return document
}

func TestRetentionSequenceA_B_C_DPreservesPerProjectEvidence(t *testing.T) {
	root := t.TempDir()
	// Run A captures alpha only.
	runA := retentionReportFixture{
		runID: 100, attempt: 1, sha: strings.Repeat("a", 40),
		captureStatus: "succeeded", captureScope: "affected", captureComplete: true,
		projects:         []retentionProjectFixture{{app: "alpha", entryStatus: StatusChanged, baselineRun: 80, currentColor: testBlack}},
		affectedProjects: []string{"alpha"},
	}
	site, _ := assembleRetention(t, root, "", runA, nil)
	manifestA := loadManifestForTest(t, site)
	if len(manifestA.Entries) != 1 || manifestA.Entries[0].App != "alpha" || manifestA.Retention.Status != RetentionStatusNone {
		t.Fatalf("run A manifest = %+v", manifestA)
	}
	assertProjectEvidence(t, manifestA, "alpha", false, 100, "")
	if _, err := os.Stat(filepath.Join(site, "nightly", VisualStateFileName)); err != nil {
		t.Fatalf("state missing after run A: %v", err)
	}

	// Run B captures beta, retaining alpha without pretending alpha was captured in B.
	runB := retentionReportFixture{
		runID: 101, attempt: 1, sha: strings.Repeat("b", 40),
		captureStatus: "succeeded", captureScope: "affected", captureComplete: true,
		projects:         []retentionProjectFixture{{app: "beta", entryStatus: StatusNew, baselineRun: 81, currentColor: testWhite}},
		affectedProjects: []string{"beta"},
	}
	site, _ = assembleRetention(t, root, site, runB, nil)
	manifestB := loadManifestForTest(t, site)
	if len(manifestB.Entries) != 2 || !numericIDEquals(manifestB.Current.RunID, 101) {
		t.Fatalf("run B manifest entries=%+v current=%+v", manifestB.Entries, manifestB.Current)
	}
	alphaB := assertProjectEvidence(t, manifestB, "alpha", true, 100, "current-capture-not-affected")
	if alphaB.Capture.Status != CaptureStatusNotAffected {
		t.Fatalf("alpha capture = %+v", alphaB.Capture)
	}
	betaB := assertProjectEvidence(t, manifestB, "beta", false, 101, "")
	if betaB.Capture.Status != CaptureStatusSucceeded {
		t.Fatalf("beta capture = %+v", betaB.Capture)
	}
	if manifestB.Baseline == nil || manifestB.Baseline.Run != nil || len(manifestB.Baseline.Projects) != 2 ||
		!numericIDEquals(manifestB.Baseline.Projects[0].Run.RunID, 80) || !numericIDEquals(manifestB.Baseline.Projects[1].Run.RunID, 81) {
		t.Fatalf("mixed baseline = %+v", manifestB.Baseline)
	}
	for _, asset := range []string{
		"images/current/alpha/desktop/ready.png",
		"images/previous/alpha/desktop/ready.png",
		"images/diff/alpha/desktop/ready.png",
		"images/current/beta/desktop/ready.png",
	} {
		if _, err := os.Stat(filepath.Join(site, "nightly", filepath.FromSlash(asset))); err != nil {
			t.Errorf("retained/current asset missing %s: %v", asset, err)
		}
	}
	// Exact baseline/capture provenance for retained alpha is unchanged.
	for _, project := range manifestB.Projects {
		if project.App != "alpha" {
			continue
		}
		if project.Baseline == nil || project.Baseline.Run == nil || !numericIDEquals(project.Baseline.Run.RunID, 80) ||
			project.Baseline.ArtifactID != 80 || project.Baseline.Run.Attempt != 1 {
			t.Fatalf("alpha retained baseline provenance changed: %+v", project.Baseline)
		}
	}

	// Run C skips E2E entirely; both projects remain, current run is C and
	// historical evidence is never attributed to C.
	runC := retentionReportFixture{
		runID: 102, attempt: 1, sha: strings.Repeat("c", 40),
		captureStatus: "not-run", captureScope: "unknown", captureComplete: false,
	}
	site, _ = assembleRetention(t, root, site, runC, nil)
	manifestC := loadManifestForTest(t, site)
	if len(manifestC.Entries) != 2 || !numericIDEquals(manifestC.Current.RunID, 102) {
		t.Fatalf("run C manifest = %+v", manifestC)
	}
	if manifestC.Capture.Status != CaptureStatusNotRun || !numericIDEquals(manifestC.Capture.Run.RunID, 102) {
		t.Fatalf("run C current capture = %+v", manifestC.Capture)
	}
	assertProjectEvidence(t, manifestC, "alpha", true, 100, "current-capture-skipped")
	assertProjectEvidence(t, manifestC, "beta", true, 101, "current-capture-skipped")
	for _, app := range []string{"alpha", "beta"} {
		for _, project := range manifestC.Projects {
			if project.App == app && project.Capture.Status != CaptureStatusNotRun {
				t.Fatalf("project %s capture = %+v", app, project.Capture)
			}
		}
	}
	if manifestC.Retention == nil || len(manifestC.Retention.RetainedProjects) != 2 {
		t.Fatalf("run C retention = %+v", manifestC.Retention)
	}
	dashboardC := dashboardJSONForTest(t, site)
	runCdoc := dashboardC["run"].(map[string]any)
	if runCdoc["id"].(float64) != 102 {
		t.Fatalf("latest dashboard is not run C: %+v", runCdoc)
	}
	visualC := dashboardC["visual"].(map[string]any)
	if visualC["retention"].(map[string]any)["status"] != RetentionStatusApplied ||
		len(visualC["projects"].([]any)) != 2 {
		t.Fatalf("dashboard retention = %+v", visualC)
	}

	// Run D captures alpha again, replacing alpha's evidence/baseline while beta
	// stays retained with its original provenance.
	runD := retentionReportFixture{
		runID: 103, attempt: 1, sha: strings.Repeat("d", 40),
		captureStatus: "succeeded", captureScope: "affected", captureComplete: true,
		projects:         []retentionProjectFixture{{app: "alpha", entryStatus: StatusChanged, baselineRun: 82, currentColor: testWhite}},
		affectedProjects: []string{"alpha"},
	}
	site, _ = assembleRetention(t, root, site, runD, nil)
	manifestD := loadManifestForTest(t, site)
	alphaD := assertProjectEvidence(t, manifestD, "alpha", false, 103, "")
	if alphaD.Baseline == nil || !numericIDEquals(alphaD.Baseline.Run.RunID, 82) {
		t.Fatalf("alpha refreshed baseline = %+v", alphaD.Baseline)
	}
	betaD := assertProjectEvidence(t, manifestD, "beta", true, 101, "current-capture-not-affected")
	if betaD.Baseline == nil || !numericIDEquals(betaD.Baseline.Run.RunID, 81) {
		t.Fatalf("beta retained baseline = %+v", betaD.Baseline)
	}
	if len(manifestD.Entries) != 2 {
		t.Fatalf("run D entries = %+v", manifestD.Entries)
	}
	if manifestD.Retention == nil || len(manifestD.Retention.RetainedProjects) != 1 || manifestD.Retention.RetainedProjects[0] != "beta" {
		t.Fatalf("run D retention = %+v", manifestD.Retention)
	}
	for _, asset := range []string{
		"images/current/alpha/desktop/ready.png",
		"images/previous/alpha/desktop/ready.png",
		"images/diff/alpha/desktop/ready.png",
		"images/current/beta/desktop/ready.png",
	} {
		if _, err := os.Stat(filepath.Join(site, "nightly", filepath.FromSlash(asset))); err != nil {
			t.Errorf("run D asset missing %s: %v", asset, err)
		}
	}
	if meta := loadReportMeta(filepath.Join(site, "nightly")); meta.RunID != 103 || len(meta.RetainedProjects) != 1 {
		t.Fatalf("run D meta = %+v", meta)
	}
}

func TestRetentionRetainsPreviousEvidenceOnFailedPartialEmptyAndCorruptCaptures(t *testing.T) {
	root := t.TempDir()
	base := retentionReportFixture{
		runID: 200, attempt: 1, sha: strings.Repeat("a", 40),
		captureStatus: "succeeded", captureScope: "affected", captureComplete: true,
		projects:         []retentionProjectFixture{{app: "alpha", entryStatus: StatusChanged, baselineRun: 150, currentColor: testBlack}},
		affectedProjects: []string{"alpha"},
	}
	site, _ := assembleRetention(t, root, "", base, nil)
	if state, found, err := loadPreviousVisualState(filepath.Join(site, "nightly")); err != nil || !found || len(state.Projects) != 1 {
		t.Fatalf("state after base run: found=%v err=%v state=%+v", found, err, state)
	}

	cases := []struct {
		name       string
		fixture    retentionReportFixture
		corrupt    bool
		wantStatus string
		wantReason string
	}{
		{
			name: "failed",
			fixture: retentionReportFixture{
				runID: 201, attempt: 1, sha: strings.Repeat("b", 40),
				captureStatus: "failed", captureScope: "affected", captureComplete: false,
				projects:         []retentionProjectFixture{{app: "alpha", entryStatus: StatusChanged, baselineRun: 151, currentColor: testWhite}},
				affectedProjects: []string{"alpha"},
			},
			wantStatus: CaptureStatusFailed, wantReason: "failed",
		},
		{
			name: "partial",
			fixture: retentionReportFixture{
				runID: 202, attempt: 1, sha: strings.Repeat("c", 40),
				captureStatus: "partial", captureScope: "affected", captureComplete: false,
				projects:         []retentionProjectFixture{{app: "alpha", entryStatus: StatusChanged, baselineRun: 152, currentColor: testWhite}},
				affectedProjects: []string{"alpha"},
			},
			wantStatus: CaptureStatusPartial, wantReason: "current-capture-partial",
		},
		{
			name: "empty",
			fixture: retentionReportFixture{
				runID: 203, attempt: 1, sha: strings.Repeat("d", 40),
				captureStatus: "succeeded", captureScope: "affected", captureComplete: true,
				projects:         []retentionProjectFixture{{app: "alpha", entryStatus: StatusNew, baselineRun: 153, currentColor: testWhite}},
				affectedProjects: []string{"alpha"},
			},
			corrupt:    true,
			wantStatus: CaptureStatusFailed, wantReason: "invalid-current-evidence",
		},
	}
	currentSite := site
	// Failed and partial captures preserve the previous valid project report.
	for _, testCase := range cases[:2] {
		t.Run(testCase.name, func(t *testing.T) {
			next, _ := assembleRetention(t, root, currentSite, testCase.fixture, nil)
			manifest := loadManifestForTest(t, next)
			project := assertProjectEvidence(t, manifest, "alpha", true, 200, "")
			if project.Capture.Status != testCase.wantStatus {
				t.Fatalf("capture = %+v", project.Capture)
			}
			if len(manifest.Entries) != 1 || manifest.Entries[0].App != "alpha" {
				t.Fatalf("previous evidence not preserved: %+v", manifest.Entries)
			}
			if project.Baseline == nil || !numericIDEquals(project.Baseline.Run.RunID, 150) {
				t.Fatalf("previous baseline not preserved: %+v", project.Baseline)
			}
		})
	}

	// Failed capture in a real report with no project entries still preserves alpha.
	emptyCurrent := retentionReportFixture{
		runID: 204, attempt: 1, sha: strings.Repeat("e", 40),
		captureStatus: "succeeded", captureScope: "full", captureComplete: true,
	}
	emptySite, _ := assembleRetention(t, root, site, emptyCurrent, nil)
	manifestEmpty := loadManifestForTest(t, emptySite)
	if len(manifestEmpty.Entries) != 1 || manifestEmpty.Entries[0].App != "alpha" {
		t.Fatalf("empty current capture dropped retained evidence: %+v", manifestEmpty.Entries)
	}
	projectEmpty := assertProjectEvidence(t, manifestEmpty, "alpha", true, 200, "")
	if projectEmpty.Capture.Status != CaptureStatusUnknown || projectEmpty.Capture.Reason != "project-not-captured" {
		t.Fatalf("missing project capture status = %+v", projectEmpty.Capture)
	}

	// Corrupt current PNG is rejected and previous evidence is retained.
	corruptSiteRoot := filepath.Join(root, "corrupt-site")
	corruptReport := filepath.Join(root, "corrupt-report")
	writeRetentionReport(t, corruptReport, correlationFixture(205, 400))
	if err := os.WriteFile(filepath.Join(corruptReport, "images", "current", "alpha", "desktop", "ready.png"), []byte("not-a-png"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := AssembleSite(AssembleOptions{
		Site: site, Report: corruptReport, Output: corruptSiteRoot, Kind: "nightly",
		UpdatedAt: RetentionTestUpdatedAt(205), RetainVisual: true,
	}); err != nil {
		t.Fatal(err)
	}
	manifestCorrupt := loadManifestForTest(t, corruptSiteRoot)
	projectCorrupt := assertProjectEvidence(t, manifestCorrupt, "alpha", true, 200, "")
	if projectCorrupt.Capture.Status != CaptureStatusFailed || projectCorrupt.Capture.Reason != "invalid-current-evidence" {
		t.Fatalf("corrupt capture status = %+v", projectCorrupt.Capture)
	}
	if _, err := os.Stat(filepath.Join(corruptSiteRoot, "nightly", "images", "current", "alpha", "desktop", "ready.png")); err != nil {
		t.Fatalf("retained alpha asset missing: %v", err)
	}
}

func correlationFixture(runID, baselineRun int64) retentionReportFixture {
	return retentionReportFixture{
		runID: runID, attempt: 1, sha: strings.Repeat("f", 40),
		captureStatus: "succeeded", captureScope: "affected", captureComplete: true,
		projects:         []retentionProjectFixture{{app: "alpha", entryStatus: StatusChanged, baselineRun: baselineRun, currentColor: testWhite}},
		affectedProjects: []string{"alpha"},
	}
}

func TestRetentionInvalidSnapshotStateFailsClosedAndSurfacesDiagnostic(t *testing.T) {
	root := t.TempDir()
	site, _ := assembleRetention(t, root, "", correlationFixture(300, 250), nil)
	statePath := filepath.Join(site, "nightly", VisualStateFileName)
	data, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]any
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	state["projects"].([]any)[0].(map[string]any)["capturedAt"] = "tampered"
	// Tampering checksum/path must invalidate the snapshot.
	state["projects"].([]any)[0].(map[string]any)["assets"].([]any)[0].(map[string]any)["sha256"] = strings.Repeat("0", 64)
	tampered, _ := json.Marshal(state)
	if err := os.WriteFile(statePath, tampered, 0o644); err != nil {
		t.Fatal(err)
	}
	skipped := retentionReportFixture{
		runID: 301, attempt: 1, sha: strings.Repeat("b", 40),
		captureStatus: "not-run", captureScope: "unknown", captureComplete: false,
	}
	next, _ := assembleRetention(t, root, site, skipped, nil)
	manifest := loadManifestForTest(t, next)
	if manifest.Retention == nil || manifest.Retention.Status != RetentionStatusUnavailable || manifest.Retention.Reason != RetentionReasonInvalidState {
		t.Fatalf("retention diagnostic = %+v", manifest.Retention)
	}
	if len(manifest.Entries) != 0 || len(manifest.Projects) != 0 {
		t.Fatalf("invalid snapshot must not restore evidence: %+v", manifest)
	}
	if !numericIDEquals(manifest.Current.RunID, 301) || manifest.Capture.Status != CaptureStatusNotRun {
		t.Fatalf("latest dashboard/current provenance lost: %+v %+v", manifest.Current, manifest.Capture)
	}
	dashboard := dashboardJSONForTest(t, next)
	visual := dashboard["visual"].(map[string]any)
	if visual["retention"].(map[string]any)["status"] != RetentionStatusUnavailable {
		t.Fatalf("dashboard retention diagnostic missing: %+v", visual)
	}
	if dashboard["run"].(map[string]any)["id"].(float64) != 301 {
		t.Fatalf("latest dashboard not preserved: %+v", dashboard)
	}
}

func TestRetentionExplicitRetirementExpiryAndBounds(t *testing.T) {
	root := t.TempDir()
	runA := retentionReportFixture{
		runID: 400, attempt: 1, sha: strings.Repeat("a", 40),
		captureStatus: "succeeded", captureScope: "affected", captureComplete: true,
		projects: []retentionProjectFixture{
			{app: "alpha", entryStatus: StatusChanged, baselineRun: 350, currentColor: testBlack},
			{app: "beta", entryStatus: StatusUnchanged, baselineRun: 351, currentColor: testWhite},
		},
		affectedProjects: []string{"alpha", "beta"},
	}
	site, _ := assembleRetention(t, root, "", runA, nil)

	// Retire beta explicitly.
	retireSite, _ := assembleRetention(t, root, site, retentionReportFixture{
		runID: 401, attempt: 1, sha: strings.Repeat("b", 40),
		captureStatus: "not-run", captureScope: "unknown", captureComplete: false,
	}, func(opts *AssembleOptions) {
		opts.RetireProjects = []string{"beta"}
	})
	manifestRetire := loadManifestForTest(t, retireSite)
	if len(manifestRetire.Entries) != 1 || manifestRetire.Entries[0].App != "alpha" {
		t.Fatalf("retired project entries remained: %+v", manifestRetire.Entries)
	}
	if len(manifestRetire.Retention.RetiredProjects) != 1 || manifestRetire.Retention.RetiredProjects[0].App != "beta" {
		t.Fatalf("retirement audit = %+v", manifestRetire.Retention)
	}
	if _, err := os.Stat(filepath.Join(retireSite, "nightly", "images", "current", "beta")); !os.IsNotExist(err) {
		t.Fatalf("retired project assets should not be retained: %v", err)
	}

	// A newer capture reactivates beta; an older attempt cannot resurrect a retired project.
	reactivateSite, _ := assembleRetention(t, root, retireSite, retentionReportFixture{
		runID: 402, attempt: 1, sha: strings.Repeat("c", 40),
		captureStatus: "succeeded", captureScope: "affected", captureComplete: true,
		projects:         []retentionProjectFixture{{app: "beta", entryStatus: StatusNew, baselineRun: 352, currentColor: testWhite}},
		affectedProjects: []string{"beta"},
	}, nil)
	manifestReactivate := loadManifestForTest(t, reactivateSite)
	if len(manifestReactivate.Entries) != 2 {
		t.Fatalf("reactivated beta missing: %+v", manifestReactivate.Entries)
	}

	// Max project bound prunes oldest by provenance deterministically.
	prunedSite, _ := assembleRetention(t, root, reactivateSite, retentionReportFixture{
		runID: 403, attempt: 1, sha: strings.Repeat("d", 40),
		captureStatus: "not-run", captureScope: "unknown", captureComplete: false,
	}, func(opts *AssembleOptions) {
		opts.MaxRetainedProjects = 1
	})
	manifestPruned := loadManifestForTest(t, prunedSite)
	if len(manifestPruned.Projects) != 1 || len(manifestPruned.Retention.PrunedProjects) != 1 {
		t.Fatalf("bounded project retention = %+v retention=%+v", manifestPruned.Projects, manifestPruned.Retention)
	}

	// Age expiry drops retained evidence while still publishing the latest dashboard.
	expiredSite, _ := assembleRetention(t, root, reactivateSite, retentionReportFixture{
		runID: 404, attempt: 1, sha: strings.Repeat("e", 40),
		captureStatus: "not-run", captureScope: "unknown", captureComplete: false,
	}, func(opts *AssembleOptions) {
		opts.UpdatedAt = RetentionTestUpdatedAt(404).Add(31 * 24 * time.Hour)
		opts.MaxRetainedAgeDays = 30
	})
	manifestExpired := loadManifestForTest(t, expiredSite)
	if len(manifestExpired.Entries) != 0 || len(manifestExpired.Retention.ExpiredProjects) != 2 {
		t.Fatalf("expired retention = entries %+v retention %+v", manifestExpired.Entries, manifestExpired.Retention)
	}
	if !numericIDEquals(manifestExpired.Current.RunID, 404) || dashboardJSONForTest(t, expiredSite)["run"].(map[string]any)["id"].(float64) != 404 {
		t.Fatalf("latest dashboard missing after expiry")
	}
}

func TestRetentionRejectsStaleOlderAttemptsAndOlderRuns(t *testing.T) {
	root := t.TempDir()
	site, _ := assembleRetention(t, root, "", retentionReportFixture{
		runID: 500, attempt: 2, sha: strings.Repeat("a", 40),
		captureStatus: "succeeded", captureScope: "affected", captureComplete: true,
		projects:         []retentionProjectFixture{{app: "alpha", entryStatus: StatusChanged, baselineRun: 450, currentColor: testBlack}},
		affectedProjects: []string{"alpha"},
	}, nil)
	beforeMeta := loadReportMeta(filepath.Join(site, "nightly"))
	beforeManifest, err := os.ReadFile(filepath.Join(site, "nightly", ManifestFileName))
	if err != nil {
		t.Fatal(err)
	}

	// Same run, older attempt arrives late and must not overwrite newer evidence.
	olderAttempt := retentionReportFixture{
		runID: 500, attempt: 1, sha: strings.Repeat("b", 40),
		captureStatus: "succeeded", captureScope: "affected", captureComplete: true,
		projects:         []retentionProjectFixture{{app: "alpha", entryStatus: StatusNew, baselineRun: 451, currentColor: testWhite}},
		affectedProjects: []string{"alpha"},
	}
	afterOlder, _ := assembleRetention(t, root, site, olderAttempt, nil)
	afterMeta := loadReportMeta(filepath.Join(afterOlder, "nightly"))
	afterManifest, err := os.ReadFile(filepath.Join(afterOlder, "nightly", ManifestFileName))
	if err != nil {
		t.Fatal(err)
	}
	if afterMeta.RunID != beforeMeta.RunID || afterMeta.RunAttempt != beforeMeta.RunAttempt || afterMeta.CandidateSha != beforeMeta.CandidateSha {
		t.Fatalf("stale attempt overwrote meta: before=%+v after=%+v", beforeMeta, afterMeta)
	}
	if string(afterManifest) != string(beforeManifest) {
		t.Fatalf("stale attempt overwrote manifest")
	}
	if beforeManifest == nil {
		t.Fatal("unreachable")
	}

	// Older run arriving after a newer run is also preserved as a no-op.
	olderRun := retentionReportFixture{
		runID: 499, attempt: 9, sha: strings.Repeat("c", 40),
		captureStatus: "succeeded", captureScope: "affected", captureComplete: true,
		projects:         []retentionProjectFixture{{app: "alpha", entryStatus: StatusNew, baselineRun: 452, currentColor: testWhite}},
		affectedProjects: []string{"alpha"},
	}
	afterOlderRun, _ := assembleRetention(t, root, afterOlder, olderRun, nil)
	if meta := loadReportMeta(filepath.Join(afterOlderRun, "nightly")); meta.RunID != 500 || meta.RunAttempt != 2 {
		t.Fatalf("stale run overwrote target: %+v", meta)
	}
}

func TestAssemblePRNeverCreatesRetentionStateAndPreservesNightly(t *testing.T) {
	root := t.TempDir()
	site, _ := assembleRetention(t, root, "", retentionReportFixture{
		runID: 600, attempt: 1, sha: strings.Repeat("a", 40),
		captureStatus: "succeeded", captureScope: "affected", captureComplete: true,
		projects:         []retentionProjectFixture{{app: "alpha", entryStatus: StatusUnchanged, baselineRun: 550, currentColor: testBlack}},
		affectedProjects: []string{"alpha"},
	}, nil)
	prDir := filepath.Join(root, "pr-report")
	writeRetentionReport(t, prDir, retentionReportFixture{
		runID: 601, attempt: 1, sha: strings.Repeat("b", 40),
		captureStatus: "not-run", captureScope: "unknown", captureComplete: false,
	})
	prSite := filepath.Join(root, "pr-site")
	if err := AssembleSite(AssembleOptions{
		Site: site, Report: prDir, Output: prSite, Kind: "pr", PRNumber: 42,
		RetainVisual: true, UpdatedAt: RetentionTestUpdatedAt(601),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(prSite, "pr", "42", VisualStateFileName)); !os.IsNotExist(err) {
		t.Fatalf("PR report must not persist trusted visual state: %v", err)
	}
	if _, err := os.Stat(filepath.Join(prSite, "nightly", VisualStateFileName)); err != nil {
		t.Fatalf("PR assembly must preserve nightly state: %v", err)
	}
	if _, err := os.Stat(filepath.Join(prSite, "pr", "42", "manifest.json")); err != nil {
		t.Fatalf("PR manifest missing: %v", err)
	}
}

func TestAssembleLegacyVisualSnapshotRetainsWithoutStateFile(t *testing.T) {
	root := t.TempDir()
	legacySite := filepath.Join(root, "legacy-site")
	legacyReport := filepath.Join(root, "legacy-report")
	writeRetentionReport(t, legacyReport, correlationFixture(700, 650))
	legacyManifestPath := filepath.Join(legacyReport, ManifestFileName)
	legacyManifest, err := LoadManifest(legacyManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a pre-retention snapshot: no projects/retention/current/dashboard.
	legacyManifest.Projects = nil
	legacyManifest.Retention = nil
	legacyManifest.Current = nil
	legacyManifest.Capture = nil
	legacyManifest.Comparison = nil
	if err := writeManifest(filepath.Join(legacyReport, ManifestFileName), legacyManifest); err != nil {
		t.Fatal(err)
	}
	if err := AssembleSite(AssembleOptions{
		Report: legacyReport, Output: legacySite, Kind: "nightly",
		UpdatedAt: RetentionTestUpdatedAt(700),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(legacySite, "nightly", VisualStateFileName)); !os.IsNotExist(err) {
		t.Fatalf("legacy assembly without retention should not write state")
	}
	next, _ := assembleRetention(t, root, legacySite, retentionReportFixture{
		runID: 701, attempt: 1, sha: strings.Repeat("b", 40),
		captureStatus: "not-run", captureScope: "unknown", captureComplete: false,
	}, nil)
	manifest := loadManifestForTest(t, next)
	if len(manifest.Entries) != 1 || manifest.Entries[0].App != "alpha" {
		t.Fatalf("legacy retained evidence missing: %+v", manifest.Entries)
	}
	project := assertProjectEvidence(t, manifest, "alpha", true, 700, "current-capture-skipped")
	if project.Baseline == nil || !numericIDEquals(project.Baseline.Run.RunID, 650) {
		t.Fatalf("legacy baseline missing: %+v", project.Baseline)
	}
	if _, err := os.Stat(filepath.Join(next, "nightly", VisualStateFileName)); err != nil {
		t.Fatalf("state missing after legacy migration: %v", err)
	}
}

func TestRetentionDistinguishesAffectedMissingFromUnaffected(t *testing.T) {
	root := t.TempDir()
	base := retentionReportFixture{
		runID: 800, attempt: 1, sha: strings.Repeat("a", 40),
		captureStatus: "succeeded", captureScope: "affected", captureComplete: true,
		projects:         []retentionProjectFixture{{app: "alpha", entryStatus: StatusChanged, baselineRun: 750, currentColor: testBlack}},
		affectedProjects: []string{"alpha"},
	}
	site, _ := assembleRetention(t, root, "", base, nil)

	// beta is affected and captured; alpha is also affected but missing from the
	// successful capture. It must be reported partial/affected-project-not-captured,
	// not as unaffected.
	missingAffected := retentionReportFixture{
		runID: 801, attempt: 1, sha: strings.Repeat("b", 40),
		captureStatus: "succeeded", captureScope: "affected", captureComplete: true,
		projects:         []retentionProjectFixture{{app: "beta", entryStatus: StatusNew, baselineRun: 751, currentColor: testWhite}},
		affectedProjects: []string{"alpha", "beta"},
	}
	site, _ = assembleRetention(t, root, site, missingAffected, nil)
	manifest := loadManifestForTest(t, site)
	alpha := assertProjectEvidence(t, manifest, "alpha", true, 800, "affected-project-not-captured")
	if alpha.Capture.Status != CaptureStatusPartial || alpha.Capture.Reason != "affected-project-not-captured" {
		t.Fatalf("affected missing capture = %+v", alpha.Capture)
	}
	beta := assertProjectEvidence(t, manifest, "beta", false, 801, "")
	if beta.Capture.Status != CaptureStatusSucceeded {
		t.Fatalf("captured beta status = %+v", beta.Capture)
	}

	// gamma is known to be unaffected and missing; it is retained as not-affected.
	unaffected := retentionReportFixture{
		runID: 802, attempt: 1, sha: strings.Repeat("c", 40),
		captureStatus: "succeeded", captureScope: "affected", captureComplete: true,
		projects:         []retentionProjectFixture{{app: "beta", entryStatus: StatusUnchanged, baselineRun: 752, currentColor: testWhite}},
		affectedProjects: []string{"beta"},
	}
	next, _ := assembleRetention(t, root, site, unaffected, nil)
	manifest = loadManifestForTest(t, next)
	alpha = assertProjectEvidence(t, manifest, "alpha", true, 800, "current-capture-not-affected")
	if alpha.Capture.Status != CaptureStatusNotAffected {
		t.Fatalf("unaffected capture = %+v", alpha.Capture)
	}
}

func TestRetentionPreservesDistinctCaptureStatuses(t *testing.T) {
	cases := []struct {
		name       string
		capture    ProjectCaptureInfo
		invalid    string
		wantStatus string
		wantReason string
	}{
		{"skipped", ProjectCaptureInfo{Status: CaptureStatusNotRun}, retentionReasonCaptureSkipped, CaptureStatusNotRun, retentionReasonCaptureSkipped},
		{"failed", ProjectCaptureInfo{Status: CaptureStatusFailed}, retentionReasonCaptureFailed, CaptureStatusFailed, retentionReasonCaptureFailed},
		{"partial", ProjectCaptureInfo{Status: CaptureStatusPartial}, retentionReasonCapturePartial, CaptureStatusPartial, retentionReasonCapturePartial},
		{"unknown", ProjectCaptureInfo{Status: CaptureStatusUnknown}, retentionReasonCaptureUnknown, CaptureStatusUnknown, retentionReasonCaptureUnknown},
		{"not-affected", ProjectCaptureInfo{Status: CaptureStatusNotAffected}, retentionReasonNotAffected, CaptureStatusNotAffected, retentionReasonNotAffected},
		{"invalid-succeeded", ProjectCaptureInfo{Status: CaptureStatusSucceeded}, retentionReasonInvalidEvidence, CaptureStatusFailed, retentionReasonInvalidEvidence},
		{"incomplete-succeeded", ProjectCaptureInfo{Status: CaptureStatusSucceeded, Complete: boolPtr(false)}, retentionReasonCapturePartial, CaptureStatusPartial, retentionReasonCapturePartial},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := normalizeInvalidProjectCapture(testCase.capture, testCase.invalid)
			if got.Status != testCase.wantStatus || got.Reason != testCase.wantReason {
				t.Fatalf("normalize = %+v, want status=%s reason=%s", got, testCase.wantStatus, testCase.wantReason)
			}
			if got.Status != CaptureStatusUnknown && (got.Complete == nil || *got.Complete) {
				t.Fatalf("normalized %s capture must be incomplete: %+v", testCase.name, got)
			}
		})
	}

	// Missing project capture-status derivation keeps each status distinct.
	missingCases := []struct {
		name       string
		global     string
		scope      string
		affected   map[string]bool
		known      bool
		app        string
		wantStatus string
		wantReason string
	}{
		{"affected-missing", CaptureStatusSucceeded, "affected", map[string]bool{"alpha": true}, true, "alpha", CaptureStatusPartial, "affected-project-not-captured"},
		{"unaffected-missing", CaptureStatusSucceeded, "affected", map[string]bool{"beta": true}, true, "alpha", CaptureStatusNotAffected, retentionReasonNotAffected},
		{"unknown-success-missing", CaptureStatusSucceeded, "full", nil, false, "alpha", CaptureStatusUnknown, retentionReasonProjectNotCapture},
		{"skipped-missing", CaptureStatusNotRun, "unknown", nil, false, "alpha", CaptureStatusNotRun, retentionReasonCaptureSkipped},
		{"failed-missing", CaptureStatusFailed, "affected", map[string]bool{"alpha": true}, true, "alpha", CaptureStatusFailed, retentionReasonCaptureFailed},
		{"partial-missing", CaptureStatusPartial, "affected", map[string]bool{"alpha": true}, true, "alpha", CaptureStatusPartial, retentionReasonCapturePartial},
		{"not-affected-missing", CaptureStatusNotAffected, "affected", nil, false, "alpha", CaptureStatusNotAffected, retentionReasonNotAffected},
	}
	for _, testCase := range missingCases {
		t.Run("missing/"+testCase.name, func(t *testing.T) {
			got := captureForMissingProject(testCase.app, testCase.global, testCase.scope, testCase.affected, testCase.known)
			if got.Status != testCase.wantStatus || got.Reason != testCase.wantReason {
				t.Fatalf("missing capture = %+v", got)
			}
		})
	}
}

func TestRetentionInvalidPreviousStatePersistsFreshEvidenceRecovery(t *testing.T) {
	root := t.TempDir()
	site, _ := assembleRetention(t, root, "", retentionReportFixture{
		runID: 900, attempt: 1, sha: strings.Repeat("a", 40),
		captureStatus: "succeeded", captureScope: "affected", captureComplete: true,
		projects:         []retentionProjectFixture{{app: "alpha", entryStatus: StatusChanged, baselineRun: 850, currentColor: testBlack}},
		affectedProjects: []string{"alpha"},
	}, nil)
	statePath := filepath.Join(site, "nightly", VisualStateFileName)
	if err := os.WriteFile(statePath, []byte("{not-json"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Fresh valid evidence must be published and persisted even though the
	// previous state was invalid; untrusted historical alpha is discarded.
	recovered, _ := assembleRetention(t, root, site, retentionReportFixture{
		runID: 901, attempt: 1, sha: strings.Repeat("b", 40),
		captureStatus: "succeeded", captureScope: "affected", captureComplete: true,
		projects:         []retentionProjectFixture{{app: "beta", entryStatus: StatusNew, baselineRun: 851, currentColor: testWhite}},
		affectedProjects: []string{"beta"},
	}, nil)
	manifest := loadManifestForTest(t, recovered)
	if manifest.Retention == nil || manifest.Retention.Reason != RetentionReasonInvalidState {
		t.Fatalf("recovery diagnostic = %+v", manifest.Retention)
	}
	if len(manifest.Projects) != 1 || manifest.Projects[0].App != "beta" || len(manifest.Entries) != 1 {
		t.Fatalf("fresh evidence not preserved or stale evidence restored: %+v entries=%+v", manifest.Projects, manifest.Entries)
	}
	if state, found, err := loadPreviousVisualState(filepath.Join(recovered, "nightly")); err != nil || !found || len(state.Projects) != 1 || state.Projects[0].App != "beta" {
		t.Fatalf("fresh state not persisted: found=%v err=%v state=%+v", found, err, state)
	}

	// The next skipped capture must retain the fresh evidence from the recovery run.
	next, _ := assembleRetention(t, root, recovered, retentionReportFixture{
		runID: 902, attempt: 1, sha: strings.Repeat("c", 40),
		captureStatus: "not-run", captureScope: "unknown", captureComplete: false,
	}, nil)
	manifest = loadManifestForTest(t, next)
	if len(manifest.Projects) != 1 || manifest.Projects[0].App != "beta" {
		t.Fatalf("fresh evidence lost after skipped capture: %+v", manifest.Projects)
	}
	beta := assertProjectEvidence(t, manifest, "beta", true, 901, "current-capture-skipped")
	if beta.Capture.Status != CaptureStatusNotRun {
		t.Fatalf("skipped capture status = %+v", beta.Capture)
	}
	if manifest.Retention.Status != RetentionStatusApplied || len(manifest.Retention.RetainedProjects) != 1 || manifest.Retention.RetainedProjects[0] != "beta" {
		t.Fatalf("skipped retention = %+v", manifest.Retention)
	}
}

func TestRetentionPreservesNotComparedEvidenceAndDashboardCounts(t *testing.T) {
	root := t.TempDir()
	siteA, _ := assembleRetention(t, root, "", retentionReportFixture{
		runID: 100, attempt: 1, sha: strings.Repeat("a", 40),
		captureStatus: "succeeded", captureScope: "full", captureComplete: true,
		projects: []retentionProjectFixture{{app: "beta", entryStatus: StatusNotCompared}},
	}, nil)
	assertRetainedNotCompared := func(site string) {
		t.Helper()
		manifest, err := LoadManifest(filepath.Join(site, "nightly", ManifestFileName))
		if err != nil {
			t.Fatal(err)
		}
		if manifest.Summary.NotCompared != 1 || manifest.Summary.Unchanged != 0 || manifest.Summary.New != 0 {
			t.Fatalf("summary = %+v", manifest.Summary)
		}
		if len(manifest.Entries) != 1 || manifest.Entries[0].Status != StatusNotCompared ||
			manifest.Entries[0].ComparisonStatus != "awaiting-baseline" ||
			manifest.Entries[0].ComparisonReason != "no-prior-baseline" {
			t.Fatalf("entries = %+v", manifest.Entries)
		}
		document, ok := readDashboardDocument(filepath.Join(site, "nightly", DashboardFileName))
		if !ok {
			t.Fatal("assembled dashboard missing or invalid")
		}
		visual, _ := document["visual"].(map[string]any)
		counts, _ := visual["counts"].(map[string]any)
		if counts["notCompared"] != float64(1) || counts["unchanged"] != float64(0) {
			t.Fatalf("dashboard counts = %+v", counts)
		}
		comparison, _ := visual["comparison"].(map[string]any)
		comparisonCounts, _ := comparison["counts"].(map[string]any)
		if comparisonCounts["notCompared"] != float64(1) {
			t.Fatalf("dashboard comparison counts = %+v", comparisonCounts)
		}
	}
	assertRetainedNotCompared(siteA)
	siteB, _ := assembleRetention(t, root, siteA, retentionReportFixture{
		runID: 101, attempt: 1, sha: strings.Repeat("b", 40),
		captureStatus: "not-run", captureScope: "unknown", captureComplete: false,
	}, nil)
	assertRetainedNotCompared(siteB)
}
