package contracts_test

import (
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/peterjokumsen/ci-reporting/internal/reporting"
	"github.com/peterjokumsen/ci-reporting/internal/screenshotreport"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func loadJSON(t *testing.T, path string) any {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	value, err := jsonschema.UnmarshalJSON(file)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return value
}

func loadObject(t *testing.T, path string) map[string]any {
	t.Helper()
	value, ok := loadJSON(t, path).(map[string]any)
	if !ok {
		t.Fatalf("%s must be a JSON object", path)
	}
	return value
}

type compiledSchemas struct {
	byName map[string]*jsonschema.Schema
}

func compilePublishedSchemas(t *testing.T, root string) compiledSchemas {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(root, "schemas", "v1", "*.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no published schemas found under schemas/v1")
	}
	compiler := jsonschema.NewCompiler()
	ids := map[string]string{}
	for _, path := range files {
		doc := loadObject(t, path)
		id, _ := doc["$id"].(string)
		if id == "" {
			t.Fatalf("%s is missing $id", path)
		}
		if err := compiler.AddResource(id, doc); err != nil {
			t.Fatalf("register schema %s: %v", path, err)
		}
		ids[filepath.Base(path)] = id
	}
	compiled := compiledSchemas{byName: map[string]*jsonschema.Schema{}}
	for name, id := range ids {
		schema, err := compiler.Compile(id)
		if err != nil {
			t.Fatalf("compile schema %s (%s): %v", name, id, err)
		}
		compiled.byName[name] = schema
	}
	return compiled
}

func (schemas compiledSchemas) validate(t *testing.T, fixturePath, schemaFile string) []string {
	t.Helper()
	schema, ok := schemas.byName[schemaFile]
	if !ok {
		return []string{"uncompiled schema " + schemaFile}
	}
	err := schema.Validate(loadJSON(t, fixturePath))
	if err == nil {
		return nil
	}
	return []string{err.Error()}
}

func TestSchemasAreVersionedMachineReadableWithConsistentPublishedPaths(t *testing.T) {
	root := repoRoot(t)
	expected := []string{
		"manifest.schema.json",
		"dashboard.schema.json",
		"report-config.schema.json",
		"baseline-selection.schema.json",
		"visual-evidence.schema.json",
		"expected-coverage.schema.json",
		"assembly-meta.schema.json",
		"version.schema.json",
	}
	for _, name := range expected {
		path := filepath.Join(root, "schemas", "v1", name)
		doc := loadObject(t, path)
		wantID := "https://peterjokumsen.github.io/ci-reporting/schemas/v1/" + name
		if doc["$id"] != wantID {
			t.Errorf("%s $id = %v, want %s", name, doc["$id"], wantID)
		}
		if doc["$schema"] != "https://json-schema.org/draft/2020-12/schema" {
			t.Errorf("%s must declare JSON Schema draft 2020-12", name)
		}
		contract, ok := doc["x-contract"].(map[string]any)
		if !ok || contract["name"] == "" || contract["stability"] == "" {
			t.Errorf("%s must declare x-contract name/stability", name)
		}
	}
	// Compilation validates schemas against the JSON Schema meta-schema and
	// resolves every relative $ref between published v1 documents.
	compilePublishedSchemas(t, root)

	manifest := loadObject(t, filepath.Join(root, "schemas", "v1", "manifest.schema.json"))
	defs, _ := manifest["$defs"].(map[string]any)
	entry, _ := defs["entry"].(map[string]any)
	entryProperties, _ := entry["properties"].(map[string]any)
	status, _ := entryProperties["status"].(map[string]any)
	if status["x-stability"] != "stable" {
		t.Error("manifest entry status must be marked stable")
	}
	summary, _ := defs["summary"].(map[string]any)
	summaryProps, _ := summary["properties"].(map[string]any)
	notCompared, _ := summaryProps["notCompared"].(map[string]any)
	if notCompared["x-stability"] != "optional" {
		t.Error("manifest summary.notCompared must be marked optional")
	}
	allOf, _ := entry["allOf"].([]any)
	if len(allOf) < 4 {
		t.Errorf("manifest entry must encode conditional status requirements (allOf=%d)", len(allOf))
	}
	config := loadObject(t, filepath.Join(root, "schemas", "v1", "report-config.schema.json"))
	if config["additionalProperties"] != false {
		t.Error("report config schema must reject unknown fields to match strict runtime parsing")
	}

	docs := readContractFile(t, root, "docs/contracts.md")
	for _, name := range expected {
		relative := "../schemas/v1/" + name
		if !strings.Contains(docs, relative) {
			t.Errorf("docs/contracts.md is missing published schema path %s", relative)
		}
		if _, err := os.Stat(filepath.Join(root, "docs", relative)); err != nil {
			t.Errorf("documented schema path %s does not exist: %v", relative, err)
		}
	}
	requireContractText(t, "docs/contracts.md", docs,
		"Compatibility rules",
		"Support policy",
		"v0.x-to-v1 migration guide",
		"contracts/fixtures/compatibility.json",
		"contracts/public-api.json",
	)
}

