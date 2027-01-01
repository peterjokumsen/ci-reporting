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

func TestRepositoryConfigMatchesEmbeddedScannerPinCIAndProperties(t *testing.T) {
	root := repoRoot(t)
	config, err := LoadConfig(root)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if ScannerVersion != "8.5.0.16571" || config.Scanner.Version != ScannerVersion {
		t.Fatalf("scanner version = %q", config.Scanner.Version)
	}
	if ScannerAction != "SonarSource/sonarqube-scan-action@df8fcbf68e4d0aa897a60b23717c13dec6bfe079" || config.Scanner.Action != ScannerAction {
		t.Fatalf("scanner action = %q", config.Scanner.Action)
	}
	if config.HostURL != SupportedHostURL || config.Organization != "peterjokumsen" || config.ProjectKey != "peterjokumsen_ci-reporting" {
		t.Fatalf("unexpected project config: %+v", config)
	}
	if len(config.Coverage.Commands) != 2 {
		t.Fatalf("expected Go and web coverage commands: %+v", config.Coverage)
	}
	paths := config.CoveragePropertyPaths()
	if len(paths["sonar.go.coverage.reportPaths"]) != 1 || paths["sonar.go.coverage.reportPaths"][0] != "coverage/go/coverage.out" {
		t.Fatalf("unexpected Go coverage property paths: %+v", paths)
	}
	if len(paths["sonar.javascript.lcov.reportPaths"]) != 1 || paths["sonar.javascript.lcov.reportPaths"][0] != "coverage/web/coverage-web.info" {
		t.Fatalf("unexpected web coverage property paths: %+v", paths)
	}
	workflow := readRepoFile(t, root, ".github/workflows/ci.yml")
	for _, required := range []string{
		"uses: " + config.Scanner.Action,
		"scannerVersion: " + config.Scanner.Version,
		"-Dsonar.organization=${{ steps.auth.outputs.organization }}",
		"-Dsonar.projectKey=${{ steps.auth.outputs.project-key }}",
		"project-key: " + config.ProjectKey,
		"id-token: write",
		"go run ./cmd/ci-test run",
		"go run ./cmd/ci-test merge",
		"./scripts/prepare-web-coverage.sh coverage-web.info",
		"name: go-coverage",
		"path: coverage.out",
		"name: web-coverage",
		"path: coverage-web.info",
		"coverage/go",
		"coverage/web",
		"needs: [go-unit, go-release-lifecycle, go-cli-integration, go-release-packaging]",
		"needs: [build, go-format, go-test, web, web-test, sonar, e2e]",
	} {
		if !strings.Contains(workflow, required) {
			t.Errorf("ci.yml missing %q", required)
		}
	}
	for _, forbidden := range []string{"SONAR_TOKEN:", "secrets.SONAR_TOKEN", "scannerVersion: latest", "@latest", "workflows/dogfood.yml"} {
		if strings.Contains(workflow, forbidden) {
			t.Errorf("ci.yml must not contain %q", forbidden)
		}
	}
	properties := readRepoFile(t, root, ProjectPropertiesPath)
	for _, required := range []string{
		"sonar.projectKey=" + config.ProjectKey,
		"sonar.organization=" + config.Organization,
		"sonar.go.coverage.reportPaths=coverage/go/coverage.out",
		"sonar.javascript.lcov.reportPaths=coverage/web/coverage-web.info",
	} {
		if !strings.Contains(properties, required) {
			t.Errorf("sonar-project.properties missing %q", required)
		}
	}
	for _, spec := range config.ReportSpecs() {
		for _, command := range config.Coverage.Commands {
			for _, report := range command.Reports {
				if report.Path == spec.Path {
					if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(command.Argv[0]))); err != nil {
						t.Errorf("coverage script %s is not a file: %v", command.Argv[0], err)
					}
				}
			}
		}
	}
}

