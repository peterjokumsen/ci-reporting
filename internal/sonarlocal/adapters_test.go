package sonarlocal

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestCommandScannerUsesMinimalEnvironmentAndParsesMetadata(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, "env.txt")
	allEnvFile := filepath.Join(dir, "all-env.txt")
	argsFile := filepath.Join(dir, "args.txt")
	metadataPath := filepath.Join(dir, "report-task.txt")
	script := filepath.Join(dir, "fake-scanner")
	scriptBody := fmt.Sprintf(`#!/usr/bin/env bash
set -euo pipefail
mode="${1:-ok}"
shift || true
printf '%%s' "$SONAR_TOKEN" > %s
env | sort > %s
printf '%%s\n' "$@" > %s
case "$mode" in
  fail) echo "scanner failed output"; exit 1 ;;
  skip) echo "scanner output without metadata"; exit 0 ;;
  bad) printf 'bad-line\n' > %s; exit 0 ;;
esac
printf 'projectKey=proj\nserverUrl=https://sonarcloud.io\nceTaskId=AY1\n' > %s
echo "scanner output ok"
`, strconv.Quote(envFile), strconv.Quote(allEnvFile), strconv.Quote(argsFile), strconv.Quote(metadataPath), strconv.Quote(metadataPath))
	if err := os.WriteFile(script, []byte(scriptBody), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GITHUB_TOKEN", "must-not-leak")
	t.Setenv("UNRELATED_SECRET", "must-not-leak")
	request := ScanRequest{
		RepoRoot:     dir,
		Executable:   script,
		Args:         []string{"ok", "-Dsonar.scanner.metadataFilePath=" + metadataPath},
		Token:        "developer-token",
		MetadataPath: metadataPath,
	}
	outcome, err := (CommandScanner{}).Run(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.Metadata.ProjectKey != "proj" || outcome.Metadata.CETaskID != "AY1" {
		t.Fatalf("unexpected metadata: %+v", outcome.Metadata)
	}
	if !strings.Contains(outcome.OutputTail, "scanner output ok") {
		t.Fatalf("output tail = %q", outcome.OutputTail)
	}
	tokenData, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(tokenData) != "developer-token" {
		t.Fatalf("scanner token env = %q", tokenData)
	}
	envData, err := os.ReadFile(allEnvFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"GITHUB_TOKEN", "UNRELATED_SECRET", "must-not-leak"} {
		if strings.Contains(string(envData), forbidden) {
			t.Fatalf("scanner environment leaked %q:\n%s", forbidden, envData)
		}
	}
	argsData, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(argsData), "metadataFilePath") {
		t.Fatalf("args not forwarded: %q", argsData)
	}

	failRequest := request
	failRequest.Args = []string{"fail", "-Dsonar.scanner.metadataFilePath=" + metadataPath}
	outcome, err = (CommandScanner{}).Run(context.Background(), failRequest)
	if err == nil || !strings.Contains(outcome.OutputTail, "scanner failed output") {
		t.Fatalf("failure outcome = %+v err=%v", outcome, err)
	}
	skipRequest := request
	skipRequest.Args = []string{"skip"}
	if _, err := (CommandScanner{}).Run(context.Background(), skipRequest); err == nil {
		t.Fatal("missing metadata should fail")
	}
	badRequest := request
	badRequest.Args = []string{"bad"}
	if _, err := (CommandScanner{}).Run(context.Background(), badRequest); err == nil {
		t.Fatal("invalid metadata should fail")
	}
}

