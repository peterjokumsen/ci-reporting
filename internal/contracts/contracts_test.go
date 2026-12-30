package contracts_test

import (
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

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
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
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

type schemaSet struct {
	root string
	docs map[string]map[string]any
}

func newSchemaSet(t *testing.T, root string) *schemaSet {
	t.Helper()
	set := &schemaSet{root: root, docs: map[string]map[string]any{}}
	return set
}

func (set *schemaSet) load(t *testing.T, name string) (map[string]any, string) {
	t.Helper()
	if doc, ok := set.docs[name]; ok {
		return doc, name
	}
	path := filepath.Join(set.root, "schemas", name)
	doc := loadObject(t, path)
	set.docs[name] = doc
	return doc, name
}

func (set *schemaSet) validate(t *testing.T, fixturePath, schemaName string) []string {
	t.Helper()
	value := loadJSON(t, fixturePath)
	doc, fileName := set.load(t, schemaName)
	return set.validateNode(value, doc, doc, fileName)
}

func (set *schemaSet) validateNode(value any, schema map[string]any, rootDoc map[string]any, fileName string) []string {
	var problems []string
	if ref, ok := schema["$ref"].(string); ok {
		refFile, pointer, _ := strings.Cut(ref, "#")
		targetDoc, targetRoot, targetFile := rootDoc, rootDoc, fileName
		if refFile != "" {
			loaded, err := os.ReadFile(filepath.Join(set.root, "schemas", filepath.Clean(filepath.Join(filepath.Dir(fileName), refFile))))
			if err != nil {
				return []string{"unresolvable $ref " + ref}
			}
			var decoded map[string]any
			if err := json.Unmarshal(loaded, &decoded); err != nil {
				return []string{"invalid referenced schema " + ref}
			}
			targetDoc, targetRoot = decoded, decoded
			targetFile = filepath.Clean(filepath.Join(filepath.Dir(fileName), refFile))
		}
		target, ok := resolvePointer(targetDoc, pointer)
		if !ok {
			return []string{"unresolvable $ref pointer " + ref}
		}
		return set.validateNode(value, target, targetRoot, targetFile)
	}
	if branches, ok := schema["anyOf"].([]any); ok {
		passed := false
		for _, branch := range branches {
			branchSchema, _ := branch.(map[string]any)
			if len(set.validateNode(value, branchSchema, rootDoc, fileName)) == 0 {
				passed = true
				break
			}
		}
		if !passed {
			return append(problems, "value did not match anyOf")
		}
	}
	if constant, ok := schema["const"]; ok {
		if !reflect.DeepEqual(value, constant) {
			problems = append(problems, "value does not match const")
		}
	}
	if enum, ok := schema["enum"].([]any); ok {
		matched := false
		for _, option := range enum {
			if reflect.DeepEqual(value, option) {
				matched = true
				break
			}
		}
		if !matched {
			problems = append(problems, "value is not in enum")
		}
	}
	if typeSpec, ok := schema["type"]; ok && !matchesType(value, typeSpec) {
		problems = append(problems, "wrong type")
		return problems
	}
	if object, ok := value.(map[string]any); ok {
		if required, ok := schema["required"].([]any); ok {
			for _, item := range required {
				name, _ := item.(string)
				if _, exists := object[name]; !exists {
					problems = append(problems, "missing required "+name)
				}
			}
		}
		properties, _ := schema["properties"].(map[string]any)
		for key, child := range object {
			childSchema, known := properties[key].(map[string]any)
			if !known {
				if additional, ok := schema["additionalProperties"].(bool); ok && !additional {
					problems = append(problems, "unexpected property "+key)
				}
				continue
			}
			problems = append(problems, set.validateNode(child, childSchema, rootDoc, fileName)...)
		}
	}
	if array, ok := value.([]any); ok {
		if itemSchema, ok := schema["items"].(map[string]any); ok {
			for _, item := range array {
				problems = append(problems, set.validateNode(item, itemSchema, rootDoc, fileName)...)
			}
		}
		if maxItems, ok := schema["maxItems"].(float64); ok && len(array) > int(maxItems) {
			problems = append(problems, "too many items")
		}
	}
	if text, ok := value.(string); ok {
		if minLength, ok := schema["minLength"].(float64); ok && len(text) < int(minLength) {
			problems = append(problems, "string too short")
		}
		if maxLength, ok := schema["maxLength"].(float64); ok && len(text) > int(maxLength) {
			problems = append(problems, "string too long")
		}
		if pattern, ok := schema["pattern"].(string); ok {
			compiled, err := regexp.Compile(pattern)
			if err != nil || !compiled.MatchString(text) {
				problems = append(problems, "string does not match pattern")
			}
		}
	}
	if number, ok := value.(float64); ok {
		if minimum, ok := schema["minimum"].(float64); ok && number < minimum {
			problems = append(problems, "number below minimum")
		}
		if maximum, ok := schema["maximum"].(float64); ok && number > maximum {
			problems = append(problems, "number above maximum")
		}
	}
	return problems
}

func resolvePointer(doc map[string]any, pointer string) (map[string]any, bool) {
	pointer = strings.TrimPrefix(pointer, "/")
	if pointer == "" {
		return doc, true
	}
	var current any = doc
	for _, segment := range strings.Split(pointer, "/") {
		object, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		current, ok = object[segment]
		if !ok {
			return nil, false
		}
	}
	result, ok := current.(map[string]any)
	return result, ok
}

func matchesType(value any, typeSpec any) bool {
	matches := func(name string) bool {
		switch name {
		case "object":
			_, ok := value.(map[string]any)
			return ok
		case "array":
			_, ok := value.([]any)
			return ok
		case "string":
			_, ok := value.(string)
			return ok
		case "boolean":
			_, ok := value.(bool)
			return ok
		case "integer":
			number, ok := value.(float64)
			return ok && number == float64(int64(number))
		case "number":
			_, ok := value.(float64)
			return ok
		case "null":
			return value == nil
		default:
			return false
		}
	}
	switch typed := typeSpec.(type) {
	case string:
		return matches(typed)
	case []any:
		for _, item := range typed {
			if name, ok := item.(string); ok && matches(name) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func TestSchemasAreVersionedMachineReadable(t *testing.T) {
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
		doc := loadObject(t, filepath.Join(root, "schemas", name))
		id, _ := doc["$id"].(string)
		if !strings.Contains(id, "/schemas/v1/") {
			t.Errorf("%s $id must be versioned under /schemas/v1/: %q", name, id)
		}
		contract, ok := doc["x-contract"].(map[string]any)
		if !ok || contract["name"] == "" || contract["stability"] == "" {
			t.Errorf("%s must declare x-contract name/stability", name)
		}
	}
	manifest := loadObject(t, filepath.Join(root, "schemas", "manifest.schema.json"))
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
	config := loadObject(t, filepath.Join(root, "schemas", "report-config.schema.json"))
	if config["additionalProperties"] != false {
		t.Error("report config schema must reject unknown fields")
	}
	docs := readContractFile(t, root, "docs/contracts.md")
	requireContractText(t, "docs/contracts.md", docs,
		"schemas/manifest.schema.json",
		"schemas/dashboard.schema.json",
		"schemas/report-config.schema.json",
		"schemas/assembly-meta.schema.json",
		"schemas/expected-coverage.schema.json",
		"schemas/version.schema.json",
		"Compatibility rules",
		"Support policy",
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
	set := newSchemaSet(t, root)
	casesDocument := loadObject(t, filepath.Join(root, "contracts", "fixtures", "compatibility.json"))
	cases, _ := casesDocument["cases"].([]any)
	if len(cases) < 10 {
		t.Fatalf("expected representative compatibility fixtures, got %d", len(cases))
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
	for _, raw := range cases {
		tc, _ := raw.(map[string]any)
		id, _ := tc["id"].(string)
		schemaName, _ := tc["schema"].(string)
		file, _ := tc["file"].(string)
		wantValid, _ := tc["valid"].(bool)
		t.Run(id, func(t *testing.T) {
			schemaFile, ok := schemaFiles[schemaName]
			if !ok {
				t.Fatalf("unknown schema %q", schemaName)
			}
			fixturePath := filepath.Join(root, "contracts", file)
			problems := set.validate(t, fixturePath, schemaFile)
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
}

func TestGoProducersConformToPublishedSchemas(t *testing.T) {
	root := repoRoot(t)
	set := newSchemaSet(t, root)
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
	manifestProblems := set.validate(t, filepath.Join(reportDir, screenshotreport.ManifestFileName), "manifest.schema.json")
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
	dashboardProblems := set.validate(t, dashboardPath, "dashboard.schema.json")
	if len(dashboardProblems) != 0 {
		t.Fatalf("produced dashboard does not conform to schema: %v", dashboardProblems)
	}
}
