package sonarlocal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func readRepoFile(t *testing.T, root, relative string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(relative)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRepositoryScannerConfigMatchesCIAndProjectProperties(t *testing.T) {
	root := repoRoot(t)
	config, err := LoadConfig(root)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if config.Scanner.Version != "8.5.0.16571" {
		t.Fatalf("scanner version = %q", config.Scanner.Version)
	}
	if config.Scanner.Action != "SonarSource/sonarqube-scan-action@df8fcbf68e4d0aa897a60b23717c13dec6bfe079" {
		t.Fatalf("scanner action = %q", config.Scanner.Action)
	}
	if config.HostURL != SupportedHostURL || config.Organization != "peterjokumsen" || config.ProjectKey != "peterjokumsen_ci-reporting" {
		t.Fatalf("unexpected project config: %+v", config)
	}
	if config.Coverage.Go.ReportPath != "coverage/go/coverage.out" || config.Coverage.Web.ReportPath != "coverage/web/coverage-web.info" {
		t.Fatalf("unexpected coverage report paths: %+v", config.Coverage)
	}
	if config.Coverage.Go.CIOutputPath != "coverage.out" || config.Coverage.Web.CIOutputPath != "coverage-web.info" {
		t.Fatalf("unexpected CI coverage paths: %+v", config.Coverage)
	}

	workflow := readRepoFile(t, root, ".github/workflows/ci.yml")
	for _, required := range []string{
		"uses: " + config.Scanner.Action,
		"scannerVersion: " + config.Scanner.Version,
		"-Dsonar.organization=${{ steps.auth.outputs.organization }}",
		"-Dsonar.projectKey=${{ steps.auth.outputs.project-key }}",
		"project-key: " + config.ProjectKey,
		"id-token: write",
		"./scripts/prepare-go-coverage.sh " + config.Coverage.Go.CIOutputPath + " go-test.json",
		"./scripts/prepare-web-coverage.sh " + config.Coverage.Web.CIOutputPath,
		"name: go-coverage",
		"path: coverage.out",
		"name: web-coverage",
		"path: coverage-web.info",
		"coverage/go",
		"coverage/web",
		"needs: [build, go-format, web, sonar, e2e]",
	} {
		if !strings.Contains(workflow, required) {
			t.Errorf("ci.yml missing %q", required)
		}
	}
	for _, forbidden := range []string{
		"SONAR_TOKEN:",
		"secrets.SONAR_TOKEN",
		"scannerVersion: latest",
		"@latest",
		"workflows/dogfood.yml",
	} {
		if strings.Contains(workflow, forbidden) {
			t.Errorf("ci.yml must not contain %q", forbidden)
		}
	}

	properties := readRepoFile(t, root, ProjectPropertiesPath)
	for _, required := range []string{
		"sonar.projectKey=" + config.ProjectKey,
		"sonar.organization=" + config.Organization,
		"sonar.go.coverage.reportPaths=" + config.Coverage.Go.ReportPath,
		"sonar.javascript.lcov.reportPaths=" + config.Coverage.Web.ReportPath,
	} {
		if !strings.Contains(properties, required) {
			t.Errorf("sonar-project.properties missing %q", required)
		}
	}
	for _, relative := range []string{config.Coverage.Go.Script, config.Coverage.Web.Script} {
		if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(relative))); err != nil || info.IsDir() {
			t.Errorf("coverage script %s is not a file: %v", relative, err)
		}
	}
}

