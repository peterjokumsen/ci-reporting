package main

import (
	"regexp"
	"strings"
	"testing"
)

func TestCIWorkflowEvidenceAndGateContracts(t *testing.T) {
	root := repoRoot(t)
	workflow := readContractFile(t, root, ".github/workflows/ci.yml")
	goCoverageScript := readContractFile(t, root, "scripts/prepare-go-coverage.sh")
	webCoverageScript := readContractFile(t, root, "scripts/prepare-web-coverage.sh")
	requireText(t, "scripts/prepare-go-coverage.sh", goCoverageScript,
		"go test ./... -json -covermode=atomic -coverprofile=\"$output\" | tee \"$json_output\"",
		"go test ./... -covermode=atomic -coverprofile=\"$output\"",
	)
	requireText(t, "scripts/prepare-web-coverage.sh", webCoverageScript,
		"pnpm test:coverage --watch=false",
		"web/coverage/ci-dashboard/lcov.info",
	)
	requireText(t, "ci.yml", workflow,
		"./scripts/prepare-go-coverage.sh coverage.out go-test.json",
		"./scripts/prepare-web-coverage.sh coverage-web.info",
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
	rejectText(t, "ci.yml", workflow, "workflows/dogfood.yml")
	if !strings.Contains(workflow, "ci-success:") ||
		!strings.Contains(workflow, "needs: [build, go-format, go-test, web, sonar, e2e]") {
		t.Fatal("ci-success required gate must keep its authoritative job dependencies")
	}
	if strings.Contains(workflow, "needs: [ci-success") || strings.Contains(workflow, "workflows/dogfood.yml") {
		t.Fatal("ci-success and authoritative jobs must not depend on dogfood reporting")
	}
}

func TestCIBuildAndGoTestJobsAreIndependent(t *testing.T) {
	root := repoRoot(t)
	workflow := readContractFile(t, root, ".github/workflows/ci.yml")
	build := workflowJobBlock(t, workflow, "build")
	requireText(t, "build job", build,
		"go mod verify",
		"go build ./...",
		"Build candidate CLI",
		"dist/candidate/ci-report",
		"name: candidate-tools",
		"if: always()",
		"retention-days: 14",
	)
	rejectText(t, "build job", build,
		"needs:",
		"prepare-go-coverage.sh",
		"go test",
		"go tool cover",
		"go vet",
		"name: go-coverage",
		"name: go-test-results",
	)
	goTest := workflowJobBlock(t, workflow, "go-test")
	requireText(t, "go-test job", goTest,
		"./scripts/prepare-go-coverage.sh coverage.out go-test.json",
		"go tool cover -func=coverage.out",
		"go vet ./...",
		"name: go-coverage",
		"path: coverage.out",
		"name: go-test-results",
		"path: go-test.json",
		"if: always()",
		"retention-days: 14",
	)
	rejectText(t, "go-test job", goTest,
		"needs:",
		"go mod verify",
		"go build ./...",
		"Build candidate CLI",
		"name: candidate-tools",
	)
	sonar := workflowJobBlock(t, workflow, "sonar")
	requireText(t, "sonar job", sonar, "needs: [go-test, web]")
	success := workflowJobBlock(t, workflow, "ci-success")
	requireText(t, "ci-success job", success,
		"if: always()",
		"needs: [build, go-format, go-test, web, sonar, e2e]",
		`if [ "${{ needs.build.result }}" != "success" ]`,
		`if [ "${{ needs.go-format.result }}" != "success" ]`,
		`if [ "${{ needs.go-test.result }}" != "success" ]`,
		`if [ "${{ needs.web.result }}" != "success" ]`,
		`if [ "${{ needs.sonar.result }}" != "success" ]`,
		`if [ "${{ needs.e2e.result }}" != "success" ]`,
	)
}

var topLevelPermissions = regexp.MustCompile(`(?m)^permissions:`)

// workflowJobBlock returns the YAML block for one top-level job.
func workflowJobBlock(t *testing.T, workflow, job string) string {
	t.Helper()
	lines := strings.Split(workflow, "\n")
	marker := "  " + job + ":"
	start := -1
	for index, line := range lines {
		if line == marker {
			start = index
			break
		}
	}
	if start < 0 {
		t.Fatalf("job %q not found", job)
	}
	var block []string
	for index := start + 1; index < len(lines); index++ {
		line := lines[index]
		if line != "" && !strings.HasPrefix(line, " ") {
			break
		}
		if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") && strings.HasSuffix(strings.TrimSpace(line), ":") {
			break
		}
		block = append(block, line)
	}
	return strings.Join(block, "\n")
}

