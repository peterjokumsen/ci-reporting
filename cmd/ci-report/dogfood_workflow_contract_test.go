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
		"workflow_run:",
		"workflows: [ci]",
		"types: [completed]",
		"workflow_dispatch:",
		"permissions:\n      contents: read\n      actions: read",
		"permissions:\n      contents: read\n      actions: read\n      checks: read\n      pull-requests: read",
		"persist-credentials: false",
		"scripts/resolve-dogfood-source.sh",
		"scripts/fetch-ci-artifacts.sh",
		"scripts/fetch-sonar-evidence.sh",
		"scripts/write-dogfood-context.sh",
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
		"GITHUB_STEP_SUMMARY",
		"artifact-only",
		"run artifacts",
	)
	rejectText(t, "dogfood-report.yml", workflow,
		"pull_request_target",
		"secrets.",
		"pages: write",
		"id-token: write",
		"contents: write",
		"actions: write",
		"ref: ${{ github.event.workflow_run",
		"github.event.workflow_run.head_sha",
		"@latest",
	)
	if strings.Contains(workflow, "permissions:\n      contents: write") {
		t.Fatal("dogfood-report must not request write permissions")
	}
	uploads := strings.Count(workflow, "uses: actions/upload-artifact@")
	retentions := strings.Count(workflow, "retention-days:")
	if uploads == 0 || uploads != retentions {
		t.Fatalf("every dogfood-report upload must have explicit retention-days: uploads=%d retentions=%d", uploads, retentions)
	}
	if topLevelPermissions.MatchString(workflow) {
		t.Fatal("workflow-level permissions must be moved to individual jobs")
	}
	checkoutBlocks := strings.Count(workflow, "uses: actions/checkout@")
	if checkoutBlocks != 2 {
		t.Fatalf("expected trusted default-branch checkouts only, got %d", checkoutBlocks)
	}
	if strings.Contains(workflow, "ref:") {
		// Output names may contain head_ref/base_ref, but checkout must not
		// check out untrusted event refs. Check for git checkout refs only.
		checkoutRef := regexp.MustCompile(`uses: actions/checkout@[^\n]+\n(?:[ \t]+[^\n]*\n){0,4}?[ \t]+ref:`)
		if checkoutRef.MatchString(workflow) {
			t.Fatal("dogfood-report must not check out untrusted PR refs")
		}
	}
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
