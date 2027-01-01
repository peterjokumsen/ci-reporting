package sonarlocal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readContractFile(t *testing.T, root, relative string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(relative)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestLocalSonarDocumentationAndAgentGuidanceContract(t *testing.T) {
	root := repoRoot(t)
	docs := readContractFile(t, root, "docs/sonar-local.md")
	for _, required := range []string{
		"scripts/sonar-local",
		"scripts/prepare-go-coverage.sh",
		"scripts/prepare-web-coverage.sh",
		"sonar-local.json",
		"8.5.0.16571",
		"contracts/sonar-local/v1/result.schema.json",
		"contracts/sonar-local/v1/example-preflight.json",
		"contracts/sonar-local/v1/example-preflight-python.json",
		"contracts/sonar-local/v1/example-preflight-typescript.json",
		"contracts/sonar-local/v1/example-preflight-mixed.json",
		"contracts/sonar-local/v1/example-submit-findings.json",
		"contracts/sonar-local/v1/fixtures/compatibility.json",
		"contracts/sonar-local/v1/SHA256SUMS",
		"go-coverprofile",
		"lcov",
		"cobertura",
		"sonar-project.properties",
		"--config",
		"--version",
		"sonar-local-<tag>-<platform>.tar.gz",
		"sonar-local <tag>",
		"sonar-local --version",
		"sonar-local --help",
		"sonar-local.json",
		"sonar-project.properties",
		"PAID",
		"sonar.autoscan.enabled",
		"go-coverprofile",
		"lcov",
		"cobertura",
		"committed snapshot",
		"credential-free",
		"pre-v1",
		"sha256sum -c",
		"--submit",
		"--target",
		"SONAR_TOKEN",
		"never accepted as a CLI argument",
		"read-only local preflight",
		"partial or affected-only coverage",
		"local-<candidate-sha12>-<unique-run-id>",
		"https://sonarcloud.io",
		"IDE Connected Mode",
		"VS Code Connected Mode",
		"plan-isolation-unavailable",
		"never creates projects, changes settings",
		"advisory",
		"authoritative",
		"ci-success",
		"exact-head",
		"`0` | `passed`",
		"`1` | `invalid`",
		"`2` | `blocked`",
		"`3` | `unavailable`",
		"`4` | `gate-failed`",
		"`5` | `findings`",
		"Offline tests",
		"commit hooks",
		"fail-closed allowlist",
		"no blanket passthrough",
		"DATABASE_URL",
		"AZURE_STORAGE_CONNECTION_STRING",
		"GOCACHE",
		"VIRTUAL_ENV",
		"NX_DAEMON",
		"NX_NO_CLOUD",
		"NX_TASKS_RUNNER_OPTIONS",
		"PYTEST_ADDOPTS",
	} {
		if !strings.Contains(docs, required) {
			t.Errorf("docs/sonar-local.md is missing %q", required)
		}
	}
	for _, forbidden := range []string{"@latest", "contracts/sonar-local/v2", "--schema-version", "memory" + "well", "mem" + "well"} {
		if strings.Contains(strings.ToLower(docs), forbidden) {
			t.Errorf("docs/sonar-local.md contains forbidden text %q", forbidden)
		}
	}

	readme := readContractFile(t, root, "README.md")
	if !strings.Contains(readme, "[Local Sonar preflight](docs/sonar-local.md)") {
		t.Error("README.md must link local Sonar preflight documentation")
	}
	contributing := readContractFile(t, root, "CONTRIBUTING.md")
	for _, required := range []string{
		"docs/sonar-local.md",
		"contracts/sonar-local/v1/result.schema.json",
		"scripts/sonar-local",
		"SONAR_TOKEN",
		"--submit",
		"advisory",
		"secretless OIDC",
		"Offline Go tests",
		"Connected Mode",
	} {
		if !strings.Contains(contributing, required) {
			t.Errorf("CONTRIBUTING.md is missing %q", required)
		}
	}
	agents := readContractFile(t, root, "AGENTS.md")
	for _, required := range []string{
		"scripts/sonar-local",
		"docs/sonar-local.md",
		"contracts/sonar-local/v1/result.schema.json",
		"read-only local preflight",
		"before publishing",
		"--submit",
		"explicit authorization",
		"SONAR_TOKEN",
		"Never pass credentials",
		"reserved isolated local target",
		"never target production/main",
		"blocked",
		"advisory",
		"exact-head",
		"IDE Connected Mode",
		"credential-free",
		"commit hooks",
		"secretless OIDC",
		"ci-success",
	} {
		if !strings.Contains(agents, required) {
			t.Errorf("AGENTS.md is missing %q", required)
		}
	}
	contractsDoc := readContractFile(t, root, "docs/contracts.md")
	for _, required := range []string{
		"contracts/sonar-local/v1/result.schema.json",
		"docs/sonar-local.md",
		"not a consumer report-viewer schema or public product API",
		"contracts/public-api.json",
	} {
		if !strings.Contains(contractsDoc, required) {
			t.Errorf("docs/contracts.md is missing %q", required)
		}
	}
	architecture := readContractFile(t, root, "docs/architecture.md")
	for _, required := range []string{"cmd/sonar-local", "internal/sonarlocal", "docs/sonar-local.md", "contracts/sonar-local/v1"} {
		if !strings.Contains(architecture, required) {
			t.Errorf("docs/architecture.md is missing %q", required)
		}
	}
	if strings.Contains(architecture, "contracts/sonar-local/v2") {
		t.Error("docs/architecture.md must not reference obsolete v2 contract")
	}
	extensions := readContractFile(t, root, ".vscode/extensions.json")
	if !strings.Contains(extensions, "SonarSource.sonarqube") {
		t.Error(".vscode/extensions.json should recommend SonarQube for IDE Connected Mode")
	}
	release := readContractFile(t, root, "docs/release.md")
	for _, required := range []string{
		"sonar-local-<tag>-<platform>.tar.gz",
		"sonar-local-<tag>-<platform>.tar.gz.sha256",
		"scripts/package-sonar-local.sh",
		"sonar-local --version",
		"sonar-local --help",
		"contracts/sonar-local/v1/SHA256SUMS",
		"pre-1.0",
	} {
		if !strings.Contains(release, required) {
			t.Errorf("docs/release.md is missing %q", required)
		}
	}
}

func TestCIAndReleaseWorkflowsRetainAuthoritativeSonarGates(t *testing.T) {
	root := repoRoot(t)
	config, err := LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	workflow := readContractFile(t, root, ".github/workflows/ci.yml")
	sonarStart := strings.Index(workflow, "\n  sonar:\n")
	e2eStart := strings.Index(workflow, "\n  e2e:\n")
	if sonarStart < 0 || e2eStart <= sonarStart {
		t.Fatal("ci.yml sonar job block not found")
	}
	sonarBlock := workflow[sonarStart:e2eStart]
	for _, required := range []string{
		"needs: [go-test, web-test]",
		"permissions:\n      contents: read\n      id-token: write",
		"SonarSource/sonarqube-auth-action@b372e2c2930aadfcc4f4399446da1e12772709ad",
		"project-key: " + config.ProjectKey,
		config.Scanner.Action,
		"scannerVersion: " + config.Scanner.Version,
		"-Dsonar.organization=${{ steps.auth.outputs.organization }}",
		"-Dsonar.projectKey=${{ steps.auth.outputs.project-key }}",
		"name: go-coverage",
		"path: coverage/go",
		"name: web-coverage",
		"path: coverage/web",
	} {
		if !strings.Contains(sonarBlock, required) {
			t.Errorf("ci.yml sonar job missing %q", required)
		}
	}
	for _, forbidden := range []string{"scripts/sonar-local", "SONAR_TOKEN", "secrets.", "write-all", "pull_request_target"} {
		if strings.Contains(sonarBlock, forbidden) {
			t.Errorf("ci.yml sonar job must not contain %q", forbidden)
		}
	}
	for _, required := range []string{
		"needs: [build, go-format, go-test, web, web-test, sonar, e2e]",
		"EXPECTED_RESULT: success",
		"if [ \"${{ needs.sonar.result }}\" != \"$EXPECTED_RESULT\" ]",
		"go run ./cmd/ci-test",
		"dist/tools/ci-test",
		"needs: [go-unit, go-release-lifecycle, go-cli-integration, go-release-packaging]",
		"./scripts/prepare-web-coverage.sh coverage-web.info",
	} {
		if !strings.Contains(workflow, required) {
			t.Errorf("ci.yml missing required gate/shared coverage contract %q", required)
		}
	}
	for _, relative := range []string{
		".github/workflows/release.yml",
		".github/workflows/publish-release.yml",
		".github/workflows/dogfood.yml",
	} {
		content := readContractFile(t, root, relative)
		for _, forbidden := range []string{"scripts/sonar-local", "cmd/sonar-local", "--submit", "SONAR_TOKEN"} {
			if strings.Contains(content, forbidden) {
				t.Errorf("%s must not use local Sonar submission (%q)", relative, forbidden)
			}
		}
	}
}
