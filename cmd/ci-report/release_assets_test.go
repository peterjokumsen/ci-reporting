package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestPackageViewerReleaseAssetWithChecksumAndExtraction(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	dist := t.TempDir()
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte("<html>viewer</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "main.js"), []byte("console.log('viewer')"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "release")
	output, err := exec.Command(
		"bash",
		filepath.Join(root, "scripts", "package-viewer.sh"),
		"v1.2.3",
		dist,
		out,
	).CombinedOutput()
	if err != nil {
		t.Fatalf("package-viewer failed: %v\n%s", err, output)
	}
	asset := filepath.Join(out, "ci-report-viewer-v1.2.3.tar.gz")
	if _, err := os.Stat(asset); err != nil {
		t.Fatal(err)
	}
	checksum, err := os.ReadFile(asset + ".sha256")
	if err != nil {
		t.Fatal(err)
	}
	archive, err := os.ReadFile(asset)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(archive)
	if !strings.Contains(string(checksum), hex.EncodeToString(digest[:])) {
		t.Fatalf("checksum file = %q, want sha256 of asset", checksum)
	}
	file, err := os.Open(asset)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	reader, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	tarReader := tar.NewReader(reader)
	extracted := map[string]string{}
	for {
		header, err := tarReader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(tarReader)
		if err != nil {
			t.Fatal(err)
		}
		extracted[strings.TrimPrefix(header.Name, "./")] = string(content)
	}
	if extracted["index.html"] != "<html>viewer</html>" || extracted["main.js"] != "console.log('viewer')" {
		t.Fatalf("unexpected viewer archive contents: %+v", extracted)
	}
	var metadata struct {
		Version               string `json:"version"`
		ManifestSchemaVersion int    `json:"manifestSchemaVersion"`
	}
	if err := json.Unmarshal([]byte(extracted["version.json"]), &metadata); err != nil {
		t.Fatalf("version.json invalid: %v", err)
	}
	if metadata.Version != "v1.2.3" || metadata.ManifestSchemaVersion != 1 {
		t.Fatalf("version metadata = %+v", metadata)
	}
}

func TestPackageViewerRejectsInvalidTagAndMissingBuild(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	script := filepath.Join(root, "scripts", "package-viewer.sh")
	if err := exec.Command("bash", script, "latest", t.TempDir(), t.TempDir()).Run(); err == nil {
		t.Fatal("non-version tag should be rejected")
	}
	if err := exec.Command("bash", script, "v1.2.3", t.TempDir(), t.TempDir()).Run(); err == nil {
		t.Fatal("missing viewer build should be rejected")
	}
}

func TestReleaseScriptsRejectNonSemanticTags(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	for _, script := range []string{"package-viewer.sh", "verify-release-assets.sh"} {
		for _, tag := range []string{"latest", "v1.2", "v1.2.3.4", "v1.2.3-", "v1.2.3-rc..1"} {
			args := []string{filepath.Join(root, "scripts", script), tag}
			if script == "package-viewer.sh" {
				args = append(args, t.TempDir(), t.TempDir())
			}
			if err := exec.Command("bash", args...).Run(); err == nil {
				t.Errorf("%s accepted invalid tag %q", script, tag)
			}
		}
	}
	packageSonarLocal := filepath.Join(root, "scripts", "package-sonar-local.sh")
	for _, tag := range []string{"latest", "v1.2", "v1.2.3.4", "v1.2.3-", "v1.2.3-rc..1"} {
		if err := exec.Command("bash", packageSonarLocal, tag, root, t.TempDir()).Run(); err == nil {
			t.Errorf("package-sonar-local.sh accepted invalid tag %q", tag)
		}
	}
	if err := exec.Command("bash", packageSonarLocal, "v1.2.3", t.TempDir(), t.TempDir()).Run(); err == nil {
		t.Error("package-sonar-local.sh should reject source directory without go.mod")
	}
}

func writeSonarLocalFixtureAssets(t *testing.T, releaseDir, tag, version string) {
	t.Helper()
	platforms := []string{"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64", "windows-amd64"}
	for _, platform := range platforms {
		binary := "sonar-local"
		if strings.HasPrefix(platform, "windows-") {
			binary = "sonar-local.exe"
		}
		script := "#!/bin/sh\nif [ \"${1:-}\" = \"--version\" ]; then echo 'sonar-local " + version + "'; else echo 'Usage: sonar-local [options]' >&2; fi\n"
		var buffer bytes.Buffer
		gzipWriter := gzip.NewWriter(&buffer)
		tarWriter := tar.NewWriter(gzipWriter)
		header := &tar.Header{Name: binary, Mode: 0o755, Size: int64(len(script))}
		if err := tarWriter.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := tarWriter.Write([]byte(script)); err != nil {
			t.Fatal(err)
		}
		if err := tarWriter.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gzipWriter.Close(); err != nil {
			t.Fatal(err)
		}
		name := "sonar-local-" + tag + "-" + platform + ".tar.gz"
		data := buffer.Bytes()
		if err := os.WriteFile(filepath.Join(releaseDir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(data)
		checksum := hex.EncodeToString(digest[:]) + "  " + name + "\n"
		if err := os.WriteFile(filepath.Join(releaseDir, name+".sha256"), []byte(checksum), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func createLegacyReleaseDir(t *testing.T, root, tag string) string {
	t.Helper()
	releaseDir := t.TempDir()
	dist := t.TempDir()
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte("viewer"), 0o644); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("bash", filepath.Join(root, "scripts", "package-viewer.sh"), tag, dist, releaseDir).CombinedOutput(); err != nil {
		t.Fatalf("package-viewer failed: %v\n%s", err, output)
	}
	cliStage := t.TempDir()
	if err := os.WriteFile(filepath.Join(cliStage, "ci-report"), []byte("#!/usr/bin/env bash\necho 'ci-report "+tag+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cliAsset := filepath.Join(releaseDir, "ci-report-cli-"+tag+"-linux-amd64.tar.gz")
	if output, err := exec.Command("tar", "-C", cliStage, "-czf", cliAsset, "ci-report").CombinedOutput(); err != nil {
		t.Fatalf("tar cli failed: %v\n%s", err, output)
	}
	if output, err := exec.Command("bash", "-c", "cd \"$1\" && sha256sum \"$2\" > \"$2.sha256\"", "_", releaseDir, filepath.Base(cliAsset)).CombinedOutput(); err != nil {
		t.Fatalf("sha256sum cli failed: %v\n%s", err, output)
	}
	return releaseDir
}

func TestVerifyReleaseAssetsSupportsHistoricalLegacySetAndRejectsMismatch(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	tag := "v0.6.0"
	releaseDir := createLegacyReleaseDir(t, root, tag)
	script := filepath.Join(root, "scripts", "verify-release-assets.sh")
	if output, err := exec.Command("bash", script, tag, releaseDir).CombinedOutput(); err != nil {
		t.Fatalf("legacy historical asset set failed verification: %v\n%s", err, output)
	}
	if output, err := exec.Command("bash", script, tag, releaseDir, "legacy").CombinedOutput(); err != nil {
		t.Fatalf("explicit legacy contract failed verification: %v\n%s", err, output)
	}
	if output, err := exec.Command("bash", script, tag, releaseDir, "standalone").CombinedOutput(); err == nil {
		t.Fatal("legacy asset set must fail explicit standalone contract")
	} else if !strings.Contains(string(output), "standalone release asset contract") {
		t.Fatalf("unexpected standalone mismatch output: %s", output)
	}
	if err := os.WriteFile(filepath.Join(releaseDir, "ci-report-cli-"+tag+"-linux-amd64.tar.gz.sha256"), []byte(strings.Repeat("0", 64)+"  ci-report-cli-"+tag+"-linux-amd64.tar.gz\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("bash", script, tag, releaseDir).CombinedOutput(); err == nil {
		t.Fatal("corrupted legacy checksum must fail verification")
	} else if !strings.Contains(string(output), "checksum mismatch") {
		t.Fatalf("unexpected corrupted legacy checksum error: %s", output)
	}
	// Legacy source commits cannot be packaged as standalone sonar-local unreleased assets.
	legacySource := t.TempDir()
	if err := os.WriteFile(filepath.Join(legacySource, "go.mod"), []byte("module example.com/legacy\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("bash", filepath.Join(root, "scripts", "package-sonar-local.sh"), tag, legacySource, t.TempDir()).CombinedOutput(); err == nil {
		t.Fatal("package-sonar-local must reject legacy source without standalone contract")
	} else if !strings.Contains(string(output), "standalone sonar-local release contract") {
		t.Fatalf("unexpected legacy source packaging error: %s", output)
	}
}

func TestVerifyReleaseAssetsValidatesViewerAndCli(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	releaseDir := t.TempDir()
	dist := t.TempDir()
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte("viewer"), 0o644); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command(
		"bash",
		filepath.Join(root, "scripts", "package-viewer.sh"),
		"v1.2.3",
		dist,
		releaseDir,
	).CombinedOutput()
	if err != nil {
		t.Fatalf("package-viewer failed: %v\n%s", err, output)
	}
	cliStage := t.TempDir()
	cliScript := filepath.Join(cliStage, "ci-report")
	if err := os.WriteFile(cliScript, []byte("#!/usr/bin/env bash\necho 'ci-report v1.2.3'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cliAsset := filepath.Join(releaseDir, "ci-report-cli-v1.2.3-linux-amd64.tar.gz")
	if output, err := exec.Command("tar", "-C", cliStage, "-czf", cliAsset, "ci-report").CombinedOutput(); err != nil {
		t.Fatalf("tar cli failed: %v\n%s", err, output)
	}
	if output, err := exec.Command("bash", "-c", "cd \"$1\" && sha256sum \"$2\" > \"$2.sha256\"", "_", releaseDir, filepath.Base(cliAsset)).CombinedOutput(); err != nil {
		t.Fatalf("sha256sum cli failed: %v\n%s", err, output)
	}
	writeSonarLocalFixtureAssets(t, releaseDir, "v1.2.3", "v1.2.3")
	output, err = exec.Command(
		"bash",
		filepath.Join(root, "scripts", "verify-release-assets.sh"),
		"v1.2.3",
		releaseDir,
	).CombinedOutput()
	if err != nil {
		t.Fatalf("verify-release-assets failed: %v\n%s", err, output)
	}
	if !strings.Contains(string(output), "Release assets verified for v1.2.3") {
		t.Fatalf("unexpected verify output: %s", output)
	}

	if err := os.WriteFile(cliScript, []byte("#!/usr/bin/env bash\necho 'ci-report v9.9.9'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("tar", "-C", cliStage, "-czf", cliAsset, "ci-report").CombinedOutput(); err != nil {
		t.Fatalf("tar cli failed: %v\n%s", err, output)
	}
	if output, err := exec.Command("bash", "-c", "cd \"$1\" && sha256sum \"$2\" > \"$2.sha256\"", "_", releaseDir, filepath.Base(cliAsset)).CombinedOutput(); err != nil {
		t.Fatalf("sha256sum cli failed: %v\n%s", err, output)
	}
	if err := exec.Command(
		"bash",
		filepath.Join(root, "scripts", "verify-release-assets.sh"),
		"v1.2.3",
		releaseDir,
	).Run(); err == nil {
		t.Fatal("mismatched CLI version should fail verification")
	}
	// Restore CLI and ensure a mismatched sonar-local host version is rejected.
	if err := os.WriteFile(cliScript, []byte("#!/usr/bin/env bash\necho 'ci-report v1.2.3'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("tar", "-C", cliStage, "-czf", cliAsset, "ci-report").CombinedOutput(); err != nil {
		t.Fatalf("tar cli failed: %v\n%s", err, output)
	}
	if output, err := exec.Command("bash", "-c", "cd \"$1\" && sha256sum \"$2\" > \"$2.sha256\"", "_", releaseDir, filepath.Base(cliAsset)).CombinedOutput(); err != nil {
		t.Fatalf("sha256sum cli failed: %v\n%s", err, output)
	}
	writeSonarLocalFixtureAssets(t, releaseDir, "v1.2.3", "v9.9.9")
	if err := exec.Command(
		"bash",
		filepath.Join(root, "scripts", "verify-release-assets.sh"),
		"v1.2.3",
		releaseDir,
	).Run(); err == nil {
		t.Fatal("mismatched sonar-local version should fail verification")
	}
}

func writePrebuiltSonarLocalDir(t *testing.T, tag string) string {
	t.Helper()
	prebuilt := t.TempDir()
	writeSonarLocalFixtureAssets(t, prebuilt, tag, tag)
	manifest := map[string]any{
		"schemaVersion":    1,
		"tag":              tag,
		"headSha":          strings.Repeat("a", 40),
		"runId":            "42",
		"runAttempt":       "1",
		"platforms":        []string{"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64", "windows-amd64"},
		"includesCiReport": true,
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(prebuilt, "packaging-inputs.json"), append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	return prebuilt
}

func TestPackageSonarLocalReusesVerifiedPrebuiltPackaging(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	tag := "v0.0.0-rehearsal"
	prebuilt := writePrebuiltSonarLocalDir(t, tag)
	outputDir := filepath.Join(t.TempDir(), "release")
	cmd := exec.Command("bash", filepath.Join(root, "scripts", "package-sonar-local.sh"), tag, root, outputDir)
	cmd.Env = append(os.Environ(),
		"CI_REPORT_PREBUILT_SONAR_LOCAL_DIR="+prebuilt,
		"PATH=/usr/bin:/bin",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("prebuilt package-sonar-local failed: %v\n%s", err, output)
	}
	if !strings.Contains(string(output), "verified prebuilt") {
		t.Fatalf("unexpected prebuilt packaging output: %s", output)
	}
	for _, platform := range []string{"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64", "windows-amd64"} {
		name := "sonar-local-" + tag + "-" + platform + ".tar.gz"
		if _, err := os.Stat(filepath.Join(outputDir, name)); err != nil {
			t.Errorf("missing prebuilt asset %s: %v", name, err)
		}
		if _, err := os.Stat(filepath.Join(outputDir, name+".sha256")); err != nil {
			t.Errorf("missing prebuilt checksum %s: %v", name, err)
		}
	}

	// Mismatched tag fails closed before copying anything.
	wrongTagOutput := filepath.Join(t.TempDir(), "wrong-tag")
	cmd = exec.Command("bash", filepath.Join(root, "scripts", "package-sonar-local.sh"), "v1.2.3", root, wrongTagOutput)
	cmd.Env = append(os.Environ(), "CI_REPORT_PREBUILT_SONAR_LOCAL_DIR="+prebuilt, "PATH=/usr/bin:/bin")
	if output, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(output), "manifest") {
		t.Fatalf("mismatched prebuilt tag error=%v output=%s", err, output)
	}
}

func TestPackageSonarLocalTargetSelectionAndValidation(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	source := t.TempDir()
	if err := os.MkdirAll(filepath.Join(source, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "go.mod"), []byte("module example.com/rehearsal\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "scripts", "package-sonar-local.sh"), []byte("#!/usr/bin/env bash\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	fakeGo := `#!/usr/bin/env bash
set -euo pipefail
if [[ "${1:-}" == "env" ]]; then
  case "${2:-}" in
    GOHOSTOS) echo linux ;;
    GOHOSTARCH) echo amd64 ;;
    *) exit 1 ;;
  esac
  exit 0
fi
if [[ "${1:-}" == "build" ]]; then
  output="" version=""
  shift
  while [[ $# -gt 0 ]]; do
    case "$1" in
      -o) output="$2"; shift 2 ;;
      -ldflags) version="${2##*Version=}"; shift 2 ;;
      *) shift ;;
    esac
  done
  printf '#!/bin/sh\nif [ "${1:-}" = "--version" ]; then echo "sonar-local %s"; fi\n' "$version" > "$output"
  chmod 0755 "$output"
  exit 0
fi
exit 1
`
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(fakeGo), 0o755); err != nil {
		t.Fatal(err)
	}
	outputDir := filepath.Join(t.TempDir(), "out")
	cmd := exec.Command("bash", filepath.Join(root, "scripts", "package-sonar-local.sh"), "v1.2.3", source, outputDir)
	cmd.Env = append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"SONAR_LOCAL_TARGETS=linux-amd64",
		"CI_REPORT_PREBUILT_SONAR_LOCAL_DIR=",
		"CI_REPORT_PREBUILT_CLI=",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("targeted package-sonar-local failed: %v\n%s", err, output)
	}
	entries, err := os.ReadDir(outputDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("targeted packaging produced %d files, want archive+checksum", len(entries))
	}
	if _, err := os.Stat(filepath.Join(outputDir, "sonar-local-v1.2.3-linux-amd64.tar.gz")); err != nil {
		t.Fatalf("missing targeted archive: %v", err)
	}
	for _, invalid := range []string{"plan9-amd64", "linux-amd64,linux-amd64"} {
		cmd := exec.Command("bash", filepath.Join(root, "scripts", "package-sonar-local.sh"), "v1.2.3", source, filepath.Join(t.TempDir(), "out"))
		cmd.Env = append(os.Environ(),
			"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
			"SONAR_LOCAL_TARGETS="+invalid,
			"CI_REPORT_PREBUILT_SONAR_LOCAL_DIR=",
			"CI_REPORT_PREBUILT_CLI=",
		)
		if output, err := cmd.CombinedOutput(); err == nil {
			t.Fatalf("invalid targets %q accepted: %s", invalid, output)
		}
	}
}
