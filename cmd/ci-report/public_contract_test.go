package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

var (
	flagLiteralPattern  = regexp.MustCompile(`fs\.(String|Int|Int64|Bool)\("([^"]+)"(.*)`)
	flagConstantPattern = regexp.MustCompile(`fs\.(String|Int|Int64|Bool)\(expectedCoverageFlag(.*)`)
	flagVarPattern      = regexp.MustCompile(`fs\.Var\(&\w+,\s*"([^"]+)"`)
	workflowEntryLine   = regexp.MustCompile(`^      ([a-z0-9_]+):$`)
	workflowAttrLine    = regexp.MustCompile(`^        ([a-z_]+):\s*(.*)$`)
	actionEntryLine     = regexp.MustCompile(`^  ([a-z0-9-]+):$`)
	actionAttrLine      = regexp.MustCompile(`^    ([a-z]+):\s*(.*)$`)
	jobLinePattern      = regexp.MustCompile(`^  ([a-z0-9-]+):$`)
	jobPermissionsLine  = regexp.MustCompile(`(?m)^    permissions:\n((?:      [a-z-]+: (?:read|write)\n)+)`)
)

func derivePublicAPISnapshot(t *testing.T, root string) map[string]any {
	t.Helper()
	mainSource, err := os.ReadFile(filepath.Join(root, "cmd", "ci-report", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	commands := deriveCLICommands(string(mainSource))
	return map[string]any{
		"schemaVersion": float64(1),
		"cli": map[string]any{
			"commands": commands,
			"exitCodes": map[string]any{
				"0": "success",
				"1": "validation, IO, contract, compatibility or GitHub query failure",
				"2": "missing/unknown command or required flag parsing failure",
			},
		},
		"reusableWorkflows": map[string]any{
			"reusable-report.yml":  deriveWorkflowSnapshot(t, filepath.Join(root, ".github/workflows/reusable-report.yml")),
			"reusable-publish.yml": deriveWorkflowSnapshot(t, filepath.Join(root, ".github/workflows/reusable-publish.yml")),
		},
		"compositeActions": map[string]any{
			"publish-report/action.yml": deriveActionSnapshot(t, filepath.Join(root, ".github/actions/publish-report/action.yml")),
		},
	}
}

func deriveCLICommands(source string) map[string]any {
	commandNames := map[string]string{
		"runBuild": "build", "runAssemble": "assemble", "runCompare": "compare",
		"runBaseline": "baseline", "runCollect": "collect", "runDashboard": "dashboard",
		"runSnapshot": "snapshot", "runVisual": "visual",
	}
	commands := map[string]any{}
	for _, function := range strings.Split(source, "\nfunc ") {
		fields := strings.Fields(function)
		if len(fields) == 0 {
			continue
		}
		name := strings.TrimPrefix(fields[0], "func ")
		if paren := strings.Index(name, "("); paren >= 0 {
			name = name[:paren]
		}
		command, ok := commandNames[name]
		if !ok {
			continue
		}
		flags := map[string]any{}
		for _, line := range strings.Split(function, "\n") {
			if match := flagLiteralPattern.FindStringSubmatch(line); match != nil {
				flags[match[2]] = map[string]any{"type": flagTypeName(match[1]), "default": cleanFlagDefault(match[3])}
				continue
			}
			if match := flagConstantPattern.FindStringSubmatch(line); match != nil {
				flags["expected-coverage"] = map[string]any{"type": flagTypeName(match[1]), "default": cleanFlagDefault(match[2])}
				continue
			}
			if match := flagVarPattern.FindStringSubmatch(line); match != nil {
				flags[match[1]] = map[string]any{"type": "repeatable-string", "default": ""}
			}
		}
		commands[command] = flags
	}
	return commands
}

func flagTypeName(kind string) string {
	switch kind {
	case "Int", "Int64":
		return "integer"
	case "Bool":
		return "boolean"
	default:
		return "string"
	}
}

func cleanFlagDefault(rest string) string {
	rest = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(rest), ","))
	raw := rest
	if comma := strings.Index(rest, ","); comma >= 0 {
		raw = rest[:comma]
	}
	raw = strings.TrimSpace(raw)
	if len(raw) >= 2 && strings.HasPrefix(raw, `"`) && strings.HasSuffix(raw, `"`) {
		return raw[1 : len(raw)-1]
	}
	return raw
}

