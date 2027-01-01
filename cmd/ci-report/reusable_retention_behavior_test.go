package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReusableReportRetentionInputsValidation(t *testing.T) {
	t.Parallel()
	workflow := readContractFile(t, repoRoot(t), ".github/workflows/reusable-report.yml")
	script := extractWorkflowStepScript(t, workflow, "Validate inputs and resolve tooling source")
	run := func(t *testing.T, mutate func(map[string]string)) (map[string]string, string, error) {
		dir := t.TempDir()
		env := prepareEnv()
		if mutate != nil {
			mutate(env)
		}
		return runWorkflowStep(t, script, dir, env)
	}
	for name, mutate := range map[string]func(map[string]string){
		"invalid discovery flag": func(env map[string]string) { env["DISCOVER_EXISTING_SITE"] = "yes" },
		"discovery without artifact": func(env map[string]string) {
			env["DISCOVER_EXISTING_SITE"] = "true"
			env["JOB_WORKFLOW_REF"] = "peterjokumsen/ci-reporting/.github/workflows/reusable-report.yml@v0.4.1"
		},
		"discovery combined with explicit run": func(env map[string]string) {
			env["DISCOVER_EXISTING_SITE"] = "true"
			env["EXISTING_SITE_ARTIFACT_NAME"] = "site"
			env["EXISTING_SITE_RUN_ID"] = "12"
		},
		"invalid retain flag":             func(env map[string]string) { env["RETAIN_VISUAL_EVIDENCE"] = "maybe" },
		"invalid max retained projects":   func(env map[string]string) { env["MAX_RETAINED_PROJECTS"] = "0" },
		"excessive max retained projects": func(env map[string]string) { env["MAX_RETAINED_PROJECTS"] = "1001" },
		"invalid max age":                 func(env map[string]string) { env["MAX_RETAINED_AGE_DAYS"] = "0" },
		"invalid retired project":         func(env map[string]string) { env["RETIRE_VISUAL_PROJECTS"] = "alpha,../beta" },
	} {
		t.Run(name, func(t *testing.T) {
			if _, output, err := run(t, mutate); err == nil {
				t.Fatalf("expected validation failure:\n%s", output)
			}
		})
	}
	outputs, output, err := run(t, func(env map[string]string) {
		env["DISCOVER_EXISTING_SITE"] = "true"
		env["EXISTING_SITE_ARTIFACT_NAME"] = "site"
		env["RETAIN_VISUAL_EVIDENCE"] = "true"
		env["RETIRE_VISUAL_PROJECTS"] = "alpha, beta"
		env["MAX_RETAINED_PROJECTS"] = "50"
		env["MAX_RETAINED_AGE_DAYS"] = "30"
	})
	if err != nil || outputs["trusted_branch"] != "main" {
		t.Fatalf("valid retention inputs rejected: %v %v\n%s", outputs, err, output)
	}
}

