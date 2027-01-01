package main

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/peterjokumsen/ci-reporting/internal/citest"
)

func TestCIWorkflowEvidenceAndGateContracts(t *testing.T) {
	t.Parallel()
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
		"go run ./cmd/ci-test",
		"--mode shards",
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

	artifactJobs := map[string][]string{
		"build": {
			"name: dogfood-config", "path: .github/ci-report/expected-coverage.json",
			"name: report-config", "path: internal/dogfood/config.json",
			"name: candidate-tools", "path: dist/candidate/ci-report",
		},
		"go-unit": {
			"name: go-shard-go-unit-1-attempt-${{ github.run_attempt }}", "path: dist/go-shards/go-unit-1",
			"retention-days: 7",
		},
		"go-release-lifecycle": {
			"name: go-shard-go-release-lifecycle-${{ matrix.shard }}-attempt-${{ github.run_attempt }}",
			"path: dist/go-shards/go-release-lifecycle-${{ matrix.shard }}",
			"retention-days: 7",
		},
		"go-cli-integration": {
			"name: go-shard-go-cli-integration-1-attempt-${{ github.run_attempt }}",
			"path: dist/go-shards/go-cli-integration-1",
			"retention-days: 7",
		},
		"go-release-packaging-build": {
			"name: go-packaging-${{ matrix.platform }}-attempt-${{ github.run_attempt }}",
			"path: dist/go-packaging-${{ matrix.platform }}",
			"retention-days: 7",
		},
		"go-release-packaging": {
			"name: go-shard-go-release-packaging-1-attempt-${{ github.run_attempt }}",
			"path: dist/go-shards/go-release-packaging-1",
			"retention-days: 7",
		},
		"go-test": {
			"name: go-coverage", "path: dist/canonical/go-coverage",
			"name: go-test-results", "path: dist/canonical/go-test-results",
			"retention-days: 14",
			"overwrite: true",
		},
		"web": {
			"name: candidate-viewer", "path: web/dist/browser/",
		},
		"web-test": {
			"name: web-coverage", "path: coverage-web.info",
			"name: web-test-results", "path: web/unit-test-results.json",
		},
		"e2e": {
			"name: e2e-results", "path: e2e/test-results/e2e-results.json",
			"name: viewer-screenshots", "path: dist/.playwright/screenshots/",
		},
	}
	artifactCounts := map[string]int{
		"build": 3, "go-unit": 1, "go-release-lifecycle": 1, "go-cli-integration": 1,
		"go-release-packaging-build": 1, "go-release-packaging": 1, "go-test": 2,
		"web": 1, "web-test": 2, "e2e": 2,
	}
	for job, required := range artifactJobs {
		block := workflowJobBlock(t, workflow, job)
		requireText(t, job+" artifact contract", block, required...)
		uploads := strings.Count(block, "uses: actions/upload-artifact@")
		retentions := strings.Count(block, "retention-days:")
		always := strings.Count(block, "if: always()")
		overwrites := strings.Count(block, "overwrite: true")
		if uploads != artifactCounts[job] || retentions != uploads || always < uploads || overwrites != uploads {
			t.Errorf("%s uploads/retention/always/overwrite = %d/%d/%d/%d, want %d uploads with retention, always and overwrite", job, uploads, retentions, always, overwrites, artifactCounts[job])
		}
	}
	build := workflowJobBlock(t, workflow, "build")
	rejectText(t, "build artifact contract", build, "name: go-coverage", "name: go-test-results")
	goTest := workflowJobBlock(t, workflow, "go-test")
	rejectText(t, "go-test artifact contract", goTest, "name: candidate-tools", "name: dogfood-config", "name: report-config")
	web := workflowJobBlock(t, workflow, "web")
	rejectText(t, "web artifact contract", web, "name: web-coverage", "name: web-test-results")
	webTest := workflowJobBlock(t, workflow, "web-test")
	rejectText(t, "web-test artifact contract", webTest, "name: candidate-viewer")

	if !strings.Contains(workflow, "ci-success:") ||
		!strings.Contains(workflow, "needs: [build, go-format, go-test, web, web-test, sonar, e2e]") {
		t.Fatal("ci-success required gate must keep its authoritative job dependencies")
	}
	if strings.Contains(workflow, "needs: [ci-success") || strings.Contains(workflow, "workflows/dogfood.yml") {
		t.Fatal("ci-success and authoritative jobs must not depend on dogfood reporting")
	}
}

