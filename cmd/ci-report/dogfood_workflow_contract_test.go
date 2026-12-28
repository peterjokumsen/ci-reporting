package main

import (
	"regexp"
	"strings"
	"testing"
)

func TestCIWorkflowEvidenceAndGateContracts(t *testing.T) {
	root := repoRoot(t)
	workflow := readContractFile(t, root, ".github/workflows/ci.yml")
	requireText(t, "ci.yml", workflow,
		"go test ./... -json -covermode=atomic -coverprofile=coverage.out | tee go-test.json",
		"name: go-test-results",
		"name: web-test-results",
		"name: e2e-results",
		"name: viewer-screenshots",
		"name: dogfood-config",
		"name: report-config",
		"path: internal/dogfood/config.json",
		"name: candidate-tools",
		"name: candidate-viewer",
		"dist/candidate/ci-report",
		"if: always()",
		"retention-days: 14",
		"retention-days: 30",
		"if-no-files-found: warn",
	)
	rejectText(t, "ci.yml", workflow,
		"dogfood-report.yml",
		"dogfood-released.yml",
	)
	if !strings.Contains(workflow, "ci-success:") ||
		!strings.Contains(workflow, "needs: [build, go-format, web, sonar, e2e]") {
		t.Fatal("ci-success required gate must keep its authoritative job dependencies")
	}
	if strings.Contains(workflow, "needs: [ci-success") || strings.Contains(workflow, "name: dogfood-report") {
		t.Fatal("ci-success and authoritative jobs must not depend on dogfood reporting")
	}
}

var topLevelPermissions = regexp.MustCompile(`(?m)^permissions:`)

