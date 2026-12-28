package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func parseOutputs(t *testing.T, path string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]string{}
		}
		t.Fatal(err)
	}
	values := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found {
			t.Fatalf("invalid output line %q", line)
		}
		values[key] = value
	}
	return values
}

func runWorkflowStep(t *testing.T, script string, dir string, env map[string]string) (map[string]string, string, error) {
	t.Helper()
	outputPath := filepath.Join(dir, "github-output.txt")
	values := map[string]string{}
	for _, entry := range os.Environ() {
		key, value, found := strings.Cut(entry, "=")
		if found {
			values[key] = value
		}
	}
	values["GITHUB_OUTPUT"] = outputPath
	for key, value := range env {
		values[key] = value
	}
	environment := make([]string, 0, len(values))
	for key, value := range values {
		environment = append(environment, key+"="+value)
	}
	command := exec.Command("bash", "-c", script)
	command.Dir = dir
	command.Env = environment
	output, err := command.CombinedOutput()
	return parseOutputs(t, outputPath), string(output), err
}

func prepareEnv() map[string]string {
	return map[string]string{
		"INPUT_VERSION":               "",
		"REPORT_CONFIG":               "",
		"REPORT_CONFIG_ARTIFACT_NAME": "",
		"PRE_RELEASE_TOOLING_RUN_ID":  "",
		"INPUT_RUN_ID":                "",
		"INPUT_RUN_ATTEMPT":           "",
		"MAX_PRS":                     "5",
		"RETENTION_DAYS":              "14",
		"REPORT_ARTIFACT_NAME":        "ci-report-report",
		"SITE_ARTIFACT_NAME":          "ci-report-site",
		"EXISTING_SITE_ARTIFACT_NAME": "",
		"EXISTING_SITE_RUN_ID":        "",
		"JOB_WORKFLOW_REF":            "peterjokumsen/ci-reporting/.github/workflows/reusable-report.yml@v0.2.0",
		"WORKFLOW_REPOSITORY":         "peterjokumsen/ci-reporting",
		"GITHUB_REPOSITORY":           "acme/widgets",
	}
}

