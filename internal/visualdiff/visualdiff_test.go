package visualdiff

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var (
	white = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	black = color.NRGBA{R: 0, G: 0, B: 0, A: 255}
)

func writeTestPNG(
	t *testing.T,
	target string,
	width, height int,
	fill color.NRGBA,
	overrides map[image.Point]color.NRGBA,
) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.SetNRGBA(x, y, fill)
		}
	}
	for point, pixel := range overrides {
		img.SetNRGBA(point.X, point.Y, pixel)
	}
	writeTestImage(t, target, img)
}

func writeTestImage(t *testing.T, target string, img image.Image) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(target)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, img); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestCompareImages(t *testing.T) {
	t.Run("same size unchanged", func(t *testing.T) {
		root := t.TempDir()
		previous := filepath.Join(root, "previous.png")
		current := filepath.Join(root, "current.png")
		writeTestPNG(t, previous, 2, 2, white, nil)
		writeTestPNG(t, current, 2, 2, white, nil)

		result, err := compareImages(previous, current)
		if err != nil {
			t.Fatal(err)
		}
		if result.changed || result.diffPixels != 0 || result.comparisonPixels != 4 {
			t.Fatalf("unexpected result: %+v", result)
		}
		if result.previous.Width != 2 || result.current.Height != 2 {
			t.Fatalf("unexpected sizes: %+v %+v", result.previous, result.current)
		}
	})

	t.Run("same size changed", func(t *testing.T) {
		root := t.TempDir()
		previous := filepath.Join(root, "previous.png")
		current := filepath.Join(root, "current.png")
		writeTestPNG(t, previous, 2, 2, white, nil)
		writeTestPNG(t, current, 2, 2, white, map[image.Point]color.NRGBA{{X: 0, Y: 0}: black})

		result, err := compareImages(previous, current)
		if err != nil {
			t.Fatal(err)
		}
		if !result.changed || result.diffPixels != 1 {
			t.Fatalf("unexpected result: %+v", result)
		}
		if result.diff.NRGBAAt(0, 0) != diffColor {
			t.Fatalf("diff pixel = %+v, want %+v", result.diff.NRGBAAt(0, 0), diffColor)
		}
		if alpha := result.diff.NRGBAAt(1, 0).A; alpha != 0 {
			t.Fatalf("unchanged pixel alpha = %d, want 0", alpha)
		}
	})

	t.Run("different sizes", func(t *testing.T) {
		root := t.TempDir()
		previous := filepath.Join(root, "previous.png")
		current := filepath.Join(root, "current.png")
		writeTestPNG(t, previous, 2, 2, white, nil)
		writeTestPNG(t, current, 3, 3, white, nil)

		result, err := compareImages(previous, current)
		if err != nil {
			t.Fatal(err)
		}
		if !result.changed || result.diffPixels != 5 || result.comparisonPixels != 9 {
			t.Fatalf("unexpected result: %+v", result)
		}
		if result.previous.Width != 2 || result.current.Width != 3 {
			t.Fatalf("unexpected sizes: %+v %+v", result.previous, result.current)
		}
		if result.diff.NRGBAAt(2, 2) != diffColor || result.diff.NRGBAAt(0, 0).A != 0 {
			t.Fatalf("unexpected diff pixels")
		}
	})

	t.Run("invalid png", func(t *testing.T) {
		root := t.TempDir()
		previous := filepath.Join(root, "previous.png")
		current := filepath.Join(root, "current.png")
		writeTestPNG(t, previous, 2, 2, white, nil)
		if err := os.WriteFile(current, []byte("not png"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := compareImages(previous, current); err == nil {
			t.Fatal("expected decode error")
		}
	})
}

func TestCollectPngs(t *testing.T) {
	root := t.TempDir()
	writeTestPNG(t, filepath.Join(root, "consumer-dashboard", "desktop-chrome", "populated.png"), 2, 2, white, nil)
	writeTestPNG(t, filepath.Join(root, "extra", "nested", "deeper", "ignored.png"), 2, 2, white, nil)
	writeTestPNG(t, filepath.Join(root, "short.png"), 2, 2, white, nil)
	if err := os.WriteFile(filepath.Join(root, "consumer-dashboard", "desktop-chrome", "readme.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	files, err := collectPngs(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("files = %+v", files)
	}
	file, ok := files["consumer-dashboard/desktop-chrome/populated"]
	if !ok || file.app != "consumer-dashboard" || file.device != "desktop-chrome" || file.state != "populated" {
		t.Fatalf("unexpected file: %+v", files)
	}

	for name, path := range map[string]string{
		"empty":   "",
		"missing": filepath.Join(root, "missing"),
		"file":    filepath.Join(root, "short.png"),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := collectPngs(path)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 0 {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestCompareEndToEnd(t *testing.T) {
	root := t.TempDir()
	baseline := filepath.Join(root, "baseline")
	current := filepath.Join(root, "current")
	output := filepath.Join(root, "diff")
	resultsFile := filepath.Join(output, "nested", "results.json")

	writeTestPNG(t, filepath.Join(baseline, "app", "desktop-chrome", "state.png"), 2, 2, white, nil)
	writeTestPNG(t, filepath.Join(baseline, "app", "desktop-chrome", "removed.png"), 2, 2, white, nil)
	writeTestPNG(t, filepath.Join(baseline, "app", "desktop-chrome", "unchanged.png"), 2, 2, white, nil)
	writeTestPNG(t, filepath.Join(baseline, "other", "desktop-chrome", "state.png"), 2, 2, white, nil)
	if err := os.MkdirAll(filepath.Dir(resultsFile), 0o755); err != nil {
		t.Fatal(err)
	}

	writeTestPNG(t, filepath.Join(current, "app", "desktop-chrome", "state.png"), 2, 2, white,
		map[image.Point]color.NRGBA{{X: 0, Y: 0}: black})
	writeTestPNG(t, filepath.Join(current, "app", "desktop-chrome", "unchanged.png"), 2, 2, white, nil)
	writeTestPNG(t, filepath.Join(current, "app", "desktop-chrome", "new.png"), 2, 2, white, nil)
	writeTestPNG(t, filepath.Join(current, "newapp", "pixel-7", "ready.png"), 2, 2, white, nil)

	var stdout bytes.Buffer
	err := Compare(CompareOptions{
		Current:       current,
		Baseline:      baseline,
		Output:        output,
		Results:       resultsFile,
		BaselineLabel: "baseline <test>",
		Out:           &stdout,
	})
	if err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(resultsFile)
	if err != nil {
		t.Fatal(err)
	}
	var results Results
	if err := json.Unmarshal(data, &results); err != nil {
		t.Fatal(err)
	}
	if results.Baseline.Label != "baseline <test>" || results.Baseline.ScreenshotCount != 4 {
		t.Fatalf("baseline = %+v", results.Baseline)
	}
	if results.Baseline.Directory == nil || *results.Baseline.Directory != baseline {
		t.Fatalf("baseline directory = %v", results.Baseline.Directory)
	}
	if results.Summary.Changed != 1 || results.Summary.New != 1 || results.Summary.Removed != 1 ||
		results.Summary.Unchanged != 1 || results.Summary.NotCompared != 1 {
		t.Fatalf("summary = %+v", results.Summary)
	}
	if len(results.Scope.Apps) != 2 || results.Scope.Apps[0] != "app" || results.Scope.Apps[1] != "newapp" {
		t.Fatalf("scope = %+v", results.Scope)
	}
	if len(results.Changed) != 1 || results.Changed[0].DiffPixels != 1 || results.Changed[0].ComparisonPixels != 4 {
		t.Fatalf("changed = %+v", results.Changed)
	}
	if len(results.NewScreenshots) != 1 || results.NewScreenshots[0].App != "app" || results.NewScreenshots[0].State != "new" {
		t.Fatalf("new = %+v", results.NewScreenshots)
	}
	if len(results.Removed) != 1 {
		t.Fatalf("removed = %+v", results.Removed)
	}
	if len(results.NotCompared) != 1 || results.NotCompared[0].App != "newapp" ||
		results.NotCompared[0].Status != "awaiting-baseline" || results.NotCompared[0].Reason != "no-compatible-baseline" {
		t.Fatalf("notCompared = %+v", results.NotCompared)
	}

	for _, relative := range []string{
		"changes/app/desktop-chrome/state/previous.png",
		"changes/app/desktop-chrome/state/current.png",
		"changes/app/desktop-chrome/state/diff.png",
		"new/app/desktop-chrome/new.png",
		"removed/app/desktop-chrome/removed.png",
	} {
		if _, err := os.Stat(filepath.Join(output, filepath.FromSlash(relative))); err != nil {
			t.Errorf("missing asset %s: %v", relative, err)
		}
	}
	if _, err := os.Stat(filepath.Join(output, "new", "newapp", "pixel-7", "ready.png")); !os.IsNotExist(err) {
		t.Errorf("not-compared baseline-less project must not get a new asset, err=%v", err)
	}
	diffFile, err := os.Open(filepath.Join(output, "changes", "app", "desktop-chrome", "state", "diff.png"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := png.Decode(diffFile); err != nil {
		diffFile.Close()
		t.Fatal(err)
	}
	diffFile.Close()

	report, err := os.ReadFile(filepath.Join(output, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	reportText := string(report)
	for _, want := range []string{
		"baseline &lt;test&gt;",
		"Changed screenshots",
		"New screenshots (no baseline)",
		"Removed screenshots",
		"Pixel diff overlay",
	} {
		if !strings.Contains(reportText, want) {
			t.Errorf("report missing %q", want)
		}
	}
	summary, err := os.ReadFile(filepath.Join(output, "summary.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(summary), "Changed: **1**") {
		t.Fatalf("summary = %s", summary)
	}
	if !strings.Contains(stdout.String(), "Visual comparison complete: 1 changed, 1 new, 1 removed, 1 unchanged, 1 not compared.") {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestCompareWithoutBaselineOrScreenshots(t *testing.T) {
	root := t.TempDir()
	output := filepath.Join(root, "out")
	resultsFile := filepath.Join(output, "results.json")
	err := Compare(CompareOptions{
		Current: filepath.Join(root, "missing-current"),
		Output:  output,
		Results: resultsFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(resultsFile)
	if err != nil {
		t.Fatal(err)
	}
	var results Results
	if err := json.Unmarshal(data, &results); err != nil {
		t.Fatal(err)
	}
	if results.Baseline.Directory != nil || results.Baseline.Label != "none (no baseline found)" {
		t.Fatalf("baseline = %+v", results.Baseline)
	}
	if results.Summary.Changed != 0 || results.Summary.New != 0 || results.Summary.Removed != 0 {
		t.Fatalf("summary = %+v", results.Summary)
	}
	if results.Comparison == nil || results.Comparison.Complete || results.Comparison.Status != "not-run" || results.Comparison.Reason != "no-current-screenshots" {
		t.Fatalf("empty capture must not report a complete comparison: %+v", results.Comparison)
	}
	report, err := os.ReadFile(filepath.Join(output, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(report), "No changed screenshots.") {
		t.Fatalf("report = %s", report)
	}
	summary, err := os.ReadFile(filepath.Join(output, "summary.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(summary), "No visual screenshot changes detected.") {
		t.Fatalf("summary = %s", summary)
	}
}

func TestCompareReturnsImageError(t *testing.T) {
	root := t.TempDir()
	baseline := filepath.Join(root, "baseline")
	current := filepath.Join(root, "current")
	writeTestPNG(t, filepath.Join(baseline, "app", "desktop-chrome", "state.png"), 2, 2, white, nil)
	bad := filepath.Join(current, "app", "desktop-chrome", "state.png")
	if err := os.MkdirAll(filepath.Dir(bad), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, []byte("broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Compare(CompareOptions{Current: current, Baseline: baseline, Output: filepath.Join(root, "out")}); err == nil {
		t.Fatal("expected error")
	}
}

func TestAppendSummary(t *testing.T) {
	root := t.TempDir()
	resultsFile := filepath.Join(root, "results.json")
	results := Results{
		Baseline: BaselineInfo{Label: "baseline"},
		Summary:  Summary{Changed: 1, New: 1, Removed: 1, Unchanged: 2},
		Changed: []ChangedEntry{{
			App: "app", Device: "desktop-chrome", State: "state",
			DiffPixels: 1234, ComparisonPixels: 10000,
		}},
		NewScreenshots: []ScreenshotEntry{{App: "app", Device: "desktop-chrome", State: "new"}},
		Removed:        []ScreenshotEntry{{App: "app", Device: "desktop-chrome", State: "old"}},
	}
	data, err := json.Marshal(results)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(resultsFile, data, 0o644); err != nil {
		t.Fatal(err)
	}

	summaryFile := filepath.Join(root, "summary.md")
	for range 2 {
		if err := AppendSummary(SummaryOptions{
			Results: resultsFile, ReportURL: "https://example.test/report", SummaryFile: summaryFile,
		}); err != nil {
			t.Fatal(err)
		}
	}
	summary, err := os.ReadFile(summaryFile)
	if err != nil {
		t.Fatal(err)
	}
	text := string(summary)
	for _, want := range []string{
		"#### Changed screenshots", "1,234 px (12.34%)", "#### New screenshots", "#### Removed screenshots",
		"https://example.test/report",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("summary missing %q: %s", want, text)
		}
	}
	if strings.Count(text, "### Visual screenshot comparison") != 2 {
		t.Fatalf("summary should be appended twice: %s", text)
	}

	var stdout bytes.Buffer
	if err := AppendSummary(SummaryOptions{Results: resultsFile, ReportURL: "", Out: &stdout}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "[Visual diff report](index.html)") {
		t.Fatalf("stdout = %q", stdout.String())
	}
	if err := AppendSummary(SummaryOptions{Results: filepath.Join(root, "missing.json")}); err == nil {
		t.Fatal("expected missing results error")
	}
	if err := os.WriteFile(resultsFile, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := AppendSummary(SummaryOptions{Results: resultsFile}); err == nil {
		t.Fatal("expected invalid JSON error")
	}
}

func TestHelpers(t *testing.T) {
	if got := formatInt(999); got != "999" {
		t.Fatalf("formatInt(999) = %q", got)
	}
	if got := formatInt(1234567); got != "1,234,567" {
		t.Fatalf("formatInt(1234567) = %q", got)
	}
	if got := percentage(1, 0); got != 100 {
		t.Fatalf("percentage(1, 0) = %v", got)
	}
	if got := anchorFor("change", "app", "desktop-chrome", "state"); got != "change-app-desktop-chrome-state" {
		t.Fatalf("anchorFor = %q", got)
	}
	if got := absInt(-4); got != 4 {
		t.Fatalf("absInt(-4) = %d", got)
	}
	collection := comparisonCollection{
		changed:        []ChangedEntry{},
		newScreenshots: []ScreenshotEntry{},
		removed:        []ScreenshotEntry{},
	}
	applyComparisonResult(&collection, nil)
	if len(collection.unchanged) != 0 {
		t.Fatalf("nil result changed collection: %+v", collection)
	}
}

func TestCompareScopedBaselineProjectsAvoidsFalseNewEntries(t *testing.T) {
	root := t.TempDir()
	baseline := filepath.Join(root, "baseline")
	current := filepath.Join(root, "current")
	output := filepath.Join(root, "out")
	resultsFile := filepath.Join(output, "results.json")
	writeTestPNG(t, filepath.Join(baseline, "alpha", "desktop", "ready.png"), 2, 2, white, nil)
	writeTestPNG(t, filepath.Join(current, "alpha", "desktop", "ready.png"), 2, 2, black, nil)
	writeTestPNG(t, filepath.Join(current, "beta", "desktop", "ready.png"), 2, 2, white, nil)

	err := Compare(CompareOptions{
		Current:          current,
		Baseline:         baseline,
		Output:           output,
		Results:          resultsFile,
		BaselineLabel:    "scoped baseline",
		BaselineProjects: []string{"alpha"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var results Results
	data, err := os.ReadFile(resultsFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &results); err != nil {
		t.Fatal(err)
	}
	if results.Summary.New != 0 || results.Summary.Removed != 0 || results.Summary.Changed != 1 || results.Summary.NotCompared != 1 {
		t.Fatalf("scoped summary = %+v", results.Summary)
	}
	for _, entry := range results.NewScreenshots {
		if entry.App == "beta" {
			t.Fatalf("project without compatible baseline must not be classified new: %+v", entry)
		}
	}
}

func TestCompareSuppressesFalseRemovedEntriesForIncompleteCurrentCapture(t *testing.T) {
	root := t.TempDir()
	baseline := filepath.Join(root, "baseline")
	current := filepath.Join(root, "current")
	output := filepath.Join(root, "out")
	resultsFile := filepath.Join(output, "results.json")
	writeTestPNG(t, filepath.Join(baseline, "alpha", "desktop", "ready.png"), 2, 2, white, nil)
	writeTestPNG(t, filepath.Join(baseline, "alpha", "desktop", "secondary.png"), 2, 2, white, nil)
	writeTestPNG(t, filepath.Join(current, "alpha", "desktop", "ready.png"), 2, 2, white, nil)
	expected := []ExpectedScenario{
		{Platform: "web", App: "alpha", Device: "desktop", State: "ready", Outcome: "expected"},
		{Platform: "web", App: "alpha", Device: "desktop", State: "secondary", Outcome: "expected"},
	}

	err := Compare(CompareOptions{
		Current:          current,
		Baseline:         baseline,
		Output:           output,
		Results:          resultsFile,
		BaselineLabel:    "incomplete capture",
		ExpectedCoverage: expected,
	})
	if err != nil {
		t.Fatal(err)
	}
	var results Results
	data, err := os.ReadFile(resultsFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &results); err != nil {
		t.Fatal(err)
	}
	if results.Summary.Removed != 0 {
		t.Fatalf("incomplete current capture must not mark missing screenshot removed: %+v", results.Summary)
	}

	// When the current capture is complete, genuine removal is still reported.
	if err := os.MkdirAll(filepath.Join(current, "alpha", "desktop"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestPNG(t, filepath.Join(current, "alpha", "desktop", "secondary.png"), 2, 2, white, nil)
	// Remove the file to represent a genuine removal while expected coverage still requires it.
	if err := os.Remove(filepath.Join(current, "alpha", "desktop", "secondary.png")); err != nil {
		t.Fatal(err)
	}
	completeExpected := []ExpectedScenario{
		{Platform: "web", App: "alpha", Device: "desktop", State: "ready", Outcome: "expected"},
	}
	err = Compare(CompareOptions{
		Current:          current,
		Baseline:         baseline,
		Output:           filepath.Join(root, "out-complete"),
		Results:          filepath.Join(root, "out-complete", "results.json"),
		BaselineLabel:    "complete capture removal",
		ExpectedCoverage: completeExpected,
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(filepath.Join(root, "out-complete", "results.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &results); err != nil {
		t.Fatal(err)
	}
	if results.Summary.Removed != 1 {
		t.Fatalf("complete capture should report genuine removal: %+v", results.Summary)
	}
}

func TestCompareDistinguishesNotComparedFromUnchangedAndNew(t *testing.T) {
	root := t.TempDir()
	baseline := filepath.Join(root, "baseline")
	current := filepath.Join(root, "current")
	output := filepath.Join(root, "out")
	resultsFile := filepath.Join(output, "results.json")
	writeTestPNG(t, filepath.Join(baseline, "alpha", "desktop", "ready.png"), 2, 2, white, nil)
	writeTestPNG(t, filepath.Join(current, "alpha", "desktop", "ready.png"), 2, 2, white, nil)
	writeTestPNG(t, filepath.Join(current, "alpha", "desktop", "new-state.png"), 2, 2, white, nil)
	writeTestPNG(t, filepath.Join(current, "beta", "desktop", "ready.png"), 2, 2, white, nil)

	err := Compare(CompareOptions{
		Current:        current,
		Baseline:       baseline,
		Output:         output,
		Results:        resultsFile,
		BaselineLabel:  "per-project baselines",
		BaselineStatus: "available",
		BaselineProjectStates: []BaselineProjectState{
			{App: "alpha", Status: "available", Reason: "available"},
			{App: "beta", Status: "awaiting-baseline", Reason: "no-prior-baseline"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var results Results
	data, err := os.ReadFile(resultsFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &results); err != nil {
		t.Fatal(err)
	}
	if results.Summary.Unchanged != 1 || results.Summary.New != 1 ||
		results.Summary.NotCompared != 1 || results.Summary.Changed != 0 || results.Summary.Removed != 0 {
		t.Fatalf("summary = %+v", results.Summary)
	}
	if len(results.Unchanged) != 1 || results.Unchanged[0].App != "alpha" || results.Unchanged[0].State != "ready" {
		t.Fatalf("unchanged = %+v", results.Unchanged)
	}
	if len(results.NewScreenshots) != 1 || results.NewScreenshots[0].App != "alpha" || results.NewScreenshots[0].State != "new-state" {
		t.Fatalf("new = %+v", results.NewScreenshots)
	}
	if len(results.NotCompared) != 1 || results.NotCompared[0].App != "beta" ||
		results.NotCompared[0].Status != "awaiting-baseline" || results.NotCompared[0].Reason != "no-prior-baseline" {
		t.Fatalf("not compared = %+v", results.NotCompared)
	}
	if results.Comparison == nil || results.Comparison.Complete || results.Comparison.Status != "compared" {
		t.Fatalf("comparison outcome = %+v", results.Comparison)
	}
	projects := map[string]ProjectComparison{}
	for _, project := range results.Comparison.Projects {
		projects[project.App] = project
	}
	if projects["alpha"].Unchanged != 1 || projects["alpha"].New != 1 || projects["alpha"].Status != "compared" {
		t.Fatalf("alpha project = %+v", projects["alpha"])
	}
	if projects["beta"].NotCompared != 1 || projects["beta"].Status != "awaiting-baseline" ||
		projects["beta"].Reason != "no-prior-baseline" {
		t.Fatalf("beta project = %+v", projects["beta"])
	}
	summary := RenderSummary(results, "index.html")
	if !strings.Contains(summary, "Not compared: **1**") || !strings.Contains(summary, "beta") {
		t.Fatalf("summary = %s", summary)
	}
}

func TestCompareAllBaselinesUnavailableNeverCreatesNewEntries(t *testing.T) {
	for _, status := range []string{"awaiting-baseline", "unavailable"} {
		t.Run(status, func(t *testing.T) {
			root := t.TempDir()
			current := filepath.Join(root, "current")
			output := filepath.Join(root, "out")
			resultsFile := filepath.Join(output, "results.json")
			writeTestPNG(t, filepath.Join(current, "alpha", "desktop", "ready.png"), 2, 2, white, nil)
			writeTestPNG(t, filepath.Join(current, "beta", "desktop", "ready.png"), 2, 2, white, nil)

			err := Compare(CompareOptions{
				Current:        current,
				Baseline:       filepath.Join(root, "missing-baseline"),
				Output:         output,
				Results:        resultsFile,
				BaselineLabel:  "none (first run)",
				BaselineStatus: status,
				BaselineReason: "no-prior-baseline",
				BaselineProjectStates: []BaselineProjectState{
					{App: "alpha", Status: status, Reason: "no-prior-baseline"},
					{App: "beta", Status: status, Reason: "no-prior-baseline"},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			var results Results
			data, err := os.ReadFile(resultsFile)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(data, &results); err != nil {
				t.Fatal(err)
			}
			if results.Summary.New != 0 || results.Summary.Changed != 0 || results.Summary.Removed != 0 ||
				results.Summary.Unchanged != 0 || results.Summary.NotCompared != 2 {
				t.Fatalf("summary = %+v", results.Summary)
			}
			if results.Comparison == nil || results.Comparison.Status != status || results.Comparison.Complete {
				t.Fatalf("comparison = %+v", results.Comparison)
			}
			for _, entry := range results.NotCompared {
				if entry.Status != status || entry.Reason != "no-prior-baseline" {
					t.Fatalf("not compared entry = %+v", entry)
				}
			}
		})
	}
}

func TestCompareEmptyCaptureNeverReportsCompleteComparison(t *testing.T) {
	cases := []struct {
		name           string
		baselineFile   bool
		opts           CompareOptions
		currentIsEmpty bool
	}{
		{
			name:           "missing current with available baseline",
			baselineFile:   true,
			currentIsEmpty: false,
		},
		{
			name:           "empty current directory with available baseline",
			baselineFile:   true,
			currentIsEmpty: true,
		},
		{
			name:           "missing current with awaiting baseline state",
			baselineFile:   true,
			currentIsEmpty: false,
			opts:           CompareOptions{BaselineStatus: "awaiting-baseline", BaselineReason: "no-prior-baseline"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			root := t.TempDir()
			baseline := filepath.Join(root, "baseline")
			current := filepath.Join(root, "current")
			output := filepath.Join(root, "out")
			resultsFile := filepath.Join(output, "results.json")
			if testCase.baselineFile {
				writeTestPNG(t, filepath.Join(baseline, "alpha", "desktop", "ready.png"), 2, 2, white, nil)
			}
			if testCase.currentIsEmpty {
				if err := os.MkdirAll(current, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			opts := testCase.opts
			opts.Current = current
			opts.Baseline = baseline
			opts.Output = output
			opts.Results = resultsFile
			opts.BaselineLabel = "empty capture baseline"
			if err := Compare(opts); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(resultsFile)
			if err != nil {
				t.Fatal(err)
			}
			var results Results
			if err := json.Unmarshal(data, &results); err != nil {
				t.Fatal(err)
			}
			if results.Comparison == nil || results.Comparison.Complete ||
				results.Comparison.Status != "not-run" || results.Comparison.Reason != "no-current-screenshots" {
				t.Fatalf("empty capture comparison = %+v", results.Comparison)
			}
			if results.Summary.Current != 0 || results.Summary.New != 0 || results.Summary.Removed != 0 ||
				results.Summary.Unchanged != 0 || results.Summary.NotCompared != 0 {
				t.Fatalf("empty capture summary = %+v", results.Summary)
			}
			if len(results.Comparison.Projects) != 0 {
				t.Fatalf("empty capture projects = %+v", results.Comparison.Projects)
			}
		})
	}
}

func TestCompareStandaloneBaselineValidityMatrix(t *testing.T) {
	types := []struct {
		name       string
		setup      func(baseline, current string)
		opts       CompareOptions
		wantNew    int
		wantNotCmp int
		wantReason string
	}{
		{
			name: "absent baseline",
			setup: func(_, current string) {
				writeTestPNG(t, filepath.Join(current, "alpha", "desktop", "ready.png"), 2, 2, white, nil)
			},
			opts:       CompareOptions{},
			wantNotCmp: 1,
			wantReason: "no-baseline-available",
		},
		{
			name: "empty baseline",
			setup: func(baseline, current string) {
				if err := os.MkdirAll(baseline, 0o755); err != nil {
					t.Fatal(err)
				}
				writeTestPNG(t, filepath.Join(current, "alpha", "desktop", "ready.png"), 2, 2, white, nil)
			},
			opts:       CompareOptions{},
			wantNotCmp: 1,
			wantReason: "no-baseline-available",
		},
		{
			name: "unrelated baseline",
			setup: func(baseline, current string) {
				writeTestPNG(t, filepath.Join(baseline, "other", "desktop", "ready.png"), 2, 2, white, nil)
				writeTestPNG(t, filepath.Join(current, "alpha", "desktop", "ready.png"), 2, 2, white, nil)
			},
			opts:       CompareOptions{},
			wantNotCmp: 1,
			wantReason: "no-compatible-baseline",
		},
		{
			name: "partially available baseline preserves genuine new",
			setup: func(baseline, current string) {
				writeTestPNG(t, filepath.Join(baseline, "alpha", "desktop", "ready.png"), 2, 2, white, nil)
				writeTestPNG(t, filepath.Join(current, "alpha", "desktop", "ready.png"), 2, 2, white, nil)
				writeTestPNG(t, filepath.Join(current, "alpha", "desktop", "new.png"), 2, 2, white, nil)
				writeTestPNG(t, filepath.Join(current, "beta", "desktop", "ready.png"), 2, 2, white, nil)
			},
			opts:       CompareOptions{},
			wantNew:    1,
			wantNotCmp: 1,
			wantReason: "no-compatible-baseline",
		},
		{
			name: "valid compatible baseline detects genuine new",
			setup: func(baseline, current string) {
				writeTestPNG(t, filepath.Join(baseline, "alpha", "desktop", "ready.png"), 2, 2, white, nil)
				writeTestPNG(t, filepath.Join(current, "alpha", "desktop", "ready.png"), 2, 2, white, nil)
				writeTestPNG(t, filepath.Join(current, "alpha", "desktop", "new.png"), 2, 2, white, nil)
			},
			opts:    CompareOptions{},
			wantNew: 1,
		},
		{
			name: "explicit available selection without matching files fails closed",
			setup: func(baseline, current string) {
				writeTestPNG(t, filepath.Join(baseline, "other", "desktop", "ready.png"), 2, 2, white, nil)
				writeTestPNG(t, filepath.Join(current, "alpha", "desktop", "ready.png"), 2, 2, white, nil)
			},
			opts: CompareOptions{
				BaselineStatus: "available",
				BaselineProjectStates: []BaselineProjectState{
					{App: "alpha", Status: "available", Reason: "available"},
				},
			},
			wantNotCmp: 1,
			wantReason: "baseline-files-missing",
		},
	}
	for _, testCase := range types {
		t.Run(testCase.name, func(t *testing.T) {
			work := t.TempDir()
			baseline := filepath.Join(work, "baseline")
			current := filepath.Join(work, "current")
			output := filepath.Join(work, "out")
			resultsFile := filepath.Join(output, "results.json")
			testCase.setup(baseline, current)
			opts := testCase.opts
			opts.Current = current
			opts.Baseline = baseline
			opts.Output = output
			opts.Results = resultsFile
			opts.BaselineLabel = "standalone baseline"
			if err := Compare(opts); err != nil {
				t.Fatal(err)
			}
			var results Results
			data, err := os.ReadFile(resultsFile)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(data, &results); err != nil {
				t.Fatal(err)
			}
			if results.Summary.New != testCase.wantNew || results.Summary.NotCompared != testCase.wantNotCmp {
				t.Fatalf("summary = %+v, want new=%d notCompared=%d", results.Summary, testCase.wantNew, testCase.wantNotCmp)
			}
			if testCase.wantNotCmp > 0 {
				if len(results.NotCompared) != testCase.wantNotCmp || results.NotCompared[0].Reason != testCase.wantReason {
					t.Fatalf("notCompared = %+v, want reason %s", results.NotCompared, testCase.wantReason)
				}
			}
			if testCase.wantNew > 0 {
				if len(results.NewScreenshots) != testCase.wantNew || results.NewScreenshots[0].App != "alpha" {
					t.Fatalf("new = %+v", results.NewScreenshots)
				}
			}
		})
	}
}

func writePNGHeaderOnly(t *testing.T, path string, width, height uint32) {
	t.Helper()
	var buffer bytes.Buffer
	buffer.Write([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a})
	writeChunk := func(kind string, data []byte) {
		length := make([]byte, 4)
		binary.BigEndian.PutUint32(length, uint32(len(data)))
		buffer.Write(length)
		buffer.WriteString(kind)
		buffer.Write(data)
		crc := crc32.ChecksumIEEE(append([]byte(kind), data...))
		checksum := make([]byte, 4)
		binary.BigEndian.PutUint32(checksum, crc)
		buffer.Write(checksum)
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], width)
	binary.BigEndian.PutUint32(ihdr[4:8], height)
	ihdr[8] = 8
	ihdr[9] = 2
	writeChunk("IHDR", ihdr)
	writeChunk("IEND", nil)
	if err := os.WriteFile(path, buffer.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadPNGRejectsOversizedImagesAndSymlinks(t *testing.T) {
	root := t.TempDir()
	cases := []struct {
		name string
		file func(string)
		want string
	}{
		{
			name: "dimension limit",
			file: func(path string) { writePNGHeaderOnly(t, path, MaxScreenshotDimension+1, 1) },
			want: "exceed limits",
		},
		{
			name: "pixel limit",
			file: func(path string) {
				writePNGHeaderOnly(t, path, MaxScreenshotDimension, uint32(MaxScreenshotPixels/int64(MaxScreenshotDimension))+1)
			},
			want: "exceed limits",
		},
		{
			name: "byte size limit",
			file: func(path string) {
				file, err := os.Create(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := file.Truncate(maxScreenshotBytes + 1); err != nil {
					file.Close()
					t.Fatal(err)
				}
				if err := file.Close(); err != nil {
					t.Fatal(err)
				}
			},
			want: "exceeds",
		},
		{
			name: "symlink",
			file: func(path string) {
				realPath := filepath.Join(root, "real.png")
				writeTestPNG(t, realPath, 2, 2, white, nil)
				if err := os.Symlink(realPath, path); err != nil {
					t.Fatal(err)
				}
			},
			want: "non-symlink",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "image.png")
			tc.file(path)
			if _, err := loadPNG(path); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("loadPNG error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestCollectPngsRejectsSymlinkScreenshot(t *testing.T) {
	root := t.TempDir()
	realPath := filepath.Join(root, "outside.png")
	writeTestPNG(t, realPath, 2, 2, white, nil)
	dir := filepath.Join(root, "app", "desktop")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realPath, filepath.Join(dir, "state.png")); err != nil {
		t.Fatal(err)
	}
	if _, err := collectPngs(filepath.Join(root, "app")); err == nil || !strings.Contains(err.Error(), "non-symlink") {
		t.Fatalf("collectPngs error = %v, want symlink rejection", err)
	}
}
