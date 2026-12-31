package sonarlocal

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func createFixtureRepository(t *testing.T, files map[string]string) (string, string) {
	t.Helper()
	repo := t.TempDir()
	writeFixtureFile := func(relative, content string, mode os.FileMode) {
		t.Helper()
		target := filepath.Join(repo, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	writeFixtureFile(".gitignore", "coverage/\ndist/\n.cache/\n", 0o644)
	for name, content := range files {
		mode := os.FileMode(0o644)
		if strings.HasPrefix(name, "scripts/") {
			mode = 0o755
		}
		writeFixtureFile(name, content, mode)
	}
	runGitCommand(t, repo, "init", "-q", "-b", "main")
	runGitCommand(t, repo, "add", ".")
	runGitCommand(t, repo, "commit", "-q", "-m", "base")
	runGitCommand(t, repo, "checkout", "-q", "-b", "feature")
	writeFixtureFile("candidate.txt", "candidate\n", 0o644)
	runGitCommand(t, repo, "add", "candidate.txt")
	runGitCommand(t, repo, "commit", "-q", "-m", "candidate")
	return repo, runGitCommand(t, repo, "rev-parse", "HEAD")
}

func fixtureConfig(commands string) string {
	return fmt.Sprintf(`{
  "schemaVersion": 1,
  "hostUrl": "https://sonarcloud.io",
  "coverage": {"commands": [%s]},
  "local": {
    "targetNamespacePrefix": "local-",
    "defaultResultPath": "dist/sonar-local/result.json",
    "toolCacheDir": ".cache/sonar-scanner"
  }
}`, commands)
}

func TestGeneralizedFixtureRepositoriesPreflightAndExitSemantics(t *testing.T) {
	schema := compileResultSchema(t)
	cases := []struct {
		name       string
		command    string
		properties string
		script     string
		languages  []string
		missing    bool
	}{
		{
			name:       "go-only",
			command:    `{"id":"go","argv":["./scripts/cov.sh"],"workingDirectory":".","reports":[{"path":"coverage/go.out","format":"go-coverprofile","language":"go"}]}`,
			properties: "sonar.projectKey=go_fixture\nsonar.organization=example\nsonar.go.coverage.reportPaths=coverage/go.out\n",
			script:     "#!/usr/bin/env bash\nset -euo pipefail\nmkdir -p coverage\nprintf 'mode: atomic\\nexample.com/pkg/file.go:1.1,2.2 1 1\\n' > coverage/go.out\n",
			languages:  []string{LanguageGo},
		},
		{
			name:       "typescript-only",
			command:    `{"id":"ts","argv":["./scripts/cov.sh"],"workingDirectory":".","reports":[{"path":"coverage/lcov.info","format":"lcov","language":"typescript"}]}`,
			properties: "sonar.projectKey=ts_fixture\nsonar.organization=example\nsonar.javascript.lcov.reportPaths=coverage/lcov.info\n",
			script:     "#!/usr/bin/env bash\nset -euo pipefail\nmkdir -p coverage\nprintf 'SF:src/app.ts\\nDA:1,1\\nend_of_record\\n' > coverage/lcov.info\n",
			languages:  []string{LanguageTypeScript},
		},
		{
			name:       "python-only",
			command:    `{"id":"py","argv":["./scripts/cov.sh"],"workingDirectory":".","reports":[{"path":"coverage/coverage.xml","format":"cobertura","language":"python"}]}`,
			properties: "sonar.projectKey=py_fixture\nsonar.organization=example\nsonar.python.coverage.reportPaths=coverage/coverage.xml\n",
			script:     "#!/usr/bin/env bash\nset -euo pipefail\nmkdir -p coverage\nprintf '<coverage><packages><package name=\"p\"><classes><class name=\"A\" filename=\"src/app.py\"><lines><line number=\"1\" hits=\"1\"/></lines></class></classes></package></packages></coverage>\\n' > coverage/coverage.xml\n",
			languages:  []string{LanguagePython},
		},
		{
			name: "mixed-repository",
			command: `{"id":"go","argv":["./scripts/go.sh"],"workingDirectory":".","reports":[{"path":"coverage/go.out","format":"go-coverprofile","language":"go"}]},
        {"id":"web","argv":["./scripts/web.sh"],"workingDirectory":".","reports":[{"path":"coverage/lcov.info","format":"lcov","language":"javascript"}]},
        {"id":"python","argv":["./scripts/py.sh"],"workingDirectory":".","reports":[{"path":"coverage/coverage.xml","format":"cobertura","language":"python"}]}`,
			properties: "sonar.projectKey=mixed_fixture\nsonar.organization=example\nsonar.go.coverage.reportPaths=coverage/go.out\nsonar.javascript.lcov.reportPaths=coverage/lcov.info\nsonar.python.coverage.reportPaths=coverage/coverage.xml\n",
			script: `#!/usr/bin/env bash
set -euo pipefail
mkdir -p coverage
case "$(basename "$0")" in
  go.sh) printf 'mode: atomic\nexample.com/pkg/file.go:1.1,2.2 1 1\n' > coverage/go.out ;;
  web.sh) printf 'SF:src/app.js\nDA:1,1\nend_of_record\n' > coverage/lcov.info ;;
  py.sh) printf '<coverage><packages><package name="p"><classes><class name="A" filename="src/app.py"><lines><line number="1" hits="1"/></lines></class></classes></package></packages></coverage>\n' > coverage/coverage.xml ;;
esac
`,
			languages: []string{LanguageGo, LanguageJavaScript, LanguagePython},
		},
		{
			name:       "missing-report",
			command:    `{"id":"go","argv":["./scripts/cov.sh"],"workingDirectory":".","reports":[{"path":"coverage/go.out","format":"go-coverprofile","language":"go"}]}`,
			properties: "sonar.projectKey=missing_fixture\nsonar.organization=example\nsonar.go.coverage.reportPaths=coverage/go.out\n",
			script:     "#!/usr/bin/env bash\nexit 0\n",
			languages:  []string{LanguageGo},
			missing:    true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				DefaultConfigPath:     fixtureConfig(tc.command),
				ProjectPropertiesPath: tc.properties,
				"README.md":           "fixture\n",
				"scripts/cov.sh":      tc.script,
			}
			if tc.name == "mixed-repository" {
				delete(files, "scripts/cov.sh")
				files["scripts/go.sh"] = tc.script
				files["scripts/web.sh"] = tc.script
				files["scripts/py.sh"] = tc.script
			}
			repo, sha := createFixtureRepository(t, files)
			config, err := LoadConfig(repo)
			if err != nil {
				t.Fatalf("LoadConfig: %v", err)
			}
			runner := Runner{
				Git:      CommandGitInspector{},
				Coverage: CommandCoveragePreparer{},
				Tools:    &fakeTools{},
				Scanner:  &fakeScanner{},
				Server: &fakeServer{
					org:     OrganizationCapability{Subscription: PlanTeam},
					project: ProjectCapability{Key: config.ProjectKey, Organization: config.Organization, Qualifier: "TRK", Visibility: VisibilityPrivate},
				},
				Now:   func() time.Time { return time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC) },
				Sleep: func(context.Context, time.Duration) error { return nil },
			}
			result := runner.Run(context.Background(), Request{
				RepoRoot: repo,
				Config:   config,
				Random:   strings.NewReader("12345678"),
			})
			validateResultAgainstSchema(t, schema, result)
			if result.Candidate.CommitSHA != sha {
				t.Fatalf("candidate sha = %q, want %q", result.Candidate.CommitSHA, sha)
			}
			if tc.missing {
				if result.Status != StatusUnavailable || result.ExitCode != ExitUnavailable {
					t.Fatalf("missing coverage result = %+v", result)
				}
				return
			}
			if result.Status != StatusPassed || result.ExitCode != ExitSuccess || result.Scope.Coverage != CoverageFull {
				t.Fatalf("preflight fixture failed: %+v", result)
			}
			if len(result.Scope.Reports) != len(tc.languages) {
				t.Fatalf("reports = %+v, want languages %v", result.Scope.Reports, tc.languages)
			}
			for index, language := range tc.languages {
				if result.Scope.Reports[index].Language != language || result.Scope.Reports[index].Status != CoverageStatusAvailable {
					t.Fatalf("report %d = %+v, want %s available", index, result.Scope.Reports[index], language)
				}
			}
		})
	}
}

