package main

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peterjokumsen/ci-reporting/internal/version"
)

func writeTestScreenshot(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	file, err := os.Create(path)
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

func TestRunBuildWithMetadataAndExpectedCoverage(t *testing.T) {
	root := t.TempDir()
	current := filepath.Join(root, "current")
	writeTestScreenshot(t, filepath.Join(current, "consumer-app", "desktop", "ready.png"))
	expectedPath := filepath.Join(root, "expected.json")
	if err := os.WriteFile(expectedPath, []byte(`[{"platform":"web","app":"consumer-app","device":"desktop","state":"ready","theme":"light"},{"platform":"web","app":"consumer-app","device":"phone","state":"ready","theme":"light"}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	metadataPath := filepath.Join(root, "metadata.json")
	if err := os.WriteFile(metadataPath, []byte(`{
		"baseline": {"label": "cli baseline"},
		"capture": {"status": "succeeded", "scope": "full", "complete": true},
		"comparison": {"status": "compared", "complete": true}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(root, "report")
	runBuild([]string{
		"--current", current,
		"--output", output,
		"--baseline-label", "cli baseline",
		"--expected-coverage", expectedPath,
		"--metadata", metadataPath,
	})
	raw, err := os.ReadFile(filepath.Join(output, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{`"baseline"`, `"expected"`, `"capture"`, `"comparison"`} {
		if !contains(text, want) {
			t.Errorf("manifest missing %s: %s", want, text)
		}
	}
}

func contains(value, needle string) bool {
	for index := 0; index+len(needle) <= len(value); index++ {
		if value[index:index+len(needle)] == needle {
			return true
		}
	}
	return false
}

func TestRunAssembleWithAllOptions(t *testing.T) {
	root := t.TempDir()
	reportDir := filepath.Join(root, "report")
	writeTestScreenshot(t, filepath.Join(root, "source.png"))
	manifest := `{
		"schemaVersion": 1,
		"generatedAt": "2026-12-28T00:00:00Z",
		"summary": {"changed": 0, "new": 0, "removed": 0, "unchanged": 0, "total": 0},
		"entries": []
	}`
	if err := os.MkdirAll(reportDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(reportDir, "manifest.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(reportDir, "index.html"), []byte("report"), 0o644); err != nil {
		t.Fatal(err)
	}
	siteDir := filepath.Join(root, "existing-site")
	output := filepath.Join(root, "site")
	runAssemble([]string{
		"--site", siteDir,
		"--report", reportDir,
		"--output", output,
		"--kind", "pr",
		"--pr-number", "7",
		"--max-prs", "2",
		"--run-url", "https://github.com/example-org/example-app/actions/runs/1",
		"--updated-at", "2026-12-28T00:00:00Z",
	})
	if _, err := os.Stat(filepath.Join(output, "pr", "7", "meta.json")); err != nil {
		t.Fatalf("assembled report missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(output, "index.html")); err != nil {
		t.Fatalf("root index missing: %v", err)
	}

	nightly := filepath.Join(root, "nightly-site")
	runAssemble([]string{
		"--report", reportDir,
		"--output", nightly,
		"--kind", "nightly",
	})
	if _, err := os.Stat(filepath.Join(nightly, "nightly", "meta.json")); err != nil {
		t.Fatalf("nightly report missing: %v", err)
	}
}

func TestRunVersion(t *testing.T) {
	original := version.Version
	t.Cleanup(func() { version.Version = original })
	version.Version = "v9.8.7"
	var output strings.Builder
	runVersion(&output)
	if got := output.String(); got != "ci-report v9.8.7\n" {
		t.Fatalf("runVersion() = %q", got)
	}
}

func TestRunCompareWritesResultsAndReport(t *testing.T) {
	root := t.TempDir()
	current := filepath.Join(root, "current")
	writeTestScreenshot(t, filepath.Join(current, "consumer-app", "desktop", "ready.png"))
	output := filepath.Join(root, "diff")
	results := filepath.Join(root, "results.json")
	runCompare([]string{
		"--current", current,
		"--baseline", filepath.Join(root, "missing-baseline"),
		"--output", output,
		"--results", results,
		"--baseline-label", "test baseline",
	})
	if _, err := os.Stat(results); err != nil {
		t.Fatalf("comparison results missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(output, "index.html")); err != nil {
		t.Fatalf("comparison report missing: %v", err)
	}
}
