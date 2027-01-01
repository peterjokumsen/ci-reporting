package sonarlocal

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestCoverageEnvironmentPolicyIsAllowlistFailClosed(t *testing.T) {
	environ := []string{
		"PATH=/usr/local/go/bin:/opt/tools/bin",
		"HOME=/home/developer",
		"TMPDIR=/tmp/safe-run",
		"LANG=C.UTF-8",
		"CI=true",
		"GOCACHE=/home/developer/.cache/go-build",
		"GOMODCACHE=/home/developer/go/pkg/mod",
		"GOFLAGS=-mod=readonly",
		"GOPROXY=https://proxy.golang.org,direct",
		"VIRTUAL_ENV=/opt/venv",
		"PYTHONPATH=/home/developer/app/src",
		"NODE_OPTIONS=--max-old-space-size=4096",
		"NPM_CONFIG_REGISTRY=https://registry.npmjs.org/",
		"NPM_CONFIG_USERCONFIG=/home/developer/.npmrc",
		"PNPM_HOME=/home/developer/.local/share/pnpm",
		"NX_DAEMON=false",
		"NX_NO_CLOUD=true",
		"NX_SKIP_NX_CACHE=true",
		"HTTP_PROXY=http://proxy.example:8080",
		"NO_PROXY=localhost,.internal",
		"GIT_AUTHOR_NAME=Safe Author",
		"SAFE_MARKER=unrecognized",
		"DATABASE_URL=postgres://user:pass@db.example/app",
		"database_url=postgres://mixed:case@db.example/app",
		"AZURE_STORAGE_CONNECTION_STRING=DefaultEndpointsProtocol=https;AccountName=acct;AccountKey=sentinel;EndpointSuffix=core.windows.net",
		"azure_storage_key=sentinel-key",
		"AZURE_STORAGE_SAS=sv=2022-11-02&sig=sentinel",
		"Azure_Storage_Key=sentinel-mixed-key",
		"SONAR_TOKEN=token=hidden",
		"GITHUB_TOKEN=sentinel-github-token",
		"DB_PASSWORD=sentinel-password",
		"STRIPE_API_KEY=sentinel-api-key",
		"AWS_SECRET_ACCESS_KEY=sentinel-aws-secret",
		"AZURE_CLIENT_SECRET=sentinel-azure-secret",
		"NX_CLOUD_ACCESS_TOKEN=sentinel-nx-token",
		"NPM_CONFIG_AUTH_TOKEN=sentinel-npm-token",
		"UNRECOGNIZED_VARIABLE=sentinel-unrecognized",
		"=C:=C:\\workspace",
		"GOPROXY_LEAK=https://ignored.invalid",
		"HTTPS_PROXY=https://user:pass@proxy.example",
		"NPM_CONFIG_PREFIX=https://user:pass@registry.example",
		"PYTEST_ADDOPTS=--token=sentinel-pytest-token",
		"GOWORK=postgres://user:pass@db.example/app",
	}
	env := safeSubprocessEnvironmentFor(environ, "linux")
	got := map[string]string{}
	keys := make([]string, 0, len(env))
	for _, entry := range env {
		key, value, found := strings.Cut(entry, "=")
		if !found {
			t.Fatalf("malformed environment entry %q", entry)
		}
		if _, duplicate := got[key]; duplicate {
			t.Fatalf("duplicate environment key %q", key)
		}
		got[key] = value
		keys = append(keys, key)
	}
	if !sort.StringsAreSorted(keys) {
		t.Fatalf("environment is not deterministic: %v", keys)
	}
	expected := map[string]string{
		"PATH":                  "/usr/local/go/bin:/opt/tools/bin",
		"HOME":                  "/home/developer",
		"TMPDIR":                "/tmp/safe-run",
		"LANG":                  "C.UTF-8",
		"CI":                    "true",
		"GOCACHE":               "/home/developer/.cache/go-build",
		"GOMODCACHE":            "/home/developer/go/pkg/mod",
		"GOFLAGS":               "-mod=readonly",
		"GOPROXY":               "https://proxy.golang.org,direct",
		"VIRTUAL_ENV":           "/opt/venv",
		"PYTHONPATH":            "/home/developer/app/src",
		"NODE_OPTIONS":          "--max-old-space-size=4096",
		"NPM_CONFIG_REGISTRY":   "https://registry.npmjs.org/",
		"NPM_CONFIG_USERCONFIG": "/home/developer/.npmrc",
		"PNPM_HOME":             "/home/developer/.local/share/pnpm",
		"NX_DAEMON":             "false",
		"NX_NO_CLOUD":           "true",
		"NX_SKIP_NX_CACHE":      "true",
		"HTTP_PROXY":            "http://proxy.example:8080",
		"NO_PROXY":              "localhost,.internal",
	}
	if len(got) != len(expected) {
		t.Fatalf("filtered environment = %v, want %v", got, expected)
	}
	for key, want := range expected {
		if got[key] != want {
			t.Errorf("%s = %q, want %q", key, got[key], want)
		}
	}
	for _, entry := range env {
		for _, forbidden := range []string{"sentinel", "hidden", "user:pass", "DATABASE", "AZURE", "TOKEN", "PASSWORD", "SECRET", "SAFE_MARKER", "UNRECOGNIZED"} {
			if strings.Contains(strings.ToUpper(entry), strings.ToUpper(forbidden)) {
				t.Errorf("filtered environment leaked %q in %q", forbidden, entry)
			}
		}
	}

	windowsEnv := safeSubprocessEnvironmentFor([]string{
		"Path=C:\\Tools;C:\\Windows\\System32",
		"SYSTEMROOT=C:\\Windows",
		"ComSpec=C:\\Windows\\System32\\cmd.exe",
		"PATHEXT=.COM;.EXE;.BAT;.CMD",
		"USERPROFILE=C:\\Users\\developer",
		"APPDATA=C:\\Users\\developer\\AppData\\Roaming",
		"LOCALAPPDATA=C:\\Users\\developer\\AppData\\Local",
		"TEMP=C:\\Temp",
		"TMP=C:\\Temp",
		"NX_DAEMON=false",
		"nx_no_cloud=true",
		"NX_NO_CLOUD=maybe",
		"=C:=C:\\workspace",
		"AZURE_STORAGE_KEY=sentinel-windows-key",
		"Database_Url=postgres://user:pass@db.example/app",
		"GOPROXY=https://user:pass@proxy.example",
	}, "windows")
	windowsGot := map[string]string{}
	for _, entry := range windowsEnv {
		key, value, _ := strings.Cut(entry, "=")
		windowsGot[strings.ToUpper(key)] = value
	}
	for _, key := range []string{"PATH", "SYSTEMROOT", "COMSPEC", "PATHEXT", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "TEMP", "TMP", "NX_DAEMON", "NX_NO_CLOUD"} {
		if _, ok := windowsGot[key]; !ok {
			t.Errorf("Windows environment missing allowlisted %s: %v", key, windowsGot)
		}
	}
	if windowsGot["NX_NO_CLOUD"] != "true" {
		t.Errorf("Windows environment NX_NO_CLOUD = %q, want true", windowsGot["NX_NO_CLOUD"])
	}
	for _, key := range []string{"AZURE_STORAGE_KEY", "DATABASE_URL", "GOPROXY", "=C:"} {
		if _, ok := windowsGot[key]; ok {
			t.Errorf("Windows environment leaked %s: %v", key, windowsGot)
		}
	}
	for _, entry := range windowsEnv {
		if strings.Contains(entry, "sentinel") || strings.Contains(entry, "user:pass") || strings.HasPrefix(entry, "=") {
			t.Errorf("Windows environment leaked %q", entry)
		}
	}
}

