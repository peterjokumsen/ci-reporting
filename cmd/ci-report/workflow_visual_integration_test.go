package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type workflowVisualRun struct {
	id        int64
	createdAt string
	files     map[string][]byte
}

type workflowExpectedScenario struct {
	app   string
	state string
}

func expectedCoverageDocument(scenarios ...workflowExpectedScenario) map[string]any {
	entries := make([]any, 0, len(scenarios))
	for _, scenario := range scenarios {
		entries = append(entries, map[string]any{
			"platform": "web",
			"app":      scenario.app,
			"device":   "desktop",
			"state":    scenario.state,
			"theme":    "light",
		})
	}
	return map[string]any{"expected": entries}
}

func pngFixtureBytes(t *testing.T) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fixture.png")
	writeTestScreenshot(t, path)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestMain(m *testing.M) {
	code := m.Run()
	if workflowBinaryCache.dir != "" {
		_ = os.RemoveAll(workflowBinaryCache.dir)
	}
	os.Exit(code)
}

var workflowBinaryCache struct {
	mu      sync.Mutex
	dir     string
	outputs map[string]string
}

func workflowTestBinary(t *testing.T, pkg, versionValue string) string {
	t.Helper()
	key := pkg + "|" + versionValue
	workflowBinaryCache.mu.Lock()
	defer workflowBinaryCache.mu.Unlock()
	if output, ok := workflowBinaryCache.outputs[key]; ok {
		return output
	}
	if workflowBinaryCache.dir == "" {
		dir, err := os.MkdirTemp("", "ci-report-workflow-bin-*")
		if err != nil {
			t.Fatal(err)
		}
		workflowBinaryCache.dir = dir
		workflowBinaryCache.outputs = map[string]string{}
	}
	output := filepath.Join(workflowBinaryCache.dir, strings.NewReplacer("/", "-", ".", "").Replace(pkg)+"-"+versionValue)
	store := t.TempDir()
	build := filepath.Join(store, filepath.Base(output))
	buildWorkflowTestBinary(t, pkg, build, versionValue)
	data, err := os.ReadFile(build)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output, data, 0o755); err != nil {
		t.Fatal(err)
	}
	workflowBinaryCache.outputs[key] = output
	return output
}

func buildWorkflowTestBinary(t *testing.T, pkg, output, versionValue string) {
	t.Helper()
	args := []string{"build"}
	if versionValue != "" {
		args = append(args, "-ldflags", "-X github.com/peterjokumsen/ci-reporting/internal/version.Version="+versionValue)
	}
	args = append(args, "-o", output, pkg)
	command := exec.Command("go", args...)
	command.Dir = repoRoot(t)
	if outputBytes, err := command.CombinedOutput(); err != nil {
		t.Fatalf("go build %s failed: %v\n%s", pkg, err, outputBytes)
	}
}

func copyWorkflowExecutable(t *testing.T, source, target string) {
	t.Helper()
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, data, 0o755); err != nil {
		t.Fatal(err)
	}
}