func TestDogfoodReportWorkflowContracts(t *testing.T) {
	root := repoRoot(t)
	workflow := readContractFile(t, root, ".github/workflows/dogfood-report.yml")
	requireText(t, "dogfood-report.yml", workflow,
		"name: dogfood-report",
		"run-name: Dogfood source report (",
		"github.event.workflow_run.event || github.event_name",
		"github.event.workflow_run.display_title",
		"format('CI run {0}', inputs.run_id)",
		"'scheduled main CI run'",
		"workflow_run:",
		"workflows: [ci]",
		"types: [completed]",
		"schedule:",
		"cron: '23 3 * * *'",
		"workflow_dispatch:",
		"permissions:\n      contents: read\n      actions: read",
		"permissions:\n      contents: read\n      actions: read\n      checks: read\n      pull-requests: read",
		"persist-credentials: false",
		"scripts/resolve-dogfood-source.sh",
		"scripts/fetch-ci-artifacts.sh",
		"scripts/fetch-sonar-evidence.sh",
		"scripts/write-dogfood-context.sh",
		"scripts/resolve-pages-snapshot.sh",
		"go build -o dist/tools/ci-dogfood ./cmd/ci-dogfood",
		"evidence/candidate-tools/ci-report",
		"evidence/candidate-viewer",
		"--artifact-name viewer-screenshots",
		"--branch main",
		"--exclude-run-id \"$RUN_ID\"",
		"--baseline-label",
		"compare",
		"visual",
		"--capture-result",
		"--compare-result",
		"dashboard --evidence evidence",
		"--lane source",
		"assemble",
		"--kind pr --pr-number \"$PR_NUMBER\"",
		"--kind nightly",
		"name: ci-report-source-pr-${{ needs.resolve.outputs.pr_number }}",
		"name: ci-report-source-site-pr-${{ needs.resolve.outputs.pr_number }}",
		"name: ci-report-source-report",
		"name: ci-report-source-site",
		"name: ci-report-source-dashboard",
		"retention-days: 7",
		"retention-days: 14",
		"if-no-files-found: error",
		"GH_TOKEN: ${{ github.token }}",
		"GITHUB_STEP_SUMMARY",
		"artifact-only",
		"run artifacts",
		"publish-pages:",
		"needs: [resolve, source-report]",
		"needs.source-report.outputs.report_state == 'built'",
		"needs.resolve.outputs.trusted == 'true'",
		"needs.resolve.outputs.conclusion == 'success'",
		"github.ref == 'refs/heads/main'",
		"permissions:\n      contents: read\n      actions: read\n      pages: write\n      id-token: write",
		"environment:\n      name: github-pages\n      url: ${{ steps.deployment.outputs.page_url }}",
		"concurrency:\n      group: ci-report-pages-publish\n      cancel-in-progress: false",
		"actions/download-artifact@9000827ccba6bdab643e8b6fd33ac0654aef8333",
		"run-id: ${{ steps.snapshot.outputs.snapshot_run_id }}",
		"gh run download \"$SOURCE_RUN_ID\" --repo \"$GITHUB_REPOSITORY\" --name candidate-tools --dir dist/candidate",
		"chmod +x dist/candidate/ci-report",
		"name: ci-report-pages-snapshot",
		"--site dist/existing-site",
		"test -f dist/site/nightly/index.html",
		"test -f dist/existing-site/index.html",
		"dist/existing-site/pr",
		"-type l",
		"actions/configure-pages@45bfe0192ca1faeb007ade9deae92b16b8254a0d",
		"actions/upload-pages-artifact@184611a949513b20f61dfa428290541c8711cfdf",
		"actions/deploy-pages@368f82528645a54fb793d4d04e342629a3f51346",
		"Deployed report:",
		"nightly report",
		"Existing trusted snapshot:",
		"PR reports remain artifact-only",
		"report workflow trigger",
	)
	rejectText(t, "dogfood-report.yml", workflow,
		"pull_request_target",
		"secrets.",
		"contents: write",
		"actions: write",
		"ref: ${{ github.event.workflow_run",
		"github.event.workflow_run.head_sha",
		"@latest",
	)
	permissionParts := strings.Split(workflow, "  publish-pages:")
	if len(permissionParts) != 2 {
		t.Fatal("dogfood-report.yml must define a separate publish-pages job")
	}
	sourcePart := permissionParts[0]
	checkoutRef := regexp.MustCompile(`(?m)^\s+ref:\s*`)
	if checkoutRef.MatchString(sourcePart) {
		t.Fatal("source-report must not check out pull request refs")
	}
	if strings.Contains(sourcePart, "pages: write") || strings.Contains(sourcePart, "id-token: write") {
		t.Fatal("Pages permissions must be limited to the trusted publish-pages job")
	}
	if checkoutRef.MatchString(workflow) {
		t.Fatal("dogfood-report must not check out event-specific refs")
	}
	uploads := strings.Count(workflow, "uses: actions/upload-artifact@")
	retentions := strings.Count(workflow, "retention-days:")
	if uploads == 0 || uploads != retentions {
		t.Fatalf("every dogfood-report upload must have explicit retention-days: uploads=%d retentions=%d", uploads, retentions)
	}
	if topLevelPermissions.MatchString(workflow) {
		t.Fatal("workflow-level permissions must be moved to individual jobs")
	}
	baselineStep := workflowStepBlock(t, workflow, "Select baseline, compare and build source report")
	requireText(t, "dogfood-report baseline step", baselineStep, "GH_TOKEN: ${{ github.token }}", "\"$candidate_cli\" baseline \\")
}

