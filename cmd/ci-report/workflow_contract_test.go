package main

import (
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
	root := repoRoot(t)
	reusable := readContractFile(t, root, ".github/workflows/reusable-publish.yml")
	rejectText(t, "reusable-publish.yml", reusable, "publish_pages", "@"+"latest", "actions/checkout")
	requireText(t, "reusable-publish.yml", reusable,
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
		"gh release download \"$CI_REPORT_VERSION\"",
		"ci-report-cli-${CI_REPORT_VERSION}-linux-amd64.tar.gz",
		"sha256sum -c",
		"ci-report version",
		"--site",
		"--max-prs",
		"--pr-number",
		"--run-url",
		"--updated-at",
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
		"ci-report version",
		"--site",
		"--max-prs",
	)

	release := readContractFile(t, root, ".github/workflows/publish-release.yml")
	rejectText(t, "publish-release.yml", release, "@"+"latest")
	requireText(t, "publish-release.yml", release,
		"scripts/package-viewer.sh",
		"scripts/verify-release-assets.sh",
		"internal/version.Version",
		"ci-report-cli-",
		"ci-report-cli-*.tar.gz",
		"ci-report-viewer-*.tar.gz",
		"ci-report-viewer-*.tar.gz.sha256",
		"go test ./...",
		"pnpm test --watch=false",
	)
}

func TestReleaseAutomationContracts(t *testing.T) {
	root := repoRoot(t)
	release := readContractFile(t, root, ".github/workflows/release.yml")
	requireText(t, "release.yml", release,
		"workflow_run:",
		"googleapis/release-please-action@",
		"actions/create-github-app-token@",
		"secrets.RELEASE_APP_ID",
		"secrets.RELEASE_APP_PRIVATE_KEY",
		"release-please-config.json",
		".release-please-manifest.json",
		"dispatches",
		"client_payload",
		"publish-release",
	)
	rejectText(t, "release.yml", release,
		"actions/checkout",
		"workflow_dispatch:",
		"softprops/action-gh-release",
		"tags:\n      - 'v*'",
	)

	publish := readContractFile(t, root, ".github/workflows/publish-release.yml")
	requireText(t, "publish-release.yml", publish,
		"repository_dispatch:",
		"workflow_dispatch:",
		"actions/checkout@",
		"ci-success",
		"gh release upload",
		"gh release edit",
		"--draft=false",
		"steps.target.outputs.mode",
	)
	rejectText(t, "publish-release.yml", publish,
		"workflow_run:",
		"softprops/action-gh-release",
		"tags:\n      - 'v*'",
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
	requireText(t, ".release-please-manifest.json", manifest, `".": "0.0.0"`)
	versionFile := readContractFile(t, root, "internal/version/version.go")
	requireText(t, "internal/version/version.go", versionFile, "x-release-please-version")
	packageJSON := readContractFile(t, root, "web/package.json")
	requireText(t, "web/package.json", packageJSON, `"version": "0.0.0"`)
}

func TestConsumerExampleContracts(t *testing.T) {
	root := repoRoot(t)
	workflow := readContractFile(t, root, "examples/consumer-repo/.github/workflows/ci-report.yml")
	rejectText(t, "consumer example workflow", workflow, "@"+"latest", "publish_pages")
	requireText(t, "consumer example workflow", workflow,
		"CI_REPORT_VERSION: v0.1.0",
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
		"uses: peterjokumsen/ci-reporting/.github/workflows/reusable-publish.yml@v0.1.0",
		"report_artifact_name: ci-report",
		"existing_site_artifact_name",
		"existing_site_run_id",
		"max_prs: '5'",
		"ci_report_version: v0.1.0",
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

func TestWorkflowActionsArePinnedToCommitSHAs(t *testing.T) {
	root := repoRoot(t)
	paths := []string{
		".github/workflows/ci.yml",
		".github/workflows/release.yml",
		".github/workflows/publish-release.yml",
		".github/workflows/reusable-publish.yml",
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
