package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runGitFixture(t *testing.T, dir string, args ...string) string {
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

func releaseValidationRepo(t *testing.T) (string, string, string) {
	t.Helper()
	dir := t.TempDir()
	runGitFixture(t, dir, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitFixture(t, dir, "add", "README.md")
	runGitFixture(t, dir, "commit", "-q", "-m", "base")
	base := runGitFixture(t, dir, "rev-parse", "HEAD")
	return dir, base, base
}

func runReleaseValidationDetector(t *testing.T, root, base, head string) (string, string, error) {
	t.Helper()
	outputPath := filepath.Join(t.TempDir(), "output.txt")
	script := filepath.Join(repoRoot(t), "scripts", "detect-release-validation.sh")
	cmd := exec.Command("bash", script, base, head, outputPath)
	cmd.Dir = root
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", string(output), err
	}
	data, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	return string(data), string(output), nil
}

func TestReleaseValidationChangeDetectionAndFailClosed(t *testing.T) {
	t.Parallel()
	for _, path := range []string{
		"go.mod",
		"go.sum",
		"cmd/sonar-local/main.go",
		"cmd/ci-report/main.go",
		"internal/version/version.go",
		"internal/release/assets/archive-verification.sh",
		"scripts/archive-verification.sh",
		"scripts/package-sonar-local.sh",
		"web/package.json",
		".github/workflows/ci.yml",
		".github/workflows/publish-release.yml",
	} {
		path := path
		t.Run("requires "+path, func(t *testing.T) {
			t.Parallel()
			dir, base, _ := releaseValidationRepo(t)
			target := filepath.Join(dir, filepath.FromSlash(path))
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, []byte("changed\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			runGitFixture(t, dir, "add", path)
			runGitFixture(t, dir, "commit", "-q", "-m", "change")
			head := runGitFixture(t, dir, "rev-parse", "HEAD")
			output, _, err := runReleaseValidationDetector(t, dir, base, head)
			if err != nil || !strings.Contains(output, "release_validation_required=true") {
				t.Fatalf("detect %s: output=%q err=%v", path, output, err)
			}
		})
	}

	for _, path := range []string{"docs/release.md", "README.md", "e2e/report.e2e.spec.ts"} {
		path := path
		t.Run("skips "+path, func(t *testing.T) {
			t.Parallel()
			dir, base, _ := releaseValidationRepo(t)
			target := filepath.Join(dir, filepath.FromSlash(path))
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, []byte("changed\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			runGitFixture(t, dir, "add", path)
			runGitFixture(t, dir, "commit", "-q", "-m", "docs")
			head := runGitFixture(t, dir, "rev-parse", "HEAD")
			output, _, err := runReleaseValidationDetector(t, dir, base, head)
			if err != nil || !strings.Contains(output, "release_validation_required=false") {
				t.Fatalf("detect %s: output=%q err=%v", path, output, err)
			}
		})
	}

	t.Run("new branch without base requires validation", func(t *testing.T) {
		t.Parallel()
		dir, _, head := releaseValidationRepo(t)
		output, _, err := runReleaseValidationDetector(t, dir, strings.Repeat("0", 40), head)
		if err != nil || !strings.Contains(output, "release_validation_required=true") {
			t.Fatalf("zero base: output=%q err=%v", output, err)
		}
	})

	t.Run("invalid or missing revisions fail closed", func(t *testing.T) {
		t.Parallel()
		dir, base, head := releaseValidationRepo(t)
		for name, revisions := range map[string][2]string{
			"invalid sha":    {"not-a-sha", head},
			"missing commit": {base, strings.Repeat("f", 40)},
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				if _, _, err := runReleaseValidationDetector(t, dir, revisions[0], revisions[1]); err == nil {
					t.Fatal("expected fail-closed error")
				}
			})
		}
	})
}

func TestReleaseValidationWorkflowContracts(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	workflow := readContractFile(t, root, ".github/workflows/ci.yml")
	job := workflowJobBlock(t, workflow, "release-validation")
	requireText(t, "release-validation job", job,
		"fetch-depth: 0",
		"scripts/detect-release-validation.sh",
		"steps.scope.outputs.release_validation_required == 'true'",
		"go test -tags=release_validation ./... -run 'Test(ReleaseRehearsalRunsOfflineAndVerifiesAssets|StandaloneReleaseAssetsRunExternalConsumerPreflight)$' -count=1",
	)
	requireText(t, "ci.yml release validation gate", workflowJobBlock(t, workflow, "ci-success"),
		"needs: [build, go-format, go-test, release-validation, web, web-test, sonar, e2e]",
		`if [ "${{ needs.release-validation.result }}" != "$EXPECTED_RESULT" ]`,
	)

	// The full release integration tests are excluded from the default local
	// test suite and retained behind the release_validation build tag.
	rehearsal := readContractFile(t, root, "cmd/ci-report/release_rehearsal_integration_test.go")
	standalone := readContractFile(t, root, "cmd/sonar-local/standalone_release_validation_test.go")
	for name, content := range map[string]string{
		"release rehearsal integration": rehearsal,
		"standalone release validation": standalone,
	} {
		if !strings.HasPrefix(content, "//go:build release_validation\n") {
			t.Errorf("%s must use the release_validation build tag", name)
		}
	}

	publish := readContractFile(t, root, ".github/workflows/publish-release.yml")
	requireText(t, "publish-release full validation", publish,
		"Run full release validation",
		"go test -tags=release_validation ./... -run 'Test(ReleaseRehearsalRunsOfflineAndVerifiesAssets|StandaloneReleaseAssetsRunExternalConsumerPreflight)$' -count=1",
	)
}
