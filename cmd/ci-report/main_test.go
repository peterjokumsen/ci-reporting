package main

import (
	"encoding/json"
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	raw, err := os.ReadFile(results)
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Summary struct {
			New         int `json:"new"`
			NotCompared int `json:"notCompared"`
		} `json:"summary"`
		NotCompared []struct {
			App    string `json:"app"`
			Status string `json:"status"`
			Reason string `json:"reason"`
		} `json:"notCompared"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Summary.New != 0 || parsed.Summary.NotCompared != 1 || len(parsed.NotCompared) != 1 ||
		parsed.NotCompared[0].Reason != "no-baseline-available" {
		t.Fatalf("standalone missing baseline must not classify current screenshot as new: %s", raw)
	}
}

func TestRunDashboardVisualAndCollectCLI(t *testing.T) {
	root := t.TempDir()
	evidence := filepath.Join(root, "evidence")
	if err := os.MkdirAll(evidence, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(evidence, "run.json"), []byte(`{
		"id": 77, "run_attempt": 1, "html_url": "https://github.com/acme/widgets/actions/runs/77",
		"event": "push", "name": "build", "status": "completed", "conclusion": "success",
		"head_sha": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "head_branch": "main",
		"run_started_at": "2026-12-28T10:00:00Z", "updated_at": "2026-12-28T10:01:00Z"
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(evidence, "jobs.json"), []byte(`{"jobs":[{"id":1,"name":"build","status":"completed","conclusion":"success","started_at":"2026-12-28T10:00:00Z","completed_at":"2026-12-28T10:00:30Z"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(root, "config.json")
	if err := os.WriteFile(configPath, []byte(`{
		"gate":{"requiredJobs":["build"],"producer":"ci"},
		"producer":{"id":"reporting","label":"Report"},
		"extension":{"configured":true}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	extensionPath := filepath.Join(root, "extension.json")
	if err := os.WriteFile(extensionPath, []byte(`{"custom":{"value":1}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	dashboard := filepath.Join(root, "dashboard.json")
	runDashboard([]string{
		"--evidence", evidence,
		"--output", dashboard,
		"--repository", "acme/widgets",
		"--config", configPath,
		"--extension", extensionPath,
		"--generated-at", "2026-12-28T10:02:00Z",
	})
	raw, err := os.ReadFile(dashboard)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"configured": true`, `"custom"`, `"reporting"`, `"status": "success"`} {
		if !contains(string(raw), want) {
			t.Errorf("dashboard missing %s: %s", want, raw)
		}
	}

	visualDir := filepath.Join(root, "visual")
	if err := os.MkdirAll(filepath.Join(visualDir, "screenshots", "app", "desktop"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestScreenshot(t, filepath.Join(visualDir, "screenshots", "app", "desktop", "ready.png"))
	if err := os.WriteFile(filepath.Join(visualDir, "baseline.json"), []byte(`{"status":"awaiting-baseline","label":"none (first run)","reason":"no-prior-baseline"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(visualDir, "expected.json"), []byte(`{"expected":[{"platform":"web","app":"app","device":"desktop","state":"ready","theme":"light"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	metadata := filepath.Join(visualDir, "metadata.json")
	visualEvidence := filepath.Join(visualDir, "visual-evidence.json")
	runVisual([]string{
		"--baseline-selection", filepath.Join(visualDir, "baseline.json"),
		"--expected-coverage", filepath.Join(visualDir, "expected.json"),
		"--screenshots", filepath.Join(visualDir, "screenshots"),
		"--capture-result", "success",
		"--compare-result", "skipped",
		"--metadata-output", metadata,
		"--evidence-output", visualEvidence,
	})
	for _, path := range []string{metadata, visualEvidence} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("missing visual output %s: %v", path, err)
		}
	}

	ghBin := filepath.Join(root, "bin")
	if err := os.MkdirAll(ghBin, 0o755); err != nil {
		t.Fatal(err)
	}
	ghScript := `#!/usr/bin/env bash
set -euo pipefail
if [[ "$1" == "api" ]]; then
  url="$2"
  case "$url" in
    *"/actions/runs/77/attempts/1/jobs"*) echo '{"total_count":1,"jobs":[{"id":1,"name":"build","status":"completed","conclusion":"success"}]}' ;;
    *"/actions/runs/77/attempts/1") echo '{"id":77,"run_attempt":1,"html_url":"https://github.com/acme/widgets/actions/runs/77","event":"push","name":"build","status":"completed","conclusion":"success","head_sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","head_branch":"main","run_started_at":"2026-12-28T10:00:00Z","repository":{"full_name":"acme/widgets"},"head_repository":{"full_name":"acme/widgets"}}' ;;
    *"/actions/runs/77/artifacts"*) echo '{"total_count":0,"artifacts":[]}' ;;
    *"/actions/runs/77") echo '{"id":77,"run_attempt":1,"head_sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","status":"completed","conclusion":"success","run_started_at":"2026-12-28T10:00:00Z","repository":{"full_name":"acme/widgets"}}' ;;
    *"/check-runs"*) echo '{"total_count":0,"check_runs":[]}' ;;
    *) echo "unexpected $url" >&2; exit 1 ;;
  esac
  exit 0
fi
exit 1
`
	if err := os.WriteFile(filepath.Join(ghBin, "gh"), []byte(ghScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", ghBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	collected := filepath.Join(root, "collected")
	runCollect([]string{
		"--repository", "acme/widgets",
		"--run-id", "77",
		"--run-attempt", "1",
		"--output-dir", collected,
	})
	for _, name := range []string{"run.json", "jobs.json", "artifacts.json", "checks.json", "context.json"} {
		if _, err := os.Stat(filepath.Join(collected, name)); err != nil {
			t.Fatalf("missing collected file %s: %v", name, err)
		}
	}
}

func TestRunCompareValidBaselineDetectsGenuineNewScreenshot(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	baseline := filepath.Join(root, "baseline")
	current := filepath.Join(root, "current")
	writeTestScreenshot(t, filepath.Join(baseline, "consumer-app", "desktop", "ready.png"))
	writeTestScreenshot(t, filepath.Join(current, "consumer-app", "desktop", "ready.png"))
	writeTestScreenshot(t, filepath.Join(current, "consumer-app", "desktop", "new-state.png"))
	results := filepath.Join(root, "results.json")
	runCompare([]string{
		"--current", current,
		"--baseline", baseline,
		"--output", filepath.Join(root, "diff"),
		"--results", results,
		"--baseline-label", "valid baseline",
	})
	raw, err := os.ReadFile(results)
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Summary struct {
			New         int `json:"new"`
			Unchanged   int `json:"unchanged"`
			NotCompared int `json:"notCompared"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Summary.New != 1 || parsed.Summary.Unchanged != 1 || parsed.Summary.NotCompared != 0 {
		t.Fatalf("valid baseline summary = %+v", parsed.Summary)
	}
}