func runGitCommand(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func TestCommandGitInspectorReadsCleanCandidateAndBaseline(t *testing.T) {
	dir := t.TempDir()
	runGitCommand(t, dir, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "file.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCommand(t, dir, "add", "file.txt")
	runGitCommand(t, dir, "commit", "-q", "-m", "base")
	mainSHA := runGitCommand(t, dir, "rev-parse", "HEAD")
	runGitCommand(t, dir, "checkout", "-q", "-b", "feature")
	if err := os.WriteFile(filepath.Join(dir, "feature.txt"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCommand(t, dir, "add", "feature.txt")
	runGitCommand(t, dir, "commit", "-q", "-m", "feature")
	featureSHA := runGitCommand(t, dir, "rev-parse", "HEAD")

	candidate, err := (CommandGitInspector{}).Inspect(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if candidate.CommitSHA != featureSHA || candidate.Branch != "feature" || !candidate.Clean || candidate.BaselineBranch != "main" || candidate.BaselineSHA != mainSHA {
		t.Fatalf("unexpected candidate: %+v", candidate)
	}
	if err := os.WriteFile(filepath.Join(dir, "file.txt"), []byte("dirty\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	candidate, err = (CommandGitInspector{}).Inspect(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if candidate.Clean {
		t.Fatal("modified tracked file should mark candidate dirty")
	}
	runGitCommand(t, dir, "checkout", "--", "file.txt")
	if err := os.WriteFile(filepath.Join(dir, "untracked.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	candidate, err = (CommandGitInspector{}).Inspect(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if candidate.Clean {
		t.Fatal("untracked file should mark candidate dirty")
	}
	if _, err := (CommandGitInspector{}).Inspect(context.Background(), t.TempDir()); err == nil {
		t.Fatal("non-git directory should fail")
	}
	noBaseline := t.TempDir()
	runGitCommand(t, noBaseline, "init", "-q", "-b", "trunk")
	if err := os.WriteFile(filepath.Join(noBaseline, "file.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCommand(t, noBaseline, "add", "file.txt")
	runGitCommand(t, noBaseline, "commit", "-q", "-m", "base")
	if _, err := (CommandGitInspector{}).Inspect(context.Background(), noBaseline); err == nil {
		t.Fatal("missing main/master/origin baseline should fail")
	}
}

func TestCommandGitInspectorUsesOriginHeadBaseline(t *testing.T) {
	dir := t.TempDir()
	runGitCommand(t, dir, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "file.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCommand(t, dir, "add", "file.txt")
	runGitCommand(t, dir, "commit", "-q", "-m", "base")
	baseSHA := runGitCommand(t, dir, "rev-parse", "HEAD")
	runGitCommand(t, dir, "update-ref", "refs/remotes/origin/main", baseSHA)
	runGitCommand(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	runGitCommand(t, dir, "checkout", "-q", "-b", "feature")
	if err := os.WriteFile(filepath.Join(dir, "feature.txt"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCommand(t, dir, "add", "feature.txt")
	runGitCommand(t, dir, "commit", "-q", "-m", "feature")
	candidate, err := (CommandGitInspector{}).Inspect(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if candidate.BaselineBranch != "main" || candidate.BaselineSHA != baseSHA {
		t.Fatalf("origin baseline not resolved: %+v", candidate)
	}
}

func setupMixedCoverageRepo(t *testing.T) (string, Config) {
	t.Helper()
	repo := t.TempDir()
	writeExecutable(t, filepath.Join(repo, "scripts", "go-coverage.sh"), `#!/usr/bin/env bash
set -euo pipefail
mkdir -p coverage/go
printf 'mode: atomic\nexample.com/pkg/file.go:1.1,2.2 1 1\n' > coverage/go/coverage.out
`)
	writeExecutable(t, filepath.Join(repo, "scripts", "ts-coverage.sh"), `#!/usr/bin/env bash
set -euo pipefail
mkdir -p coverage/ts
printf 'SF:src/app.ts\nDA:1,1\nend_of_record\n' > coverage/ts/lcov.info
`)
	writeExecutable(t, filepath.Join(repo, "scripts", "py-coverage.sh"), `#!/usr/bin/env bash
set -euo pipefail
mkdir -p coverage/python
printf '<coverage><packages><package name="p"><classes><class name="A" filename="pkg/a.py"><lines><line number="1" hits="1"/></lines></class></classes></package></packages></coverage>\n' > coverage/python/coverage.xml
`)
	configJSON := `{
  "schemaVersion": 1,
  "hostUrl": "https://sonarcloud.io",
  "coverage": {
    "commands": [
      {"id":"go","argv":["./scripts/go-coverage.sh"],"workingDirectory":".","reports":[{"path":"coverage/go/coverage.out","format":"go-coverprofile","language":"go"}]},
      {"id":"ts","argv":["./scripts/ts-coverage.sh"],"workingDirectory":".","reports":[{"path":"coverage/ts/lcov.info","format":"lcov","language":"typescript"}]},
      {"id":"py","argv":["./scripts/py-coverage.sh"],"workingDirectory":".","reports":[{"path":"coverage/python/coverage.xml","format":"cobertura","language":"python"}]}
    ]
  },
  "local":{"targetNamespacePrefix":"local-","defaultResultPath":"dist/sonar-local/result.json","toolCacheDir":".cache/sonar-scanner"}
}`
	properties := `sonar.projectKey=example_project
sonar.organization=example-org
sonar.go.coverage.reportPaths=coverage/go/coverage.out
sonar.javascript.lcov.reportPaths=coverage/ts/lcov.info
sonar.python.coverage.reportPaths=coverage/python/coverage.xml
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
	return repo, config
}

func TestCommandCoveragePreparerSupportsMixedLanguagesAndVerifiesEvidence(t *testing.T) {
	repo, config := setupMixedCoverageRepo(t)
	preparer := CommandCoveragePreparer{}
	evidence, err := preparer.Prepare(context.Background(), repo, config)
	if err != nil {
		t.Fatalf("mixed Prepare: %v", err)
	}
	if ComputeCoverageStatus(evidence.Reports) != CoverageFull || len(evidence.Reports) != 3 {
		t.Fatalf("unexpected mixed coverage: %+v", evidence.Reports)
	}
	if err := ValidateCoverageEvidenceConfig(config, evidence.Reports); err != nil {
		t.Fatalf("prepared evidence does not match config: %v", err)
	}
	for _, report := range evidence.Reports {
		if err := ValidateCoverageDigest(report); err != nil {
			t.Fatalf("invalid report %+v: %v", report, err)
		}
	}
	if err := preparer.Verify(context.Background(), repo, evidence); err != nil {
		t.Fatalf("fresh evidence should verify: %v", err)
	}
	goPath := filepath.Join(repo, "coverage", "go", "coverage.out")
	original, err := os.ReadFile(goPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(goPath, []byte("mode: atomic\nexample.com/pkg/other.go:1.1,2.2 1 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := preparer.Verify(context.Background(), repo, evidence); err == nil {
		t.Fatal("replaced coverage report should fail verification")
	}
	if err := os.WriteFile(goPath, []byte("invalid\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := preparer.Verify(context.Background(), repo, evidence); err == nil {
		t.Fatal("invalid coverage report should fail verification")
	}
	if err := os.WriteFile(goPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := preparer.Verify(context.Background(), repo, evidence); err == nil {
		t.Fatal("empty coverage report should fail verification")
	}
	if err := os.Remove(goPath); err != nil {
		t.Fatal(err)
	}
	if err := preparer.Verify(context.Background(), repo, evidence); err == nil {
		t.Fatal("missing coverage report should fail verification")
	}
	if err := os.WriteFile(goPath, original, 0o644); err != nil {
		t.Fatal(err)
	}
	changed := evidence
	changed.Reports = append([]CoverageReport(nil), evidence.Reports...)
	changed.Reports[0].Format = FormatLCOV
	if err := preparer.Verify(context.Background(), repo, changed); err == nil {
		t.Fatal("metadata change should fail verification")
	}
	empty := CoverageEvidence{}
	if err := preparer.Verify(context.Background(), repo, empty); err == nil {
		t.Fatal("empty evidence should fail verification")
	}
}

func TestCommandCoveragePreparerFailsClosedForEachFailureMode(t *testing.T) {
	baseJSON := `{
  "schemaVersion": 1,
  "hostUrl": "https://sonarcloud.io",
  "coverage": {"commands": [
    {"id":"go","argv":["%s"],"workingDirectory":"%s","reports":[{"path":"coverage/go/coverage.out","format":"go-coverprofile","language":"go"}]}
  ]},
  "local":{"targetNamespacePrefix":"local-","defaultResultPath":"dist/sonar-local/result.json","toolCacheDir":".cache/sonar-scanner"}
}`
	properties := `sonar.projectKey=example_project
sonar.organization=example-org
sonar.go.coverage.reportPaths=coverage/go/coverage.out
`
	newRepo := func(t *testing.T, argv, workingDir, script string) (string, Config) {
		t.Helper()
		repo := t.TempDir()
		if script != "" {
			writeExecutable(t, filepath.Join(repo, "scripts", "cov.sh"), script)
		}
		if err := os.MkdirAll(filepath.Join(repo, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		configData := fmt.Sprintf(baseJSON, argv, workingDir)
		if err := os.WriteFile(filepath.Join(repo, DefaultConfigPath), []byte(configData), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, ProjectPropertiesPath), []byte(properties), 0o644); err != nil {
			t.Fatal(err)
		}
		config, err := LoadConfig(repo)
		if err != nil {
			t.Fatal(err)
		}
		return repo, config
	}
	writeGo := func(body string) string {
		return `#!/usr/bin/env bash
set -euo pipefail
mkdir -p coverage/go
` + body
	}
	validScript := writeGo(`printf 'mode: atomic\nexample.com/pkg/file.go:1.1,2.2 1 1\n' > coverage/go/coverage.out`)
	t.Run("missing report", func(t *testing.T) {
		repo := t.TempDir()
		writeExecutable(t, filepath.Join(repo, "scripts", "cov.sh"), "#!/usr/bin/env bash\nexit 0\n")
		_ = os.WriteFile(filepath.Join(repo, DefaultConfigPath), []byte(fmt.Sprintf(baseJSON, "./scripts/cov.sh", ".")), 0o644)
		_ = os.WriteFile(filepath.Join(repo, ProjectPropertiesPath), []byte(properties), 0o644)
		config, err := LoadConfig(repo)
		if err != nil {
			t.Fatal(err)
		}
		evidence, err := (CommandCoveragePreparer{}).Prepare(context.Background(), repo, config)
		if err == nil || evidence.Reports[0].Status != CoverageStatusMissing {
			t.Fatalf("missing report = %+v err=%v", evidence, err)
		}
	})
	t.Run("empty report", func(t *testing.T) {
		repo, config := newRepo(t, "./scripts/cov.sh", ".", writeGo(`: > coverage/go/coverage.out`))
		evidence, err := (CommandCoveragePreparer{}).Prepare(context.Background(), repo, config)
		if err == nil || evidence.Reports[0].Status != CoverageStatusInvalid {
			t.Fatalf("empty report = %+v err=%v", evidence, err)
		}
	})
	t.Run("invalid report", func(t *testing.T) {
		repo, config := newRepo(t, "./scripts/cov.sh", ".", writeGo(`printf 'invalid\n' > coverage/go/coverage.out`))
		evidence, err := (CommandCoveragePreparer{}).Prepare(context.Background(), repo, config)
		if err == nil || evidence.Reports[0].Status != CoverageStatusInvalid {
			t.Fatalf("invalid report = %+v err=%v", evidence, err)
		}
	})
	t.Run("stale report", func(t *testing.T) {
		repo, config := newRepo(t, "./scripts/cov.sh", ".", writeGo(`printf 'mode: atomic\nexample.com/pkg/file.go:1.1,2.2 1 1\n' > coverage/go/coverage.out
touch -d '2020-01-01T00:00:00Z' coverage/go/coverage.out`))
		evidence, err := (CommandCoveragePreparer{}).Prepare(context.Background(), repo, config)
		if err == nil || evidence.Reports[0].Status != CoverageStatusStale {
			t.Fatalf("stale report = %+v err=%v", evidence, err)
		}
	})
	t.Run("command failure", func(t *testing.T) {
		repo, config := newRepo(t, "./scripts/cov.sh", ".", "#!/usr/bin/env bash\necho boom >&2\nexit 3\n")
		evidence, err := (CommandCoveragePreparer{}).Prepare(context.Background(), repo, config)
		if err == nil || evidence.Reports[0].Status != CoverageStatusMissing || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("command failure = %+v err=%v", evidence, err)
		}
	})
	t.Run("missing executable", func(t *testing.T) {
		repo, config := newRepo(t, "./scripts/missing.sh", ".", "")
		evidence, err := (CommandCoveragePreparer{}).Prepare(context.Background(), repo, config)
		if err == nil || evidence.Reports[0].Status != CoverageStatusMissing {
			t.Fatalf("missing executable = %+v err=%v", evidence, err)
		}
	})
	t.Run("non-executable script", func(t *testing.T) {
		repo := t.TempDir()
		if err := os.MkdirAll(filepath.Join(repo, "scripts"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, "scripts", "cov.sh"), []byte(validScript), 0o644); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(repo, DefaultConfigPath), []byte(fmt.Sprintf(baseJSON, "./scripts/cov.sh", ".")), 0o644)
		_ = os.WriteFile(filepath.Join(repo, ProjectPropertiesPath), []byte(properties), 0o644)
		config, err := LoadConfig(repo)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := (CommandCoveragePreparer{}).Prepare(context.Background(), repo, config); err == nil {
			t.Fatal("non-executable script should fail")
		}
	})
	t.Run("missing working directory", func(t *testing.T) {
		repo, config := newRepo(t, "./scripts/cov.sh", "missing", validScript)
		if _, err := (CommandCoveragePreparer{}).Prepare(context.Background(), repo, config); err == nil {
			t.Fatal("missing working directory should fail")
		}
	})
	t.Run("existing report path is directory", func(t *testing.T) {
		repo, config := newRepo(t, "./scripts/cov.sh", ".", validScript)
		if err := os.MkdirAll(filepath.Join(repo, "coverage", "go", "coverage.out"), 0o755); err != nil {
			t.Fatal(err)
		}
		evidence, err := (CommandCoveragePreparer{}).Prepare(context.Background(), repo, config)
		if err == nil || evidence.Reports[0].Status != CoverageStatusInvalid {
			t.Fatalf("directory report = %+v err=%v", evidence, err)
		}
	})
	t.Run("report symlink escape", func(t *testing.T) {
		outside := filepath.Join(t.TempDir(), "outside.out")
		if err := os.WriteFile(outside, []byte("mode: atomic\na.go:1.1,2.2 1 1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		repo, config := newRepo(t, "./scripts/cov.sh", ".", "#!/usr/bin/env bash\nln -sf \""+outside+"\" coverage/go/coverage.out\n")
		if err := os.MkdirAll(filepath.Join(repo, "coverage", "go"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := (CommandCoveragePreparer{}).Prepare(context.Background(), repo, config); err == nil {
			t.Fatal("symlink escape should fail")
		}
	})
}

func TestCommandCoveragePreparerStripsSecretsAndSupportsWorkingDirectoryAndBareCommands(t *testing.T) {
	repo := t.TempDir()
	bin := t.TempDir()
	envFile := filepath.Join(repo, "env.txt")
	writeExecutable(t, filepath.Join(bin, "fake-native"), `#!/usr/bin/env bash
set -euo pipefail
env | sort > "$PWD/../env.txt"
mkdir -p ../coverage/out
printf 'SF:src/app.ts\nDA:1,1\nend_of_record\n' > ../coverage/out/lcov.info
`)
	if err := os.MkdirAll(filepath.Join(repo, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	configJSON := `{
  "schemaVersion": 1,
  "hostUrl": "https://sonarcloud.io",
  "coverage": {"commands": [
    {"id":"native","argv":["fake-native"],"workingDirectory":"sub","reports":[{"path":"coverage/out/lcov.info","format":"lcov","language":"typescript"}]}
  ]},
  "local":{"targetNamespacePrefix":"local-","defaultResultPath":"dist/sonar-local/result.json","toolCacheDir":".cache/sonar-scanner"}
}`
	properties := "sonar.projectKey=x\nsonar.organization=y\nsonar.javascript.lcov.reportPaths=coverage/out/lcov.info\n"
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
	safeCache := t.TempDir()
	unsafeMarker := "must-not-leak-marker"
	t.Setenv("SAFE_MARKER", unsafeMarker)
	t.Setenv("TMPDIR", safeCache)
	t.Setenv("GOCACHE", safeCache)
	t.Setenv("SONAR_TOKEN", "must-not-leak-sonar")
	t.Setenv("GITHUB_TOKEN", "must-not-leak-github")
	t.Setenv("UNRELATED_SECRET", "must-not-leak-secret")
	t.Setenv("GIT_AUTHOR_NAME", "must-not-leak-git-author")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	evidence, err := (CommandCoveragePreparer{}).Prepare(context.Background(), repo, config)
	if err != nil {
		t.Fatal(err)
	}
	if evidence.Reports[0].Status != CoverageStatusAvailable {
		t.Fatalf("native command report failed: %+v", evidence.Reports)
	}
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	for _, forbidden := range []string{"must-not-leak", "SAFE_MARKER=", "SONAR_TOKEN=", "GITHUB_TOKEN=", "UNRELATED_SECRET=", "GIT_AUTHOR_NAME="} {
		if strings.Contains(content, forbidden) {
			t.Fatalf("coverage build environment leaked %q:\n%s", forbidden, content)
		}
	}
	for _, required := range []string{"GOCACHE=" + safeCache, "TMPDIR=" + safeCache, "PATH="} {
		if !strings.Contains(content, required) {
			t.Fatalf("coverage build environment missing %q", required)
		}
	}
	if tailString("0123456789", 4) != "6789" || tailString("abc", 0) != "abc" {
		t.Fatal("unexpected tail truncation")
	}
}

func TestCoverageEvidenceComparisonAndScopeValidation(t *testing.T) {
	repo, config := setupMixedCoverageRepo(t)
	evidence, err := (CommandCoveragePreparer{}).Prepare(context.Background(), repo, config)
	if err != nil {
		t.Fatal(err)
	}
	reports := evidence.Reports
	if err := CompareCoverageEvidence(reports, append([]CoverageReport(nil), reports...)); err != nil {
		t.Fatal(err)
	}
	if err := CompareCoverageEvidence(reports, reports[:1]); err == nil {
		t.Fatal("short evidence should fail")
	}
	changed := append([]CoverageReport(nil), reports...)
	changed[0].SHA256 = strings.Repeat("f", 64)
	if err := CompareCoverageEvidence(reports, changed); err == nil {
		t.Fatal("changed digest should fail")
	}
	if err := CompareCoverageEvidence(reports, append(append([]CoverageReport(nil), reports...), reports[0])); err == nil {
		t.Fatal("extra report should fail")
	}
	duplicate := append(append([]CoverageReport(nil), reports...), reports[0])
	duplicate[len(duplicate)-1].Path = "other.out"
	_ = duplicate
	missing := reports[1:]
	if err := ValidateCoverageEvidenceConfig(config, missing); err == nil {
		t.Fatal("incomplete scope should fail")
	}
	outside := append([]CoverageReport(nil), reports...)
	outside[0].Path = "outside.out"
	if err := ValidateCoverageEvidenceConfig(config, outside); err == nil {
		t.Fatal("outside report should fail")
	}
	dup := append([]CoverageReport(nil), reports...)
	dup[1] = dup[0]
	if err := ValidateCoverageEvidenceConfig(config, dup); err == nil {
		t.Fatal("duplicate report should fail")
	}
	if _, _, err := scannerPlatform("linux", "amd64"); err != nil {
		t.Fatal(err)
	}
}