func readContractFile(t *testing.T, root, relative string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, relative))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func requireContractText(t *testing.T, name, content string, required ...string) {
	t.Helper()
	for _, value := range required {
		if !strings.Contains(content, value) {
			t.Errorf("%s missing required text %q", name, value)
		}
	}
}

func TestCompatibilityFixturesMatchSchemasAndRuntimeValidators(t *testing.T) {
	root := repoRoot(t)
	schemas := compilePublishedSchemas(t, root)
	casesDocument := loadObject(t, filepath.Join(root, "contracts", "fixtures", "compatibility.json"))
	cases, _ := casesDocument["cases"].([]any)
	if len(cases) < 30 {
		t.Fatalf("expected representative compatibility fixtures including negative cases, got %d", len(cases))
	}
	schemaFiles := map[string]string{
		"manifest":           "manifest.schema.json",
		"dashboard":          "dashboard.schema.json",
		"report-config":      "report-config.schema.json",
		"baseline-selection": "baseline-selection.schema.json",
		"visual-evidence":    "visual-evidence.schema.json",
		"expected-coverage":  "expected-coverage.schema.json",
		"assembly-meta":      "assembly-meta.schema.json",
		"version":            "version.schema.json",
	}
	seen := map[string]bool{}
	for _, raw := range cases {
		tc, _ := raw.(map[string]any)
		id, _ := tc["id"].(string)
		schemaName, _ := tc["schema"].(string)
		file, _ := tc["file"].(string)
		wantValid, _ := tc["valid"].(bool)
		seen[id] = true
		t.Run(id, func(t *testing.T) {
			schemaFile, ok := schemaFiles[schemaName]
			if !ok {
				t.Fatalf("unknown schema %q", schemaName)
			}
			fixturePath := filepath.Join(root, "contracts", file)
			problems := schemas.validate(t, fixturePath, schemaFile)
			if gotValid := len(problems) == 0; gotValid != wantValid {
				t.Fatalf("schema validity = %v, want %v; problems=%v", gotValid, wantValid, problems)
			}
			switch schemaName {
			case "manifest":
				_, err := screenshotreport.LoadManifest(fixturePath)
				if (err == nil) != wantValid {
					t.Fatalf("manifest runtime validity err=%v wantValid=%v", err, wantValid)
				}
			case "report-config":
				data, err := os.ReadFile(fixturePath)
				if err != nil {
					t.Fatal(err)
				}
				_, err = reporting.ParseConfig(data)
				if (err == nil) != wantValid {
					t.Fatalf("report config runtime validity err=%v wantValid=%v", err, wantValid)
				}
			case "expected-coverage":
				data, err := os.ReadFile(fixturePath)
				if err != nil {
					t.Fatal(err)
				}
				_, err = screenshotreport.ParseExpectedCoverage(data)
				if (err == nil) != wantValid {
					t.Fatalf("expected coverage runtime validity err=%v wantValid=%v", err, wantValid)
				}
			case "version":
				directory := t.TempDir()
				data, err := os.ReadFile(fixturePath)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(directory, screenshotreport.ViewerVersionFileName), data, 0o644); err != nil {
					t.Fatal(err)
				}
				version := "v0.5.0"
				if !wantValid {
					version = "v1.0.0"
				}
				err = screenshotreport.CheckViewerCompatibility(directory, version)
				if (err == nil) != wantValid {
					t.Fatalf("viewer compatibility err=%v wantValid=%v", err, wantValid)
				}
			}
		})
	}
	for _, required := range []string{
		"manifest-v0.5-legacy", "manifest-missing-optional", "manifest-v1-not-compared",
		"manifest-not-compared-missing-reason", "manifest-not-compared-with-diff",
		"manifest-not-compared-with-pixels", "manifest-changed-missing-diff",
		"manifest-changed-zero-diff-pixels", "manifest-new-missing-current",
		"manifest-removed-missing-previous", "manifest-unchanged-with-comparison-state",
		"dashboard-valid", "dashboard-missing-optional", "dashboard-not-compared",
		"dashboard-missing-capture-complete", "dashboard-invalid-check-status",
		"dashboard-negative-count", "dashboard-invalid-diagnostic-severity",
		"dashboard-invalid-link-kind", "dashboard-missing-gate-results",
		"dashboard-invalid-tests-type", "report-config-valid", "report-config-invalid",
		"report-config-missing-visual-artifact", "report-config-artifact-mappings",
		"report-config-zero-defaults", "report-config-artifact-path-and-file",
		"report-config-artifact-missing-location", "report-config-artifact-target-without-file",
		"report-config-artifact-unsafe-path", "report-config-gate-job-without-required-jobs",
		"report-config-visual-empty-workflows", "report-config-max-artifact-bytes-negative",
		"report-config-max-runs-out-of-range", "report-config-schema-version-unsupported",
		"report-config-sonar-invalid-project-key", "expected-coverage-invalid",
		"version-valid", "version-invalid-format", "version-unknown-extension",
		"baseline-selection-invalid-status", "assembly-meta-missing-summary",
	} {
		if !seen[required] {
			t.Errorf("compatibility fixture case missing: %s", required)
		}
	}
}

