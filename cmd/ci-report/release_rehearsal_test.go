package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseRehearsalRejectsFailedPackagingAndNonEmptyOutput(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	viewer := t.TempDir()
	if err := os.WriteFile(filepath.Join(viewer, "index.html"), []byte("viewer"), 0o644); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(root, "scripts", "rehearse-release.sh")
	if err := exec.Command("bash", script, "latest", viewer, filepath.Join(t.TempDir(), "out")).Run(); err == nil {
		t.Fatal("rehearsal should reject non-semantic tag")
	}
	if err := exec.Command("bash", script, "v0.0.0-rehearsal", t.TempDir(), filepath.Join(t.TempDir(), "out")).Run(); err == nil {
		t.Fatal("rehearsal should reject missing viewer build")
	}
	nonEmpty := t.TempDir()
	if err := os.WriteFile(filepath.Join(nonEmpty, "existing.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("bash", script, "v0.0.0-rehearsal", viewer, nonEmpty).Run(); err == nil {
		t.Fatal("rehearsal should refuse a non-empty output directory")
	}
}

func TestPackageViewerRejectsSymlinksInViewerBuild(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	dist := t.TempDir()
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte("viewer"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dist, "index.html"), filepath.Join(dist, "link.html")); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command("bash", filepath.Join(root, "scripts", "package-viewer.sh"), "v1.2.3", dist, filepath.Join(t.TempDir(), "out")).CombinedOutput()
	if err == nil || !strings.Contains(string(output), "symbolic links") {
		t.Fatalf("package-viewer symlink rejection error=%v output=%s", err, output)
	}
}
