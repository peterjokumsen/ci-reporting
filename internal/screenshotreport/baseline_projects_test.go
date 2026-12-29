package screenshotreport

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	artifacterr "github.com/peterjokumsen/ci-reporting/internal/artifact"
)

func projectBaselineFixture(t *testing.T) *fakeGh {
	t.Helper()
	valid, err := encodeTinyPNG()
	if err != nil {
		t.Fatal(err)
	}
	return &fakeGh{
		runs: map[string]string{
			"ci.yml": `[
				{"databaseId":200,"attempt":1,"conclusion":"success","createdAt":"2026-12-28T10:00:00Z","headSha":"` + strings.Repeat("b", 40) + `","url":"https://github.com/org/repo/actions/runs/200"},
				{"databaseId":100,"attempt":2,"conclusion":"success","createdAt":"2026-12-27T10:00:00Z","headSha":"` + strings.Repeat("a", 40) + `","url":"https://github.com/org/repo/actions/runs/100"}
			]`,
		},
		artifacts: map[string]string{
			"200": `{"artifacts":[{"id":20,"name":"shots","expired":false,"created_at":"2026-12-28T10:01:00Z"}]}`,
			"100": `{"artifacts":[{"id":10,"name":"shots","expired":false,"created_at":"2026-12-27T10:01:00Z"}]}`,
		},
		downloads: map[string]fakeDownload{
			"20": {files: map[string][]byte{
				"alpha/desktop/ready.png": valid,
				"alpha/desktop/extra.png": valid,
				"beta/desktop/ready.png":  valid,
			}},
			"10": {files: map[string][]byte{
				"alpha/desktop/ready.png": valid,
				"alpha/desktop/extra.png": valid,
				"beta/desktop/ready.png":  valid,
			}},
		},
	}
}

