package sonarlocal

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSnapshotFixture(t *testing.T, repo string) {
	t.Helper()
	write := func(relative, content string, mode os.FileMode) {
		t.Helper()
		target := filepath.Join(repo, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitignore", "coverage/\nsecret.env\nignored.txt\n", 0o644)
	write("go.mod", "module example.com/app\n\ngo 1.27\n", 0o644)
	write("src/main.go", "package src\n", 0o644)
	write("web/src/app.ts", "export const answer = 42\n", 0o644)
	write("src/app.py", "answer = 42\n", 0o644)
	write("scripts/cov.sh", "#!/usr/bin/env bash\nexit 0\n", 0o755)
	runGitCommand(t, repo, "init", "-q", "-b", "main")
	runGitCommand(t, repo, "add", ".")
	runGitCommand(t, repo, "commit", "-q", "-m", "base")
	write("untracked.txt", "do-not-scan\n", 0o644)
	write("secret.env", "SECRET=value\n", 0o644)
	write("ignored.txt", "ignored\n", 0o644)
}

func snapshotConfig(commands string) Config {
	return Config{
		SchemaVersion: 1,
		Scanner:       DefaultScannerConfig(),
		HostURL:       SupportedHostURL,
		Organization:  "org",
		ProjectKey:    "proj",
		Coverage: CoverageConfig{Commands: []CoverageCommand{
			{ID: "go", Argv: []string{"./scripts/cov.sh"}, WorkingDirectory: ".", Reports: []CoverageReportSpec{{Path: "coverage/go/coverage.out", Format: FormatGoCoverprofile, Language: LanguageGo}}},
			{ID: "web", Argv: []string{"./scripts/cov.sh"}, WorkingDirectory: "web", Reports: []CoverageReportSpec{{Path: "coverage/web/lcov.info", Format: FormatLCOV, Language: LanguageTypeScript}}},
			{ID: "python", Argv: []string{"./scripts/cov.sh"}, WorkingDirectory: ".", Reports: []CoverageReportSpec{{Path: "coverage/python/coverage.xml", Format: FormatCobertura, Language: LanguagePython}}},
		}},
		Local: LocalConfig{TargetNamespacePrefix: "local-", DefaultResultPath: "dist/sonar-local/result.json", ToolCacheDir: ".cache/sonar-scanner"},
	}
}

func writeSnapshotReports(t *testing.T, repo string) []CoverageReport {
	t.Helper()
	write := func(relative, content string) {
		t.Helper()
		target := filepath.Join(repo, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	goReport := "mode: atomic\nexample.com/app/src/main.go:1.1,2.2 1 1\n"
	lcovReport := "SF:src/app.ts\nDA:1,1\nend_of_record\n"
	coverageXML := `<coverage><packages><package name="src"><classes><class name="App" filename="src/app.py"><lines><line number="1" hits="1"/></lines></class></classes></package></packages></coverage>`
	write("coverage/go/coverage.out", goReport)
	write("coverage/web/lcov.info", lcovReport)
	write("coverage/python/coverage.xml", coverageXML)
	makeReport := func(language, format, path, content string) CoverageReport {
		return CoverageReport{Language: language, Format: format, Path: path, Status: CoverageStatusAvailable, Bytes: int64(len(content)), SHA256: DigestData([]byte(content))}
	}
	return []CoverageReport{
		makeReport(LanguageGo, FormatGoCoverprofile, "coverage/go/coverage.out", goReport),
		makeReport(LanguageTypeScript, FormatLCOV, "coverage/web/lcov.info", lcovReport),
		makeReport(LanguagePython, FormatCobertura, "coverage/python/coverage.xml", coverageXML),
	}
}

func TestGitWorktreeSnapshotterNormalizesCoverageSourcePathsAndIsolatesWorkspace(t *testing.T) {
	repo := t.TempDir()
	writeSnapshotFixture(t, repo)
	config := snapshotConfig("")
	reports := writeSnapshotReports(t, repo)
	snapshot, err := (GitWorktreeSnapshotter{}).Create(context.Background(), repo, runGitCommand(t, repo, "rev-parse", "HEAD"), reports, config)
	if err != nil {
		t.Fatal(err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = (GitWorktreeSnapshotter{}).Remove(context.Background(), repo, snapshot)
		}
	}()
	if snapshot.Root == repo || snapshot.Root == "" {
		t.Fatalf("snapshot root = %q", snapshot.Root)
	}
	for _, excluded := range []string{"untracked.txt", "secret.env", "ignored.txt"} {
		if _, err := os.Stat(filepath.Join(snapshot.Root, excluded)); !os.IsNotExist(err) {
			t.Fatalf("snapshot included excluded artifact %s (err=%v)", excluded, err)
		}
	}
	goData, err := os.ReadFile(filepath.Join(snapshot.Root, "coverage/go/coverage.out"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(goData), "example.com/app/src/main.go:") {
		t.Fatalf("Go coverage module path not preserved: %s", goData)
	}
	lcovData, err := os.ReadFile(filepath.Join(snapshot.Root, "coverage/web/lcov.info"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(lcovData), "SF:web/src/app.ts") {
		t.Fatalf("LCOV source path not normalized to committed snapshot: %s", lcovData)
	}
	pyData, err := os.ReadFile(filepath.Join(snapshot.Root, "coverage/python/coverage.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(pyData), `filename="src/app.py"`) {
		t.Fatalf("Cobertura source path not normalized: %s", pyData)
	}
	if err := (GitWorktreeSnapshotter{}).Remove(context.Background(), repo, snapshot); err != nil {
		t.Fatal(err)
	}
	cleanup = false
	if _, err := os.Stat(snapshot.Root); !os.IsNotExist(err) {
		t.Fatalf("snapshot root was not removed: %v", err)
	}
}

func TestGitWorktreeSnapshotterNormalizesAbsoluteSourcePathsAndFailsClosed(t *testing.T) {
	repo := t.TempDir()
	writeSnapshotFixture(t, repo)
	config := snapshotConfig("")
	reports := writeSnapshotReports(t, repo)
	// Rewrite TS LCOV with an absolute path from the original working tree.
	absoluteTS := filepath.Join(repo, "web", "src", "app.ts")
	lcovAbsolute := "SF:" + filepath.ToSlash(absoluteTS) + "\nDA:1,1\nend_of_record\n"
	if err := os.WriteFile(filepath.Join(repo, "coverage/web/lcov.info"), []byte(lcovAbsolute), 0o644); err != nil {
		t.Fatal(err)
	}
	reports[1].Bytes = int64(len(lcovAbsolute))
	reports[1].SHA256 = DigestData([]byte(lcovAbsolute))
	snapshot, err := (GitWorktreeSnapshotter{}).Create(context.Background(), repo, runGitCommand(t, repo, "rev-parse", "HEAD"), reports, config)
	if err != nil {
		t.Fatalf("absolute original-root source path should normalize: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(snapshot.Root, "coverage/web/lcov.info"))
	if err != nil || !strings.Contains(string(data), "SF:web/src/app.ts") {
		t.Fatalf("absolute LCOV source normalization failed: %s %v", data, err)
	}
	if err := (GitWorktreeSnapshotter{}).Remove(context.Background(), repo, snapshot); err != nil {
		t.Fatal(err)
	}

	// Missing committed source path fails closed.
	missingLCOV := "SF:src/missing.ts\nDA:1,1\nend_of_record\n"
	if err := os.WriteFile(filepath.Join(repo, "coverage/web/lcov.info"), []byte(missingLCOV), 0o644); err != nil {
		t.Fatal(err)
	}
	missingReports := append([]CoverageReport(nil), reports...)
	missingReports[1].Bytes = int64(len(missingLCOV))
	missingReports[1].SHA256 = DigestData([]byte(missingLCOV))
	if _, err := (GitWorktreeSnapshotter{}).Create(context.Background(), repo, runGitCommand(t, repo, "rev-parse", "HEAD"), missingReports, config); err == nil {
		t.Fatal("missing committed source path should fail closed")
	}
	// Path escaping the original repository fails closed.
	escapeLCOV := "SF:/tmp/outside.ts\nDA:1,1\nend_of_record\n"
	if err := os.WriteFile(filepath.Join(repo, "coverage/web/lcov.info"), []byte(escapeLCOV), 0o644); err != nil {
		t.Fatal(err)
	}
	escapeReports := append([]CoverageReport(nil), reports...)
	escapeReports[1].Bytes = int64(len(escapeLCOV))
	escapeReports[1].SHA256 = DigestData([]byte(escapeLCOV))
	if _, err := (GitWorktreeSnapshotter{}).Create(context.Background(), repo, runGitCommand(t, repo, "rev-parse", "HEAD"), escapeReports, config); err == nil {
		t.Fatal("source path outside repository should fail closed")
	}
	// Report changed after preparation fails closed.
	changedReports := append([]CoverageReport(nil), reports...)
	changedReports[0].SHA256 = strings.Repeat("0", 64)
	if _, err := (GitWorktreeSnapshotter{}).Create(context.Background(), repo, runGitCommand(t, repo, "rev-parse", "HEAD"), changedReports, config); err == nil {
		t.Fatal("changed coverage report digest should fail closed")
	}
	// Undeclared report fails closed.
	undeclared := append([]CoverageReport(nil), reports...)
	undeclared[0].Path = "coverage/other.out"
	if _, err := (GitWorktreeSnapshotter{}).Create(context.Background(), repo, runGitCommand(t, repo, "rev-parse", "HEAD"), undeclared, config); err == nil {
		t.Fatal("undeclared report should fail closed")
	}
	// Invalid commit SHA fails closed.
	if _, err := (GitWorktreeSnapshotter{}).Create(context.Background(), repo, "bad", reports, config); err == nil {
		t.Fatal("invalid commit SHA should fail closed")
	}
}

func TestFileTargetLockSerializesConcurrentSameTarget(t *testing.T) {
	repo := t.TempDir()
	target := testTarget
	first, err := (FileTargetLock{}).Lock(context.Background(), repo, target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (FileTargetLock{}).Lock(context.Background(), repo, target); !errors.Is(err, ErrTargetLocked) {
		t.Fatalf("concurrent lock error = %v, want ErrTargetLocked", err)
	}
	other, err := (FileTargetLock{}).Lock(context.Background(), repo, "local-aaaaaaaaaaaa-fedcba9876543210")
	if err != nil {
		t.Fatalf("different target should lock independently: %v", err)
	}
	if err := other(); err != nil {
		t.Fatal(err)
	}
	if err := first(); err != nil {
		t.Fatal(err)
	}
	again, err := (FileTargetLock{}).Lock(context.Background(), repo, target)
	if err != nil {
		t.Fatalf("released lock should be reusable: %v", err)
	}
	if err := again(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (FileTargetLock{}).Lock(ctx, repo, target); err == nil {
		t.Fatal("canceled context should fail lock acquisition")
	}
	if _, err := (FileTargetLock{}).Lock(context.Background(), repo, ""); err == nil {
		t.Fatal("missing target should fail lock acquisition")
	}
}

func TestDeterministicCandidateAndCoverageComparisons(t *testing.T) {
	expected := cleanCandidate()
	if err := CompareGitCandidate(expected, expected); err != nil {
		t.Fatal(err)
	}
	cases := []GitCandidate{
		{CommitSHA: "cccccccccccccccccccccccccccccccccccccccc", Branch: expected.Branch, Clean: true, BaselineBranch: expected.BaselineBranch, BaselineSHA: expected.BaselineSHA},
		{CommitSHA: expected.CommitSHA, Branch: "other", Clean: true, BaselineBranch: expected.BaselineBranch, BaselineSHA: expected.BaselineSHA},
		{CommitSHA: expected.CommitSHA, Branch: expected.Branch, Clean: false, BaselineBranch: expected.BaselineBranch, BaselineSHA: expected.BaselineSHA},
		{CommitSHA: expected.CommitSHA, Branch: expected.Branch, Clean: true, BaselineBranch: "develop", BaselineSHA: expected.BaselineSHA},
		{CommitSHA: expected.CommitSHA, Branch: expected.Branch, Clean: true, BaselineBranch: expected.BaselineBranch, BaselineSHA: "cccccccccccccccccccccccccccccccccccccccc"},
	}
	for _, changed := range cases {
		if err := CompareGitCandidate(expected, changed); err == nil {
			t.Errorf("changed candidate should fail comparison: %+v", changed)
		}
	}
	if err := CompareGitCandidate(GitCandidate{}, expected); err == nil {
		t.Fatal("incomplete expected candidate should fail")
	}
	if err := CompareGitCandidate(GitCandidate{CommitSHA: expected.CommitSHA, Branch: expected.Branch, Clean: false, BaselineBranch: expected.BaselineBranch, BaselineSHA: expected.BaselineSHA}, expected); err == nil {
		t.Fatal("unclean expected candidate should fail")
	}
	reports := validCoverageEvidence().Reports
	if err := CompareCoverageEvidence(reports, append([]CoverageReport(nil), reports...)); err != nil {
		t.Fatal(err)
	}
	if err := CompareCoverageEvidence(reports, reports[:1]); err == nil {
		t.Fatal("short coverage evidence should fail comparison")
	}
	changed := append([]CoverageReport(nil), reports...)
	changed[0].SHA256 = strings.Repeat("f", 64)
	if err := CompareCoverageEvidence(reports, changed); err == nil {
		t.Fatal("changed coverage digest should fail comparison")
	}
	changed = append([]CoverageReport(nil), reports...)
	changed[0].Format = FormatCobertura
	if err := CompareCoverageEvidence(reports, changed); err == nil {
		t.Fatal("changed coverage format should fail comparison")
	}
	duplicate := append(append([]CoverageReport(nil), reports...), reports[0])
	if err := CompareCoverageEvidence(reports, duplicate); err == nil {
		t.Fatal("duplicate observed report should fail comparison")
	}
}