func TestCIBuildWebAndTestJobsAreIndependent(t *testing.T) {
	t.Parallel()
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
	goUnit := workflowJobBlock(t, workflow, "go-unit")
	requireText(t, "go-unit job", goUnit,
		"go run ./cmd/ci-test run",
		"--lane go-unit --shard 1",
		"go vet ./...",
		"name: go-shard-go-unit-1-attempt-${{ github.run_attempt }}",
		"path: dist/go-shards/go-unit-1",
		"retention-days: 7",
	)
	rejectText(t, "go-unit job", goUnit,
		"needs:",
		"go mod verify",
		"Build candidate CLI",
		"name: candidate-tools",
		"name: go-coverage",
	)
	lifecycle := workflowJobBlock(t, workflow, "go-release-lifecycle")
	requireText(t, "go-release-lifecycle job", lifecycle,
		"shard: [1, 2]",
		"--lane go-release-lifecycle --shard \"${{ matrix.shard }}\"",
		"name: go-shard-go-release-lifecycle-${{ matrix.shard }}-attempt-${{ github.run_attempt }}",
		"retention-days: 7",
	)
	rejectText(t, "go-release-lifecycle job", lifecycle, "needs:", "name: go-coverage")
	cliIntegration := workflowJobBlock(t, workflow, "go-cli-integration")
	requireText(t, "go-cli-integration job", cliIntegration,
		"--lane go-cli-integration --shard 1",
		"name: go-shard-go-cli-integration-1-attempt-${{ github.run_attempt }}",
		"retention-days: 7",
	)
	rejectText(t, "go-cli-integration job", cliIntegration, "needs:", "name: go-coverage")
	packagingBuild := workflowJobBlock(t, workflow, "go-release-packaging-build")
	requireText(t, "go-release-packaging-build job", packagingBuild,
		"platform: [linux-amd64, linux-arm64, darwin-amd64, darwin-arm64, windows-amd64]",
		"PACKAGING_TAG: v0.0.0-rehearsal",
		"SONAR_LOCAL_TARGETS=\"$PACKAGING_PLATFORM\" bash scripts/package-sonar-local.sh",
		"-o \"$output_dir/ci-report\" ./cmd/ci-report",
		"--arg sha \"$GITHUB_SHA\"",
		"--arg runId \"$GITHUB_RUN_ID\"",
		"--arg runAttempt \"$GITHUB_RUN_ATTEMPT\"",
		"name: go-packaging-${{ matrix.platform }}-attempt-${{ github.run_attempt }}",
		"retention-days: 7",
	)
	rejectText(t, "go-release-packaging-build job", packagingBuild,
		"needs:", "secrets.", "gh release", "SONAR_TOKEN",
	)
	packaging := workflowJobBlock(t, workflow, "go-release-packaging")
	requireText(t, "go-release-packaging job", packaging,
		"needs: [go-release-packaging-build]",
		"permissions:\n      contents: read\n      actions: read",
		"Resolve authoritative packaging artifacts",
		"--mode packaging",
		"--run-attempt \"$GITHUB_RUN_ATTEMPT\"",
		"artifact-ids: ${{ steps.select.outputs.artifact-ids }}",
		"go run ./cmd/ci-test prepare-packaging",
		"--selection dist/go-selection/selection.json",
		"--tag v0.0.0-rehearsal",
		"CI_REPORT_PREBUILT_SONAR_LOCAL_DIR: ${{ github.workspace }}/dist/prebuilt-sonar-local",
		"CI_REPORT_PREBUILT_CLI: ${{ github.workspace }}/dist/prebuilt-sonar-local/ci-report",
		"--lane go-release-packaging --shard 1",
		"name: go-shard-go-release-packaging-1-attempt-${{ github.run_attempt }}",
		"retention-days: 7",
		"overwrite: true",
	)
	rejectText(t, "go-release-packaging job", packaging,
		"secrets.", "gh release", "SONAR_TOKEN",
	)
	goTest := workflowJobBlock(t, workflow, "go-test")
	requireText(t, "go-test job", goTest,
		"needs: [go-unit, go-release-lifecycle, go-cli-integration, go-release-packaging]",
		"if: always()",
		"permissions:\n      contents: read\n      actions: read",
		"Resolve authoritative Go shard artifacts",
		"--mode shards",
		"--run-attempt \"$GITHUB_RUN_ATTEMPT\"",
		"artifact-ids: ${{ steps.select.outputs.artifact-ids }}",
		"go run ./cmd/ci-test merge",
		"--selection dist/go-selection/selection.json",
		"--coverage coverage.out",
		"--json go-test.json",
		"--expected-sha \"$GITHUB_SHA\"",
		"--expected-run-id \"$GITHUB_RUN_ID\"",
		"go tool cover -func=coverage.out",
		"Stage canonical Go evidence",
		"unavailable.json",
		"name: go-coverage",
		"path: dist/canonical/go-coverage",
		"name: go-test-results",
		"path: dist/canonical/go-test-results",
		"if: always()",
		"retention-days: 14",
		"overwrite: true",
	)
	rejectText(t, "go-test job", goTest,
		"prepare-go-coverage.sh",
		"go mod verify",
		"go build ./...",
		"Build candidate CLI",
		"name: candidate-tools",
		"sonar-local",
	)
	web := workflowJobBlock(t, workflow, "web")
	requireText(t, "web job", web,
		"pnpm/action-setup@73e46992e05b19abd31f2f3c20e0e7370d762115",
		"actions/setup-node@8fccf151e3ba8038c300f83b40c8fd1e94f9c5ce",
		"cache: 'pnpm'",
		"cache-dependency-path: web/pnpm-lock.yaml",
		"pnpm install --frozen-lockfile",
		"pnpm build",
		"name: candidate-viewer",
		"path: web/dist/browser/",
	)
	rejectText(t, "web job", web,
		"needs:",
		"prepare-web-coverage.sh",
		"Test with coverage",
		"pnpm test",
		"name: web-coverage",
		"name: web-test-results",
	)
	webTest := workflowJobBlock(t, workflow, "web-test")
	requireText(t, "web-test job", webTest,
		"pnpm/action-setup@73e46992e05b19abd31f2f3c20e0e7370d762115",
		"actions/setup-node@8fccf151e3ba8038c300f83b40c8fd1e94f9c5ce",
		"cache: 'pnpm'",
		"cache-dependency-path: web/pnpm-lock.yaml",
		"pnpm install --frozen-lockfile",
		"./scripts/prepare-web-coverage.sh coverage-web.info",
		"name: web-coverage",
		"path: coverage-web.info",
		"name: web-test-results",
		"path: web/unit-test-results.json",
	)
	rejectText(t, "web-test job", webTest,
		"needs:",
		"pnpm build",
		"name: candidate-viewer",
	)
	sonar := workflowJobBlock(t, workflow, "sonar")
	requireText(t, "sonar job", sonar,
		"needs: [go-test, web-test]",
		"name: go-coverage",
		"path: coverage/go",
		"name: web-coverage",
		"path: coverage/web",
		"SonarSource/sonarqube-auth-action@b372e2c2930aadfcc4f4399446da1e12772709ad",
		"SonarSource/sonarqube-scan-action@df8fcbf68e4d0aa897a60b23717c13dec6bfe079",
		"scannerVersion: 8.5.0.16571",
		"permissions:\n      contents: read\n      id-token: write",
	)
	rejectText(t, "sonar job", sonar, "secrets.", "SONAR_TOKEN", "@latest")
	success := workflowJobBlock(t, workflow, "ci-success")
	requireText(t, "ci-success job", success,
		"if: always()",
		"needs: [build, go-format, go-test, web, web-test, sonar, e2e]",
		"EXPECTED_RESULT: success",
		`if [ "${{ needs.build.result }}" != "$EXPECTED_RESULT" ]`,
		`if [ "${{ needs.go-format.result }}" != "$EXPECTED_RESULT" ]`,
		`if [ "${{ needs.go-test.result }}" != "$EXPECTED_RESULT" ]`,
		`if [ "${{ needs.web.result }}" != "$EXPECTED_RESULT" ]`,
		`if [ "${{ needs.web-test.result }}" != "$EXPECTED_RESULT" ]`,
		`if [ "${{ needs.sonar.result }}" != "$EXPECTED_RESULT" ]`,
		`if [ "${{ needs.e2e.result }}" != "$EXPECTED_RESULT" ]`,
	)
	if count := strings.Count(success, `"success"`); count != 0 {
		t.Errorf("ci-success job must use the EXPECTED_RESULT constant instead of repeating string literals (found %d)", count)
	}
}

