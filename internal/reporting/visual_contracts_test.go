package reporting

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestDashboardAppliesManifestProjectBaselineAndRetentionContracts(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "manifest.json")
	writeFixtureJSON(t, manifestPath, map[string]any{
		"schemaVersion": 1,
		"generatedAt":   "2026-12-28T10:05:00Z",
		"baseline": map[string]any{
			"label": "per-project baselines", "reason": "mixed-baselines",
			"projects": []any{
				map[string]any{
					"app": "alpha", "status": "available", "label": "ci.yml run #400", "reason": "available",
					"workflow": "ci.yml", "artifactName": "shots", "artifactId": 40,
					"run": map[string]any{"runId": 400, "attempt": 2, "commit": strings.Repeat("c", 40), "branch": "main"},
				},
				map[string]any{
					"app": "beta", "status": "awaiting-baseline", "label": "none (no compatible baseline for beta)",
					"reason": "no-prior-baseline",
				},
				map[string]any{
					"app": "gamma", "status": "unavailable", "label": "unavailable (baseline artifact expired)",
					"reason": "artifact-expired",
				},
				map[string]any{"app": "delta", "status": "", "label": "ci.yml run #410"},
				map[string]any{"app": "epsilon", "status": "", "label": "none (first run)", "reason": "no-prior-baseline"},
			},
		},
		"capture":    map[string]any{"status": "partial", "scope": "affected", "complete": false},
		"comparison": map[string]any{"status": "compared", "complete": true},
		"projects": []any{
			map[string]any{
				"app": "alpha",
				"capture": map[string]any{
					"status": "succeeded", "scope": "affected", "complete": true,
					"reason": "captured", "run": map[string]any{"runId": 500, "attempt": 1, "commit": strings.Repeat("a", 40), "branch": "main"},
				},
				"evidence": map[string]any{"retained": true, "reason": "current-capture-not-affected", "refreshed": "retained"},
			},
			map[string]any{
				"app": "beta",
				"capture": map[string]any{"status": "not-affected", "scope": "affected", "complete": false,
					"reason": "project-not-affected"},
				"evidence": nil,
			},
			map[string]any{
				"app": "gamma",
				"capture": map[string]any{
					"status": "", "scope": "full", "complete": false,
					"run": map[string]any{"runId": "501", "attempt": 2, "commit": strings.Repeat("b", 40), "branch": "feature"},
				},
				"evidence": map[string]any{"retained": false, "refreshed": "captured"},
				"baseline": map[string]any{
					"label": "ci.yml run #400", "status": "available", "reason": "available",
					"workflow": "ci.yml", "artifactName": "shots", "artifactId": 40,
					"run": map[string]any{"runId": 400, "attempt": 2, "commit": strings.Repeat("c", 40), "branch": "main"},
				},
			},
			map[string]any{
				"app":      "delta",
				"capture":  map[string]any{"status": "unknown", "scope": "unknown"},
				"evidence": map[string]any{"retained": false, "refreshed": "captured"},
				"baseline": map[string]any{"label": "none (no baseline)", "reason": "no-prior-baseline"},
			},
			map[string]any{
				"app":      "epsilon",
				"capture":  map[string]any{"status": "failed", "scope": "full", "complete": false, "reason": "capture failed"},
				"evidence": nil,
				"baseline": map[string]any{
					"label": "unavailable (baseline artifact missing)", "status": "unavailable", "reason": "artifact-missing",
					"run": map[string]any{"runId": 420, "attempt": 1},
				},
			},
		},
		"retention": map[string]any{
			"status": "applied", "reason": "retained-projects",
			"retainedProjects": []string{"alpha"},
			"retiredProjects": []any{
				map[string]any{"app": "old", "retiredAt": "2026-12-29T00:00:00Z", "reason": "explicit-retirement"},
			},
			"expiredProjects": []string{"expired"},
			"prunedProjects":  []string{"pruned"},
			"maxProjects":     50, "maxAgeDays": 30,
			"snapshotRun": map[string]any{"runId": 450, "attempt": 2, "commit": strings.Repeat("d", 40), "branch": "main"},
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
	config := richTestConfig(t)
	report, err := GenerateDashboard(DashboardOptions{
		EvidenceDir:  evidenceDir,
		ManifestPath: manifestPath,
		Repository:   "acme/widgets",
		Config:       config,
	})
	if err != nil {
		t.Fatal(err)
	}
	visual := report.Visual
	if len(visual.Baseline.Projects) != 5 {
		t.Fatalf("baseline projects = %+v", visual.Baseline.Projects)
	}
	alphaBaseline := visual.Baseline.Projects[0]
	if alphaBaseline.Status != "valid" || alphaBaseline.ArtifactID == nil || *alphaBaseline.ArtifactID != 40 ||
		alphaBaseline.Reason != nil || alphaBaseline.Workflow != "ci.yml" || alphaBaseline.ArtifactName != "shots" ||
		alphaBaseline.Provenance == nil || alphaBaseline.Provenance.RunID == nil || *alphaBaseline.Provenance.RunID != 400 {
		t.Fatalf("alpha baseline mapping = %+v", alphaBaseline)
	}
	if visual.Baseline.Projects[1].Status != "awaiting" || visual.Baseline.Projects[1].Reason == nil {
		t.Fatalf("beta baseline mapping = %+v", visual.Baseline.Projects[1])
	}
	if visual.Baseline.Projects[2].Status != "unavailable" || visual.Baseline.Projects[3].Status != "valid" ||
		visual.Baseline.Projects[4].Status != "awaiting" {
		t.Fatalf("remaining baseline mappings = %+v", visual.Baseline.Projects[2:])
	}
	if len(visual.Projects) != 5 {
		t.Fatalf("visual projects = %+v", visual.Projects)
	}
	alpha := visual.Projects[0]
	if alpha.Capture.Status != "succeeded" || alpha.Capture.Reason == nil || alpha.Capture.Complete == nil ||
		!*alpha.Capture.Complete || alpha.Evidence == nil || !alpha.Evidence.Retained ||
		alpha.Evidence.Reason == nil || *alpha.Evidence.Reason != "current-capture-not-affected" ||
		alpha.Evidence.Refreshed == nil || *alpha.Evidence.Refreshed != "retained" {
		t.Fatalf("alpha project mapping = %+v", alpha)
	}
	beta := visual.Projects[1]
	if beta.Evidence != nil || beta.Baseline != nil || beta.Capture.Status != "not-affected" {
		t.Fatalf("beta project mapping = %+v", beta)
	}
	gamma := visual.Projects[2]
	if gamma.Capture.Status != "unknown" || gamma.Capture.Provenance == nil ||
		gamma.Baseline == nil || gamma.Baseline.Status != "valid" || gamma.Baseline.Reason != nil {
		t.Fatalf("gamma project mapping = %+v", gamma)
	}
	if gamma.Evidence == nil || gamma.Evidence.Retained || gamma.Evidence.Reason != nil ||
		gamma.Evidence.Refreshed == nil || *gamma.Evidence.Refreshed != "captured" {
		t.Fatalf("gamma evidence mapping = %+v", gamma.Evidence)
	}
	delta := visual.Projects[3]
	if delta.Capture.Complete != nil || delta.Capture.Reason != nil || delta.Baseline == nil ||
		delta.Baseline.Status != "awaiting" || delta.Baseline.Reason == nil {
		t.Fatalf("delta project mapping = %+v", delta)
	}
	epsilon := visual.Projects[4]
	if epsilon.Capture.Status != "failed" || epsilon.Baseline == nil ||
		epsilon.Baseline.Status != "unavailable" || epsilon.Baseline.Reason == nil ||
		epsilon.Baseline.Provenance == nil || epsilon.Baseline.Provenance.RunID == nil {
		t.Fatalf("epsilon project mapping = %+v", epsilon)
	}
	retention := visual.Retention
	if retention == nil || retention.Status != "applied" || retention.Reason == nil ||
		len(retention.RetainedProjects) != 1 || len(retention.RetiredProjects) != 1 ||
		retention.RetiredProjects[0].Reason == nil ||
		retention.MaxProjects == nil || *retention.MaxProjects != 50 ||
		retention.MaxAgeDays == nil || *retention.MaxAgeDays != 30 ||
		retention.SnapshotProvenance == nil || retention.SnapshotProvenance.RunID == nil ||
		*retention.SnapshotProvenance.RunID != 450 {
		t.Fatalf("retention mapping = %+v", retention)
	}
}

func TestDashboardRetentionDefaultsAndEmptyRetainedLists(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "manifest.json")
	writeFixtureJSON(t, manifestPath, map[string]any{
		"schemaVersion": 1,
		"generatedAt":   "2026-12-28T10:05:00Z",
		"retention": map[string]any{
			"status": "none", "reason": "first-run",
			"retainedProjects": []string{}, "retiredProjects": []any{},
			"maxProjects": 0, "maxAgeDays": 0,
		},
		"summary": map[string]any{"changed": 0, "new": 0, "removed": 0, "unchanged": 0, "total": 0},
		"entries": []any{},
	})
	evidenceDir := filepath.Join(dir, "evidence")
	writeFixtureJSON(t, filepath.Join(evidenceDir, "run.json"), map[string]any{
		"id": 501, "run_attempt": 1, "status": "completed", "conclusion": "success",
		"head_sha": strings.Repeat("a", 40), "head_branch": "main",
		"html_url": "https://github.com/acme/widgets/actions/runs/501", "name": "ci",
	})
	report, err := GenerateDashboard(DashboardOptions{
		EvidenceDir: evidenceDir, ManifestPath: manifestPath, Repository: "acme/widgets", Config: richTestConfig(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Visual.Retention == nil || report.Visual.Retention.Status != "none" ||
		report.Visual.Retention.MaxProjects != nil || report.Visual.Retention.MaxAgeDays != nil ||
		report.Visual.Retention.Reason == nil || *report.Visual.Retention.Reason != "first-run" {
		t.Fatalf("default retention mapping = %+v", report.Visual.Retention)
	}
}

func TestDashboardMapsNotComparedEntriesAndCounts(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "manifest.json")
	writeFixtureJSON(t, manifestPath, map[string]any{
		"schemaVersion": 1,
		"generatedAt":   "2026-12-28T10:05:00Z",
		"baseline": map[string]any{
			"label": "per-project baselines", "reason": "partial-compatible-baselines",
			"projects": []any{
				map[string]any{"app": "alpha", "status": "available", "label": "ci.yml run #400"},
				map[string]any{"app": "beta", "status": "awaiting-baseline", "label": "none (no compatible baseline for beta)", "reason": "no-prior-baseline"},
			},
		},
		"capture":    map[string]any{"status": "succeeded", "scope": "affected", "complete": true},
		"comparison": map[string]any{"status": "compared", "complete": false, "reason": "some projects were not compared"},
		"summary": map[string]any{
			"changed": 0, "new": 0, "removed": 0, "unchanged": 1, "notCompared": 1, "total": 2,
		},
		"entries": []any{
			map[string]any{
				"platform": "web", "app": "alpha", "device": "desktop", "state": "ready",
				"status": "unchanged",
				"images": map[string]any{"current": "images/current/alpha/desktop/ready.png"},
			},
			map[string]any{
				"platform": "web", "app": "beta", "device": "desktop", "state": "ready",
				"status": "not-compared", "comparisonStatus": "awaiting-baseline",
				"comparisonReason": "no-prior-baseline",
				"images":           map[string]any{"current": "images/current/beta/desktop/ready.png"},
			},
		},
	})
	evidenceDir := filepath.Join(dir, "evidence")
	writeFixtureJSON(t, filepath.Join(evidenceDir, "run.json"), map[string]any{
		"id": 500, "run_attempt": 1, "status": "completed", "conclusion": "success",
		"head_sha": strings.Repeat("a", 40), "head_branch": "main",
		"html_url": "https://github.com/acme/widgets/actions/runs/500", "name": "ci",
	})
	config, err := NormalizeConfig(Config{Visual: &VisualConfig{ArtifactName: "shots", Workflows: []string{"ci.yml"}}})
	if err != nil {
		t.Fatal(err)
	}
	report, err := GenerateDashboard(DashboardOptions{
		EvidenceDir: evidenceDir, ManifestPath: manifestPath, Repository: "acme/widgets", Config: &config,
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Visual.Comparison.Counts == nil || report.Visual.Comparison.Counts.NotCompared != 1 ||
		report.Visual.Comparison.Counts.Unchanged != 1 || report.Visual.Counts == nil ||
		report.Visual.Counts.NotCompared != 1 {
		t.Fatalf("visual counts = %+v / %+v", report.Visual.Comparison.Counts, report.Visual.Counts)
	}
	if report.Visual.Comparison.Complete == nil || *report.Visual.Comparison.Complete ||
		report.Visual.Comparison.Reason == nil ||
		!strings.Contains(*report.Visual.Comparison.Reason, "not compared") {
		t.Fatalf("comparison state = %+v", report.Visual.Comparison)
	}
}
