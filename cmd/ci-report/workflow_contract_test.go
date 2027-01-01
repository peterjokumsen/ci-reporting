package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func readContractFile(t *testing.T, root, relative string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, relative))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func requireText(t *testing.T, name, content string, required ...string) {
	t.Helper()
	for _, value := range required {
		if !strings.Contains(content, value) {
			t.Errorf("%s missing required text %q", name, value)
		}
	}
}

func rejectText(t *testing.T, name, content string, forbidden ...string) {
	t.Helper()
	for _, value := range forbidden {
		if strings.Contains(content, value) {
			t.Errorf("%s must not contain %q", name, value)
		}
	}
}

func TestPublishingWorkflowContracts(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	reusable := readContractFile(t, root, ".github/workflows/reusable-publish.yml")
	rejectText(t, "reusable-publish.yml", reusable, "publish_pages", "@"+"latest", "actions/checkout", "gh release view")
	requireText(t, "reusable-publish.yml", reusable,
		"JOB_WORKFLOW_SHA: ${{ job.workflow_sha }}",
		"releases/tags/",
		"report_artifact_name",
		"report_dir",
		"output_dir",
		"site_artifact_name",
		"existing_site_artifact_name",
		"existing_site_run_id",
		"existing_site_dir",
		"ci_report_version",
		"max_prs",
		"actions/download-artifact@9000827ccba6bdab643e8b6fd33ac0654aef8333",
		"name: ${{ inputs.report_artifact_name }}",
		"path: ${{ inputs.report_dir }}",
		"name: ${{ inputs.site_artifact_name }}",
		"path: ${{ inputs.output_dir }}",
		"scripts/archive-verification.sh",
		"mismatched workflow/tooling versions",
		"verify_release_metadata",
		"download_release_asset_by_name",
		"verify_checksum_file",
		"extract_cli_archive",
		"ci-report-cli-${CI_REPORT_VERSION}-linux-amd64.tar.gz",
		"env -i PATH=/usr/bin:/bin",
		"ci-report version",
		"--site",
		"--max-prs",
		"--pr-number",
		"--run-url",
		"--updated-at",
		"retain_visual_evidence",
		"retire_visual_projects",
		"max_retained_projects",
		"max_retained_age_days",
		"snapshot_unavailable_reason",
		"--retain-visual",
		"--retire-project",
		"site_artifact_name: ${{ steps.metadata.outputs.site_artifact_name }}",
	)

	action := readContractFile(t, root, ".github/actions/publish-report/action.yml")
	rejectText(t, "publish-report action", action, "@"+"latest", "publish_pages")
	requireText(t, "publish-report action", action,
		"cli-version",
		"existing-site-dir",
		"max-prs",
		"pr-number",
		"run-url",
		"updated-at",
		"retain-visual-evidence",
		"retire-visual-projects",
		"max-retained-projects",
		"max-retained-age-days",
		"snapshot-unavailable-reason",
		"--retain-visual",
		"--retire-project",
		"ci-report version",
		"--site",
		"--max-prs",
	)

	release := readContractFile(t, root, ".github/workflows/publish-release.yml")
	rejectText(t, "publish-release.yml", release,
		"@"+"latest",
		"gh release view",
		"gh release upload",
		"gh release edit",
		"--clobber",
		"package-sonar-local.sh",
	)
	requireText(t, "publish-release.yml", release,
		"scripts/package-viewer.sh",
		"scripts/verify-release-assets.sh",
		"Unsupported release asset contract for packaging",
		"cmd/ci-release verify",
		"mismatches stable tag",
		"internal/version.Version",
		"ci-report-cli-${RELEASE_TAG}-linux-amd64.tar.gz",
		"go test ./...",
		"pnpm test --watch=false",
		"cmd/ci-release plan",
		"cmd/ci-release publish",
		"path: orchestration",
		"path: source",
		"steps.target.outputs.sha",
		"git -C source rev-parse HEAD",
		"checks: read",
		"release_id:",
	)
}