func TestFixtureRepositorySubmitWithGeneralizedCoverageAndFakeSonarServer(t *testing.T) {
	files := map[string]string{
		DefaultConfigPath:     fixtureConfig(`{"id":"python","argv":["./scripts/cov.sh"],"workingDirectory":".","reports":[{"path":"coverage/coverage.xml","format":"cobertura","language":"python"}]}`),
		ProjectPropertiesPath: "sonar.projectKey=external_python\nsonar.organization=example\nsonar.python.coverage.reportPaths=coverage/coverage.xml\n",
		"app.py":              "answer = 42\n",
		"scripts/cov.sh":      "#!/usr/bin/env bash\nset -euo pipefail\nmkdir -p coverage\nprintf '<coverage><packages><package name=\"p\"><classes><class name=\"app\" filename=\"app.py\"><lines><line number=\"1\" hits=\"1\"/></lines></class></classes></package></packages></coverage>\\n' > coverage/coverage.xml\n",
	}
	repo, sha := createFixtureRepository(t, files)
	config, err := LoadConfig(repo)
	if err != nil {
		t.Fatal(err)
	}
	target := "local-" + sha[:12] + "-3132333435363738"
	makeRunner := func(issues []RawIssue) Runner {
		server := &fakeServer{
			org:      OrganizationCapability{Subscription: PlanPaid},
			project:  ProjectCapability{Key: config.ProjectKey, Organization: config.Organization, Qualifier: "TRK", Visibility: VisibilityPublic},
			branches: []BranchSummary{{Name: "main", IsMain: true}},
			analyses: [][]AnalysisSummary{{{Key: "analysis-1", Revision: sha}}},
			gate:     Gate{RawStatus: "OK"},
			issues:   issues,
		}
		tools := &fakeTools{}
		scanner := &fakeScanner{outcome: ScanOutcome{Metadata: ScannerMetadata{
			ProjectKey:   config.ProjectKey,
			ServerURL:    "https://sonarcloud.io",
			DashboardURL: "https://sonarcloud.io/dashboard?id=" + config.ProjectKey + "&branch=" + target,
			CETaskID:     "AYFIXTURE",
		}}}
		return Runner{
			Git:      CommandGitInspector{},
			Coverage: CommandCoveragePreparer{},
			Tools:    tools,
			Scanner:  scanner,
			Server:   server,
			Locker:   FileTargetLock{},
			Snapshot: GitWorktreeSnapshotter{},
			Now:      func() time.Time { return time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC) },
			Sleep:    func(context.Context, time.Duration) error { return nil },
		}
	}
	request := Request{
		RepoRoot:     repo,
		Config:       config,
		Submit:       true,
		Target:       target,
		Token:        "developer-token",
		PollInterval: time.Nanosecond,
	}
	result := makeRunner(nil).Run(context.Background(), request)
	if result.Status != StatusPassed || result.ExitCode != ExitSuccess {
		t.Fatalf("fixture submit failed: %+v", result)
	}
	if result.Capability.Plan != PlanPaid || result.Capability.ProjectVisibility != VisibilityPublic ||
		result.Capability.AnalysisMode != AnalysisModeCI || result.Capability.BranchAnalysis != BranchEligible {
		t.Fatalf("fixture capability = %+v", result.Capability)
	}
	if result.Task == nil || result.Task.Revision != sha || result.Task.AnalysisID != "analysis-1" {
		t.Fatalf("fixture task evidence = %+v", result.Task)
	}
	if err := result.Validate(); err != nil {
		t.Fatalf("fixture result invalid: %v", err)
	}
	if status := runGitCommand(t, repo, "status", "--porcelain=v1", "--untracked-files=all"); status != "" {
		t.Fatalf("fixture submit left dirty tree: %s", status)
	}
	finding := RawIssue{
		Key: "issue-1", Rule: "python:S1481", Type: "CODE_SMELL", Severity: "MINOR",
		Component: config.ProjectKey + ":app.py", Project: config.ProjectKey, Line: 1, Message: "Unused variable.",
	}
	findingsResult := makeRunner([]RawIssue{finding}).Run(context.Background(), request)
	if findingsResult.Status != StatusFindings || findingsResult.ExitCode != ExitFindings || findingsResult.FindingsTotal != 1 {
		t.Fatalf("fixture findings result = %+v", findingsResult)
	}
	if err := findingsResult.Validate(); err != nil {
		t.Fatalf("fixture findings result invalid: %v", err)
	}
}