func TestGoTestShardWorkflowContractsAndGate(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	workflow := readContractFile(t, root, ".github/workflows/ci.yml")
	plan, err := citest.LoadPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	shardsByLane := map[string][]string{}
	for _, key := range plan.ShardKeys() {
		shardsByLane[key.Lane] = append(shardsByLane[key.Lane], key.Shard)
	}
	for _, lane := range citest.Lanes {
		block := workflowJobBlock(t, workflow, lane)
		if !strings.Contains(block, "--lane "+lane) {
			t.Errorf("%s job must invoke its lane", lane)
		}
		shards := shardsByLane[lane]
		if len(shards) == 1 {
			if !strings.Contains(block, "--shard "+shards[0]) {
				t.Errorf("%s job must run manifest shard %s", lane, shards[0])
			}
			if strings.Contains(block, "matrix:") {
				t.Errorf("%s job must not declare a matrix for one shard", lane)
			}
		} else {
			if !strings.Contains(block, "shard: ["+strings.Join(shards, ", ")+"]") {
				t.Errorf("%s job matrix shards must match manifest shards %v", lane, shards)
			}
			if !strings.Contains(block, "--shard \"${{ matrix.shard }}\"") {
				t.Errorf("%s job must pass matrix shard to runner", lane)
			}
		}
		for _, shard := range shards {
			artifactName := "go-shard-" + lane + "-" + shard + "-attempt-${{ github.run_attempt }}"
			if len(shards) > 1 {
				artifactName = "go-shard-" + lane + "-${{ matrix.shard }}-attempt-${{ github.run_attempt }}"
			}
			if !strings.Contains(block, "name: "+artifactName) {
				t.Errorf("%s job missing shard artifact name %s", lane, artifactName)
			}
		}
	}
	script := workflowRunScript(t, workflow, "Verify all Go test lanes succeeded")
	base := map[string]string{
		"EXPECTED_RESULT":             "success",
		"SELECT_OUTCOME":              "success",
		"MERGE_OUTCOME":               "success",
		"GO_UNIT_RESULT":              "success",
		"GO_RELEASE_LIFECYCLE_RESULT": "success",
		"GO_CLI_INTEGRATION_RESULT":   "success",
		"GO_RELEASE_PACKAGING_RESULT": "success",
	}
	runGate := func(results map[string]string) ([]byte, error) {
		cmd := exec.Command("bash", "-euo", "pipefail", "-c", script)
		env := os.Environ()
		for key, value := range results {
			env = append(env, key+"="+value)
		}
		cmd.Env = env
		return cmd.CombinedOutput()
	}
	if output, err := runGate(base); err != nil {
		t.Fatalf("Go lane gate rejected success: %v\n%s", err, output)
	}
	for key := range base {
		if key == "EXPECTED_RESULT" {
			continue
		}
		for _, result := range []string{"failure", "skipped", "cancelled", ""} {
			results := map[string]string{}
			for name, value := range base {
				results[name] = value
			}
			results[key] = result
			sourceName := map[string]string{
				"MERGE_OUTCOME": "merge", "SELECT_OUTCOME": "select",
				"GO_UNIT_RESULT": "go-unit", "GO_RELEASE_LIFECYCLE_RESULT": "go-release-lifecycle",
				"GO_CLI_INTEGRATION_RESULT": "go-cli-integration", "GO_RELEASE_PACKAGING_RESULT": "go-release-packaging",
			}[key]
			if output, err := runGate(results); err == nil {
				t.Errorf("Go lane gate accepted %s=%q", key, result)
			} else if sourceName != "" && !strings.Contains(string(output), sourceName) {
				t.Errorf("Go lane gate failure for %s=%q did not identify source: %s", key, result, output)
			}
		}
	}
}

