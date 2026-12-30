package reporting

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peterjokumsen/ci-reporting/internal/screenshotreport"
)

func TestGenerateVisualMetadataProjectsAndMixedBaselines(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	writeFixtureJSON(t, contextPath, map[string]any{
		"repository": "acme/widgets", "headSha": strings.Repeat("a", 40),
		"ref": "main", "runId": 500, "attempt": 2,
		"runUrl": "https://github.com/acme/widgets/actions/runs/500",
	})
	screenshots := filepath.Join(dir, "screenshots")
	writeScenarioFile(t, screenshots, "alpha", "desktop", "ready")
	writeScenarioFile(t, screenshots, "alpha", "desktop", "secondary")
	expectedPath := filepath.Join(dir, "expected.json")
	writeFixtureJSON(t, expectedPath, map[string]any{"expected": []any{
		map[string]any{"platform": "web", "app": "alpha", "device": "desktop", "state": "ready", "theme": "light"},
		map[string]any{"platform": "web", "app": "alpha", "device": "desktop", "state": "secondary", "theme": "light"},
		map[string]any{"platform": "web", "app": "beta", "device": "desktop", "state": "ready", "theme": "light"},
	}})
	baselinePath := filepath.Join(dir, "baseline.json")
	writeFixtureJSON(t, baselinePath, map[string]any{
		"status": "available", "label": "per-project baselines", "reason": "partial-compatible-baselines",
		"projects": []any{
			map[string]any{
				"app": "alpha", "status": "available", "label": "ci.yml run #400", "reason": "available",
				"workflow": "ci.yml", "artifactName": "shots", "artifactId": 40,
				"run": map[string]any{
					"runId": 400, "attempt": 2, "runUrl": "https://github.com/acme/widgets/actions/runs/400",
					"commit": strings.Repeat("c", 40), "branch": "main",
					"capturedAt": "2026-12-27T10:00:00Z", "status": "succeeded", "scope": "affected",
				},
			},
			map[string]any{
				"app": "beta", "status": "awaiting-baseline", "label": "none (no compatible baseline for beta)",
				"reason": "no-prior-baseline",
			},
		},
	})
	opts := VisualOptions{
		BaselineSelectionPath: baselinePath,
		ExpectedCoveragePath:  expectedPath,
		ScreenshotsDir:        screenshots,
		ContextPath:           contextPath,
		CaptureResult:         "success",
		CompareResult:         "success",
		MetadataOutputPath:    filepath.Join(dir, "metadata.json"),
		EvidenceOutputPath:    filepath.Join(dir, "visual-evidence.json"),
	}
	evidence, metadata, err := GenerateVisualMetadata(opts)
	if err != nil {
		t.Fatal(err)
	}
	if evidence.Status != "partial" || evidence.Capture.Status != "partial" {
		t.Fatalf("evidence = %+v", evidence)
	}
	if evidence.Comparison.Status != "compared" || evidence.Comparison.Complete == nil || *evidence.Comparison.Complete ||
		evidence.Comparison.Reason == nil || !strings.Contains(*evidence.Comparison.Reason, "not compared") {
		t.Fatalf("comparison should be explicitly incomplete for unavailable project baseline: %+v", evidence.Comparison)
	}
	if metadata.Comparison == nil || metadata.Comparison.Reason == "" {
		t.Fatalf("metadata comparison reason missing: %+v", metadata.Comparison)
	}
	if evidence.Baseline.Status != "valid" || len(evidence.Baseline.Projects) != 2 {
		t.Fatalf("baseline projects = %+v", evidence.Baseline)
	}
	if evidence.Baseline.Projects[0].App != "alpha" || evidence.Baseline.Projects[0].Status != "valid" ||
		evidence.Baseline.Projects[0].ArtifactID == nil || *evidence.Baseline.Projects[0].ArtifactID != 40 {
		t.Fatalf("alpha baseline = %+v", evidence.Baseline.Projects[0])
	}
	if evidence.Baseline.Projects[1].App != "beta" || evidence.Baseline.Projects[1].Status != "awaiting" {
		t.Fatalf("beta baseline = %+v", evidence.Baseline.Projects[1])
	}
	if len(evidence.Projects) != 2 {
		t.Fatalf("evidence projects = %+v", evidence.Projects)
	}
	if metadata.Baseline == nil || len(metadata.Baseline.Projects) != 2 {
		t.Fatalf("metadata baseline = %+v", metadata.Baseline)
	}
	if len(metadata.Projects) != 2 {
		t.Fatalf("metadata projects = %+v", metadata.Projects)
	}
	byApp := map[string]int{}
	for index, project := range metadata.Projects {
		byApp[project.App] = index
	}
	alpha := metadata.Projects[byApp["alpha"]]
	if alpha.Capture.Status != "succeeded" || alpha.Capture.Complete == nil || !*alpha.Capture.Complete {
		t.Fatalf("alpha project capture = %+v", alpha.Capture)
	}
	if alpha.Evidence == nil || alpha.Evidence.Retained || alpha.Evidence.Run == nil || alpha.Evidence.Run.Attempt != 2 {
		t.Fatalf("alpha project evidence = %+v", alpha.Evidence)
	}
	if alpha.Baseline == nil || alpha.Baseline.Run == nil || alpha.Baseline.ArtifactID != 40 || alpha.Baseline.Reason != "" {
		t.Fatalf("alpha project baseline = %+v", alpha.Baseline)
	}
	beta := metadata.Projects[byApp["beta"]]
	if beta.Capture.Status != "partial" || beta.Capture.Complete == nil || *beta.Capture.Complete || beta.Evidence != nil {
		t.Fatalf("beta project = %+v", beta)
	}
	if beta.Baseline == nil || beta.Baseline.Reason != "no-prior-baseline" {
		t.Fatalf("beta project baseline = %+v", beta.Baseline)
	}
	// Written metadata JSON is parseable and includes per-project records.
	raw, err := os.ReadFile(opts.MetadataOutputPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"projects"`) || !strings.Contains(string(raw), `"beta"`) {
		t.Fatalf("metadata missing projects: %s", raw)
	}
}

func TestVisualMetadataProjectHelperEdgeCases(t *testing.T) {
	if convertManifestBaseline(nil) != nil {
		t.Fatal("nil baseline should remain nil")
	}
	if convertBaselineProjects(nil) != nil {
		t.Fatal("nil project baselines should remain nil")
	}
	converted := convertBaselineProjects([]screenshotreport.ProjectBaseline{
		{App: "alpha", Status: screenshotreport.BaselineStatusAvailable, Label: "ci run #1"},
		{App: "beta", Status: screenshotreport.BaselineStatusAwaiting, Label: "none", Reason: screenshotreport.BaselineReasonNoBaseline},
	})
	if len(converted) != 2 || converted[0].ArtifactID != nil || converted[0].Reason != nil ||
		converted[1].Status != "awaiting" || converted[1].Reason == nil {
		t.Fatalf("converted project baselines = %+v", converted)
	}
	if convertBaselineProjects([]screenshotreport.ProjectBaseline{{
		App: "gamma", Status: screenshotreport.BaselineStatusAvailable, Label: "ci run #2", ArtifactID: 9,
	}})[0].ArtifactID == nil {
		t.Fatal("positive artifact id should be mapped")
	}

	selection := screenshotreport.BaselineSelection{
		Status: screenshotreport.BaselineStatusAvailable,
		Projects: []screenshotreport.ProjectBaseline{{
			App: "alpha", Status: screenshotreport.BaselineStatusAvailable, Label: "ci run #1",
		}},
	}
	top := &screenshotreport.Baseline{Label: "top", Reason: "available"}
	if projectBaselineFromSelection("missing", selection, top) != nil {
		t.Fatal("mixed selection should not fall back to top-level baseline")
	}
	legacy := projectBaselineFromSelection("any", screenshotreport.BaselineSelection{Status: screenshotreport.BaselineStatusAvailable}, &screenshotreport.Baseline{
		Label: "top", Run: &screenshotreport.RunProvenance{RunID: 1}, Projects: []screenshotreport.ProjectBaseline{{App: "x"}},
	})
	if legacy == nil || legacy.Label != "top" || legacy.Projects != nil || legacy.Run == nil {
		t.Fatalf("legacy baseline fallback = %+v", legacy)
	}

	for _, scenario := range []struct {
		outcome string
		want    bool
	}{
		{"not-applicable", false},
		{"unsupported", false},
		{"not-run", false},
		{"unknown", false},
		{"expected", true},
		{"", true},
	} {
		if got := expectedScenarioRequiresCapture(screenshotreport.ExpectedScenario{Outcome: scenario.outcome}); got != scenario.want {
			t.Errorf("expectedScenarioRequiresCapture(%q) = %v want %v", scenario.outcome, got, scenario.want)
		}
	}

	context := Context{
		RunID: 9, Attempt: 2, HeadSHA: strings.Repeat("a", 40), Ref: "main",
		RunURL: "https://github.com/acme/widgets/actions/runs/9",
	}
	for _, status := range []string{"succeeded", "partial", "failed", "not-run", "unknown"} {
		run := convertCurrentContext(context, status, "full")
		if run == nil || run.Scope != "full" || run.Attempt != 2 {
			t.Errorf("convertCurrentContext(%s) = %+v", status, run)
		}
	}
}

func TestGenerateVisualMetadataAffectedScopeDoesNotMarkUncapturedProjectsIncomplete(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	writeFixtureJSON(t, contextPath, map[string]any{
		"repository": "acme/widgets", "headSha": strings.Repeat("a", 40),
		"ref": "main", "runId": 500, "attempt": 1,
		"runUrl": "https://github.com/acme/widgets/actions/runs/500",
	})
	screenshots := filepath.Join(dir, "screenshots")
	writeScenarioFile(t, screenshots, "beta", "desktop", "ready")
	expectedPath := filepath.Join(dir, "expected.json")
	writeFixtureJSON(t, expectedPath, map[string]any{"expected": []any{
		map[string]any{"platform": "web", "app": "alpha", "device": "desktop", "state": "ready", "theme": "light"},
		map[string]any{"platform": "web", "app": "beta", "device": "desktop", "state": "ready", "theme": "light"},
	}})
	baselinePath := filepath.Join(dir, "baseline.json")
	writeFixtureJSON(t, baselinePath, map[string]any{
		"status": "available", "label": "per-project baselines", "reason": "available",
		"projects": []any{map[string]any{
			"app": "beta", "status": "available", "label": "ci.yml run #400", "reason": "available",
			"run": map[string]any{"runId": 400, "attempt": 1, "commit": strings.Repeat("b", 40), "branch": "main"},
		}},
	})
	opts := VisualOptions{
		BaselineSelectionPath: baselinePath,
		ExpectedCoveragePath:  expectedPath,
		ScreenshotsDir:        screenshots,
		ContextPath:           contextPath,
		CaptureResult:         "success",
		CompareResult:         "success",
		Scope:                 "affected",
	}
	evidence, metadata, err := GenerateVisualMetadata(opts)
	if err != nil {
		t.Fatal(err)
	}
	if evidence.Scope != "affected" || evidence.Capture.Scope != "affected" ||
		evidence.Capture.Status != "succeeded" || evidence.Capture.Complete == nil || !*evidence.Capture.Complete {
		t.Fatalf("affected evidence = %+v", evidence)
	}
	if metadata.Current == nil || metadata.Current.Scope != "affected" {
		t.Fatalf("metadata current = %+v", metadata.Current)
	}
	if len(metadata.Projects) != 1 || metadata.Projects[0].App != "beta" ||
		metadata.Projects[0].Capture.Scope != "affected" || metadata.Projects[0].Capture.Status != "succeeded" {
		t.Fatalf("affected projects = %+v", metadata.Projects)
	}
	cfg, err := NormalizeConfig(Config{Visual: &VisualConfig{
		ArtifactName: "shots", Workflows: []string{"ci.yml"}, Scope: "affected",
	}})
	if err != nil || cfg.Visual == nil || cfg.Visual.Scope != "affected" {
		t.Fatalf("config scope = %+v err=%v", cfg.Visual, err)
	}
	if _, err := NormalizeConfig(Config{Visual: &VisualConfig{
		ArtifactName: "shots", Workflows: []string{"ci.yml"}, Scope: "partial",
	}}); err == nil {
		t.Fatal("invalid visual scope should fail validation")
	}
	if _, _, err := GenerateVisualMetadata(VisualOptions{Scope: "partial"}); err == nil {
		t.Fatal("invalid visual metadata scope should fail")
	}
}

func TestDashboardMapsManifestProjectsRetentionAndPerProjectBaselines(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "manifest.json")
	writeFixtureJSON(t, manifestPath, map[string]any{
		"schemaVersion": 1,
		"generatedAt":   "2026-12-28T10:05:00Z",
		"baseline": map[string]any{
			"label": "per-project baselines", "reason": "partial-compatible-baselines",
			"projects": []any{
				map[string]any{
					"app": "alpha", "status": "available", "label": "ci.yml run #400", "reason": "available",
					"workflow": "ci.yml", "artifactName": "shots", "artifactId": 40,
					"run": map[string]any{"runId": 400, "attempt": 1, "commit": strings.Repeat("c", 40), "branch": "main"},
				},
				map[string]any{
					"app": "beta", "status": "awaiting-baseline", "label": "none (no compatible baseline for beta)",
					"reason": "no-prior-baseline",
				},
			},
		},
		"capture":    map[string]any{"status": "partial", "scope": "full", "complete": false},
		"comparison": map[string]any{"status": "compared", "complete": true},
		"projects": []any{
			map[string]any{
				"app":     "alpha",
				"capture": map[string]any{"status": "not-affected", "scope": "full", "complete": false, "reason": "project-not-affected"},
				"evidence": map[string]any{
					"run":      map[string]any{"runId": 350, "attempt": 2, "commit": strings.Repeat("d", 40), "branch": "main", "capturedAt": "2026-12-27T10:00:00Z", "status": "succeeded", "scope": "full"},
					"retained": true, "reason": "current-capture-not-affected", "refreshed": "retained",
				},
				"baseline": map[string]any{
					"label": "ci.yml run #340", "workflow": "ci.yml", "artifactName": "shots", "artifactId": 34,
					"run": map[string]any{"runId": 340, "attempt": 1, "commit": strings.Repeat("e", 40), "branch": "main"},
				},
			},
		},
		"retention": map[string]any{
			"status": "applied", "reason": "retained-projects", "retainedProjects": []string{"alpha"},
			"retiredProjects": []any{map[string]any{"app": "old", "retiredAt": "2026-12-29T00:00:00Z", "reason": "explicit-retirement"}},
			"maxProjects":     50, "maxAgeDays": 30,
			"snapshotRun": map[string]any{"runId": 350, "attempt": 2, "commit": strings.Repeat("d", 40), "branch": "main"},
		},
		"summary": map[string]any{"changed": 0, "new": 0, "removed": 0, "unchanged": 1, "total": 1},
		"entries": []any{map[string]any{
			"platform": "web", "app": "alpha", "device": "desktop", "state": "ready", "status": "unchanged",
			"images": map[string]any{"current": "images/current/alpha/desktop/ready.png"},
		}},
	})
	evidenceDir := filepath.Join(dir, "evidence")
	writeFixtureJSON(t, filepath.Join(evidenceDir, "run.json"), map[string]any{
		"id": 500, "run_attempt": 1, "status": "completed", "conclusion": "success",
		"head_sha": strings.Repeat("a", 40), "head_branch": "main",
		"html_url": "https://github.com/acme/widgets/actions/runs/500", "name": "ci",
	})
	config, err := NormalizeConfig(Config{Visual: &VisualConfig{
		ArtifactName: "shots", Workflows: []string{"ci.yml"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	report, err := GenerateDashboard(DashboardOptions{
		EvidenceDir:  evidenceDir,
		ManifestPath: manifestPath,
		Repository:   "acme/widgets",
		Config:       &config,
	})
	if err != nil {
		t.Fatal(err)
	}
	visual := report.Visual
	if len(visual.Baseline.Projects) != 2 || visual.Baseline.Projects[0].ArtifactID == nil || *visual.Baseline.Projects[0].ArtifactID != 40 {
		t.Fatalf("baseline projects = %+v", visual.Baseline.Projects)
	}
	if len(visual.Projects) != 1 {
		t.Fatalf("visual projects = %+v", visual.Projects)
	}
	project := visual.Projects[0]
	if project.Capture.Status != "not-affected" || project.Evidence == nil || !project.Evidence.Retained ||
		project.Evidence.Provenance == nil || project.Evidence.Provenance.RunID == nil || *project.Evidence.Provenance.RunID != 350 ||
		project.Baseline == nil || project.Baseline.Provenance == nil || project.Baseline.Provenance.RunID == nil || *project.Baseline.Provenance.RunID != 340 {
		t.Fatalf("project = %+v", project)
	}
	if visual.Retention == nil || visual.Retention.Status != "applied" || len(visual.Retention.RetainedProjects) != 1 ||
		len(visual.Retention.RetiredProjects) != 1 || visual.Retention.SnapshotProvenance == nil || *visual.Retention.SnapshotProvenance.RunID != 350 {
		t.Fatalf("retention = %+v", visual.Retention)
	}
}