func TestDogfoodWorkflowContracts(t *testing.T) {
	root := repoRoot(t)
	workflow := readContractFile(t, root, ".github/workflows/dogfood.yml")
	requireText(t, "dogfood.yml", workflow,
		"name: dogfood",
		"run-name: Dogfood report (",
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
		"concurrency:\n  group: dogfood-${{ github.event.workflow_run.id || inputs.run_id || github.run_id }}\n  cancel-in-progress: false",
		"permissions:\n      contents: read\n      actions: read",
		"permissions:\n      contents: read\n      actions: read\n      checks: read\n      pull-requests: read",
		"permissions:\n      contents: read\n      actions: read\n      checks: read",
		"permissions:\n      contents: read\n      actions: read\n      pages: write\n      id-token: write",
		"persist-credentials: false",
		"scripts/resolve-dogfood-source.sh",
		"scripts/fetch-ci-artifacts.sh",
		"scripts/fetch-sonar-evidence.sh",
		"scripts/write-dogfood-context.sh",
		"scripts/resolve-pages-snapshot.sh",
		"--current evidence/viewer-screenshots",
		"--retain-visual --max-retained-projects 50 --max-retained-age-days 30",
		"--snapshot-unavailable-reason expired-snapshot",
		"scripts/check-release-availability.sh",
		"scripts/archive-verification.sh",
		"verify_release_metadata",
		"download_release_asset_by_name",
		"extract_viewer_archive",
		"extract_cli_archive",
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
		"environment:\n      name: github-pages\n      url: ${{ steps.deployment.outputs.page_url }}",
		"concurrency:\n      group: ci-report-pages-publish\n      cancel-in-progress: false",
		"actions/download-artifact@9000827ccba6bdab643e8b6fd33ac0654aef8333",
		"run-id: ${{ steps.snapshot.outputs.snapshot_run_id }}",
		"artifact-ids: ${{ steps.snapshot.outputs.snapshot_artifact_id }}",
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
	rejectText(t, "dogfood.yml", workflow,
		"pull_request_target",
		"secrets.",
		"contents: write",
		"actions: write",
		"ref: ${{ github.event.workflow_run",
		"github.event.workflow_run.head_sha",
		"@latest",
		"gh release upload",
		"gh release edit",
		"gh release create",
		"--clobber",
	)
	if topLevelPermissions.MatchString(workflow) {
		t.Fatal("workflow-level permissions must be moved to individual jobs")
	}
	checkoutRef := regexp.MustCompile(`(?m)^\s+ref:\s*`)
	if checkoutRef.MatchString(workflow) {
		t.Fatal("dogfood must not check out event-specific refs")
	}
	snapshotDownload := workflowStepBlock(t, workflow, "Download previous trusted Pages snapshot")
	requireText(t, "snapshot download", snapshotDownload, "artifact-ids: ${{ steps.snapshot.outputs.snapshot_artifact_id }}", "run-id: ${{ steps.snapshot.outputs.snapshot_run_id }}")
	rejectText(t, "snapshot download", snapshotDownload, "name: ci-report-pages-snapshot")
	uploads := strings.Count(workflow, "uses: actions/upload-artifact@")
	retentions := strings.Count(workflow, "retention-days:")
	if uploads == 0 || uploads != retentions {
		t.Fatalf("every dogfood upload must have explicit retention-days: uploads=%d retentions=%d", uploads, retentions)
	}

	pages := workflowJobBlock(t, workflow, "publish-pages")
	requireText(t, "publish-pages", pages, "pages: write", "id-token: write")
	for _, job := range []string{"resolve", "source-report", "prepare", "released-report", "released-publish", "released-summary", "report-minimal", "report-rich"} {
		block := workflowJobBlock(t, workflow, job)
		if strings.Contains(block, "pages: write") || strings.Contains(block, "id-token: write") {
			t.Fatalf("job %s must not have Pages/OIDC permissions", job)
		}
	}
	baselineStep := workflowStepBlock(t, workflow, "Select baseline, compare and build source report")
	requireText(t, "dogfood baseline step", baselineStep, "GH_TOKEN: ${{ github.token }}", "baseline_args=(baseline", "--source-run-id \"$RUN_ID\"", "--source-created-at \"$source_created_at\"", "--expected-coverage \"$expected_coverage_file\"", "--baseline-projects \"$baseline_projects\"")
}

func TestDogfoodReleasedLaneContracts(t *testing.T) {
	root := repoRoot(t)
	workflow := readContractFile(t, root, ".github/workflows/dogfood.yml")
	tagPattern := regexp.MustCompile(`CI_REPORT_VERSION: (v[0-9]+\.[0-9]+\.[0-9]+)`)
	match := tagPattern.FindStringSubmatch(workflow)
	if match == nil {
		t.Fatal("dogfood.yml must pin CI_REPORT_VERSION to an exact semantic tag")
	}
	tag := match[1]
	requireText(t, "dogfood.yml released lane", workflow,
		"CI_REPORT_VERSION: "+tag,
		"scripts/check-release-availability.sh",
		"scripts/archive-verification.sh",
		"SKIP_CANDIDATE_ARTIFACTS: 'true'",
		"verify_release_metadata",
		"download_release_asset_by_name",
		"extract_viewer_archive",
		"extract_cli_archive",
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
		"available: ${{ steps.release.outputs.available }}",
		"BLOCKED:",
		"no fallback to candidate source or floating latest was used",
		"needs.prepare.outputs.available == 'true'",
		"github.event.workflow_run.event == 'push'",
		"github.event.workflow_run.head_branch == 'main'",
		"github.event.workflow_run.conclusion == 'success'",
	)
	prepare := workflowJobBlock(t, workflow, "prepare")
	requireText(t, "prepare", prepare, "CI_REPORT_VERSION: "+tag, "scripts/check-release-availability.sh", "needs: resolve", "Reuse resolved source CI run")
	rejectText(t, "prepare", prepare, "scripts/resolve-dogfood-source.sh")
	released := workflowJobBlock(t, workflow, "released-report")
	rejectText(t, "released-report", released, "candidate-tools", "candidate-viewer")
	releasedBaselineStep := workflowStepBlock(t, released, "Build released-version report")
	requireText(t, "dogfood released baseline step", releasedBaselineStep, "GH_TOKEN: ${{ github.token }}", "baseline_args=(baseline", "--source-run-id \"$RUN_ID\"", "--source-created-at \"$source_created_at\"", "--expected-coverage \"$expected_coverage_file\"", "--baseline-projects \"$baseline_projects\"")
}

func TestDogfoodConsumerLaneContracts(t *testing.T) {
	root := repoRoot(t)
	workflow := readContractFile(t, root, ".github/workflows/dogfood.yml")
	requireText(t, "dogfood.yml consumer lanes", workflow,
		"lane:",
		"default: source",
		"          - source",
		"          - released",
		"          - minimal",
		"          - rich",
		"uses: ./.github/workflows/reusable-report.yml",
		"pre_release_tooling_run_id: auto",
		"run_id: ${{ inputs.run_id || '' }}",
		"run_attempt: ${{ inputs.run_attempt || '' }}",
		"report_config_artifact_name: report-config",
		"report_artifact_name: ci-report-rich-report",
		"site_artifact_name: ci-report-rich-site",
		"github.event_name == 'workflow_run' || (github.event_name == 'workflow_dispatch' && inputs.lane == 'minimal')",
		"github.event_name == 'workflow_dispatch' && inputs.lane == 'rich'",
		"if: ${{ always() && needs.prepare.result != 'skipped' }}",
		"PREPARE_RESULT: ${{ needs.prepare.result }}",
		"did not succeed",
	)
	for _, job := range []string{"report-minimal", "report-rich"} {
		block := workflowJobBlock(t, workflow, job)
		rejectText(t, job, block, "actions/checkout", "scripts/", "ci-dogfood", "fetch-ci-artifacts")
	}
}

func TestDogfoodTriggerMatrixContracts(t *testing.T) {
	root := repoRoot(t)
	workflow := readContractFile(t, root, ".github/workflows/dogfood.yml")
	for _, job := range []string{"resolve", "source-report", "prepare", "released-report", "released-publish", "released-summary", "publish-pages", "report-minimal", "report-rich"} {
		if !strings.Contains(workflow, "  "+job+":") {
			t.Errorf("dogfood.yml missing job %s", job)
		}
	}
	requireText(t, "dogfood.yml trigger matrix", workflow,
		"needs: resolve",
		"needs: [resolve, source-report]",
		"needs: prepare",
		"needs: [prepare, released-report]",
		"needs: [prepare, released-report, released-publish]",
		"needs.source-report.result == 'success'",
		"needs.source-report.outputs.report_state == 'built'",
		"needs.prepare.outputs.available == 'true'",
	)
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
		"dogfood.yml",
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
		"gh workflow run dogfood.yml",
		"GitHub Actions",
		"public visibility",
		"pull_request_target",
		"GH_TOKEN",
		"baseline-query-failed",
	)
	releaseDoc := readContractFile(t, root, "docs/release.md")
	requireText(t, "docs/release.md", releaseDoc,
		"dogfood.yml",
		"ci_report_version",
		"v0.1.0",
		"blocked",
	)
	readme := readContractFile(t, root, "README.md")
	requireText(t, "README.md", readme, "docs/dogfooding.md")
}