func writeWorkflowFakeGitHub(t *testing.T, root string) string {
	t.Helper()
	bin := filepath.Join(root, "fake-bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	script := `#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >> "$GH_CALL_LOG"
if [[ "${1:-}" == "run" && "${2:-}" == "list" ]]; then
  cat "$FIXTURE_DIR/runs.json"
  exit 0
fi
if [[ "${1:-}" == "api" ]]; then
  endpoint=""
  for arg in "$@"; do endpoint="$arg"; done
  endpoint="${endpoint%%\?*}"
  if [[ "$endpoint" =~ /actions/artifacts/([0-9]+)/zip$ ]]; then
    cat "$FIXTURE_DIR/artifact-${BASH_REMATCH[1]}.zip"
    exit 0
  fi
  if [[ "$endpoint" =~ /actions/runs/([0-9]+)/artifacts$ ]]; then
    cat "$FIXTURE_DIR/artifacts-${BASH_REMATCH[1]}.json"
    exit 0
  fi
  if [[ "$endpoint" =~ /actions/runs/([0-9]+)/attempts/([0-9]+)$ ]]; then
    cat "$FIXTURE_DIR/run-${BASH_REMATCH[1]}-${BASH_REMATCH[2]}.json"
    exit 0
  fi
  if [[ "$endpoint" =~ /actions/runs/([0-9]+)$ ]]; then
    cat "$FIXTURE_DIR/run-${BASH_REMATCH[1]}-1.json"
    exit 0
  fi
fi
echo "unexpected gh args: $*" >&2
exit 1
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func writeWorkflowBaselineFixture(
	t *testing.T,
	fixtureDir, artifactName string,
	runs []workflowVisualRun,
) {
	t.Helper()
	if err := os.MkdirAll(fixtureDir, 0o755); err != nil {
		t.Fatal(err)
	}
	listed := make([]any, 0, len(runs))
	for _, run := range runs {
		created, err := time.Parse(time.RFC3339, run.createdAt)
		if err != nil {
			t.Fatal(err)
		}
		sha := fmt.Sprintf("%040x", run.id)
		runURL := fmt.Sprintf("https://github.com/acme/widgets/actions/runs/%d", run.id)
		listed = append(listed, map[string]any{
			"databaseId": run.id, "attempt": 1, "conclusion": "success",
			"createdAt": run.createdAt, "headSha": sha, "url": runURL,
		})
		attempt := map[string]any{
			"id": run.id, "run_attempt": 1, "head_sha": sha,
			"status": "completed", "conclusion": "success",
			"run_started_at": run.createdAt,
			"repository":     map[string]any{"full_name": "acme/widgets"},
		}
		writeJSONFixture(t, filepath.Join(fixtureDir, fmt.Sprintf("run-%d-1.json", run.id)), attempt)
		artifactID := run.id*10 + 1
		artifactCreated := created.Add(time.Minute).Format(time.RFC3339)
		writeJSONFixture(t, filepath.Join(fixtureDir, fmt.Sprintf("artifacts-%d.json", run.id)), map[string]any{
			"total_count": 1,
			"artifacts": []any{map[string]any{
				"id": artifactID, "name": artifactName, "expired": false,
				"created_at": artifactCreated,
			}},
		})
		entries := make([]zipFixtureEntry, 0, len(run.files))
		for path, data := range run.files {
			entries = append(entries, zipFixtureEntry{name: path, content: string(data)})
		}
		writeZipFixture(t, filepath.Join(fixtureDir, fmt.Sprintf("artifact-%d.zip", artifactID)), entries)
	}
	writeJSONFixture(t, filepath.Join(fixtureDir, "runs.json"), listed)
}

func writeWorkflowScreenshots(t *testing.T, root string, screenshots map[string][]byte) {
	t.Helper()
	for relative, data := range screenshots {
		target := filepath.Join(root, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func writeOldCLIWrapper(t *testing.T, wrapperPath, actualPath string) {
	t.Helper()
	escaped := strings.ReplaceAll(actualPath, "'", "'\\''")
	script := `#!/usr/bin/env bash
set -euo pipefail
if [[ "${2:-}" == "--help" ]]; then
  case "${1:-}" in
    baseline)
      printf '%s\n' "Usage of baseline:" "  -workflows string" "  -repository string" "  -destination string" "  -exclude-run-id int"
      exit 0
      ;;
    compare)
      printf '%s\n' "Usage of compare:" "  -current string" "  -baseline string" "  -results string"
      exit 0
      ;;
    visual)
      printf '%s\n' "Usage of visual:" "  -baseline-selection string" "  -screenshots string"
      exit 0
      ;;
  esac
fi
cmd="${1:-}"
for arg in "$@"; do
  case "$cmd:$arg" in
    baseline:--current|baseline:--source-run-id|baseline:--source-created-at|baseline:--expected-coverage)
      echo "legacy CLI rejected unsupported baseline flag: $arg" >&2
      exit 2
      ;;
    compare:--baseline-projects|compare:--baseline-selection|compare:--expected-coverage)
      echo "legacy CLI rejected unsupported compare flag: $arg" >&2
      exit 2
      ;;
    visual:--scope|visual:--expected-coverage)
      echo "legacy CLI rejected unsupported visual flag: $arg" >&2
      exit 2
      ;;
  esac
done
exec '` + escaped + `' "$@"
`
	if err := os.MkdirAll(filepath.Dir(wrapperPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wrapperPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func setupReusableVisualIntegration(
	t *testing.T,
	root, cliBinary, artifactName, sourceRunID, sourceCreatedAt string,
	expected map[string]any,
	runs []workflowVisualRun,
	current map[string][]byte,
) map[string]string {
	t.Helper()
	copyWorkflowExecutable(t, cliBinary, filepath.Join(root, "dist", "tooling", "cli", "ci-report"))
	writeJSONFixture(t, filepath.Join(root, "dist", "report-config.json"), map[string]any{
		"visual": map[string]any{
			"artifactName":         artifactName,
			"workflows":            []string{"ci.yml"},
			"screenshotsPath":      "shots",
			"expectedCoveragePath": "expected.json",
			"job":                  "e2e",
			"branch":               "main",
			"scope":                "full",
		},
	})
	evidence := filepath.Join(root, "evidence")
	writeJSONFixture(t, filepath.Join(evidence, "context.json"), map[string]any{"runId": 500})
	writeJSONFixture(t, filepath.Join(evidence, "jobs.json"), map[string]any{"jobs": []any{
		map[string]any{"name": "e2e", "status": "completed", "conclusion": "success"},
	}})
	writeJSONFixture(t, filepath.Join(evidence, "expected.json"), expected)
	writeWorkflowScreenshots(t, filepath.Join(evidence, "shots"), current)
	fakeBin := writeWorkflowFakeGitHub(t, root)
	fixtureDir := filepath.Join(root, "fixture")
	writeWorkflowBaselineFixture(t, fixtureDir, artifactName, runs)
	return map[string]string{
		"GITHUB_REPOSITORY": "acme/widgets",
		"SOURCE_RUN_ID":     sourceRunID,
		"SOURCE_CREATED_AT": sourceCreatedAt,
		"TRUSTED_BRANCH":    "main",
		"FIXTURE_DIR":       fixtureDir,
		"GH_CALL_LOG":       filepath.Join(root, "gh-calls.log"),
		"PATH":              fakeBin + string(os.PathListSeparator) + os.Getenv("PATH"),
	}
}

func readWorkflowJSON(t *testing.T, path string, target any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, target); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
}

func baselineProjectRunID(t *testing.T, path, app string) int64 {
	t.Helper()
	type baselineRun struct {
		RunID any `json:"runId"`
	}
	var document struct {
		Status   string       `json:"status"`
		Reason   string       `json:"reason"`
		Label    string       `json:"label"`
		Run      *baselineRun `json:"run"`
		Projects []struct {
			App    string       `json:"app"`
			Status string       `json:"status"`
			Reason string       `json:"reason"`
			Run    *baselineRun `json:"run"`
		} `json:"projects"`
	}
	readWorkflowJSON(t, path, &document)
	parseRunID := func(value any) (int64, bool) {
		switch typed := value.(type) {
		case float64:
			return int64(typed), true
		case string:
			var id int64
			if _, err := fmt.Sscanf(typed, "%d", &id); err == nil {
				return id, true
			}
		}
		return 0, false
	}
	for _, project := range document.Projects {
		if project.App != app || project.Run == nil {
			continue
		}
		if id, ok := parseRunID(project.Run.RunID); ok {
			return id
		}
	}
	if len(document.Projects) == 0 && document.Run != nil {
		if id, ok := parseRunID(document.Run.RunID); ok {
			return id
		}
	}
	t.Fatalf("baseline selection %s has no run id for project %s: %+v", path, app, document)
	return 0
}

func comparisonSummary(t *testing.T, path string) (newCount, removedCount, changedCount, unchangedCount int) {
	t.Helper()
	var results struct {
		Summary struct {
			New       int `json:"new"`
			Removed   int `json:"removed"`
			Changed   int `json:"changed"`
			Unchanged int `json:"unchanged"`
		} `json:"summary"`
	}
	readWorkflowJSON(t, path, &results)
	return results.Summary.New, results.Summary.Removed, results.Summary.Changed, results.Summary.Unchanged
}

func comparisonNotComparedCount(t *testing.T, path string) int {
	t.Helper()
	var results struct {
		Summary struct {
			NotCompared int `json:"notCompared"`
		} `json:"summary"`
		NotCompared []struct {
			App    string `json:"app"`
			Status string `json:"status"`
			Reason string `json:"reason"`
		} `json:"notCompared"`
	}
	readWorkflowJSON(t, path, &results)
	return results.Summary.NotCompared
}

func TestReusableReportVisualWorkflowActualCLI(t *testing.T) {
	t.Parallel()
	cliBinary := workflowTestBinary(t, "./cmd/ci-report", "v9.9.9")
	workflow := readContractFile(t, repoRoot(t), ".github/workflows/reusable-report.yml")
	script := extractWorkflowStepScript(t, workflow, "Optional baseline selection, comparison and visual metadata")
	png := pngFixtureBytes(t)

	t.Run("historical replay rejects newer baselines", func(t *testing.T) {
		root := t.TempDir()
		expected := expectedCoverageDocument(workflowExpectedScenario{"alpha", "ready"})
		runs := []workflowVisualRun{
			{id: 200, createdAt: "2026-12-21T10:00:00Z", files: map[string][]byte{"alpha/desktop/ready.png": png}},
			{id: 260, createdAt: "2026-12-19T12:00:00Z", files: map[string][]byte{"alpha/desktop/ready.png": png}},
			{id: 90, createdAt: "2026-12-18T10:00:00Z", files: map[string][]byte{"alpha/desktop/ready.png": png}},
		}
		env := setupReusableVisualIntegration(t, root, cliBinary, "shots", "250", "2026-12-20T10:00:00Z", expected, runs,
			map[string][]byte{"alpha/desktop/ready.png": png})
		outputs, output, err := runWorkflowStep(t, script, root, env)
		if err != nil {
			t.Fatalf("visual step failed: %v\n%s", err, output)
		}
		if outputs["baseline_status"] != "available" {
			t.Fatalf("baseline outputs = %v\n%s", outputs, output)
		}
		if runID := baselineProjectRunID(t, filepath.Join(root, "evidence", "baseline.json"), "alpha"); runID != 90 {
			t.Fatalf("historical replay selected baseline run %d, want 90\n%s", runID, output)
		}
		if newCount, removedCount, _, unchanged := comparisonSummary(t, filepath.Join(root, "evidence", "visual-results.json")); newCount != 0 || removedCount != 0 || unchanged != 1 {
			t.Fatalf("comparison summary = new:%d removed:%d unchanged:%d", newCount, removedCount, unchanged)
		}
	})

	t.Run("incomplete historical captures are rejected", func(t *testing.T) {
		root := t.TempDir()
		expected := expectedCoverageDocument(
			workflowExpectedScenario{"alpha", "ready"},
			workflowExpectedScenario{"alpha", "secondary"},
		)
		runs := []workflowVisualRun{
			{id: 110, createdAt: "2026-12-24T10:00:00Z", files: map[string][]byte{"alpha/desktop/ready.png": png}},
			{id: 100, createdAt: "2026-12-23T10:00:00Z", files: map[string][]byte{
				"alpha/desktop/ready.png": png, "alpha/desktop/secondary.png": png,
			}},
		}
		env := setupReusableVisualIntegration(t, root, cliBinary, "shots", "300", "2026-12-25T10:00:00Z", expected, runs,
			map[string][]byte{"alpha/desktop/ready.png": png, "alpha/desktop/secondary.png": png})
		outputs, output, err := runWorkflowStep(t, script, root, env)
		if err != nil || outputs["baseline_status"] != "available" {
			t.Fatalf("visual step failed: %v %v\n%s", err, outputs, output)
		}
		if runID := baselineProjectRunID(t, filepath.Join(root, "evidence", "baseline.json"), "alpha"); runID != 100 {
			t.Fatalf("incomplete historical capture was selected: run %d\n%s", runID, output)
		}
		for _, name := range []string{"ready.png", "secondary.png"} {
			if _, err := os.Stat(filepath.Join(root, "evidence", "baseline-screenshots", "alpha", "desktop", name)); err != nil {
				t.Fatalf("complete fallback baseline missing %s: %v", name, err)
			}
		}
	})

	t.Run("all incomplete historical captures fail closed", func(t *testing.T) {
		root := t.TempDir()
		expected := expectedCoverageDocument(
			workflowExpectedScenario{"alpha", "ready"},
			workflowExpectedScenario{"alpha", "secondary"},
		)
		runs := []workflowVisualRun{
			{id: 110, createdAt: "2026-12-24T10:00:00Z", files: map[string][]byte{"alpha/desktop/ready.png": png}},
		}
		env := setupReusableVisualIntegration(t, root, cliBinary, "shots", "300", "2026-12-25T10:00:00Z", expected, runs,
			map[string][]byte{"alpha/desktop/ready.png": png, "alpha/desktop/secondary.png": png})
		outputs, output, err := runWorkflowStep(t, script, root, env)
		if err != nil || outputs["baseline_status"] != "unavailable" {
			t.Fatalf("visual step = %v err=%v\n%s", outputs, err, output)
		}
		var selection struct {
			Status string `json:"status"`
			Reason string `json:"reason"`
		}
		readWorkflowJSON(t, filepath.Join(root, "evidence", "baseline.json"), &selection)
		if selection.Status != "unavailable" || selection.Reason != "artifact-incomplete" {
			t.Fatalf("incomplete-only selection = %+v", selection)
		}
		if _, err := os.Stat(filepath.Join(root, "evidence", "baseline-screenshots", "alpha", "desktop", "ready.png")); !os.IsNotExist(err) {
			t.Fatalf("incomplete baseline files must not be copied: %v", err)
		}
	})

	t.Run("mixed baseline availability suppresses false new and removed classifications", func(t *testing.T) {
		root := t.TempDir()
		expected := expectedCoverageDocument(
			workflowExpectedScenario{"alpha", "ready"},
			workflowExpectedScenario{"alpha", "secondary"},
			workflowExpectedScenario{"beta", "ready"},
		)
		runs := []workflowVisualRun{
			{id: 410, createdAt: "2026-12-27T12:00:00Z", files: map[string][]byte{
				"alpha/desktop/ready.png": png,
			}},
			{id: 400, createdAt: "2026-12-27T10:00:00Z", files: map[string][]byte{
				"alpha/desktop/ready.png": png, "alpha/desktop/secondary.png": png,
			}},
		}
		env := setupReusableVisualIntegration(t, root, cliBinary, "shots", "500", "2026-12-28T10:00:00Z", expected, runs,
			map[string][]byte{"alpha/desktop/ready.png": png, "beta/desktop/ready.png": png})
		outputs, output, err := runWorkflowStep(t, script, root, env)
		if err != nil || outputs["baseline_status"] != "available" {
			t.Fatalf("visual step failed: %v %v\n%s", err, outputs, output)
		}
		if runID := baselineProjectRunID(t, filepath.Join(root, "evidence", "baseline.json"), "alpha"); runID != 400 {
			t.Fatalf("alpha baseline run = %d, want 400\n%s", runID, output)
		}
		var selection struct {
			Projects []struct {
				App    string `json:"app"`
				Status string `json:"status"`
			} `json:"projects"`
		}
		readWorkflowJSON(t, filepath.Join(root, "evidence", "baseline.json"), &selection)
		for _, project := range selection.Projects {
			if project.App == "beta" && project.Status == "available" {
				t.Fatalf("beta should not have a compatible baseline: %+v", selection.Projects)
			}
		}
		newCount, removedCount, changedCount, unchanged := comparisonSummary(t, filepath.Join(root, "evidence", "visual-results.json"))
		if newCount != 0 || removedCount != 0 || changedCount != 0 || unchanged != 1 {
			t.Fatalf("mixed baseline summary = new:%d removed:%d changed:%d unchanged:%d\n%s", newCount, removedCount, changedCount, unchanged, output)
		}
		if notCompared := comparisonNotComparedCount(t, filepath.Join(root, "evidence", "visual-results.json")); notCompared != 1 {
			t.Fatalf("mixed baseline not compared = %d, want 1\n%s", notCompared, output)
		}
		build := exec.Command(cliBinary,
			"build",
			"--current", filepath.Join(root, "evidence", "shots"),
			"--results", filepath.Join(root, "evidence", "visual-results.json"),
			"--diff-dir", filepath.Join(root, "evidence", "visual-diff"),
			"--metadata", filepath.Join(root, "evidence", "visual-metadata.json"),
			"--output", filepath.Join(root, "report"),
		)
		if buildOutput, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build mixed report failed: %v\n%s", err, buildOutput)
		}
		var manifest struct {
			Summary struct {
				Unchanged   int `json:"unchanged"`
				NotCompared int `json:"notCompared"`
				New         int `json:"new"`
			} `json:"summary"`
			Entries []struct {
				App              string `json:"app"`
				Status           string `json:"status"`
				ComparisonStatus string `json:"comparisonStatus"`
				ComparisonReason string `json:"comparisonReason"`
			} `json:"entries"`
		}
		readWorkflowJSON(t, filepath.Join(root, "report", "manifest.json"), &manifest)
		if manifest.Summary.Unchanged != 1 || manifest.Summary.NotCompared != 1 || manifest.Summary.New != 0 {
			t.Fatalf("mixed manifest summary = %+v", manifest.Summary)
		}
		for _, entry := range manifest.Entries {
			if entry.App == "beta" && (entry.Status != "not-compared" ||
				entry.ComparisonStatus != "awaiting-baseline" || entry.ComparisonReason != "no-prior-baseline") {
				t.Fatalf("beta manifest entry = %+v", entry)
			}
		}
	})

	t.Run("all baselines unavailable never produce new, unchanged, or compared entries", func(t *testing.T) {
		root := t.TempDir()
		expected := expectedCoverageDocument(workflowExpectedScenario{"alpha", "ready"})
		env := setupReusableVisualIntegration(t, root, cliBinary, "shots", "500", "2026-12-28T10:00:00Z", expected, nil,
			map[string][]byte{"alpha/desktop/ready.png": png})
		outputs, output, err := runWorkflowStep(t, script, root, env)
		if err != nil || outputs["baseline_status"] != "awaiting-baseline" || outputs["visual_status"] != "awaiting-baseline" {
			t.Fatalf("visual step = %v err=%v\n%s", outputs, err, output)
		}
		resultsPath := filepath.Join(root, "evidence", "visual-results.json")
		if newCount, removedCount, changedCount, unchanged := comparisonSummary(t, resultsPath); newCount != 0 || removedCount != 0 || changedCount != 0 || unchanged != 0 {
			t.Fatalf("unavailable baseline summary = new:%d removed:%d changed:%d unchanged:%d", newCount, removedCount, changedCount, unchanged)
		}
		if notCompared := comparisonNotComparedCount(t, resultsPath); notCompared != 1 {
			t.Fatalf("unavailable baseline notCompared = %d, want 1", notCompared)
		}
		build := exec.Command(cliBinary,
			"build",
			"--current", filepath.Join(root, "evidence", "shots"),
			"--results", resultsPath,
			"--diff-dir", filepath.Join(root, "evidence", "visual-diff"),
			"--metadata", filepath.Join(root, "evidence", "visual-metadata.json"),
			"--output", filepath.Join(root, "report"),
		)
		if buildOutput, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build unavailable-baseline report failed: %v\n%s", err, buildOutput)
		}
		var manifest struct {
			Summary struct {
				Unchanged   int `json:"unchanged"`
				NotCompared int `json:"notCompared"`
				New         int `json:"new"`
			} `json:"summary"`
			Entries []struct {
				Status           string `json:"status"`
				ComparisonStatus string `json:"comparisonStatus"`
				ComparisonReason string `json:"comparisonReason"`
			} `json:"entries"`
		}
		readWorkflowJSON(t, filepath.Join(root, "report", "manifest.json"), &manifest)
		if manifest.Summary.New != 0 || manifest.Summary.Unchanged != 0 || manifest.Summary.NotCompared != 1 {
			t.Fatalf("manifest summary = %+v", manifest.Summary)
		}
		if len(manifest.Entries) != 1 || manifest.Entries[0].Status != "not-compared" ||
			manifest.Entries[0].ComparisonStatus != "awaiting-baseline" ||
			manifest.Entries[0].ComparisonReason != "no-prior-baseline" {
			t.Fatalf("manifest entries = %+v", manifest.Entries)
		}
	})

	t.Run("older published CLI remains compatible without bypassing supported safeguards", func(t *testing.T) {
		root := t.TempDir()
		expected := expectedCoverageDocument(workflowExpectedScenario{"alpha", "ready"})
		runs := []workflowVisualRun{
			{id: 90, createdAt: "2026-12-18T10:00:00Z", files: map[string][]byte{"alpha/desktop/ready.png": png}},
		}
		env := setupReusableVisualIntegration(t, root, cliBinary, "shots", "500", "2026-12-28T10:00:00Z", expected, runs,
			map[string][]byte{"alpha/desktop/ready.png": png})
		actualCLI := filepath.Join(root, "actual-ci-report")
		if err := os.Rename(filepath.Join(root, "dist", "tooling", "cli", "ci-report"), actualCLI); err != nil {
			t.Fatal(err)
		}
		writeOldCLIWrapper(t, filepath.Join(root, "dist", "tooling", "cli", "ci-report"), actualCLI)
		outputs, output, err := runWorkflowStep(t, script, root, env)
		if err != nil || outputs["baseline_status"] != "available" || outputs["visual_status"] == "unavailable" {
			t.Fatalf("legacy CLI visual step = %v err=%v\n%s", outputs, err, output)
		}
		if !strings.Contains(output, "lacks scoped/source-window safeguards") {
			t.Fatalf("legacy fallback must be explicit, not silent:\n%s", output)
		}
		if runID := baselineProjectRunID(t, filepath.Join(root, "evidence", "baseline.json"), "alpha"); runID != 90 {
			t.Fatalf("legacy baseline run = %d, want 90\n%s", runID, output)
		}
		if newCount, removedCount, _, unchanged := comparisonSummary(t, filepath.Join(root, "evidence", "visual-results.json")); newCount != 0 || removedCount != 0 || unchanged != 1 {
			t.Fatalf("legacy comparison summary = new:%d removed:%d unchanged:%d", newCount, removedCount, unchanged)
		}
	})

	t.Run("missing or malformed provenance fails closed", func(t *testing.T) {
		for name, mutate := range map[string]func(map[string]string){
			"missing run id":        func(env map[string]string) { env["SOURCE_RUN_ID"] = "" },
			"malformed run id":      func(env map[string]string) { env["SOURCE_RUN_ID"] = "not-a-run" },
			"missing created at":    func(env map[string]string) { env["SOURCE_CREATED_AT"] = "" },
			"malformed created at":  func(env map[string]string) { env["SOURCE_CREATED_AT"] = "2026-12-20 10:00:00" },
			"invalid calendar time": func(env map[string]string) { env["SOURCE_CREATED_AT"] = "2026-13-40T10:00:00Z" },
		} {
			t.Run(name, func(t *testing.T) {
				root := t.TempDir()
				expected := expectedCoverageDocument(workflowExpectedScenario{"alpha", "ready"})
				runs := []workflowVisualRun{
					{id: 90, createdAt: "2026-12-18T10:00:00Z", files: map[string][]byte{"alpha/desktop/ready.png": png}},
				}
				env := setupReusableVisualIntegration(t, root, cliBinary, "shots", "500", "2026-12-28T10:00:00Z", expected, runs,
					map[string][]byte{"alpha/desktop/ready.png": png})
				mutate(env)
				if _, output, err := runWorkflowStep(t, script, root, env); err == nil {
					t.Fatalf("expected provenance failure:\n%s", output)
				}
				if _, err := os.Stat(filepath.Join(root, "evidence", "baseline.json")); !os.IsNotExist(err) {
					t.Fatalf("baseline selection must not run with invalid provenance: %v", err)
				}
			})
		}
	})
}

func setupDogfoodIntegrationRoot(
	t *testing.T,
	root, cliBinary, dogfoodBinary, lane, sourceRunID, sourceCreatedAt string,
	expected map[string]any,
	runs []workflowVisualRun,
	current map[string][]byte,
) map[string]string {
	t.Helper()
	var cliPath, viewerDir string
	if lane == "source" {
		cliPath = filepath.Join(root, "evidence", "candidate-tools", "ci-report")
		viewerDir = filepath.Join(root, "evidence", "candidate-viewer")
	} else {
		cliPath = filepath.Join(root, "dist", "release", "cli", "ci-report")
		viewerDir = filepath.Join(root, "dist", "release", "viewer")
	}
	copyWorkflowExecutable(t, cliBinary, cliPath)
	copyWorkflowExecutable(t, dogfoodBinary, filepath.Join(root, "dist", "tools", "ci-dogfood"))
	if err := os.MkdirAll(viewerDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(viewerDir, "index.html"), []byte("<html>viewer</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeJSONFixture(t, filepath.Join(viewerDir, "version.json"), map[string]any{
		"version": "v9.9.9", "manifestSchemaVersion": 1,
	})
	evidence := filepath.Join(root, "evidence")
	runURL := fmt.Sprintf("https://github.com/acme/widgets/actions/runs/%s", sourceRunID)
	writeJSONFixture(t, filepath.Join(evidence, "run.json"), map[string]any{
		"id": 500, "run_attempt": 1, "html_url": runURL, "event": "push",
		"name": "CI", "status": "completed", "conclusion": "success",
		"head_sha": strings.Repeat("a", 40), "head_branch": "main",
		"path": ".github/workflows/ci.yml", "created_at": sourceCreatedAt,
		"updated_at": sourceCreatedAt, "run_started_at": sourceCreatedAt,
		"repository":      map[string]any{"full_name": "acme/widgets"},
		"head_repository": map[string]any{"full_name": "acme/widgets"},
		"pull_requests":   []any{},
	})
	writeJSONFixture(t, filepath.Join(evidence, "jobs.json"), map[string]any{"jobs": []any{
		map[string]any{"id": 1, "run_id": 500, "name": "e2e", "status": "completed", "conclusion": "success"},
	}})
	writeJSONFixture(t, filepath.Join(evidence, "artifacts.json"), map[string]any{"artifacts": []any{}})
	writeJSONFixture(t, filepath.Join(evidence, "checks.json"), map[string]any{"check_runs": []any{}})
	writeJSONFixture(t, filepath.Join(evidence, "context.json"), map[string]any{
		"repository": "acme/widgets", "event": "push", "ref": "main",
		"headSha": strings.Repeat("a", 40), "baseRef": "main", "baseSha": strings.Repeat("a", 40),
		"runId": 500, "attempt": 1, "runUrl": runURL, "conclusion": "success", "lane": lane,
	})
	writeJSONFixture(t, filepath.Join(evidence, "expected-coverage.json"), expected)
	writeWorkflowScreenshots(t, filepath.Join(evidence, "viewer-screenshots"), current)
	fakeBin := writeWorkflowFakeGitHub(t, root)
	fixtureDir := filepath.Join(root, "fixture")
	writeWorkflowBaselineFixture(t, fixtureDir, "viewer-screenshots", runs)
	env := map[string]string{
		"GH_TOKEN":          "token",
		"REPO":              "acme/widgets",
		"GITHUB_REPOSITORY": "acme/widgets",
		"RUN_ID":            sourceRunID,
		"RUN_URL":           runURL,
		"PR_NUMBER":         "",
		"CI_REPORT_VERSION": "v9.9.9",
		"FIXTURE_DIR":       fixtureDir,
		"GH_CALL_LOG":       filepath.Join(root, "gh-calls.log"),
		"PATH":              fakeBin + string(os.PathListSeparator) + os.Getenv("PATH"),
	}
	return env
}

func dogfoodIntegrationFixture(t *testing.T, png []byte) (map[string]any, []workflowVisualRun, map[string][]byte) {
	t.Helper()
	expected := expectedCoverageDocument(
		workflowExpectedScenario{"alpha", "ready"},
		workflowExpectedScenario{"alpha", "secondary"},
		workflowExpectedScenario{"beta", "ready"},
	)
	runs := []workflowVisualRun{
		{id: 900, createdAt: "2026-12-29T12:00:00Z", files: map[string][]byte{
			"alpha/desktop/ready.png": png, "alpha/desktop/secondary.png": png, "beta/desktop/ready.png": png,
		}},
		{id: 410, createdAt: "2026-12-27T12:00:00Z", files: map[string][]byte{
			"alpha/desktop/ready.png": png,
		}},
		{id: 400, createdAt: "2026-12-27T10:00:00Z", files: map[string][]byte{
			"alpha/desktop/ready.png": png, "alpha/desktop/secondary.png": png,
		}},
	}
	current := map[string][]byte{
		"alpha/desktop/ready.png": png,
		"beta/desktop/ready.png":  png,
	}
	return expected, runs, current
}

func TestDogfoodVisualWorkflowActualCLI(t *testing.T) {
	t.Parallel()
	cliBinary := workflowTestBinary(t, "./cmd/ci-report", "v9.9.9")
	dogfoodBinary := workflowTestBinary(t, "./cmd/ci-dogfood", "")
	workflow := readContractFile(t, repoRoot(t), ".github/workflows/dogfood.yml")
	sourceScript := extractWorkflowStepScript(t, workflow, "Select baseline, compare and build source report")
	releasedScript := extractWorkflowStepScript(t, workflow, "Build released-version report")
	png := pngFixtureBytes(t)

	for _, testCase := range []struct {
		name string
		lane string
		step string
	}{
		{"source mode", "source", sourceScript},
		{"released mode", "released", releasedScript},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			root := t.TempDir()
			expected, runs, current := dogfoodIntegrationFixture(t, png)
			env := setupDogfoodIntegrationRoot(t, root, cliBinary, dogfoodBinary, testCase.lane, "500", "2026-12-28T10:00:00Z", expected, runs, current)
			outputs, output, err := runWorkflowStep(t, testCase.step, root, env)
			if err != nil {
				t.Fatalf("%s step failed: %v\n%s", testCase.lane, err, output)
			}
			if testCase.lane == "source" && outputs["report_state"] != "built" {
				t.Fatalf("source report outputs = %v\n%s", outputs, output)
			}
			if testCase.lane == "source" && (outputs["baseline_status"] != "available" || outputs["compare_result"] != "success") {
				t.Fatalf("source visual outputs = %v\n%s", outputs, output)
			}
			if testCase.lane == "released" {
				for _, relative := range []string{"dist/report/index.html", "dist/report/manifest.json", "dist/report/dashboard.json"} {
					if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(relative))); err != nil {
						t.Fatalf("released report missing %s: %v", relative, err)
					}
				}
			}
			var selection struct {
				Status   string `json:"status"`
				Reason   string `json:"reason"`
				Projects []struct {
					App    string `json:"app"`
					Status string `json:"status"`
				} `json:"projects"`
			}
			readWorkflowJSON(t, filepath.Join(root, "evidence", "baseline.json"), &selection)
			if selection.Status != "available" || selection.Reason != "partial-compatible-baselines" {
				t.Fatalf("%s baseline selection = %+v\n%s", testCase.lane, selection, output)
			}
			if runID := baselineProjectRunID(t, filepath.Join(root, "evidence", "baseline.json"), "alpha"); runID != 400 {
				t.Fatalf("%s alpha baseline run = %d, want 400\n%s", testCase.lane, runID, output)
			}
			newCount, removedCount, changedCount, unchanged := comparisonSummary(t, filepath.Join(root, "evidence", "visual-results.json"))
			if newCount != 0 || removedCount != 0 || changedCount != 0 || unchanged != 1 {
				t.Fatalf("%s comparison summary = new:%d removed:%d changed:%d unchanged:%d\n%s", testCase.lane, newCount, removedCount, changedCount, unchanged, output)
			}
		})
	}

	t.Run("older published CLI remains compatible in released mode", func(t *testing.T) {
		root := t.TempDir()
		expected, runs, current := dogfoodIntegrationFixture(t, png)
		env := setupDogfoodIntegrationRoot(t, root, cliBinary, dogfoodBinary, "released", "500", "2026-12-28T10:00:00Z", expected, runs, current)
		actualCLI := filepath.Join(root, "actual-ci-report")
		if err := os.Rename(filepath.Join(root, "dist", "release", "cli", "ci-report"), actualCLI); err != nil {
			t.Fatal(err)
		}
		writeOldCLIWrapper(t, filepath.Join(root, "dist", "release", "cli", "ci-report"), actualCLI)
		_, output, err := runWorkflowStep(t, releasedScript, root, env)
		if err != nil {
			t.Fatalf("legacy released step failed: %v\n%s", err, output)
		}
		if !strings.Contains(output, "lacks scoped/source-window safeguards") {
			t.Fatalf("legacy released fallback must be explicit:\n%s", output)
		}
		if _, err := os.Stat(filepath.Join(root, "dist", "report", "manifest.json")); err != nil {
			t.Fatalf("legacy released report missing manifest: %v", err)
		}
	})

	t.Run("missing or malformed provenance fails closed", func(t *testing.T) {
		for name, mutateRun := range map[string]func(map[string]any){
			"missing creation timestamp": func(run map[string]any) { delete(run, "created_at") },
			"malformed creation time":    func(run map[string]any) { run["created_at"] = "not-a-time" },
		} {
			for _, lane := range []string{"source", "released"} {
				t.Run(lane+"/"+name, func(t *testing.T) {
					root := t.TempDir()
					expected, runs, current := dogfoodIntegrationFixture(t, png)
					env := setupDogfoodIntegrationRoot(t, root, cliBinary, dogfoodBinary, lane, "500", "2026-12-28T10:00:00Z", expected, runs, current)
					runPath := filepath.Join(root, "evidence", "run.json")
					var run map[string]any
					readWorkflowJSON(t, runPath, &run)
					mutateRun(run)
					writeJSONFixture(t, runPath, run)
					step := sourceScript
					if lane == "released" {
						step = releasedScript
					}
					if _, output, err := runWorkflowStep(t, step, root, env); err == nil {
						t.Fatalf("expected provenance failure:\n%s", output)
					}
				})
			}
		}
	})
}