func TestDogfoodReleasedWorkflowContracts(t *testing.T) {
	root := repoRoot(t)
	workflow := readContractFile(t, root, ".github/workflows/dogfood-released.yml")
	tagPattern := regexp.MustCompile(`CI_REPORT_VERSION: (v[0-9]+\.[0-9]+\.[0-9]+)`)
	match := tagPattern.FindStringSubmatch(workflow)
	if match == nil {
		t.Fatal("dogfood-released.yml must pin CI_REPORT_VERSION to an exact semantic tag")
	}
	tag := match[1]
	requireText(t, "dogfood-released.yml", workflow,
		"name: dogfood-released",
		"run-name: Dogfood released report (",
		"github.event.workflow_run.event || github.event_name",
		"github.event.workflow_run.display_title",
		"format('CI run {0}', inputs.run_id)",
		"workflow_run:",
		"workflows: [ci]",
		"github.event.workflow_run.event == 'push'",
		"github.event.workflow_run.head_branch == 'main'",
		"github.event.workflow_run.conclusion == 'success'",
		"scripts/resolve-dogfood-source.sh",
		"scripts/check-release-availability.sh",
		"scripts/verify-release-assets.sh",
		"scripts/fetch-ci-artifacts.sh",
		"scripts/fetch-sonar-evidence.sh",
		"scripts/write-dogfood-context.sh",
		"SKIP_CANDIDATE_ARTIFACTS: 'true'",
		"gh release download \"$tag\"",
		"ci-report-viewer-${tag}.tar.gz",
		"ci-report-cli-${tag}-linux-amd64.tar.gz",
		"manifestSchemaVersion == 1",
		"dist/release/cli/ci-report",
		"dist/release/viewer",
		"ci-dogfood",
		"--app-dir \"$viewer\"",
		"--lane released",
		"--release-tag \"$tag\"",
		"uses: peterjokumsen/ci-reporting/.github/workflows/reusable-publish.yml@"+tag,
		"ci_report_version: "+tag,
		"ci-report-released-${{ needs.prepare.outputs.release_tag }}-report",
		"ci-report-released-${{ needs.prepare.outputs.release_tag }}-site",
		"retention-days: 14",
		"available: ${{ steps.release.outputs.available }}",
		"BLOCKED:",
		"no fallback to candidate source or floating latest was used",
	)
	rejectText(t, "dogfood-released.yml", workflow,
		"pull_request_target",
		"secrets.",
		"pages: write",
		"id-token: write",
		"contents: write",
		"actions: write",
		"candidate-tools",
		"candidate-viewer",
		"go run ./cmd/ci-report",
		"@latest",
		"gh release upload",
		"gh release edit",
		"gh release create",
		"--clobber",
	)
	if !strings.Contains(workflow, "CI_REPORT_VERSION: "+tag) {
		t.Fatalf("workflow must pin exact tag %s", tag)
	}
	if strings.Count(workflow, "permissions:\n      contents: read\n      actions: read") < 1 {
		t.Fatal("released jobs must use read-only permissions")
	}
	if topLevelPermissions.MatchString(workflow) {
		t.Fatal("workflow-level permissions must be moved to individual jobs")
	}
	releasedBaselineStep := workflowStepBlock(t, workflow, "Build released-version report")
	requireText(t, "dogfood-released baseline step", releasedBaselineStep, "GH_TOKEN: ${{ github.token }}", "baseline \\")
}

// workflowStepBlock returns the YAML block for one named step so environment
// contracts can be asserted without matching unrelated steps.
func workflowStepBlock(t *testing.T, workflow, stepName string) string {
	t.Helper()
	lines := strings.Split(workflow, "\n")
	marker := "- name: " + stepName
	start := -1
	indent := 0
	for index, line := range lines {
		if strings.TrimSpace(line) == marker {
			start = index
			indent = len(line) - len(strings.TrimLeft(line, " "))
			break
		}
	}
	if start < 0 {
		t.Fatalf("workflow step %q not found", stepName)
	}
	var block []string
	for index := start; index < len(lines); index++ {
		if index > start {
			trimmed := strings.TrimSpace(lines[index])
			if strings.HasPrefix(trimmed, "- name:") || strings.HasPrefix(trimmed, "- uses:") {
				stepIndent := len(lines[index]) - len(strings.TrimLeft(lines[index], " "))
				if stepIndent <= indent {
					break
				}
			}
		}
		block = append(block, lines[index])
	}
	return strings.Join(block, "\n")
}

