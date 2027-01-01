package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
		"INPUT_VERSION":                   "",
		"REPORT_CONFIG":                   "",
		"REPORT_CONFIG_ARTIFACT_NAME":     "",
		"PRE_RELEASE_TOOLING_RUN_ID":      "",
		"PRE_RELEASE_TOOLING_RUN_ATTEMPT": "",
		"TRUSTED_BRANCH":                  "main",
		"INPUT_RUN_ID":                    "",
		"INPUT_RUN_ATTEMPT":               "",
		"MAX_PRS":                         "5",
		"RETENTION_DAYS":                  "14",
		"REPORT_ARTIFACT_NAME":            "ci-report-report",
		"SITE_ARTIFACT_NAME":              "ci-report-site",
		"EXISTING_SITE_ARTIFACT_NAME":     "",
		"EXISTING_SITE_RUN_ID":            "",
		"JOB_WORKFLOW_REF":                "peterjokumsen/ci-reporting/.github/workflows/reusable-report.yml@refs/tags/v0.3.0",
		"JOB_WORKFLOW_SHA":                strings.Repeat("a", 40),
		"WORKFLOW_REPOSITORY":             "peterjokumsen/ci-reporting",
		"GITHUB_REPOSITORY":               "acme/widgets",
	}
}

func TestReusableReportPrepareStepBehavior(t *testing.T) {
	t.Parallel()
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
	if outputs["mode"] != "release" || outputs["version"] != "v0.3.0" || outputs["trusted_branch"] != "main" {
		t.Fatalf("derived outputs = %v", outputs)
	}

	for name, mutate := range map[string]func(map[string]string){
		"matching explicit version": func(env map[string]string) { env["INPUT_VERSION"] = "v0.3.0" },
		"plain exact tag ref": func(env map[string]string) {
			env["JOB_WORKFLOW_REF"] = "peterjokumsen/ci-reporting/.github/workflows/reusable-report.yml@v0.3.0"
		},
		"custom trusted branch": func(env map[string]string) { env["TRUSTED_BRANCH"] = "release/stable" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, output, err := run(t, mutate); err != nil {
				t.Fatalf("prepare failed: %v\n%s", err, output)
			}
		})
	}

	for name, mutate := range map[string]func(map[string]string){
		"mismatched explicit version": func(env map[string]string) { env["INPUT_VERSION"] = "v0.4.0" },
		"invalid explicit version":    func(env map[string]string) { env["INPUT_VERSION"] = "latest" },
		"floating branch ref": func(env map[string]string) {
			env["JOB_WORKFLOW_REF"] = "peterjokumsen/ci-reporting/.github/workflows/reusable-report.yml@refs/heads/main"
		},
		"floating short ref": func(env map[string]string) {
			env["JOB_WORKFLOW_REF"] = "peterjokumsen/ci-reporting/.github/workflows/reusable-report.yml@main"
		},
		"floating ref with explicit version": func(env map[string]string) {
			env["JOB_WORKFLOW_REF"] = "peterjokumsen/ci-reporting/.github/workflows/reusable-report.yml@refs/heads/main"
			env["INPUT_VERSION"] = "v0.3.0"
		},
		"wrong workflow path": func(env map[string]string) {
			env["JOB_WORKFLOW_REF"] = "peterjokumsen/ci-reporting/.github/workflows/other.yml@refs/tags/v0.3.0"
		},
		"missing workflow ref":    func(env map[string]string) { env["JOB_WORKFLOW_REF"] = "" },
		"invalid trusted branch":  func(env map[string]string) { env["TRUSTED_BRANCH"] = "../main" },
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
		"invalid candidate run id": func(env map[string]string) { env["PRE_RELEASE_TOOLING_RUN_ID"] = "not-valid" },
		"invalid candidate attempt": func(env map[string]string) {
			env["PRE_RELEASE_TOOLING_RUN_ID"] = "auto"
			env["PRE_RELEASE_TOOLING_RUN_ATTEMPT"] = "0"
			env["WORKFLOW_REPOSITORY"] = "peterjokumsen/ci-reporting"
			env["GITHUB_REPOSITORY"] = "peterjokumsen/ci-reporting"
		},
		"candidate other repo": func(env map[string]string) {
			env["PRE_RELEASE_TOOLING_RUN_ID"] = "123"
			env["WORKFLOW_REPOSITORY"] = "peterjokumsen/ci-reporting"
			env["GITHUB_REPOSITORY"] = "acme/widgets"
		},
		"candidate with version": func(env map[string]string) {
			env["PRE_RELEASE_TOOLING_RUN_ID"] = "123"
			env["WORKFLOW_REPOSITORY"] = "peterjokumsen/ci-reporting"
			env["GITHUB_REPOSITORY"] = "peterjokumsen/ci-reporting"
			env["INPUT_VERSION"] = "v0.3.0"
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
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

	for _, candidateID := range []string{"123", "auto"} {
		outputs, output, err = run(t, func(env map[string]string) {
			env["PRE_RELEASE_TOOLING_RUN_ID"] = candidateID
			env["WORKFLOW_REPOSITORY"] = "peterjokumsen/ci-reporting"
			env["GITHUB_REPOSITORY"] = "peterjokumsen/ci-reporting"
			env["JOB_WORKFLOW_REF"] = "peterjokumsen/ci-reporting/.github/workflows/reusable-report.yml@refs/heads/feat/stack"
		})
		if err != nil || outputs["mode"] != "candidate" || outputs["version"] != "" {
			t.Fatalf("candidate mode prepare failed for %s: %v %v\n%s", candidateID, err, outputs, output)
		}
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

type zipFixtureEntry struct {
	name    string
	content string
	mode    os.FileMode
}

func writeZipFixture(t *testing.T, path string, entries []zipFixtureEntry) {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, entry := range entries {
		header := &zip.FileHeader{Name: entry.name, Method: zip.Deflate}
		mode := entry.mode
		if mode == 0 {
			mode = 0o644
		}
		header.SetMode(mode)
		file, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(entry.content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buffer.Bytes(), 0o644); err != nil {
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

func fileSize(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}

func createReleaseFixture(t *testing.T, releaseDir string, options releaseFixtureOptions) {
	t.Helper()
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
	pre := strings.Contains(tag, "-")
	digestFor := func(name string) string {
		data, err := os.ReadFile(filepath.Join(releaseDir, name))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		return "sha256:" + hex.EncodeToString(sum[:])
	}
	asset := func(id int, name string) map[string]any {
		return map[string]any{
			"id": id, "name": name, "state": "uploaded",
			"size": fileSize(t, filepath.Join(releaseDir, name)), "digest": digestFor(name),
		}
	}
	assetsList := []any{
		asset(101, viewerAsset),
		asset(102, viewerAsset+".sha256"),
		asset(103, cliAsset),
		asset(104, cliAsset+".sha256"),
	}
	state := map[string]any{
		"id": 777, "html_url": "https://github.com/peterjokumsen/ci-reporting/releases/tag/" + tag,
		"draft": options.draft, "prerelease": pre, "tag_name": tag,
		"target_commitish": strings.Repeat("a", 40), "assets": assetsList,
	}
	writeJSONFixture(t, filepath.Join(releaseDir, "..", "release-view.json"), state)
}

func writeFakeToolingGitHub(t *testing.T, root, fixtureDir string) {
	t.Helper()
	if err := os.MkdirAll(fixtureDir, 0o755); err != nil {
		t.Fatal(err)
	}
	helperData, err := os.ReadFile(filepath.Join(repoRoot(t), "internal", "release", "assets", "archive-verification.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixtureDir, "archive-verification.sh"), helperData, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(root, "fake-bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	script := `#!/usr/bin/env bash
set -euo pipefail
if [[ "$1" == "release" ]]; then
  echo "unexpected incompatible gh release command: $*" >&2
  exit 1
fi
if [[ "$1" == "api" ]]; then
  shift
  jq_expr=""
  url=""
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --jq) jq_expr="$2"; shift 2 ;;
      --paginate|--slurp) shift ;;
      -H|--header) shift 2 ;;
      *) url="$1"; shift ;;
    esac
  done
  output() { if [[ -n "$jq_expr" ]]; then jq -r "$jq_expr"; else cat; fi; }
  if [[ "$url" =~ /contents/internal/release/assets/archive-verification\.sh\?ref=([0-9a-f]{40})$ ]]; then
    printf '%s\n' "$url" >> "$FIXTURE_DIR/calls.log"
    base64 -w0 "$FIXTURE_DIR/archive-verification.sh" | { if [[ -n "$jq_expr" ]]; then cat; else printf '{"content":"%s"}' "$(cat)"; fi; }
    exit 0
  fi
  if [[ "$url" =~ /contents/scripts/package-sonar-local\.sh\?ref=([0-9a-f]{40})$ ]]; then
    if [[ -f "$FIXTURE_DIR/source-contract" && "$(cat "$FIXTURE_DIR/source-contract")" == "standalone" ]]; then
      printf '{"type":"file","path":"scripts/package-sonar-local.sh"}\n'
      exit 0
    fi
    echo 'gh: Not Found (HTTP 404)' >&2
    exit 1
  fi
  if [[ "$url" =~ /git/ref/tags/(v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?)$ ]]; then
    tag_sha="$(printf 'a%.0s' {1..40})"
    if [[ -f "$FIXTURE_DIR/tag-ref-sha" ]]; then tag_sha="$(cat "$FIXTURE_DIR/tag-ref-sha")"; fi
    printf '{"ref":"refs/tags/%s","object":{"type":"commit","sha":"%s"}}\n' "${BASH_REMATCH[1]}" "$tag_sha" | output
    exit 0
  fi
  if [[ "$url" =~ /git/ref/heads/main$ ]]; then
    printf '{"ref":"refs/heads/main","object":{"type":"commit","sha":"%s"}}\n' "$(printf 'a%.0s' {1..40})" | output
    exit 0
  fi
  if [[ "$url" =~ /releases/tags/([^/?]+)$ ]]; then
    tag_name="${BASH_REMATCH[1]}"
    expected_tag="$(jq -r '.tag_name' "$FIXTURE_DIR/release-view.json")"
    if [[ "$tag_name" != "$expected_tag" ]]; then
      echo "unexpected release tag request ${tag_name}; fixture is ${expected_tag}" >&2
      exit 1
    fi
    cat "$FIXTURE_DIR/release-view.json"
    exit 0
  fi
  if [[ "$url" =~ /releases/assets/([0-9]+)$ ]]; then
    name="$(jq -r --argjson id "${BASH_REMATCH[1]}" '.assets[] | select(.id == $id) | .name // empty' "$FIXTURE_DIR/release-view.json")"
    [[ -n "$name" && -f "$FIXTURE_DIR/release/$name" ]] || { echo "missing release asset id ${BASH_REMATCH[1]}" >&2; exit 1; }
    cat "$FIXTURE_DIR/release/$name"
    exit 0
  fi
  if [[ "$url" =~ /actions/workflows/ci\.yml/runs ]]; then
    cat "$FIXTURE_DIR/workflow-runs.json"
  elif [[ "$url" =~ /actions/runs/([0-9]+)/artifacts ]]; then
    cat "$FIXTURE_DIR/artifacts-${BASH_REMATCH[1]}.json"
  elif [[ "$url" =~ /actions/runs/([0-9]+)/attempts/([0-9]+) ]]; then
    cat "$FIXTURE_DIR/attempt-${BASH_REMATCH[1]}-${BASH_REMATCH[2]}.json"
  elif [[ "$url" =~ /actions/runs/([0-9]+)$ ]]; then
    cat "$FIXTURE_DIR/run-${BASH_REMATCH[1]}.json"
  elif [[ "$url" =~ /actions/artifacts/([0-9]+)/zip ]]; then
    cat "$FIXTURE_DIR/artifact-${BASH_REMATCH[1]}.zip"
  else
    echo "unexpected api url $url" >&2
    exit 1
  fi
  exit 0
fi
echo "unexpected gh args: $*" >&2
exit 1
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func writeTrustedAttemptFixture(t *testing.T, fixtureDir string, runID int, attempt int, overrides map[string]any) {
	t.Helper()
	attemptFixture := map[string]any{
		"id": runID, "run_attempt": attempt,
		"path": ".github/workflows/ci.yml", "event": "push", "head_branch": "main",
		"status": "completed", "conclusion": "success",
		"repository":      map[string]any{"full_name": "acme/widgets"},
		"head_repository": map[string]any{"full_name": "acme/widgets"},
		"head_sha":        strings.Repeat("a", 40),
		"run_started_at":  "2026-12-28T10:00:00Z",
		"pull_requests":   []any{},
	}
	for key, value := range overrides {
		attemptFixture[key] = value
	}
	writeJSONFixture(t, filepath.Join(fixtureDir, "attempt-"+itoa(runID)+"-"+itoa(attempt)+".json"), attemptFixture)
}

func itoa(value int) string {
	data, _ := json.Marshal(value)
	return string(data)
}

func TestReusableReportSourceRunIdentityStepBehavior(t *testing.T) {
	t.Parallel()
	workflow := readContractFile(t, repoRoot(t), ".github/workflows/reusable-report.yml")
	script := extractWorkflowStepScript(t, workflow, "Resolve source run identity")
	run := func(t *testing.T, env map[string]string, runMetadata string) (map[string]string, string, error) {
		dir := t.TempDir()
		bin := filepath.Join(dir, "bin")
		if err := os.MkdirAll(bin, 0o755); err != nil {
			t.Fatal(err)
		}
		callLog := filepath.Join(dir, "gh.log")
		fakeGh := `#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >> "$CALL_LOG"
printf '%s\n' '` + runMetadata + `'
`
		if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(fakeGh), 0o755); err != nil {
			t.Fatal(err)
		}
		base := map[string]string{
			"GH_TOKEN":          "token",
			"GITHUB_REPOSITORY": "acme/widgets",
			"INPUT_RUN_ID":      "",
			"INPUT_RUN_ATTEMPT": "",
			"WF_RUN_ID":         "",
			"WF_RUN_ATTEMPT":    "",
			"CALL_LOG":          callLog,
			"PATH":              bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		}
		for key, value := range env {
			base[key] = value
		}
		outputs, output, err := runWorkflowStep(t, script, dir, base)
		calls, _ := os.ReadFile(callLog)
		return outputs, output + string(calls), err
	}

	outputs, output, err := run(t, map[string]string{"INPUT_RUN_ID": "900"}, `{"id":900,"run_attempt":3}`)
	if err != nil {
		t.Fatalf("manual replay attempt resolution failed: %v\n%s", err, output)
	}
	if outputs["run_id"] != "900" || outputs["run_attempt"] != "3" || outputs["from_workflow_run"] != "false" {
		t.Fatalf("manual replay outputs = %v", outputs)
	}
	if !strings.Contains(output, "repos/acme/widgets/actions/runs/900") {
		t.Fatalf("manual replay did not resolve latest attempt from API: %s", output)
	}

	outputs, output, err = run(t, map[string]string{"WF_RUN_ID": "800", "WF_RUN_ATTEMPT": "2"}, `{}`)
	if err != nil || outputs["run_attempt"] != "2" || outputs["from_workflow_run"] != "true" {
		t.Fatalf("workflow_run identity failed: %v %v\n%s", err, outputs, output)
	}
	if strings.Contains(output, "actions/runs") {
		t.Fatalf("workflow_run attempt should not query run API: %s", output)
	}

	if _, output, err := run(t, map[string]string{"INPUT_RUN_ID": "900"}, `{"id":901,"run_attempt":3}`); err == nil {
		t.Fatalf("mismatched run metadata should fail:\n%s", output)
	}
	if _, output, err := run(t, map[string]string{"INPUT_RUN_ID": "900"}, `{"id":900,"run_attempt":0}`); err == nil {
		t.Fatalf("invalid resolved attempt should fail:\n%s", output)
	}
	if _, output, err := run(t, map[string]string{"GH_TOKEN": "", "INPUT_RUN_ID": "900"}, `{"id":900,"run_attempt":3}`); err == nil {
		t.Fatalf("manual replay without token context should fail:\n%s", output)
	}

	raw := readContractFile(t, repoRoot(t), ".github/workflows/reusable-report.yml")
	requireText(t, "reusable-report.yml", raw,
		"SOURCE_RUN_ATTEMPT: ${{ steps.source-run.outputs.run_attempt }}",
		"RUN_ATTEMPT: ${{ steps.source-run.outputs.run_attempt }}",
	)
}

func TestReusableReportToolingStepBehavior(t *testing.T) {
	t.Parallel()
	workflow := readContractFile(t, repoRoot(t), ".github/workflows/reusable-report.yml")
	script := extractWorkflowStepScript(t, workflow, "Resolve config artifact and install verified tooling")

	releaseEnv := func(root, fixtureDir string, env map[string]string) map[string]string {
		base := map[string]string{
			"GITHUB_REPOSITORY":               "acme/widgets",
			"MODE":                            "release",
			"VERSION":                         "v9.9.9",
			"TRUSTED_BRANCH":                  "main",
			"SOURCE_RUN_ID":                   "77",
			"SOURCE_RUN_ATTEMPT":              "",
			"WORKFLOW_REPOSITORY":             "peterjokumsen/ci-reporting",
			"JOB_WORKFLOW_REF":                "peterjokumsen/ci-reporting/.github/workflows/reusable-report.yml@refs/tags/v9.9.9",
			"JOB_WORKFLOW_SHA":                strings.Repeat("a", 40),
			"CONFIG_ARTIFACT_NAME":            "",
			"PRE_RELEASE_TOOLING_RUN_ID":      "",
			"PRE_RELEASE_TOOLING_RUN_ATTEMPT": "",
			"FIXTURE_DIR":                     fixtureDir,
			"PATH":                            filepath.Join(root, "fake-bin") + string(os.PathListSeparator) + os.Getenv("PATH"),
		}
		for key, value := range env {
			base[key] = value
		}
		return base
	}

	runRelease := func(t *testing.T, options releaseFixtureOptions, env map[string]string) (map[string]string, string, string, error) {
		root := t.TempDir()
		fixtureDir := filepath.Join(root, "fixture")
		createReleaseFixture(t, filepath.Join(fixtureDir, "release"), options)
		writeFakeToolingGitHub(t, root, fixtureDir)
		outputs, output, err := runWorkflowStep(t, script, root, releaseEnv(root, fixtureDir, env))
		return outputs, output, root, err
	}

	outputs, output, workspace, err := runRelease(t, releaseFixtureOptions{tag: "v9.9.9"}, nil)
	if err != nil {
		t.Fatalf("release install failed: %v\n%s", err, output)
	}
	if outputs["tooling_source"] != "release" || outputs["ci_report_version"] != "v9.9.9" {
		t.Fatalf("release outputs = %v", outputs)
	}
	for _, relative := range []string{"dist/tooling/cli/ci-report", "dist/tooling/viewer/index.html", "dist/tooling/viewer/version.json"} {
		if _, err := os.Stat(filepath.Join(workspace, filepath.FromSlash(relative))); err != nil {
			t.Errorf("missing extracted tooling %s: %v", relative, err)
		}
	}

	calls, err := os.ReadFile(filepath.Join(workspace, "fixture", "calls.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(calls), "?ref="+strings.Repeat("a", 40)) {
		t.Fatalf("helper was not fetched at executing workflow commit: %s", calls)
	}

	for name, mutate := range map[string]func(*testing.T, string, map[string]string){
		"missing workflow sha": func(t *testing.T, dir string, env map[string]string) { env["JOB_WORKFLOW_SHA"] = "" },
		"invalid workflow sha": func(t *testing.T, dir string, env map[string]string) { env["JOB_WORKFLOW_SHA"] = "not-a-sha" },
		"moved workflow ref": func(t *testing.T, dir string, env map[string]string) {
			if err := os.WriteFile(filepath.Join(dir, "tag-ref-sha"), []byte(strings.Repeat("b", 40)), 0o644); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run("helper binding "+name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			fixtureDir := filepath.Join(root, "fixture")
			createReleaseFixture(t, filepath.Join(fixtureDir, "release"), releaseFixtureOptions{tag: "v9.9.9"})
			writeFakeToolingGitHub(t, root, fixtureDir)
			env := releaseEnv(root, fixtureDir, nil)
			mutate(t, fixtureDir, env)
			if _, output, err := runWorkflowStep(t, script, root, env); err == nil {
				t.Fatalf("expected helper binding failure:\n%s", output)
			}
		})
	}
	for name, testCase := range map[string]struct {
		options releaseFixtureOptions
		env     map[string]string
	}{
		"draft release":              {options: releaseFixtureOptions{tag: "v9.9.9", draft: true}},
		"corrupt checksum":           {options: releaseFixtureOptions{tag: "v9.9.9", corruptChecksum: true}},
		"cli version mismatch":       {options: releaseFixtureOptions{tag: "v9.9.9", cliVersion: "v9.9.8"}},
		"viewer version mismatch":    {options: releaseFixtureOptions{tag: "v9.9.9", viewerVersion: "v9.9.8"}},
		"viewer schema mismatch":     {options: releaseFixtureOptions{tag: "v9.9.9", viewerSchemaVersion: 2}},
		"unsupported mode":           {env: map[string]string{"MODE": "other"}},
		"missing version in release": {env: map[string]string{"VERSION": ""}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if options := testCase.options; options.tag == "" {
				options.tag = "v9.9.9"
			}
			if _, output, _, err := runRelease(t, testCase.options, testCase.env); err == nil {
				t.Fatalf("expected tooling install failure:\n%s", output)
			}
		})
	}

	t.Run("config artifact exact attempt", func(t *testing.T) {
		root := t.TempDir()
		fixtureDir := filepath.Join(root, "fixture")
		createReleaseFixture(t, filepath.Join(fixtureDir, "release"), releaseFixtureOptions{tag: "v9.9.9"})
		writeFakeToolingGitHub(t, root, fixtureDir)
		writeJSONFixture(t, filepath.Join(fixtureDir, "run-77.json"), map[string]any{"id": 77, "run_attempt": 2})
		writeJSONFixture(t, filepath.Join(fixtureDir, "attempt-77-1.json"), map[string]any{"id": 77, "run_attempt": 1, "run_started_at": "2026-12-28T09:00:00Z"})
		writeJSONFixture(t, filepath.Join(fixtureDir, "attempt-77-2.json"), map[string]any{"id": 77, "run_attempt": 2, "run_started_at": "2026-12-28T10:00:00Z"})
		writeJSONFixture(t, filepath.Join(fixtureDir, "artifacts-77.json"), []any{map[string]any{
			"total_count": 3, "artifacts": []any{
				map[string]any{"id": 31, "name": "report-config", "expired": false, "created_at": "2026-12-28T09:30:00Z"},
				map[string]any{"id": 32, "name": "report-config", "expired": false, "created_at": "2026-12-28T10:30:00Z"},
				map[string]any{"id": 33, "name": "report-config", "expired": true, "created_at": "2026-12-28T09:40:00Z"},
			},
		}})
		writeZipFixture(t, filepath.Join(fixtureDir, "artifact-31.zip"), []zipFixtureEntry{{name: "report-config.json", content: `{"gate":{"requiredJobs":["build"]}}`}})
		writeZipFixture(t, filepath.Join(fixtureDir, "artifact-32.zip"), []zipFixtureEntry{{name: "report-config.json", content: `{"gate":{"requiredJobs":["wrong"]}}`}})
		outputs, output, err := runWorkflowStep(t, script, root, releaseEnv(root, fixtureDir, map[string]string{
			"CONFIG_ARTIFACT_NAME": "report-config", "SOURCE_RUN_ATTEMPT": "1",
		}))
		if err != nil {
			t.Fatalf("config artifact resolution failed: %v\n%s", err, output)
		}
		if outputs["tooling_source"] != "release" {
			t.Fatalf("outputs = %v", outputs)
		}
		raw, err := os.ReadFile(filepath.Join(root, "dist", "report-config.json"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"build"`) || strings.Contains(string(raw), `"wrong"`) {
			t.Fatalf("selected wrong config artifact: %s", raw)
		}
	})

	t.Run("config artifact rejected cases", func(t *testing.T) {
		cases := []struct {
			name    string
			prepare func(string, *[]any)
		}{
			{"missing", func(dir string, artifacts *[]any) {
				*artifacts = []any{}
			}},
			{"expired", func(dir string, artifacts *[]any) {
				*artifacts = []any{map[string]any{"id": 31, "name": "report-config", "expired": true, "created_at": "2026-12-28T09:30:00Z"}}
			}},
			{"ambiguous", func(dir string, artifacts *[]any) {
				*artifacts = []any{
					map[string]any{"id": 31, "name": "report-config", "expired": false, "created_at": "2026-12-28T09:30:00Z"},
					map[string]any{"id": 32, "name": "report-config", "expired": false, "created_at": "2026-12-28T09:35:00Z"},
				}
			}},
			{"unsafe zip path", func(dir string, artifacts *[]any) {
				writeZipFixture(t, filepath.Join(dir, "artifact-31.zip"), []zipFixtureEntry{{name: "../report-config.json", content: `{}`}})
			}},
			{"symlink in zip", func(dir string, artifacts *[]any) {
				writeZipFixture(t, filepath.Join(dir, "artifact-31.zip"), []zipFixtureEntry{{name: "report-config.json", content: "/etc/hostname", mode: os.ModeSymlink | 0o777}})
			}},
			{"multiple json files", func(dir string, artifacts *[]any) {
				writeZipFixture(t, filepath.Join(dir, "artifact-31.zip"), []zipFixtureEntry{{name: "report-config.json", content: `{}`}, {name: "extra.json", content: `{}`}})
			}},
			{"non-object json", func(dir string, artifacts *[]any) {
				writeZipFixture(t, filepath.Join(dir, "artifact-31.zip"), []zipFixtureEntry{{name: "report-config.json", content: `[]`}})
			}},
		}
		for _, testCase := range cases {
			t.Run(testCase.name, func(t *testing.T) {
				t.Parallel()
				root := t.TempDir()
				fixtureDir := filepath.Join(root, "fixture")
				createReleaseFixture(t, filepath.Join(fixtureDir, "release"), releaseFixtureOptions{tag: "v9.9.9"})
				writeFakeToolingGitHub(t, root, fixtureDir)
				writeJSONFixture(t, filepath.Join(fixtureDir, "run-77.json"), map[string]any{"id": 77, "run_attempt": 1})
				writeJSONFixture(t, filepath.Join(fixtureDir, "attempt-77-1.json"), map[string]any{"id": 77, "run_attempt": 1, "run_started_at": "2026-12-28T09:00:00Z"})
				artifacts := []any{map[string]any{"id": 31, "name": "report-config", "expired": false, "created_at": "2026-12-28T09:30:00Z"}}
				testCase.prepare(fixtureDir, &artifacts)
				writeJSONFixture(t, filepath.Join(fixtureDir, "artifacts-77.json"), []any{map[string]any{"total_count": len(artifacts), "artifacts": artifacts}})
				if _, err := os.Stat(filepath.Join(fixtureDir, "artifact-31.zip")); err != nil {
					writeZipFixture(t, filepath.Join(fixtureDir, "artifact-31.zip"), []zipFixtureEntry{{name: "report-config.json", content: `{}`}})
				}
				if _, output, err := runWorkflowStep(t, script, root, releaseEnv(root, fixtureDir, map[string]string{"CONFIG_ARTIFACT_NAME": "report-config"})); err == nil {
					t.Fatalf("expected config artifact failure:\n%s", output)
				}
			})
		}
	})

	runCandidate := func(t *testing.T, overrides map[string]any, extraEnv map[string]string) (map[string]string, string, string, error) {
		root := t.TempDir()
		fixtureDir := filepath.Join(root, "fixture")
		writeFakeToolingGitHub(t, root, fixtureDir)
		writeJSONFixture(t, filepath.Join(fixtureDir, "run-555.json"), map[string]any{"id": 555, "run_attempt": 2})
		writeTrustedAttemptFixture(t, fixtureDir, 555, 2, overrides)
		writeJSONFixture(t, filepath.Join(fixtureDir, "artifacts-555.json"), []any{map[string]any{
			"total_count": 2, "artifacts": []any{
				map[string]any{"id": 21, "name": "candidate-tools", "expired": false, "created_at": "2026-12-28T10:00:30Z"},
				map[string]any{"id": 22, "name": "candidate-viewer", "expired": false, "created_at": "2026-12-28T10:00:30Z"},
			},
		}})
		cli := "#!/usr/bin/env bash\nset -euo pipefail\nif [[ \"${1:-}\" == \"version\" ]]; then echo \"ci-report v0.1.0\"; exit 0; fi\nexit 1\n"
		writeZipFixture(t, filepath.Join(fixtureDir, "artifact-21.zip"), []zipFixtureEntry{{name: "ci-report", content: cli, mode: 0o755}})
		writeZipFixture(t, filepath.Join(fixtureDir, "artifact-22.zip"), []zipFixtureEntry{{name: "index.html", content: "<html></html>"}})
		env := releaseEnv(root, fixtureDir, map[string]string{
			"MODE": "candidate", "VERSION": "", "PRE_RELEASE_TOOLING_RUN_ID": "555", "PRE_RELEASE_TOOLING_RUN_ATTEMPT": "",
			"JOB_WORKFLOW_REF": "peterjokumsen/ci-reporting/.github/workflows/reusable-report.yml@refs/heads/main",
			"JOB_WORKFLOW_SHA": strings.Repeat("a", 40),
		})
		for key, value := range extraEnv {
			env[key] = value
		}
		outputs, output, err := runWorkflowStep(t, script, root, env)
		return outputs, output, root, err
	}

	outputs, output, workspace, err = runCandidate(t, nil, nil)
	if err != nil {
		t.Fatalf("candidate install failed: %v\n%s", err, output)
	}
	if outputs["tooling_source"] != "pre-release-candidate" || outputs["ci_report_version"] != "" {
		t.Fatalf("candidate outputs = %v", outputs)
	}
	if _, err := os.Stat(filepath.Join(workspace, "dist/tooling/cli/ci-report")); err != nil {
		t.Fatalf("candidate CLI missing: %v", err)
	}

	for name, overrides := range map[string]map[string]any{
		"pull request event":   {"event": "pull_request", "pull_requests": []any{map[string]any{"number": 12}}},
		"wrong branch":         {"head_branch": "feature"},
		"failed conclusion":    {"conclusion": "failure"},
		"incomplete status":    {"status": "in_progress"},
		"untrusted workflow":   {"path": ".github/workflows/untrusted.yml"},
		"wrong repository":     {"repository": map[string]any{"full_name": "other/repo"}},
		"fork head repository": {"head_repository": map[string]any{"full_name": "fork/widgets", "fork": true}},
		"invalid head sha":     {"head_sha": "bad"},
		"has pull requests":    {"pull_requests": []any{map[string]any{"number": 1}}},
	} {
		t.Run("candidate provenance "+name, func(t *testing.T) {
			t.Parallel()
			if _, output, _, err := runCandidate(t, overrides, nil); err == nil {
				t.Fatalf("expected candidate provenance failure:\n%s", output)
			}
		})
	}

	t.Run("candidate auto resolves latest trusted run", func(t *testing.T) {
		root := t.TempDir()
		fixtureDir := filepath.Join(root, "fixture")
		writeFakeToolingGitHub(t, root, fixtureDir)
		writeJSONFixture(t, filepath.Join(fixtureDir, "workflow-runs.json"), map[string]any{"workflow_runs": []any{map[string]any{"id": 555}}})
		writeJSONFixture(t, filepath.Join(fixtureDir, "run-555.json"), map[string]any{"id": 555, "run_attempt": 2})
		writeTrustedAttemptFixture(t, fixtureDir, 555, 2, nil)
		writeJSONFixture(t, filepath.Join(fixtureDir, "artifacts-555.json"), []any{map[string]any{
			"total_count": 2, "artifacts": []any{
				map[string]any{"id": 21, "name": "candidate-tools", "expired": false, "created_at": "2026-12-28T10:00:30Z"},
				map[string]any{"id": 22, "name": "candidate-viewer", "expired": false, "created_at": "2026-12-28T10:00:30Z"},
			},
		}})
		cli := "#!/usr/bin/env bash\nif [[ \"${1:-}\" == \"version\" ]]; then echo \"ci-report v0.1.0\"; exit 0; fi\nexit 1\n"
		writeZipFixture(t, filepath.Join(fixtureDir, "artifact-21.zip"), []zipFixtureEntry{{name: "ci-report", content: cli, mode: 0o755}})
		writeZipFixture(t, filepath.Join(fixtureDir, "artifact-22.zip"), []zipFixtureEntry{{name: "index.html", content: "<html></html>"}})
		env := releaseEnv(root, fixtureDir, map[string]string{
			"MODE": "candidate", "VERSION": "", "PRE_RELEASE_TOOLING_RUN_ID": "auto", "PRE_RELEASE_TOOLING_RUN_ATTEMPT": "",
			"JOB_WORKFLOW_REF": "peterjokumsen/ci-reporting/.github/workflows/reusable-report.yml@refs/heads/main",
			"JOB_WORKFLOW_SHA": strings.Repeat("a", 40),
		})
		outputs, output, err := runWorkflowStep(t, script, root, env)
		if err != nil || outputs["tooling_source"] != "pre-release-candidate" {
			t.Fatalf("auto candidate install failed: %v %v\n%s", err, outputs, output)
		}
	})
}

func TestReusableReportVisualAndRestoreStepBehavior(t *testing.T) {
	t.Parallel()
	workflow := readContractFile(t, repoRoot(t), ".github/workflows/reusable-report.yml")
	visualScript := extractWorkflowStepScript(t, workflow, "Optional baseline selection, comparison and visual metadata")
	restoreScript := extractWorkflowStepScript(t, workflow, "Validate optional site snapshot restore scope")
	validateSnapshotScript := extractWorkflowStepScript(t, workflow, "Validate restored site snapshot")

	runVisualStep := func(t *testing.T, config string, baselineFails bool) (map[string]string, string, string, error) {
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
		if err := os.WriteFile(filepath.Join(dir, "evidence", "expected.json"), []byte(`{"expected":[{"platform":"web","app":"alpha","device":"desktop","state":"ready"}]}`), 0o644); err != nil {
			t.Fatal(err)
		}
		callsLog := filepath.Join(dir, "cli-calls.log")
		fakeCLI := `#!/usr/bin/env bash
set -euo pipefail
if [[ "${2:-}" == "--help" ]]; then
  case "${1:-}" in
    baseline) printf '%s\n' "Usage of baseline:" "  -current string" "  -expected-coverage string" "  -source-created-at string" "  -source-run-id int" ;;
    compare) printf '%s\n' "Usage of compare:" "  -baseline-projects string" "  -baseline-selection string" "  -expected-coverage string" ;;
    visual) printf '%s\n' "Usage of visual:" "  -expected-coverage string" "  -scope string" ;;
  esac
  exit 0
fi
printf '%s\n' "$*" >> "$CLI_CALLS_LOG"
cmd="$1"; shift
case "$cmd" in
  baseline)
    while [[ $# -gt 0 ]]; do
      if [[ "$1" == "--output" ]]; then out="$2"; shift 2; else shift; fi
    done
    if [[ "${BASELINE_FAILS:-}" == "true" ]]; then exit 1; fi
    printf '{"status":"available","label":"ci.yml run #400","reason":"available","projects":[{"app":"alpha","status":"available"},{"app":"beta","status":"awaiting-baseline","reason":"no-prior-baseline"}]}\n' > "$out"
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
			"SOURCE_RUN_ID":     "500",
			"SOURCE_CREATED_AT": "2026-12-28T10:00:00Z",
			"TRUSTED_BRANCH":    "main",
			"CLI_CALLS_LOG":     callsLog,
		}
		if baselineFails {
			env["BASELINE_FAILS"] = "true"
		}
		outputs, output, err := runWorkflowStep(t, visualScript, dir, env)
		calls, _ := os.ReadFile(callsLog)
		return outputs, string(calls), output, err
	}

	config := `{"visual":{"artifactName":"shots","workflows":["ci.yml"],"screenshotsPath":"shots","expectedCoveragePath":"expected.json","job":"e2e","branch":"main"}}`
	outputs, calls, output, err := runVisualStep(t, config, false)
	if err != nil {
		t.Fatalf("visual step failed: %v\n%s", err, output)
	}
	if outputs["visual_status"] != "compared" || outputs["baseline_status"] != "available" || outputs["screenshots_path"] != "shots" {
		t.Fatalf("visual outputs = %v", outputs)
	}
	for _, want := range []string{
		"baseline", "--branch main", "--exclude-run-id 500", "--current evidence/shots",
		"--source-run-id 500", "--source-created-at 2026-12-28T10:00:00Z",
		"--expected-coverage evidence/expected.json", "compare", "--baseline-selection evidence/baseline.json",
		"--baseline-projects alpha", "--expected-coverage evidence/expected.json", "visual", "--capture-job e2e",
		"--compare-result success", "--scope full",
	} {
		if !strings.Contains(calls, want) {
			t.Fatalf("visual CLI calls missing %q: %s", want, calls)
		}
	}

	outputs, _, output, err = runVisualStep(t, config, true)
	if err != nil || outputs["visual_enabled"] != "true" || outputs["baseline_status"] != "unavailable" {
		t.Fatalf("baseline failure outputs = %v err=%v\n%s", outputs, err, output)
	}

	outputs, calls, output, err = runVisualStep(t, "", false)
	if err != nil || outputs["visual_enabled"] != "false" || outputs["visual_status"] != "not-applicable" || calls != "" {
		t.Fatalf("no-visual outputs = %v calls=%q err=%v\n%s", outputs, calls, err, output)
	}

	untrustedBranchConfig := `{"visual":{"artifactName":"shots","workflows":["ci.yml"],"screenshotsPath":"shots","branch":"feature"}}`
	if _, _, output, err := runVisualStep(t, untrustedBranchConfig, false); err == nil {
		t.Fatalf("visual branch mismatch should fail:\n%s", output)
	}

	runRestore := func(t *testing.T, env map[string]string) (map[string]string, string, string, error) {
		dir := t.TempDir()
		cli := filepath.Join(dir, "dist", "tooling", "cli", "ci-report")
		if err := os.MkdirAll(filepath.Dir(cli), 0o755); err != nil {
			t.Fatal(err)
		}
		fakeCLI := `#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >> "$CLI_CALLS_LOG"
cmd="$1"; shift
if [[ "$cmd" != "snapshot" ]]; then exit 2; fi
mode="${FAKE_SNAPSHOT_MODE:-valid}"
if [[ "$mode" == "fail" ]]; then
  echo "snapshot provenance validation failed" >&2
  exit 1
fi
out=""
run_id="123"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --output) out="$2"; shift 2 ;;
    --run-id) run_id="$2"; shift 2 ;;
    *) shift ;;
  esac
done
if [[ "$mode" == "wrong-run" ]]; then run_id="999"; fi
if [[ -z "$out" ]]; then exit 2; fi
if [[ "$mode" == "invalid" ]]; then
  printf '{"status":"found","reason":"trusted-snapshot-found","runId":123}\n' > "$out"
  exit 0
fi
sha="aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
cat > "$out" <<JSON
{"status":"found","reason":"trusted-snapshot-found","runId":$run_id,"attempt":2,"headSha":"$sha","artifactId":456,"artifactName":"snapshot","createdAt":"2026-12-29T10:05:00Z","workflowPath":".github/workflows/report.yml","branch":"main","publicationJob":"report-minimal / report","publicationJobId":700,"publicationStartedAt":"2026-12-29T10:02:00Z","publicationCompletedAt":"2026-12-29T10:06:00Z"}
JSON
`
		if err := os.WriteFile(cli, []byte(fakeCLI), 0o755); err != nil {
			t.Fatal(err)
		}
		callsLog := filepath.Join(dir, "cli-calls.log")
		base := map[string]string{
			"GITHUB_REPOSITORY":           "acme/widgets",
			"CURRENT_WORKFLOW_RUN_ID":     "999",
			"EXISTING_SITE_ARTIFACT_NAME": "",
			"EXISTING_SITE_RUN_ID":        "",
			"DISCOVER_EXISTING_SITE":      "false",
			"KIND":                        "nightly",
			"SOURCE_EVENT":                "push",
			"TRUSTED_BRANCH":              "main",
			"CALLER_WORKFLOW_REF":         "acme/widgets/.github/workflows/report.yml@refs/heads/main",
			"FAKE_SNAPSHOT_MODE":          "valid",
			"CLI_CALLS_LOG":               callsLog,
		}
		for key, value := range env {
			base[key] = value
		}
		if base["DISCOVER_EXISTING_SITE"] == "true" && base["DISCOVERED_SITE_STATUS"] == "found" && base["MISSING_DISCOVERY"] != "true" {
			if err := os.MkdirAll(filepath.Join(dir, "dist"), 0o755); err != nil {
				t.Fatal(err)
			}
			discovery := `{"status":"found","reason":"trusted-snapshot-found","runId":123,"attempt":2,"headSha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","artifactId":456,"artifactName":"snapshot","createdAt":"2026-12-29T10:05:00Z","workflowPath":".github/workflows/report.yml","branch":"main","publicationJob":"report-minimal / report","publicationJobId":700,"publicationStartedAt":"2026-12-29T10:02:00Z","publicationCompletedAt":"2026-12-29T10:06:00Z"}`
			if err := os.WriteFile(filepath.Join(dir, "dist", "snapshot-discovery.json"), []byte(discovery), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		outputs, output, err := runWorkflowStep(t, restoreScript, dir, base)
		calls, _ := os.ReadFile(callsLog)
		return outputs, string(calls), output, err
	}

	outputs, calls, output, err = runRestore(t, map[string]string{})
	if err != nil || outputs["restore_site"] != "false" || calls != "" {
		t.Fatalf("default restore = %v calls=%q err=%v\n%s", outputs, calls, err, output)
	}
	outputs, calls, output, err = runRestore(t, map[string]string{
		"EXISTING_SITE_ARTIFACT_NAME": "snapshot", "EXISTING_SITE_RUN_ID": "123",
	})
	if err != nil || outputs["restore_site"] != "true" || outputs["effective_existing_site_run_id"] != "123" ||
		outputs["snapshot_artifact_id"] != "456" || outputs["snapshot_attempt"] != "2" ||
		outputs["snapshot_head_sha"] != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("trusted restore = %v err=%v\n%s", outputs, err, output)
	}
	for _, want := range []string{
		"snapshot", "--repository acme/widgets", "--current-run-id 999", "--artifact-name snapshot",
		"--workflow-path .github/workflows/report.yml", "--branch main", "--publication-job report",
		"--run-id 123", "--output dist/snapshot-restore.json",
	} {
		if !strings.Contains(calls, want) {
			t.Fatalf("explicit restore CLI call missing %q: %s", want, calls)
		}
	}
	discoveredEnv := map[string]string{
		"DISCOVER_EXISTING_SITE":      "true",
		"EXISTING_SITE_ARTIFACT_NAME": "snapshot",
		"DISCOVERED_SITE_STATUS":      "found",
		"DISCOVERED_SITE_RUN_ID":      "123",
		"DISCOVERED_SITE_HEAD_SHA":    "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"DISCOVERED_SITE_REASON":      "trusted-snapshot-found",
	}
	outputs, calls, output, err = runRestore(t, discoveredEnv)
	if err != nil || outputs["restore_site"] != "true" || outputs["snapshot_artifact_id"] != "456" {
		t.Fatalf("discovered restore = %v err=%v\n%s", outputs, err, output)
	}
	if !strings.Contains(calls, "--verify-selection dist/snapshot-discovery.json") || strings.Contains(calls, "--run-id") {
		t.Fatalf("discovered restore must verify exact selection: %s", calls)
	}
	for name, env := range map[string]map[string]string{
		"pr report":                {"EXISTING_SITE_ARTIFACT_NAME": "snapshot", "EXISTING_SITE_RUN_ID": "123", "KIND": "pr"},
		"pr source":                {"EXISTING_SITE_ARTIFACT_NAME": "snapshot", "EXISTING_SITE_RUN_ID": "123", "SOURCE_EVENT": "pull_request"},
		"invalid caller ref":       {"EXISTING_SITE_ARTIFACT_NAME": "snapshot", "EXISTING_SITE_RUN_ID": "123", "CALLER_WORKFLOW_REF": "main"},
		"missing current run":      {"EXISTING_SITE_ARTIFACT_NAME": "snapshot", "EXISTING_SITE_RUN_ID": "123", "CURRENT_WORKFLOW_RUN_ID": ""},
		"untrusted snapshot":       {"EXISTING_SITE_ARTIFACT_NAME": "snapshot", "EXISTING_SITE_RUN_ID": "123", "FAKE_SNAPSHOT_MODE": "fail"},
		"invalid selection":        {"EXISTING_SITE_ARTIFACT_NAME": "snapshot", "EXISTING_SITE_RUN_ID": "123", "FAKE_SNAPSHOT_MODE": "invalid"},
		"wrong run":                {"EXISTING_SITE_ARTIFACT_NAME": "snapshot", "EXISTING_SITE_RUN_ID": "123", "FAKE_SNAPSHOT_MODE": "wrong-run"},
		"missing discovery file":   {"DISCOVER_EXISTING_SITE": "true", "EXISTING_SITE_ARTIFACT_NAME": "snapshot", "DISCOVERED_SITE_STATUS": "found", "DISCOVERED_SITE_RUN_ID": "123", "MISSING_DISCOVERY": "true"},
		"invalid discovery status": {"DISCOVER_EXISTING_SITE": "true", "EXISTING_SITE_ARTIFACT_NAME": "snapshot", "DISCOVERED_SITE_STATUS": "unexpected"},
		"invalid discovered run":   {"DISCOVER_EXISTING_SITE": "true", "EXISTING_SITE_ARTIFACT_NAME": "snapshot", "DISCOVERED_SITE_STATUS": "found", "DISCOVERED_SITE_RUN_ID": "bad"},
		"invalid discovered head":  {"DISCOVER_EXISTING_SITE": "true", "EXISTING_SITE_ARTIFACT_NAME": "snapshot", "DISCOVERED_SITE_STATUS": "found", "DISCOVERED_SITE_RUN_ID": "123", "DISCOVERED_SITE_HEAD_SHA": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, _, output, err := runRestore(t, env); err == nil {
				t.Fatalf("expected restore failure:\n%s", output)
			}
		})
	}
	outputs, calls, output, err = runRestore(t, map[string]string{
		"DISCOVER_EXISTING_SITE": "true", "EXISTING_SITE_ARTIFACT_NAME": "snapshot",
		"DISCOVERED_SITE_STATUS": "none", "DISCOVERED_SITE_REASON": "expired-snapshot",
	})
	if err != nil || outputs["restore_site"] != "false" || outputs["snapshot_unavailable_reason"] != "expired-snapshot" || calls != "" {
		t.Fatalf("expired discovery = %v calls=%q err=%v\n%s", outputs, calls, err, output)
	}
	outputs, calls, output, err = runRestore(t, map[string]string{
		"DISCOVER_EXISTING_SITE": "true", "EXISTING_SITE_ARTIFACT_NAME": "snapshot",
		"DISCOVERED_SITE_STATUS": "none", "DISCOVERED_SITE_REASON": "no-snapshot",
	})
	if err != nil || outputs["restore_site"] != "false" || outputs["snapshot_unavailable_reason"] != "" || calls != "" {
		t.Fatalf("empty discovery = %v calls=%q err=%v\n%s", outputs, calls, err, output)
	}

	runValidateSnapshot := func(t *testing.T, setup func(string), sourceRun string) (string, error) {
		dir := t.TempDir()
		bin := filepath.Join(dir, "bin")
		if err := os.MkdirAll(bin, 0o755); err != nil {
			t.Fatal(err)
		}
		fakeGh := `#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' '` + sourceRun + `'
`
		if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(fakeGh), 0o755); err != nil {
			t.Fatal(err)
		}
		site := filepath.Join(dir, "dist", "existing-site")
		if err := os.MkdirAll(filepath.Join(site, "nightly"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(site, "index.html"), []byte("site"), 0o644); err != nil {
			t.Fatal(err)
		}
		writeJSONFixture(t, filepath.Join(site, "nightly", "meta.json"), map[string]any{
			"kind": "nightly", "runUrl": "https://github.com/acme/widgets/actions/runs/700",
		})
		if setup != nil {
			setup(site)
		}
		_, output, err := runWorkflowStep(t, validateSnapshotScript, dir, map[string]string{
			"GITHUB_REPOSITORY": "acme/widgets",
			"TRUSTED_BRANCH":    "main",
			"PATH":              bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		})
		return output, err
	}
	validSourceRun := `{"repository":{"full_name":"acme/widgets"},"head_repository":{"full_name":"acme/widgets"},"head_branch":"main","status":"completed","conclusion":"success","event":"push"}`
	if output, err := runValidateSnapshot(t, nil, validSourceRun); err != nil {
		t.Fatalf("valid snapshot rejected: %v\n%s", err, output)
	}
	for name, testCase := range map[string]struct {
		setup     func(string)
		sourceRun string
	}{
		"missing index": {setup: func(site string) { os.Remove(filepath.Join(site, "index.html")) }, sourceRun: validSourceRun},
		"pr content":    {setup: func(site string) { os.MkdirAll(filepath.Join(site, "pr"), 0o755) }, sourceRun: validSourceRun},
		"symlink":       {setup: func(site string) { os.Symlink("/etc/hostname", filepath.Join(site, "link")) }, sourceRun: validSourceRun},
		"not nightly meta": {setup: func(site string) {
			writeJSONFixture(t, filepath.Join(site, "nightly", "meta.json"), map[string]any{"kind": "pr", "runUrl": "https://github.com/acme/widgets/actions/runs/700"})
		}, sourceRun: validSourceRun},
		"invalid source url": {setup: func(site string) {
			writeJSONFixture(t, filepath.Join(site, "nightly", "meta.json"), map[string]any{"kind": "nightly", "runUrl": "https://evil.example/actions/runs/700"})
		}, sourceRun: validSourceRun},
		"pr source run":           {sourceRun: `{"repository":{"full_name":"acme/widgets"},"head_repository":{"full_name":"acme/widgets"},"head_branch":"main","status":"completed","conclusion":"success","event":"pull_request"}`},
		"failed source run":       {sourceRun: `{"repository":{"full_name":"acme/widgets"},"head_repository":{"full_name":"acme/widgets"},"head_branch":"main","status":"completed","conclusion":"failure","event":"push"}`},
		"wrong source repository": {sourceRun: `{"repository":{"full_name":"other/repo"},"head_repository":{"full_name":"acme/widgets"},"head_branch":"main","status":"completed","conclusion":"success","event":"push"}`},
		"wrong source branch":     {sourceRun: `{"repository":{"full_name":"acme/widgets"},"head_repository":{"full_name":"acme/widgets"},"head_branch":"feature","status":"completed","conclusion":"success","event":"push"}`},
	} {
		t.Run("snapshot "+name, func(t *testing.T) {
			t.Parallel()
			if output, err := runValidateSnapshot(t, testCase.setup, testCase.sourceRun); err == nil {
				t.Fatalf("expected snapshot validation failure:\n%s", output)
			}
		})
	}
}

func TestReusableReportWorkflowContracts(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	workflow := readContractFile(t, root, ".github/workflows/reusable-report.yml")
	requireText(t, "reusable-report.yml", workflow,
		"name: reusable-ci-report",
		"workflow_call:",
		"permissions:\n      contents: read\n      actions: read\n      checks: read",
		"job.workflow_ref",
		"job.workflow_repository",
		"refs/tags/",
		"pre_release_tooling_run_id",
		"pre_release_tooling_run_attempt",
		"trusted_branch",
		"artifact_retention_days",
		"report_artifact_name",
		"site_artifact_name",
		"existing_site_artifact_name",
		"existing_site_run_id",
		"discover_existing_site",
		"retain_visual_evidence",
		"retire_visual_projects",
		"max_retained_projects",
		"max_retained_age_days",
		"retention_status",
		"report_config_artifact_name",
		"internal/release/assets/archive-verification.sh",
		"mismatched workflow/tooling versions",
		"verify_release_metadata",
		"download_release_asset_by_name",
		"extract_zip",
		"extract_viewer_archive",
		"extract_cli_archive",
		"env -i PATH=/usr/bin:/bin",
		"dist/tooling/cli/ci-report version",
		"candidate-tools",
		"candidate-viewer",
		"select_attempt_artifact",
		"actions/workflows/ci.yml/runs",
		".path == \".github/workflows/ci.yml\"",
		".repository.full_name == $repo",
		".head_repository.full_name == $repo",
		"collect --repository",
		"--run-attempt",
		"baseline",
		"--exclude-run-id \"$SOURCE_RUN_ID\"",
		"--source-run-id \"$SOURCE_RUN_ID\"",
		"--source-created-at \"$source_created_at\"",
		"--baseline-projects \"$baseline_projects\"",
		"--expected-coverage \"$expected_coverage_file\"",
		"run_created_at=${run_created_at}",
		"compare",
		"visual",
		"--capture-job",
		"build --app-dir dist/tooling/viewer",
		"dashboard --evidence evidence",
		"assemble --report dist/report --output dist/site",
		"actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9 # v7.0.2",
		"id: upload-report",
		"id: upload-site",
		"steps.upload-report.outputs['artifact-id']",
		"steps.upload-report.outputs['artifact-url']",
		"steps.upload-site.outputs['artifact-id']",
		"steps.upload-site.outputs['artifact-url']",
		"Record workflow outcome",
		"Report generation state (built, failed, or not-run); independent of evidence completeness, site assembly and artifact availability.",
		"if: ${{ always() && steps.build.outcome == 'success' }}",
		"if: ${{ always() && steps.assemble.outcome == 'success' }}",
		"steps.outcome.outputs.report_state",
		"steps.outcome.outputs.evidence_completeness",
		"steps.outcome.outputs.assembly_state",
		"steps.outcome.outputs.report_artifact_status",
		"steps.outcome.outputs.site_artifact_status",
		"retention-days: ${{ inputs.artifact_retention_days }}",
		"GITHUB_STEP_SUMMARY",
		"read-only repository/actions/checks access",
		"no checkout, no secrets, no Pages/OIDC deployment",
		"Refusing to restore a snapshot containing pull request content.",
		"Site snapshot restore is only supported for nightly reports",
		".head_repository.full_name == $repo",
		"Restored snapshot source run",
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
		"Resolve uploaded artifact IDs",
		"actions/runs/${GITHUB_RUN_ID}/artifacts",
		"visualCheckID",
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
		"run_id", "run_attempt", "ci_report_version", "report_config", "report_config_artifact_name",
		"pre_release_tooling_run_id", "pre_release_tooling_run_attempt", "trusted_branch",
		"max_prs", "artifact_retention_days", "report_artifact_name", "site_artifact_name",
		"existing_site_artifact_name", "existing_site_run_id",
		"discover_existing_site", "retain_visual_evidence", "retire_visual_projects",
		"max_retained_projects", "max_retained_age_days",
	} {
		if !strings.Contains(docs, "`"+input+"`") {
			t.Errorf("docs/workflows.md is missing reusable-report input %s", input)
		}
	}
	for _, output := range []string{
		"run_id", "run_attempt", "head_sha", "head_ref", "event", "conclusion", "pr_number", "kind",
		"tooling_source", "ci_report_version", "report_state", "evidence_completeness", "assembly_state",
		"report_artifact_status", "site_artifact_status", "dashboard_status", "gate_status",
		"visual_status", "baseline_status", "retention_status", "report_artifact_name", "report_artifact_id",
		"report_artifact_url", "site_artifact_name", "site_artifact_id", "site_artifact_url",
	} {
		if !strings.Contains(docs, "`"+output+"`") {
			t.Errorf("docs/workflows.md is missing reusable-report output %s", output)
		}
	}
}

func TestReusableReportOutcomeStepMapsExecutionStates(t *testing.T) {
	t.Parallel()
	workflow := readContractFile(t, repoRoot(t), ".github/workflows/reusable-report.yml")
	script := extractWorkflowStepScript(t, workflow, "Record workflow outcome")
	run := func(t *testing.T, env map[string]string) map[string]string {
		t.Helper()
		outputs, output, err := runWorkflowStep(t, script, t.TempDir(), env)
		if err != nil {
			t.Fatalf("outcome step failed: %v\n%s", err, output)
		}
		return outputs
	}
	success := run(t, map[string]string{
		"BUILD_OUTCOME": "success", "BUILD_REPORT_STATE": "built",
		"BUILD_EVIDENCE_COMPLETENESS": "complete", "ASSEMBLE_OUTCOME": "success",
		"REPORT_UPLOAD_OUTCOME": "success", "SITE_UPLOAD_OUTCOME": "success",
	})
	if success["report_state"] != "built" || success["evidence_completeness"] != "complete" ||
		success["assembly_state"] != "assembled" || success["report_artifact_status"] != "available" ||
		success["site_artifact_status"] != "available" {
		t.Fatalf("success outputs = %v", success)
	}
	buildFailed := run(t, map[string]string{
		"BUILD_OUTCOME": "failure", "ASSEMBLE_OUTCOME": "skipped",
		"REPORT_UPLOAD_OUTCOME": "skipped", "SITE_UPLOAD_OUTCOME": "skipped",
	})
	if buildFailed["report_state"] != "failed" || buildFailed["evidence_completeness"] != "unknown" ||
		buildFailed["assembly_state"] != "not-run" || buildFailed["report_artifact_status"] != "not-attempted" ||
		buildFailed["site_artifact_status"] != "not-attempted" {
		t.Fatalf("build failure outputs = %v", buildFailed)
	}
	preBuildFailure := run(t, map[string]string{
		"BUILD_OUTCOME": "skipped", "ASSEMBLE_OUTCOME": "skipped",
		"REPORT_UPLOAD_OUTCOME": "skipped", "SITE_UPLOAD_OUTCOME": "skipped",
	})
	if preBuildFailure["report_state"] != "not-run" || preBuildFailure["evidence_completeness"] != "unknown" ||
		preBuildFailure["assembly_state"] != "not-run" || preBuildFailure["report_artifact_status"] != "not-attempted" {
		t.Fatalf("pre-build failure outputs = %v", preBuildFailure)
	}
	assemblyFailed := run(t, map[string]string{
		"BUILD_OUTCOME": "success", "BUILD_REPORT_STATE": "built",
		"BUILD_EVIDENCE_COMPLETENESS": "partial", "ASSEMBLE_OUTCOME": "failure",
		"REPORT_UPLOAD_OUTCOME": "success", "SITE_UPLOAD_OUTCOME": "skipped",
	})
	if assemblyFailed["report_state"] != "built" || assemblyFailed["evidence_completeness"] != "partial" ||
		assemblyFailed["assembly_state"] != "failed" || assemblyFailed["report_artifact_status"] != "available" ||
		assemblyFailed["site_artifact_status"] != "not-attempted" {
		t.Fatalf("assembly failure outputs = %v", assemblyFailed)
	}
	uploadFailed := run(t, map[string]string{
		"BUILD_OUTCOME": "success", "BUILD_REPORT_STATE": "built",
		"BUILD_EVIDENCE_COMPLETENESS": "complete", "ASSEMBLE_OUTCOME": "success",
		"REPORT_UPLOAD_OUTCOME": "failure", "SITE_UPLOAD_OUTCOME": "failure",
	})
	if uploadFailed["assembly_state"] != "assembled" || uploadFailed["report_artifact_status"] != "failed" ||
		uploadFailed["site_artifact_status"] != "failed" {
		t.Fatalf("upload failure outputs = %v", uploadFailed)
	}
	cancelled := run(t, map[string]string{
		"BUILD_OUTCOME": "cancelled", "ASSEMBLE_OUTCOME": "cancelled",
		"REPORT_UPLOAD_OUTCOME": "cancelled", "SITE_UPLOAD_OUTCOME": "skipped",
	})
	if cancelled["report_state"] != "not-run" || cancelled["assembly_state"] != "not-run" ||
		cancelled["report_artifact_status"] != "not-attempted" {
		t.Fatalf("cancelled outputs = %v", cancelled)
	}
}

func TestReusableReportSummaryIncludesStatesDiagnosticsAndReplayGuidance(t *testing.T) {
	t.Parallel()
	workflow := readContractFile(t, repoRoot(t), ".github/workflows/reusable-report.yml")
	script := extractWorkflowStepScript(t, workflow, "Append report summary")
	run := func(t *testing.T, withReport bool, overrides map[string]string) string {
		t.Helper()
		dir := t.TempDir()
		summaryPath := filepath.Join(dir, "summary.md")
		env := map[string]string{
			"RUN_ID":                 "500",
			"RUN_ATTEMPT":            "2",
			"RUN_URL":                "https://github.com/acme/widgets/actions/runs/500",
			"EVENT":                  "push",
			"CONCLUSION":             "failure",
			"HEAD_SHA":               strings.Repeat("a", 40),
			"HEAD_REF":               "main",
			"KIND":                   "nightly",
			"TOOLING_SOURCE":         "release",
			"VERSION":                "v0.5.0",
			"REPORT_STATE":           "built",
			"EVIDENCE_COMPLETENESS":  "partial",
			"ASSEMBLY_STATE":         "assembled",
			"REPORT_ARTIFACT_STATUS": "available",
			"SITE_ARTIFACT_STATUS":   "available",
			"DASHBOARD_STATUS":       "failure",
			"GATE_STATUS":            "failure",
			"VISUAL_STATUS":          "not-run",
			"BASELINE_STATUS":        "not-applicable",
			"RETENTION_STATUS":       "not-applicable",
			"SNAPSHOT_STATUS":        "disabled",
			"SNAPSHOT_REASON":        "discovery-disabled",
			"REPORT_ARTIFACT_NAME":   "ci-report-report",
			"REPORT_ARTIFACT_URL":    "https://github.com/acme/widgets/actions/artifacts/1",
			"SITE_ARTIFACT_NAME":     "ci-report-site",
			"SITE_ARTIFACT_URL":      "https://github.com/acme/widgets/actions/artifacts/2",
			"GITHUB_STEP_SUMMARY":    summaryPath,
		}
		for key, value := range overrides {
			env[key] = value
		}
		if withReport {
			reportDir := filepath.Join(dir, "dist", "report")
			if err := os.MkdirAll(reportDir, 0o755); err != nil {
				t.Fatal(err)
			}
			writeJSONFixture(t, filepath.Join(reportDir, "dashboard.json"), map[string]any{
				"reportingStatus": "partial",
				"diagnostics": []any{
					map[string]any{"severity": "warning", "code": "missing-web-coverage", "message": "Web coverage artifact expired; use exact-attempt replay."},
					map[string]any{"severity": "info", "code": "info-only", "message": "not printed"},
				},
			})
		}
		if _, output, err := runWorkflowStep(t, script, dir, env); err != nil {
			t.Fatalf("summary step failed: %v\n%s", err, output)
		}
		data, err := os.ReadFile(summaryPath)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}

	success := run(t, true, nil)
	for _, want := range []string{
		"Report generation: `built`; evidence completeness `partial`",
		"Site assembly: `assembled`",
		"Report artifact: `ci-report-report` — `available` — [download](https://github.com/acme/widgets/actions/artifacts/1)",
		"Site artifact: `ci-report-site` — `available` — [download](https://github.com/acme/widgets/actions/artifacts/2)",
		"Attention diagnostics:",
		"missing-web-coverage",
		"Web coverage artifact expired; use exact-attempt replay.",
		"Replay exact evidence without rerunning source CI",
		"run_id=500",
		"run_attempt=2",
		"docs/troubleshooting.md",
	} {
		if !strings.Contains(success, want) {
			t.Errorf("success summary missing %q:\n%s", want, success)
		}
	}
	if strings.Contains(success, "info-only") {
		t.Errorf("info diagnostics should not appear in attention list:\n%s", success)
	}
	if strings.Contains(success, "Report generation did not complete") || strings.Contains(success, "downstream execution was incomplete") {
		t.Errorf("successful summary must not claim failure:\n%s", success)
	}

	assemblyFailed := run(t, true, map[string]string{
		"ASSEMBLY_STATE": "failed", "SITE_ARTIFACT_STATUS": "not-attempted", "SITE_ARTIFACT_URL": "",
	})
	for _, want := range []string{
		"Site assembly: `failed`",
		"Report artifact: `ci-report-report` — `available`",
		"Site artifact: `ci-report-site` — `not-attempted`",
		"Report generation succeeded but downstream execution was incomplete",
	} {
		if !strings.Contains(assemblyFailed, want) {
			t.Errorf("assembly-failed summary missing %q:\n%s", want, assemblyFailed)
		}
	}
	if strings.Contains(assemblyFailed, "Report generation did not complete") {
		t.Errorf("assembly failure must not be reported as report generation failure:\n%s", assemblyFailed)
	}

	uploadFailed := run(t, true, map[string]string{
		"REPORT_ARTIFACT_STATUS": "failed", "REPORT_ARTIFACT_URL": "",
		"SITE_ARTIFACT_STATUS": "failed", "SITE_ARTIFACT_URL": "",
	})
	for _, want := range []string{
		"Report artifact: `ci-report-report` — `failed`",
		"Site artifact: `ci-report-site` — `failed`",
		"downstream execution was incomplete",
	} {
		if !strings.Contains(uploadFailed, want) {
			t.Errorf("upload-failed summary missing %q:\n%s", want, uploadFailed)
		}
	}

	buildFailed := run(t, false, map[string]string{
		"REPORT_STATE": "failed", "EVIDENCE_COMPLETENESS": "unknown",
		"ASSEMBLY_STATE": "not-run", "REPORT_ARTIFACT_STATUS": "not-attempted",
		"SITE_ARTIFACT_STATUS": "not-attempted", "REPORT_ARTIFACT_URL": "", "SITE_ARTIFACT_URL": "",
	})
	if !strings.Contains(buildFailed, "Report generation did not complete (`failed`)") ||
		!strings.Contains(buildFailed, "Report artifact: `ci-report-report` — `not-attempted`") ||
		!strings.Contains(buildFailed, "replay the exact source run/attempt") {
		t.Fatalf("build-failed summary missing actionable guidance:\n%s", buildFailed)
	}

	skipped := run(t, false, map[string]string{
		"REPORT_STATE": "not-run", "EVIDENCE_COMPLETENESS": "unknown",
		"ASSEMBLY_STATE": "not-run", "REPORT_ARTIFACT_STATUS": "not-attempted",
		"SITE_ARTIFACT_STATUS": "not-attempted", "REPORT_ARTIFACT_URL": "", "SITE_ARTIFACT_URL": "",
	})
	if !strings.Contains(skipped, "Report generation did not complete (`not-run`)") ||
		!strings.Contains(skipped, "Site assembly: `not-run`") {
		t.Fatalf("skipped-execution summary incorrect:\n%s", skipped)
	}
}

func rewriteReleaseArchive(t *testing.T, fixtureDir, tag, assetName string, entries []unsafeTarEntry) {
	t.Helper()
	archivePath := filepath.Join(fixtureDir, "release", assetName)
	writeTarGzFixture(t, archivePath, entries)
	cmd := exec.Command("sha256sum", assetName)
	cmd.Dir = filepath.Join(fixtureDir, "release")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("sha256sum failed: %v\n%s", err, output)
	}
	if err := os.WriteFile(archivePath+".sha256", output, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReusablePublishToolingStepBehavior(t *testing.T) {
	t.Parallel()
	workflow := readContractFile(t, repoRoot(t), ".github/workflows/reusable-publish.yml")
	script := extractWorkflowStepScript(t, workflow, "Download versioned ci-report CLI")
	run := func(t *testing.T, tag string, mutate func(string)) (string, string, error) {
		root := t.TempDir()
		fixtureDir := filepath.Join(root, "fixture")
		createReleaseFixture(t, filepath.Join(fixtureDir, "release"), releaseFixtureOptions{tag: tag})
		writeFakeToolingGitHub(t, root, fixtureDir)
		if mutate != nil {
			mutate(fixtureDir)
		}
		githubPath := filepath.Join(root, "github-path.txt")
		env := map[string]string{
			"CI_REPORT_VERSION":   tag,
			"GH_TOKEN":            "token-value",
			"WORKFLOW_REPOSITORY": "peterjokumsen/ci-reporting",
			"JOB_WORKFLOW_REF":    "peterjokumsen/ci-reporting/.github/workflows/reusable-publish.yml@refs/tags/" + tag,
			"JOB_WORKFLOW_SHA":    strings.Repeat("a", 40),
			"FIXTURE_DIR":         fixtureDir,
			"GITHUB_PATH":         githubPath,
			"PATH":                filepath.Join(root, "fake-bin") + string(os.PathListSeparator) + os.Getenv("PATH"),
		}
		_, output, err := runWorkflowStep(t, script, root, env)
		return root, output, err
	}

	root, output, err := run(t, "v9.9.9", nil)
	if err != nil {
		t.Fatalf("reusable-publish tooling failed: %v\n%s", err, output)
	}
	if _, err := os.Stat(filepath.Join(root, "dist", "ci-report", "cli", "ci-report")); err != nil {
		t.Fatalf("extracted CLI missing: %v", err)
	}
	calls, err := os.ReadFile(filepath.Join(root, "fixture", "calls.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(calls), "?ref="+strings.Repeat("a", 40)) {
		t.Fatalf("helper was not fetched at executing workflow commit: %s", calls)
	}
	for name, mutate := range map[string]func(*testing.T, string, map[string]string){
		"missing workflow sha": func(_ *testing.T, _ string, env map[string]string) { env["JOB_WORKFLOW_SHA"] = "" },
		"moved workflow ref": func(t *testing.T, fixtureDir string, _ map[string]string) {
			if err := os.WriteFile(filepath.Join(fixtureDir, "tag-ref-sha"), []byte(strings.Repeat("b", 40)), 0o644); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run("helper binding "+name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			fixtureDir := filepath.Join(root, "fixture")
			createReleaseFixture(t, filepath.Join(fixtureDir, "release"), releaseFixtureOptions{tag: "v9.9.9"})
			writeFakeToolingGitHub(t, root, fixtureDir)
			env := map[string]string{
				"CI_REPORT_VERSION":   "v9.9.9",
				"GH_TOKEN":            "token-value",
				"WORKFLOW_REPOSITORY": "peterjokumsen/ci-reporting",
				"JOB_WORKFLOW_REF":    "peterjokumsen/ci-reporting/.github/workflows/reusable-publish.yml@refs/tags/v9.9.9",
				"JOB_WORKFLOW_SHA":    strings.Repeat("a", 40),
				"FIXTURE_DIR":         fixtureDir,
				"GITHUB_PATH":         filepath.Join(root, "github-path.txt"),
				"PATH":                filepath.Join(root, "fake-bin") + string(os.PathListSeparator) + os.Getenv("PATH"),
			}
			mutate(t, fixtureDir, env)
			if _, output, err := runWorkflowStep(t, script, root, env); err == nil {
				t.Fatalf("expected helper binding failure:\n%s", output)
			}
		})
	}

	if _, output, err := run(t, "v9.9.9-rc.1", nil); err != nil {
		t.Fatalf("valid prerelease fixture rejected: %v\n%s", err, output)
	}
	t.Run("draft release rejected", func(t *testing.T) {
		_, output, err := run(t, "v9.9.9", func(fixtureDir string) {
			path := filepath.Join(fixtureDir, "release-view.json")
			data, _ := os.ReadFile(path)
			var view map[string]any
			if err := json.Unmarshal(data, &view); err != nil {
				t.Fatal(err)
			}
			view["draft"] = true
			writeJSONFixture(t, path, view)
		})
		if err == nil {
			t.Fatalf("draft release should fail:\n%s", output)
		}
	})
	t.Run("mismatched prerelease flag rejected", func(t *testing.T) {
		_, output, err := run(t, "v9.9.9", func(fixtureDir string) {
			path := filepath.Join(fixtureDir, "release-view.json")
			data, _ := os.ReadFile(path)
			var view map[string]any
			if err := json.Unmarshal(data, &view); err != nil {
				t.Fatal(err)
			}
			view["prerelease"] = true
			writeJSONFixture(t, path, view)
		})
		if err == nil {
			t.Fatalf("inconsistent prerelease metadata should fail:\n%s", output)
		}
	})
	t.Run("moved tag or mismatched release commit rejected", func(t *testing.T) {
		_, output, err := run(t, "v9.9.9", func(fixtureDir string) {
			path := filepath.Join(fixtureDir, "release-view.json")
			data, _ := os.ReadFile(path)
			var view map[string]any
			if err := json.Unmarshal(data, &view); err != nil {
				t.Fatal(err)
			}
			view["target_commitish"] = strings.Repeat("b", 40)
			writeJSONFixture(t, path, view)
		})
		if err == nil {
			t.Fatalf("release commit mismatch should fail:\n%s", output)
		}
	})
	for name, mutate := range map[string]func(map[string]any){
		"graphql node id release": func(view map[string]any) { view["id"] = "RE_kwDOExample" },
		"string asset id": func(view map[string]any) {
			view["assets"].([]any)[0].(map[string]any)["id"] = "RA_kwDOExample"
		},
		"zero asset size": func(view map[string]any) {
			view["assets"].([]any)[0].(map[string]any)["size"] = 0
		},
		"missing asset state": func(view map[string]any) {
			delete(view["assets"].([]any)[0].(map[string]any), "state")
		},
		"invalid asset digest": func(view map[string]any) {
			view["assets"].([]any)[0].(map[string]any)["digest"] = "md5:bad"
		},
		"duplicate asset id": func(view map[string]any) {
			view["assets"].([]any)[1].(map[string]any)["id"] = view["assets"].([]any)[0].(map[string]any)["id"]
		},
		"asset metadata size mismatch": func(view map[string]any) {
			view["assets"].([]any)[2].(map[string]any)["size"] = 999999
		},
		"asset metadata digest mismatch": func(view map[string]any) {
			view["assets"].([]any)[2].(map[string]any)["digest"] = "sha256:" + strings.Repeat("0", 64)
		},
	} {
		t.Run(name+" rejected", func(t *testing.T) {
			t.Parallel()
			_, output, err := run(t, "v9.9.9", func(fixtureDir string) {
				path := filepath.Join(fixtureDir, "release-view.json")
				data, _ := os.ReadFile(path)
				var view map[string]any
				if err := json.Unmarshal(data, &view); err != nil {
					t.Fatal(err)
				}
				mutate(view)
				writeJSONFixture(t, path, view)
			})
			if err == nil {
				t.Fatalf("%s should be rejected:\n%s", name, output)
			}
		})
	}
	t.Run("corrupt checksum rejected", func(t *testing.T) {
		_, output, err := run(t, "v9.9.9", func(fixtureDir string) {
			path := filepath.Join(fixtureDir, "release", "ci-report-cli-v9.9.9-linux-amd64.tar.gz.sha256")
			if err := os.WriteFile(path, []byte(strings.Repeat("0", 64)+"  ci-report-cli-v9.9.9-linux-amd64.tar.gz\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		})
		if err == nil {
			t.Fatalf("corrupt checksum should fail:\n%s", output)
		}
	})
	t.Run("mismatched CLI version rejected without publishing credentials", func(t *testing.T) {
		root, output, err := run(t, "v9.9.9", func(fixtureDir string) {
			archive := "ci-report-cli-v9.9.9-linux-amd64.tar.gz"
			script := "#!/usr/bin/env bash\nset -euo pipefail\nif [[ -n \"${GH_TOKEN:-}${GITHUB_TOKEN:-}\" ]]; then echo leaked >&2; exit 9; fi\necho 'ci-report v9.9.8'\n"
			rewriteReleaseArchive(t, fixtureDir, "v9.9.9", archive, []unsafeTarEntry{{name: "ci-report", content: script, mode: 0o755}})
		})
		if err == nil || strings.Contains(output, "leaked") {
			t.Fatalf("mismatched CLI should fail without exposing credentials: err=%v\n%s", err, output)
		}
		_ = root
	})
	t.Run("unsafe release tar entries rejected", func(t *testing.T) {
		validCLI := unsafeTarEntry{name: "ci-report", content: "#!/usr/bin/env bash\necho 'ci-report v9.9.9'\n", mode: 0o755}
		cases := map[string][]unsafeTarEntry{
			"symlink":   {validCLI, {name: "link", typeflag: tar.TypeSymlink, linkname: "/etc/passwd", mode: 0o777}},
			"traversal": {validCLI, {name: "../escape", content: "x"}},
			"duplicate": {validCLI, {name: "ci-report", content: "duplicate", mode: 0o755}},
		}
		for name, entries := range cases {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				_, output, err := run(t, "v9.9.9", func(fixtureDir string) {
					rewriteReleaseArchive(t, fixtureDir, "v9.9.9", "ci-report-cli-v9.9.9-linux-amd64.tar.gz", entries)
				})
				if err == nil {
					t.Fatalf("unsafe archive %s should fail:\n%s", name, output)
				}
			})
		}
	})
}

func TestReusableReportToolingRejectsUnsafeZipAndTarArchives(t *testing.T) {
	t.Parallel()
	workflow := readContractFile(t, repoRoot(t), ".github/workflows/reusable-report.yml")
	script := extractWorkflowStepScript(t, workflow, "Resolve config artifact and install verified tooling")
	root := t.TempDir()
	fixtureDir := filepath.Join(root, "fixture")
	createReleaseFixture(t, filepath.Join(fixtureDir, "release"), releaseFixtureOptions{tag: "v9.9.9"})
	writeFakeToolingGitHub(t, root, fixtureDir)
	writeJSONFixture(t, filepath.Join(fixtureDir, "run-77.json"), map[string]any{"id": 77, "run_attempt": 1})
	writeJSONFixture(t, filepath.Join(fixtureDir, "attempt-77-1.json"), map[string]any{"id": 77, "run_attempt": 1, "run_started_at": "2026-12-28T09:00:00Z"})
	writeJSONFixture(t, filepath.Join(fixtureDir, "artifacts-77.json"), []any{map[string]any{
		"total_count": 1,
		"artifacts":   []any{map[string]any{"id": 31, "name": "report-config", "expired": false, "created_at": "2026-12-28T09:30:00Z"}},
	}})
	writeZipFixture(t, filepath.Join(fixtureDir, "artifact-31.zip"), []zipFixtureEntry{
		{name: "report-config.json", content: `{}`},
		{name: "report-config.json", content: `{}`},
	})
	env := map[string]string{
		"GITHUB_REPOSITORY":               "acme/widgets",
		"MODE":                            "release",
		"VERSION":                         "v9.9.9",
		"TRUSTED_BRANCH":                  "main",
		"SOURCE_RUN_ID":                   "77",
		"SOURCE_RUN_ATTEMPT":              "1",
		"CONFIG_ARTIFACT_NAME":            "report-config",
		"PRE_RELEASE_TOOLING_RUN_ID":      "",
		"PRE_RELEASE_TOOLING_RUN_ATTEMPT": "",
		"FIXTURE_DIR":                     fixtureDir,
		"WORKFLOW_REPOSITORY":             "peterjokumsen/ci-reporting",
		"JOB_WORKFLOW_REF":                "peterjokumsen/ci-reporting/.github/workflows/reusable-report.yml@refs/tags/v9.9.9",
		"JOB_WORKFLOW_SHA":                strings.Repeat("a", 40),
		"GITHUB_PATH":                     filepath.Join(root, "github-path.txt"),
		"PATH":                            filepath.Join(root, "fake-bin") + string(os.PathListSeparator) + os.Getenv("PATH"),
	}
	if _, output, err := runWorkflowStep(t, script, root, env); err == nil {
		t.Fatalf("duplicate ZIP entry should fail consumer workflow extraction:\n%s", output)
	}
}

func TestReusablePublishValidateStepRejectsMismatchedWorkflowAndToolingVersions(t *testing.T) {
	t.Parallel()
	workflow := readContractFile(t, repoRoot(t), ".github/workflows/reusable-publish.yml")
	script := extractWorkflowStepScript(t, workflow, "Validate inputs")
	base := map[string]string{
		"CI_REPORT_VERSION":           "v9.9.9",
		"KIND":                        "pr",
		"PR_NUMBER":                   "42",
		"MAX_PRS":                     "5",
		"REPORT_ARTIFACT_NAME":        "ci-report",
		"SITE_ARTIFACT_NAME":          "ci-report-site",
		"REPORT_DIR":                  "dist/report",
		"OUTPUT_DIR":                  "dist/site",
		"EXISTING_SITE_ARTIFACT_NAME": "",
		"EXISTING_SITE_RUN_ID":        "",
		"EXISTING_SITE_DIR":           "dist/existing",
		"RETAIN_VISUAL_EVIDENCE":      "false",
		"RETIRE_VISUAL_PROJECTS":      "",
		"MAX_RETAINED_PROJECTS":       "50",
		"MAX_RETAINED_AGE_DAYS":       "30",
		"SNAPSHOT_UNAVAILABLE_REASON": "",
		"WORKFLOW_REPOSITORY":         "peterjokumsen/ci-reporting",
		"JOB_WORKFLOW_REF":            "peterjokumsen/ci-reporting/.github/workflows/reusable-publish.yml@refs/tags/v9.9.9",
	}
	if _, output, err := runWorkflowStep(t, script, t.TempDir(), base); err != nil {
		t.Fatalf("valid reusable-publish inputs failed: %v\n%s", err, output)
	}
	for name, mutate := range map[string]func(map[string]string){
		"mismatched tooling version": func(env map[string]string) { env["CI_REPORT_VERSION"] = "v9.9.8" },
		"floating branch": func(env map[string]string) {
			env["JOB_WORKFLOW_REF"] = "peterjokumsen/ci-reporting/.github/workflows/reusable-publish.yml@refs/heads/main"
		},
		"wrong workflow path": func(env map[string]string) {
			env["JOB_WORKFLOW_REF"] = "peterjokumsen/ci-reporting/.github/workflows/other.yml@refs/tags/v9.9.9"
		},
		"wrong workflow repository": func(env map[string]string) { env["WORKFLOW_REPOSITORY"] = "other/repo" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			env := map[string]string{}
			for key, value := range base {
				env[key] = value
			}
			mutate(env)
			if _, output, err := runWorkflowStep(t, script, t.TempDir(), env); err == nil {
				t.Fatalf("expected validation failure:\n%s", output)
			}
		})
	}
}