func TestReusableReportPrepareStepBehavior(t *testing.T) {
	workflow := readContractFile(t, repoRoot(t), ".github/workflows/reusable-report.yml")
	script := extractWorkflowStepScript(t, workflow, "Validate inputs and resolve tooling source")

	run := func(t *testing.T, mutate func(map[string]string)) (map[string]string, string, error) {
		dir := t.TempDir()
		env := prepareEnv()
		if mutate != nil {
			mutate(env)
		}
		outputs, output, err := runWorkflowStep(t, script, dir, env)
		if err == nil {
			if _, statErr := os.Stat(filepath.Join(dir, "dist", "report-config.json")); statErr == nil {
				outputs["_config_written"] = "true"
			}
		}
		return outputs, output, err
	}

	outputs, output, err := run(t, nil)
	if err != nil {
		t.Fatalf("default prepare failed: %v\n%s", err, output)
	}
	if outputs["mode"] != "release" || outputs["version"] != "v0.2.0" {
		t.Fatalf("derived version outputs = %v", outputs)
	}

	outputs, output, err = run(t, func(env map[string]string) { env["INPUT_VERSION"] = "v0.2.0" })
	if err != nil || outputs["version"] != "v0.2.0" {
		t.Fatalf("matching explicit version failed: %v %v\n%s", err, outputs, output)
	}

	for name, mutate := range map[string]func(map[string]string){
		"mismatched explicit version": func(env map[string]string) { env["INPUT_VERSION"] = "v0.3.0" },
		"invalid explicit version":    func(env map[string]string) { env["INPUT_VERSION"] = "latest" },
		"no tag and no version": func(env map[string]string) {
			env["JOB_WORKFLOW_REF"] = "peterjokumsen/ci-reporting/.github/workflows/reusable-report.yml@main"
		},
		"invalid max prs":         func(env map[string]string) { env["MAX_PRS"] = "0" },
		"excessive max prs":       func(env map[string]string) { env["MAX_PRS"] = "101" },
		"invalid retention":       func(env map[string]string) { env["RETENTION_DAYS"] = "91" },
		"invalid report artifact": func(env map[string]string) { env["REPORT_ARTIFACT_NAME"] = "bad name" },
		"equal artifact names":    func(env map[string]string) { env["SITE_ARTIFACT_NAME"] = env["REPORT_ARTIFACT_NAME"] },
		"invalid run id":          func(env map[string]string) { env["INPUT_RUN_ID"] = "abc" },
		"invalid run attempt":     func(env map[string]string) { env["INPUT_RUN_ATTEMPT"] = "0" },
		"invalid existing run id": func(env map[string]string) { env["EXISTING_SITE_RUN_ID"] = "x" },
		"restore without run id":  func(env map[string]string) { env["EXISTING_SITE_ARTIFACT_NAME"] = "snapshot" },
		"invalid restored artifact": func(env map[string]string) {
			env["EXISTING_SITE_ARTIFACT_NAME"] = "bad name"
			env["EXISTING_SITE_RUN_ID"] = "12"
		},
		"invalid report config json": func(env map[string]string) { env["REPORT_CONFIG"] = "not-json" },
		"non-object report config":   func(env map[string]string) { env["REPORT_CONFIG"] = `["not","object"]` },
		"invalid config artifact":    func(env map[string]string) { env["REPORT_CONFIG_ARTIFACT_NAME"] = "bad name" },
		"both config sources": func(env map[string]string) {
			env["REPORT_CONFIG"] = `{}`
			env["REPORT_CONFIG_ARTIFACT_NAME"] = "report-config"
		},
		"invalid candidate run id": func(env map[string]string) { env["PRE_RELEASE_TOOLING_RUN_ID"] = "abc" },
		"candidate other repo": func(env map[string]string) {
			env["PRE_RELEASE_TOOLING_RUN_ID"] = "123"
			env["WORKFLOW_REPOSITORY"] = "peterjokumsen/ci-reporting"
			env["GITHUB_REPOSITORY"] = "acme/widgets"
		},
		"candidate with version": func(env map[string]string) {
			env["PRE_RELEASE_TOOLING_RUN_ID"] = "123"
			env["WORKFLOW_REPOSITORY"] = "peterjokumsen/ci-reporting"
			env["GITHUB_REPOSITORY"] = "peterjokumsen/ci-reporting"
			env["INPUT_VERSION"] = "v0.2.0"
		},
	} {
		t.Run(name, func(t *testing.T) {
			if _, output, err := run(t, mutate); err == nil {
				t.Fatalf("expected validation failure, got success:\n%s", output)
			}
		})
	}

	outputs, output, err = run(t, func(env map[string]string) {
		env["REPORT_CONFIG"] = `{"gate":{"requiredJobs":["build"]}}`
	})
	if err != nil || outputs["_config_written"] != "true" {
		t.Fatalf("report config write failed: %v %v\n%s", err, outputs, output)
	}

	outputs, output, err = run(t, func(env map[string]string) {
		env["PRE_RELEASE_TOOLING_RUN_ID"] = "123"
		env["WORKFLOW_REPOSITORY"] = "peterjokumsen/ci-reporting"
		env["GITHUB_REPOSITORY"] = "peterjokumsen/ci-reporting"
		env["JOB_WORKFLOW_REF"] = "peterjokumsen/ci-reporting/.github/workflows/reusable-report.yml@refs/pull/1/merge"
	})
	if err != nil || outputs["mode"] != "candidate" || outputs["version"] != "" {
		t.Fatalf("candidate mode prepare failed: %v %v\n%s", err, outputs, output)
	}
}