func TestSensitiveEnvironmentKeyAndValueDetection(t *testing.T) {
	sensitiveKeys := []string{
		"DATABASE_URL", "database_url", "DatabaseUrl",
		"AZURE_STORAGE_CONNECTION_STRING", "azure_storage_connection_string",
		"AZURE_STORAGE_KEY", "Azure_Storage_Key", "AZURE_STORAGE_SAS",
		"SONAR_TOKEN", "github_token", "DB_PASSWORD", "API_KEY", "MY_SECRET",
		"AWS_SECRET_ACCESS_KEY", "SERVICE_AUTH_HEADER", "NPM_CONFIG_AUTH_TOKEN",
		"NX_CLOUD_ACCESS_TOKEN", "PRIVATE_KEY", "SIGNATURE", "SAS", "CONNECTION_STRING",
	}
	for _, key := range sensitiveKeys {
		if !isSensitiveEnvKey(key) {
			t.Errorf("isSensitiveEnvKey(%q) = false, want true", key)
		}
	}
	safeKeys := []string{"PATH", "HOME", "GOCACHE", "NODE_OPTIONS", "NX_DAEMON", "NX_NO_CLOUD", "GIT_AUTHOR_NAME", "PWD", "LANG", "TMPDIR"}
	for _, key := range safeKeys {
		if isSensitiveEnvKey(key) {
			t.Errorf("isSensitiveEnvKey(%q) = true, want false", key)
		}
	}

	sensitiveValues := []string{
		"postgres://user:pass@db.example/app",
		"https://token@proxy.example",
		"DefaultEndpointsProtocol=https;AccountName=a;AccountKey=secret==;EndpointSuffix=core.windows.net",
		"sv=2022-11-02&ss=b&sig=sentinel",
		"SharedAccessSignature=sv=2022-11-02&sig=sentinel",
		"Server=db;User Id=app;Password=sentinel;",
		"Authorization: Bearer sentinel",
		"NODE_OPTIONS=--token=sentinel",
		`--password=sentinel`,
		`{"accessToken":"sentinel"}`,
		`{"nested":{"clientSecret": "sentinel"}}`,
		"ghp_0123456789abcdefghijklmnopqrstuvwxyz",
		"AKIAIOSFODNN7EXAMPLE",
		"-----BEGIN RSA PRIVATE KEY-----",
		strings.Repeat("a", 86) + "==",
	}
	for _, value := range sensitiveValues {
		if !isSensitiveEnvValue(value) {
			t.Errorf("isSensitiveEnvValue(%q) = false, want true", value)
		}
	}
	safeValues := []string{
		"https://proxy.golang.org,direct",
		"/usr/local/go/bin:/usr/bin",
		"--max-old-space-size=4096",
		"https://registry.npmjs.org/",
		"registry=https://registry.npmjs.org/",
		"localhost,.internal",
		"true",
		"C:\\Windows\\System32",
		`{"parallel":3}`,
		"",
	}
	for _, value := range safeValues {
		if isSensitiveEnvValue(value) {
			t.Errorf("isSensitiveEnvValue(%q) = true, want false", value)
		}
	}
}