func TestReusableReportDiscoverStepBehavior(t *testing.T) {
	t.Parallel()
	workflow := readContractFile(t, repoRoot(t), ".github/workflows/reusable-report.yml")
	script := extractWorkflowStepScript(t, workflow, "Discover trusted existing site snapshot")
	dir := t.TempDir()
	cli := filepath.Join(dir, "dist", "tooling", "cli", "ci-report")
	if err := os.MkdirAll(filepath.Dir(cli), 0o755); err != nil {
		t.Fatal(err)
	}
	fakeCLI := `#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" > "$CLI_ARGS_LOG"
out=""
while [[ $# -gt 0 ]]; do
  if [[ "$1" == "--output" ]]; then out="$2"; shift 2; else shift; fi
done
cat > "$out" <<'JSON'
{"status":"found","reason":"trusted-snapshot-found","runId":123,"attempt":2,"headSha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","artifactId":456,"artifactName":"snapshot","createdAt":"2026-12-29T10:00:00Z","publicationJob":"report-minimal / report","publicationJobId":700,"publicationStartedAt":"2026-12-29T10:01:00Z","publicationCompletedAt":"2026-12-29T10:02:00Z"}
JSON
`
	if err := os.WriteFile(cli, []byte(fakeCLI), 0o755); err != nil {
		t.Fatal(err)
	}
	argsLog := filepath.Join(dir, "args.log")
	outputs, output, err := runWorkflowStep(t, script, dir, map[string]string{
		"GITHUB_REPOSITORY":           "acme/widgets",
		"DISCOVER_EXISTING_SITE":      "true",
		"EXISTING_SITE_ARTIFACT_NAME": "snapshot",
		"TRUSTED_BRANCH":              "main",
		"CALLER_WORKFLOW_REF":         "acme/widgets/.github/workflows/report.yml@refs/heads/main",
		"CURRENT_WORKFLOW_RUN_ID":     "999",
		"CLI_ARGS_LOG":                argsLog,
	})
	if err != nil {
		t.Fatalf("discover failed: %v\n%s", err, output)
	}
	for key, want := range map[string]string{
		"snapshot_status": "found", "snapshot_reason": "trusted-snapshot-found",
		"snapshot_run_id": "123", "snapshot_attempt": "2", "snapshot_artifact_id": "456",
		"snapshot_artifact_name": "snapshot", "snapshot_created_at": "2026-12-29T10:00:00Z",
		"snapshot_head_sha":        "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"snapshot_publication_job": "report-minimal / report", "snapshot_publication_job_id": "700",
	} {
		if outputs[key] != want {
			t.Errorf("output %s = %q, want %q", key, outputs[key], want)
		}
	}
	args, _ := os.ReadFile(argsLog)
	for _, want := range []string{"snapshot", "--repository acme/widgets", "--current-run-id 999", "--artifact-name snapshot", "--workflow-path .github/workflows/report.yml", "--branch main", "--publication-job report", "--max-pages 5"} {
		if !strings.Contains(string(args), want) {
			t.Errorf("snapshot CLI args missing %q: %s", want, args)
		}
	}

	outputs, output, err = runWorkflowStep(t, script, dir, map[string]string{
		"GITHUB_REPOSITORY": "acme/widgets", "DISCOVER_EXISTING_SITE": "false",
	})
	if err != nil || outputs["snapshot_status"] != "disabled" {
		t.Fatalf("disabled discovery = %v err=%v\n%s", outputs, err, output)
	}
	if _, output, err := runWorkflowStep(t, script, dir, map[string]string{
		"GITHUB_REPOSITORY": "acme/widgets", "DISCOVER_EXISTING_SITE": "true",
		"EXISTING_SITE_ARTIFACT_NAME": "snapshot", "TRUSTED_BRANCH": "main",
		"CALLER_WORKFLOW_REF": "main", "CURRENT_WORKFLOW_RUN_ID": "999",
	}); err == nil {
		t.Fatalf("invalid caller ref should fail:\n%s", output)
	}
}

