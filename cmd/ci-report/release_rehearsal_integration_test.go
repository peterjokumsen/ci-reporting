//go:build release_validation

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseRehearsalRunsOfflineAndVerifiesAssets(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	viewer := t.TempDir()
	if err := os.WriteFile(filepath.Join(viewer, "index.html"), []byte("<html>rehearsal</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(viewer, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(viewer, "assets", "main.js"), []byte("console.log('rehearsal')"), 0o644); err != nil {
		t.Fatal(err)
	}
	tag := "v0.0.0-rehearsal"
	outputDir := filepath.Join(t.TempDir(), "release")
	cmd := exec.Command("bash", filepath.Join(root, "scripts", "rehearse-release.sh"), tag, viewer, outputDir)
	cmd.Env = append(os.Environ(), "GH_TOKEN=", "GITHUB_TOKEN=")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("rehearse-release failed: %v\n%s", err, output)
	}
	if !strings.Contains(string(output), "Release rehearsal verified for "+tag+" (dry run; no publication performed)") {
		t.Fatalf("unexpected rehearsal output:\n%s", output)
	}
	if !strings.Contains(string(output), "Verified staged release assets for "+tag+" (4 files, isolated CLI execution); no remote mutation performed") {
		t.Fatalf("offline verify did not run:\n%s", output)
	}
	entries, err := os.ReadDir(outputDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 4 {
		t.Fatalf("rehearsal produced %d files, want 4", len(entries))
	}
	for _, name := range []string{
		"ci-report-viewer-" + tag + ".tar.gz",
		"ci-report-viewer-" + tag + ".tar.gz.sha256",
		"ci-report-cli-" + tag + "-linux-amd64.tar.gz",
		"ci-report-cli-" + tag + "-linux-amd64.tar.gz.sha256",
	} {
		if _, err := os.Stat(filepath.Join(outputDir, name)); err != nil {
			t.Errorf("missing rehearsal asset %s: %v", name, err)
		}
	}
	if err := exec.Command("bash", filepath.Join(root, "scripts", "verify-release-assets.sh"), tag, outputDir).Run(); err != nil {
		t.Fatalf("rehearsal assets failed separate verification: %v", err)
	}
}