func TestDogfoodDocumentationContracts(t *testing.T) {
	root := repoRoot(t)
	doc := readContractFile(t, root, "docs/dogfooding.md")
	requireText(t, "docs/dogfooding.md", doc,
		"dogfood-report.yml",
		"dogfood-released.yml",
		"ci-dogfood",
		"dashboard.json",
		"viewer-screenshots",
		"expected-coverage.json",
		"ci-report baseline",
		"ci-report compare",
		"v0.1.0",
		"reusable-publish.yml@v0.1.0",
		"artifact-only",
		"blocked summary",
		"no fallback",
		"publish-pages",
		"ci-report-pages-snapshot",
		"14 days",
		"7 days",
		"main` CI push run",
		"expired snapshots",
		"gh workflow run dogfood-report.yml",
		"GitHub Actions",
		"public visibility",
		"pull_request_target",
		"GH_TOKEN",
		"baseline-query-failed",
	)
	releaseDoc := readContractFile(t, root, "docs/release.md")
	requireText(t, "docs/release.md", releaseDoc,
		"dogfood-released.yml",
		"ci_report_version",
		"v0.1.0",
		"blocked",
	)
	readme := readContractFile(t, root, "README.md")
	requireText(t, "README.md", readme, "docs/dogfooding.md")
}

func TestMinimalAndRichDogfoodWorkflowContracts(t *testing.T) {
	root := repoRoot(t)
	minimal := readContractFile(t, root, ".github/workflows/dogfood-minimal.yml")
	requireText(t, "dogfood-minimal.yml", minimal,
		"name: dogfood-minimal",
		"run-name: Dogfood minimal report (",
		"github.event.workflow_run.event || github.event_name",
		"github.event.workflow_run.display_title",
		"format('CI run {0}', inputs.run_id)",
		"workflow_run:",
		"workflows: [ci]",
		"types: [completed]",
		"workflow_dispatch:",
		"permissions:\n      contents: read\n      actions: read\n      checks: read",
		"uses: ./.github/workflows/reusable-report.yml",
		"pre_release_tooling_run_id: auto",
		"run_id: ${{ inputs.run_id || '' }}",
		"run_attempt: ${{ inputs.run_attempt || '' }}",
		"pre-release candidate",
		"pinned-release consumer smoke test",
	)
	rejectText(t, "dogfood-minimal.yml", minimal,
		"actions/checkout",
		"scripts/",
		"ci-dogfood",
		"fetch-ci-artifacts",
		"report_config",
		"secrets.",
		"pages: write",
		"id-token: write",
		"contents: write",
		"actions: write",
		"@latest",
	)
	if strings.Count(minimal, "pre_release_tooling_run_id: auto") != 1 {
		t.Fatal("minimal lane must explicitly request trusted pre-release candidate tooling, never source PR artifacts")
	}
	rejectText(t, "dogfood-minimal.yml", minimal, "pre_release_tooling_run_id: ${{ github.event.workflow_run.id", "pre_release_tooling_run_id: ${{ inputs.run_id")

	rich := readContractFile(t, root, ".github/workflows/dogfood-rich.yml")
	rejectText(t, "dogfood-rich.yml", rich, "pre_release_tooling_run_id: ${{ inputs.run_id")
	requireText(t, "dogfood-rich.yml", rich,
		"name: dogfood-rich",
		"run-name: Dogfood rich report (",
		"github.event.workflow_run.event || github.event_name",
		"format('CI run {0}', inputs.run_id)",
		"workflow_dispatch:",
		"permissions:\n      contents: read\n      actions: read\n      checks: read",
		"uses: ./.github/workflows/reusable-report.yml",
		"pre_release_tooling_run_id: auto",
		"report_config_artifact_name: report-config",
		"report_artifact_name: ci-report-rich-report",
		"site_artifact_name: ci-report-rich-site",
		"Opt-in rich dogfooding lane",
	)
	rejectText(t, "dogfood-rich.yml", rich,
		"workflow_run:",
		"schedule:",
		"actions/checkout",
		"scripts/",
		"ci-dogfood",
		"fetch-ci-artifacts",
		"secrets.",
		"pages: write",
		"id-token: write",
		"@latest",
	)

	doc := readContractFile(t, root, "docs/dogfooding.md")
	requireText(t, "docs/dogfooding.md", doc,
		"dogfood-minimal.yml",
		"dogfood-rich.yml",
		"reusable-report.yml",
		"pre-release candidate tooling",
		"pinned-release consumer smoke test",
		"report-config",
		"post-release",
		"Post-release live validation requirement",
	)
}
