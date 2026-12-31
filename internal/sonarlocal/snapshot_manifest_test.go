package sonarlocal

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func createTestSnapshot(t *testing.T) (string, CandidateSnapshot, []CoverageReport, Config, string) {
	t.Helper()
	repo := t.TempDir()
	writeSnapshotFixture(t, repo)
	config := snapshotConfig("")
	reports := writeSnapshotReports(t, repo)
	sha := runGitCommand(t, repo, "rev-parse", "HEAD")
	snapshot, err := (GitWorktreeSnapshotter{}).Create(context.Background(), repo, sha, reports, config)
	if err != nil {
		t.Fatalf("Create snapshot: %v", err)
	}
	t.Cleanup(func() {
		_ = (GitWorktreeSnapshotter{}).Remove(context.Background(), repo, snapshot)
	})
	return repo, snapshot, reports, config, sha
}

func TestSnapshotManifestVerifyDetectsAllDriftAndOwnershipTampering(t *testing.T) {
	t.Run("valid snapshot verifies", func(t *testing.T) {
		repo, snapshot, reports, config, _ := createTestSnapshot(t)
		if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, snapshot, reports, config, nil); err != nil {
			t.Fatalf("valid snapshot verification failed: %v", err)
		}
		if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, snapshot, reports, config, []string{"dist/sonar-local/runs/" + testTarget}); err != nil {
			t.Fatalf("valid snapshot with generated workdir allowance failed: %v", err)
		}
	})
	mutations := []struct {
		name    string
		mutate  func(t *testing.T, repo string, snapshot CandidateSnapshot, reports []CoverageReport, config Config)
		allowed []string
	}{
		{
			name: "committed source changed",
			mutate: func(t *testing.T, _ string, snapshot CandidateSnapshot, _ []CoverageReport, _ Config) {
				if err := os.WriteFile(filepath.Join(snapshot.Root, "src", "main.go"), []byte("package changed\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "normalized report changed",
			mutate: func(t *testing.T, _ string, snapshot CandidateSnapshot, _ []CoverageReport, _ Config) {
				if err := os.WriteFile(filepath.Join(snapshot.Root, "coverage", "go", "coverage.out"), []byte("mode: atomic\nexample.com/app/src/main.go:1.1,2.2 1 2\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "unexpected untracked file",
			mutate: func(t *testing.T, _ string, snapshot CandidateSnapshot, _ []CoverageReport, _ Config) {
				if err := os.WriteFile(filepath.Join(snapshot.Root, "unexpected.txt"), []byte("unexpected\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "unexpected directory",
			mutate: func(t *testing.T, _ string, snapshot CandidateSnapshot, _ []CoverageReport, _ Config) {
				if err := os.MkdirAll(filepath.Join(snapshot.Root, "unexpected-dir"), 0o755); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "committed source deleted",
			mutate: func(t *testing.T, _ string, snapshot CandidateSnapshot, _ []CoverageReport, _ Config) {
				if err := os.Remove(filepath.Join(snapshot.Root, "src", "main.go")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "configuration changed",
			mutate: func(t *testing.T, repo string, snapshot CandidateSnapshot, reports []CoverageReport, config Config) {
				mutated := config
				mutated.Organization = "other-org"
				if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, snapshot, reports, mutated, nil); err == nil {
					t.Fatal("changed configuration should fail verification")
				}
			},
		},
		{
			name: "raw report evidence changed",
			mutate: func(t *testing.T, repo string, snapshot CandidateSnapshot, reports []CoverageReport, config Config) {
				changed := append([]CoverageReport(nil), reports...)
				changed[0].SHA256 = strings.Repeat("f", 64)
				if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, snapshot, changed, config, nil); err == nil {
					t.Fatal("changed raw report evidence should fail verification")
				}
			},
		},
	}
	for _, tc := range mutations {
		t.Run(tc.name, func(t *testing.T) {
			repo, snapshot, reports, config, _ := createTestSnapshot(t)
			if tc.name == "configuration changed" || tc.name == "raw report evidence changed" {
				tc.mutate(t, repo, snapshot, reports, config)
				return
			}
			tc.mutate(t, repo, snapshot, reports, config)
			if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, snapshot, reports, config, tc.allowed); err == nil {
				t.Fatalf("mutated snapshot should fail verification (%s)", tc.name)
			}
		})
	}
	t.Run("wrong ownership token or tampered marker", func(t *testing.T) {
		repo, snapshot, reports, config, _ := createTestSnapshot(t)
		wrong := snapshot
		wrong.Token = "wrong-token"
		if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, wrong, reports, config, nil); err == nil {
			t.Fatal("wrong token should fail verification")
		}
		if err := (GitWorktreeSnapshotter{}).Remove(context.Background(), repo, wrong); err == nil {
			t.Fatal("wrong token removal should fail")
		}
		if _, err := os.Stat(snapshot.Root); err != nil {
			t.Fatalf("wrong token removal mutated snapshot: %v", err)
		}
		if err := os.WriteFile(snapshot.Root+".owner", []byte("tampered\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, snapshot, reports, config, nil); err == nil {
			t.Fatal("tampered marker should fail verification")
		}
	})
	t.Run("external root removal refuses without mutation", func(t *testing.T) {
		repo, _, _, _, _ := createTestSnapshot(t)
		outside := t.TempDir()
		sentinel := filepath.Join(outside, "sentinel.txt")
		if err := os.WriteFile(sentinel, []byte("keep\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		snapshot := CandidateSnapshot{Root: outside, Token: "token"}
		if err := (GitWorktreeSnapshotter{}).Remove(context.Background(), repo, snapshot); err == nil {
			t.Fatal("removal outside snapshot parent must fail")
		}
		if data, err := os.ReadFile(sentinel); err != nil || string(data) != "keep\n" {
			t.Fatalf("external sentinel changed: %q %v", data, err)
		}
	})
}

func setupCustomSnapshotRepo(t *testing.T, files map[string]string, symlinks map[string]string) string {
	t.Helper()
	repo := t.TempDir()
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
	write("src/app.py", "answer = 42\n", 0o644)
	write("web/src/app.ts", "export const answer = 42\n", 0o644)
	write("scripts/cov.sh", "#!/usr/bin/env bash\nexit 0\n", 0o755)
	for relative, content := range files {
		write(relative, content, 0o644)
	}
	for relative, target := range symlinks {
		link := filepath.Join(repo, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	runGitCommand(t, repo, "init", "-q", "-b", "main")
	runGitCommand(t, repo, "add", ".")
	if _, err := os.Stat(filepath.Join(repo, "coverage", "go", "coverage.out")); err == nil {
		runGitCommand(t, repo, "add", "-f", "coverage/go/coverage.out")
	}
	runGitCommand(t, repo, "commit", "-q", "-m", "base")
	return repo
}

func snapshotCandidateEntries(t *testing.T, repo string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(repo, filepath.FromSlash(snapshotParentRelative)))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestSnapshotCreationRejectsAmbiguousEscapingAndConflictingEvidence(t *testing.T) {
	t.Run("ambiguous source mapping", func(t *testing.T) {
		repo := setupCustomSnapshotRepo(t, map[string]string{"src/app.ts": "export const duplicated = true\n"}, nil)
		reports := writeSnapshotReports(t, repo)
		config := snapshotConfig("")
		sha := runGitCommand(t, repo, "rev-parse", "HEAD")
		if _, err := (GitWorktreeSnapshotter{}).Create(context.Background(), repo, sha, reports, config); err == nil || !strings.Contains(err.Error(), "ambiguous") {
			t.Fatalf("ambiguous source mapping error = %v", err)
		}
		if entries := snapshotCandidateEntries(t, repo); len(entries) != 0 {
			t.Fatalf("failed snapshot left entries: %v", entries)
		}
	})
	t.Run("symlink parent source path rejected", func(t *testing.T) {
		repo := setupCustomSnapshotRepo(t, nil, map[string]string{"web-link": "web"})
		reports := writeSnapshotReports(t, repo)
		lcov := "SF:web-link/src/app.ts\nDA:1,1\nend_of_record\n"
		if err := os.WriteFile(filepath.Join(repo, "coverage/web/lcov.info"), []byte(lcov), 0o644); err != nil {
			t.Fatal(err)
		}
		reports[1].Bytes = int64(len(lcov))
		reports[1].SHA256 = DigestData([]byte(lcov))
		config := snapshotConfig("")
		sha := runGitCommand(t, repo, "rev-parse", "HEAD")
		if _, err := (GitWorktreeSnapshotter{}).Create(context.Background(), repo, sha, reports, config); err == nil {
			t.Fatal("symlink parent source mapping must fail")
		}
		if entries := snapshotCandidateEntries(t, repo); len(entries) != 0 {
			t.Fatalf("failed snapshot left entries: %v", entries)
		}
	})
	t.Run("committed escaping symlink rejected", func(t *testing.T) {
		repo := setupCustomSnapshotRepo(t, nil, map[string]string{"escape": "../outside"})
		reports := writeSnapshotReports(t, repo)
		config := snapshotConfig("")
		sha := runGitCommand(t, repo, "rev-parse", "HEAD")
		if _, err := (GitWorktreeSnapshotter{}).Create(context.Background(), repo, sha, reports, config); err == nil {
			t.Fatal("escaping committed symlink must fail snapshot creation")
		}
		if entries := snapshotCandidateEntries(t, repo); len(entries) != 0 {
			t.Fatalf("failed snapshot left entries: %v", entries)
		}
	})
	t.Run("committed config mismatch rejected", func(t *testing.T) {
		repo := setupCustomSnapshotRepo(t, map[string]string{ProjectPropertiesPath: "sonar.projectKey=other_proj\nsonar.organization=other-org\nsonar.go.coverage.reportPaths=coverage/go/coverage.out\n"}, nil)
		reports := writeSnapshotReports(t, repo)
		config := snapshotConfig("")
		sha := runGitCommand(t, repo, "rev-parse", "HEAD")
		if _, err := (GitWorktreeSnapshotter{}).Create(context.Background(), repo, sha, reports, config); err == nil || !strings.Contains(err.Error(), "properties") {
			t.Fatalf("committed properties mismatch error = %v", err)
		}
	})
	t.Run("committed report path conflict rejected", func(t *testing.T) {
		repo := setupCustomSnapshotRepo(t, map[string]string{"coverage/go/coverage.out": "mode: atomic\nexample.com/app/src/main.go:1.1,2.2 1 1\n"}, nil)
		reports := writeSnapshotReports(t, repo)
		config := snapshotConfig("")
		sha := runGitCommand(t, repo, "rev-parse", "HEAD")
		if _, err := (GitWorktreeSnapshotter{}).Create(context.Background(), repo, sha, reports, config); err == nil || !strings.Contains(err.Error(), "conflict") {
			t.Fatalf("committed report conflict error = %v", err)
		}
	})
	t.Run("snapshot root moved outside refused", func(t *testing.T) {
		repo, snapshot, reports, config, _ := createTestSnapshot(t)
		ownedRoot := snapshot.Root
		outside := t.TempDir()
		moved := snapshot
		moved.Root = outside
		if err := (GitWorktreeSnapshotter{}).Verify(context.Background(), repo, moved, reports, config, nil); err == nil {
			t.Fatal("moved snapshot root must fail verification")
		}
		if err := (GitWorktreeSnapshotter{}).Remove(context.Background(), repo, moved); err == nil {
			t.Fatal("moved snapshot root must fail removal")
		}
		if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
			t.Fatalf("external directory mutated: %v %v", entries, err)
		}
		if _, err := os.Stat(ownedRoot); err != nil {
			t.Fatalf("owned snapshot should remain intact: %v", err)
		}
	})
}