func TestDefaultScannerConfigIsIndependentCopy(t *testing.T) {
	first := DefaultScannerConfig()
	first.SHA256["linux-x64"] = strings.Repeat("0", 64)
	second := DefaultScannerConfig()
	if second.SHA256["linux-x64"] == first.SHA256["linux-x64"] {
		t.Fatal("scanner config map must be copied")
	}
	if err := validateScannerConfig(second); err != nil {
		t.Fatalf("embedded scanner config invalid: %v", err)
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
		{name: "unknown field", old: `"hostUrl": "https://sonarcloud.io",`, new: `"hostUrl": "https://sonarcloud.io", "scanner": {},`, reason: "unknown field"},
		{name: "host", old: `"hostUrl": "https://sonarcloud.io"`, new: `"hostUrl": "http://sonarcloud.io"`, reason: "hostUrl"},
		{name: "command id", old: `"id": "go"`, new: `"id": "../go"`, reason: "id"},
		{name: "empty argv", old: `"argv": ["./scripts/prepare-go-coverage.sh", "coverage/go/coverage.out"]`, new: `"argv": []`, reason: "argv"},
		{name: "unsafe arg", old: `"coverage/go/coverage.out"]`, new: `"coverage/go/coverage.out", "bad\u0000arg"]`, reason: "unsafe"},
		{name: "working dir traversal", old: `"workingDirectory": "."`, new: `"workingDirectory": "../outside"`, reason: "repository-relative"},
		{name: "working dir git", old: `"workingDirectory": "."`, new: `"workingDirectory": ".git"`, reason: ".git"},
		{name: "unknown format", old: `"format": "go-coverprofile"`, new: `"format": "generic"`, reason: "format"},
		{name: "unknown language", old: `"language": "go"`, new: `"language": "rust"`, reason: "language"},
		{name: "language relabel", old: `"format": "go-coverprofile",`, new: `"format": "lcov",`, reason: "cannot use"},
		{name: "duplicate report path", old: `"path": "coverage/go/coverage.out"`, new: `"path": "coverage/web/coverage-web.info"`, reason: "more than once"},
		{name: "report traversal", old: `"path": "coverage/go/coverage.out"`, new: `"path": "../outside.out"`, reason: "repository-relative"},
		{name: "prefix", old: `"targetNamespacePrefix": "local-"`, new: `"targetNamespacePrefix": "main"`, reason: "namespace"},
		{name: "result path", old: `"defaultResultPath": "dist/sonar-local/result.json"`, new: `"defaultResultPath": "/tmp/result.json"`, reason: "repository-relative"},
		{name: "cache path", old: `"toolCacheDir": ".cache/sonar-scanner"`, new: `"toolCacheDir": ".git/cache"`, reason: ".git"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mutated := raw
			if tc.old != "" {
				mutated = strings.Replace(raw, tc.old, tc.new, 1)
				if mutated == raw {
					t.Fatalf("fixture did not contain %q", tc.old)
				}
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
	for name, mutate := range map[string]func(map[string]string){
		"missing project property": func(p map[string]string) { delete(p, "sonar.go.coverage.reportPaths") },
		"missing report scope":     func(p map[string]string) { p["sonar.go.coverage.reportPaths"] = "coverage/other.out" },
		"extra report scope":       func(p map[string]string) { p["sonar.go.coverage.reportPaths"] += ",coverage/extra.out" },
		"extra unconfigured prop":  func(p map[string]string) { p["sonar.python.coverage.reportPaths"] = "coverage/python.xml" },
		"empty scope entry":        func(p map[string]string) { p["sonar.go.coverage.reportPaths"] = "coverage/go/coverage.out," },
		"duplicate scope entry": func(p map[string]string) {
			p["sonar.go.coverage.reportPaths"] = "coverage/go/coverage.out,coverage/go/coverage.out"
		},
		"bad project key":  func(p map[string]string) { p["sonar.projectKey"] = "bad key!" },
		"bad organization": func(p map[string]string) { p["sonar.organization"] = "" },
	} {
		t.Run(name, func(t *testing.T) {
			props := cloneProperties(properties)
			mutate(props)
			if _, err := ParseConfig([]byte(raw), props); err == nil {
				t.Fatal("expected scope/project validation failure")
			}
		})
	}
	if _, err := ParseConfig(append([]byte(raw), []byte("{}")...), properties); err == nil || !strings.Contains(err.Error(), "trailing") {
		t.Fatalf("trailing content should fail, got %v", err)
	}
	emptyCommands := `{"schemaVersion":1,"hostUrl":"https://sonarcloud.io","coverage":{"commands":[]},"local":{"targetNamespacePrefix":"local-","defaultResultPath":"dist/sonar-local/result.json","toolCacheDir":".cache/sonar-scanner"}}`
	if _, err := ParseConfig([]byte(emptyCommands), properties); err == nil || !strings.Contains(err.Error(), "at least one") {
		t.Fatalf("empty commands should fail, got %v", err)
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
	for _, invalid := range []string{"missing-separator\n", "=value\n", "key=one\nkey=two\n"} {
		if _, err := ParseProjectProperties(invalid); err == nil {
			t.Errorf("expected invalid properties failure for %q", invalid)
		}
	}
}

func TestLoadConfigAtSupportsExplicitConfigAndFailsClosed(t *testing.T) {
	root := repoRoot(t)
	config, err := LoadConfigAt(root, DefaultConfigPath)
	if err != nil || config.ProjectKey == "" {
		t.Fatalf("explicit default config failed: %v", err)
	}
	if _, err := LoadConfigAt(root, "../outside.json"); err == nil {
		t.Fatal("absolute/traversal config path should fail")
	}
	if _, err := LoadConfig(t.TempDir()); err == nil {
		t.Fatal("missing config should fail")
	}
	dir := t.TempDir()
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
