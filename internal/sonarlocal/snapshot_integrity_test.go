package sonarlocal

import (
	"context"
	"os"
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