func TestCIWorkflowDependencyGraphAndFailClosedGate(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	workflow := readContractFile(t, root, ".github/workflows/ci.yml")
	wantJobs := map[string]bool{
		"build": true, "go-format": true, "go-test": true,
		"go-unit": true, "go-release-lifecycle": true, "go-cli-integration": true,
		"go-release-packaging-build": true, "go-release-packaging": true,
		"web": true, "web-test": true, "sonar": true, "e2e": true, "ci-success": true,
	}
	gotJobs := map[string]bool{}
	for _, job := range ciWorkflowJobNames(t, workflow) {
		if gotJobs[job] {
			t.Errorf("duplicate ci.yml job %q", job)
		}
		gotJobs[job] = true
	}
	for job := range wantJobs {
		if !gotJobs[job] {
			t.Errorf("ci.yml missing job %q", job)
		}
	}
	for job := range gotJobs {
		if !wantJobs[job] {
			t.Errorf("ci.yml has unexpected job %q", job)
		}
	}
	for _, job := range []string{
		"build", "go-format", "go-unit", "go-release-lifecycle", "go-cli-integration",
		"go-release-packaging-build", "web", "web-test", "e2e",
	} {
		block := workflowJobBlock(t, workflow, job)
		if strings.Contains(block, "needs:") {
			t.Errorf("job %s must run independently without needs", job)
		}
	}
	if needs := workflowJobNeeds(t, workflow, "go-release-packaging"); len(needs) != 1 || !needs["go-release-packaging-build"] {
		t.Fatalf("go-release-packaging needs = %v, want [go-release-packaging-build]", needs)
	}
	goTestNeeds := workflowJobNeeds(t, workflow, "go-test")
	for _, lane := range citest.Lanes {
		if !goTestNeeds[lane] {
			t.Errorf("go-test missing lane dependency %q", lane)
		}
	}
	if len(goTestNeeds) != len(citest.Lanes) {
		t.Errorf("go-test needs = %v, want exactly the four Go lanes", goTestNeeds)
	}
	sonarNeeds := workflowJobNeeds(t, workflow, "sonar")
	if len(sonarNeeds) != 2 || sonarNeeds["go-test"] != true || sonarNeeds["web-test"] != true {
		t.Fatalf("sonar needs = %v, want [go-test, web-test]", sonarNeeds)
	}
	gateNeeds := workflowJobNeeds(t, workflow, "ci-success")
	for _, required := range []string{"build", "go-format", "go-test", "web", "web-test", "sonar", "e2e"} {
		if !gateNeeds[required] {
			t.Errorf("ci-success missing required job %q", required)
		}
	}
	if len(gateNeeds) != 7 {
		t.Errorf("ci-success needs = %v, want exactly 7 required jobs", gateNeeds)
	}
	success := workflowJobBlock(t, workflow, "ci-success")
	if !strings.Contains(success, "if: always()") {
		t.Fatal("ci-success must always run so failed dependencies are reported")
	}
	script := workflowRunScript(t, workflow, "Verify all required jobs succeeded")
	placeholder := regexp.MustCompile(`\$\{\{\s*needs\.([A-Za-z0-9_-]+)\.result\s*\}\}`)
	referenced := map[string]bool{}
	for _, match := range placeholder.FindAllStringSubmatch(script, -1) {
		referenced[match[1]] = true
	}
	for job := range gateNeeds {
		if !referenced[job] {
			t.Errorf("ci-success gate does not verify result of required job %q", job)
		}
	}
	for job := range referenced {
		if !gateNeeds[job] {
			t.Errorf("ci-success gate checks undeclared dependency %q", job)
		}
	}
	render := func(results map[string]string) string {
		return placeholder.ReplaceAllStringFunc(script, func(expression string) string {
			match := placeholder.FindStringSubmatch(expression)
			if value, ok := results[match[1]]; ok {
				return value
			}
			return expression
		})
	}
	allSuccess := map[string]string{}
	for job := range gateNeeds {
		allSuccess[job] = "success"
	}
	runGateScript := func(results map[string]string) ([]byte, error) {
		cmd := exec.Command("bash", "-euo", "pipefail", "-c", render(results))
		cmd.Env = append(os.Environ(), "EXPECTED_RESULT=success")
		return cmd.CombinedOutput()
	}
	if output, err := runGateScript(allSuccess); err != nil {
		t.Fatalf("gate rejected all-success results: %v\n%s", err, output)
	}
	for job := range gateNeeds {
		for _, result := range []string{"failure", "skipped", "cancelled", ""} {
			results := map[string]string{}
			for name := range gateNeeds {
				results[name] = "success"
			}
			results[job] = result
			output, err := runGateScript(results)
			if err == nil {
				t.Errorf("gate accepted job %s result %q", job, result)
			} else if !strings.Contains(string(output), job) {
				t.Errorf("gate failure for job %s result %q did not identify job: %s", job, result, output)
			}
		}
	}
}