func TestSingleCommandCanDeclareMultipleCoverageReports(t *testing.T) {
	repo := t.TempDir()
	writeExecutable(t, filepath.Join(repo, "scripts", "coverage.sh"), `#!/usr/bin/env bash
set -euo pipefail
mkdir -p coverage
printf 'mode: atomic\nexample.com/pkg/file.go:1.1,2.2 1 1\n' > coverage/go.out
printf '<coverage><packages><package name="p"><classes><class name="A" filename="pkg/a.py"><lines><line number="1" hits="1"/></lines></class></classes></package></packages></coverage>\n' > coverage/coverage.xml
`)
	configJSON := fixtureConfig(`{"id":"all","argv":["./scripts/coverage.sh"],"workingDirectory":".","reports":[
    {"path":"coverage/go.out","format":"go-coverprofile","language":"go"},
    {"path":"coverage/coverage.xml","format":"cobertura","language":"python"}]}`)
	properties := "sonar.projectKey=multi\nsonar.organization=example\nsonar.go.coverage.reportPaths=coverage/go.out\nsonar.python.coverage.reportPaths=coverage/coverage.xml\n"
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
	evidence, err := (CommandCoveragePreparer{}).Prepare(context.Background(), repo, config)
	if err != nil {
		t.Fatal(err)
	}
	if len(evidence.Reports) != 2 || ComputeCoverageStatus(evidence.Reports) != CoverageFull {
		t.Fatalf("multi-report command evidence = %+v", evidence.Reports)
	}
	if err := ValidateCoverageEvidenceConfig(config, evidence.Reports); err != nil {
		t.Fatal(err)
	}
}