func scopedBaseline(t *testing.T, fake *fakeGh, current string, projects []string) (BaselineSelection, string) {
	t.Helper()
	destination := filepath.Join(t.TempDir(), "baseline")
	selection, err := SelectBaseline(context.Background(), BaselineOptions{
		Workflows:    []string{"ci.yml"},
		ArtifactName: "shots",
		Destination:  destination,
		Repository:   "org/repo",
		ExcludeRunID: 999,
		MaxRuns:      10,
		Current:      current,
		Projects:     projects,
		Runner:       fake.runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	return selection, destination
}

func TestSelectScopedBaselineSupportsMixedAndAlternatingProjects(t *testing.T) {
	root := t.TempDir()
	current := filepath.Join(root, "current")
	writePNG(t, filepath.Join(current, "alpha", "desktop", "ready.png"), testWhite)
	writePNG(t, filepath.Join(current, "beta", "desktop", "ready.png"), testWhite)

	fake := projectBaselineFixture(t)
	fake.downloads["20"] = fakeDownload{files: map[string][]byte{
		"alpha/desktop/ready.png": mustTinyPNG(t),
		"alpha/desktop/extra.png": mustTinyPNG(t),
	}}
	selection, destination := scopedBaseline(t, fake, current, nil)
	if selection.Status != BaselineStatusAvailable || selection.Reason != BaselineReasonAvailable {
		t.Fatalf("selection = %+v", selection)
	}
	if selection.Run != nil || selection.Label != baselineScopedMixedLabel {
		t.Fatalf("mixed selection must not pretend one run is the baseline: %+v", selection)
	}
	if len(selection.Projects) != 2 || selection.PNGCount != 3 {
		t.Fatalf("projects = %+v pngCount=%d", selection.Projects, selection.PNGCount)
	}
	byApp := map[string]ProjectBaseline{}
	for _, project := range selection.Projects {
		byApp[project.App] = project
	}
	if byApp["alpha"].Run.Attempt != 1 || byApp["alpha"].ArtifactID != 20 || byApp["alpha"].Run.Commit != strings.Repeat("b", 40) {
		t.Fatalf("alpha provenance = %+v", byApp["alpha"])
	}
	if byApp["beta"].Run.Attempt != 2 || byApp["beta"].ArtifactID != 10 || byApp["beta"].Run.Commit != strings.Repeat("a", 40) {
		t.Fatalf("beta provenance = %+v", byApp["beta"])
	}
	for _, relative := range []string{
		"alpha/desktop/ready.png", "alpha/desktop/extra.png", "beta/desktop/ready.png",
	} {
		if _, err := os.Stat(filepath.Join(destination, filepath.FromSlash(relative))); err != nil {
			t.Errorf("missing selected baseline %s: %v", relative, err)
		}
	}

	// Alternating capture: only beta is captured now and can reuse the older run
	// without downloading/copying unrelated alpha assets or another artifact.
	betaCurrent := filepath.Join(root, "beta-only")
	writePNG(t, filepath.Join(betaCurrent, "beta", "desktop", "ready.png"), testWhite)
	fakeBeta := projectBaselineFixture(t)
	fakeBeta.downloads["20"] = fakeDownload{files: map[string][]byte{
		"beta/desktop/ready.png": mustTinyPNG(t),
	}}
	selection, destination = scopedBaseline(t, fakeBeta, betaCurrent, nil)
	if selection.Run == nil || selection.Run.RunID != int64(200) || len(selection.Projects) != 1 {
		t.Fatalf("beta-only selection did not use compatible latest run: %+v", selection)
	}
	if selection.Projects[0].App != "beta" || selection.Projects[0].Run.RunID != int64(200) {
		t.Fatalf("beta provenance = %+v", selection.Projects[0])
	}
	if _, err := os.Stat(filepath.Join(destination, "alpha")); !os.IsNotExist(err) {
		t.Fatalf("unrelated project baseline should not be copied: %v", err)
	}
	if calls := strings.Join(fakeBeta.calls, "\n"); strings.Contains(calls, "runs/100") {
		t.Fatalf("resolved scope should stop before older run: %s", calls)
	}

	// Explicit project scope works even when current screenshots are unavailable.
	fakeExplicit := projectBaselineFixture(t)
	selection, _ = scopedBaseline(t, fakeExplicit, "", []string{"alpha"})
	if selection.Run == nil || selection.Run.RunID != int64(200) || selection.Projects[0].App != "alpha" {
		t.Fatalf("explicit scope selection = %+v", selection)
	}
}

func mustTinyPNG(t *testing.T) []byte {
	t.Helper()
	data, err := encodeTinyPNG()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestSelectScopedBaselineSkipsCorruptExpiredAndMissingProjects(t *testing.T) {
	root := t.TempDir()
	current := filepath.Join(root, "current")
	writePNG(t, filepath.Join(current, "alpha", "desktop", "ready.png"), testWhite)
	writePNG(t, filepath.Join(current, "beta", "desktop", "ready.png"), testWhite)
	writePNG(t, filepath.Join(current, "gamma", "desktop", "ready.png"), testWhite)

	fake := projectBaselineFixture(t)
	// Newest alpha artifact is corrupt; beta artifact is expired; gamma never existed.
	fake.downloads["20"] = fakeDownload{files: map[string][]byte{
		"alpha/desktop/ready.png": mustTinyPNG(t),
		"beta/desktop/ready.png":  mustTinyPNG(t),
	}}
	fake.artifacts["200"] = `{"artifacts":[{"id":20,"name":"shots","expired":false,"created_at":"2026-12-28T10:01:00Z"}]}`
	corrupt, err := corruptPNGData()
	if err != nil {
		t.Fatal(err)
	}
	fake.downloads["20"].files["gamma/desktop/ready.png"] = corrupt
	selection, _ := scopedBaseline(t, fake, current, nil)
	// Corrupt artifact is incompatible and falls back to older valid artifact for all available projects.
	if selection.Status != BaselineStatusAvailable {
		t.Fatalf("fallback selection = %+v", selection)
	}
	for _, project := range selection.Projects {
		if project.App == "gamma" {
			if project.Status != BaselineStatusUnavailable || project.Reason != BaselineReasonIncompatible {
				t.Fatalf("unexpected gamma baseline: %+v", project)
			}
			continue
		}
		if project.Run == nil || project.Run.RunID != int64(100) {
			t.Fatalf("expected fallback to run 100 for %s: %+v", project.App, project)
		}
	}

	// Expired newest artifact and missing project fallback behavior.
	expired := projectBaselineFixture(t)
	expired.artifacts["200"] = `{"artifacts":[{"id":20,"name":"shots","expired":true,"created_at":"2026-12-28T10:01:00Z"}]}`
	selection, _ = scopedBaseline(t, expired, current, []string{"alpha"})
	if selection.Status != BaselineStatusAvailable || selection.Projects[0].Run.RunID != int64(100) {
		t.Fatalf("expired fallback = %+v", selection)
	}

	// Only expired gets an explicit unavailable reason, not awaiting.
	onlyExpired := projectBaselineFixture(t)
	onlyExpired.runs["ci.yml"] = `[{"databaseId":100,"attempt":2,"conclusion":"success","createdAt":"2026-12-27T10:00:00Z","headSha":"` + strings.Repeat("a", 40) + `","url":"https://github.com/org/repo/actions/runs/100"}]`
	onlyExpired.artifacts["100"] = `{"artifacts":[{"id":10,"name":"shots","expired":true,"created_at":"2026-12-27T10:01:00Z"}]}`
	selection, _ = scopedBaseline(t, onlyExpired, current, []string{"alpha"})
	if selection.Status != BaselineStatusUnavailable || selection.Reason != BaselineReasonExpired {
		t.Fatalf("expired-only selection = %+v", selection)
	}

	// Never captured project is legitimate awaiting baseline, not unavailable.
	onlyBeta := projectBaselineFixture(t)
	onlyBeta.downloads["20"] = fakeDownload{files: map[string][]byte{
		"alpha/desktop/ready.png": mustTinyPNG(t),
	}}
	onlyBeta.downloads["10"] = fakeDownload{files: map[string][]byte{
		"alpha/desktop/ready.png": mustTinyPNG(t),
	}}
	selection, _ = scopedBaseline(t, onlyBeta, "", []string{"beta"})
	if selection.Status != BaselineStatusAwaiting || selection.Reason != BaselineReasonNoBaseline || selection.Projects[0].Status != BaselineStatusAwaiting {
		t.Fatalf("awaiting project selection = %+v", selection)
	}
	if _, err := os.Stat(filepath.Join(t.TempDir(), "unused")); !os.IsNotExist(err) {
		t.Fatal("unreachable")
	}
}

func TestSelectScopedBaselineRejectsNewerRunsForHistoricalReplay(t *testing.T) {
	current := filepath.Join(t.TempDir(), "current")
	writePNG(t, filepath.Join(current, "alpha", "desktop", "ready.png"), testWhite)

	fake := projectBaselineFixture(t)
	selection, _ := scopedBaselineWithOptions(t, fake, current, nil, BaselineOptions{
		SourceRunID: 200,
	})
	if selection.Status != BaselineStatusAvailable || selection.Run == nil || selection.Run.RunID != int64(100) {
		t.Fatalf("source run cutoff selection = %+v", selection)
	}
	for _, project := range selection.Projects {
		if project.Run == nil || project.Run.RunID != int64(100) {
			t.Fatalf("newer baseline selected for replay: %+v", project)
		}
	}

	// Creation timestamp cutoff works even when listing includes newer IDs.
	selection, _ = scopedBaselineWithOptions(t, projectBaselineFixture(t), current, nil, BaselineOptions{
		SourceCreatedAt: "2026-12-28T09:00:00Z",
	})
	if selection.Status != BaselineStatusAvailable || selection.Run == nil || selection.Run.RunID != int64(100) {
		t.Fatalf("source timestamp cutoff selection = %+v", selection)
	}

	// Source run itself is excluded, and newer-only history yields awaiting.
	onlyNew := projectBaselineFixture(t)
	onlyNew.runs["ci.yml"] = `[{"databaseId":300,"attempt":1,"conclusion":"success","createdAt":"2026-12-29T10:00:00Z","headSha":"` + strings.Repeat("c", 40) + `","url":"https://github.com/org/repo/actions/runs/300"}]`
	selection, _ = scopedBaselineWithOptions(t, onlyNew, current, nil, BaselineOptions{SourceRunID: 200})
	if selection.Status != BaselineStatusAwaiting || selection.Reason != BaselineReasonNoBaseline {
		t.Fatalf("newer-only history should await baseline: %+v", selection)
	}
	if _, err := SelectBaseline(context.Background(), BaselineOptions{
		Workflows: []string{"ci.yml"}, ArtifactName: "shots", Destination: filepath.Join(t.TempDir(), "baseline"),
		Repository: "org/repo", SourceCreatedAt: "not-a-time", Runner: (&fakeGh{}).runner,
	}); err == nil {
		t.Fatal("invalid source timestamp should fail validation")
	}
}

func scopedBaselineWithOptions(
	t *testing.T,
	fake *fakeGh,
	current string,
	projects []string,
	overrides BaselineOptions,
) (BaselineSelection, string) {
	t.Helper()
	destination := filepath.Join(t.TempDir(), "baseline")
	opts := overrides
	opts.Workflows = []string{"ci.yml"}
	opts.ArtifactName = "shots"
	opts.Destination = destination
	opts.Repository = "org/repo"
	opts.ExcludeRunID = 999
	opts.MaxRuns = 10
	opts.Current = current
	opts.Projects = projects
	opts.Runner = fake.runner
	selection, err := SelectBaseline(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return selection, destination
}

func TestSelectScopedBaselineValidatesExpectedCoverageCompatibility(t *testing.T) {
	current := filepath.Join(t.TempDir(), "current")
	writePNG(t, filepath.Join(current, "alpha", "desktop", "ready.png"), testWhite)
	expected := []ExpectedScenario{
		{Platform: PlatformWeb, App: "alpha", Device: "desktop", State: "ready", Theme: "light"},
		{Platform: PlatformWeb, App: "alpha", Device: "desktop", State: "secondary", Theme: "light"},
		{Platform: PlatformWeb, App: "alpha", Device: "desktop", State: "ignored", Outcome: "not-applicable"},
	}

	// Newest artifact has only one of two expected scenarios; older artifact is complete.
	fake := projectBaselineFixture(t)
	fake.downloads["20"] = fakeDownload{files: map[string][]byte{
		"alpha/desktop/ready.png": mustTinyPNG(t),
	}}
	fake.downloads["10"] = fakeDownload{files: map[string][]byte{
		"alpha/desktop/ready.png":     mustTinyPNG(t),
		"alpha/desktop/secondary.png": mustTinyPNG(t),
	}}
	selection, destination := scopedBaselineWithOptions(t, fake, current, nil, BaselineOptions{Expected: expected})
	if selection.Status != BaselineStatusAvailable || selection.Run == nil || selection.Run.RunID != int64(100) {
		t.Fatalf("incomplete newest baseline should fall back: %+v", selection)
	}
	if _, err := os.Stat(filepath.Join(destination, "alpha", "desktop", "secondary.png")); err != nil {
		t.Fatalf("complete older baseline file missing: %v", err)
	}

	// Extra unexpected screenshot in historical artifact is incompatible.
	extra := projectBaselineFixture(t)
	extra.downloads["20"] = fakeDownload{files: map[string][]byte{
		"alpha/desktop/ready.png":     mustTinyPNG(t),
		"alpha/desktop/secondary.png": mustTinyPNG(t),
		"alpha/desktop/legacy.png":    mustTinyPNG(t),
	}}
	extra.downloads["10"] = fakeDownload{files: map[string][]byte{
		"alpha/desktop/ready.png":     mustTinyPNG(t),
		"alpha/desktop/secondary.png": mustTinyPNG(t),
	}}
	selection, _ = scopedBaselineWithOptions(t, extra, current, nil, BaselineOptions{Expected: expected})
	if selection.Status != BaselineStatusAvailable || selection.Run == nil || selection.Run.RunID != int64(100) {
		t.Fatalf("unexpected extra screenshot should skip to compatible older run: %+v", selection)
	}

	// No complete compatible history fails closed as unavailable/artifact-incomplete with no copied files.
	none := projectBaselineFixture(t)
	none.downloads["20"] = fakeDownload{files: map[string][]byte{"alpha/desktop/ready.png": mustTinyPNG(t)}}
	none.downloads["10"] = fakeDownload{files: map[string][]byte{"alpha/desktop/ready.png": mustTinyPNG(t)}}
	selection, destination = scopedBaselineWithOptions(t, none, current, nil, BaselineOptions{Expected: expected})
	if selection.Status != BaselineStatusUnavailable || selection.Reason != BaselineReasonIncomplete ||
		selection.Projects[0].Reason != BaselineReasonIncomplete {
		t.Fatalf("incomplete-only selection = %+v", selection)
	}
	if entries, _ := os.ReadDir(destination); len(entries) != 0 {
		t.Fatalf("incomplete baseline should not copy files: %v", entries)
	}

	// Project absent from configured expected coverage cannot establish completeness.
	selection, _ = scopedBaselineWithOptions(t, projectBaselineFixture(t), "", []string{"beta"}, BaselineOptions{Expected: expected})
	if selection.Status != BaselineStatusUnavailable || selection.Reason != BaselineReasonIncomplete {
		t.Fatalf("project missing expected coverage selection = %+v", selection)
	}

	// Non-capture expected outcomes do not require files.
	nonCaptureOnly := []ExpectedScenario{{Platform: PlatformWeb, App: "alpha", Device: "desktop", State: "ignored", Outcome: "unsupported"}}
	selection, _ = scopedBaselineWithOptions(t, projectBaselineFixture(t), current, nil, BaselineOptions{Expected: nonCaptureOnly})
	if selection.Status != BaselineStatusUnavailable || selection.Reason != BaselineReasonIncomplete {
		t.Fatalf("non-capture expected coverage selection = %+v", selection)
	}
}

func TestSelectScopedBaselineHandlesPartialAndEmptyScope(t *testing.T) {
	root := t.TempDir()
	current := filepath.Join(root, "current")
	writePNG(t, filepath.Join(current, "alpha", "desktop", "ready.png"), testWhite)
	fake := projectBaselineFixture(t)
	fake.downloads["20"] = fakeDownload{files: map[string][]byte{"alpha/desktop/ready.png": mustTinyPNG(t)}}
	fake.downloads["10"] = fakeDownload{files: map[string][]byte{"alpha/desktop/ready.png": mustTinyPNG(t)}}
	selection, _ := scopedBaseline(t, fake, current, []string{"alpha", "beta"})
	if selection.Status != BaselineStatusAvailable || selection.Reason != BaselineReasonPartial || !strings.HasSuffix(selection.Label, baselinePartialLabelSuffix) {
		t.Fatalf("partial selection = %+v", selection)
	}
	if len(selection.Projects) != 2 {
		t.Fatalf("projects = %+v", selection.Projects)
	}
	var beta ProjectBaseline
	for _, project := range selection.Projects {
		if project.App == "beta" {
			beta = project
		}
	}
	if beta.Status != BaselineStatusAwaiting {
		t.Fatalf("beta = %+v", beta)
	}

	emptyCurrent := filepath.Join(root, "empty")
	if err := os.MkdirAll(emptyCurrent, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeEmpty := &fakeGh{}
	selection, err := SelectBaseline(context.Background(), BaselineOptions{
		Workflows:    []string{"ci.yml"},
		ArtifactName: "shots",
		Destination:  filepath.Join(root, "empty-baseline"),
		Repository:   "org/repo",
		Current:      emptyCurrent,
		Runner:       fakeEmpty.runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if selection.Status != BaselineStatusAwaiting || len(selection.Projects) != 0 || len(fakeEmpty.calls) != 0 {
		t.Fatalf("empty scope selection = %+v calls=%v", selection, fakeEmpty.calls)
	}
}

func TestSelectScopedBaselineRejectsInvalidProjectIdentityAndDownloadFailures(t *testing.T) {
	fake := &fakeGh{}
	_, err := SelectBaseline(context.Background(), BaselineOptions{
		Workflows:    []string{"ci.yml"},
		ArtifactName: "shots",
		Destination:  filepath.Join(t.TempDir(), "baseline"),
		Repository:   "org/repo",
		Projects:     []string{"../escape"},
		Runner:       fake.runner,
	})
	if err == nil || !strings.Contains(err.Error(), "project identity") {
		t.Fatalf("expected invalid project error, got %v", err)
	}

	root := t.TempDir()
	current := filepath.Join(root, "current")
	writePNG(t, filepath.Join(current, "alpha", "desktop", "ready.png"), testWhite)
	downloadFail := projectBaselineFixture(t)
	downloadFail.downloads["20"] = fakeDownload{err: artifacterr.ErrDownload}
	selection, _ := scopedBaseline(t, downloadFail, current, []string{"alpha"})
	if selection.Status != BaselineStatusAvailable || selection.Projects[0].Run.RunID != int64(100) {
		t.Fatalf("download failure should fall back to older run: %+v", selection)
	}
}
