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

func setupCoverageRepo(t *testing.T) (string, Config) {
	t.Helper()
	sourceRoot := repoRoot(t)
	repo := t.TempDir()
	for _, relative := range []string{
		"config/sonar-scanner.json", "sonar-project.properties",
		"scripts/prepare-go-coverage.sh", "scripts/prepare-web-coverage.sh",
	} {
		data, err := os.ReadFile(filepath.Join(sourceRoot, filepath.FromSlash(relative)))
		if err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(repo, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o644)
		if strings.HasPrefix(relative, "scripts/") {
			mode = 0o755
		}
		if err := os.WriteFile(target, data, mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(repo, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	config, err := LoadConfig(repo)
	if err != nil {
		t.Fatal(err)
	}
	return repo, config
}

func TestScriptCoveragePreparerProducesFreshReportsAndFailsClosed(t *testing.T) {
	repo, config := setupCoverageRepo(t)
	bin := t.TempDir()
	fakeGo := `#!/usr/bin/env bash
set -euo pipefail
if [[ "${MOCK_GO_FAIL:-}" == "1" ]]; then echo "go failed" >&2; exit 1; fi
profile=""
for arg in "$@"; do
  case "$arg" in -coverprofile=*) profile="${arg#-coverprofile=}" ;; esac
done
printf 'mode: atomic\nexample.com/pkg/file.go:1.1,2.2 1 1\n' > "$profile"
if [[ "${MOCK_GO_OLD:-}" == "1" ]]; then touch -d '2020-01-01T00:00:00Z' "$profile"; fi
`
	fakePNPM := `#!/usr/bin/env bash
set -euo pipefail
if [[ "${1:-}" != "test:coverage" || "${2:-}" != "--watch=false" ]]; then exit 2; fi
mkdir -p coverage/ci-dashboard
if [[ "${MOCK_WEB_MISSING:-}" == "1" ]]; then exit 0; fi
printf 'SF:src/app.ts\nDA:1,1\nend_of_record\n' > coverage/ci-dashboard/lcov.info
if [[ "${MOCK_WEB_INVALID:-}" == "1" ]]; then printf 'invalid\n' > coverage/ci-dashboard/lcov.info; fi
`
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(fakeGo), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "pnpm"), []byte(fakePNPM), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	evidence, err := (ScriptCoveragePreparer{}).Prepare(context.Background(), repo, config)
	if err != nil {
		t.Fatal(err)
	}
	if ComputeCoverageStatus(evidence.Reports) != CoverageFull {
		t.Fatalf("coverage not full: %+v", evidence.Reports)
	}
	for _, report := range evidence.Reports {
		if err := ValidateCoverageDigest(report); err != nil {
			t.Fatalf("invalid report %+v: %v", report, err)
		}
	}

	t.Setenv("MOCK_WEB_MISSING", "1")
	evidence, err = (ScriptCoveragePreparer{}).Prepare(context.Background(), repo, config)
	if err == nil || ComputeCoverageStatus(evidence.Reports) != CoveragePartial {
		t.Fatalf("missing web report should be partial: reports=%+v err=%v", evidence.Reports, err)
	}
	t.Setenv("MOCK_WEB_MISSING", "0")

	t.Setenv("MOCK_WEB_INVALID", "1")
	evidence, err = (ScriptCoveragePreparer{}).Prepare(context.Background(), repo, config)
	if err == nil || evidence.Reports[1].Status == CoverageStatusAvailable {
		t.Fatalf("invalid web report result: reports=%+v err=%v", evidence.Reports, err)
	}
	t.Setenv("MOCK_WEB_INVALID", "0")

	t.Setenv("MOCK_GO_OLD", "1")
	evidence, err = (ScriptCoveragePreparer{}).Prepare(context.Background(), repo, config)
	if err == nil || evidence.Reports[0].Status != CoverageStatusStale {
		t.Fatalf("stale go report result: reports=%+v err=%v", evidence.Reports, err)
	}
	t.Setenv("MOCK_GO_OLD", "0")

	t.Setenv("MOCK_GO_FAIL", "1")
	evidence, err = (ScriptCoveragePreparer{}).Prepare(context.Background(), repo, config)
	if err == nil || evidence.Reports[0].Status != CoverageStatusMissing {
		t.Fatalf("failed go script result: reports=%+v err=%v", evidence.Reports, err)
	}
	t.Setenv("MOCK_GO_FAIL", "0")

	if err := os.Remove(filepath.Join(repo, "scripts", "prepare-go-coverage.sh")); err != nil {
		t.Fatal(err)
	}
	evidence, err = (ScriptCoveragePreparer{}).Prepare(context.Background(), repo, config)
	if err == nil || evidence.Reports[0].Status != CoverageStatusMissing {
		t.Fatalf("missing script result: reports=%+v err=%v", evidence.Reports, err)
	}
}

func TestScriptCoveragePreparerRejectsInvalidReportContent(t *testing.T) {
	repo, config := setupCoverageRepo(t)
	bin := t.TempDir()
	writeExecutable(t, filepath.Join(bin, "go"), `#!/usr/bin/env bash
set -euo pipefail
for arg in "$@"; do
  case "$arg" in -coverprofile=*) printf 'mode: atomic\nexample.com/pkg/file.go:1.1,2.2 1 1\n' > "${arg#-coverprofile=}" ;; esac
done
`)
	writeExecutable(t, filepath.Join(bin, "pnpm"), `#!/usr/bin/env bash
exit 0
`)
	writeExecutable(t, filepath.Join(repo, "scripts", "invalid-lcov.sh"), `#!/usr/bin/env bash
set -euo pipefail
printf 'invalid lcov\n' > "$1"
`)
	config.Coverage.Web.Script = "scripts/invalid-lcov.sh"
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	evidence, err := (ScriptCoveragePreparer{}).Prepare(context.Background(), repo, config)
	if err == nil {
		t.Fatal("invalid LCOV content should fail")
	}
	if len(evidence.Reports) != 2 || evidence.Reports[1].Status != CoverageStatusInvalid {
		t.Fatalf("unexpected reports: %+v", evidence.Reports)
	}
	if tailString("0123456789", 4) != "6789" || tailString("abc", 0) != "abc" {
		t.Fatal("unexpected tail truncation")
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
