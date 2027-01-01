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
	if !strings.Contains(string(output), "Verified staged release assets for "+tag+" (14 files, isolated CLI execution); no remote mutation performed") {
		t.Fatalf("offline verify did not run:\n%s", output)
	}
	for _, name := range []string{
		"ci-report-viewer-" + tag + ".tar.gz",
		"ci-report-viewer-" + tag + ".tar.gz.sha256",
		"ci-report-cli-" + tag + "-linux-amd64.tar.gz",
		"ci-report-cli-" + tag + "-linux-amd64.tar.gz.sha256",
		"sonar-local-" + tag + "-linux-amd64.tar.gz",
		"sonar-local-" + tag + "-linux-amd64.tar.gz.sha256",
		"sonar-local-" + tag + "-linux-arm64.tar.gz",
		"sonar-local-" + tag + "-linux-arm64.tar.gz.sha256",
		"sonar-local-" + tag + "-darwin-amd64.tar.gz",
		"sonar-local-" + tag + "-darwin-amd64.tar.gz.sha256",
		"sonar-local-" + tag + "-darwin-arm64.tar.gz",
		"sonar-local-" + tag + "-darwin-arm64.tar.gz.sha256",
		"sonar-local-" + tag + "-windows-amd64.tar.gz",
		"sonar-local-" + tag + "-windows-amd64.tar.gz.sha256",
	} {
		if _, err := os.Stat(filepath.Join(outputDir, name)); err != nil {
			t.Errorf("missing rehearsal asset %s: %v", name, err)
		}
	}
	if err := exec.Command("bash", filepath.Join(root, "scripts", "verify-release-assets.sh"), tag, outputDir).Run(); err != nil {
		t.Fatalf("rehearsal assets failed separate verification: %v", err)
	}
}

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

func TestReleaseRehearsalReusesVerifiedPrebuiltCliAndSonarLocal(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	tag := "v0.0.0-rehearsal"
	prebuiltSonar := writePrebuiltSonarLocalDir(t, tag)
	prebuiltCLI := filepath.Join(t.TempDir(), "ci-report")
	if err := os.WriteFile(prebuiltCLI, []byte("#!/bin/sh\necho 'ci-report "+tag+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	viewer := t.TempDir()
	if err := os.WriteFile(filepath.Join(viewer, "index.html"), []byte("<html>prebuilt rehearsal</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	outputDir := filepath.Join(t.TempDir(), "release")
	cmd := exec.Command("bash", filepath.Join(root, "scripts", "rehearse-release.sh"), tag, viewer, outputDir)
	cmd.Env = append(os.Environ(),
		"CI_REPORT_PREBUILT_SONAR_LOCAL_DIR="+prebuiltSonar,
		"CI_REPORT_PREBUILT_CLI="+prebuiltCLI,
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("prebuilt rehearsal failed: %v\n%s", err, output)
	}
	if !strings.Contains(string(output), "Release rehearsal verified for "+tag) {
		t.Fatalf("unexpected prebuilt rehearsal output:\n%s", output)
	}
	if !strings.Contains(string(output), "verified prebuilt") {
		t.Fatalf("rehearsal did not reuse prebuilt sonar-local packaging:\n%s", output)
	}

	badCLI := filepath.Join(t.TempDir(), "ci-report")
	if err := os.WriteFile(badCLI, []byte("#!/bin/sh\necho 'ci-report v9.9.9'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command("bash", filepath.Join(root, "scripts", "rehearse-release.sh"), tag, viewer, filepath.Join(t.TempDir(), "release"))
	cmd.Env = append(os.Environ(),
		"CI_REPORT_PREBUILT_SONAR_LOCAL_DIR="+prebuiltSonar,
		"CI_REPORT_PREBUILT_CLI="+badCLI,
	)
	if output, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(output), "does not match") {
		t.Fatalf("mismatched prebuilt CLI error=%v output=%s", err, output)
	}
}
