package sonarlocal

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeNegativeFixture(t *testing.T, root, relative, content string, mode os.FileMode) {
	t.Helper()
	target := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotSourceEntryRejectsTamperedFilesystemState(t *testing.T) {
	root := t.TempDir()
	writeNegativeFixture(t, root, "good.txt", "good\n", 0o644)
	writeNegativeFixture(t, root, "run.sh", "run\n", 0o755)
	writeNegativeFixture(t, root, "notlink", "file\n", 0o644)
	if err := os.MkdirAll(filepath.Join(root, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"link-ok": "good.txt", "link-other": "other", "link-bad": "../outside"} {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	fsRoot, err := openRepoFS(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fsRoot.Close() }()

	entry := func(mode, path, kind string) snapshotTreeEntry {
		return snapshotTreeEntry{Mode: mode, ObjectID: strings.Repeat("a", 40), Path: path, Kind: kind}
	}
	source, err := snapshotSourceEntry(fsRoot, entry("100644", "good.txt", snapshotSourceRegular), []byte("good\n"))
	if err != nil || source.SHA256 != DigestData([]byte("good\n")) || source.GitBlobSHA256 != source.SHA256 {
		t.Fatalf("valid regular source = %+v err=%v", source, err)
	}
	if _, err := snapshotSourceEntry(fsRoot, entry("100755", "run.sh", snapshotSourceRegular), []byte("run\n")); err != nil {
		t.Fatalf("valid executable source = %v", err)
	}
	symlink, err := snapshotSourceEntry(fsRoot, entry("120000", "link-ok", snapshotSourceSymlink), []byte("good.txt"))
	if err != nil || symlink.LinkTarget != "good.txt" {
		t.Fatalf("valid symlink source = %+v err=%v", symlink, err)
	}
	cases := []struct {
		name  string
		entry snapshotTreeEntry
		blob  string
	}{
		{name: "missing regular", entry: entry("100644", "missing.txt", snapshotSourceRegular), blob: "x"},
		{name: "directory as regular", entry: entry("100644", "dir", snapshotSourceRegular), blob: "x"},
		{name: "regular mode mismatch", entry: entry("100755", "good.txt", snapshotSourceRegular), blob: "good\n"},
		{name: "regular content mismatch", entry: entry("100644", "good.txt", snapshotSourceRegular), blob: "bad\n"},
		{name: "regular as symlink", entry: entry("120000", "notlink", snapshotSourceSymlink), blob: "other"},
		{name: "symlink target mismatch", entry: entry("120000", "link-ok", snapshotSourceSymlink), blob: "other"},
		{name: "symlink escaping target", entry: entry("120000", "link-bad", snapshotSourceSymlink), blob: "../outside"},
		{name: "unsupported mode", entry: entry("100600", "good.txt", snapshotSourceRegular), blob: "good\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := snapshotSourceEntry(fsRoot, tc.entry, []byte(tc.blob)); err == nil {
				t.Fatalf("snapshotSourceEntry accepted %s", tc.name)
			}
		})
	}
}

func TestWriteSnapshotTreeEntryFailureBranches(t *testing.T) {
	root := t.TempDir()
	fsRoot, err := openRepoFS(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fsRoot.Close() }()
	if err := writeSnapshotTreeEntry(fsRoot, snapshotTreeEntry{Mode: "100644", Path: "nested/file.txt"}, []byte("data")); err != nil {
		t.Fatalf("write regular = %v", err)
	}
	if err := writeSnapshotTreeEntry(fsRoot, snapshotTreeEntry{Mode: "100755", Path: "nested/run.sh"}, []byte("run")); err != nil {
		t.Fatalf("write executable = %v", err)
	}
	if err := writeSnapshotTreeEntry(fsRoot, snapshotTreeEntry{Mode: "100644", Path: "nested/file.txt"}, []byte("again")); err == nil {
		t.Fatal("existing path should fail")
	}
	if err := writeSnapshotTreeEntry(fsRoot, snapshotTreeEntry{Mode: "120000", Path: "nested/link"}, []byte("file.txt")); err != nil {
		t.Fatalf("write symlink = %v", err)
	}
	if err := writeSnapshotTreeEntry(fsRoot, snapshotTreeEntry{Mode: "120000", Path: "nested/link"}, []byte("file.txt")); err == nil {
		t.Fatal("existing symlink path should fail")
	}
	if err := writeSnapshotTreeEntry(fsRoot, snapshotTreeEntry{Mode: "100600", Path: "bad"}, []byte("x")); err == nil {
		t.Fatal("unsupported mode should fail")
	}
}

func TestSnapshotTreeAndGitMetadataErrorBranches(t *testing.T) {
	objectID := strings.Repeat("a", 40)
	for _, record := range [][]byte{
		[]byte("100644 blob\tfile"),
		[]byte("100644 blob not-an-object\tfile"),
		[]byte("100644 blob " + objectID + "\t.git/config"),
		[]byte("100644 blob " + objectID + "\t../escape"),
		[]byte("100600 blob " + objectID + "\tfile"),
	} {
		if _, err := parseSnapshotTreeRecord(record); err == nil {
			t.Errorf("parseSnapshotTreeRecord(%q) should fail", record)
		}
	}
	nonGit := t.TempDir()
	if _, err := listSnapshotTree(context.Background(), nonGit, objectID); err == nil {
		t.Fatal("listSnapshotTree on non-Git directory should fail")
	}
	if err := materializeSnapshotTree(context.Background(), nonGit, objectID); err == nil {
		t.Fatal("materializeSnapshotTree on non-Git directory should fail")
	}
	if _, _, err := buildSnapshotSources(context.Background(), nonGit, objectID); err == nil {
		t.Fatal("buildSnapshotSources on non-Git directory should fail")
	}
	if _, err := snapshotGitFileDigest(nonGit); err == nil {
		t.Fatal("missing .git metadata should fail")
	}
	invalidGit := t.TempDir()
	writeNegativeFixture(t, invalidGit, ".git", "not a gitdir\n", 0o644)
	if _, err := snapshotGitFileDigest(invalidGit); err == nil {
		t.Fatal("non-worktree .git metadata should fail")
	}
	config := snapshotConfig("")
	config.Organization = "org"
	config.ProjectKey = "proj"
	symlinkSources := []SnapshotSourceFile{{Path: ProjectPropertiesPath, Kind: snapshotSourceSymlink}}
	if err := validateSnapshotProjectProperties(t.TempDir(), symlinkSources, config); err == nil {
		t.Fatal("symlink sonar-project.properties should fail")
	}
	mismatch := t.TempDir()
	writeNegativeFixture(t, mismatch, ProjectPropertiesPath, "sonar.organization=org\nsonar.projectKey=other\n", 0o644)
	regularSource := []SnapshotSourceFile{{Path: ProjectPropertiesPath, Kind: snapshotSourceRegular}}
	if err := validateSnapshotProjectProperties(mismatch, regularSource, config); err == nil {
		t.Fatal("project key mismatch should fail")
	}
	match := t.TempDir()
	writeNegativeFixture(t, match, ProjectPropertiesPath, "sonar.organization=org\nsonar.projectKey=proj\n", 0o644)
	if err := validateSnapshotProjectProperties(match, regularSource, config); err != nil {
		t.Fatalf("matching properties should verify: %v", err)
	}
}

func TestSnapshotValidationErrorBranches(t *testing.T) {
	repo, snapshot, reports, config, _ := createTestSnapshot(t)
	t.Run("invalid candidate commit SHA", func(t *testing.T) {
		changed := snapshot
		changed.CommitSHA = "bad"
		if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, changed, reports, config, nil); err == nil {
			t.Fatal("invalid candidate SHA should fail")
		}
	})
	t.Run("manifest commit mismatch", func(t *testing.T) {
		changed := snapshot
		changed.CommitSHA = strings.Repeat("c", 40)
		changed.Manifest.CommitSHA = strings.Repeat("d", 40)
		if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, changed, reports, config, nil); err == nil {
			t.Fatal("manifest commit mismatch should fail")
		}
	})
	t.Run("snapshot HEAD mismatch", func(t *testing.T) {
		changed := snapshot
		changed.CommitSHA = strings.Repeat("c", 40)
		changed.Manifest.CommitSHA = strings.Repeat("c", 40)
		if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, changed, reports, config, nil); err == nil {
			t.Fatal("snapshot HEAD mismatch should fail")
		}
	})
	t.Run("duplicate manifest source", func(t *testing.T) {
		if len(snapshot.Manifest.Sources) < 2 {
			t.Fatal("fixture needs multiple sources")
		}
		changed := snapshot
		changed.Manifest.Sources = append([]SnapshotSourceFile(nil), snapshot.Manifest.Sources...)
		changed.Manifest.Sources[1] = changed.Manifest.Sources[0]
		if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, changed, reports, config, nil); err == nil {
			t.Fatal("duplicate manifest source should fail")
		}
	})
	t.Run("manifest source missing from tree", func(t *testing.T) {
		changed := snapshot
		changed.Manifest.Sources = append([]SnapshotSourceFile(nil), snapshot.Manifest.Sources...)
		changed.Manifest.Sources[0].Path = "missing-from-tree.txt"
		if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, changed, reports, config, nil); err == nil {
			t.Fatal("manifest source absent from tree should fail")
		}
	})
	t.Run("source identity error branches", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "src", "main.go"), 0o755); err != nil {
			t.Fatal(err)
		}
		regular := SnapshotSourceFile{
			Path: "src/main.go", Kind: snapshotSourceRegular, Mode: "100644",
			GitObjectID: strings.Repeat("a", 40), GitBlobSHA256: DigestData([]byte("changed")),
			Bytes: int64(len("changed")), SHA256: DigestData([]byte("changed")),
		}
		if err := verifySnapshotSource(root, regular); err == nil {
			t.Fatal("directory replacing source should fail")
		}
		modeRoot := t.TempDir()
		writeNegativeFixture(t, modeRoot, "src/main.go", "changed", 0o644)
		modeChanged := regular
		modeChanged.Mode = "100755"
		if err := verifySnapshotSource(modeRoot, modeChanged); err == nil {
			t.Fatal("changed source mode should fail")
		}
		linkRoot := t.TempDir()
		if err := os.Symlink("actual", filepath.Join(linkRoot, "link")); err != nil {
			t.Fatal(err)
		}
		linkSource := SnapshotSourceFile{
			Path: "link", Kind: snapshotSourceSymlink, Mode: "120000", LinkTarget: "actual",
			GitObjectID: strings.Repeat("a", 40), GitBlobSHA256: DigestData([]byte("expected")),
		}
		if err := verifySnapshotSource(linkRoot, linkSource); err == nil {
			t.Fatal("symlink blob identity mismatch should fail")
		}
		unsupported := SnapshotSourceFile{
			Path: "src/main.go", Kind: "other", GitObjectID: strings.Repeat("a", 40), GitBlobSHA256: strings.Repeat("b", 64),
		}
		if err := verifySnapshotSource(modeRoot, unsupported); err == nil {
			t.Fatal("unsupported source kind should fail")
		}
	})
	t.Run("owned root replaced by regular file", func(t *testing.T) {
		ownedRepo := t.TempDir()
		parent := filepath.Join(ownedRepo, filepath.FromSlash(snapshotParentRelative))
		if err := os.MkdirAll(parent, 0o755); err != nil {
			t.Fatal(err)
		}
		root := filepath.Join(parent, "candidate-not-a-directory")
		if err := os.WriteFile(root, []byte("file"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(root+".owner", []byte("token\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		candidate := CandidateSnapshot{Root: root, Token: "token"}
		if err := (GitWorktreeSnapshotter{}).Remove(context.Background(), ownedRepo, candidate); err == nil {
			t.Fatal("removal must reject non-directory owned root")
		}
		if _, err := os.Stat(root); err != nil {
			t.Fatalf("rejected removal mutated root: %v", err)
		}
	})
}

func TestLstatFinalAllowSymlinkErrorBranches(t *testing.T) {
	root := t.TempDir()
	writeNegativeFixture(t, root, "file.txt", "data", 0o644)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	fsRoot, err := openRepoFS(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fsRoot.Close() }()
	for _, relative := range []string{".", "../escape", "linked/file", "missing"} {
		if _, _, err := fsRoot.lstatFinalAllowSymlink("test entry", relative); err == nil {
			t.Errorf("lstatFinalAllowSymlink(%q) should fail", relative)
		}
	}
	if _, _, err := fsRoot.lstatFinalAllowSymlink("test entry", "file.txt"); err != nil {
		t.Fatalf("regular entry failed: %v", err)
	}
}

func TestRunnerAdditionalFailClosedCoverageBranches(t *testing.T) {
	t.Run("git recheck failure", func(t *testing.T) {
		s := newScenario(t)
		s.git.onInspect = func(call int, f *fakeGit) {
			if call == 2 {
				f.err = errors.New("git unavailable")
			}
		}
		result := s.runner.Run(context.Background(), s.request(false, ""))
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "candidate-recheck-failed", "error") {
			t.Fatalf("recheck failure result: %+v", result)
		}
		checkResult(t, result)
	})
	t.Run("target lock failure", func(t *testing.T) {
		s := newScenario(t)
		s.locker.err = errors.New("lock failed")
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "target-lock-failed", "error") {
			t.Fatalf("lock failure result: %+v", result)
		}
		if s.tools.calls != 0 || s.scanner.calls != 0 || result.Submission.UploadAttempted {
			t.Fatal("lock failure must not upload")
		}
		checkResult(t, result)
	})
	t.Run("default file target lock", func(t *testing.T) {
		s := newScenario(t)
		s.runner.Locker = nil
		request := s.request(true, "secret-token")
		request.Target = testTarget
		request.RepoRoot = t.TempDir()
		s.snapshot.root = request.RepoRoot
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusPassed {
			t.Fatalf("default locker submission failed: %+v", result)
		}
		checkResult(t, result)
	})
	t.Run("workdir conflict blocks upload", func(t *testing.T) {
		s := newScenario(t)
		s.snapshot.manifest = SnapshotManifest{Sources: []SnapshotSourceFile{{Path: "dist/sonar-local/runs/" + testTarget + "/source.go"}}}
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusBlocked || !hasDiagnostic(result, "workdir-conflict", "error") {
			t.Fatalf("workdir conflict result: %+v", result)
		}
		if s.scanner.calls != 0 || result.Submission.UploadAttempted {
			t.Fatal("workdir conflict must not upload")
		}
		checkResult(t, result)
	})
	t.Run("analysis polling failure branches", func(t *testing.T) {
		s := newScenario(t)
		s.server.analyses = [][]AnalysisSummary{{}, {}}
		request := s.request(true, "secret-token")
		request.MaxAttributionAttempts = 1
		if _, err := s.runner.verifyAnalysis(context.Background(), request, testTarget, "analysis-1", testCandidateSHA, func(value string) string { return value }); err == nil {
			t.Fatal("missing analysis should fail")
		}
		request.MaxAttributionAttempts = 2
		s.runner.Sleep = func(context.Context, time.Duration) error { return errors.New("sleep interrupted") }
		if _, err := s.runner.verifyAnalysis(context.Background(), request, testTarget, "analysis-1", testCandidateSHA, func(value string) string { return value }); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("sleep failure error = %v, want deadline exceeded", err)
		}
	})
	t.Run("snapshot workdir helpers", func(t *testing.T) {
		relative := "dist/sonar-local/runs/" + testTarget
		if !snapshotWorkDirConflict(CandidateSnapshot{Manifest: SnapshotManifest{Sources: []SnapshotSourceFile{{Path: relative + "/file"}}}}, relative) {
			t.Fatal("source overlap should conflict")
		}
		if !snapshotWorkDirConflict(CandidateSnapshot{Manifest: SnapshotManifest{Reports: []SnapshotReportEvidence{{Path: relative + "/report"}}}}, relative) {
			t.Fatal("report overlap should conflict")
		}
		if snapshotWorkDirConflict(CandidateSnapshot{Manifest: SnapshotManifest{Sources: []SnapshotSourceFile{{Path: "src/main.go"}}}}, relative) {
			t.Fatal("unrelated source must not conflict")
		}
		root := t.TempDir()
		if err := prepareSnapshotWorkDir(root, relative, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(relative))); err != nil {
			t.Fatal(err)
		}
		if err := removeSnapshotWorkDir(root, relative, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(root, "dist")); !os.IsNotExist(err) {
			t.Fatalf("workdir parents were not cleaned: %v", err)
		}
		if err := removeSnapshotWorkDir(root, relative, nil); err != nil {
			t.Fatalf("idempotent workdir cleanup failed: %v", err)
		}
		missing := filepath.Join(t.TempDir(), "missing")
		if err := prepareSnapshotWorkDir(missing, relative, nil); err == nil {
			t.Fatal("missing workdir root should fail")
		}
		if err := removeSnapshotWorkDir(missing, relative, nil); err == nil {
			t.Fatal("missing workdir root removal should fail")
		}
	})
	t.Run("target lock missing repository root", func(t *testing.T) {
		if _, err := (FileTargetLock{}).Lock(context.Background(), filepath.Join(t.TempDir(), "missing"), testTarget); err == nil {
			t.Fatal("missing repository root lock should fail")
		}
		if boundedAttempts(0) != 3 {
			t.Fatalf("boundedAttempts(0) = %d", boundedAttempts(0))
		}
	})
}
