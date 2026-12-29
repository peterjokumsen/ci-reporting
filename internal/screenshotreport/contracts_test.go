package screenshotreport

import (
	"strings"
	"testing"
)

func validProjectManifest() Manifest {
	manifest := validManifest()
	complete := true
	retained := false
	manifest.Projects = []ProjectVisual{{
		App: "consumer-dashboard",
		Capture: ProjectCaptureInfo{
			Status:   CaptureStatusSucceeded,
			Scope:    "affected",
			Complete: &complete,
			Run: &RunProvenance{
				RunID:   100,
				Attempt: 2,
				RunURL:  "https://github.com/example/app/actions/runs/100",
				Commit:  strings.Repeat("a", 40),
				Branch:  "main",
				Status:  CaptureStatusSucceeded,
				Scope:   "affected",
			},
		},
		Evidence: &ProjectEvidence{
			Retained:  retained,
			Refreshed: "captured",
			Run: &RunProvenance{
				RunID:      100,
				Attempt:    2,
				RunURL:     "https://github.com/example/app/actions/runs/100",
				Commit:     strings.Repeat("a", 40),
				Branch:     "main",
				CapturedAt: "2026-12-28T10:02:00Z",
				Status:     CaptureStatusSucceeded,
				Scope:      "affected",
			},
		},
		Baseline: &Baseline{
			Label:        "ci.yml run #90",
			Workflow:     "ci.yml",
			ArtifactName: "web-screenshots",
			ArtifactID:   1234,
			Run: &RunProvenance{
				RunID:      90,
				Attempt:    1,
				RunURL:     "https://github.com/example/app/actions/runs/90",
				Commit:     strings.Repeat("b", 40),
				Branch:     "main",
				CapturedAt: "2026-12-27T10:02:00Z",
				Status:     CaptureStatusSucceeded,
				Scope:      "affected",
			},
		},
	}}
	manifest.Retention = &RetentionInfo{
		Status: RetentionStatusApplied,
		Reason: RetentionReasonCarried,
		RetainedProjects: []string{
			"consumer-dashboard",
		},
		RetiredProjects: []RetiredProject{},
		MaxProjects:     50,
		MaxAgeDays:      30,
		SnapshotRun: &RunProvenance{
			RunID:   99,
			Attempt: 1,
			RunURL:  "https://github.com/example/app/actions/runs/99",
			Commit:  strings.Repeat("c", 40),
			Branch:  "main",
		},
	}
	manifest.Baseline = &Baseline{
		Label:  "per-project baselines",
		Reason: "mixed-baselines",
		Projects: []ProjectBaseline{{
			App:          "consumer-dashboard",
			Status:       BaselineStatusAvailable,
			Label:        "ci.yml run #90",
			Reason:       BaselineReasonAvailable,
			Workflow:     "ci.yml",
			ArtifactName: "web-screenshots",
			ArtifactID:   1234,
			Run:          manifest.Projects[0].Baseline.Run,
		}},
	}
	return manifest
}

func TestManifestValidateProjectContractsAndBackwardCompatibility(t *testing.T) {
	if err := validProjectManifest().Validate(); err != nil {
		t.Fatalf("valid project manifest rejected: %v", err)
	}
	// Legacy manifestation without project/retention fields stays valid.
	if err := validManifest().Validate(); err != nil {
		t.Fatalf("legacy manifest rejected: %v", err)
	}

	tests := map[string]func(*Manifest){
		"duplicate project": func(m *Manifest) {
			m.Projects = append(m.Projects, m.Projects[0])
		},
		"empty project app": func(m *Manifest) {
			m.Projects[0].App = " "
		},
		"unsupported project capture status": func(m *Manifest) {
			m.Projects[0].Capture.Status = "wat"
		},
		"unsupported project capture scope": func(m *Manifest) {
			m.Projects[0].Capture.Scope = "partial"
		},
		"invalid project capture run": func(m *Manifest) {
			m.Projects[0].Capture.Run.RunURL = "ftp://example.test"
		},
		"retained evidence without reason": func(m *Manifest) {
			m.Projects[0].Evidence.Retained = true
		},
		"invalid project evidence run": func(m *Manifest) {
			m.Projects[0].Evidence.Run.Attempt = 0
			m.Projects[0].Evidence.Run.Commit = "not-a-sha-is-still-allowed"
			m.Projects[0].Evidence.Run.RunURL = "javascript:alert(1)"
		},
		"empty project baseline label": func(m *Manifest) {
			m.Projects[0].Baseline.Label = ""
		},
		"negative project baseline artifact": func(m *Manifest) {
			m.Projects[0].Baseline.ArtifactID = -1
		},
		"duplicate mixed baseline project": func(m *Manifest) {
			m.Baseline.Projects = append(m.Baseline.Projects, m.Baseline.Projects[0])
		},
		"invalid mixed baseline status": func(m *Manifest) {
			m.Baseline.Projects[0].Status = "unknown-status"
		},
		"entry without project record": func(m *Manifest) {
			extra := m.Entries[0]
			extra.App = "other-app"
			m.Entries = append(m.Entries, extra)
			m.Summary = SummaryForEntries(m.Entries)
		},
		"invalid retention status": func(m *Manifest) {
			m.Retention.Status = "restored"
		},
		"negative retention max projects": func(m *Manifest) {
			m.Retention.MaxProjects = -1
		},
		"invalid retirement timestamp": func(m *Manifest) {
			m.Retention.RetiredProjects = []RetiredProject{{App: "old-app", RetiredAt: "yesterday"}}
		},
		"invalid retention snapshot run": func(m *Manifest) {
			m.Retention.SnapshotRun.RunURL = "ftp://example.test"
		},
		"invalid baseline workflow artifact id": func(m *Manifest) {
			m.Projects[0].Baseline.ArtifactID = -5
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			manifest := validProjectManifest()
			mutate(&manifest)
			if err := manifest.Validate(); err == nil {
				t.Fatal("expected validation failure")
			}
		})
	}
}

func TestManifestValidateAcceptsRetainedAndNotAffectedProjects(t *testing.T) {
	manifest := validProjectManifest()
	manifest.Projects[0].Capture.Status = CaptureStatusNotAffected
	manifest.Projects[0].Capture.Reason = "project-not-affected"
	manifest.Projects[0].Evidence.Retained = true
	manifest.Projects[0].Evidence.Reason = "current-capture-not-affected"
	manifest.Retention.Status = RetentionStatusUnavailable
	manifest.Retention.Reason = RetentionReasonInvalidState
	manifest.Retention.RetiredProjects = []RetiredProject{{
		App:       "retired-app",
		RetiredAt: "2026-12-29T00:00:00Z",
		Reason:    "explicit-retirement",
	}}
	if err := manifest.Validate(); err != nil {
		t.Fatalf("valid retained manifest rejected: %v", err)
	}
}