func TestReusableReportRestoreStepDiscoveryAndExpiredBehavior(t *testing.T) {
	t.Parallel()
	workflow := readContractFile(t, repoRoot(t), ".github/workflows/reusable-report.yml")
	script := extractWorkflowStepScript(t, workflow, "Validate optional site snapshot restore scope")
	run := func(t *testing.T, env map[string]string) (map[string]string, string, error) {
		dir := t.TempDir()
		cli := filepath.Join(dir, "dist", "tooling", "cli", "ci-report")
		if err := os.MkdirAll(filepath.Dir(cli), 0o755); err != nil {
			t.Fatal(err)
		}
		fakeCLI := `#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" > "$CLI_ARGS_LOG"
out="" ; run_id=123
while [[ $# -gt 0 ]]; do
  case "$1" in
    --output) out="$2"; shift 2 ;;
    --run-id) run_id="$2"; shift 2 ;;
    *) shift ;;
  esac
done
sha="aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
cat > "$out" <<JSON
{"status":"found","reason":"trusted-snapshot-found","runId":$run_id,"attempt":2,"headSha":"$sha","artifactId":456,"artifactName":"snapshot","createdAt":"2026-12-29T10:05:00Z","workflowPath":".github/workflows/report.yml","branch":"main","publicationJob":"report-minimal / report","publicationJobId":700,"publicationStartedAt":"2026-12-29T10:02:00Z","publicationCompletedAt":"2026-12-29T10:06:00Z"}
JSON
`
		if err := os.WriteFile(cli, []byte(fakeCLI), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "dist"), 0o755); err != nil {
			t.Fatal(err)
		}
		discovery := `{"status":"found","reason":"trusted-snapshot-found","runId":123,"attempt":2,"headSha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","artifactId":456,"artifactName":"snapshot","createdAt":"2026-12-29T10:05:00Z","workflowPath":".github/workflows/report.yml","branch":"main","publicationJob":"report-minimal / report","publicationJobId":700,"publicationStartedAt":"2026-12-29T10:02:00Z","publicationCompletedAt":"2026-12-29T10:06:00Z"}`
		if err := os.WriteFile(filepath.Join(dir, "dist", "snapshot-discovery.json"), []byte(discovery), 0o644); err != nil {
			t.Fatal(err)
		}
		argsLog := filepath.Join(dir, "args.log")
		base := map[string]string{
			"GITHUB_REPOSITORY":           "acme/widgets",
			"CURRENT_WORKFLOW_RUN_ID":     "999",
			"EXISTING_SITE_ARTIFACT_NAME": "snapshot",
			"EXISTING_SITE_RUN_ID":        "",
			"DISCOVER_EXISTING_SITE":      "true",
			"DISCOVERED_SITE_STATUS":      "found",
			"DISCOVERED_SITE_RUN_ID":      "123",
			"DISCOVERED_SITE_HEAD_SHA":    "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			"DISCOVERED_SITE_REASON":      "trusted-snapshot-found",
			"KIND":                        "nightly",
			"SOURCE_EVENT":                "push",
			"TRUSTED_BRANCH":              "main",
			"CALLER_WORKFLOW_REF":         "acme/widgets/.github/workflows/report.yml@refs/heads/main",
			"CLI_ARGS_LOG":                argsLog,
		}
		for key, value := range env {
			base[key] = value
		}
		outputs, output, err := runWorkflowStep(t, script, dir, base)
		if data, readErr := os.ReadFile(argsLog); readErr == nil {
			output += "\n" + string(data)
		}
		return outputs, output, err
	}
	outputs, output, err := run(t, map[string]string{})
	if err != nil || outputs["restore_site"] != "true" || outputs["effective_existing_site_run_id"] != "123" ||
		outputs["snapshot_artifact_id"] != "456" || outputs["snapshot_head_sha"] != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("discovered restore = %v err=%v\n%s", outputs, err, output)
	}
	if !strings.Contains(output, "--verify-selection dist/snapshot-discovery.json") {
		t.Fatalf("discovered restore must verify selection: %s", output)
	}
	outputs, output, err = run(t, map[string]string{
		"DISCOVERED_SITE_STATUS": "none", "DISCOVERED_SITE_RUN_ID": "", "DISCOVERED_SITE_REASON": "expired-snapshot",
	})
	if err != nil || outputs["restore_site"] != "false" || outputs["snapshot_unavailable_reason"] != "expired-snapshot" {
		t.Fatalf("expired discovery = %v err=%v\n%s", outputs, err, output)
	}
	outputs, output, err = run(t, map[string]string{
		"DISCOVERED_SITE_STATUS": "none", "DISCOVERED_SITE_RUN_ID": "", "DISCOVERED_SITE_REASON": "no-snapshot",
	})
	if err != nil || outputs["restore_site"] != "false" || outputs["snapshot_unavailable_reason"] != "" {
		t.Fatalf("empty discovery = %v err=%v\n%s", outputs, err, output)
	}
	for name, env := range map[string]map[string]string{
		"pr report":          {"KIND": "pr"},
		"pr source":          {"SOURCE_EVENT": "pull_request"},
		"untrusted snapshot": {"DISCOVERED_SITE_RUN_ID": "999"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, output, err := run(t, env); err == nil {
				t.Fatalf("expected restore failure:\n%s", output)
			}
		})
	}
}