func TestParseConfigRejectsDriftAndUnsafeValues(t *testing.T) {
	root := repoRoot(t)
	raw := readRepoFile(t, root, DefaultConfigPath)
	properties, err := ParseProjectProperties(readRepoFile(t, root, ProjectPropertiesPath))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		old    string
		new    string
		props  map[string]string
		reason string
	}{
		{name: "schema", old: `"schemaVersion": 1`, new: `"schemaVersion": 2`, reason: "schemaVersion"},
		{name: "unknown field", old: `"hostUrl": "https://sonarcloud.io",`, new: `"hostUrl": "https://sonarcloud.io", "extra": true,`, reason: "unknown field"},
		{name: "version", old: `"version": "8.5.0.16571"`, new: `"version": "latest"`, reason: "four-part"},
		{name: "binaries", old: `"https://binaries.sonarsource.com/Distribution/sonar-scanner-cli"`, new: `"https://example.invalid/scanner"`, reason: "official"},
		{name: "unpinned action", old: `SonarSource/sonarqube-scan-action@df8fcbf68e4d0aa897a60b23717c13dec6bfe079`, new: `SonarSource/sonarqube-scan-action@v9`, reason: "full commit SHA"},
		{name: "bad action version", old: `"actionVersion": "v9.0.0"`, new: `"actionVersion": "latest"`, reason: "semantic version"},
		{name: "bad checksum", old: `"62a200079f5ed38682e59ce5fb507f75b7a3c8dd672cfaf647be15a2406422cd"`, new: `"not-a-sha"`, reason: "SHA-256"},
		{name: "bad flavor", old: `"linux-x64":`, new: `"bad flavor":`, reason: "flavor"},
		{name: "host", old: `"hostUrl": "https://sonarcloud.io"`, new: `"hostUrl": "http://sonarcloud.io"`, reason: "hostUrl"},
		{name: "script traversal", old: `"script": "scripts/prepare-go-coverage.sh"`, new: `"script": "../outside.sh"`, reason: "repository-relative"},
		{name: "prefix", old: `"targetNamespacePrefix": "local-"`, new: `"targetNamespacePrefix": "main"`, reason: "namespace"},
		{name: "result schema", old: `"resultSchemaVersion": 1`, new: `"resultSchemaVersion": 2`, reason: "resultSchemaVersion"},
		{name: "result path", old: `"defaultResultPath": "dist/sonar-local/result.json"`, new: `"defaultResultPath": "/tmp/result.json"`, reason: "repository-relative"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mutated := strings.Replace(raw, tc.old, tc.new, 1)
			if mutated == raw {
				t.Fatalf("fixture did not contain %q", tc.old)
			}
			_, err := ParseConfig([]byte(mutated), properties)
			if err == nil {
				t.Fatalf("expected failure for %s", tc.name)
			}
			if tc.reason != "" && !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.reason)) {
				t.Fatalf("error = %q, want containing %q", err, tc.reason)
			}
		})
	}
	props := cloneProperties(properties)
	props["sonar.projectKey"] = "bad key!"
	if _, err := ParseConfig([]byte(raw), props); err == nil || !strings.Contains(err.Error(), "sonar.projectKey") {
		t.Fatalf("expected projectKey validation error, got %v", err)
	}
}

func cloneProperties(input map[string]string) map[string]string {
	copy := make(map[string]string, len(input))
	for key, value := range input {
		copy[key] = value
	}
	return copy
}

func TestParseProjectPropertiesValidation(t *testing.T) {
	valid := "# comment\n! comment\nsonar.projectKey=example_key\nsonar.organization=example\n\nsonar.sources=.\n"
	properties, err := ParseProjectProperties(valid)
	if err != nil {
		t.Fatal(err)
	}
	if properties["sonar.projectKey"] != "example_key" || properties["sonar.organization"] != "example" {
		t.Fatalf("unexpected properties: %+v", properties)
	}
	for _, invalid := range []string{
		"missing-separator\n",
		"=value\n",
		"key=one\nkey=two\n",
	} {
		if _, err := ParseProjectProperties(invalid); err == nil {
			t.Errorf("expected invalid properties failure for %q", invalid)
		}
	}
}

func TestMissingConfigAndPropertiesFailClosed(t *testing.T) {
	if _, err := LoadConfig(t.TempDir()); err == nil {
		t.Fatal("missing config should fail")
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, DefaultConfigPath), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(dir); err == nil {
		t.Fatal("missing properties should fail")
	}
	if err := os.WriteFile(filepath.Join(dir, ProjectPropertiesPath), []byte("sonar.projectKey=x\nsonar.organization=y\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(dir); err == nil {
		t.Fatal("invalid config should fail")
	}
}

func TestScannerArgsAreDeterministicAndNeverContainCredentialsOrPRContext(t *testing.T) {
	config, err := LoadConfig(repoRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	args, err := config.ScannerArgs("/repo", "local-aaaaaaaaaaaa-1234567890ab", "main", "/repo/dist/sonar-local/work", "/repo/dist/sonar-local/work/report-task.txt")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, "\n")
	for _, wanted := range []string{
		"-Dsonar.host.url=https://sonarcloud.io",
		"-Dsonar.organization=peterjokumsen",
		"-Dsonar.projectKey=peterjokumsen_ci-reporting",
		"-Dsonar.projectBaseDir=/repo",
		"-Dsonar.branch.name=local-aaaaaaaaaaaa-1234567890ab",
		"-Dsonar.branch.target=main",
		"-Dsonar.working.directory=/repo/dist/sonar-local/work",
		"-Dsonar.scanner.metadataFilePath=/repo/dist/sonar-local/work/report-task.txt",
	} {
		if !strings.Contains(joined, wanted) {
			t.Errorf("scanner args missing %q:\n%s", wanted, joined)
		}
	}
	for _, forbidden := range []string{"token", "login", "password", "pullrequest", "scm.revision"} {
		if strings.Contains(strings.ToLower(joined), forbidden) {
			t.Errorf("scanner args must not contain %q:\n%s", forbidden, joined)
		}
	}
	for _, input := range [][]string{
		{"", "target", "main", "work", "meta"},
		{"/repo", "", "main", "work", "meta"},
		{"/repo", "target", "", "work", "meta"},
		{"/repo", "target", "main", "", "meta"},
		{"/repo", "target", "main", "work", ""},
		{"/repo", "local bad", "main", "work", "meta"},
	} {
		if _, err := config.ScannerArgs(input[0], input[1], input[2], input[3], input[4]); err == nil {
			t.Errorf("expected invalid scanner args failure for %#v", input)
		}
	}
}