func addTarGz(t *testing.T, archivePath string, files map[string]struct {
	content string
	exec    bool
}) {
	t.Helper()
	file, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	gzipWriter := gzip.NewWriter(file)
	tarWriter := tar.NewWriter(gzipWriter)
	for name, entry := range files {
		header := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(entry.content))}
		if entry.exec {
			header.Mode = 0o755
		}
		if err := tarWriter.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := tarWriter.Write([]byte(entry.content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(data)
	checksum := hex.EncodeToString(digest[:]) + "  " + filepath.Base(archivePath) + "\n"
	if err := os.WriteFile(archivePath+".sha256", []byte(checksum), 0o644); err != nil {
		t.Fatal(err)
	}
}

type releaseFixtureOptions struct {
	draft               bool
	tag                 string
	cliVersion          string
	viewerVersion       string
	viewerSchemaVersion int
	corruptChecksum     bool
}

func createReleaseFixture(t *testing.T, root string, options releaseFixtureOptions) {
	t.Helper()
	releaseDir := filepath.Join(root, "fixture", "release")
	if err := os.MkdirAll(releaseDir, 0o755); err != nil {
		t.Fatal(err)
	}
	tag := options.tag
	if tag == "" {
		tag = "v9.9.9"
	}
	cliVersion := options.cliVersion
	if cliVersion == "" {
		cliVersion = tag
	}
	viewerVersion := options.viewerVersion
	if viewerVersion == "" {
		viewerVersion = tag
	}
	schema := options.viewerSchemaVersion
	if schema == 0 {
		schema = 1
	}
	viewerAsset := "ci-report-viewer-" + tag + ".tar.gz"
	cliAsset := "ci-report-cli-" + tag + "-linux-amd64.tar.gz"
	addTarGz(t, filepath.Join(releaseDir, viewerAsset), map[string]struct {
		content string
		exec    bool
	}{
		"index.html":   {`<html>viewer</html>`, false},
		"version.json": {`{"version":"` + viewerVersion + `","manifestSchemaVersion":` + string(rune('0'+schema)) + `}`, false},
	})
	cliScript := "#!/usr/bin/env bash\nset -euo pipefail\nif [[ \"${1:-}\" == \"version\" ]]; then echo \"ci-report " + cliVersion + "\"; exit 0; fi\nexit 1\n"
	addTarGz(t, filepath.Join(releaseDir, cliAsset), map[string]struct {
		content string
		exec    bool
	}{
		"ci-report": {cliScript, true},
	})
	if options.corruptChecksum {
		if err := os.WriteFile(filepath.Join(releaseDir, cliAsset+".sha256"), []byte(strings.Repeat("0", 64)+"  "+cliAsset+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	draft := "false"
	if options.draft {
		draft = "true"
	}
	state := `{"isDraft":` + draft + `,"tagName":"` + tag + `"}`
	if err := os.WriteFile(filepath.Join(root, "fixture", "release-view.json"), []byte(state), 0o644); err != nil {
		t.Fatal(err)
	}
	artifactRoot := filepath.Join(root, "fixture", "artifacts")
	if err := os.MkdirAll(filepath.Join(artifactRoot, "candidate-tools"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(artifactRoot, "candidate-tools", "ci-report"), []byte(cliScript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(artifactRoot, "candidate-viewer"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(artifactRoot, "candidate-viewer", "index.html"), []byte("<html>candidate</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(root, "fake-bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeGh := `#!/usr/bin/env bash
set -euo pipefail
if [[ "$1" == "release" && "$2" == "view" ]]; then
  cat "$FIXTURE_ROOT/release-view.json"
  exit 0
fi
if [[ "$1" == "release" && "$2" == "download" ]]; then
  dir=""
  patterns=()
  shift 3
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --pattern) patterns+=("$2"); shift 2 ;;
      --dir) dir="$2"; shift 2 ;;
      *) shift 2 ;;
    esac
  done
  mkdir -p "$dir"
  for pattern in "${patterns[@]}"; do
    for file in "$FIXTURE_ROOT/release/$pattern"; do
      [[ -f "$file" ]] || { echo "missing release asset $pattern" >&2; exit 1; }
      cp "$file" "$dir/"
    done
  done
  exit 0
fi
if [[ "$1" == "run" && "$2" == "download" ]]; then
  name=""; dir=""
  shift 3
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --name) name="$2"; shift 2 ;;
      --dir) dir="$2"; shift 2 ;;
      *) shift 2 ;;
    esac
  done
  mkdir -p "$dir"
  cp -a "$FIXTURE_ROOT/artifacts/$name/." "$dir/"
  exit 0
fi
echo "unexpected gh args: $*" >&2
exit 1
`
	if err := os.WriteFile(filepath.Join(binDir, "gh"), []byte(fakeGh), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestReusableReportInstallStepBehavior(t *testing.T) {
	workflow := readContractFile(t, repoRoot(t), ".github/workflows/reusable-report.yml")
	script := extractWorkflowStepScript(t, workflow, "Install verified CLI and viewer tooling")

	run := func(t *testing.T, prepare func(string), env map[string]string) (map[string]string, string, error) {
		dir := t.TempDir()
		createReleaseFixture(t, dir, releaseFixtureOptions{tag: "v9.9.9"})
		if prepare != nil {
			prepare(dir)
		}
		base := map[string]string{
			"MODE":                       "release",
			"VERSION":                    "v9.9.9",
			"PRE_RELEASE_TOOLING_RUN_ID": "",
			"GITHUB_REPOSITORY":          "acme/widgets",
			"FIXTURE_ROOT":               filepath.Join(dir, "fixture"),
			"PATH":                       filepath.Join(dir, "fake-bin") + string(os.PathListSeparator) + os.Getenv("PATH"),
		}
		for key, value := range env {
			base[key] = value
		}
		outputs, output, err := runWorkflowStep(t, script, dir, base)
		if err == nil {
			outputs["_workspace"] = dir
		}
		return outputs, output, err
	}

	outputs, output, err := run(t, nil, nil)
	if err != nil {
		t.Fatalf("release install failed: %v\n%s", err, output)
	}
	if outputs["tooling_source"] != "release" || outputs["ci_report_version"] != "v9.9.9" {
		t.Fatalf("release outputs = %v", outputs)
	}
	workspace := outputs["_workspace"]
	for _, relative := range []string{"dist/tooling/cli/ci-report", "dist/tooling/viewer/index.html", "dist/tooling/viewer/version.json"} {
		if _, err := os.Stat(filepath.Join(workspace, filepath.FromSlash(relative))); err != nil {
			t.Errorf("missing extracted tooling %s: %v", relative, err)
		}
	}

	for name, testCase := range map[string]struct {
		prepare func(string)
		env     map[string]string
	}{
		"draft release": {
			prepare: func(dir string) {
				createReleaseFixture(t, dir, releaseFixtureOptions{tag: "v9.9.9", draft: true})
			},
		},
		"corrupt checksum": {
			prepare: func(dir string) {
				createReleaseFixture(t, dir, releaseFixtureOptions{tag: "v9.9.9", corruptChecksum: true})
			},
		},
		"cli version mismatch": {
			prepare: func(dir string) {
				createReleaseFixture(t, dir, releaseFixtureOptions{tag: "v9.9.9", cliVersion: "v9.9.8"})
			},
		},
		"viewer version mismatch": {
			prepare: func(dir string) {
				createReleaseFixture(t, dir, releaseFixtureOptions{tag: "v9.9.9", viewerVersion: "v9.9.8"})
			},
		},
		"viewer schema mismatch": {
			prepare: func(dir string) {
				createReleaseFixture(t, dir, releaseFixtureOptions{tag: "v9.9.9", viewerSchemaVersion: 2})
			},
		},
		"unsupported mode": {env: map[string]string{"MODE": "other"}},
	} {
		t.Run(name, func(t *testing.T) {
			if _, output, err := run(t, testCase.prepare, testCase.env); err == nil {
				t.Fatalf("expected install failure:\n%s", output)
			}
		})
	}

	t.Run("candidate tooling", func(t *testing.T) {
		dir := t.TempDir()
		createReleaseFixture(t, dir, releaseFixtureOptions{tag: "v9.9.9"})
		scriptForCandidate := script
		outputs, output, err := runWorkflowStep(t, scriptForCandidate, dir, map[string]string{
			"MODE":                       "candidate",
			"VERSION":                    "",
			"PRE_RELEASE_TOOLING_RUN_ID": "123",
			"GITHUB_REPOSITORY":          "peterjokumsen/ci-reporting",
			"FIXTURE_ROOT":               filepath.Join(dir, "fixture"),
			"PATH":                       filepath.Join(dir, "fake-bin") + string(os.PathListSeparator) + os.Getenv("PATH"),
		})
		if err != nil {
			t.Fatalf("candidate install failed: %v\n%s", err, output)
		}
		if outputs["tooling_source"] != "pre-release-candidate" || outputs["ci_report_version"] != "" {
			t.Fatalf("candidate outputs = %v", outputs)
		}
		if _, err := os.Stat(filepath.Join(dir, "dist/tooling/cli/ci-report")); err != nil {
			t.Fatalf("candidate CLI missing: %v", err)
		}
	})
}

func TestReusableReportWorkflowContracts(t *testing.T) {
	root := repoRoot(t)
	workflow := readContractFile(t, root, ".github/workflows/reusable-report.yml")
	requireText(t, "reusable-report.yml", workflow,
		"name: reusable-ci-report",
		"workflow_call:",
		"permissions:\n      contents: read\n      actions: read\n      checks: read",
		"job.workflow_ref",
		"job.workflow_repository",
		"ci_report_version",
		"report_config",
		"report_config_artifact_name",
		"pre_release_tooling_run_id",
		"artifact_retention_days",
		"report_artifact_name",
		"site_artifact_name",
		"existing_site_artifact_name",
		"existing_site_run_id",
		"gh release view \"$VERSION\" --repo peterjokumsen/ci-reporting",
		"gh release download \"$VERSION\"",
		"ci-report-viewer-${VERSION}.tar.gz",
		"ci-report-cli-${VERSION}-linux-amd64.tar.gz",
		"sha256sum -c",
		"manifestSchemaVersion == 1",
		"dist/tooling/cli/ci-report version",
		"candidate-tools",
		"candidate-viewer",
		"collect --repository",
		"--run-attempt",
		"baseline",
		"--exclude-run-id \"$RUN_ID\"",
		"compare",
		"visual",
		"--capture-job",
		"build --app-dir dist/tooling/viewer",
		"dashboard --evidence evidence",
		"assemble --report dist/report --output dist/site",
		"actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9 # v7.0.2",
		"actions/download-artifact@9000827ccba6bdab643e8b6fd33ac0654aef8333 # v8.0.2",
		"retention-days: ${{ inputs.artifact_retention_days }}",
		"report_artifact_id",
		"report_artifact_url",
		"site_artifact_id",
		"site_artifact_url",
		"GITHUB_STEP_SUMMARY",
		"read-only repository/actions/checks access",
		"no checkout, no secrets, no Pages/OIDC deployment",
		"Refusing to restore a snapshot containing pull request content.",
		"Site snapshot restore is only supported for nightly reports",
	)
	rejectText(t, "reusable-report.yml", workflow,
		"pull_request_target:",
		"secrets.",
		"actions/checkout",
		"pages: write",
		"id-token: write",
		"contents: write",
		"actions: write",
		"@latest",
		"go install",
		"eval ",
		"sudo ",
	)
	if strings.Contains(workflow, "retention-days: 7") || strings.Count(workflow, "retention-days:") != 2 {
		t.Fatal("reusable-report uploads must use the single bounded retention input exactly twice")
	}
	actions := regexp.MustCompile(`uses:\s*([^\s#]+)`)
	pinned := regexp.MustCompile(`@[0-9a-f]{40}$`)
	for number, line := range strings.Split(workflow, "\n") {
		match := actions.FindStringSubmatch(line)
		if match == nil || strings.HasPrefix(match[1], "./") {
			continue
		}
		if !pinned.MatchString(match[1]) {
			t.Errorf("reusable-report.yml:%d action is not pinned to a full commit SHA: %s", number+1, match[1])
		}
	}

	docs := readContractFile(t, root, "docs/workflows.md")
	for _, input := range []string{
		"run_id", "run_attempt", "ci_report_version", "report_config", "report_config_artifact_name", "pre_release_tooling_run_id",
		"max_prs", "artifact_retention_days", "report_artifact_name", "site_artifact_name",
		"existing_site_artifact_name", "existing_site_run_id",
	} {
		if !strings.Contains(docs, "`"+input+"`") {
			t.Errorf("docs/workflows.md is missing reusable-report input %s", input)
		}
	}
	for _, output := range []string{
		"run_id", "run_attempt", "head_sha", "head_ref", "event", "conclusion", "pr_number", "kind",
		"tooling_source", "ci_report_version", "report_state", "dashboard_status", "gate_status",
		"visual_status", "baseline_status", "report_artifact_name", "report_artifact_id",
		"report_artifact_url", "site_artifact_name", "site_artifact_id", "site_artifact_url",
	} {
		if !strings.Contains(docs, "`"+output+"`") {
			t.Errorf("docs/workflows.md is missing reusable-report output %s", output)
		}
	}
}

func TestReusableReportConfigArtifactStepBehavior(t *testing.T) {
	workflow := readContractFile(t, repoRoot(t), ".github/workflows/reusable-report.yml")
	script := extractWorkflowStepScript(t, workflow, "Resolve optional report config artifact")
	run := func(t *testing.T, artifacts string, prepareTree func(string)) (string, error) {
		dir := t.TempDir()
		fixture := filepath.Join(dir, "fixture")
		tree := filepath.Join(fixture, "config-tree")
		if err := os.MkdirAll(tree, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tree, "report-config.json"), []byte(`{"gate":{"requiredJobs":["build"]}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if prepareTree != nil {
			prepareTree(tree)
		}
		if err := os.WriteFile(filepath.Join(fixture, "artifacts.json"), []byte(artifacts), 0o644); err != nil {
			t.Fatal(err)
		}
		bin := filepath.Join(dir, "bin")
		if err := os.MkdirAll(bin, 0o755); err != nil {
			t.Fatal(err)
		}
		fakeGh := `#!/usr/bin/env bash
set -euo pipefail
if [[ "$1" == "api" ]]; then
  cat "$FIXTURE_ROOT/artifacts.json"
  exit 0
fi
if [[ "$1" == "run" && "$2" == "download" ]]; then
  shift 3
  dir=""
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --dir) dir="$2"; shift 2 ;;
      *) shift 2 ;;
    esac
  done
  mkdir -p "$dir"
  cp -a "$FIXTURE_ROOT/config-tree/." "$dir/"
  exit 0
fi
exit 1
`
		if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(fakeGh), 0o755); err != nil {
			t.Fatal(err)
		}
		_, output, err := runWorkflowStep(t, script, dir, map[string]string{
			"GITHUB_REPOSITORY":    "acme/widgets",
			"RUN_ID":               "77",
			"CONFIG_ARTIFACT_NAME": "report-config",
			"FIXTURE_ROOT":         fixture,
			"PATH":                 bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		})
		if err != nil {
			return output, err
		}
		data, err := os.ReadFile(filepath.Join(dir, "dist", "report-config.json"))
		if err != nil {
			return output, err
		}
		return string(data), nil
	}

	found := `[{"artifacts":[{"id":1,"name":"report-config","expired":false}]}]`
	content, err := run(t, found, nil)
	if err != nil || !contains(content, `"requiredJobs"`) {
		t.Fatalf("config artifact resolution failed: %v content=%q", err, content)
	}

	for name, testCase := range map[string]struct {
		artifacts   string
		prepareTree func(string)
	}{
		"missing artifact": {
			artifacts: `[{"artifacts":[{"id":1,"name":"other","expired":false}]}]`,
		},
		"expired artifact": {
			artifacts: `[{"artifacts":[{"id":1,"name":"report-config","expired":true}]}]`,
		},
		"symbolic link": {
			artifacts: found,
			prepareTree: func(tree string) {
				if err := os.Symlink("/etc/hostname", filepath.Join(tree, "link.json")); err != nil {
					t.Fatal(err)
				}
			},
		},
		"multiple json files": {
			artifacts: found,
			prepareTree: func(tree string) {
				if err := os.WriteFile(filepath.Join(tree, "extra.json"), []byte(`{}`), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		"non-object json": {
			artifacts: found,
			prepareTree: func(tree string) {
				if err := os.WriteFile(filepath.Join(tree, "report-config.json"), []byte(`["not","object"]`), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			if output, err := run(t, testCase.artifacts, testCase.prepareTree); err == nil {
				t.Fatalf("expected config artifact failure, got %s", output)
			}
		})
	}
}

func TestReusableReportVisualAndRestoreStepBehavior(t *testing.T) {
	workflow := readContractFile(t, repoRoot(t), ".github/workflows/reusable-report.yml")
	visualScript := extractWorkflowStepScript(t, workflow, "Optional baseline selection, comparison and visual metadata")
	restoreScript := extractWorkflowStepScript(t, workflow, "Validate optional site snapshot restore scope")
	_ = restoreScript

	runVisualStep := func(t *testing.T, config string, baselineFails bool) (map[string]string, string, string) {
		dir := t.TempDir()
		if config != "" {
			if err := os.MkdirAll(filepath.Join(dir, "dist"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "dist", "report-config.json"), []byte(config), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.MkdirAll(filepath.Join(dir, "evidence"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "evidence", "context.json"), []byte(`{}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "evidence", "jobs.json"), []byte(`{"jobs":[]}`), 0o644); err != nil {
			t.Fatal(err)
		}
		callsLog := filepath.Join(dir, "cli-calls.log")
		fakeCLI := `#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >> "$CLI_CALLS_LOG"
cmd="$1"; shift
case "$cmd" in
  baseline)
    while [[ $# -gt 0 ]]; do
      if [[ "$1" == "--output" ]]; then out="$2"; shift 2; else shift; fi
    done
    if [[ "${BASELINE_FAILS:-}" == "true" ]]; then exit 1; fi
    printf '{"status":"available","label":"ci.yml run #400","reason":"available"}\n' > "$out"
    ;;
  compare)
    while [[ $# -gt 0 ]]; do
      if [[ "$1" == "--results" ]]; then out="$2"; shift 2; else shift; fi
    done
    printf '{}\n' > "$out"
    ;;
  visual)
    meta=""; evid=""
    while [[ $# -gt 0 ]]; do
      case "$1" in
        --metadata-output) meta="$2"; shift 2 ;;
        --evidence-output) evid="$2"; shift 2 ;;
        *) shift ;;
      esac
    done
    printf '{"baseline":{},"capture":{}}\n' > "$meta"
    printf '{"status":"compared","baseline":{"status":"valid"},"capture":{"status":"succeeded"},"comparison":{"status":"compared"}}\n' > "$evid"
    ;;
  *) exit 2 ;;
esac
`
		cli := filepath.Join(dir, "dist", "tooling", "cli", "ci-report")
		if err := os.MkdirAll(filepath.Dir(cli), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cli, []byte(fakeCLI), 0o755); err != nil {
			t.Fatal(err)
		}
		env := map[string]string{
			"GITHUB_REPOSITORY": "acme/widgets",
			"RUN_ID":            "500",
			"CLI_CALLS_LOG":     callsLog,
		}
		if baselineFails {
			env["BASELINE_FAILS"] = "true"
		}
		outputs, output, err := runWorkflowStep(t, visualScript, dir, env)
		calls, _ := os.ReadFile(callsLog)
		return outputs, string(calls), output + string(calls) + errorString(err)
	}

	config := `{"visual":{"artifactName":"shots","workflows":["ci.yml"],"screenshotsPath":"shots","expectedCoveragePath":"expected.json","job":"e2e"}}`
	outputs, calls, output := runVisualStep(t, config, false)
	if !strings.Contains(output, "visual_enabled=true") && outputs["visual_enabled"] != "true" {
		t.Fatalf("visual step failed: outputs=%v\n%s", outputs, output)
	}
	if outputs["visual_status"] != "compared" || outputs["baseline_status"] != "available" || outputs["screenshots_path"] != "shots" {
		t.Fatalf("visual outputs = %v", outputs)
	}
	if !strings.Contains(calls, "baseline") || !strings.Contains(calls, "--exclude-run-id 500") || !strings.Contains(calls, "compare") || !strings.Contains(calls, "--capture-job e2e") || !strings.Contains(calls, "--compare-result success") {
		t.Fatalf("visual CLI calls = %s", calls)
	}

	outputs, _, output = runVisualStep(t, config, true)
	if outputs["visual_enabled"] != "true" || outputs["baseline_status"] != "unavailable" {
		t.Fatalf("baseline failure outputs = %v\n%s", outputs, output)
	}

	outputs, calls, output = runVisualStep(t, "", false)
	if outputs["visual_enabled"] != "false" || outputs["visual_status"] != "not-applicable" || calls != "" {
		t.Fatalf("no-visual outputs = %v calls=%q\n%s", outputs, calls, output)
	}

	runRestore := func(t *testing.T, env map[string]string, existingRun string) (map[string]string, string, error) {
		dir := t.TempDir()
		bin := filepath.Join(dir, "bin")
		if err := os.MkdirAll(bin, 0o755); err != nil {
			t.Fatal(err)
		}
		fakeGh := `#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' '` + existingRun + `'
`
		if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(fakeGh), 0o755); err != nil {
			t.Fatal(err)
		}
		base := map[string]string{
			"GITHUB_REPOSITORY":           "acme/widgets",
			"EXISTING_SITE_ARTIFACT_NAME": "",
			"EXISTING_SITE_RUN_ID":        "",
			"KIND":                        "nightly",
			"SOURCE_EVENT":                "push",
			"TRUSTED_BRANCH":              "main",
			"PATH":                        bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		}
		for key, value := range env {
			base[key] = value
		}
		return runWorkflowStep(t, restoreScript, dir, base)
	}

	outputs, output, err := runRestore(t, map[string]string{}, "")
	if err != nil || outputs["restore_site"] != "false" {
		t.Fatalf("default restore = %v %v\n%s", err, outputs, output)
	}
	outputs, output, err = runRestore(t, map[string]string{
		"EXISTING_SITE_ARTIFACT_NAME": "snapshot",
		"EXISTING_SITE_RUN_ID":        "123",
	}, `{"event":"push","head_branch":"main"}`)
	if err != nil || outputs["restore_site"] != "true" {
		t.Fatalf("trusted restore = %v %v\n%s", err, outputs, output)
	}
	for name, testCase := range map[string]struct {
		env         map[string]string
		existingRun string
	}{
		"pr report": {
			env:         map[string]string{"EXISTING_SITE_ARTIFACT_NAME": "snapshot", "EXISTING_SITE_RUN_ID": "123", "KIND": "pr"},
			existingRun: `{"event":"push","head_branch":"main"}`,
		},
		"pr source": {
			env:         map[string]string{"EXISTING_SITE_ARTIFACT_NAME": "snapshot", "EXISTING_SITE_RUN_ID": "123", "SOURCE_EVENT": "pull_request"},
			existingRun: `{"event":"push","head_branch":"main"}`,
		},
		"pr snapshot run": {
			env:         map[string]string{"EXISTING_SITE_ARTIFACT_NAME": "snapshot", "EXISTING_SITE_RUN_ID": "123"},
			existingRun: `{"event":"pull_request","head_branch":"feat/x"}`,
		},
		"untrusted branch": {
			env:         map[string]string{"EXISTING_SITE_ARTIFACT_NAME": "snapshot", "EXISTING_SITE_RUN_ID": "123"},
			existingRun: `{"event":"push","head_branch":"feature"}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			if _, output, err := runRestore(t, testCase.env, testCase.existingRun); err == nil {
				t.Fatalf("expected restore failure:\n%s", output)
			}
		})
	}
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return "\nERROR: " + err.Error()
}
