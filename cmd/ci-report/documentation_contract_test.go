package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/peterjokumsen/ci-reporting/internal/reporting"
)

func TestDocumentationCoversCLIAndWorkflowBehavior(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)

	mainGo := readContractFile(t, root, "cmd/ci-report/main.go")
	flagPattern := regexp.MustCompile(`fs\.(?:String|Int|Int64)\("([^"]+)"`)
	cliDoc := readContractFile(t, root, "docs/cli.md")
	for _, match := range flagPattern.FindAllStringSubmatch(mainGo, -1) {
		flag := "--" + match[1]
		if !strings.Contains(cliDoc, flag) {
			t.Errorf("docs/cli.md is missing CLI flag %s", flag)
		}
	}
	requireText(t, "docs/cli.md", cliDoc,
		"ci-report version",
		"ci-report build",
		"ci-report assemble",
		"ci-report baseline",
		"Exit codes",
		"Failure behaviour",
	)

	workflow := readContractFile(t, root, ".github/workflows/reusable-publish.yml")
	workflowDoc := readContractFile(t, root, "docs/workflows.md")
	inInputs := false
	inputLine := regexp.MustCompile(`^      ([a-z0-9_]+):$`)
	for _, line := range strings.Split(workflow, "\n") {
		if line == "    outputs:" || line == "jobs:" {
			inInputs = false
		}
		if line == "    inputs:" {
			inInputs = true
			continue
		}
		if inInputs {
			if match := inputLine.FindStringSubmatch(line); match != nil {
				if !strings.Contains(workflowDoc, "`"+match[1]+"`") {
					t.Errorf("docs/workflows.md is missing reusable workflow input %s", match[1])
				}
			}
		}
	}
	if !strings.Contains(workflowDoc, "`site_artifact_name`") {
		t.Error("docs/workflows.md is missing reusable workflow output site_artifact_name")
	}

	action := readContractFile(t, root, ".github/actions/publish-report/action.yml")
	inActionInputs := false
	actionInput := regexp.MustCompile(`^  ([a-z0-9-]+):$`)
	for _, line := range strings.Split(action, "\n") {
		if line == "runs:" {
			inActionInputs = false
		}
		if line == "inputs:" {
			inActionInputs = true
			continue
		}
		if inActionInputs {
			if match := actionInput.FindStringSubmatch(line); match != nil {
				if !strings.Contains(workflowDoc, "`"+match[1]+"`") {
					t.Errorf("docs/workflows.md is missing composite action input %s", match[1])
				}
			}
		}
	}

	releaseDoc := readContractFile(t, root, "docs/release.md")
	requireText(t, "docs/release.md", releaseDoc,
		"ci-report-viewer-<tag>.tar.gz",
		"ci-report-viewer-<tag>.tar.gz.sha256",
		"ci-report-cli-<tag>-linux-amd64.tar.gz",
		"ci-report-cli-<tag>-linux-amd64.tar.gz.sha256",
		"removed after `v0.8.0`",
		"four `ci-report` assets",
		"version.json",
		"manifestSchemaVersion",
		"sha256sum -c",
	)
	rejectText(t, "docs/release.md", releaseDoc,
		"scripts/package-sonar-local.sh",
		"sonar-local-<tag>-<platform>.tar.gz",
		"sonar-local --version",
	)

	readme := readContractFile(t, root, "README.md")
	for _, heading := range []string{"## Architecture", "## Prerequisites", "## Installation", "## Quick start", "## Documentation"} {
		if !strings.Contains(readme, heading) {
			t.Errorf("README.md is missing %q", heading)
		}
	}
	requireText(t, "README.md", readme, "consumer-managed deployment", "reusable-publish.yml")

	webReadme := readContractFile(t, root, "web/README.md")
	requireText(t, "web/README.md", webReadme,
		"Dashboard contract",
		"Expected screenshot coverage",
		"manifest.json",
		"dashboard.json",
		"version.json",
		"ci-screenshot-report-theme",
	)

	migration := readContractFile(t, root, "docs/migration.md")
	requireText(t, "docs/migration.md", migration,
		"examples/consumer-repo",
		"reusable-publish.yml",
		"existing_site_artifact_name",
		"ci_report_version",
		"max_prs",
		"Removal of standalone sonar-local",
		"v0.8.0",
		"no future release publishes",
		"report_config",
	)

	exampleReadme := readContractFile(t, root, "examples/consumer-repo/README.md")
	requireText(t, "examples/consumer-repo/README.md", exampleReadme,
		"CI_REPORT_VERSION",
		"reusable-publish.yml",
		"pages: write",
		"expected-coverage.json",
	)

	legacyTokens := []string{
		"memory" + "well",
		"mem" + "well",
		"apps/" + "ci-dashboard",
	}
	for relative, content := range map[string]string{
		"README.md":                        readme,
		"docs/cli.md":                      cliDoc,
		"docs/workflows.md":                workflowDoc,
		"docs/release.md":                  releaseDoc,
		"docs/migration.md":                migration,
		"web/README.md":                    webReadme,
		"AGENTS.md":                        readContractFile(t, root, "AGENTS.md"),
		"CONTRIBUTING.md":                  readContractFile(t, root, "CONTRIBUTING.md"),
		"examples/consumer-repo/README.md": exampleReadme,
	} {
		lower := strings.ToLower(content)
		for _, token := range legacyTokens {
			if strings.Contains(lower, token) {
				t.Errorf("%s contains removed repository-specific assumptions", relative)
			}
		}
		if strings.Contains(content, "@"+"latest") {
			t.Errorf("%s contains a floating latest reference", relative)
		}
	}
}

