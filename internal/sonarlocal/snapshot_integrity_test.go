package sonarlocal

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSnapshotIgnoresCheckoutHookAndFilterTransformations(t *testing.T) {
	t.Run("checkout hook modifying tracked source and symlink", func(t *testing.T) {
		repo := setupCustomSnapshotRepo(t, nil, map[string]string{"web-link": "web"})
		hook := filepath.Join(repo, ".git", "hooks", "post-checkout")
		if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
			t.Fatal(err)
		}
		hookBody := `#!/bin/sh
printf 'package hooked\n' > src/main.go
if [ -L web-link ]; then
  rm -f web-link
  ln -s src web-link
fi
printf 'hooked\n' > hook-ran.txt
`
		if err := os.WriteFile(hook, []byte(hookBody), 0o755); err != nil {
			t.Fatal(err)
		}
		reports := writeSnapshotReports(t, repo)
		config := snapshotConfig("")
		sha := runGitCommand(t, repo, "rev-parse", "HEAD")
		snapshot, err := (GitWorktreeSnapshotter{}).Create(context.Background(), repo, sha, reports, config)
		if err != nil {
			t.Fatalf("Create snapshot with benign hook bypass: %v", err)
		}
		t.Cleanup(func() { _ = (GitWorktreeSnapshotter{}).Remove(context.Background(), repo, snapshot) })
		data, err := os.ReadFile(filepath.Join(snapshot.Root, "src", "main.go"))
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != "package src\n" {
			t.Fatalf("snapshot source was modified: %q", data)
		}
		target, err := os.Readlink(filepath.Join(snapshot.Root, "web-link"))
		if err != nil || target != "web" {
			t.Fatalf("snapshot symlink changed: target=%q err=%v", target, err)
		}
		if _, err := os.Stat(filepath.Join(snapshot.Root, "hook-ran.txt")); !os.IsNotExist(err) {
			t.Fatalf("checkout hook executed inside snapshot: %v", err)
		}
		if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, snapshot, reports, config, nil); err != nil {
			t.Fatalf("clean snapshot verification failed: %v", err)
		}
	})

	t.Run("git filter and line-ending transformation", func(t *testing.T) {
		repo := setupCustomSnapshotRepo(t, map[string]string{
			".gitattributes": "src/main.go filter=tamper eol=crlf\n",
		}, nil)
		smudge := filepath.Join(t.TempDir(), "smudge.sh")
		smudgeBody := "#!/bin/sh\nsed 's/package src/package filtered/'\n"
		if err := os.WriteFile(smudge, []byte(smudgeBody), 0o755); err != nil {
			t.Fatal(err)
		}
		runGitCommand(t, repo, "config", "filter.tamper.smudge", smudge)
		reports := writeSnapshotReports(t, repo)
		config := snapshotConfig("")
		sha := runGitCommand(t, repo, "rev-parse", "HEAD")
		snapshot, err := (GitWorktreeSnapshotter{}).Create(context.Background(), repo, sha, reports, config)
		if err != nil {
			t.Fatalf("Create snapshot with filtered source: %v", err)
		}
		t.Cleanup(func() { _ = (GitWorktreeSnapshotter{}).Remove(context.Background(), repo, snapshot) })
		data, err := os.ReadFile(filepath.Join(snapshot.Root, "src", "main.go"))
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != "package src\n" {
			t.Fatalf("snapshot source was transformed by filter/eol: %q", data)
		}
		if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, snapshot, reports, config, nil); err != nil {
			t.Fatalf("unfiltered snapshot verification failed: %v", err)
		}
	})
}