func TestReleaseAutomationContracts(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	release := readContractFile(t, root, ".github/workflows/release.yml")
	requireText(t, "release.yml", release,
		"run-name: Release automation",
		"workflow_run:",
		"googleapis/release-please-action@",
		"actions/create-github-app-token@",
		"client-id: ${{ secrets.RELEASE_APP_ID }}",
		"secrets.RELEASE_APP_PRIVATE_KEY",
		"release-please-config.json",
		".release-please-manifest.json",
		"dispatches",
		"client_payload",
		"publish-release",
		"repos/${repo}/releases?per_page=100&page=${page}",
		"repos/${repo}/git/ref/tags/${tag}",
		"repos/${repo}/git/tags/${object_sha}",
		`client_payload: {release_id: $release_id, tag: $tag, sha: $sha}`,
		".draft == true and .prerelease == false",
	)
	rejectText(t, "release.yml", release,
		"app-id:",
		"actions/checkout",
		"workflow_dispatch:",
		"softprops/action-gh-release",
		"tags:\n      - 'v*'",
		"release_created",
	)

	publish := readContractFile(t, root, ".github/workflows/publish-release.yml")
	requireText(t, "publish-release.yml", publish,
		"run-name: Publish release",
		"repository_dispatch:",
		"workflow_dispatch:",
		"actions/checkout@",
		"steps.target.outputs.mode",
		"steps.target.outputs.release_id",
		"steps.target.outputs.prerelease",
		"checks: read",
	)
	rejectText(t, "publish-release.yml", publish,
		"workflow_run:",
		"softprops/action-gh-release",
		"tags:\n      - 'v*'",
		"gh release view",
		"release_created",
	)

	config := readContractFile(t, root, "release-please-config.json")
	requireText(t, "release-please-config.json", config,
		`"release-type": "go"`,
		`"include-component-in-tag": false`,
		`"bump-minor-pre-major": true`,
		`"draft": true`,
		`"force-tag-creation": true`,
		`"initial-version": "0.1.0"`,
		`"web/package.json"`,
		`"jsonpath": "$.version"`,
		`"internal/version/version.go"`,
		`"type": "generic"`,
	)
	manifest := readContractFile(t, root, ".release-please-manifest.json")
	var manifestVersions map[string]string
	if err := json.Unmarshal([]byte(manifest), &manifestVersions); err != nil {
		t.Fatalf(".release-please-manifest.json is not valid JSON: %v", err)
	}
	version, ok := manifestVersions["."]
	if !ok {
		t.Fatal(".release-please-manifest.json is missing the root package version")
	}
	if !regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`).MatchString(version) {
		t.Errorf(".release-please-manifest.json root version is not semantic: %q", version)
	}

	versionFile := readContractFile(t, root, "internal/version/version.go")
	requireText(t, "internal/version/version.go", versionFile,
		"x-release-please-version",
		`const FallbackVersion = "v`+version+`"`,
	)

	packageJSON := readContractFile(t, root, "web/package.json")
	var webPackage struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal([]byte(packageJSON), &webPackage); err != nil {
		t.Fatalf("web/package.json is not valid JSON: %v", err)
	}
	if webPackage.Version != version {
		t.Errorf("web/package.json version = %q, want manifest version %q", webPackage.Version, version)
	}
}

func TestConsumerExampleContracts(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	workflow := readContractFile(t, root, "examples/consumer-repo/.github/workflows/ci-report.yml")
	rejectText(t, "consumer example workflow", workflow, "@"+"latest", "publish_pages")
	requireText(t, "consumer example workflow", workflow,
		"CI_REPORT_VERSION: v0.5.0",
		"ci-report version",
		"gh release download",
		"ci-report-cli-${CI_REPORT_VERSION}-linux-amd64.tar.gz",
		"sha256sum -c",
		"ci-report-viewer-${CI_REPORT_VERSION}.tar.gz",
		"sha256sum -c",
		"tar -xzf",
		"ci-report build",
		"--app-dir dist/viewer",
		"--expected-coverage .github/ci-report/expected-coverage.json",
		"actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9",
		"name: ci-report",
		"path: dist/ci-report/report/",
		"uses: peterjokumsen/ci-reporting/.github/workflows/reusable-publish.yml@v0.5.0",
		"report_artifact_name: ci-report",
		"existing_site_artifact_name",
		"existing_site_run_id",
		"max_prs: '5'",
		"ci_report_version: v0.5.0",
		"actions/configure-pages@45bfe0192ca1faeb007ade9deae92b16b8254a0d",
		"actions/upload-pages-artifact@184611a949513b20f61dfa428290541c8711cfdf",
		"actions/deploy-pages@368f82528645a54fb793d4d04e342629a3f51346",
		"permissions:\n      pages: write\n      id-token: write",
	)
	expected := readContractFile(t, root, "examples/consumer-repo/.github/ci-report/expected-coverage.json")
	requireText(t, "example expected coverage", expected, `"consumer-web"`, `"desktop-chrome"`)
	dashboard := readContractFile(t, root, "examples/consumer-repo/.github/ci-report/dashboard.json")
	requireText(t, "example dashboard", dashboard, `"example-org/example-app"`, `"ci-dashboard-report"`, `"consumer-web"`)
	if _, err := os.Stat(filepath.Join(root, "examples/consumer-repo/scripts/generate-example-screenshots.sh")); err != nil {
		t.Fatalf("example screenshot script missing: %v", err)
	}
}

func TestNodeActionsTargetNode24(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	for _, relative := range []string{
		".github/workflows/ci.yml",
		".github/workflows/publish-release.yml",
	} {
		workflow := readContractFile(t, root, relative)
		requireText(t, relative, workflow,
			"actions/setup-node@8fccf151e3ba8038c300f83b40c8fd1e94f9c5ce # v7.2.0",
			"pnpm/action-setup@73e46992e05b19abd31f2f3c20e0e7370d762115 # v6.1.1",
		)
		rejectText(t, relative, workflow,
			"actions/setup-node@49933ea5288caeca8642d1e84afbd3f7d6820020",
			"pnpm/action-setup@b906affcce14559ad1aafd4ab0e942779e9f58b1",
		)
	}
}

func TestWorkflowActionsArePinnedToCommitSHAs(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	paths := []string{
		".github/workflows/ci.yml",
		".github/workflows/release.yml",
		".github/workflows/publish-release.yml",
		".github/workflows/reusable-publish.yml",
		".github/workflows/reusable-report.yml",
		".github/workflows/dogfood.yml",
		".github/actions/publish-report/action.yml",
		"examples/consumer-repo/.github/workflows/ci-report.yml",
	}
	pinned := regexp.MustCompile(`@[0-9a-f]{40}$`)
	usesPattern := regexp.MustCompile(`uses:\s*([^\s#]+)`)
	for _, relative := range paths {
		content := readContractFile(t, root, relative)
		for number, line := range strings.Split(content, "\n") {
			match := usesPattern.FindStringSubmatch(line)
			if match == nil {
				continue
			}
			target := match[1]
			if strings.HasPrefix(target, "./") {
				continue
			}
			if strings.Contains(target, ".github/workflows/reusable-publish.yml@v") {
				continue
			}
			if !pinned.MatchString(target) {
				t.Errorf("%s:%d action reference is not pinned to a full commit SHA: %s", relative, number+1, target)
			}
		}
	}
}

func TestPublishReleaseWorkflowSkipsSourceWorkForVerifiedPublishedRelease(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	workflow := readContractFile(t, root, ".github/workflows/publish-release.yml")
	condition := "if: ${{ steps.target.outputs.mode != 'verify-published' }}"
	for _, step := range []string{
		"Checkout release commit",
		"Verify checked out release commit",
		"Build Go release sources",
		"Test Go release sources",
		"Install web dependencies",
		"Test web viewer",
		"Build web viewer",
		"Package and verify versioned release assets",
	} {
		block := workflowStepBlock(t, workflow, step)
		if !strings.Contains(block, condition) {
			t.Errorf("publish-release step %q must be skipped for verify-published:\n%s", step, block)
		}
	}
	for _, action := range []string{
		"uses: pnpm/action-setup@73e46992e05b19abd31f2f3c20e0e7370d762115",
		"uses: actions/setup-node@8fccf151e3ba8038c300f83b40c8fd1e94f9c5ce",
	} {
		index := strings.Index(workflow, action)
		if index < 0 {
			t.Fatalf("publish-release is missing pinned action %s", action)
		}
		next := workflow[index+len(action):]
		if end := strings.Index(next, "\n      - "); end >= 0 {
			next = next[:end]
		}
		if !strings.Contains(next, condition) {
			t.Errorf("publish-release action %s must be skipped for verify-published", action)
		}
	}
	publishStep := workflowStepBlock(t, workflow, "Publish verified release assets")
	if strings.Contains(publishStep, condition) {
		t.Fatal("publish/verify step must run for verify-published mode")
	}
	requireText(t, "publish-release publish step", publishStep,
		"RELEASE_MODE: ${{ steps.target.outputs.mode }}",
		"go run ./cmd/ci-release publish",
	)
}