func TestGoProducersConformToPublishedSchemas(t *testing.T) {
	root := repoRoot(t)
	schemas := compilePublishedSchemas(t, root)
	dir := t.TempDir()
	current := filepath.Join(dir, "current")
	if err := os.MkdirAll(filepath.Join(current, "alpha", "desktop"), 0o755); err != nil {
		t.Fatal(err)
	}
	imageFile, err := os.Create(filepath.Join(current, "alpha", "desktop", "ready.png"))
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	if err := png.Encode(imageFile, img); err != nil {
		t.Fatal(err)
	}
	if err := imageFile.Close(); err != nil {
		t.Fatal(err)
	}
	reportDir := filepath.Join(dir, "report")
	manifest, err := screenshotreport.BuildWebReport(screenshotreport.BuildOptions{
		Current: current,
		Output:  reportDir,
		Metadata: &screenshotreport.ReportMetadata{
			Baseline: &screenshotreport.Baseline{
				Label:  "none (first run)",
				Reason: screenshotreport.BaselineReasonNoBaseline,
			},
			Capture:    &screenshotreport.CaptureInfo{Status: "succeeded", Scope: "full"},
			Comparison: &screenshotreport.ComparisonInfo{Status: "awaiting-baseline", Reason: "no-prior-baseline"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Summary.NotCompared != 1 {
		t.Fatalf("expected not-compared producer output, got %+v", manifest.Summary)
	}
	manifestProblems := schemas.validate(t, filepath.Join(reportDir, screenshotreport.ManifestFileName), "manifest.schema.json")
	if len(manifestProblems) != 0 {
		t.Fatalf("produced manifest does not conform to schema: %v", manifestProblems)
	}

	evidenceDir := filepath.Join(dir, "evidence")
	if err := os.MkdirAll(evidenceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFixture := func(name string, value any) {
		t.Helper()
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(evidenceDir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFixture("run.json", map[string]any{
		"id": 100, "run_attempt": 1, "html_url": "https://github.com/acme/widgets/actions/runs/100",
		"event": "push", "name": "ci", "status": "completed", "conclusion": "success",
		"head_sha": strings.Repeat("a", 40), "head_branch": "main",
		"run_started_at": "2026-12-28T10:00:00Z", "updated_at": "2026-12-28T10:01:00Z",
	})
	writeFixture("jobs.json", map[string]any{"jobs": []any{
		map[string]any{"id": 1, "name": "build", "status": "completed", "conclusion": "success"},
	}})
	dashboardPath := filepath.Join(reportDir, "dashboard.json")
	config, err := reporting.NormalizeConfig(reporting.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reporting.GenerateDashboard(reporting.DashboardOptions{
		EvidenceDir:  evidenceDir,
		ManifestPath: filepath.Join(reportDir, screenshotreport.ManifestFileName),
		OutputPath:   dashboardPath,
		Repository:   "acme/widgets",
		Config:       &config,
	}); err != nil {
		t.Fatal(err)
	}
	dashboardProblems := schemas.validate(t, dashboardPath, "dashboard.schema.json")
	if len(dashboardProblems) != 0 {
		t.Fatalf("produced dashboard does not conform to schema: %v", dashboardProblems)
	}
}