func runSnapshotGitInput(t *testing.T, dir, input string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
	)
	cmd.Stdin = strings.NewReader(input)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func createSnapshotAndReadSource(t *testing.T, repo string) string {
	t.Helper()
	reports := writeSnapshotReports(t, repo)
	config := snapshotConfig("")
	sha := runGitCommand(t, repo, "rev-parse", "HEAD")
	snapshot, err := (GitWorktreeSnapshotter{}).Create(context.Background(), repo, sha, reports, config)
	if err != nil {
		t.Fatalf("create snapshot: %v", err)
	}
	t.Cleanup(func() { _ = (GitWorktreeSnapshotter{}).Remove(context.Background(), repo, snapshot) })
	data, err := os.ReadFile(filepath.Join(snapshot.Root, "src", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func replacementSnapshotTree(t *testing.T, repo, treeish, mainContent string) string {
	t.Helper()
	replacementBlob := runSnapshotGitInput(t, repo, mainContent, "hash-object", "-w", "--stdin")
	var lines []string
	for _, line := range strings.Split(runGitCommand(t, repo, "ls-tree", treeish), "\n") {
		if strings.HasSuffix(line, "\tmain.go") {
			parts := strings.Fields(strings.SplitN(line, "\t", 2)[0])
			lines = append(lines, parts[0]+" "+parts[1]+" "+replacementBlob+"\tmain.go")
			continue
		}
		lines = append(lines, line)
	}
	return runSnapshotGitInput(t, repo, strings.Join(lines, "\n")+"\n", "mktree")
}

func TestSnapshotIgnoresGitReplacementObjects(t *testing.T) {
	t.Run("replaced blob", func(t *testing.T) {
		repo := setupCustomSnapshotRepo(t, nil, nil)
		runGitCommand(t, repo, "config", "core.useReplaceRefs", "true")
		originalBlob := runGitCommand(t, repo, "rev-parse", "HEAD:src/main.go")
		replacement := runSnapshotGitInput(t, repo, "package replaced\n", "hash-object", "-w", "--stdin")
		runGitCommand(t, repo, "replace", originalBlob, replacement)
		if content := createSnapshotAndReadSource(t, repo); content != "package src\n" {
			t.Fatalf("replaced blob content materialized: %q", content)
		}
	})
	t.Run("replaced tree", func(t *testing.T) {
		repo := setupCustomSnapshotRepo(t, nil, nil)
		runGitCommand(t, repo, "config", "core.useReplaceRefs", "true")
		originalTree := runGitCommand(t, repo, "rev-parse", "HEAD:src")
		replacementTree := replacementSnapshotTree(t, repo, "HEAD:src", "package replaced-tree\n")
		runGitCommand(t, repo, "replace", originalTree, replacementTree)
		if content := createSnapshotAndReadSource(t, repo); content != "package src\n" {
			t.Fatalf("replaced tree content materialized: %q", content)
		}
	})
	t.Run("replaced commit", func(t *testing.T) {
		repo := setupCustomSnapshotRepo(t, nil, nil)
		runGitCommand(t, repo, "config", "core.useReplaceRefs", "true")
		originalCommit := runGitCommand(t, repo, "rev-parse", "HEAD")
		replacementSrcTree := replacementSnapshotTree(t, repo, "HEAD:src", "package replaced-commit\n")
		var rootLines []string
		for _, line := range strings.Split(runGitCommand(t, repo, "ls-tree", "HEAD"), "\n") {
			if strings.HasSuffix(line, "\tsrc") {
				parts := strings.Fields(strings.SplitN(line, "\t", 2)[0])
				rootLines = append(rootLines, parts[0]+" "+parts[1]+" "+replacementSrcTree+"\tsrc")
				continue
			}
			rootLines = append(rootLines, line)
		}
		replacementRootTree := runSnapshotGitInput(t, repo, strings.Join(rootLines, "\n")+"\n", "mktree")
		replacementCommit := runGitCommand(t, repo, "commit-tree", replacementRootTree, "-m", "replacement")
		runGitCommand(t, repo, "replace", originalCommit, replacementCommit)
		if content := createSnapshotAndReadSource(t, repo); content != "package src\n" {
			t.Fatalf("replaced commit content materialized: %q", content)
		}
	})
}

func TestSnapshotIgnoresHostileGitEnvironmentAndConfigOverrides(t *testing.T) {
	repo := setupCustomSnapshotRepo(t, nil, nil)
	reports := writeSnapshotReports(t, repo)
	config := snapshotConfig("")
	sha := runGitCommand(t, repo, "rev-parse", "HEAD")
	decoy := setupCustomSnapshotRepo(t, map[string]string{"src/main.go": "package decoy\n"}, nil)
	decoyIndex := filepath.Join(t.TempDir(), "index")
	t.Setenv("GIT_DIR", filepath.Join(decoy, ".git"))
	t.Setenv("GIT_WORK_TREE", decoy)
	t.Setenv("GIT_INDEX_FILE", decoyIndex)
	t.Setenv("GIT_OBJECT_DIRECTORY", filepath.Join(decoy, ".git", "objects"))
	t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", filepath.Join(decoy, ".git", "objects"))
	t.Setenv("GIT_CONFIG_COUNT", "2")
	t.Setenv("GIT_CONFIG_KEY_0", "core.useReplaceRefs")
	t.Setenv("GIT_CONFIG_VALUE_0", "true")
	t.Setenv("GIT_CONFIG_KEY_1", "core.fsmonitor")
	t.Setenv("GIT_CONFIG_VALUE_1", "true")
	snapshot, err := (GitWorktreeSnapshotter{}).Create(context.Background(), repo, sha, reports, config)
	if err != nil {
		t.Fatalf("create snapshot under hostile Git environment: %v", err)
	}
	t.Cleanup(func() { _ = (GitWorktreeSnapshotter{}).Remove(context.Background(), repo, snapshot) })
	data, err := os.ReadFile(filepath.Join(snapshot.Root, "src", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "package src\n" {
		t.Fatalf("hostile Git environment changed snapshot source: %q", data)
	}
	if _, err := os.Stat(decoyIndex); !os.IsNotExist(err) {
		t.Fatalf("snapshot operations wrote decoy Git index: %v", err)
	}
}

func parseGitPathIdentities(t *testing.T, lines []string, stage bool) map[string]string {
	t.Helper()
	result := map[string]string{}
	for _, line := range lines {
		if line == "" {
			continue
		}
		meta, path, found := strings.Cut(line, "\t")
		if !found {
			t.Fatalf("malformed git identity line %q", line)
		}
		fields := strings.Fields(meta)
		if stage {
			if len(fields) != 3 || fields[2] != "0" {
				t.Fatalf("unexpected index stage line %q", line)
			}
			result[path] = fields[0] + " " + fields[1]
			continue
		}
		if len(fields) != 3 {
			t.Fatalf("unexpected tree line %q", line)
		}
		result[path] = fields[0] + " " + fields[2]
	}
	return result
}

func TestSnapshotIndexTracksCommittedTreeAndPermitsCoverageArtifacts(t *testing.T) {
	repo := setupCustomSnapshotRepo(t, nil, nil)
	writeNegativeFixture(t, repo, ".gitignore", "secret.env\nignored.txt\n", 0o644)
	runGitCommand(t, repo, "add", ".gitignore")
	runGitCommand(t, repo, "commit", "-q", "-m", "do not ignore coverage artifacts")
	reports := writeSnapshotReports(t, repo)
	config := snapshotConfig("")
	sha := runGitCommand(t, repo, "rev-parse", "HEAD")
	snapshot, err := (GitWorktreeSnapshotter{}).Create(context.Background(), repo, sha, reports, config)
	if err != nil {
		t.Fatalf("create snapshot: %v", err)
	}
	t.Cleanup(func() { _ = (GitWorktreeSnapshotter{}).Remove(context.Background(), repo, snapshot) })
	for _, path := range []string{"src/main.go", "src/app.py", "web/src/app.ts", "scripts/cov.sh"} {
		runGitCommand(t, snapshot.Root, "ls-files", "--error-unmatch", path)
	}
	indexIdentities := parseGitPathIdentities(t, strings.Split(runGitCommand(t, snapshot.Root, "ls-files", "--stage"), "\n"), true)
	treeIdentities := parseGitPathIdentities(t, strings.Split(runGitCommand(t, snapshot.Root, "ls-tree", "-r", "--full-tree", sha), "\n"), false)
	if len(indexIdentities) != len(treeIdentities) {
		t.Fatalf("index entries = %d, tree entries = %d\nindex=%v\ntree=%v", len(indexIdentities), len(treeIdentities), indexIdentities, treeIdentities)
	}
	for path, identity := range treeIdentities {
		if indexIdentities[path] != identity {
			t.Fatalf("index identity for %s = %q, want %q", path, indexIdentities[path], identity)
		}
	}
	status := runGitCommand(t, snapshot.Root, "status", "--porcelain", "--untracked-files=all")
	for _, line := range strings.Split(status, "\n") {
		if strings.HasPrefix(line, "?? coverage/") {
			continue
		}
		if line != "" {
			t.Fatalf("unexpected snapshot SCM status for committed source: %q", line)
		}
	}
	for _, report := range reports {
		if _, err := os.Stat(filepath.Join(snapshot.Root, filepath.FromSlash(report.Path))); err != nil {
			t.Fatalf("coverage artifact %s unavailable: %v", report.Path, err)
		}
	}
	if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, snapshot, reports, config, nil); err != nil {
		t.Fatalf("snapshot with index and coverage artifacts should verify: %v", err)
	}
}

func TestSnapshotVerificationDetectsIndexTampering(t *testing.T) {
	repo, snapshot, reports, config, _ := createTestSnapshot(t)
	runGitCommand(t, snapshot.Root, "rm", "--cached", "src/main.go")
	if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, snapshot, reports, config, nil); err == nil {
		t.Fatal("tampered snapshot index must fail verification")
	}
}

func TestSnapshotVerificationBindsImmutableGitTreeAndBlobIdentity(t *testing.T) {
	repo, snapshot, reports, config, _ := createTestSnapshot(t)
	if snapshot.Manifest.Sources[0].GitObjectID == "" || snapshot.Manifest.Sources[0].GitBlobSHA256 == "" {
		t.Fatalf("manifest source lacks immutable Git identity: %+v", snapshot.Manifest.Sources[0])
	}
	index := -1
	for i, source := range snapshot.Manifest.Sources {
		if source.Kind == snapshotSourceRegular {
			index = i
			break
		}
	}
	if index < 0 {
		t.Fatal("fixture missing regular source")
	}
	t.Run("manifest tree object mismatch", func(t *testing.T) {
		changed := snapshot
		changed.Manifest.Sources = append([]SnapshotSourceFile(nil), snapshot.Manifest.Sources...)
		changed.Manifest.Sources[index].GitObjectID = strings.Repeat("0", 40)
		if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, changed, reports, config, nil); err == nil {
			t.Fatal("manifest object mismatch must fail verification")
		}
	})
	t.Run("manifest missing source", func(t *testing.T) {
		changed := snapshot
		changed.Manifest.Sources = append([]SnapshotSourceFile(nil), snapshot.Manifest.Sources[:index]...)
		if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, changed, reports, config, nil); err == nil {
			t.Fatal("manifest missing tree source must fail verification")
		}
	})
	t.Run("blob identity mismatch", func(t *testing.T) {
		changed := snapshot
		changed.Manifest.Sources = append([]SnapshotSourceFile(nil), snapshot.Manifest.Sources...)
		changed.Manifest.Sources[index].GitBlobSHA256 = strings.Repeat("f", 64)
		if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, changed, reports, config, nil); err == nil {
			t.Fatal("blob identity mismatch must fail verification")
		}
	})
	t.Run("missing Git identity", func(t *testing.T) {
		changed := snapshot
		changed.Manifest.Sources = append([]SnapshotSourceFile(nil), snapshot.Manifest.Sources...)
		changed.Manifest.Sources[index].GitBlobSHA256 = ""
		if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, changed, reports, config, nil); err == nil {
			t.Fatal("missing Git identity must fail verification")
		}
	})
	t.Run("same-size mutation after snapshot", func(t *testing.T) {
		path := filepath.Join(snapshot.Root, filepath.FromSlash(snapshot.Manifest.Sources[index].Path))
		original, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.WriteFile(path, original, 0o644) })
		tampered := append([]byte(nil), original...)
		if len(tampered) > 0 {
			tampered[0] ^= 1
		}
		if err := os.WriteFile(path, tampered, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, snapshot, reports, config, nil); err == nil {
			t.Fatal("same-size committed source mutation must fail verification")
		}
	})
}