func TestCoverageEnvironmentPerVariableValueValidation(t *testing.T) {
	cases := []struct {
		name  string
		key   string
		value string
		want  bool
	}{
		{"nx no cloud true", "NX_NO_CLOUD", "true", true},
		{"nx no cloud false", "NX_NO_CLOUD", "false", true},
		{"nx no cloud malformed", "NX_NO_CLOUD", "1", false},
		{"nx no cloud injection", "NX_NO_CLOUD", "true;sentinel", false},
		{"nx options empty", "NX_TASKS_RUNNER_OPTIONS", "", false},
		{"nx options malformed", "NX_TASKS_RUNNER_OPTIONS", `{"parallel":`, false},
		{"nx options trailing", "NX_TASKS_RUNNER_OPTIONS", `{"parallel":1}{"parallel":2}`, false},
		{"nx options non-object", "NX_TASKS_RUNNER_OPTIONS", `[1,2]`, false},
		{"nx options safe", "NX_TASKS_RUNNER_OPTIONS", `{"parallel":3}`, true},
		{"nx options nested safe", "NX_TASKS_RUNNER_OPTIONS", `{"runnerOptions":{"batch":true,"maxParallel":2},"args":["--verbose","--maxWorkers=2"]}`, true},
		{"nx options duplicate top-level member", "NX_TASKS_RUNNER_OPTIONS", `{"parallel":1,"parallel":2}`, false},
		{"nx options duplicate nested member", "NX_TASKS_RUNNER_OPTIONS", `{"runnerOptions":{"batch":true,"batch":false}}`, false},
		{"nx options duplicate escaped key", "NX_TASKS_RUNNER_OPTIONS", `{"runnerOptions":{"batch":true,"b\u0061tch":false}}`, false},
		{"nx options duplicate credential bypass", "NX_TASKS_RUNNER_OPTIONS", `{"runnerOptions":{"pw":"sentinel-audit"},"runnerOptions":{}}`, false},
		{"nx options duplicate array object member", "NX_TASKS_RUNNER_OPTIONS", `{"tasks":[{"target":"test","target":"build"}]}`, false},
		{"nx options duplicate nested json string", "NX_TASKS_RUNNER_OPTIONS", `{"config":"{\"batch\":true,\"batch\":false}"}`, false},
		{"nx options duplicate escaped nested json string", "NX_TASKS_RUNNER_OPTIONS", `{"config":"{\"batch\":true,\"b\\u0061tch\":false}"}`, false},
		{"nx options duplicate nested credential string", "NX_TASKS_RUNNER_OPTIONS", `{"config":"{\"accessToken\":\"sentinel-audit\",\"accessToken\":\"safe\"}"}`, false},
		{"nx options quoted credential key", "NX_TASKS_RUNNER_OPTIONS", `{"accessToken":"sentinel-audit"}`, false},
		{"nx options nested credential key", "NX_TASKS_RUNNER_OPTIONS", `{"runnerOptions":{"clientSecret":"sentinel-audit"}}`, false},
		{"nx options pass key", "NX_TASKS_RUNNER_OPTIONS", `{"pass":"sentinel-audit"}`, false},
		{"nx options nested pw key", "NX_TASKS_RUNNER_OPTIONS", `{"runnerOptions":{"pw":"sentinel-audit"}}`, false},
		{"nx options safe pass through key", "NX_TASKS_RUNNER_OPTIONS", `{"runnerOptions":{"passThrough":true}}`, true},
		{"nx options nested argument flag", "NX_TASKS_RUNNER_OPTIONS", `{"args":["--password","sentinel-audit"]}`, false},
		{"nx options tabbed nested argument flag", "NX_TASKS_RUNNER_OPTIONS", `{"args":["-q\t--password sentinel-audit"]}`, false},
		{"nx options nested json string", "NX_TASKS_RUNNER_OPTIONS", `{"config":"{\"accessToken\":\"sentinel-audit\"}"}`, false},
		{"nx options malformed nested json string", "NX_TASKS_RUNNER_OPTIONS", `{"config":"{bad}"}`, false},
		{"nx options credential url", "NX_TASKS_RUNNER_OPTIONS", `{"registry":"https://user:pass@registry.invalid"}`, false},
		{"pytest safe", "PYTEST_ADDOPTS", `-q --maxfail=1 --cov=src --cov-report=xml:coverage.xml -k "not integration"`, true},
		{"pytest tab separated password", "PYTEST_ADDOPTS", "-q\t--password sentinel-audit", false},
		{"pytest escaped quoted value", "PYTEST_ADDOPTS", `-k "escaped \"quote\" value"`, true},
		{"pytest escaped space", "PYTEST_ADDOPTS", `-k foo\ bar`, true},
		{"pytest separate password", "PYTEST_ADDOPTS", "--password sentinel-audit", false},
		{"pytest equals password", "PYTEST_ADDOPTS", "--password=sentinel-audit", false},
		{"pytest passwd", "PYTEST_ADDOPTS", "--passwd sentinel-audit", false},
		{"pytest pass", "PYTEST_ADDOPTS", "--pass sentinel-audit", false},
		{"pytest pw", "PYTEST_ADDOPTS", "--pw sentinel-audit", false},
		{"pytest pwd", "PYTEST_ADDOPTS", "--pwd sentinel-audit", false},
		{"pytest passphrase", "PYTEST_ADDOPTS", "--passphrase sentinel-audit", false},
		{"pytest quoted flag", "PYTEST_ADDOPTS", `"--password" sentinel-audit`, false},
		{"pytest token", "PYTEST_ADDOPTS", "--token sentinel-audit", false},
		{"pytest api key", "PYTEST_ADDOPTS", "--api-key sentinel-audit", false},
		{"pytest access token", "PYTEST_ADDOPTS", "--access-token sentinel-audit", false},
		{"pytest authorization", "PYTEST_ADDOPTS", "--authorization 'Bearer sentinel-audit'", false},
		{"pytest override nested flag", "PYTEST_ADDOPTS", "-o addopts=--password=sentinel-audit", false},
		{"pytest credential url", "PYTEST_ADDOPTS", "--endpoint=postgres://user:pass@db.invalid/app", false},
		{"pytest provider token", "PYTEST_ADDOPTS", "--value=ghp_0123456789abcdefghijklmnopqrstuvwxyz", false},
		{"pytest malformed quote", "PYTEST_ADDOPTS", `-k "unterminated`, false},
		{"pytest trailing escape", "PYTEST_ADDOPTS", `-k foo\`, false},
		{"node options safe", "NODE_OPTIONS", "--max-old-space-size=4096 --enable-source-maps", true},
		{"node options separate credential flag", "NODE_OPTIONS", "--token sentinel-audit", false},
		{"go flags safe", "GOFLAGS", "-mod=readonly -trimpath", true},
		{"go flags credential assignment", "GOFLAGS", "-ldflags=-X=main.token=sentinel-audit", false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			env := safeSubprocessEnvironmentFor([]string{testCase.key + "=" + testCase.value}, "linux")
			accepted := len(env) == 1 && env[0] == testCase.key+"="+testCase.value
			if accepted != testCase.want {
				t.Fatalf("safeSubprocessEnvironmentFor(%s=%q) = %v, want accepted=%v", testCase.key, testCase.value, env, testCase.want)
			}
		})
	}
}

func TestCoverageSubprocessPreservesValidatedNxAndArgumentOptions(t *testing.T) {
	repo := t.TempDir()
	bin := t.TempDir()
	writeCoverageFixtureScripts(t, bin)
	configJSON := `{
  "schemaVersion": 1,
  "hostUrl": "https://sonarcloud.io",
  "coverage": {
    "commands": [
      {"id":"nx","argv":["pnpm","nx","run-many","-t","test","--coverage"],"workingDirectory":".","reports":[{"path":"coverage/nx-lcov.info","format":"lcov","language":"javascript"}]}
    ]
  },
  "local":{"targetNamespacePrefix":"local-","defaultResultPath":"dist/sonar-local/result.json","toolCacheDir":".cache/sonar-scanner"}
}`
	properties := "sonar.projectKey=options_fixture\nsonar.organization=example\nsonar.javascript.lcov.reportPaths=coverage/nx-lcov.info\n"
	if err := os.WriteFile(filepath.Join(repo, DefaultConfigPath), []byte(configJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ProjectPropertiesPath), []byte(properties), 0o644); err != nil {
		t.Fatal(err)
	}
	config, err := LoadConfig(repo)
	if err != nil {
		t.Fatal(err)
	}
	safeOptions := map[string]string{
		"NX_NO_CLOUD":             "true",
		"NX_TASKS_RUNNER_OPTIONS": `{"parallel":2,"runnerOptions":{"batch":true},"args":["--verbose","--maxWorkers=2"]}`,
		"PYTEST_ADDOPTS":          `-q --maxfail=1 --cov=src --cov-report=xml:coverage.xml -k "not integration"`,
		"NODE_OPTIONS":            "--max-old-space-size=4096",
		"GOFLAGS":                 "-mod=readonly",
	}
	for key, value := range safeOptions {
		t.Setenv(key, value)
	}
	t.Setenv("NX_CLOUD_ACCESS_TOKEN", "sentinel-nx-cloud-token")
	t.Setenv("GOPROXY", "https://user:sentinel-proxy-pass@proxy.invalid")
	t.Setenv("GOCACHE", t.TempDir())
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	evidence, err := (CommandCoveragePreparer{}).Prepare(context.Background(), repo, config)
	if err != nil {
		t.Fatalf("validated coverage options execution failed: %v", err)
	}
	if ComputeCoverageStatus(evidence.Reports) != CoverageFull {
		t.Fatalf("unexpected coverage evidence: %+v", evidence.Reports)
	}
	data, err := os.ReadFile(filepath.Join(repo, "coverage", "env-nx.txt"))
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	for key, value := range safeOptions {
		if !strings.Contains(content, key+"="+value+"\n") {
			t.Fatalf("Nx coverage child missing validated %s:\n%s", key, content)
		}
	}
	for _, forbidden := range []string{"NX_CLOUD_ACCESS_TOKEN=", "sentinel", "GOPROXY="} {
		if strings.Contains(content, forbidden) {
			t.Fatalf("Nx coverage child leaked %q:\n%s", forbidden, content)
		}
	}
}

func writeCoverageFixtureScripts(t *testing.T, bin string) {
	t.Helper()
	writeExecutable(t, filepath.Join(bin, "go"), `#!/usr/bin/env bash
set -euo pipefail
mkdir -p coverage
env | sort > coverage/env-go.txt
env | sort
env | sort >&2
printf 'mode: atomic\nexample.com/pkg/file.go:1.1,2.2 1 1\n' > coverage/go.out
`)
	writeExecutable(t, filepath.Join(bin, "pytest"), `#!/usr/bin/env bash
set -euo pipefail
mkdir -p coverage
env | sort > coverage/env-python.txt
env | sort
env | sort >&2
printf '<coverage><packages><package name="pkg"><classes><class name="app" filename="pkg/app.py"><lines><line number="1" hits="1"/></lines></class></classes></package></packages></coverage>\n' > coverage/coverage.xml
`)
	writeExecutable(t, filepath.Join(bin, "pnpm"), `#!/usr/bin/env bash
set -euo pipefail
mkdir -p coverage
name="pnpm"
if [[ "${1:-}" == "nx" ]]; then
  name="nx"
fi
env | sort > "coverage/env-${name}.txt"
env | sort
env | sort >&2
case "$name" in
  pnpm) printf 'SF:src/app.ts\nDA:1,1\nend_of_record\n' > coverage/ts-lcov.info ;;
  nx) printf 'SF:src/nx.ts\nDA:1,1\nend_of_record\n' > coverage/nx-lcov.info ;;
esac
`)
}

func syntheticCredentialEnvironment() (map[string]string, map[string]string) {
	sensitive := map[string]string{
		"DATABASE_URL":                    "postgres://sentinel-user:sentinel-pass@db.invalid/app",
		"database_url":                    "postgres://stealth:token@db.invalid/app",
		"AZURE_STORAGE_CONNECTION_STRING": "DefaultEndpointsProtocol=https;AccountName=acct;AccountKey=sentinel-azure-account-key;EndpointSuffix=core.windows.net",
		"Azure_Storage_Key":               "sentinel-azure-storage-key",
		"AZURE_STORAGE_SAS":               "sv=2022-11-02&sig=sentinel-sas-signature",
		"SONAR_TOKEN":                     "sentinel-sonar-token",
		"GITHUB_TOKEN":                    "sentinel-github-token",
		"DB_PASSWORD":                     "sentinel-db-password",
		"API_KEY":                         "sentinel-api-key",
		"AWS_SECRET_ACCESS_KEY":           "sentinel-aws-secret",
		"AZURE_CLIENT_SECRET":             "sentinel-azure-secret",
		"NX_CLOUD_ACCESS_TOKEN":           "sentinel-nx-token",
		"NPM_CONFIG_AUTH_TOKEN":           "sentinel-npm-token",
		"SAFE_MARKER":                     "sentinel-unrecognized-marker",
		"UNRECOGNIZED_MIXED_Case":         "sentinel-unrecognized-mixed",
		"GOPROXY":                         "https://user:sentinel-proxy-pass@proxy.invalid",
		"HTTPS_PROXY":                     "https://sentinel-proxy-token@proxy.invalid",
		"PYTEST_ADDOPTS":                  "--password sentinel-pytest-password",
		"NX_TASKS_RUNNER_OPTIONS":         `{"runnerOptions":{"pw":"sentinel-nx-json-token"},"runnerOptions":{},"args":["--verbose"]}`,
	}
	safe := map[string]string{
		"TMPDIR":                os.TempDir(),
		"VIRTUAL_ENV":           "/safe/venv",
		"NODE_OPTIONS":          "--max-old-space-size=4096",
		"PNPM_HOME":             "/safe/pnpm",
		"NX_DAEMON":             "false",
		"NX_NO_CLOUD":           "true",
		"NX_SKIP_NX_CACHE":      "true",
		"NPM_CONFIG_REGISTRY":   "https://registry.npmjs.org/",
		"NPM_CONFIG_USERCONFIG": "/safe/npmrc",
		"GOFLAGS":               "-mod=readonly",
		"GOSUMDB":               "sum.golang.org",
		"PYTHONPATH":            "src",
		"NO_PROXY":              "localhost,.internal",
	}
	return sensitive, safe
}

func TestCoverageSubprocessesPreserveCredentialFreeToolchains(t *testing.T) {
	repo := t.TempDir()
	bin := t.TempDir()
	writeCoverageFixtureScripts(t, bin)
	configJSON := `{
  "schemaVersion": 1,
  "hostUrl": "https://sonarcloud.io",
  "coverage": {
    "commands": [
      {"id":"go","argv":["go","test","./..."],"workingDirectory":".","reports":[{"path":"coverage/go.out","format":"go-coverprofile","language":"go"}]},
      {"id":"python","argv":["pytest","--cov=."],"workingDirectory":".","reports":[{"path":"coverage/coverage.xml","format":"cobertura","language":"python"}]},
      {"id":"typescript","argv":["pnpm","test:coverage"],"workingDirectory":".","reports":[{"path":"coverage/ts-lcov.info","format":"lcov","language":"typescript"}]},
      {"id":"nx","argv":["pnpm","nx","run-many","-t","test","--coverage"],"workingDirectory":".","reports":[{"path":"coverage/nx-lcov.info","format":"lcov","language":"javascript"}]}
    ]
  },
  "local":{"targetNamespacePrefix":"local-","defaultResultPath":"dist/sonar-local/result.json","toolCacheDir":".cache/sonar-scanner"}
}`
	properties := `sonar.projectKey=toolchain_fixture
sonar.organization=example
sonar.go.coverage.reportPaths=coverage/go.out
sonar.javascript.lcov.reportPaths=coverage/ts-lcov.info,coverage/nx-lcov.info
sonar.python.coverage.reportPaths=coverage/coverage.xml
`
	if err := os.WriteFile(filepath.Join(repo, DefaultConfigPath), []byte(configJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ProjectPropertiesPath), []byte(properties), 0o644); err != nil {
		t.Fatal(err)
	}
	config, err := LoadConfig(repo)
	if err != nil {
		t.Fatal(err)
	}
	sensitive, safe := syntheticCredentialEnvironment()
	for key, value := range sensitive {
		t.Setenv(key, value)
	}
	for key, value := range safe {
		t.Setenv(key, value)
	}
	goCache := t.TempDir()
	t.Setenv("GOCACHE", goCache)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	evidence, err := (CommandCoveragePreparer{}).Prepare(context.Background(), repo, config)
	if err != nil {
		t.Fatalf("credential-free coverage execution failed: %v", err)
	}
	if ComputeCoverageStatus(evidence.Reports) != CoverageFull || len(evidence.Reports) != 4 {
		t.Fatalf("unexpected coverage evidence: %+v", evidence.Reports)
	}
	for _, report := range evidence.Reports {
		if report.Status != CoverageStatusAvailable || report.Bytes == 0 || report.SHA256 == "" {
			t.Fatalf("report not prepared: %+v", report)
		}
	}
	for _, name := range []string{"go", "python", "pnpm", "nx"} {
		data, err := os.ReadFile(filepath.Join(repo, "coverage", "env-"+name+".txt"))
		if err != nil {
			t.Fatalf("read %s environment: %v", name, err)
		}
		content := string(data)
		for key, value := range sensitive {
			if strings.Contains(content, value) || strings.Contains(content, key+"=") {
				t.Fatalf("%s coverage child inherited sensitive %s", name, key)
			}
		}
		for _, required := range []string{
			"GOCACHE=" + goCache,
			"TMPDIR=" + safe["TMPDIR"],
			"VIRTUAL_ENV=/safe/venv",
			"NODE_OPTIONS=--max-old-space-size=4096",
			"PNPM_HOME=/safe/pnpm",
			"NX_DAEMON=false",
			"NX_NO_CLOUD=true",
			"NX_SKIP_NX_CACHE=true",
			"NPM_CONFIG_REGISTRY=https://registry.npmjs.org/",
			"NPM_CONFIG_USERCONFIG=/safe/npmrc",
			"GOFLAGS=-mod=readonly",
			"GOSUMDB=sum.golang.org",
			"PYTHONPATH=src",
			"NO_PROXY=localhost,.internal",
			"PATH=" + bin + string(os.PathListSeparator),
		} {
			if !strings.Contains(content, required) {
				t.Fatalf("%s coverage child missing safe environment %q:\n%s", name, required, content)
			}
		}
		for _, forbidden := range []string{"GOPROXY=", "HTTPS_PROXY=", "PYTEST_ADDOPTS="} {
			if strings.Contains(content, forbidden) {
				t.Fatalf("%s coverage child inherited credential-bearing allowed key %q", name, forbidden)
			}
		}
	}
}

func TestCoverageChildOutputAndResultNeverContainSyntheticCredentials(t *testing.T) {
	script := `#!/usr/bin/env bash
set -euo pipefail
mkdir -p coverage
env | sort > coverage/env-all.txt
printf 'STDOUT-BEGIN\n'
env | sort
printf 'STDERR-BEGIN\n' >&2
env | sort >&2
exit 7
`
	files := map[string]string{
		DefaultConfigPath:     fixtureConfig(`{"id":"go","argv":["./scripts/cov.sh"],"workingDirectory":".","reports":[{"path":"coverage/go.out","format":"go-coverprofile","language":"go"}]}`),
		ProjectPropertiesPath: "sonar.projectKey=env_fixture\nsonar.organization=example\nsonar.go.coverage.reportPaths=coverage/go.out\n",
		"scripts/cov.sh":      script,
	}
	repo, _ := createFixtureRepository(t, files)
	config, err := LoadConfig(repo)
	if err != nil {
		t.Fatal(err)
	}
	sensitive, safe := syntheticCredentialEnvironment()
	for key, value := range sensitive {
		t.Setenv(key, value)
	}
	for key, value := range safe {
		t.Setenv(key, value)
	}
	goCache := t.TempDir()
	t.Setenv("GOCACHE", goCache)
	t.Setenv("PATH", os.Getenv("PATH"))
	runner := Runner{
		Git:      CommandGitInspector{},
		Coverage: CommandCoveragePreparer{},
		Tools:    &fakeTools{},
		Scanner:  &fakeScanner{},
		Server: &fakeServer{
			org:     OrganizationCapability{Subscription: PlanTeam},
			project: ProjectCapability{Key: config.ProjectKey, Organization: config.Organization, Qualifier: "TRK", Visibility: VisibilityPrivate},
		},
		Now:   func() time.Time { return time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC) },
		Sleep: func(context.Context, time.Duration) error { return nil },
	}
	result := runner.Run(context.Background(), Request{
		RepoRoot: repo,
		Config:   config,
		Random:   strings.NewReader("12345678"),
	})
	if result.Status != StatusUnavailable || result.ExitCode != ExitUnavailable {
		t.Fatalf("credential isolation failure result = %+v", result)
	}
	if err := result.Validate(); err != nil {
		t.Fatalf("invalid canonical result: %v", err)
	}
	encoded, err := result.MarshalJSONBytes()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseResult(encoded); err != nil {
		t.Fatalf("canonical result failed parse: %v\n%s", err, encoded)
	}
	diagnostics := ""
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.Code == "coverage-unavailable" {
			diagnostics += diagnostic.Message
		}
	}
	if diagnostics == "" {
		t.Fatalf("missing coverage failure diagnostic: %+v", result.Diagnostics)
	}
	if !strings.Contains(diagnostics, "STDOUT-BEGIN") || !strings.Contains(diagnostics, "STDERR-BEGIN") {
		t.Fatalf("coverage failure did not capture stdout/stderr: %s", diagnostics)
	}
	if !strings.Contains(diagnostics, "GOCACHE="+goCache) {
		t.Fatalf("coverage child did not receive safe runtime environment: %s", diagnostics)
	}
	envData, err := os.ReadFile(filepath.Join(repo, "coverage", "env-all.txt"))
	if err != nil {
		t.Fatal(err)
	}
	envDump := string(envData)
	for key, value := range sensitive {
		for name, content := range map[string]string{
			"environment": envDump,
			"diagnostic":  diagnostics,
			"result JSON": string(encoded),
		} {
			if strings.Contains(content, value) || strings.Contains(content, key+"=") {
				t.Fatalf("%s leaked synthetic credential %s", name, key)
			}
		}
	}
	if !strings.Contains(envDump, "GOCACHE="+goCache) {
		t.Fatalf("coverage child environment missing GOCACHE:\n%s", envDump)
	}
}