func ciWorkflowJobNames(t *testing.T, workflow string) []string {
	t.Helper()
	jobsIndex := strings.Index(workflow, "\njobs:\n")
	if jobsIndex < 0 {
		t.Fatal("ci.yml jobs block not found")
	}
	pattern := regexp.MustCompile(`(?m)^  ([a-z][a-z0-9-]*):$`)
	var names []string
	for _, match := range pattern.FindAllStringSubmatch(workflow[jobsIndex:], -1) {
		names = append(names, match[1])
	}
	return names
}

func workflowRunScript(t *testing.T, workflow, stepName string) string {
	t.Helper()
	block := workflowStepBlock(t, workflow, stepName)
	lines := strings.Split(block, "\n")
	runIndex := -1
	runIndent := 0
	for index, line := range lines {
		if strings.TrimSpace(line) == "run: |" {
			runIndex = index
			runIndent = len(line) - len(strings.TrimLeft(line, " "))
			break
		}
	}
	if runIndex < 0 {
		t.Fatalf("step %q has no literal run script", stepName)
	}
	var scriptLines []string
	minIndent := -1
	for _, line := range lines[runIndex+1:] {
		if strings.TrimSpace(line) == "" {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if indent <= runIndent {
			break
		}
		if minIndent < 0 || indent < minIndent {
			minIndent = indent
		}
		scriptLines = append(scriptLines, line)
	}
	if len(scriptLines) == 0 {
		t.Fatalf("step %q run script is empty", stepName)
	}
	for index, line := range scriptLines {
		if len(line) >= minIndent {
			scriptLines[index] = line[minIndent:]
		}
	}
	return strings.Join(scriptLines, "\n") + "\n"
}

func workflowJobNeeds(t *testing.T, workflow, job string) map[string]bool {
	t.Helper()
	block := workflowJobBlock(t, workflow, job)
	for _, line := range strings.Split(block, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "needs:") {
			continue
		}
		value := strings.TrimSpace(strings.TrimPrefix(trimmed, "needs:"))
		if !strings.HasPrefix(value, "[") || !strings.HasSuffix(value, "]") {
			t.Fatalf("job %s has unsupported needs expression %q", job, value)
		}
		value = strings.TrimSuffix(strings.TrimPrefix(value, "["), "]")
		needs := map[string]bool{}
		for _, part := range strings.Split(value, ",") {
			if part = strings.TrimSpace(part); part != "" {
				needs[part] = true
			}
		}
		return needs
	}
	return map[string]bool{}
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
	t.Parallel()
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
		"concurrency:\n  group: >-\n    ${{",
		"github.event.workflow_run.event == 'push'",
		"github.event.workflow_run.head_branch == 'main'",
		"github.event.workflow_run.conclusion == 'success'",
		"github.event.workflow_run.repository.full_name == github.repository",
		"github.event.workflow_run.head_repository.full_name == github.repository",
		"github.event_name == 'schedule'",
		"github.event_name == 'workflow_dispatch'",
		"inputs.lane == 'source'",
		"github.ref == 'refs/heads/main'",
		"'ci-report-pages-publish') ||",
		"format('dogfood-{0}', github.event.workflow_run.id || inputs.run_id || github.run_id)",
		"cancel-in-progress: false",
		"queue: max",
		"permissions:\n      contents: read\n      actions: read",
		"permissions:\n      contents: read\n      actions: read\n      checks: read\n      pull-requests: read",
		"permissions:\n      contents: read\n      actions: read\n      checks: read",
		"permissions:\n      contents: read\n      actions: read\n      pages: write",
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
		"deploy-pages:",
		"needs: [resolve, source-report]",
		"needs.source-report.outputs.report_state == 'built'",
		"needs.resolve.outputs.trusted == 'true'",
		"needs.resolve.outputs.conclusion == 'success'",
		"github.ref == 'refs/heads/main'",
		"environment:\n      name: github-pages\n      url: ${{ steps.deployment.outputs.page_url }}",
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
	requireText(t, "publish-pages", pages,
		"pages: write",
		"skip_publication: ${{ steps.publication_guard.outputs.skip_publication }}",
		"scripts/pages-publication.sh guard",
		"\"$SOURCE_RUN_ID\" \"$SOURCE_RUN_ATTEMPT\" \"ci.yml\" \"$GITHUB_OUTPUT\"",
		"id: upload_pages",
		"pages_artifact_id: ${{ steps.upload_pages.outputs.artifact_id }}",
		"pages_artifact_name: ${{ format('github-pages-{0}', github.run_attempt) }}",
		"if: steps.publication_guard.outputs.skip_publication != 'true'",
		"name: github-pages-${{ github.run_attempt }}",
		"actions/upload-pages-artifact@184611a949513b20f61dfa428290541c8711cfdf",
	)
	rejectText(t, "publish-pages", pages,
		"id-token: write",
		"actions/deploy-pages@",
		"concurrency:",
	)
	deploy := workflowJobBlock(t, workflow, "deploy-pages")
	requireText(t, "deploy-pages", deploy,
		"needs: [resolve, source-report, publish-pages]",
		"if: needs.publish-pages.result == 'success' && needs.publish-pages.outputs.skip_publication != 'true'",
		"contents: read",
		"actions: read",
		"pages: write",
		"id-token: write",
		"environment:\n      name: github-pages\n      url: ${{ steps.deployment.outputs.page_url }}",
		"scripts/pages-publication.sh resolve-artifact",
		"\"$CURRENT_ATTEMPT\" \"publish-pages\"",
		"$EXPECTED_ARTIFACT_ID\" \"$EXPECTED_ARTIFACT_NAME\" \"$GITHUB_OUTPUT\"",
		"scripts/pages-publication.sh guard",
		"id: deployment_guard",
		"if: steps.deployment_guard.outputs.skip_publication != 'true'",
		"actions/deploy-pages@368f82528645a54fb793d4d04e342629a3f51346",
		"artifact_name: ${{ steps.pages_artifact.outputs.pages_artifact_name }}",
	)
	rejectText(t, "deploy-pages", deploy, "concurrency:", "artifact_name: github-pages-${{ github.run_attempt }}")
	deploySteps := strings.Index(deploy, "id: deployment_guard")
	deploymentStep := strings.Index(deploy, "id: deployment\n")
	if deploySteps < 0 || deploymentStep < 0 || deploymentStep < deploySteps {
		t.Fatal("deployment guard must run immediately before deployment")
	}
	for _, job := range []string{"publish-pages", "deploy-pages"} {
		if strings.Contains(workflowJobBlock(t, workflow, job), "concurrency:\n      group: ci-report-pages-main") {
			t.Fatalf("%s must use workflow-level publication serialization", job)
		}
	}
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	root := repoRoot(t)
	workflow := readContractFile(t, root, ".github/workflows/dogfood.yml")
	for _, job := range []string{"resolve", "source-report", "prepare", "released-report", "released-publish", "released-summary", "publish-pages", "deploy-pages", "report-minimal", "report-rich"} {
		if !strings.Contains(workflow, "  "+job+":") {
			t.Errorf("dogfood.yml missing job %s", job)
		}
	}
	requireText(t, "dogfood.yml trigger matrix", workflow,
		"needs: resolve",
		"needs: [resolve, source-report]",
		"needs: [resolve, source-report, publish-pages]",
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
	t.Parallel()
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
		"v0.7.0",
		"reusable-publish.yml@v0.7.0",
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
		"v0.7.0",
		"blocked",
	)
	readme := readContractFile(t, root, "README.md")
	requireText(t, "README.md", readme, "docs/dogfooding.md")
}
