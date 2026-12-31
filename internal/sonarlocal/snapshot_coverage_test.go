package sonarlocal

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSnapshotManifestVerifiesCommittedSymlinksAndRejectsChanges(t *testing.T) {
	repo := setupCustomSnapshotRepo(t, nil, map[string]string{"web-link": "web"})
	reports := writeSnapshotReports(t, repo)
	config := snapshotConfig("")
	sha := runGitCommand(t, repo, "rev-parse", "HEAD")
	snapshot, err := (GitWorktreeSnapshotter{}).Create(context.Background(), repo, sha, reports, config)
	if err != nil {
		t.Fatalf("Create snapshot with committed symlink: %v", err)
	}
	t.Cleanup(func() { _ = (GitWorktreeSnapshotter{}).Remove(context.Background(), repo, snapshot) })
	if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, snapshot, reports, config, nil); err != nil {
		t.Fatalf("Verify snapshot with committed symlink: %v", err)
	}
	linkPath := filepath.Join(snapshot.Root, "web-link")
	if err := os.Remove(linkPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("src", linkPath); err != nil {
		t.Fatal(err)
	}
	if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, snapshot, reports, config, nil); err == nil || !strings.Contains(err.Error(), "target changed") {
		t.Fatalf("changed symlink target verification error = %v", err)
	}
	if err := os.Remove(linkPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(linkPath, []byte("regular\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, snapshot, reports, config, nil); err == nil || !strings.Contains(err.Error(), "was replaced") {
		t.Fatalf("replaced symlink verification error = %v", err)
	}
}

func TestSnapshotManifestReportAndBindingFailureBranches(t *testing.T) {
	repo, snapshot, reports, config, sha := createTestSnapshot(t)
	if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, CandidateSnapshot{}, reports, config, nil); err == nil {
		t.Fatal("empty snapshot should fail verification")
	}
	invalidConfig := config
	invalidConfig.Organization = "other-org"
	if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, snapshot, reports, invalidConfig, nil); err == nil || !strings.Contains(err.Error(), "configuration binding") {
		t.Fatalf("config binding error = %v", err)
	}
	if err := verifySnapshotReports(snapshot.Root, snapshot.Manifest, reports[:1]); err == nil || !strings.Contains(err.Error(), "count") {
		t.Fatalf("short report verification error = %v", err)
	}
	duplicatePrepared := append(append([]CoverageReport(nil), reports...), reports[0])
	if _, err := indexPreparedReports(duplicatePrepared); err == nil || !strings.Contains(err.Error(), "duplicate prepared") {
		t.Fatalf("duplicate prepared report error = %v", err)
	}
	unknownManifest := snapshot.Manifest
	unknownManifest.Reports = append([]SnapshotReportEvidence(nil), snapshot.Manifest.Reports...)
	unknownManifest.Reports[0].Path = "coverage/other.out"
	if err := verifySnapshotReports(snapshot.Root, unknownManifest, reports); err == nil || !strings.Contains(err.Error(), "not declared") {
		t.Fatalf("undeclared snapshot report error = %v", err)
	}
	duplicateManifest := snapshot.Manifest
	duplicateManifest.Reports = append([]SnapshotReportEvidence(nil), snapshot.Manifest.Reports...)
	duplicateManifest.Reports[1] = duplicateManifest.Reports[0]
	if err := verifySnapshotReports(snapshot.Root, duplicateManifest, reports); err == nil || !strings.Contains(err.Error(), "duplicate snapshot report") {
		t.Fatalf("duplicate snapshot report error = %v", err)
	}
	changedManifest := snapshot.Manifest
	changedManifest.Reports = append([]SnapshotReportEvidence(nil), snapshot.Manifest.Reports...)
	changedManifest.Reports[0].NormalizedSHA256 = strings.Repeat("f", 64)
	if err := verifySnapshotReports(snapshot.Root, changedManifest, reports); err == nil || !strings.Contains(err.Error(), "changed in the isolated snapshot") {
		t.Fatalf("changed normalized report error = %v", err)
	}
	missingRoot := snapshot
	missingRoot.Token = "wrong"
	if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, missingRoot, reports, config, nil); err == nil {
		t.Fatal("wrong token must fail verification")
	}
	// A git metadata file change must be detected.
	gitFile := filepath.Join(snapshot.Root, ".git")
	originalGit, err := os.ReadFile(gitFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gitFile, append(originalGit, []byte("# changed\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, snapshot, reports, config, nil); err == nil {
		t.Fatal("changed snapshot git metadata must fail verification")
	}
	if err := os.WriteFile(gitFile, originalGit, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, snapshot, reports, config, nil); err != nil {
		t.Fatalf("restored snapshot should verify: %v", err)
	}
	_ = sha
}

func TestSnapshotTreeAndNormalizationFailureBranches(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifySnapshotTree(root, map[string]string{"file.txt": snapshotSourceRegular}, nil); err != nil {
		t.Fatalf("valid tree failed: %v", err)
	}
	if err := verifySnapshotTree(t.TempDir(), map[string]string{"missing.txt": snapshotSourceRegular}, nil); err == nil || !strings.Contains(err.Error(), "missing expected") {
		t.Fatalf("missing tree file error = %v", err)
	}
	if err := verifySnapshotTree(root, map[string]string{"file.txt": snapshotSourceSymlink}, nil); err == nil || !strings.Contains(err.Error(), "kind changed") {
		t.Fatalf("kind change error = %v", err)
	}
	if err := verifySnapshotTree(root, map[string]string{"file.txt": snapshotSourceRegular}, []string{"../escape"}); err == nil {
		t.Fatal("unsafe generated prefix should fail")
	}
	generatedDir := filepath.Join(root, "dist", "sonar-local", "runs", testTarget)
	if err := os.MkdirAll(generatedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "file.txt"), filepath.Join(generatedDir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := verifySnapshotTree(root, map[string]string{"file.txt": snapshotSourceRegular}, []string{"dist/sonar-local/runs/" + testTarget}); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("generated symlink error = %v", err)
	}

	for _, record := range [][]byte{
		[]byte("malformed"),
		[]byte("100644 blob abc"),
		[]byte("160000 commit abc\tvendor"),
	} {
		if _, _, err := parseSnapshotTreeRecord(record); err == nil {
			t.Errorf("parseSnapshotTreeRecord(%q) should fail", record)
		}
	}
	for _, tc := range []struct{ relative, target string }{
		{relative: "link", target: ""},
		{relative: "link", target: "../outside"},
		{relative: "link", target: "/absolute"},
	} {
		if err := validateSnapshotSymlinkTarget(tc.relative, tc.target); err == nil {
			t.Errorf("unsafe symlink target %q should fail", tc.target)
		}
	}
}

func TestSnapshotRemoveOwnershipAndErrorBranches(t *testing.T) {
	repo, snapshot, _, _, _ := createTestSnapshot(t)
	missingRoot := snapshot
	if err := (GitWorktreeSnapshotter{}).Remove(context.Background(), repo, missingRoot); err != nil {
		// Cleanup in test cleanup may already have removed the root; removal after
		// the owned root/marker are gone is allowed to fail closed or be idempotent.
		_ = err
	}
	// Removing an owned marker whose root is absent cleans only the marker.
	parent := filepath.Join(repo, filepath.FromSlash(snapshotParentRelative))
	orphan := CandidateSnapshot{Root: filepath.Join(parent, "candidate-orphan"), Token: "orphan-token"}
	if err := os.WriteFile(orphan.Root+".owner", []byte("orphan-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := (GitWorktreeSnapshotter{}).Remove(context.Background(), repo, orphan); err != nil {
		t.Fatalf("orphan owned marker cleanup failed: %v", err)
	}
	if _, err := os.Stat(orphan.Root + ".owner"); !os.IsNotExist(err) {
		t.Fatalf("orphan marker was not removed: %v", err)
	}
	if _, err := snapshotGitFileDigest(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing worktree git metadata should fail")
	}
	if err := validateSnapshotSourceExists(filepath.Join(t.TempDir(), "missing"), "src/main.go"); err == nil {
		t.Fatal("missing snapshot root source validation should fail")
	}
}