func TestExampleConsumerFilesArePresentAndIndependent(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	for _, relative := range []string{
		"examples/consumer-repo/.github/workflows/ci-report.yml",
		"examples/consumer-repo/.github/workflows/minimal-report.yml",
		"examples/consumer-repo/.github/ci-report/expected-coverage.json",
		"examples/consumer-repo/.github/ci-report/dashboard.json",
		"examples/consumer-repo/.github/ci-report/report-config.json",
		"examples/consumer-repo/.github/ci-report/retention-report-config.json",
		"examples/consumer-repo/scripts/generate-example-screenshots.sh",
		"examples/consumer-repo/README.md",
	} {
		if _, err := os.Stat(filepath.Join(root, relative)); err != nil {
			t.Errorf("example consumer file missing: %s: %v", relative, err)
		}
	}
}

func TestMinimalConsumerExampleAndProgressiveConfig(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	minimal := readContractFile(t, root, "examples/consumer-repo/.github/workflows/minimal-report.yml")
	requireText(t, "minimal example workflow", minimal,
		"on:",
		"workflow_run:",
		"workflows: [ci]",
		"types: [completed]",
		"permissions:\n      contents: read\n      actions: read\n      checks: read",
		"uses: peterjokumsen/ci-reporting/.github/workflows/reusable-report.yml@v0.5.0",
	)
	rejectText(t, "minimal example workflow", minimal,
		"@latest",
		"actions/checkout",
		"scripts/",
		"secrets.",
		"pages: write",
		"id-token: write",
	)

	configText := readContractFile(t, root, "examples/consumer-repo/.github/ci-report/report-config.json")
	config, err := reporting.ParseConfig([]byte(configText))
	if err != nil {
		t.Fatalf("example report-config.json is invalid: %v", err)
	}
	if len(config.Artifacts) == 0 || len(config.Tests) == 0 || len(config.Coverage) == 0 || config.Sonar == nil || config.Visual == nil || len(config.Extension) == 0 {
		t.Fatalf("example report config should demonstrate progressive features: %+v", config)
	}
	retentionConfigText := readContractFile(t, root, "examples/consumer-repo/.github/ci-report/retention-report-config.json")
	retentionConfig, err := reporting.ParseConfig([]byte(retentionConfigText))
	if err != nil {
		t.Fatalf("example retention-report-config.json is invalid: %v", err)
	}
	if retentionConfig.Visual == nil || retentionConfig.Visual.Scope != "affected" {
		t.Fatalf("retention example should demonstrate affected visual scope: %+v", retentionConfig.Visual)
	}

	exampleReadme := readContractFile(t, root, "examples/consumer-repo/README.md")
	requireText(t, "examples/consumer-repo/README.md", exampleReadme,
		"minimal-report.yml",
		"report-config.json",
		"Minimal workflow",
		"Progressive enhancements",
		"Advanced prebuilt-report path",
		"R0",
		"Before/after caller complexity",
	)
	migration := readContractFile(t, root, "docs/migration.md")
	requireText(t, "docs/migration.md", migration,
		"reusable-report.yml@v0.5.0",
		"report_config_artifact_name",
		"trusted_branch",
		"R0",
		"post-release",
	)
	readme := readContractFile(t, root, "README.md")
	requireText(t, "README.md", readme,
		"reusable-report.yml@v0.5.0",
		"post-release validation",
		"Progressive enhancements",
		"R0",
		"docs/dogfooding.md",
	)
}

func TestREADMEWorkflowBadges(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	readme := readContractFile(t, root, "README.md")
	for _, workflow := range []string{
		"ci.yml", "dogfood.yml", "release.yml", "publish-release.yml",
	} {
		base := "https://github.com/peterjokumsen/ci-reporting/actions/workflows/" + workflow
		requireText(t, "README.md", readme, base+"/badge.svg?branch=main", "]("+base+")")
	}
}

func TestTroubleshootingDocumentsStatesDiagnosticsAndReplay(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	troubleshooting := readContractFile(t, root, "docs/troubleshooting.md")
	requireText(t, "docs/troubleshooting.md", troubleshooting,
		"Source CI conclusion",
		"Report generation state",
		"Evidence completeness",
		"`report_state`",
		"`evidence_completeness`",
		"`assembly_state`",
		"`report_artifact_status`",
		"`site_artifact_status`",
		"`dashboard.reportingStatus`",
		"no-affected",
		"Rerun attempt N",
		"Missing or expired optional artifact",
		"Malformed optional evidence",
		"Fail closed",
		"Bounded retries",
		"Non-retryable",
		"Exact-attempt replay",
		"run_id",
		"run_attempt",
		"never changes, masks",
	)
	workflows := readContractFile(t, root, "docs/workflows.md")
	requireText(t, "docs/workflows.md", workflows,
		"`evidence_completeness`",
		"Evidence completeness",
	)
	summary := readContractFile(t, root, ".github/workflows/reusable-report.yml")
	requireText(t, "reusable-report.yml", summary,
		"evidence_completeness",
		"Attention diagnostics:",
		"Replay exact evidence without rerunning source CI",
		"docs/troubleshooting.md",
	)
}