func trimQuoted(value string) string {
	value = strings.TrimSpace(value)
	if len(value) >= 2 && ((strings.HasPrefix(value, "'") && strings.HasSuffix(value, "'")) ||
		(strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`))) {
		return value[1 : len(value)-1]
	}
	return value
}

func deriveWorkflowSnapshot(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	inputs := map[string]any{}
	outputs := map[string]any{}
	mode := ""
	current := ""
	entryPattern := regexp.MustCompile(`^  [a-z]`)
	for _, line := range lines {
		if line == "    inputs:" {
			mode = "inputs"
			current = ""
			continue
		}
		if line == "    outputs:" {
			mode = "outputs"
			current = ""
			continue
		}
		if mode != "" && (entryPattern.MatchString(line) || strings.HasPrefix(line, "jobs:")) {
			mode = ""
		}
		if mode == "" {
			continue
		}
		if match := workflowEntryLine.FindStringSubmatch(line); match != nil {
			current = match[1]
			if mode == "inputs" {
				inputs[current] = map[string]any{}
			} else {
				outputs[current] = map[string]any{}
			}
			continue
		}
		if current == "" || !strings.HasPrefix(line, "        ") {
			continue
		}
		if match := workflowAttrLine.FindStringSubmatch(line); match != nil {
			target := inputs
			if mode == "outputs" {
				target = outputs
			}
			entry := target[current].(map[string]any)
			entry[match[1]] = trimQuoted(match[2])
		}
	}
	jobs := map[string]any{}
	jobBlocks := map[string]string{}
	currentJob := ""
	for _, line := range lines {
		if match := jobLinePattern.FindStringSubmatch(line); match != nil {
			currentJob = match[1]
			jobBlocks[currentJob] = ""
			continue
		}
		if currentJob != "" {
			jobBlocks[currentJob] += line + "\n"
		}
	}
	for name, block := range jobBlocks {
		match := jobPermissionsLine.FindStringSubmatch(block)
		if match == nil {
			continue
		}
		permissions := map[string]any{}
		for _, permissionLine := range strings.Split(strings.TrimSpace(match[1]), "\n") {
			key, value, found := strings.Cut(strings.TrimSpace(permissionLine), ": ")
			if found {
				permissions[key] = value
			}
		}
		jobs[name] = map[string]any{"permissions": permissions}
	}
	return map[string]any{"inputs": inputs, "outputs": outputs, "jobs": jobs}
}

func deriveActionSnapshot(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{}
	mode := false
	current := ""
	for _, line := range strings.Split(string(data), "\n") {
		if line == "inputs:" {
			mode = true
			continue
		}
		if line == "runs:" {
			mode = false
			continue
		}
		if !mode {
			continue
		}
		if match := actionEntryLine.FindStringSubmatch(line); match != nil {
			current = match[1]
			inputs[current] = map[string]any{}
			continue
		}
		if current == "" || !strings.HasPrefix(line, "    ") {
			continue
		}
		if match := actionAttrLine.FindStringSubmatch(line); match != nil {
			inputs[current].(map[string]any)[match[1]] = trimQuoted(match[2])
		}
	}
	return map[string]any{"inputs": inputs}
}

func TestPublicAPISnapshotMatchesCLIWorkflowsAndAction(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	expectedRaw, err := os.ReadFile(filepath.Join(root, "contracts", "public-api.json"))
	if err != nil {
		t.Fatal(err)
	}
	var expected any
	if err := json.Unmarshal(expectedRaw, &expected); err != nil {
		t.Fatalf("parse public-api snapshot: %v", err)
	}
	derived := derivePublicAPISnapshot(t, root)
	if !reflect.DeepEqual(derived, expected) {
		derivedJSON, _ := json.MarshalIndent(derived, "", "  ")
		t.Fatalf("public API contract changed; update contracts/public-api.json and docs intentionally:\nderived:\n%s", derivedJSON)
	}
}

func TestMinimalAndPrebuiltCallerContractsRemainBackwardCompatible(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	minimal := readContractFile(t, root, "examples/consumer-repo/.github/workflows/minimal-report.yml")
	for _, forbidden := range []string{"secrets.", "actions/checkout", "pages: write", "id-token: write", "@latest"} {
		if strings.Contains(minimal, forbidden) {
			t.Fatalf("minimal caller must not require %q", forbidden)
		}
	}
	if strings.Contains(minimal, "report_config:") || strings.Contains(minimal, "ci_report_version:") {
		t.Fatal("minimal caller must not require report_config or ci_report_version inputs")
	}
	prebuilt := readContractFile(t, root, "examples/consumer-repo/.github/workflows/ci-report.yml")
	requireText(t, "prebuilt caller", prebuilt,
		"reusable-publish.yml@v0.5.0",
		"ci_report_version: v0.5.0",
		"report_artifact_name: ci-report",
		"existing_site_artifact_name",
		"existing_site_run_id",
		"max_prs: '5'",
	)
	for _, requiredInput := range []string{
		"report_artifact_name:", "kind:", "pr_number:", "max_prs:", "run_url:", "ci_report_version:",
	} {
		if !strings.Contains(prebuilt, requiredInput) {
			t.Fatalf("prebuilt caller snapshot fixture missing %s", requiredInput)
		}
	}
}