func TestReusableReportAssembleStepRetentionFlags(t *testing.T) {
	t.Parallel()
	workflow := readContractFile(t, repoRoot(t), ".github/workflows/reusable-report.yml")
	script := extractWorkflowStepScript(t, workflow, "Assemble report site")
	dir := t.TempDir()
	cli := filepath.Join(dir, "dist", "tooling", "cli", "ci-report")
	if err := os.MkdirAll(filepath.Dir(cli), 0o755); err != nil {
		t.Fatal(err)
	}
	fakeCLI := `#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" > "$CLI_ARGS_LOG"
mkdir -p dist/site/nightly
printf '<html></html>\n' > dist/site/nightly/index.html
printf '{"schemaVersion":1,"retention":{"status":"applied"}}\n' > dist/site/nightly/manifest.json
`
	if err := os.WriteFile(cli, []byte(fakeCLI), 0o755); err != nil {
		t.Fatal(err)
	}
	argsLog := filepath.Join(dir, "args.log")
	outputs, output, err := runWorkflowStep(t, script, dir, map[string]string{
		"KIND":                        "nightly",
		"PR_NUMBER":                   "",
		"MAX_PRS":                     "5",
		"RUN_URL":                     "https://github.com/acme/widgets/actions/runs/1",
		"RESTORE_SITE":                "true",
		"SNAPSHOT_UNAVAILABLE_REASON": "expired-snapshot",
		"RETAIN_VISUAL":               "true",
		"RETIRE_PROJECTS":             "alpha, beta",
		"MAX_RETAINED_PROJECTS":       "10",
		"MAX_RETAINED_AGE_DAYS":       "7",
		"CLI_ARGS_LOG":                argsLog,
	})
	if err != nil {
		t.Fatalf("assemble step failed: %v\n%s", err, output)
	}
	if outputs["retention_status"] != "applied" {
		t.Fatalf("retention output = %v", outputs)
	}
	args, _ := os.ReadFile(argsLog)
	for _, want := range []string{
		"--kind nightly", "--site dist/existing-site", "--retain-visual",
		"--max-retained-projects 10", "--max-retained-age-days 7",
		"--snapshot-unavailable-reason expired-snapshot",
		"--retire-project alpha", "--retire-project beta",
	} {
		if !strings.Contains(string(args), want) {
			t.Errorf("assemble args missing %q: %s", want, args)
		}
	}
	// PR assembly never receives trusted retention flags.
	prDir := t.TempDir()
	prCLI := filepath.Join(prDir, "dist", "tooling", "cli", "ci-report")
	if err := os.MkdirAll(filepath.Dir(prCLI), 0o755); err != nil {
		t.Fatal(err)
	}
	prFake := `#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" > "$CLI_ARGS_LOG"
mkdir -p dist/site/pr/9
printf '<html></html>\n' > dist/site/pr/9/index.html
`
	if err := os.WriteFile(prCLI, []byte(prFake), 0o755); err != nil {
		t.Fatal(err)
	}
	prArgsLog := filepath.Join(prDir, "args.log")
	outputs, output, err = runWorkflowStep(t, script, prDir, map[string]string{
		"KIND": "pr", "PR_NUMBER": "9", "MAX_PRS": "5",
		"RUN_URL":      "https://github.com/acme/widgets/actions/runs/1",
		"RESTORE_SITE": "false", "RETAIN_VISUAL": "true",
		"RETIRE_PROJECTS": "alpha", "MAX_RETAINED_PROJECTS": "10", "MAX_RETAINED_AGE_DAYS": "7",
		"CLI_ARGS_LOG": prArgsLog,
	})
	if err != nil || outputs["retention_status"] != "not-applicable" {
		t.Fatalf("pr assemble = %v err=%v\n%s", outputs, err, output)
	}
	prArgs, _ := os.ReadFile(prArgsLog)
	if strings.Contains(string(prArgs), "--retain-visual") || strings.Contains(string(prArgs), "--retire-project") {
		t.Fatalf("PR assemble must not retain trusted visual evidence: %s", prArgs)
	}
}
